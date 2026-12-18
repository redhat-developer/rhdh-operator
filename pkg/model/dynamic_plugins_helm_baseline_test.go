package model

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v2"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"

	"github.com/redhat-developer/rhdh-operator/api/v1alpha5"
	"github.com/redhat-developer/rhdh-operator/pkg/platform"
)

// Baseline fixtures shared with the Helm-facing CLI (cmd/install-dynamic-plugins).
// The golden files capture the Operator Go results for:
//   - an enabled OCI default (catalog, techdocs, scaffolder)
//   - a disabled OCI default re-enabled through a ref:// entry (kubernetes)
//   - pluginConfig fragments and their merge (deep merge, leaf overwrite)
//   - integrity data carried next to HTTP package URLs
//   - a tag-only override (techdocs:2.1.0) that keeps both package strings
//
// The same testdata files are used to verify that the CLI produces the same
// enabled packages and parsed plugin config as the model path.

func helmBaselineGoldenLines(t *testing.T, name string) []string {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name) // #nosec G304, path is constructed internally
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return lines
}

// TestHelmBaselineOperatorGoResults runs the baseline fixtures through the
// full model path with OPERATOR_DP_PROCESSING=true and checks the resulting
// packages.txt and merged plugin config against the golden files.
func TestHelmBaselineOperatorGoResults(t *testing.T) {
	t.Setenv(OperatorDPProcessingEnvVar, "true")

	bs := testDynamicPluginsBackstage.DeepCopy()

	kubernetesConfig, err := json.Marshal(map[string]interface{}{
		"kubernetes": map[string]interface{}{
			"enabled": true,
			"clusterLocatorMethods": []interface{}{
				map[string]interface{}{"type": "config"},
			},
		},
	})
	require.NoError(t, err)

	scaffolderConfig, err := json.Marshal(map[string]interface{}{
		"scaffolder": map[string]interface{}{
			"defaultAuthor": map[string]interface{}{"name": "operator"},
		},
	})
	require.NoError(t, err)

	bs.Spec.Application.DynamicPlugins = []v1alpha5.DynamicPluginConfig{
		{
			// Enable the disabled default via ref:// and add a config fragment.
			Package:      "ref://backstage-plugin-kubernetes",
			PluginConfig: &apiextensionsv1.JSON{Raw: kubernetesConfig},
		},
		{
			// Tag-only override: a distinct package string, so both the base
			// default and the override enter packages.txt.
			Package: "oci://quay.io/rhdh/backstage-plugin-techdocs:2.1.0",
		},
		{
			// Same package string as the default: replaces its pluginConfig
			// fragment wholesale, overwriting the conflicting leaf.
			Package:      "oci://quay.io/rhdh/backstage-plugin-scaffolder:3.0.0",
			PluginConfig: &apiextensionsv1.JSON{Raw: scaffolderConfig},
		},
	}

	testObj := createBackstageTest(*bs).withDefaultConfig(true).
		addToDefaultConfig("dynamic-plugins.yaml", "helm-go-baseline-defaults.yaml").
		addToDefaultConfig("deployment.yaml", "rhdh-deployment.yaml")

	model, err := InitObjects(context.TODO(), *bs, testObj.externalConfig, platform.Default, testObj.scheme)
	require.NoError(t, err)

	dpObj := model.GetRuntimeObject(DynamicPluginsKey).(*DynamicPlugins)
	require.NotNil(t, dpObj)
	require.NotNil(t, dpObj.enabledPluginsCM, "enabledPluginsCM should be created when OPERATOR_DP_PROCESSING=true")

	// Enabled packages with integrity data match the golden packages.txt
	// (order is not stable across runs: the merge result is a map).
	packagesData := dpObj.enabledPluginsCM.Data["packages.txt"]
	packagesLines := strings.Split(strings.TrimSpace(packagesData), "\n")
	for i := range packagesLines {
		packagesLines[i] = strings.TrimSpace(packagesLines[i])
	}
	assert.ElementsMatch(t, helmBaselineGoldenLines(t, "helm-go-baseline-packages.txt"), packagesLines)

	// Merged plugin config from the enabled plugins matches the golden config.
	appConfigObj := model.GetRuntimeObject(AppConfigKey).(*AppConfig)
	require.NotNil(t, appConfigObj)

	expectedName := DefaultMultiObjectName("appconfig", bs.Name, PluginsAppConfigName)
	var pluginsAppConfigData string
	found := false
	for _, obj := range appConfigObj.ConfigMaps.Items {
		cm, ok := obj.(*corev1.ConfigMap)
		if !ok {
			continue
		}
		if cm.Name == expectedName {
			pluginsAppConfigData = cm.Data[PluginsAppConfigFile]
			found = true
			break
		}
	}
	require.True(t, found, "plugins-appconfig ConfigMap should exist with name: "+expectedName)

	var actualConfig map[string]interface{}
	require.NoError(t, yaml.Unmarshal([]byte(pluginsAppConfigData), &actualConfig))

	goldenData, err := os.ReadFile("testdata/helm-go-baseline-app-config.yaml") // #nosec G304, path is constructed internally
	require.NoError(t, err)
	var goldenConfig map[string]interface{}
	require.NoError(t, yaml.Unmarshal(goldenData, &goldenConfig))

	// Compare normalized YAML dumps: the model path converts nested maps to
	// string-keyed maps while yaml.Unmarshal leaves interface-keyed maps.
	actualYaml, err := yaml.Marshal(actualConfig)
	require.NoError(t, err)
	goldenYaml, err := yaml.Marshal(goldenConfig)
	require.NoError(t, err)

	assert.Equal(t, string(goldenYaml), string(actualYaml),
		"parsed plugin config from the model path must match the golden baseline")
}

// TestHelmBaselineConflictingLeafMerge pins the Go config-merge semantics for
// conflicting leaves: fragments deep-merge across plugins and later fragments
// overwrite conflicting leaves (TypeScript rejects them instead).
func TestHelmBaselineConflictingLeafMerge(t *testing.T) {
	dst := map[string]interface{}{}
	mergePluginConfigs(dst, map[string]interface{}{
		"pluginA": map[string]interface{}{
			"nested": map[string]interface{}{"leaf": "first", "kept": "a"},
		},
	})
	mergePluginConfigs(dst, map[string]interface{}{
		"pluginA": map[string]interface{}{
			"nested": map[string]interface{}{"leaf": "second", "other": "b"},
		},
	})

	assert.Equal(t, map[string]interface{}{
		"pluginA": map[string]interface{}{
			"nested": map[string]interface{}{"leaf": "second", "kept": "a", "other": "b"},
		},
	}, dst, "conflicting leaves are overwritten, not rejected")
}

// TestHelmBaselineTagOnlyOverrideBothVersions pins the Go merge-key semantics:
// the full package string is the key, so a tag-only override does not replace
// the default; both versions are enabled and enter packages.txt.
func TestHelmBaselineTagOnlyOverrideBothVersions(t *testing.T) {
	t.Setenv(OperatorDPProcessingEnvVar, "true")

	base := `
plugins:
  - package: oci://quay.io/rhdh/backstage-plugin-techdocs:2.0.0
    enabled: true
`
	overlay := `
plugins:
  - package: oci://quay.io/rhdh/backstage-plugin-techdocs:2.1.0
`

	merged, err := MergePluginsData(base, overlay)
	require.NoError(t, err)

	var config DynaPluginsConfig
	require.NoError(t, yaml.Unmarshal([]byte(merged), &config))
	require.Len(t, config.Plugins, 2)

	enabled := []string{}
	for _, p := range config.Plugins {
		assert.False(t, p.IsDisabled())
		enabled = append(enabled, p.Package)
	}
	assert.ElementsMatch(t, []string{
		"oci://quay.io/rhdh/backstage-plugin-techdocs:2.0.0",
		"oci://quay.io/rhdh/backstage-plugin-techdocs:2.1.0",
	}, enabled)
}

// TestMergePluginsDataEnvDispatch verifies the model wrapper keeps mapping
// OPERATOR_DP_PROCESSING to the shared resolver's allowUnresolved flag.
func TestMergePluginsDataEnvDispatch(t *testing.T) {
	const base = `
plugins:
  - package: oci://quay.io/rhdh/plugin-a@sha256:abc123
    enabled: false
`
	const overlay = `
plugins:
  - package: ref://missing-included-plugin
    enabled: true
`

	t.Run("operator processing requires resolution", func(t *testing.T) {
		t.Setenv(OperatorDPProcessingEnvVar, "true")
		_, err := MergePluginsData(base, overlay)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "cannot resolve ref:// reference")
	})

	t.Run("installer mode defers to the script", func(t *testing.T) {
		t.Setenv(OperatorDPProcessingEnvVar, "false")
		merged, err := MergePluginsData(base, overlay)
		assert.NoError(t, err)
		assert.Contains(t, merged, "ref://missing-included-plugin")
	})
}
