package installer

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/redhat-developer/rhdh-operator/pkg/fetcher"
)

func TestPluginName(t *testing.T) {
	tests := []struct {
		url      string
		expected string
	}{
		{"oci://quay.io/rhdh/backstage-plugin-foo@sha256:abc", "backstage-plugin-foo"},
		{"oci://quay.io/rhdh/backstage-plugin-foo:1.0.0", "backstage-plugin-foo"},
		{"oci://quay.io/rhdh/multi-plugin:1.0!plugin-a", "multi-plugin"},
		{"https://example.com/path/backstage-plugin-foo-1.0.0.tgz", "backstage-plugin-foo-1.0.0"},
		{"file:///absolute/path/my-plugin", "my-plugin"},
		{"file:relative/path/my-plugin", "my-plugin"},
		{"@backstage/plugin-foo@1.0.0", "plugin-foo"},
	}
	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			assert.Equal(t, tt.expected, PluginName(tt.url))
		})
	}
}

func TestReadPackages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "packages.txt")
	require.NoError(t, os.WriteFile(path, []byte(`
# comment
https://example.com/plugin-a.tgz sha512-abc

@scope/plugin-b@1.0.0
oci://quay.io/rhdh/plugin-c:1.0
`), 0644))

	packages, err := ReadPackages(path)
	require.NoError(t, err)
	require.Len(t, packages, 3)
	assert.Equal(t, Package{URL: "https://example.com/plugin-a.tgz", Integrity: "sha512-abc"}, packages[0])
	assert.Equal(t, Package{URL: "@scope/plugin-b@1.0.0"}, packages[1])
	assert.Equal(t, Package{URL: "oci://quay.io/rhdh/plugin-c:1.0"}, packages[2])
}

func TestReadPackagesMissingFile(t *testing.T) {
	_, err := ReadPackages(filepath.Join(t.TempDir(), "missing.txt"))
	assert.Error(t, err)
}

// TestInstallLocalPayloadAndReuse covers the install loop basics without any
// network access: a local payload installs under the name derived by
// PluginName, a repeat run reuses the existing nonempty directory, and the
// lock file is created and released.
func TestInstallLocalPayloadAndReuse(t *testing.T) {
	ctx := context.Background()

	src := filepath.Join(t.TempDir(), "my-plugin-src")
	require.NoError(t, os.MkdirAll(src, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(src, "package.json"), []byte(`{"name":"my-plugin"}`), 0644))

	packages := []Package{{URL: "file:" + src}}
	outputDir := t.TempDir()

	f := fetcher.New()

	require.NoError(t, Install(ctx, f, packages, outputDir, 2))

	payload := filepath.Join(outputDir, "my-plugin-src", "package.json")
	data, err := os.ReadFile(payload)
	require.NoError(t, err)
	assert.Contains(t, string(data), "my-plugin")

	assert.FileExists(t, filepath.Join(outputDir, "install-dynamic-plugins.lock"))

	// A second run reuses the existing nonempty directory.
	require.NoError(t, Install(ctx, f, packages, outputDir, 2))
}

// TestInstallFailsOnRequiredFetchError covers the failure semantics: a
// required package that cannot be fetched makes the whole run fail.
func TestInstallFailsOnRequiredFetchError(t *testing.T) {
	ctx := context.Background()

	packages := []Package{{URL: "file:" + filepath.Join(t.TempDir(), "does-not-exist")}}
	outputDir := t.TempDir()

	err := Install(ctx, fetcher.New(), packages, outputDir, 2)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "does-not-exist")
}
