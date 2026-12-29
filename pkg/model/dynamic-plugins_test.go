package model

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/redhat-developer/rhdh-operator/pkg/platform"

	"gopkg.in/yaml.v2"

	"github.com/redhat-developer/rhdh-operator/pkg/utils"

	"k8s.io/utils/ptr"

	"github.com/redhat-developer/rhdh-operator/api"
	"github.com/redhat-developer/rhdh-operator/api/v1alpha5"

	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/stretchr/testify/assert"
)

var testDynamicPluginsBackstage = api.Backstage{
	ObjectMeta: metav1.ObjectMeta{
		Name:      "bs",
		Namespace: "ns123",
	},
	Spec: api.BackstageSpec{
		Database: &api.Database{
			EnableLocalDb: ptr.To(false),
		},
		Application: &api.Application{},
	},
}

func TestDynamicPluginsValidationFailed(t *testing.T) {

	bs := testDynamicPluginsBackstage.DeepCopy()

	testObj := createBackstageTest(*bs).withDefaultConfig(true).
		addToDefaultConfig("dynamic-plugins.yaml", "raw-dynamic-plugins.yaml")

	_, err := InitObjects(context.TODO(), *bs, testObj.externalConfig, platform.Default, testObj.scheme)

	// "failed object validation, reason: failed to find initContainer named install-dynamic-plugins")
	assert.Error(t, err)

}

func TestDynamicPluginsInvalidKeyName(t *testing.T) {
	bs := testDynamicPluginsBackstage.DeepCopy()

	bs.Spec.Application.DynamicPluginsConfigMapName = "dplugin"

	testObj := createBackstageTest(*bs).withDefaultConfig(true).
		addToDefaultConfig("dynamic-plugins.yaml", "raw-dynamic-plugins.yaml").
		addToDefaultConfig("deployment.yaml", "rhdh-deployment.yaml")

	testObj.externalConfig.DynamicPlugins = corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "dplugin"},
		Data:       map[string]string{"WrongKeyName.yml": "tt"},
	}

	_, err := InitObjects(context.TODO(), *bs, testObj.externalConfig, platform.Default, testObj.scheme)

	assert.Error(t, err)
	// assert.Contains(t, err.Error(), "expects exactly one Data key named 'dynamic-plugins.yaml'")
	assert.Contains(t, err.Error(), "dynamic plugin configMap expects 'dynamic-plugins.yaml' Data key")

}

// RHDH specific test
func TestDefaultDynamicPlugins(t *testing.T) {

	bs := testDynamicPluginsBackstage.DeepCopy()

	testObj := createBackstageTest(*bs).withDefaultConfig(true).
		addToDefaultConfig("dynamic-plugins.yaml", "raw-dynamic-plugins.yaml").
		addToDefaultConfig("deployment.yaml", "rhdh-deployment.yaml")

	model, err := InitObjects(context.TODO(), *bs, testObj.externalConfig, platform.Default, testObj.scheme)

	assert.NoError(t, err)
	assert.NotNil(t, model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment))
	// dynamic-plugins-root
	// dynamic-plugins-npmrc
	// dynamic-plugins-auth
	// vol-default-dynamic-plugins
	assert.Equal(t, 4, len(model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment).podSpec().Volumes))

	ic := initContainer(model)
	assert.NotNil(t, ic)
	// dynamic-plugins-root
	// dynamic-plugins-npmrc
	// dynamic-plugins-auth
	// vol-default-dynamic-plugins
	assert.Equal(t, 4, len(ic.VolumeMounts))

	deps, err := model.GetRuntimeObject(DynamicPluginsKey).(*DynamicPlugins).Dependencies()
	assert.NoError(t, err)
	assert.Equal(t, 0, len(deps))

}

func TestDefaultAndSpecifiedDynamicPlugins(t *testing.T) {

	bs := testDynamicPluginsBackstage.DeepCopy()
	bs.Spec.Application.DynamicPluginsConfigMapName = "dplugin"

	testObj := createBackstageTest(*bs).withDefaultConfig(true).
		addToDefaultConfig("dynamic-plugins.yaml", "raw-dynamic-plugins.yaml").
		addToDefaultConfig("deployment.yaml", "rhdh-deployment.yaml")

	testObj.externalConfig.DynamicPlugins = corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "dplugin"},
		Data:       map[string]string{DynamicPluginsFile: "dynamic-plugins.yaml: | \n plugins: []"},
	}

	model, err := InitObjects(context.TODO(), *bs, testObj.externalConfig, platform.Default, testObj.scheme)

	assert.NoError(t, err)
	assert.NotNil(t, model)

	ic := initContainer(model)
	assert.NotNil(t, ic)
	// dynamic-plugins-root
	// dynamic-plugins-npmrc
	// dynamic-plugins-auth
	// vol-dplugin
	assert.Equal(t, 4, len(ic.VolumeMounts))
	assert.Equal(t, utils.GenerateVolumeNameFromCmOrSecret(DynamicPluginsDefaultName(bs.Name)), ic.VolumeMounts[3].Name)

	deps, err := model.GetRuntimeObject(DynamicPluginsKey).(*DynamicPlugins).Dependencies()
	assert.NoError(t, err)
	assert.Equal(t, 0, len(deps))
}

func TestSpecifiedOnlyDynamicPlugins(t *testing.T) {

	bs := testDynamicPluginsBackstage.DeepCopy()
	bs.Spec.Application.DynamicPluginsConfigMapName = "dplugin"

	testObj := createBackstageTest(*bs).withDefaultConfig(true).
		addToDefaultConfig("deployment.yaml", "rhdh-deployment.yaml")

	testObj.externalConfig.DynamicPlugins = corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "dplugin"},
		Data:       map[string]string{DynamicPluginsFile: "dynamic-plugins.yaml: | \n plugins: []"},
	}

	model, err := InitObjects(context.TODO(), *bs, testObj.externalConfig, platform.Default, testObj.scheme)

	assert.NoError(t, err)
	assert.NotNil(t, model)

	ic := initContainer(model)
	assert.NotNil(t, ic)
	// dynamic-plugins-root
	// dynamic-plugins-npmrc
	// dynamic-plugins-auth
	// backstage-dynamic-plugins-{name} (operator-managed ConfigMap with user's data)
	assert.Equal(t, 4, len(ic.VolumeMounts))
	assert.Equal(t, utils.GenerateVolumeNameFromCmOrSecret(DynamicPluginsDefaultName(bs.Name)), ic.VolumeMounts[3].Name)

	deps, err := model.GetRuntimeObject(DynamicPluginsKey).(*DynamicPlugins).Dependencies()
	assert.NoError(t, err)
	assert.Equal(t, 0, len(deps))
}

func TestDynamicPluginsFailOnArbitraryDepl(t *testing.T) {

	bs := testDynamicPluginsBackstage.DeepCopy()
	// bs.Spec.Application.DynamicPluginsConfigMapName = "dplugin"

	testObj := createBackstageTest(*bs).withDefaultConfig(true).
		addToDefaultConfig("dynamic-plugins.yaml", "raw-dynamic-plugins.yaml")

	_, err := InitObjects(context.TODO(), *bs, testObj.externalConfig, platform.Default, testObj.scheme)

	assert.Error(t, err)
}

func TestNotConfiguredDPsNotInTheModel(t *testing.T) {

	bs := testDynamicPluginsBackstage.DeepCopy()
	assert.Empty(t, bs.Spec.Application.DynamicPluginsConfigMapName)

	testObj := createBackstageTest(*bs).withDefaultConfig(true)

	m, err := InitObjects(context.TODO(), *bs, testObj.externalConfig, platform.Default, testObj.scheme)

	assert.NoError(t, err)
	// DynamicPlugins should not be returned when not configured
	dpObj := m.GetRuntimeObject(DynamicPluginsKey)
	assert.Nil(t, dpObj, "DynamicPlugins should not be returned when not configured")
}

func TestWithDynamicPluginsDeps(t *testing.T) {

	bs := testDynamicPluginsBackstage.DeepCopy()
	bs.Spec.Application.DynamicPluginsConfigMapName = "dplugin"

	testObj := createBackstageTest(*bs).withDefaultConfig(true).
		addToDefaultConfig("dynamic-plugins.yaml", "raw-dynamic-plugins.yaml").
		addToDefaultConfig("deployment.yaml", "rhdh-deployment.yaml")

	yamlData := `"dynamic-plugins.yaml": |
plugins:
  - package: "./plugin-a"
    disabled: false
    dependencies:
      - ref: "dependency-1"
      - ref: "dependency-2"
`

	testObj.externalConfig.DynamicPlugins = corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "dplugin"},
		Data:       map[string]string{DynamicPluginsFile: yamlData},
	}

	model, err := InitObjects(context.TODO(), *bs, testObj.externalConfig, platform.Default, testObj.scheme)

	assert.NoError(t, err)
	assert.NotNil(t, model)

	// dependencies from external config
	//  - ref: "dependency-1"
	//  - ref: "dependency-2"
	deps, err := model.GetRuntimeObject(DynamicPluginsKey).(*DynamicPlugins).Dependencies()
	assert.NoError(t, err)
	assert.Equal(t, 2, len(deps))

	depends, err := (model.GetRuntimeObject(DynamicPluginsKey)).(*DynamicPlugins).Dependencies()
	assert.NoError(t, err)
	assert.Equal(t, 2, len(depends))

}

func initContainer(model *BackstageModel) *corev1.Container {
	for _, v := range model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment).podSpec().InitContainers {
		if v.Name == dynamicPluginInitContainerName {
			return &v
		}
	}
	return nil
}

// TestCatalogIndexImageFromDefaultConfig verifies that the operator sets CATALOG_INDEX_IMAGE
// on the install-dynamic-plugins init container from the default config by default
func TestCatalogIndexImageFromDefaultConfig(t *testing.T) {
	bs := testDynamicPluginsBackstage.DeepCopy()

	testObj := createBackstageTest(*bs).withDefaultConfig(true).
		addToDefaultConfig("dynamic-plugins.yaml", "raw-dynamic-plugins.yaml").
		addToDefaultConfig("deployment.yaml", "rhdh-deployment.yaml")

	model, err := InitObjects(context.TODO(), *bs, testObj.externalConfig, platform.Default, testObj.scheme)
	assert.NoError(t, err)
	assert.NotNil(t, model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment))

	ic := initContainer(model)
	assert.NotNil(t, ic)

	assert.Len(t, ic.Env, 2)
	assert.Equal(t, "NPM_CONFIG_USERCONFIG", ic.Env[0].Name)
	assert.Equal(t, "CATALOG_INDEX_IMAGE", ic.Env[1].Name)
	assert.Equal(
		t, "quay.io/rhdh/plugin-catalog-index:1.9", ic.Env[1].Value,
		"CATALOG_INDEX_IMAGE should be set from the default config",
	)
}

// The init container pulls the catalog index itself, so in a disconnected cluster it
// must be handed the mirrored reference - the operator's own mirroring does not help it.
func TestCatalogIndexImageIsMirrored(t *testing.T) {
	bs := testDynamicPluginsBackstage.DeepCopy()

	testObj := createBackstageTest(*bs).withDefaultConfig(true).
		addToDefaultConfig("dynamic-plugins.yaml", "raw-dynamic-plugins.yaml").
		addToDefaultConfig("deployment.yaml", "rhdh-deployment.yaml")
	testObj.externalConfig.Mirrors = &ImageDigestMirrors{
		ImageMirrors: []ImageDigestMirror{
			{Source: "quay.io/rhdh", Mirrors: []string{"mirror.example.com/rhdh"}},
		},
	}

	model, err := InitObjects(context.TODO(), *bs, testObj.externalConfig, platform.Default, testObj.scheme)
	assert.NoError(t, err)

	ic := initContainer(model)
	assert.NotNil(t, ic)
	assert.Equal(t, "CATALOG_INDEX_IMAGE", ic.Env[1].Name)
	assert.Equal(
		t, "mirror.example.com/rhdh/plugin-catalog-index:1.9", ic.Env[1].Value,
		"CATALOG_INDEX_IMAGE should be rewritten through the configured mirrors",
	)
}

func TestUnmarshalDynaPluginsConfig(t *testing.T) {
	yamlData := `
plugins:
  - package: "plugin-a"
    integrity: "sha256-abc123"
    disabled: false
    pluginConfig:
      key1: "value1"
      key2: "value2"
    dependencies:
      - ref: "dependency-1"
      - ref: "dependency-2"
  - package: "plugin-b"
    integrity: "sha256-def456"
    disabled: true
    pluginConfig:
      key3: "value3"
    dependencies: []
`

	var config DynaPluginsConfig
	err := yaml.Unmarshal([]byte(yamlData), &config)
	assert.NoError(t, err)

	// Validate plugins
	assert.Equal(t, 2, len(config.Plugins))

	// Validate first plugin
	pluginA := config.Plugins[0]
	assert.Equal(t, "plugin-a", pluginA.Package)
	assert.Equal(t, "sha256-abc123", pluginA.Integrity)
	assert.False(t, pluginA.IsDisabled())
	assert.Equal(t, "value1", pluginA.PluginConfig["key1"])
	assert.Equal(t, "value2", pluginA.PluginConfig["key2"])
	assert.Equal(t, 2, len(pluginA.Dependencies))
	assert.Equal(t, "dependency-1", pluginA.Dependencies[0].Ref)
	assert.Equal(t, "dependency-2", pluginA.Dependencies[1].Ref)

	// Validate second plugin
	pluginB := config.Plugins[1]
	assert.Equal(t, "plugin-b", pluginB.Package)
	assert.Equal(t, "sha256-def456", pluginB.Integrity)
	assert.True(t, pluginB.IsDisabled())
	assert.Equal(t, "value3", pluginB.PluginConfig["key3"])
	assert.Empty(t, pluginB.Dependencies)
}

func TestDynamicPluginsDependencies(t *testing.T) {
	// Case 1: Plugins with dependencies
	yamlDataWithDeps := `
plugins:
  - package: "plugin-a"
    disabled: false
    dependencies:
      - ref: "dependency-1"
      - ref: "dependency-2"
  - package: "plugin-b"
    disabled: false
    dependencies:
      - ref: "dependency-3"
  - package: "plugin-disabled"
    disabled: true
    dependencies:
      - ref: "dependency-4"
`

	// dpWithDeps := &DynamicPlugins{
	//	ConfigMap: &corev1.ConfigMap{
	//		Data: map[string]string{
	//			DynamicPluginsFile: yamlDataWithDeps,
	//		},
	//	 },
	// }

	dpCM := corev1.ConfigMap{
		Data: map[string]string{
			DynamicPluginsFile: yamlDataWithDeps,
		},
	}

	dynaPlugins, err := GetPluginsData(&dpCM)
	assert.NoError(t, err)

	assert.NoError(t, err)
	assert.Equal(t, 2, len(dynaPlugins[0].Dependencies))
	assert.Equal(t, "dependency-1", dynaPlugins[0].Dependencies[0].Ref)
	assert.Equal(t, "dependency-2", dynaPlugins[0].Dependencies[1].Ref)
	assert.Equal(t, 1, len(dynaPlugins[1].Dependencies))
	assert.Equal(t, "dependency-3", dynaPlugins[1].Dependencies[0].Ref)

	// Case 2: Plugins without dependencies
	yamlDataWithoutDeps := `
plugins:
  - package: "plugin-c"
    disabled: false
  - package: "plugin-d"
    disabled: false
`

	dpWithoutDeps := &DynamicPlugins{
		ConfigMap: &corev1.ConfigMap{
			Data: map[string]string{
				DynamicPluginsFile: yamlDataWithoutDeps,
			},
		},
	}

	deps, err := dpWithoutDeps.Dependencies()
	assert.NoError(t, err)
	assert.NotNil(t, deps)
	assert.Equal(t, 0, len(deps)) // Ensure it returns an empty slice, not nil
}

func TestMergeDynamicPlugins(t *testing.T) {
	// Sample model ConfigMap
	modelData := `
plugins:
  - package: "./plugin-a"
    integrity: "sha256-abc123"
    disabled: false
    pluginConfig:
      key1: "value1"
    dependencies:
      - ref: "dependency-1"
  - package: "./plugin-b"
    integrity: "sha256-def456"
    disabled: true
    pluginConfig:
      key2: "value2"
    dependencies:
      - ref: "dependency-2"
  - package: "./plugin-c"
    integrity: "sha256-ghi789"
    pluginConfig:
      key3: "value3"
  - package: "./plugin-d"
    disabled: true
    integrity: "sha256-ddd"
    pluginConfig:
      key: "value"
includes:
  - "include-1"
`

	defDynamicPlugins := &DynamicPlugins{
		ConfigMap: &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name: DynamicPluginsDefaultName("test-backstage"),
			},
			Data: map[string]string{
				DynamicPluginsFile: modelData,
			},
		},
	}

	// Sample spec data
	specData := `
plugins:
  - package: "./plugin-a"
    integrity: "sha256-overridden"
    pluginConfig:
      key1: "overridden"
    dependencies:
      - ref: "dependency-3"
  - package: "./plugin-d"
  - package: "./plugin-e"
includes:
  - "include-2"

`

	// Call the function
	mergedData, err := MergePluginsData(defDynamicPlugins.ConfigMap.Data[DynamicPluginsFile], specData)

	// Assertions
	assert.NoError(t, err)
	assert.NotNil(t, mergedData)

	// Unmarshal merged data for validation
	var mergedConfig DynaPluginsConfig
	err = yaml.Unmarshal([]byte(mergedData), &mergedConfig)
	assert.NoError(t, err)

	// Validate merged plugins
	assert.Equal(t, 5, len(mergedConfig.Plugins))

	// Validate plugin-a (overridden by specData)
	pluginA := findPluginByPackage(mergedConfig.Plugins, "./plugin-a")
	assert.NotNil(t, pluginA)
	assert.Equal(t, "sha256-overridden", pluginA.Integrity)
	assert.False(t, pluginA.IsDisabled())
	assert.Equal(t, "overridden", pluginA.PluginConfig["key1"])
	assert.Equal(t, 1, len(pluginA.Dependencies))
	assert.Equal(t, "dependency-3", pluginA.Dependencies[0].Ref)

	// Validate plugin-b (disabled, from modelDp)
	pluginB := findPluginByPackage(mergedConfig.Plugins, "./plugin-b")
	assert.NotNil(t, pluginB)
	assert.True(t, pluginB.IsDisabled())

	// Validate plugin-c (from modelDp, as plugin-b is disabled)
	pluginC := findPluginByPackage(mergedConfig.Plugins, "./plugin-c")
	assert.NotNil(t, pluginC)
	assert.Equal(t, "sha256-ghi789", pluginC.Integrity)
	assert.Equal(t, "value3", pluginC.PluginConfig["key3"])

	pluginD := findPluginByPackage(mergedConfig.Plugins, "./plugin-d")
	assert.NotNil(t, pluginD)
	assert.Equal(t, "sha256-ddd", pluginD.Integrity)

	// Validate merged includes
	assert.ElementsMatch(t, []string{"include-1", "include-2"}, mergedConfig.Includes)

	// Marshal the merged configuration into YAML
	marshalledE, err := yaml.Marshal(findPluginByPackage(mergedConfig.Plugins, "./plugin-e"))

	assert.NoError(t, err)
	// Validate that the marshalled string omits empty fields
	assert.NotContains(t, string(marshalledE), "integrity", "The string should not contain 'integrity:'")
	// Do not generate deprecated disabled: false for entries without that key.
	assert.NotContains(t, string(marshalledE), "disabled:")
}

func TestDynaPluginDisabledYAMLRoundTrip(t *testing.T) {
	for _, input := range []string{
		"package: p\n",
		"package: p\nenabled: true\n",
		"package: p\ndisabled: false\n",
		"package: p\ndisabled: true\n",
		"package: p\nenabled: true\ndisabled: true\n",
	} {
		var plugin DynaPlugin
		assert.NoError(t, yaml.Unmarshal([]byte(input), &plugin))
		output, err := yaml.Marshal(plugin)
		assert.NoError(t, err)
		assert.YAMLEq(t, input, string(output))
	}
}

func TestIsDisabled(t *testing.T) {
	true_ := true
	false_ := false

	tests := []struct {
		name     string
		plugin   DynaPlugin
		expected bool
	}{
		{"neither set defaults to enabled", DynaPlugin{Package: "p"}, false},
		{"disabled: true", DynaPlugin{Package: "p", Disabled: &true_}, true},
		{"disabled: false", DynaPlugin{Package: "p", Disabled: &false_}, false},
		{"enabled: true", DynaPlugin{Package: "p", Enabled: &true_}, false},
		{"enabled: false", DynaPlugin{Package: "p", Enabled: &false_}, true},
		{"enabled takes precedence over disabled", DynaPlugin{Package: "p", Enabled: &true_, Disabled: &true_}, false},
		{
			"enabled: false takes precedence over disabled: false",
			DynaPlugin{Package: "p", Enabled: &false_, Disabled: &false_},
			true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, tt.plugin.IsDisabled())
		})
	}
}

func TestMergePluginsEnabledDisabledBackwardCompat(t *testing.T) {
	// Base has enabled: true, overlay disables with legacy disabled: true
	t.Run("legacy disabled overlay overrides enabled base", func(t *testing.T) {
		base := `
plugins:
  - package: "./plugin-a"
    enabled: true
`
		overlay := `
plugins:
  - package: "./plugin-a"
    disabled: true
`
		merged, err := MergePluginsData(base, overlay)
		assert.NoError(t, err)

		var config DynaPluginsConfig
		err = yaml.Unmarshal([]byte(merged), &config)
		assert.NoError(t, err)

		plugin := findPluginByPackage(config.Plugins, "./plugin-a")
		assert.NotNil(t, plugin)
		assert.True(t, plugin.IsDisabled(), "legacy disabled: true should override enabled: true")
	})

	// Base has disabled: true, overlay enables with enabled: true
	t.Run("enabled overlay overrides disabled base", func(t *testing.T) {
		base := `
plugins:
  - package: "./plugin-a"
    disabled: true
`
		overlay := `
plugins:
  - package: "./plugin-a"
    enabled: true
`
		merged, err := MergePluginsData(base, overlay)
		assert.NoError(t, err)

		var config DynaPluginsConfig
		err = yaml.Unmarshal([]byte(merged), &config)
		assert.NoError(t, err)

		plugin := findPluginByPackage(config.Plugins, "./plugin-a")
		assert.NotNil(t, plugin)
		assert.False(t, plugin.IsDisabled(), "enabled: true should override disabled: true")
		assert.NotContains(t, merged, "disabled:", "do not emit a synthetic legacy key alongside enabled")
	})

	// Overlay omits both fields — enabled by default
	t.Run("overlay without activation fields preserves base", func(t *testing.T) {
		base := `
plugins:
  - package: "./plugin-a"
    disabled: true
    integrity: "sha256-abc"
`
		overlay := `
plugins:
  - package: "./plugin-a"
    integrity: "sha256-overridden"
`
		merged, err := MergePluginsData(base, overlay)
		assert.NoError(t, err)

		var config DynaPluginsConfig
		err = yaml.Unmarshal([]byte(merged), &config)
		assert.NoError(t, err)

		plugin := findPluginByPackage(config.Plugins, "./plugin-a")
		assert.NotNil(t, plugin)
		assert.False(t, plugin.IsDisabled(), "enabled by default")
		assert.Equal(t, "sha256-overridden", plugin.Integrity)
	})

	t.Run("explicit both-key overlay survives the merge", func(t *testing.T) {
		base := "plugins:\n  - package: ./plugin-a\n    disabled: true\n"
		overlay := "plugins:\n  - package: ./plugin-a\n    enabled: false\n    disabled: false\n"
		merged, err := MergePluginsData(base, overlay)
		assert.NoError(t, err)
		assert.Contains(t, merged, "enabled: false")
		assert.Contains(t, merged, "disabled: false")
		var config DynaPluginsConfig
		assert.NoError(t, yaml.Unmarshal([]byte(merged), &config))
		assert.True(t, config.Plugins[0].IsDisabled(), "enabled still wins")
	})

	t.Run("explicit disabled false overlay survives the merge", func(t *testing.T) {
		base := "plugins:\n  - package: ./plugin-a\n    enabled: false\n"
		overlay := "plugins:\n  - package: ./plugin-a\n    disabled: false\n"
		merged, err := MergePluginsData(base, overlay)
		assert.NoError(t, err)
		assert.Contains(t, merged, "disabled: false")
		assert.NotContains(t, merged, "enabled:")
		var config DynaPluginsConfig
		assert.NoError(t, yaml.Unmarshal([]byte(merged), &config))
		assert.False(t, config.Plugins[0].IsDisabled())
	})

	// Pure legacy config still works
	t.Run("legacy disabled-only config works", func(t *testing.T) {
		base := `
plugins:
  - package: "./plugin-a"
    disabled: false
  - package: "./plugin-b"
    disabled: true
`
		merged, err := MergePluginsData(base, "")
		assert.NoError(t, err)

		var config DynaPluginsConfig
		err = yaml.Unmarshal([]byte(merged), &config)
		assert.NoError(t, err)

		pluginA := findPluginByPackage(config.Plugins, "./plugin-a")
		assert.False(t, pluginA.IsDisabled())
		assert.Contains(t, merged, "disabled: false", "preserve explicit legacy input")
		pluginB := findPluginByPackage(config.Plugins, "./plugin-b")
		assert.True(t, pluginB.IsDisabled())
	})
}

func TestRemoveDefaultInclude(t *testing.T) {
	modelData := `
includes:
  - "include-1"
`
	defDynamicPlugins := &DynamicPlugins{
		ConfigMap: &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name: DynamicPluginsDefaultName("test-backstage"),
			},
			Data: map[string]string{
				DynamicPluginsFile: modelData,
			},
		},
	}

	specData := `
plugins:
  - package: "./plugin-a"
includes: []
`
	mergedData, err := MergePluginsData(defDynamicPlugins.ConfigMap.Data[DynamicPluginsFile], specData)

	// Assertions
	assert.NoError(t, err)
	assert.NotNil(t, mergedData)

	var mergedConfig DynaPluginsConfig
	err = yaml.Unmarshal([]byte(mergedData), &mergedConfig)
	assert.NoError(t, err)
	assert.Equal(t, 0, len(mergedConfig.Includes))
}

func TestOverlayPluginDefaultsToEnabled(t *testing.T) {
	// When user adds a plugin to overlay without specifying enabled/disabled,
	// it should default to enabled even if it was disabled in base
	base := `
plugins:
  - package: "./plugin-a"
    disabled: true
`
	overlay := `
plugins:
  - package: "./plugin-a"
    pluginConfig:
      key: "value"
`
	merged, err := MergePluginsData(base, overlay)
	assert.NoError(t, err)

	var config DynaPluginsConfig
	err = yaml.Unmarshal([]byte(merged), &config)
	assert.NoError(t, err)

	plugin := findPluginByPackage(config.Plugins, "./plugin-a")
	assert.NotNil(t, plugin)
	assert.False(t, plugin.IsDisabled(), "plugin should be enabled by default when added to overlay")
	assert.Equal(t, "value", plugin.PluginConfig["key"])
}

func TestClearDeps(t *testing.T) {
	// Sample model (default) ConfigMap
	modelData := `
plugins:
 - package: "./plugin-a"
   disabled: true
   pluginConfig:
     key1: "value1"
   dependencies:
     - ref: "dependency-1"
`

	defDynamicPlugins := &DynamicPlugins{
		ConfigMap: &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name: DynamicPluginsDefaultName("test-backstage"),
			},
			Data: map[string]string{
				DynamicPluginsFile: modelData,
			},
		},
	}

	// Sample spec data, remove default deps and override plugin-a to be enabled
	specData := `
plugins:
 - package: "./plugin-a"
   pluginConfig:
     key1: "overridden"
   dependencies: []
`
	mergedData, err := MergePluginsData(defDynamicPlugins.ConfigMap.Data[DynamicPluginsFile], specData)

	assert.NoError(t, err)
	assert.NotNil(t, mergedData)

	var mergedConfig DynaPluginsConfig
	err = yaml.Unmarshal([]byte(mergedData), &mergedConfig)
	assert.NoError(t, err)

	assert.Equal(t, 1, len(mergedConfig.Plugins))
	assert.Equal(t, 0, len(mergedConfig.Plugins[0].Dependencies))

}

// TestExternalConfigMapMetadataNotReused verifies that when DynamicPluginsConfigMapName is set
// and there is no default dynamic-plugins config, the code creates a fresh ConfigMap
// and does NOT reuse the external ConfigMap's ObjectMeta (resourceVersion, uid, etc.).
// This is critical for SSA apply to work correctly when creating new objects.
func TestExternalConfigMapMetadataNotReused(t *testing.T) {
	bs := testDynamicPluginsBackstage.DeepCopy()
	bs.Spec.Application.DynamicPluginsConfigMapName = "external-dp-config"

	testObj := createBackstageTest(*bs).withDefaultConfig(true).
		// Note: NO dynamic-plugins.yaml in default config - this triggers the else branch
		addToDefaultConfig("deployment.yaml", "rhdh-deployment.yaml")

	// Simulate an external ConfigMap as returned by client.Get (with cluster metadata)
	testObj.externalConfig.DynamicPlugins = corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "external-dp-config",
			Namespace:         "ns123",
			ResourceVersion:   "12345",                              // Set by cluster
			UID:               "abc-def-123",                        // Set by cluster
			Generation:        2,                                    // Set by cluster
			CreationTimestamp: metav1.Time{Time: metav1.Now().Time}, // Set by cluster
		},
		Data: map[string]string{DynamicPluginsFile: "plugins: []"},
	}

	model, err := InitObjects(context.TODO(), *bs, testObj.externalConfig, platform.Default, testObj.scheme)

	assert.NoError(t, err)
	assert.NotNil(t, model)

	// Get the DynamicPlugins object from model
	dpObj := model.GetRuntimeObject(DynamicPluginsKey)
	assert.NotNil(t, dpObj)

	dp := dpObj.(*DynamicPlugins)
	assert.NotNil(t, dp.ConfigMap)

	// Verify that cluster metadata is NOT present on the model's ConfigMap
	assert.Empty(t, dp.ConfigMap.ResourceVersion, "ResourceVersion should not be copied from external ConfigMap")
	assert.Empty(t, dp.ConfigMap.UID, "UID should not be copied from external ConfigMap")

	// Verify that the Data IS preserved
	assert.Equal(t, "plugins: []", dp.ConfigMap.Data[DynamicPluginsFile], "Data should be copied from external ConfigMap")

	// Verify the name is set to the operator-managed name (not the external name)
	assert.Equal(t, DynamicPluginsDefaultName(bs.Name), dp.ConfigMap.Name, "Name should be set to operator-managed name")
}

// TestConvertInlinePlugins tests the conversion of inline plugin configurations to YAML
func TestConvertInlinePlugins(t *testing.T) {
	t.Run("happy path - multiple plugins with different fields", func(t *testing.T) {
		pluginConfigJSON, _ := json.Marshal(map[string]interface{}{
			"github": map[string]interface{}{
				"host":  "github.com",
				"token": "${GITHUB_TOKEN}",
			},
		})

		inlinePlugins := []v1alpha5.DynamicPluginConfig{
			{
				Package: "ref://backstage-plugin-basic",
			},
			{
				Package: "ref://backstage-plugin-with-config",
				Enabled: ptr.To(true),
				PluginConfig: &apiextensionsv1.JSON{
					Raw: pluginConfigJSON,
				},
			},
			{
				Package:   "oci://quay.io/rhdh/plugin-foo@sha256:abc123",
				Enabled:   ptr.To(false),
				Integrity: "sha256-abc123",
			},
		}

		data, err := convertInlinePlugins(inlinePlugins)
		assert.NoError(t, err)
		assert.NotEmpty(t, data)

		var config DynaPluginsConfig
		err = yaml.Unmarshal([]byte(data), &config)
		assert.NoError(t, err)
		assert.Equal(t, 3, len(config.Plugins))

		// Verify basic plugin
		assert.Equal(t, "ref://backstage-plugin-basic", config.Plugins[0].Package)
		assert.Nil(t, config.Plugins[0].Enabled)

		// Verify plugin with config
		assert.Equal(t, "ref://backstage-plugin-with-config", config.Plugins[1].Package)
		assert.NotNil(t, config.Plugins[1].Enabled)
		assert.True(t, *config.Plugins[1].Enabled)
		assert.NotNil(t, config.Plugins[1].PluginConfig)
		assert.Contains(t, config.Plugins[1].PluginConfig, "github")

		// Verify plugin with integrity and disabled
		assert.Equal(t, "oci://quay.io/rhdh/plugin-foo@sha256:abc123", config.Plugins[2].Package)
		assert.NotNil(t, config.Plugins[2].Enabled)
		assert.False(t, *config.Plugins[2].Enabled)
		assert.Equal(t, "sha256-abc123", config.Plugins[2].Integrity)
	})

	t.Run("empty list", func(t *testing.T) {
		data, err := convertInlinePlugins([]v1alpha5.DynamicPluginConfig{})
		assert.NoError(t, err)
		assert.Empty(t, data)
	})
}

// TestInlineDynamicPluginsEndToEnd tests the full flow of inline dynamic plugins
// from CR to packages.yaml when OPERATOR_DP_PROCESSING=true
func TestInlineDynamicPluginsEndToEnd(t *testing.T) {
	// Enable operator DP processing for this test
	t.Setenv(OperatorDPProcessingEnvVar, "true")

	bs := testDynamicPluginsBackstage.DeepCopy()

	// Add inline plugins to the CR
	pluginConfigJSON, err := json.Marshal(map[string]interface{}{
		"testKey": "testValue",
	})
	assert.NoError(t, err)

	bs.Spec.Application.DynamicPlugins = []v1alpha5.DynamicPluginConfig{
		{
			// Enable a plugin using ref:// that's disabled in default catalog
			// Add pluginConfig to verify app-config generation
			Package: "ref://backstage-plugin-kubernetes",
			PluginConfig: &apiextensionsv1.JSON{
				Raw: pluginConfigJSON,
			},
		},
		{
			// Enable another plugin using ref://
			Package: "ref://backstage-plugin-scaffolder-backend-module-github",
		},
		{
			// Add a direct OCI plugin (not in default catalog)
			Package: "oci://quay.io/external/my-custom-plugin@sha256:abc123",
		},
		{
			// Disable a plugin that's enabled in the default catalog
			Package: "ref://backstage-plugin-techdocs",
			Enabled: ptr.To(false),
		},
	}

	// Use minimal catalog that only contains the plugins we're referencing
	testObj := createBackstageTest(*bs).withDefaultConfig(true).
		addToDefaultConfig("dynamic-plugins.yaml", "minimal-dynamic-plugins.yaml").
		addToDefaultConfig("deployment.yaml", "rhdh-deployment.yaml")
	model, err := InitObjects(context.TODO(), *bs, testObj.externalConfig, platform.Default, testObj.scheme)

	assert.NoError(t, err)
	assert.NotNil(t, model)

	// Get the dynamic plugins object
	dpObj := model.GetRuntimeObject(DynamicPluginsKey).(*DynamicPlugins)
	assert.NotNil(t, dpObj)

	// Verify the enabledPluginsCM was created with packages.yaml
	assert.NotNil(t, dpObj.enabledPluginsCM, "enabledPluginsCM should be created when OPERATOR_DP_PROCESSING=true")
	assert.NotNil(t, dpObj.enabledPluginsCM.Data)

	packagesData, ok := dpObj.enabledPluginsCM.Data[PackagesFile]
	assert.True(t, ok, "packages.yaml should exist in enabledPluginsCM")
	assert.NotEmpty(t, packagesData, "packages.yaml should not be empty")

	// Verify that our inline plugins are in the packages.yaml
	// They should be resolved to OCI URLs, not ref://
	assert.Contains(t, packagesData, "kubernetes", "kubernetes plugin should be in packages.yaml (enabled via ref://)")
	assert.Contains(
		t, packagesData, "scaffolder-backend-module-github",
		"scaffolder plugin should be in packages.yaml (enabled via ref://)",
	)
	assert.Contains(t, packagesData, "my-custom-plugin", "custom OCI plugin should be in packages.yaml")
	assert.NotContains(t, packagesData, "techdocs", "techdocs plugin should NOT be in packages.yaml (disabled by user)")
	assert.NotContains(t, packagesData, "ref://", "ref:// URLs should be resolved to OCI URLs")

	// Verify pluginConfig is merged into plugins-appconfig ConfigMap
	appConfigObj := model.GetRuntimeObject(AppConfigKey).(*AppConfig)
	assert.NotNil(t, appConfigObj)
	assert.NotNil(t, appConfigObj.ConfigMaps)

	// Find the plugins-appconfig ConfigMap
	// Full name is: backstage-appconfig-{backstageName}-plugins-appconfig
	expectedName := DefaultMultiObjectName("appconfig", bs.Name, PluginsAppConfigName)
	var pluginsAppConfig *corev1.ConfigMap
	for _, obj := range appConfigObj.ConfigMaps.Items {
		cm, ok := obj.(*corev1.ConfigMap)
		if !ok {
			continue
		}
		if cm.Name == expectedName {
			pluginsAppConfig = cm
			break
		}
	}
	assert.NotNil(t, pluginsAppConfig, "plugins-appconfig ConfigMap should exist with name: "+expectedName)

	// Verify the pluginConfig is in the plugins-appconfig file
	pluginConfigData, ok := pluginsAppConfig.Data[PluginsAppConfigFile]
	assert.True(t, ok, "app-config.dynamic-plugins.yaml should exist in plugins-appconfig")

	// Verify the pluginConfig content is present (converted to YAML format)
	assert.Contains(t, pluginConfigData, "testKey: testValue", "pluginConfig should be in app-config as YAML")
}

// TestOperatorModeWithoutDefaultPlugins verifies that operator DP processing mode
// works correctly when no dynamic-plugins.yaml is provided in default config.
// This simulates testing mode where config/profile/rhdh/local-test/dynamic-plugins.yaml
// doesn't exist - only plugins specified in the CR should be used.
func TestOperatorModeWithoutDefaultPlugins(t *testing.T) {
	// Enable operator DP processing for this test
	t.Setenv(OperatorDPProcessingEnvVar, "true")

	bs := testDynamicPluginsBackstage.DeepCopy()

	// Specify only inline plugins in CR - no defaults
	bs.Spec.Application.DynamicPlugins = []v1alpha5.DynamicPluginConfig{
		{
			Package: "oci://quay.io/custom/my-plugin:1.0.0",
		},
		{
			Package: "https://example.com/another-plugin.tgz",
		},
	}

	// Create test WITHOUT adding dynamic-plugins.yaml to default config
	// This simulates the case where local-test/dynamic-plugins.yaml doesn't exist
	// Note: deployment.yaml is needed to provide the init container definition
	testObj := createBackstageTest(*bs).withDefaultConfig(true).
		addToDefaultConfig("deployment.yaml", "rhdh-deployment.yaml")

	model, err := InitObjects(context.TODO(), *bs, testObj.externalConfig, platform.Default, testObj.scheme)

	// Should succeed without errors
	assert.NoError(t, err, "should successfully initialize with no default dynamic-plugins.yaml")
	assert.NotNil(t, model)

	// Verify the packages.yaml contains only CR-specified plugins
	dpObj := model.GetRuntimeObject(DynamicPluginsKey).(*DynamicPlugins)
	assert.NotNil(t, dpObj)
	assert.NotNil(t, dpObj.enabledPluginsCM, "enabledPluginsCM should be created")

	packagesData, ok := dpObj.enabledPluginsCM.Data[PackagesFile]
	assert.True(t, ok, "packages.yaml should exist")
	assert.NotEmpty(t, packagesData, "packages.yaml should not be empty")

	// Verify only CR-specified plugins are present
	assert.Contains(t, packagesData, "my-plugin", "CR-specified OCI plugin should be in packages.yaml")
	assert.Contains(t, packagesData, "another-plugin", "CR-specified URL plugin should be in packages.yaml")
}

// parsePackages returns package -> integrity from the generated packages.yaml
func parsePackages(t *testing.T, data string) map[string]string {
	t.Helper()
	var cfg DynaPluginsConfig
	assert.NoError(t, yaml.Unmarshal([]byte(data), &cfg))
	out := map[string]string{}
	for _, p := range cfg.Plugins {
		out[p.Package] = p.Integrity
	}
	return out
}

// TestPackagesIntegrity verifies integrity checksums are included in packages.yaml
func TestPackagesIntegrity(t *testing.T) {
	t.Setenv(OperatorDPProcessingEnvVar, "true")

	bs := testDynamicPluginsBackstage.DeepCopy()
	bs.Spec.Application.DynamicPlugins = []v1alpha5.DynamicPluginConfig{
		{Package: "https://example.com/plugin.tgz", Integrity: "sha512-abc"},
		{Package: "@scope/plugin@1.0.0", Integrity: "sha256-xyz"},
	}

	testObj := createBackstageTest(*bs).withDefaultConfig(true).
		addToDefaultConfig("deployment.yaml", "rhdh-deployment.yaml")
	model, err := InitObjects(context.TODO(), *bs, testObj.externalConfig, platform.Default, testObj.scheme)
	assert.NoError(t, err)

	dpObj := model.GetRuntimeObject(DynamicPluginsKey).(*DynamicPlugins)
	packages := parsePackages(t, dpObj.enabledPluginsCM.Data[PackagesFile])

	assert.Equal(t, "sha512-abc", packages["https://example.com/plugin.tgz"])
	assert.Equal(t, "sha256-xyz", packages["@scope/plugin@1.0.0"])
}

// TestPackagesNoEntryInjection verifies a newline in a field cannot produce an extra
// entry - the reason packages.yaml is marshalled rather than rendered as text.
func TestPackagesNoEntryInjection(t *testing.T) {
	t.Setenv(OperatorDPProcessingEnvVar, "true")

	bs := testDynamicPluginsBackstage.DeepCopy()
	bs.Spec.Application.DynamicPlugins = []v1alpha5.DynamicPluginConfig{
		{Package: "https://example.com/plugin.tgz\nfile:/etc/hostname"},
		{Package: "oci://quay.io/rhdh/clean:1.0", Integrity: "sha512-abc\nfile:/etc/passwd"},
	}

	testObj := createBackstageTest(*bs).withDefaultConfig(true).
		addToDefaultConfig("deployment.yaml", "rhdh-deployment.yaml")
	model, err := InitObjects(context.TODO(), *bs, testObj.externalConfig, platform.Default, testObj.scheme)
	assert.NoError(t, err)

	dpObj := model.GetRuntimeObject(DynamicPluginsKey).(*DynamicPlugins)
	packages := parsePackages(t, dpObj.enabledPluginsCM.Data[PackagesFile])

	// Each value stays one entry: the smuggled second line never becomes its own package
	assert.Len(t, packages, 2)
	assert.Contains(t, packages, "https://example.com/plugin.tgz\nfile:/etc/hostname")
	assert.Equal(t, "sha512-abc\nfile:/etc/passwd", packages["oci://quay.io/rhdh/clean:1.0"])
	assert.NotContains(t, packages, "file:/etc/hostname")
	assert.NotContains(t, packages, "file:/etc/passwd")
}

func TestMultiPluginPackageSyntax(t *testing.T) {
	t.Setenv(OperatorDPProcessingEnvVar, "true")

	bs := testDynamicPluginsBackstage.DeepCopy()
	bs.Spec.Application.DynamicPlugins = []v1alpha5.DynamicPluginConfig{
		{
			Package: "oci://quay.io/rhdh/multi-plugin:1.0!plugin-a",
		},
	}

	testObj := createBackstageTest(*bs).withDefaultConfig(true).
		addToDefaultConfig("deployment.yaml", "rhdh-deployment.yaml")
	model, err := InitObjects(context.TODO(), *bs, testObj.externalConfig, platform.Default, testObj.scheme)
	assert.NoError(t, err)

	dpObj := model.GetRuntimeObject(DynamicPluginsKey).(*DynamicPlugins)
	packages := parsePackages(t, dpObj.enabledPluginsCM.Data[PackagesFile])

	// Verify the "!plugin-a" suffix is preserved (multi-plugin package support)
	assert.Contains(
		t, packages, "oci://quay.io/rhdh/multi-plugin:1.0!plugin-a",
		"!plugin-path syntax should be preserved for multi-plugin packages",
	)
}

func TestDynamicPluginsMutualExclusivity(t *testing.T) {
	// Both specified - invalid
	bs3 := testDynamicPluginsBackstage.DeepCopy()
	bs3.Spec.Application.DynamicPlugins = []v1alpha5.DynamicPluginConfig{{Package: "plugin1"}}
	bs3.Spec.Application.DynamicPluginsConfigMapName = "my-config"
	testObj3 := createBackstageTest(*bs3).withDefaultConfig(true)
	_, err := InitObjects(context.TODO(), *bs3, testObj3.externalConfig, platform.Default, testObj3.scheme)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "mutually exclusive")
}

func TestNoDynamicPluginsSpec(t *testing.T) {
	// Spec nil - valid, no plugins
	bs1 := testDynamicPluginsBackstage.DeepCopy()
	bs1.Spec.Application = nil
	testObj1 := createBackstageTest(*bs1).withDefaultConfig(true)
	m, err := InitObjects(context.TODO(), *bs1, testObj1.externalConfig, platform.Default, testObj1.scheme)
	assert.NoError(t, err)
	assert.Nil(t, m.GetEnabledPlugins())

	// Spec empty - valid, no plugins
	bs2 := testDynamicPluginsBackstage.DeepCopy()
	testObj2 := createBackstageTest(*bs2).withDefaultConfig(true)
	m, err = InitObjects(context.TODO(), *bs2, testObj2.externalConfig, platform.Default, testObj2.scheme)
	assert.NoError(t, err)
	assert.Nil(t, m.GetEnabledPlugins())
}
