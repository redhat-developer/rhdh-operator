package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestImageRefToSubdirectory pins the TypeScript installer's subdirectory
// naming (catalog-index.ts imageRefToSubdirectory): '/', ':' and '@' in the
// whole image reference become '_', so identifiers are stable across
// installers and two tags of the same repository stay distinct.
func TestImageRefToSubdirectory(t *testing.T) {
	assert.Equal(t, "quay.io_rhdh_extra-catalog_1.0",
		imageRefToSubdirectory("quay.io/rhdh/extra-catalog:1.0"))
	assert.Equal(t, "quay.io_rhdh_extra-catalog_2.0",
		imageRefToSubdirectory("quay.io/rhdh/extra-catalog:2.0"))
	assert.Equal(t, "quay.io_rhdh_extra-catalog_sha256_abc",
		imageRefToSubdirectory("quay.io/rhdh/extra-catalog@sha256:abc"))
	// Same repository, different tags and digests must not collapse.
	assert.NotEqual(t,
		imageRefToSubdirectory("repo/img:1.0"),
		imageRefToSubdirectory("repo/img:2.0"))
}

// TestParseExtraCatalogIndexImages covers entry parsing: bare refs derive
// TypeScript-identical subdirectory names, explicit names are used as-is,
// order is preserved, duplicates and invalid entries warn and are
// skipped/overwritten without stopping the run.
func TestParseExtraCatalogIndexImages(t *testing.T) {
	entries := parseExtraCatalogIndexImages(
		"quay.io/rhdh/extra:1.0, named=quay.io/rhdh/other:2.0 , ,quay.io/rhdh/extra:2.0, =missing-ref, bad/../name=quay.io/x:1")
	// The empty entry, empty-ref entry and unsafe-name entry are skipped.
	require.Len(t, entries, 3)

	assert.Equal(t, extraCatalogIndex{
		Name:  "quay.io_rhdh_extra_1.0",
		Image: "quay.io/rhdh/extra:1.0",
	}, entries[0])
	assert.Equal(t, extraCatalogIndex{
		Name:  "named",
		Image: "quay.io/rhdh/other:2.0",
	}, entries[1])
	assert.Equal(t, extraCatalogIndex{
		Name:  "quay.io_rhdh_extra_2.0",
		Image: "quay.io/rhdh/extra:2.0",
	}, entries[2])
	// Duplicate explicit names keep both entries in order (the later one
	// overwrites the earlier one's metadata directory).
	dupes := parseExtraCatalogIndexImages("a=img:1, a=img:2")
	require.Len(t, dupes, 2)
	assert.Equal(t, "a", dupes[0].Name)
	assert.Equal(t, "a", dupes[1].Name)
	assert.Equal(t, "img:2", dupes[1].Image)
}

// TestCLICatalogBareRefsAndMarketplace verifies the Helm catalog mapping end
// to end: a primary index with the marketplace layout still yields Extensions
// metadata at <entitiesDir>/catalog-entities, bare extra-index refs produce
// TypeScript-identical subdirectory names, and two tags of the same
// repository keep both metadata sets without overwriting each other.
func TestCLICatalogBareRefsAndMarketplace(t *testing.T) {
	fx := newOCIFixture(t)

	// Primary index ships only the catalog-entities/marketplace layout.
	fx.pushImage(fx.baseURL+"/catalog-index/primary:1.0", map[string]string{
		"dynamic-plugins.default.yaml":                          "plugins: []\n",
		"catalog-entities/marketplace/primary-marketplace.yaml": "apiVersion: backstage.io/v1alpha1\nkind: Location\nmetadata:\n  name: primary-marketplace\n",
	}, nil)

	// Two bare refs of the same repository with different tags, one using the
	// marketplace layout and one the extensions layout.
	fx.pushImage(fx.baseURL+"/catalog-index/shared:1.0", map[string]string{
		"catalog-entities/marketplace/shared-v1.yaml": "apiVersion: backstage.io/v1alpha1\nkind: Location\nmetadata:\n  name: shared-v1\n",
	}, nil)
	fx.pushImage(fx.baseURL+"/catalog-index/shared:2.0", map[string]string{
		"catalog-entities/extensions/shared-v2.yaml": "apiVersion: backstage.io/v1alpha1\nkind: Location\nmetadata:\n  name: shared-v2\n",
	}, nil)

	workDir := t.TempDir()
	writeFileDir(t, workDir, map[string]string{
		"dynamic-plugins.yaml": "plugins: []\n",
	})
	root := filepath.Join(t.TempDir(), "dynamic-plugins-root")
	entitiesDir := filepath.Join(t.TempDir(), "extensions")

	t.Chdir(workDir)
	t.Setenv("INSECURE", "true")
	t.Setenv("CATALOG_INDEX_IMAGE", fx.baseURL+"/catalog-index/primary:1.0")
	t.Setenv("EXTRA_CATALOG_INDEX_IMAGES", strings.Join([]string{
		fx.baseURL + "/catalog-index/shared:1.0",
		fx.baseURL + "/catalog-index/shared:2.0",
	}, ","))
	t.Setenv("CATALOG_ENTITIES_EXTRACT_DIR", entitiesDir)

	require.NoError(t, run(context.Background(), root))

	// Primary marketplace layout lands at the Extensions-consumed path, with
	// the marketplace level dropped, not nested.
	assert.FileExists(t, filepath.Join(entitiesDir, "catalog-entities", "primary-marketplace.yaml"))
	assert.NoFileExists(t, filepath.Join(entitiesDir, "catalog-entities", "marketplace", "primary-marketplace.yaml"))

	// Bare refs derive TypeScript-identical subdirectory names; both tags
	// remain distinct and neither metadata set overwrites the other.
	nameV1 := imageRefToSubdirectory(fx.baseURL + "/catalog-index/shared:1.0")
	nameV2 := imageRefToSubdirectory(fx.baseURL + "/catalog-index/shared:2.0")
	assert.NotEqual(t, nameV1, nameV2)
	assert.True(t, strings.HasPrefix(nameV1, "127.0.0.1_"), "bare-ref names mangle the whole reference: %s", nameV1)
	assert.FileExists(t, filepath.Join(entitiesDir, "extra", nameV1, "catalog-entities", "shared-v1.yaml"))
	assert.FileExists(t, filepath.Join(entitiesDir, "extra", nameV2, "catalog-entities", "shared-v2.yaml"))
}
