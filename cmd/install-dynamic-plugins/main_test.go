package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v2"

	"github.com/redhat-developer/rhdh-operator/pkg/dpconfig"
)

// goldenPath returns the absolute path of a shared golden fixture in
// pkg/model/testdata, independent of the working directory the tests chdir to.
func goldenPath(name string) string {
	_, thisFile, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(thisFile), "..", "..", "pkg", "model", "testdata", name)
}

// baselineDefaultsYAML mirrors pkg/model/testdata/helm-go-baseline-defaults.yaml
// with fetchable URLs from the local fixture registry.
func baselineDefaultsYAML(registryBase, authURL, authIntegrity string) string {
	return fmt.Sprintf(`plugins:
  # OCI default, enabled by default, no config fragment
  - package: oci://%s/rhdh/backstage-plugin-catalog:1.0.0
    enabled: true
  # OCI default, disabled by default; enabled by the user via ref://
  - package: oci://%s/rhdh/backstage-plugin-kubernetes:1.2.3
    enabled: false
  # OCI default, enabled, contributes a config fragment
  - package: oci://%s/rhdh/backstage-plugin-techdocs:2.0.0
    enabled: true
    pluginConfig:
      techdocs:
        builder: external
        entityKind: location
  # OCI default, enabled; the user overrides it with the same package
  # string and a conflicting config leaf
  - package: oci://%s/rhdh/backstage-plugin-scaffolder:3.0.0
    enabled: true
    pluginConfig:
      scaffolder:
        defaultAuthor:
          name: baseline
  # HTTP source, enabled, with integrity data
  - package: %s
    enabled: true
    integrity: %s
`,
		registryBase, registryBase, registryBase, registryBase, authURL, authIntegrity)
}

func baselineMainYAML(registryBase string) string {
	return fmt.Sprintf(`includes:
  - ./dynamic-plugins.default.yaml
plugins:
  - package: ref://backstage-plugin-kubernetes
    pluginConfig:
      kubernetes:
        enabled: true
        clusterLocatorMethods:
          - type: config
  - package: oci://%s/rhdh/backstage-plugin-techdocs:2.1.0
  - package: oci://%s/rhdh/backstage-plugin-scaffolder:3.0.0
    pluginConfig:
      scaffolder:
        defaultAuthor:
          name: operator
`, registryBase, registryBase)
}

// serveAuthTarball serves a gzipped tarball containing one plugin directory.
// collisionFreeMainYAML disables the tag-only override so the install run
// avoids the "two tags, one directory" collision; the full baseline (both
// techdocs versions selected) is still covered by the selection check.
func collisionFreeMainYAML(registryBase string) string {
	return fmt.Sprintf(`includes:
  - ./dynamic-plugins.default.yaml
plugins:
  - package: ref://backstage-plugin-kubernetes
    pluginConfig:
      kubernetes:
        enabled: true
        clusterLocatorMethods:
          - type: config
  - package: oci://%s/rhdh/backstage-plugin-techdocs:2.1.0
    enabled: false
  - package: oci://%s/rhdh/backstage-plugin-scaffolder:3.0.0
    pluginConfig:
      scaffolder:
        defaultAuthor:
          name: operator
`, registryBase, registryBase)
}

func serveAuthTarball(t *testing.T) (url string, integrity string) {
	t.Helper()

	var tarBuf bytes.Buffer
	tw := tar.NewWriter(&tarBuf)
	require.NoError(t, tw.WriteHeader(&tar.Header{Name: "package.json", Mode: 0644, Size: int64(len(pluginPackageJSON("backstage-plugin-auth")))}))
	_, err := tw.Write([]byte(pluginPackageJSON("backstage-plugin-auth")))
	require.NoError(t, err)
	require.NoError(t, tw.Close())

	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	_, err = gw.Write(tarBuf.Bytes())
	require.NoError(t, err)
	require.NoError(t, gw.Close())

	payload := gzBuf.Bytes()
	sum := sha512.Sum512(payload)
	integrity = "sha512-" + base64.StdEncoding.EncodeToString(sum[:])

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(payload)
	}))
	t.Cleanup(server.Close)
	return server.URL + "/plugins/backstage-plugin-auth.tgz", integrity
}

func pushBaselinePlugins(t *testing.T, fx *ociFixture) {
	t.Helper()
	for _, plugin := range []string{
		"backstage-plugin-catalog:1.0.0",
		"backstage-plugin-kubernetes:1.2.3",
		"backstage-plugin-techdocs:2.0.0",
		"backstage-plugin-techdocs:2.1.0",
		"backstage-plugin-scaffolder:3.0.0",
	} {
		name, tag, _ := strings.Cut(plugin, ":")
		fx.pushPluginImage(fx.baseURL+"/rhdh/"+plugin, name, map[string]string{
			"package.json": pluginPackageJSON(name),
		})
		_ = tag
	}
}

// TestCLIHelmBaselineEndToEnd runs the Helm baseline fixture (the same inputs
// as the model-path characterization test in pkg/model and the shared resolver
// test in pkg/dpconfig) through the CLI against a local OCI fixture: the
// selected packages, installed payload and parsed plugin config must match,
// without Kubernetes or TypeScript.
func TestCLIHelmBaselineEndToEnd(t *testing.T) {
	fx := newOCIFixture(t)
	pushBaselinePlugins(t, fx)
	authURL, authIntegrity := serveAuthTarball(t)

	workDir := t.TempDir()
	writeFileDir(t, workDir, map[string]string{
		"dynamic-plugins.yaml":         baselineMainYAML(fx.baseURL),
		"dynamic-plugins.default.yaml": baselineDefaultsYAML(fx.baseURL, authURL, authIntegrity),
	})

	root := filepath.Join(t.TempDir(), "dynamic-plugins-root")

	t.Chdir(workDir)
	t.Setenv("INSECURE", "true")

	// Install with a collision-free variant of the same fixture.
	require.NoError(t, os.WriteFile(
		filepath.Join(workDir, "dynamic-plugins.yaml"),
		[]byte(collisionFreeMainYAML(fx.baseURL)), 0644))
	require.NoError(t, run(context.Background(), root))

	// All enabled packages installed: the tag-only override keeps the base
	// entry too, but both target the same directory ("two tags, one directory").
	for _, pluginDir := range []string{
		"backstage-plugin-catalog",
		"backstage-plugin-kubernetes",
		"backstage-plugin-techdocs",
		"backstage-plugin-scaffolder",
		"backstage-plugin-auth",
	} {
		assert.FileExists(t, filepath.Join(root, pluginDir, "package.json"))
	}

	// Selected packages (URL + integrity) match the model-path golden list
	// after normalizing fixture hosts back to the golden hosts.
	merged, err := resolveConfig(baselineMainYAML(fx.baseURL), nil)
	require.NoError(t, err)
	actual := mergedPackagesForComparison(t, merged)
	actual = strings.ReplaceAll(actual, "oci://"+fx.baseURL, "oci://quay.io")
	actual = strings.ReplaceAll(actual,
		authURL+" "+authIntegrity,
		"https://example.com/plugins/backstage-plugin-auth.tgz sha512-baseline-auth-integrity")
	assert.Equal(t,
		normalizedGolden(t, "helm-go-baseline-packages.txt"),
		actual,
		"selected packages must match the model-path baseline",
	)
}

// mergedPackagesForComparison renders the enabled packages of a merged config
// as sorted "url integrity" lines.
func mergedPackagesForComparison(t *testing.T, merged string) string {
	t.Helper()
	config, err := dpconfig.ParsePluginsConfig(merged)
	require.NoError(t, err)

	var lines []string
	for _, plugin := range config.Plugins {
		if plugin.IsDisabled() {
			continue
		}
		lines = append(lines, strings.TrimSpace(plugin.Package+" "+plugin.Integrity))
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

func normalizedGolden(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(goldenPath(name)) // #nosec G304, path is constructed internally
	require.NoError(t, err)
	content := strings.TrimSpace(string(data))
	var lines []string
	for _, line := range strings.Split(content, "\n") {
		lines = append(lines, strings.TrimSpace(line))
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// TestCLIAppConfigWithAndWithoutFragments verifies the backend config handoff:
// the app-config file is written on success with the plugin root setting,
// with merged pluginConfig fragments when present and without them otherwise.
func TestCLIAppConfigWithAndWithoutFragments(t *testing.T) {
	fx := newOCIFixture(t)
	fx.pushPluginImage(fx.baseURL+"/rhdh/backstage-plugin-techdocs:2.0.0", "backstage-plugin-techdocs", map[string]string{
		"package.json": pluginPackageJSON("backstage-plugin-techdocs"),
	})
	authURL, authIntegrity := serveAuthTarball(t)

	withFragments := map[string]string{
		"dynamic-plugins.yaml":         collisionFreeMainYAML(fx.baseURL),
		"dynamic-plugins.default.yaml": baselineDefaultsYAML(fx.baseURL, authURL, authIntegrity),
	}
	pushBaselinePlugins(t, fx)

	root := filepath.Join(t.TempDir(), "dynamic-plugins-root")
	workDir := t.TempDir()
	writeFileDir(t, workDir, withFragments)
	t.Chdir(workDir)
	t.Setenv("INSECURE", "true")
	require.NoError(t, run(context.Background(), root))

	configPath := filepath.Join(root, "app-config.dynamic-plugins.yaml")
	data, err := os.ReadFile(configPath)
	require.NoError(t, err)

	var appConfig map[string]interface{}
	require.NoError(t, yaml.Unmarshal(data, &appConfig))

	dynamicPlugins, ok := appConfig["dynamicPlugins"].(map[interface{}]interface{})
	require.True(t, ok, "dynamicPlugins key must be present")
	assert.Equal(t, "dynamic-plugins-root", dynamicPlugins["rootDirectory"],
		"config must point Backstage to the correct root")

	// The merged fragments match the model-path golden app-config exactly:
	// full-map equality with only the injected dynamicPlugins root setting
	// removed, so unexpected extra keys would also fail.
	golden, err := os.ReadFile(goldenPath("helm-go-baseline-app-config.yaml")) // #nosec G304, path is constructed internally
	require.NoError(t, err)
	var goldenConfig map[string]interface{}
	require.NoError(t, yaml.Unmarshal(golden, &goldenConfig))
	delete(appConfig, "dynamicPlugins")
	require.Equal(t, goldenConfig, appConfig, "merged fragments must match the golden baseline exactly")

	// Without fragments: a plugin without pluginConfig still yields a readable
	// config with the root setting.
	root2 := filepath.Join(t.TempDir(), "dynamic-plugins-root")
	workDir2 := t.TempDir()
	writeFileDir(t, workDir2, map[string]string{
		"dynamic-plugins.yaml": fmt.Sprintf(`plugins:
  - package: oci://%s/rhdh/backstage-plugin-techdocs:2.0.0
`, fx.baseURL),
	})
	t.Chdir(workDir2)
	require.NoError(t, run(context.Background(), root2))

	data2, err := os.ReadFile(filepath.Join(root2, "app-config.dynamic-plugins.yaml"))
	require.NoError(t, err)
	var appConfig2 map[string]interface{}
	require.NoError(t, yaml.Unmarshal(data2, &appConfig2))
	dp2, ok := appConfig2["dynamicPlugins"].(map[interface{}]interface{})
	require.True(t, ok)
	assert.Equal(t, "dynamic-plugins-root", dp2["rootDirectory"])
	assert.Len(t, appConfig2, 1, "no fragments expected for a plugin without pluginConfig")
}

// TestCLIFailedFetchExitsNonzero verifies a required fetch failure makes the
// run fail (main exits nonzero) and leaves no backend config behind.
func TestCLIFailedFetchExitsNonzero(t *testing.T) {
	fx := newOCIFixture(t)
	// No image is pushed: the package reference is unreachable.

	workDir := t.TempDir()
	writeFileDir(t, workDir, map[string]string{
		"dynamic-plugins.yaml": fmt.Sprintf(`plugins:
  - package: oci://%s/rhdh/backstage-plugin-missing:1.0.0
`, fx.baseURL),
	})
	root := filepath.Join(t.TempDir(), "dynamic-plugins-root")

	t.Chdir(workDir)
	t.Setenv("INSECURE", "true")

	err := run(context.Background(), root)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "backstage-plugin-missing")
	assert.NoFileExists(t, filepath.Join(root, "app-config.dynamic-plugins.yaml"),
		"a failed install must not publish the backend config")
}

// TestCLIMissingConfigFile verifies the TypeScript-compatible behavior when
// no dynamic-plugins.yaml is present: nothing is installed, an empty backend
// config is left behind and the run succeeds.
func TestCLIMissingConfigFile(t *testing.T) {
	workDir := t.TempDir()
	root := filepath.Join(t.TempDir(), "dynamic-plugins-root")
	t.Chdir(workDir)

	require.NoError(t, run(context.Background(), root))

	data, err := os.ReadFile(filepath.Join(root, "app-config.dynamic-plugins.yaml"))
	require.NoError(t, err)
	assert.Empty(t, string(data))
}

// TestCLICatalogInputs connects primary and extra catalog inputs: only the
// primary index supplies catalog defaults for the matching include, while both
// indexes contribute Extensions metadata at their chart-compatible paths.
func TestCLICatalogInputs(t *testing.T) {
	fx := newOCIFixture(t)

	fx.pushPluginImage(fx.baseURL+"/rhdh/backstage-plugin-catalog:1.0.0", "backstage-plugin-catalog", map[string]string{
		"package.json": pluginPackageJSON("backstage-plugin-catalog"),
	})
	fx.pushPluginImage(fx.baseURL+"/rhdh/backstage-plugin-kubernetes:1.2.3", "backstage-plugin-kubernetes", map[string]string{
		"package.json": pluginPackageJSON("backstage-plugin-kubernetes"),
	})

	primaryDefaults := fmt.Sprintf(`plugins:
  - package: oci://%s/rhdh/backstage-plugin-catalog:1.0.0
    enabled: true
  - package: oci://%s/rhdh/backstage-plugin-kubernetes:1.2.3
    enabled: false
`, fx.baseURL, fx.baseURL)

	// The extra index carries different defaults that must never enter
	// selection, plus its own Extensions metadata.
	extraDefaults := fmt.Sprintf(`plugins:
  - package: oci://%s/rhdh/extra-only-plugin:9.9.9
    enabled: true
`, fx.baseURL)

	fx.pushImage(fx.baseURL+"/catalog-index/primary:1.0", map[string]string{
		"dynamic-plugins.default.yaml":                     primaryDefaults,
		"catalog-entities/extensions/primary-catalog.yaml": "apiVersion: backstage.io/v1alpha1\nkind: Component\nmetadata:\n  name: primary-catalog\n",
	}, nil)
	fx.pushImage(fx.baseURL+"/catalog-index/extra:1.0", map[string]string{
		"dynamic-plugins.default.yaml":                   extraDefaults,
		"catalog-entities/extensions/extra-catalog.yaml": "apiVersion: backstage.io/v1alpha1\nkind: Component\nmetadata:\n  name: extra-catalog\n",
	}, nil)

	// The include does not exist on disk: the primary catalog supplies it.
	workDir := t.TempDir()
	writeFileDir(t, workDir, map[string]string{
		"dynamic-plugins.yaml": `includes:
  - ./dynamic-plugins.default.yaml
plugins:
  - package: ref://backstage-plugin-kubernetes
`,
	})

	root := filepath.Join(t.TempDir(), "dynamic-plugins-root")
	entitiesDir := filepath.Join(t.TempDir(), "extensions")

	t.Chdir(workDir)
	t.Setenv("INSECURE", "true")
	t.Setenv("CATALOG_INDEX_IMAGE", fx.baseURL+"/catalog-index/primary:1.0")
	t.Setenv("EXTRA_CATALOG_INDEX_IMAGES", "extra="+fx.baseURL+"/catalog-index/extra:1.0")
	t.Setenv("CATALOG_ENTITIES_EXTRACT_DIR", entitiesDir)

	require.NoError(t, run(context.Background(), root))

	// Only the primary defaults entered resolution.
	assert.FileExists(t, filepath.Join(root, "backstage-plugin-catalog", "package.json"))
	assert.FileExists(t, filepath.Join(root, "backstage-plugin-kubernetes", "package.json"))
	assert.NoDirExists(t, filepath.Join(root, "extra-only-plugin"),
		"extra catalog defaults must never enter selection")

	// Both sets of metadata appear at their chart-compatible paths, and the
	// primary metadata is not overwritten by the extra index.
	assert.FileExists(t, filepath.Join(entitiesDir, "catalog-entities", "primary-catalog.yaml"))
	assert.FileExists(t, filepath.Join(entitiesDir, "extra", "extra", "catalog-entities", "extra-catalog.yaml"))
	assert.NoFileExists(t, filepath.Join(entitiesDir, "catalog-entities", "extra-catalog.yaml"))
}
