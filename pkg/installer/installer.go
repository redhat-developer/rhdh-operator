// Package installer contains the shared dynamic plugin installation loop:
// lock handling, parallel fetch/extract with atomic renames, directory naming
// and reuse of completed installs. It backs both cmd/plugin-fetch (Operator
// packages.txt input) and cmd/install-dynamic-plugins (Helm input).
package installer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/redhat-developer/rhdh-operator/pkg/fetcher"
)

// Package represents a plugin package with optional integrity hash
type Package struct {
	URL       string
	Integrity string
}

// DefaultLockFileName is the lock file name used inside the output directory.
const DefaultLockFileName = "install-dynamic-plugins.lock"

// DefaultLockFile returns the default lock file path for an output directory.
func DefaultLockFile(outputDir string) string {
	return filepath.Join(outputDir, DefaultLockFileName)
}

// AcquireLock creates outputDir (if needed) and acquires the lock file at
// lockFile; an empty lockFile selects DefaultLockFile(outputDir). It waits up
// to 5 minutes for a competing run to finish. The returned release function
// releases the lock and must be called exactly once.
//
// Callers that need the lock to span more than the install loop (for example
// cmd/plugin-fetch, which also extracts catalog entities while holding it)
// can use AcquireLock together with InstallPackages; Install is the
// convenience wrapper around both.
func AcquireLock(outputDir, lockFile string) (func(), error) {
	// Ensure output directory exists (needed for lock file)
	if err := os.MkdirAll(outputDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create output directory: %w", err)
	}

	if lockFile == "" {
		lockFile = DefaultLockFile(outputDir)
	}

	// Acquire lock
	lock := fetcher.NewFileLock(lockFile)
	if err := lock.Acquire(5 * time.Minute); err != nil {
		return nil, fmt.Errorf("failed to acquire lock: %w", err)
	}
	return func() {
		if err := lock.Release(); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: failed to release lock: %v\n", err)
		}
	}, nil
}

// Install acquires the default lock file in outputDir, installs the given
// packages in parallel into outputDir and releases the lock. Each package is
// extracted to a temporary directory and renamed into place; a nonempty
// existing destination directory is reused (skipped). The first fetch error
// aborts the remaining downloads and is returned.
func Install(ctx context.Context, f *fetcher.Fetcher, packages []Package, outputDir string, parallel int) error {
	release, err := AcquireLock(outputDir, "")
	if err != nil {
		return err
	}
	defer release()

	return InstallPackages(ctx, f, packages, outputDir, parallel)
}

// InstallPackages runs the parallel install loop without lock handling; the
// caller is responsible for locking (see AcquireLock).
func InstallPackages(ctx context.Context, f *fetcher.Fetcher, packages []Package, outputDir string, parallel int) error {
	if parallel <= 0 {
		parallel = 4 // normalize invalid values to default
	}

	fmt.Printf("=== Downloading %d plugins to %s (%d parallel) ===\n\n", len(packages), outputDir, parallel)
	if err := processParallel(ctx, f, packages, outputDir, parallel); err != nil {
		return err
	}
	fmt.Printf("\n=== Plugins installed: %d ===\n", len(packages))
	return nil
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

			name := PluginName(pkg.URL)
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

// PluginName extracts a directory name from various URL formats
// Note: !pluginPath syntax is only valid for OCI URLs and is handled by the OCI fetcher
func PluginName(url string) string {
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
