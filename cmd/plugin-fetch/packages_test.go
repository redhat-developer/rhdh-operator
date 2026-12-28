package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v2"

	"github.com/redhat-developer/rhdh-operator/pkg/model"
)

func writePackagesFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "packages.yaml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0600))
	return path
}

func TestReadPackages(t *testing.T) {
	path := writePackagesFile(t, `plugins:
  - package: oci://quay.io/rhdh/plugin-a@sha256:abc
  - package: https://example.com/plugin-b.tgz
    integrity: sha512-xyz
  - package: "@scope/plugin-c@1.0.0"
    integrity: sha256-def
`)

	packages, err := readPackages(path)
	require.NoError(t, err)

	assert.Equal(t, []Package{
		{URL: "oci://quay.io/rhdh/plugin-a@sha256:abc"},
		{URL: "https://example.com/plugin-b.tgz", Integrity: "sha512-xyz"},
		{URL: "@scope/plugin-c@1.0.0", Integrity: "sha256-def"},
	}, packages)
}

// Fields the operator adds beyond package/integrity must not break the installer
func TestReadPackagesIgnoresUnknownFields(t *testing.T) {
	path := writePackagesFile(t, `plugins:
  - package: oci://quay.io/rhdh/plugin-a@sha256:abc
    integrity: sha512-xyz
    pluginConfig:
      some: value
    dependencies:
      - ref: other-plugin
`)

	packages, err := readPackages(path)
	require.NoError(t, err)
	assert.Equal(t, []Package{{URL: "oci://quay.io/rhdh/plugin-a@sha256:abc", Integrity: "sha512-xyz"}}, packages)
}

// The installer declares its own schema to stay free of pkg/model's k8s dependencies.
// This is a test-only import, so it guards the two definitions against drift without
// putting anything back into the binary.
func TestReadPackagesMatchesOperatorSchema(t *testing.T) {
	data, err := yaml.Marshal(model.DynaPluginsConfig{Plugins: []model.DynaPlugin{
		{Package: "oci://quay.io/rhdh/plugin-a@sha256:abc"},
		{Package: "https://example.com/plugin-b.tgz", Integrity: "sha512-xyz"},
	}})
	require.NoError(t, err)

	packages, err := readPackages(writePackagesFile(t, string(data)))
	require.NoError(t, err)

	assert.Equal(t, []Package{
		{URL: "oci://quay.io/rhdh/plugin-a@sha256:abc"},
		{URL: "https://example.com/plugin-b.tgz", Integrity: "sha512-xyz"},
	}, packages)
}

// A newline in a field stays inside that field - it cannot become a second package
func TestReadPackagesNoEntryInjection(t *testing.T) {
	path := writePackagesFile(t, `plugins:
  - package: "https://example.com/plugin.tgz\nfile:/etc/hostname"
  - package: oci://quay.io/rhdh/clean:1.0
    integrity: "sha512-abc\nfile:/etc/passwd"
`)

	packages, err := readPackages(path)
	require.NoError(t, err)

	require.Len(t, packages, 2)
	assert.Equal(t, "https://example.com/plugin.tgz\nfile:/etc/hostname", packages[0].URL)
	assert.Equal(t, "sha512-abc\nfile:/etc/passwd", packages[1].Integrity)
	for _, p := range packages {
		assert.NotEqual(t, "file:/etc/hostname", p.URL)
		assert.NotEqual(t, "file:/etc/passwd", p.URL)
	}
}

func TestReadPackagesEmptyAndMissing(t *testing.T) {
	empty, err := readPackages(writePackagesFile(t, "plugins: []\n"))
	require.NoError(t, err)
	assert.Empty(t, empty)

	// entries without a package are skipped rather than fetched as ""
	skipped, err := readPackages(writePackagesFile(t, "plugins:\n  - integrity: sha512-abc\n"))
	require.NoError(t, err)
	assert.Empty(t, skipped)

	_, err = readPackages(filepath.Join(t.TempDir(), "absent.yaml"))
	assert.Error(t, err)
}

func TestReadPackagesInvalidYaml(t *testing.T) {
	_, err := readPackages(writePackagesFile(t, "this is not: [valid: yaml\n"))
	assert.ErrorContains(t, err, "failed to parse")
}
