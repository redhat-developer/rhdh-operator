package installer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/redhat-developer/rhdh-operator/pkg/fetcher"
)

// FetchCatalogIndex fetches an OCI catalog index image into a new temporary
// directory and returns its path. The caller is responsible for removing the
// directory.
func FetchCatalogIndex(ctx context.Context,
	image string, ociOpts []fetcher.OCIOption) (string, error) {
	// Create OCI fetcher without plugin validation (catalog index is not a plugin)
	ociFetcher := fetcher.NewOCIFetcher(ociOpts...)

	tmpDir, err := os.MkdirTemp("", "catalog-index-")
	if err != nil {
		return "", fmt.Errorf("failed to create temp dir: %w", err)
	}

	// Fetch and extract OCI image
	if err := ociFetcher.Fetch(ctx, strings.TrimPrefix(image, "oci://"), tmpDir); err != nil {
		_ = os.RemoveAll(tmpDir)
		return "", fmt.Errorf("failed to fetch catalog index: %w", err)
	}
	return tmpDir, nil
}

// ExtractCatalogEntitiesFromDir copies catalog-entities from an extracted
// catalog index image into destDir/catalog-entities and prints the extracted
// YAML file count.
//
// The catalog-entities/extensions and catalog-entities/marketplace layouts are
// accepted the same way the TypeScript installer accepts them: the first one
// present wins and its contents are copied directly into catalog-entities
// (the extensions/marketplace level is dropped, not nested). A plain
// catalog-entities directory is accepted as a final fallback, matching the
// existing Go behavior for index images without subdirectory layouts.
func ExtractCatalogEntitiesFromDir(indexDir, destDir string) error {
	// Look for catalog-entities/extensions, catalog-entities/marketplace, then
	// a plain catalog-entities directory.
	var entitiesSrc string
	for _, layout := range []string{"extensions", "marketplace"} {
		dir := filepath.Join(indexDir, "catalog-entities", layout)
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			entitiesSrc = dir
			break
		}
	}
	if entitiesSrc == "" {
		if info, err := os.Stat(filepath.Join(indexDir, "catalog-entities")); err == nil && info.IsDir() {
			entitiesSrc = filepath.Join(indexDir, "catalog-entities")
		}
	}

	if entitiesSrc == "" {
		return fmt.Errorf("no catalog-entities found in %s", indexDir)
	}

	// Copy to destination
	entitiesDest := filepath.Join(destDir, "catalog-entities")
	_ = os.RemoveAll(entitiesDest) // Remove old if exists
	if err := os.MkdirAll(entitiesDest, 0755); err != nil {
		return err
	}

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

// ExtractCatalogEntities fetches an OCI catalog index image and extracts
// catalog-entities for the Extensions UI into destDir/catalog-entities. A missing
// catalog-entities directory is an error; callers decide whether that is fatal
// (the primary catalog) or a warning (optional extras).
func ExtractCatalogEntities(ctx context.Context,
	image, destDir string, ociOpts []fetcher.OCIOption) error {
	tmpDir, err := FetchCatalogIndex(ctx, image, ociOpts)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	return ExtractCatalogEntitiesFromDir(tmpDir, destDir)
}
