// Command install-dynamic-plugins is the Helm-facing dynamic plugins
// installer. It replaces the TypeScript installer behind the unchanged
// `./install-dynamic-plugins.sh <dynamic-plugins-root>` chart invocation,
// using the same shared Go resolver, config merger and install loop as the
// Operator. It requires no Kubernetes API access and no user-supplied
// packages.txt.
//
// Inputs (all mounted by the chart at their existing paths):
//   - <dynamic-plugins-root>          positional output directory
//   - ./dynamic-plugins.yaml          plugin entries, from the working directory
//   - includes                        relative paths, loaded in declared order
//   - CATALOG_INDEX_IMAGE             primary catalog index; its
//     dynamic-plugins.default.yaml substitutes the matching include and its
//     catalog-entities are extracted for the Extensions UI
//   - EXTRA_CATALOG_INDEX_IMAGES      comma-separated [name=]imageRef entries;
//     metadata only, never install defaults
//   - CATALOG_ENTITIES_EXTRACT_DIR    Extensions metadata directory
//   - NPM_CONFIG_USERCONFIG, DOCKER_CONFIG, CA_FILE, INSECURE,
//     SKIP_TLS_VERIFY, NPM_REGISTRY, NPM_AUTH_TOKEN, SKIP_INTEGRITY_CHECK,
//     PARALLEL                         fetcher settings
//
// Outputs:
//   - installed plugins in <dynamic-plugins-root>
//   - <dynamic-plugins-root>/app-config.dynamic-plugins.yaml with the
//     dynamicPlugins.rootDirectory setting and the merged plugin config
//     fragments, read by the Backstage backend through its existing --config
//     argument
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"gopkg.in/yaml.v2"

	"github.com/redhat-developer/rhdh-operator/pkg/dpconfig"
	"github.com/redhat-developer/rhdh-operator/pkg/fetcher"
	"github.com/redhat-developer/rhdh-operator/pkg/installer"
	"github.com/redhat-developer/rhdh-operator/pkg/utils"
)

// Environment variables (shared names with cmd/plugin-fetch where applicable)
const (
	DynamicPluginsConfigFile = "dynamic-plugins.yaml"
	CatalogDefaultsFileName  = "dynamic-plugins.default.yaml"
	AppConfigFile            = "app-config.dynamic-plugins.yaml"

	DockerConfigEnvVar              = "DOCKER_CONFIG"                // Path to dockerconfigjson file
	CAFileEnvVar                    = "CA_FILE"                      // Path to CA certificate file
	InsecureEnvVar                  = "INSECURE"                     // Enable plain HTTP protocol (true/false). WARNING: Exposes credentials.
	SkipTLSVerifyEnvVar             = "SKIP_TLS_VERIFY"              // Skip TLS certificate verification for HTTPS (true/false)
	ParallelEnvVar                  = "PARALLEL"                     // Number of parallel downloads (default: 4)
	CatalogIndexImageEnvVar         = "CATALOG_INDEX_IMAGE"          // Primary catalog index image
	ExtraCatalogIndexImagesEnvVar   = "EXTRA_CATALOG_INDEX_IMAGES"   // Extra catalog index images (metadata only)
	CatalogEntitiesExtractDirEnvVar = "CATALOG_ENTITIES_EXTRACT_DIR" // Extensions metadata directory (default: /tmp/extensions)
	SkipIntegrityCheckEnvVar        = "SKIP_INTEGRITY_CHECK"         // Skip integrity verification (default: false)
	NPMRegistryEnvVar               = "NPM_REGISTRY"                 // NPM registry URL (default: https://registry.npmjs.org)
	NPMAuthTokenEnvVar              = "NPM_AUTH_TOKEN"               // NPM auth token
	NPMConfigEnvVar                 = "NPM_CONFIG_USERCONFIG"        // Path to .npmrc file
	TerminationLogEnvVar            = "TERMINATION_LOG"              // Kubernetes termination log
)

func main() {
	startTime := time.Now()

	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "Usage: install-dynamic-plugins <dynamic-plugins-root>")
		os.Exit(1)
	}
	root := os.Args[1]

	// Handle signals
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-sigCh
		cancel()
	}()

	termLog := utils.StringEnvVar(TerminationLogEnvVar, "/dev/termination-log")

	if err := run(ctx, root); err != nil {
		msg := fmt.Sprintf("Error installing dynamic plugins: %v", err)
		writeTerminationLog(termLog, msg)
		fmt.Fprintln(os.Stderr, msg)
		fmt.Fprintf(os.Stderr, "Elapsed time: %ds\n", int(time.Since(startTime).Seconds()))
		os.Exit(1)
	}

	fmt.Printf("\n=== Complete (elapsed: %ds) ===\n", int(time.Since(startTime).Seconds()))
}

func run(ctx context.Context, root string) error {
	outputDir := root
	parallel := utils.IntEnvVar(ParallelEnvVar, 4)

	// The output directory must exist even when nothing is installed, so the
	// backend config can always be written there (the TypeScript installer
	// creates the root directory at startup too).
	if err := os.MkdirAll(outputDir, 0755); err != nil {
		return fmt.Errorf("failed to create output directory: %w", err)
	}

	// Build base OCI options (shared by plugins and catalog indexes)
	var baseOciOpts []fetcher.OCIOption
	if utils.BoolEnvVar(InsecureEnvVar, false) {
		baseOciOpts = append(baseOciOpts, fetcher.WithInsecure())
	}
	if utils.BoolEnvVar(SkipTLSVerifyEnvVar, false) {
		baseOciOpts = append(baseOciOpts, fetcher.WithSkipTLSVerify())
	}
	if caFile := utils.StringEnvVar(CAFileEnvVar, ""); caFile != "" {
		caCert, err := os.ReadFile(caFile)
		if err != nil {
			return fmt.Errorf("error reading CA file: %w", err)
		}
		baseOciOpts = append(baseOciOpts, fetcher.WithCACert(caCert))
	}
	if dockerConfig := resolveDockerConfigPath(); dockerConfig != "" {
		secret, err := os.ReadFile(dockerConfig)
		if err != nil {
			return fmt.Errorf("error reading docker config: %w", err)
		}
		baseOciOpts = append(baseOciOpts, fetcher.WithDockerConfig(secret))
	}

	// Plugin OCI options add plugin mode (validation + subdirectory extraction)
	ociOpts := append([]fetcher.OCIOption{}, baseOciOpts...)
	ociOpts = append(ociOpts, fetcher.WithPluginMode())

	// Build NPM options
	var npmOpts []fetcher.NPMOption
	if npmRegistry := utils.StringEnvVar(NPMRegistryEnvVar, ""); npmRegistry != "" {
		npmOpts = append(npmOpts, fetcher.WithNPMRegistry(npmRegistry))
	}
	if npmAuthToken := utils.StringEnvVar(NPMAuthTokenEnvVar, ""); npmAuthToken != "" {
		npmOpts = append(npmOpts, fetcher.WithNPMAuthToken(npmAuthToken))
	}
	if npmConfigFile := utils.StringEnvVar(NPMConfigEnvVar, ""); npmConfigFile != "" {
		npmOpts = append(npmOpts, fetcher.WithNPMConfigFile(npmConfigFile))
	}
	if utils.BoolEnvVar(SkipIntegrityCheckEnvVar, false) {
		npmOpts = append(npmOpts, fetcher.WithSkipIntegrityCheck())
	}

	f := fetcher.New(
		fetcher.WithOCIOptions(ociOpts...),
		fetcher.WithNPMOptions(npmOpts...),
	)

	entitiesDir := utils.StringEnvVar(CatalogEntitiesExtractDirEnvVar, filepath.Join(os.TempDir(), "extensions"))

	// Primary catalog index: substitute defaults for the matching include and
	// extract Extensions metadata.
	var catalogDefaults []byte
	if image := utils.StringEnvVar(CatalogIndexImageEnvVar, ""); image != "" {
		fmt.Printf("=== Fetching catalog index %s ===\n", image)
		indexDir, err := installer.FetchCatalogIndex(ctx, image, baseOciOpts)
		if err != nil {
			return fmt.Errorf("failed to fetch primary catalog index: %w", err)
		}
		defer func() { _ = os.RemoveAll(indexDir) }()

		defaultsPath := filepath.Join(indexDir, CatalogDefaultsFileName)
		catalogDefaults, err = os.ReadFile(defaultsPath) // #nosec G304, path is constructed internally
		if err != nil {
			return fmt.Errorf("%s not found in %s: %w", CatalogDefaultsFileName, image, err)
		}
		if err := installer.ExtractCatalogEntitiesFromDir(indexDir, entitiesDir); err != nil {
			fmt.Fprintf(os.Stderr, "WARNING: Failed to extract catalog entities from %s: %v\n", image, err)
		}
	}

	// Extra catalog indexes: Extensions metadata only, never install defaults.
	// Entries are processed in declared order; a later entry with the same
	// subdirectory name overwrites the earlier one's metadata (the
	// TypeScript installer behaves the same way).
	for _, extra := range parseExtraCatalogIndexImages(utils.StringEnvVar(ExtraCatalogIndexImagesEnvVar, "")) {
		fmt.Printf("=== Fetching extra catalog index %s (%s) ===\n", extra.Image, extra.Name)
		indexDir, err := installer.FetchCatalogIndex(ctx, extra.Image, baseOciOpts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "WARNING: Failed to fetch extra catalog index %s: %v\n", extra.Image, err)
			continue
		}
		err = installer.ExtractCatalogEntitiesFromDir(indexDir, filepath.Join(entitiesDir, "extra", extra.Name))
		_ = os.RemoveAll(indexDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "WARNING: Failed to extract catalog entities from %s: %v\n", extra.Image, err)
		}
	}

	// Read dynamic-plugins.yaml from the working directory.
	configData, err := os.ReadFile(DynamicPluginsConfigFile) // #nosec G304, chart mounts it in the working directory
	if err != nil {
		if os.IsNotExist(err) {
			// Match the TypeScript installer: no config file means nothing to
			// install; leave an empty backend config behind and succeed.
			fmt.Printf("No %s found. Skipping.\n", DynamicPluginsConfigFile)
			if err := os.MkdirAll(outputDir, 0755); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(outputDir, AppConfigFile), []byte{}, 0644)
		}
		return err
	}

	merged, err := resolveConfig(string(configData), catalogDefaults)
	if err != nil {
		return err
	}

	config, err := dpconfig.ParsePluginsConfig(merged)
	if err != nil {
		return fmt.Errorf("failed to parse merged dynamic plugins config: %w", err)
	}

	// Enabled plugins, deterministically ordered by package string.
	var enabled []dpconfig.DynaPlugin
	for _, plugin := range config.Plugins {
		if plugin.IsDisabled() {
			continue
		}
		// OCI packages legitimately use the !plugin-path suffix; warn only
		// where the fetcher would not interpret it.
		if strings.Contains(plugin.Package, "!") && !strings.HasPrefix(plugin.Package, "oci://") {
			fmt.Fprintf(os.Stderr, "WARNING: package %q contains '!plugin-path' syntax, which only OCI packages support\n", plugin.Package)
		}
		enabled = append(enabled, plugin)
	}
	sort.Slice(enabled, func(i, j int) bool { return enabled[i].Package < enabled[j].Package })

	packages := make([]installer.Package, 0, len(enabled))
	for _, plugin := range enabled {
		// Integrity is respected for HTTP and npm packages, ignored for OCI.
		packages = append(packages, installer.Package{URL: plugin.Package, Integrity: plugin.Integrity})
	}

	if len(packages) == 0 {
		fmt.Println("No packages to install")
	} else if err := installer.Install(ctx, f, packages, outputDir, parallel); err != nil {
		return err
	}

	// Write the backend config: the chart's expected plugin root setting plus
	// the merged pluginConfig fragments of the enabled plugins.
	appConfig := map[string]interface{}{
		"dynamicPlugins": map[string]interface{}{
			"rootDirectory": filepath.Base(outputDir),
		},
	}
	for _, plugin := range enabled {
		dpconfig.MergePluginConfigs(appConfig, plugin.PluginConfig)
	}
	configYaml, err := yaml.Marshal(appConfig)
	if err != nil {
		return fmt.Errorf("failed to marshal app config: %w", err)
	}
	if err := os.WriteFile(filepath.Join(outputDir, AppConfigFile), configYaml, 0644); err != nil {
		return fmt.Errorf("failed to write %s: %w", AppConfigFile, err)
	}
	fmt.Printf("Wrote %s\n", filepath.Join(outputDir, AppConfigFile))

	return nil
}

// resolveConfig loads the declared includes in order (substituting the primary
// catalog defaults for the matching include) and merges them with the main
// file's plugin entries using the shared Go resolver semantics: every
// reference must resolve against the defaults.
func resolveConfig(mainData string, catalogDefaults []byte) (string, error) {
	mainConfig, err := dpconfig.ParsePluginsConfig(mainData)
	if err != nil {
		return "", fmt.Errorf("failed to parse %s: %w", DynamicPluginsConfigFile, err)
	}

	base := ""
	for _, include := range mainConfig.Includes {
		var includeData string

		if filepath.Base(include) == CatalogDefaultsFileName && catalogDefaults != nil {
			// The primary catalog index supplies the defaults for the
			// matching include.
			includeData = string(catalogDefaults)
		} else {
			data, err := os.ReadFile(include) // #nosec G304, relative to the working directory
			if err != nil {
				if os.IsNotExist(err) {
					fmt.Printf("WARNING: include file %s not found, skipping\n", include)
					continue
				}
				return "", fmt.Errorf("failed to read include %s: %w", include, err)
			}
			includeData = string(data)
		}

		merged, err := dpconfig.MergePluginsData(base, includeData, false)
		if err != nil {
			return "", fmt.Errorf("failed to merge include %s: %w", include, err)
		}
		base = merged
	}

	return dpconfig.MergePluginsData(base, mainData, false)
}

// extraCatalogIndex is one EXTRA_CATALOG_INDEX_IMAGES entry: the image
// reference plus the subdirectory name its metadata is extracted under.
type extraCatalogIndex struct {
	Name  string
	Image string
}

// parseExtraCatalogIndexImages parses EXTRA_CATALOG_INDEX_IMAGES:
// comma-separated "name=imageRef" entries; a bare image reference derives its
// subdirectory name from the whole reference. Entries with empty references
// or unsafe names are skipped with a warning; entries are returned in
// declared order, and a later entry with a duplicate subdirectory name
// overwrites the earlier one's metadata (with a warning), matching the
// TypeScript installer.
func parseExtraCatalogIndexImages(raw string) []extraCatalogIndex {
	var entries []extraCatalogIndex
	seen := make(map[string]string)
	for _, rawEntry := range strings.Split(raw, ",") {
		entry := strings.TrimSpace(rawEntry)
		if entry == "" {
			continue
		}
		var name, image string
		if eq := strings.Index(entry, "="); eq == -1 {
			image = entry
			name = imageRefToSubdirectory(image)
		} else {
			name = strings.TrimSpace(entry[:eq])
			image = strings.TrimSpace(entry[eq+1:])
		}
		if image == "" {
			fmt.Fprintf(os.Stderr, "WARNING: skipping %s entry with empty image reference: '%s'\n",
				ExtraCatalogIndexImagesEnvVar, entry)
			continue
		}
		if !isSafeSubdirectoryName(name) {
			fmt.Fprintf(os.Stderr,
				"WARNING: skipping %s entry with unsafe subdirectory name '%s': names must be non-empty and must not contain '/', '\\' or '..'\n",
				ExtraCatalogIndexImagesEnvVar, name)
			continue
		}
		if prev, dup := seen[name]; dup {
			fmt.Fprintf(os.Stderr,
				"WARNING: duplicate subdirectory name '%s' in %s: '%s' overwrites the metadata extracted from '%s'\n",
				name, ExtraCatalogIndexImagesEnvVar, image, prev)
		}
		seen[name] = image
		entries = append(entries, extraCatalogIndex{Name: name, Image: image})
	}
	return entries
}

// imageRefToSubdirectory mirrors the TypeScript installer's
// imageRefToSubdirectory (catalog-index.ts): '/', ':' and '@' in the whole
// image reference are replaced with '_'. The resulting directory name is the
// Extensions catalog source identifier, so it must stay stable across
// installers and distinct per reference: two tags of the same repository
// produce different directories instead of colliding.
func imageRefToSubdirectory(imageRef string) string {
	return strings.NewReplacer("/", "_", ":", "_", "@", "_").Replace(imageRef)
}

func isSafeSubdirectoryName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	if strings.Contains(name, "/") || strings.Contains(name, string(filepath.Separator)) ||
		strings.Contains(name, "\\") {
		return false
	}
	return true
}

// resolveDockerConfigPath returns the mounted registry auth file: the
// DOCKER_CONFIG path when set, otherwise the containers auth.json file the
// chart mounts into the working directory's .config/containers directory.
func resolveDockerConfigPath() string {
	if dockerConfig := os.Getenv(DockerConfigEnvVar); dockerConfig != "" {
		return dockerConfig
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	authFile := filepath.Join(home, ".config", "containers", "auth.json")
	if _, err := os.Stat(authFile); err == nil {
		return authFile
	}
	return ""
}

func writeTerminationLog(path, msg string) {
	if len(msg) > 4096 {
		msg = msg[:4096]
	}
	_ = os.WriteFile(path, []byte(msg), 0644)
}
