package dpconfig

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v2"
)

// The baseline fixtures live in pkg/model/testdata and are shared with the
// model-path characterization test (TestHelmBaselineOperatorGoResults) and the
// CLI tests (cmd/install-dynamic-plugins). This test runs the same fixtures
// through the shared resolver/merger directly, with operator-style strict
// reference resolution, and checks the same golden expectations.
const baselineDefaultsPath = "../model/testdata/helm-go-baseline-defaults.yaml"

const helmBaselineUserConfig = `
plugins:
  - package: ref://backstage-plugin-kubernetes
    pluginConfig:
      kubernetes:
        enabled: true
        clusterLocatorMethods:
          - type: config
  - package: oci://quay.io/rhdh/backstage-plugin-techdocs:2.1.0
  - package: oci://quay.io/rhdh/backstage-plugin-scaffolder:3.0.0
    pluginConfig:
      scaffolder:
        defaultAuthor:
          name: operator
`

func helmBaselineDefaults(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(baselineDefaultsPath) // #nosec G304, fixed test path
	require.NoError(t, err)

	var cm struct {
		Data map[string]string `yaml:"data"`
	}
	require.NoError(t, yaml.Unmarshal(data, &cm))
	require.Contains(t, cm.Data, "dynamic-plugins.yaml")
	return cm.Data["dynamic-plugins.yaml"]
}

func helmBaselineGoldenLines(t *testing.T, name string) []string {
	t.Helper()
	data, err := os.ReadFile("../model/testdata/" + name) // #nosec G304, fixed test path
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return lines
}

func TestHelmBaselineSharedResolverResults(t *testing.T) {
	merged, err := MergePluginsData(helmBaselineDefaults(t), helmBaselineUserConfig, false)
	require.NoError(t, err)

	config, err := ParsePluginsConfig(merged)
	require.NoError(t, err)

	// Enabled packages with integrity data, matching the golden packages.txt.
	var packageLines []string
	var mergedConfig map[string]interface{} = map[string]interface{}{}
	for _, plugin := range config.Plugins {
		if plugin.IsDisabled() {
			continue
		}
		packageLines = append(packageLines, strings.TrimSpace(plugin.Package+" "+plugin.Integrity))
		MergePluginConfigs(mergedConfig, plugin.PluginConfig)
	}
	assert.ElementsMatch(t, helmBaselineGoldenLines(t, "helm-go-baseline-packages.txt"), packageLines)

	// Merged plugin config, matching the golden app-config.
	goldenData, err := os.ReadFile("../model/testdata/helm-go-baseline-app-config.yaml") // #nosec G304, fixed test path
	require.NoError(t, err)
	var goldenConfig map[string]interface{}
	require.NoError(t, yaml.Unmarshal(goldenData, &goldenConfig))

	actualYaml, err := yaml.Marshal(mergedConfig)
	require.NoError(t, err)
	goldenYaml, err := yaml.Marshal(goldenConfig)
	require.NoError(t, err)
	assert.Equal(t, string(goldenYaml), string(actualYaml))
}
