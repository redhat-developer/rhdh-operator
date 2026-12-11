package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/redhat-developer/rhdh-operator/pkg/fetcher"
	"github.com/redhat-developer/rhdh-operator/pkg/utils"
)

// Environment variables
const (
	InputFileEnvVar      = "INPUT_FILE"      // Package list file (default: /input/packages.txt)
	OutputDirEnvVar      = "OUTPUT_DIR"      // Output directory (default: /dynamic-plugins-root)
	DockerConfigEnvVar   = "DOCKER_CONFIG"   // Path to dockerconfigjson file
	CAFileEnvVar         = "CA_FILE"         // Path to CA certificate file
	InsecureEnvVar       = "INSECURE"        // Enable plain HTTP protocol (true/false). WARNING: Exposes credentials.
	SkipTLSVerifyEnvVar  = "SKIP_TLS_VERIFY" // Skip TLS certificate verification for OCI registries (true/false)
	PluginModeEnvVar     = "PLUGIN_MODE"     // Validate annotation and extract plugin subdirectory (default: true)
	ParallelEnvVar       = "PARALLEL"        // Number of parallel downloads (default: 4)
	LockFileEnvVar       = "LOCK_FILE"       // Lock file path (default: OUTPUT_DIR/install-dynamic-plugins.lock)
	TerminationLogEnvVar = "TERMINATION_LOG" // Kubernetes termination log

	// Catalog index for Extensions UI
	CatalogIndexImageEnvVar         = "CATALOG_INDEX_IMAGE"          // OCI image containing catalog entities
	CatalogEntitiesExtractDirEnvVar = "CATALOG_ENTITIES_EXTRACT_DIR" // Extract catalog entities (default: /tmp/extensions)

	// NPM configuration
	SkipIntegrityCheckEnvVar = "SKIP_INTEGRITY_CHECK"  // Skip integrity verification (default: false)
	NPMRegistryEnvVar        = "NPM_REGISTRY"          // NPM registry URL (default: https://registry.npmjs.org)
	NPMAuthTokenEnvVar       = "NPM_AUTH_TOKEN"        // NPM auth token
	NPMConfigEnvVar          = "NPM_CONFIG_USERCONFIG" // Path to .npmrc file
)

// Package represents a plugin package with optional integrity hash
type Package struct {
	URL       string
	Integrity string
}

// warnIfInsecureWithoutSkipTLSVerify flags a configuration that changed meaning.
//
// INSECURE used to imply skipping certificate verification, and was documented as doing
// exactly that, so it is what an operator would have reached for to use a registry with
// a self-signed certificate. It now selects the plain HTTP protocol and nothing else.
//
// go-containerregistry still attempts HTTPS first even for an insecure registry
// (transport.Ping appends "http" as a fallback rather than replacing "https"), so such a
// registry now fails certificate verification, and falls back to plaintext only if it
// also serves plain HTTP. Either outcome is surprising, and the resulting x509 error
// gives no hint that SKIP_TLS_VERIFY is the missing piece - hence this warning.
func warnIfInsecureWithoutSkipTLSVerify(w io.Writer, insecure, skipTLSVerify bool) {
	if !insecure || skipTLSVerify {
		return
	}
	_, _ = fmt.Fprintf(w, "Warning: %s=true no longer skips TLS certificate verification; "+
		"it now only enables the plain HTTP protocol for OCI registries. If your registry "+
		"serves HTTPS with an untrusted certificate, set %s=true as well, or supply its CA "+
		"through %s.\n", InsecureEnvVar, SkipTLSVerifyEnvVar, CAFileEnvVar)
}

// buildSecurity maps the transport environment variables onto the two trust domains an
// install talks to: OCI registries, and the HTTPS/NPM sources a plugin list downloads
// archives from. A single list routinely mixes them - a private OCI registry alongside
// public HTTPS archives and npmjs.org - so the settings are deliberately not shared:
//
//   - SKIP_TLS_VERIFY applies to OCI only. Turning off verification to reach one
//     private registry must not also make every public download host's certificate
//     acceptable. There is no equivalent for HTTPS and NPM: a private host with its own
//     CA is trusted through CA_FILE, which is the supported route.
//
//   - CA_FILE is honoured by both, but applied differently. OCI *replaces* the trust
//     roots, pinning to the registry's CA, which is the pre-existing behaviour. HTTPS
//     and NPM *append* to the system pool, because replacing it would make every
//     public download in a mixed-source install fail verification.
//
//   - INSECURE applies to OCI only. NPM requests carry an Authorization bearer token,
//     so an exception taken out to reach a plain-HTTP registry must not be able to put
//     that token on the wire in cleartext. Archive and NPM downloads therefore require
//     HTTPS once a fetch is under way, with no opt-out.
//
// None of this blocks plaintext development: a direct http:// package URL is admitted
// by the operator through ALLOW_INSECURE_PACKAGE_URLS and fetched as declared. What the
// init container will not do is follow a redirect back to plaintext, or talk to a
// plaintext NPM registry - separate decisions from admitting the URL itself.
func buildSecurity(insecureOCI, skipTLSVerifyOCI bool, caCert []byte) (oci, download fetcher.Security) {
	oci = fetcher.Security{
		Insecure:      insecureOCI,
		SkipTLSVerify: skipTLSVerifyOCI,
		CACert:        caCert,
	}
	download = fetcher.Security{
		CACert:       caCert,
		AppendCACert: true,
	}
	return oci, download
}

func main() {
	startTime := time.Now()

	// Read configuration from environment
	inputFile := utils.StringEnvVar(InputFileEnvVar, "/input/packages.txt")
	outputDir := utils.StringEnvVar(OutputDirEnvVar, "/dynamic-plugins-root")
	dockerConfig := utils.StringEnvVar(DockerConfigEnvVar, "")
	caFile := utils.StringEnvVar(CAFileEnvVar, "")
	insecure := utils.BoolEnvVar(InsecureEnvVar, false)
	skipTLSVerify := utils.BoolEnvVar(SkipTLSVerifyEnvVar, false)
	pluginMode := utils.BoolEnvVar(PluginModeEnvVar, true)
	parallel := utils.IntEnvVar(ParallelEnvVar, 4)
	if parallel <= 0 {
		parallel = 4 // normalize invalid values to default
	}
	lockFile := utils.StringEnvVar(LockFileEnvVar, filepath.Join(outputDir, "install-dynamic-plugins.lock"))
	termLog := utils.StringEnvVar(TerminationLogEnvVar, "/dev/termination-log")

	// Catalog index settings
	catalogIndexImage := utils.StringEnvVar(CatalogIndexImageEnvVar, "")
	catalogEntitiesDir := utils.StringEnvVar(CatalogEntitiesExtractDirEnvVar, "/tmp/extensions")

	// NPM settings
	skipIntegrityCheck := utils.BoolEnvVar(SkipIntegrityCheckEnvVar, false)
	npmRegistry := utils.StringEnvVar(NPMRegistryEnvVar, "")
	npmAuthToken := utils.StringEnvVar(NPMAuthTokenEnvVar, "")
	npmConfigFile := utils.StringEnvVar(NPMConfigEnvVar, "")

	warnIfInsecureWithoutSkipTLSVerify(os.Stderr, insecure, skipTLSVerify)

	// Handle signals
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-sigCh
		cancel()
	}()

	// Ensure output directory exists (needed for lock file)
	if err := os.MkdirAll(outputDir, 0755); err != nil {
		fatal(termLog, startTime, "Failed to create output directory: %v", err)
	}

	// Acquire lock
	lock := fetcher.NewFileLock(lockFile)
	if err := lock.Acquire(5 * time.Minute); err != nil {
		fatal(termLog, startTime, "Failed to acquire lock: %v", err)
	}
	defer func() {
		if err := lock.Release(); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: failed to release lock: %v\n", err)
		}
	}()

	var caCert []byte
	if caFile != "" {
		var err error
		caCert, err = os.ReadFile(caFile)
		if err != nil {
			fatal(termLog, startTime, "Error reading CA file: %v", err)
		}
	}
	ociSec, downloadSec := buildSecurity(insecure, skipTLSVerify, caCert)

	// Build base OCI options (shared by plugins and catalog index)
	baseOciOpts := []fetcher.OCIOption{fetcher.WithOCISecurity(ociSec)}
	if dockerConfig != "" {
		secret, err := os.ReadFile(dockerConfig)
		if err != nil {
			fatal(termLog, startTime, "Error reading docker config: %v", err)
		}
		baseOciOpts = append(baseOciOpts, fetcher.WithDockerConfig(secret))
	}

	// Plugin OCI options add plugin mode (validation + subdirectory extraction)
	ociOpts := append([]fetcher.OCIOption{}, baseOciOpts...)
	if pluginMode {
		ociOpts = append(ociOpts, fetcher.WithPluginMode())
	}

	// Build NPM options
	var npmOpts []fetcher.NPMOption
	if npmRegistry != "" {
		npmOpts = append(npmOpts, fetcher.WithNPMRegistry(npmRegistry))
	}
	if npmAuthToken != "" {
		npmOpts = append(npmOpts, fetcher.WithNPMAuthToken(npmAuthToken))
	}
	if npmConfigFile != "" {
		npmOpts = append(npmOpts, fetcher.WithNPMConfigFile(npmConfigFile))
	}
	if skipIntegrityCheck {
		npmOpts = append(npmOpts, fetcher.WithSkipIntegrityCheck())
	}

	// Create fetcher
	f := fetcher.New(
		fetcher.WithOCIOptions(ociOpts...),
		fetcher.WithHTTPOptions(fetcher.WithHTTPSecurity(downloadSec)),
		fetcher.WithNPMOptions(append(npmOpts, fetcher.WithNPMSecurity(downloadSec))...),
	)

	// Read packages from input file
	packages, err := readPackages(inputFile)
	if err != nil {
		fatal(termLog, startTime, "Error reading input file: %v", err)
	}

	if len(packages) == 0 {
		fmt.Println("No packages to install")
	} else {
		fmt.Printf("=== Downloading %d plugins to %s (%d parallel) ===\n\n", len(packages), outputDir, parallel)

		// Process packages in parallel
		if err := processParallel(ctx, f, packages, outputDir, parallel); err != nil {
			fatal(termLog, startTime, "Error installing plugins: %v", err)
		}

		fmt.Printf("\n=== Plugins installed: %d ===\n", len(packages))
	}

	// Extract catalog entities for Extensions UI (optional)
	if catalogIndexImage != "" {
		fmt.Printf("\n=== Extracting catalog entities for Extensions UI from %s ===\n", catalogIndexImage)
		if err := extractCatalogEntities(ctx, catalogIndexImage, catalogEntitiesDir, baseOciOpts); err != nil {
			fmt.Fprintf(os.Stderr, "WARNING: Failed to extract catalog entities: %v\n", err)
		}
	}

	fmt.Printf("\n=== Complete (elapsed: %ds) ===\n", int(time.Since(startTime).Seconds()))
}

// extractCatalogEntities extracts catalog-entities from an OCI image
func extractCatalogEntities(ctx context.Context,
	image, destDir string, ociOpts []fetcher.OCIOption) error {
	// Create OCI fetcher without plugin validation (catalog index is not a plugin)
	ociFetcher := fetcher.NewOCIFetcher(ociOpts...)

	tmpDir, err := os.MkdirTemp("", "catalog-index-")
	if err != nil {
		return fmt.Errorf("failed to create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	// Fetch and extract OCI image
	if err := ociFetcher.Fetch(ctx, strings.TrimPrefix(image, "oci://"), tmpDir); err != nil {
		return fmt.Errorf("failed to fetch catalog index: %w", err)
	}

	// Look for catalog-entities/extensions or catalog-entities
	var entitiesSrc string
	if info, err := os.Stat(filepath.Join(tmpDir, "catalog-entities", "extensions")); err == nil && info.IsDir() {
		entitiesSrc = filepath.Join(tmpDir, "catalog-entities", "extensions")
	} else if info, err := os.Stat(filepath.Join(tmpDir, "catalog-entities")); err == nil && info.IsDir() {
		entitiesSrc = filepath.Join(tmpDir, "catalog-entities")
	}

	if entitiesSrc == "" {
		return fmt.Errorf("no catalog-entities found in %s", image)
	}

	// Copy to destination
	entitiesDest := filepath.Join(destDir, "catalog-entities")
	if err := os.MkdirAll(destDir, 0755); err != nil {
		return err
	}
	_ = os.RemoveAll(entitiesDest) // Remove old if exists

	if err := fetcher.CopyDir(entitiesSrc, entitiesDest); err != nil {
		return fmt.Errorf("failed to copy catalog entities: %w", err)
	}

	// Count YAML files
	count := 0
	_ = filepath.Walk(entitiesDest, func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && (strings.HasSuffix(path, ".yaml") || strings.HasSuffix(path, ".yml")) {
			count++
		}
		return nil
	})

	fmt.Printf("Catalog entities extracted to %s (%d files)\n", entitiesDest, count)
	return nil
}

func readPackages(path string) ([]Package, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()

	var packages []Package
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		// Skip empty lines and comments
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// Handle "url [integrity]" format
		parts := strings.Fields(line)
		pkg := Package{URL: parts[0]}
		if len(parts) > 1 {
			pkg.Integrity = parts[1]
		}
		packages = append(packages, pkg)
	}
	return packages, scanner.Err()
}

func processParallel(ctx context.Context, f *fetcher.Fetcher, packages []Package,
	outputDir string, parallel int) error {
	// Create a cancellable context to abort on first error
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	sem := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	var firstErr error
	var errOnce sync.Once

	for _, pkg := range packages {
		select {
		case <-ctx.Done():
			wg.Wait() // Wait for in-flight downloads to finish
			return firstErr
		case sem <- struct{}{}:
		}

		wg.Add(1)
		go func(pkg Package) {
			defer wg.Done()
			defer func() { <-sem }()

			// Check if context was cancelled before starting
			select {
			case <-ctx.Done():
				return
			default:
			}

			name := pluginName(pkg.URL)
			destDir := filepath.Join(outputDir, name)
			tempDir := destDir + ".tmp"

			// Skip if already exists (completed extraction)
			if info, err := os.Stat(destDir); err == nil && info.IsDir() {
				entries, _ := os.ReadDir(destDir)
				if len(entries) > 0 {
					fmt.Printf("[SKIP] %s (exists)\n", name)
					return
				}
			}

			// Clean up any leftover temp directory from previous failed run
			_ = os.RemoveAll(tempDir)

			fmt.Printf("[DOWN] %s\n", pkg.URL)

			// Extract to temp directory
			if err := f.FetchWithIntegrity(ctx, pkg.URL, tempDir, pkg.Integrity); err != nil {
				// Clean up temp directory on failure
				_ = os.RemoveAll(tempDir)
				fmt.Fprintf(os.Stderr, "[FAIL] %s: %v\n", name, err)
				errOnce.Do(func() {
					firstErr = fmt.Errorf("%s: %w", name, err)
					cancel() // Cancel context to abort remaining downloads
				})
				return
			}

			// Atomic rename to final destination
			if err := os.Rename(tempDir, destDir); err != nil {
				_ = os.RemoveAll(tempDir)
				fmt.Fprintf(os.Stderr, "[FAIL] %s: rename failed: %v\n", name, err)
				errOnce.Do(func() {
					firstErr = fmt.Errorf("%s: rename failed: %w", name, err)
					cancel() // Cancel context to abort remaining downloads
				})
				return
			}
			fmt.Printf("[DONE] %s\n", name)
		}(pkg)
	}

	wg.Wait()
	return firstErr
}

// pluginName extracts a directory name from various URL formats
// Note: !pluginPath syntax is only valid for OCI URLs and is handled by the OCI fetcher
func pluginName(url string) string {
	// Remove scheme prefixes
	url = strings.TrimPrefix(url, "oci://")
	url = strings.TrimPrefix(url, "https://")
	url = strings.TrimPrefix(url, "http://")
	url = strings.TrimPrefix(url, "file://")
	url = strings.TrimPrefix(url, "file:")
	url = strings.TrimPrefix(url, "@npm:")

	// Remove digest suffix (@sha256:...)
	if idx := strings.Index(url, "@sha256:"); idx > 0 {
		url = url[:idx]
	}

	// For npm packages like @backstage/plugin-foo@1.0.0
	// Keep @backstage/plugin-foo, remove @1.0.0
	if idx := strings.LastIndex(url, "@"); idx > 0 {
		beforeAt := url[:idx]
		if !strings.HasPrefix(beforeAt, "@") || strings.Contains(beforeAt[1:], "/") {
			url = beforeAt
		}
	}

	// Remove tag (colon after final slash only, to avoid matching registry port)
	lastSlash := strings.LastIndex(url, "/")
	if lastSlash >= 0 {
		afterSlash := url[lastSlash+1:]
		if colonIdx := strings.LastIndex(afterSlash, ":"); colonIdx > 0 {
			url = url[:lastSlash+1+colonIdx]
		}
	}

	// Get the last path component
	name := filepath.Base(url)

	// Clean up common suffixes
	name = strings.TrimSuffix(name, ".tgz")
	name = strings.TrimSuffix(name, ".tar.gz")
	name = strings.TrimSuffix(name, ".tar")

	return name
}

func writeTerminationLog(path, msg string) {
	if len(msg) > 4096 {
		msg = msg[:4096]
	}
	_ = os.WriteFile(path, []byte(msg), 0644)
}

func fatal(termLog string, startTime time.Time, format string, args ...interface{}) {
	msg := fmt.Sprintf(format, args...)
	writeTerminationLog(termLog, msg)
	fmt.Fprintln(os.Stderr, msg)
	fmt.Fprintf(os.Stderr, "Elapsed time: %ds\n", int(time.Since(startTime).Seconds()))
	os.Exit(1)
}
