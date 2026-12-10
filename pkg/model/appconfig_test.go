package model

import (
	"context"
	"testing"

	"github.com/redhat-developer/rhdh-operator/pkg/model/multiobject"
	"github.com/redhat-developer/rhdh-operator/pkg/platform"
	"github.com/redhat-developer/rhdh-operator/pkg/utils"
	"golang.org/x/exp/maps"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/redhat-developer/rhdh-operator/api"

	corev1 "k8s.io/api/core/v1"

	"github.com/stretchr/testify/assert"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var (
	appConfigTestCm = corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "app-config1",
			Namespace: "ns123",
		},
		Data: map[string]string{"conf.yaml": "conf.yaml data"},
	}

	appConfigTestCm2 = corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "app-config2",
			Namespace: "ns123",
		},
		Data: map[string]string{"conf21.yaml": ""},
	}

	appConfigTestCm3 = corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "app-config3",
			Namespace: "ns123",
		},
		Data: map[string]string{"conf31.yaml": ""},
	}

	appConfigTestBackstage = api.Backstage{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "bsName",
			Namespace: "ns123",
		},
		Spec: api.BackstageSpec{
			Application: &api.Application{
				AppConfig: &api.AppConfig{
					MountPath:  "/my/path",
					ConfigMaps: []api.FileObjectRef{},
				},
			},
			Database: &api.Database{},
		},
	}
)

func TestDefaultAppConfig(t *testing.T) {

	bs := *appConfigTestBackstage.DeepCopy()

	testObj := createBackstageTest(bs).withDefaultConfig(true).addToDefaultConfig("app-config.yaml", "raw-app-config.yaml")

	model, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Kubernetes, testObj.scheme)

	assert.NoError(t, err)
	assert.True(t, len(model.GetRuntimeObjects()) > 0)

	deployment := model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment)
	assert.NotNil(t, deployment)

	assert.Equal(t, 1, len(deployment.container().VolumeMounts))
	assert.Contains(t, deployment.container().VolumeMounts[0].MountPath, deployment.defaultMountPath())
	assert.Equal(
		t, utils.GenerateVolumeNameFromCmOrSecret(DefaultMultiObjectName("appconfig", bs.Name, "my-backstage-config-cm1")),
		deployment.container().VolumeMounts[0].Name,
	)
	assert.Equal(t, 2, len(deployment.container().Args))
	assert.Equal(t, 1, len(deployment.podSpec().Volumes))

}

func TestSpecifiedAppConfig(t *testing.T) {

	bs := *appConfigTestBackstage.DeepCopy()
	bs.Spec.Application.AppConfig.MountPath = "/app/src"
	bs.Spec.Application.AppConfig.ConfigMaps = append(bs.Spec.Application.AppConfig.ConfigMaps,
		api.FileObjectRef{Name: appConfigTestCm.Name})
	bs.Spec.Application.AppConfig.ConfigMaps = append(bs.Spec.Application.AppConfig.ConfigMaps,
		api.FileObjectRef{Name: appConfigTestCm2.Name, MountPath: "/my/appconfig"})
	bs.Spec.Application.AppConfig.ConfigMaps = append(bs.Spec.Application.AppConfig.ConfigMaps,
		api.FileObjectRef{Name: appConfigTestCm3.Name, Key: "conf31.yaml"})

	testObj := createBackstageTest(bs).withDefaultConfig(true)

	testObj.externalConfig.AppConfigKeys = map[string][]string{appConfigTestCm.Name: maps.Keys(appConfigTestCm.Data),
		appConfigTestCm2.Name: maps.Keys(appConfigTestCm2.Data), appConfigTestCm3.Name: maps.Keys(appConfigTestCm3.Data)}

	model, err := InitObjects(context.TODO(), bs, testObj.externalConfig,
		platform.Kubernetes, testObj.scheme)

	assert.NoError(t, err)
	assert.True(t, len(model.GetRuntimeObjects()) > 0)

	deployment := model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment)
	assert.NotNil(t, deployment)

	// /app/src/conf.yaml
	// /my/appconfig
	// //app/src/conf31.yaml
	assert.Equal(t, 3, len(deployment.container().VolumeMounts))
	assert.Contains(t, deployment.container().VolumeMounts[0].MountPath,
		bs.Spec.Application.AppConfig.MountPath)
	assert.Equal(t, 6, len(deployment.container().Args))
	assert.Equal(t, 3, len(deployment.podSpec().Volumes))

	assert.Equal(t, "/app/src/conf.yaml", deployment.container().VolumeMounts[0].MountPath)
	assert.Equal(t, "/my/appconfig", deployment.container().VolumeMounts[1].MountPath)
	assert.Equal(t, "/app/src/conf31.yaml", deployment.container().VolumeMounts[2].MountPath)

}

func TestDefaultAndSpecifiedAppConfig(t *testing.T) {

	bs := *appConfigTestBackstage.DeepCopy()
	cms := &bs.Spec.Application.AppConfig.ConfigMaps
	*cms = append(*cms, api.FileObjectRef{Name: appConfigTestCm.Name})

	testObj := createBackstageTest(bs).withDefaultConfig(true).addToDefaultConfig("app-config.yaml", "raw-app-config.yaml")

	testObj.externalConfig.AppConfigKeys = map[string][]string{appConfigTestCm.Name: maps.Keys(appConfigTestCm.Data)}

	model, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Default, testObj.scheme)

	assert.NoError(t, err)
	assert.True(t, len(model.GetRuntimeObjects()) > 0)

	deployment := model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment)
	assert.NotNil(t, deployment)

	assert.Equal(t, 2, len(deployment.container().VolumeMounts))
	assert.Equal(t, 4, len(deployment.container().Args))
	assert.Equal(t, 2, len(deployment.podSpec().Volumes))

	assert.Equal(t, deployment.podSpec().Volumes[0].Name,
		deployment.container().VolumeMounts[0].Name)

}

// TestMultiEntryAppConfigNotAllowed verifies that ConfigMaps with multiple entries
// are rejected to ensure predictable order in the app-config chain.
func TestMultiEntryAppConfigNotAllowed(t *testing.T) {
	bs := *appConfigTestBackstage.DeepCopy()

	// Reference a ConfigMap with multiple entries
	multiEntryCmName := "multi-entry-config"
	bs.Spec.Application.AppConfig.ConfigMaps = []api.FileObjectRef{
		{Name: multiEntryCmName},
	}

	testObj := createBackstageTest(bs).withDefaultConfig(true)

	// Simulate a ConfigMap with multiple data entries
	testObj.externalConfig.AppConfigKeys = map[string][]string{
		multiEntryCmName: {"config1.yaml", "config2.yaml"}, // Multiple entries - should fail
	}

	_, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Default, testObj.scheme)

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "multiple entries")
	assert.Contains(t, err.Error(), multiEntryCmName)
}

func TestAddPluginsAppConfig(t *testing.T) {
	t.Setenv(OperatorDPProcessingEnvVar, "true")

	t.Run("no pluginConfig - no ConfigMap", func(t *testing.T) {
		model := &BackstageModel{RuntimeObjects: []RuntimeObject{}}
		dp := &DynamicPlugins{
			enabledPlugins:   []DynaPlugin{{Package: "plugin-a"}},
			enabledPluginsCM: &corev1.ConfigMap{},
		}
		model.RuntimeObjects = append(model.RuntimeObjects, dp)

		appConfig := &AppConfig{
			model:      model,
			ConfigMaps: &multiobject.MultiObject{Items: []client.Object{}},
		}

		err := appConfig.addPluginsAppConfig("test-ns")
		assert.NoError(t, err)
		assert.Equal(t, 0, len(appConfig.ConfigMaps.Items))
	})

	t.Run("with pluginConfig - deep merged with yaml types", func(t *testing.T) {
		// Simulate yaml.v2 unmarshaling which produces map[interface{}]interface{}
		model := &BackstageModel{RuntimeObjects: []RuntimeObject{}}
		dp := &DynamicPlugins{
			enabledPlugins: []DynaPlugin{
				{
					Package: "plugin-a",
					PluginConfig: map[string]interface{}{
						"dynamicPlugins": map[interface{}]interface{}{
							"frontend": map[interface{}]interface{}{
								"plugin-a": "config-a",
							},
						},
					},
				},
				{
					Package: "plugin-b",
					PluginConfig: map[string]interface{}{
						"dynamicPlugins": map[interface{}]interface{}{
							"frontend": map[interface{}]interface{}{
								"plugin-b": "config-b",
							},
						},
					},
				},
			},
			enabledPluginsCM: &corev1.ConfigMap{},
		}
		model.RuntimeObjects = append(model.RuntimeObjects, dp)

		appConfig := &AppConfig{
			model:      model,
			ConfigMaps: &multiobject.MultiObject{Items: []client.Object{}},
		}

		err := appConfig.addPluginsAppConfig("test-ns")
		assert.NoError(t, err)
		assert.Equal(t, 1, len(appConfig.ConfigMaps.Items))

		cm := appConfig.ConfigMaps.Items[0].(*corev1.ConfigMap)
		// Both plugins should be present (deep merged, not overwritten)
		assert.Contains(t, cm.Data[PluginsAppConfigFile], "plugin-a")
		assert.Contains(t, cm.Data[PluginsAppConfigFile], "plugin-b")
	})
}

// TestInlineAppConfigOnly tests creating inline ConfigMap from inline YAML only
func TestInlineAppConfigOnly(t *testing.T) {
	bs := *appConfigTestBackstage.DeepCopy()

	// Set inline config
	inlineYAML := `app:
  title: My Inline App
  baseUrl: http://localhost:3000
backend:
  baseUrl: http://localhost:7007`

	bs.Spec.Application.AppConfig.Inline = &inlineYAML
	bs.Spec.Application.AppConfig.ConfigMaps = []api.FileObjectRef{} // No spec ConfigMaps

	testObj := createBackstageTest(bs).withDefaultConfig(true)

	model, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Kubernetes, testObj.scheme)

	assert.NoError(t, err)
	assert.NotNil(t, model)

	// Verify inline ConfigMap was created
	appConfig := model.GetRuntimeObject(AppConfigKey).(*AppConfig)
	assert.NotNil(t, appConfig)

	// ConfigMap name is prefixed by setMetaInfo: backstage-appconfig-{backstageName}-{configMapName}
	expectedName := DefaultMultiObjectName("appconfig", bs.Name, InlineAppConfigName)
	inlineCM := findConfigMapByName(appConfig.ConfigMaps.Items, expectedName)
	assert.NotNil(t, inlineCM, "inline ConfigMap should be created")

	cm := inlineCM.(*corev1.ConfigMap)
	assert.Equal(t, expectedName, cm.Name)
	assert.Equal(t, "ns123", cm.Namespace)
	assert.Contains(t, cm.Data, InlineAppConfigFile)
	assert.Equal(t, inlineYAML, cm.Data[InlineAppConfigFile])

	// Verify deployment has --config arg for inline ConfigMap
	deployment := model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment)
	assert.NotNil(t, deployment)
	assert.Contains(t, deployment.container().Args, "--config")
	assert.Contains(t, deployment.container().Args, "/opt/app-root/src/"+InlineAppConfigFile)
}

// TestInlineAppConfigThreePhases tests all three merge phases:
// Phase 1: spec ConfigMaps without injectionOrder
// Phase 2: inline ConfigMap
// Phase 3: spec ConfigMaps with injectionOrder: post-spec
func TestInlineAppConfigThreePhases(t *testing.T) {
	bs := *appConfigTestBackstage.DeepCopy()

	inlineYAML := `app:
  title: Inline Title`

	postSpec := InjectionOrderPostSpec
	bs.Spec.Application.AppConfig.Inline = &inlineYAML
	bs.Spec.Application.AppConfig.ConfigMaps = []api.FileObjectRef{
		{Name: appConfigTestCm.Name},                             // Phase 1
		{Name: appConfigTestCm2.Name},                            // Phase 1
		{Name: appConfigTestCm3.Name, InjectionOrder: &postSpec}, // Phase 3
	}

	testObj := createBackstageTest(bs).withDefaultConfig(true)
	testObj.externalConfig.AppConfigKeys = map[string][]string{
		appConfigTestCm.Name:  maps.Keys(appConfigTestCm.Data),
		appConfigTestCm2.Name: maps.Keys(appConfigTestCm2.Data),
		appConfigTestCm3.Name: maps.Keys(appConfigTestCm3.Data),
	}

	model, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Kubernetes, testObj.scheme)

	assert.NoError(t, err)
	assert.NotNil(t, model)

	deployment := model.GetRuntimeObject(DeploymentKey).(*BackstageDeployment)
	assert.NotNil(t, deployment)

	args := deployment.container().Args
	assert.Contains(t, args, "--config")

	// Find positions of each config file in args
	positions := make(map[string]int)
	for i, arg := range args {
		if arg == "/my/path/conf.yaml" {
			positions["phase1-cm1"] = i
		} else if arg == "/my/path/conf21.yaml" {
			positions["phase1-cm2"] = i
		} else if arg == "/opt/app-root/src/"+InlineAppConfigFile {
			positions["phase2-inline"] = i
		} else if arg == "/my/path/conf31.yaml" {
			positions["phase3-postspec"] = i
		}
	}

	// Verify three-phase order
	assert.True(t, positions["phase1-cm1"] < positions["phase2-inline"], "Phase 1 should come before inline")
	assert.True(t, positions["phase1-cm2"] < positions["phase2-inline"], "Phase 1 should come before inline")
	assert.True(t, positions["phase2-inline"] < positions["phase3-postspec"], "Inline should come before post-spec")
}

// TestInlineAppConfigInvalidYAML tests YAML validation
func TestInlineAppConfigInvalidYAML(t *testing.T) {
	bs := *appConfigTestBackstage.DeepCopy()

	// Invalid YAML: unclosed bracket
	invalidYAML := `app:
  title: [invalid`

	bs.Spec.Application.AppConfig.Inline = &invalidYAML

	testObj := createBackstageTest(bs).withDefaultConfig(true)

	_, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Kubernetes, testObj.scheme)

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "invalid YAML in inline app-config")
}

// TestInlineAppConfigEmptyString tests empty inline string is ignored
func TestInlineAppConfigEmptyString(t *testing.T) {
	bs := *appConfigTestBackstage.DeepCopy()

	emptyYAML := ""
	bs.Spec.Application.AppConfig.Inline = &emptyYAML
	bs.Spec.Application.AppConfig.ConfigMaps = []api.FileObjectRef{}

	testObj := createBackstageTest(bs).withDefaultConfig(true).addToDefaultConfig("app-config.yaml", "raw-app-config.yaml")

	model, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Kubernetes, testObj.scheme)

	assert.NoError(t, err)
	assert.NotNil(t, model)

	appConfig := model.GetRuntimeObject(AppConfigKey)
	// AppConfig may be nil if no default config and no inline - that's fine
	if appConfig != nil {
		ac := appConfig.(*AppConfig)
		// Inline ConfigMap should NOT be created for empty string
		expectedName := DefaultMultiObjectName("appconfig", bs.Name, InlineAppConfigName)
		inlineCM := findConfigMapByName(ac.ConfigMaps.Items, expectedName)
		assert.Nil(t, inlineCM, "inline ConfigMap should not be created for empty string")
	}
}

// TestInlineAppConfigNil tests nil inline field is ignored
func TestInlineAppConfigNil(t *testing.T) {
	bs := *appConfigTestBackstage.DeepCopy()

	bs.Spec.Application.AppConfig.Inline = nil
	bs.Spec.Application.AppConfig.ConfigMaps = []api.FileObjectRef{}

	testObj := createBackstageTest(bs).withDefaultConfig(true).addToDefaultConfig("app-config.yaml", "raw-app-config.yaml")

	model, err := InitObjects(context.TODO(), bs, testObj.externalConfig, platform.Kubernetes, testObj.scheme)

	assert.NoError(t, err)
	assert.NotNil(t, model)

	appConfig := model.GetRuntimeObject(AppConfigKey)
	// AppConfig may be nil if no default config and no inline - that's fine
	if appConfig != nil {
		ac := appConfig.(*AppConfig)
		// Inline ConfigMap should NOT be created for nil
		expectedName := DefaultMultiObjectName("appconfig", bs.Name, InlineAppConfigName)
		inlineCM := findConfigMapByName(ac.ConfigMaps.Items, expectedName)
		assert.Nil(t, inlineCM, "inline ConfigMap should not be created for nil")
	}
}

// TestCreateInlineConfigMap tests the createInlineConfigMap helper function
func TestCreateInlineConfigMap(t *testing.T) {
	t.Run("valid YAML", func(t *testing.T) {
		validYAML := `app:
  title: Test App
backend:
  baseUrl: http://localhost:7007`

		cm, err := createInlineConfigMap("test-ns", validYAML)

		assert.NoError(t, err)
		assert.NotNil(t, cm)
		assert.Equal(t, InlineAppConfigName, cm.Name)
		assert.Equal(t, "test-ns", cm.Namespace)
		assert.Equal(t, validYAML, cm.Data[InlineAppConfigFile])
		assert.Equal(t, "ConfigMap", cm.Kind)
		assert.Equal(t, "v1", cm.APIVersion)
	})

	t.Run("invalid YAML", func(t *testing.T) {
		invalidYAML := `app: [unclosed bracket`

		cm, err := createInlineConfigMap("test-ns", invalidYAML)

		assert.Error(t, err)
		assert.Nil(t, cm)
		assert.Contains(t, err.Error(), "invalid YAML in inline app-config")
	})
}
