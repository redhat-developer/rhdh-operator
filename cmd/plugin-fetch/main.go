package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/redhat-developer/rhdh-operator/pkg/fetcher"
	"github.com/redhat-developer/rhdh-operator/pkg/installer"
	"github.com/redhat-developer/rhdh-operator/pkg/utils"
)

// Environment variables
const (
	InputFileEnvVar      = "INPUT_FILE"      // Package list file (default: /input/packages.txt)
	OutputDirEnvVar      = "OUTPUT_DIR"      // Output directory (default: /dynamic-plugins-root)
	DockerConfigEnvVar   = "DOCKER_CONFIG"   // Path to dockerconfigjson file
	CAFileEnvVar         = "CA_FILE"         // Path to CA certificate file
	InsecureEnvVar       = "INSECURE"        // Enable plain HTTP protocol (true/false). WARNING: Exposes credentials.
	SkipTLSVerifyEnvVar  = "SKIP_TLS_VERIFY" // Skip TLS certificate verification for HTTPS (true/false)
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
	termLog := utils.StringEnvVar(TerminationLogEnvVar, "/dev/termination-log")
	lockFile := utils.StringEnvVar(LockFileEnvVar, installer.DefaultLockFile(outputDir))

	// Handle signals
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-sigCh
		cancel()
	}()

	// Baseline behavior: create the output directory and acquire the lock
	// before reading the package list, and hold the lock until the optional
	// catalog metadata extraction is done.
	release, err := installer.AcquireLock(outputDir, lockFile)
	if err != nil {
		fatal(termLog, startTime, "Failed to acquire lock: %v", err)
	}
	defer release()

	// Catalog index settings
	catalogIndexImage := utils.StringEnvVar(CatalogIndexImageEnvVar, "")
	catalogEntitiesDir := utils.StringEnvVar(CatalogEntitiesExtractDirEnvVar, "/tmp/extensions")

	// NPM settings
	skipIntegrityCheck := utils.BoolEnvVar(SkipIntegrityCheckEnvVar, false)
	npmRegistry := utils.StringEnvVar(NPMRegistryEnvVar, "")
	npmAuthToken := utils.StringEnvVar(NPMAuthTokenEnvVar, "")
	npmConfigFile := utils.StringEnvVar(NPMConfigEnvVar, "")

	// Build base OCI options (shared by plugins and catalog index)
	var baseOciOpts []fetcher.OCIOption
	if insecure {
		baseOciOpts = append(baseOciOpts, fetcher.WithInsecure())
	}
	if skipTLSVerify {
		baseOciOpts = append(baseOciOpts, fetcher.WithSkipTLSVerify())
	}
	if caFile != "" {
		caCert, err := os.ReadFile(caFile)
		if err != nil {
			fatal(termLog, startTime, "Error reading CA file: %v", err)
		}
		baseOciOpts = append(baseOciOpts, fetcher.WithCACert(caCert))
	}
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
		fetcher.WithNPMOptions(npmOpts...),
	)

	// Read packages from input file
	packages, err := installer.ReadPackages(inputFile)
	if err != nil {
		fatal(termLog, startTime, "Error reading input file: %v", err)
	}

	if len(packages) == 0 {
		fmt.Println("No packages to install")
	} else if err := installer.InstallPackages(ctx, f, packages, outputDir, parallel); err != nil {
		fatal(termLog, startTime, "Error installing plugins: %v", err)
	}

	// Extract catalog entities for Extensions UI (optional)
	if catalogIndexImage != "" {
		fmt.Printf("\n=== Extracting catalog entities for Extensions UI from %s ===\n", catalogIndexImage)
		if err := installer.ExtractCatalogEntities(ctx, catalogIndexImage, catalogEntitiesDir, baseOciOpts); err != nil {
			fmt.Fprintf(os.Stderr, "WARNING: Failed to extract catalog entities: %v\n", err)
		}
	}

	fmt.Printf("\n=== Complete (elapsed: %ds) ===\n", int(time.Since(startTime).Seconds()))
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
