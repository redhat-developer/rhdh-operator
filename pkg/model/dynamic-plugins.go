package model

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v2"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/klog/v2"

	"github.com/redhat-developer/rhdh-operator/api"
	"github.com/redhat-developer/rhdh-operator/api/v1alpha5"
	"github.com/redhat-developer/rhdh-operator/pkg/dpconfig"
	"github.com/redhat-developer/rhdh-operator/pkg/utils"

	corev1 "k8s.io/api/core/v1"
)

// it relies on implementation where dynamic-plugin initContainer
// uses specified ConfigMap for producing app-config with dynamic-plugins
// For this implementation:
// - backstage contaier and dynamic-plugin initContainer must share a volume
//  where initContainer writes and backstage container reads produced app-config
// - app-config path should be set as a --config parameter of backstage container
// in the deployment manifest

// it creates a volume with dynamic-plugins ConfigMap (there should be a key named "dynamic-plugins.yaml")
// and mount it to the dynamic-plugin initContainer's WorkingDir (what if not specified?)

const dynamicPluginInitContainerName = "install-dynamic-plugins"
const DynamicPluginsFile = "dynamic-plugins.yaml"
const OperatorDPProcessingEnvVar = "OPERATOR_DP_PROCESSING"
const InstallDpImageEnvVar = "RELATED_IMAGE_plugin_installer"

type DynamicPluginsFactory struct{}

func (f DynamicPluginsFactory) newBackstageObject() RuntimeObject {
	return &DynamicPlugins{}
}

type DynamicPlugins struct {
	ConfigMap        *corev1.ConfigMap
	model            *BackstageModel
	enabledPlugins   []DynaPlugin
	enabledPluginsCM *corev1.ConfigMap
}

// DynaPluginsConfig, DynaPlugin and PluginDependency are the shared dynamic
// plugins configuration types; the resolution and merge rules live in
// pkg/dpconfig so the Operator and the standalone CLI use the same semantics.
type DynaPlugin = dpconfig.DynaPlugin
type DynaPluginsConfig = dpconfig.DynaPluginsConfig
type PluginDependency = dpconfig.PluginDependency

func init() {
	registerConfig(DynamicPluginsKey, DynamicPluginsFactory{}, false, mergeDynamicPlugins)
}

func DynamicPluginsDefaultName(backstageName string) string {
	return utils.GenerateRuntimeObjectName(backstageName, "backstage-dynamic-plugins")
}

func IsOperatorDPProcessing() bool {
	return utils.BoolEnvVar(OperatorDPProcessingEnvVar, false)
}

func (p *DynamicPlugins) Object() runtime.Object {

	if IsOperatorDPProcessing() {
		if p.enabledPluginsCM == nil {
			return nil
		}
		return p.enabledPluginsCM
	}

	if p.ConfigMap == nil {
		return nil
	}
	return p.ConfigMap
}

// implementation of RuntimeObject interface
func (p *DynamicPlugins) GetKey() string {
	return DynamicPluginsKey
}

func (p *DynamicPlugins) addToModel(
	model *BackstageModel, backstage api.Backstage, config runtime.Object, scheme *runtime.Scheme,
) error {
	p.model = model

	// Validate mutual exclusivity between dynamicPlugins and dynamicPluginsConfigMapName
	if backstage.Spec.Application != nil &&
		len(backstage.Spec.Application.DynamicPlugins) > 0 &&
		backstage.Spec.Application.DynamicPluginsConfigMapName != "" {
		return fmt.Errorf("dynamicPlugins and dynamicPluginsConfigMapName are mutually exclusive")
	}

	if config != nil {
		p.ConfigMap = config.(*corev1.ConfigMap)
		// Validate the ConfigMap has required data
		if p.ConfigMap.Data == nil || p.ConfigMap.Data[DynamicPluginsFile] == "" {
			return fmt.Errorf("dynamic plugin configMap expects '%s' Data key", DynamicPluginsFile)
		}
	}

	// Determine source of user-defined plugins (CR inline or external ConfigMap)
	var userPluginsData string

	if backstage.Spec.Application != nil && len(backstage.Spec.Application.DynamicPlugins) > 0 {
		// Get plugins from CR inline configuration
		data, err := convertInlinePlugins(backstage.Spec.Application.DynamicPlugins)
		if err != nil {
			return fmt.Errorf("failed to convert inline plugins: %w", err)
		}
		userPluginsData = data
	} else if backstage.Spec.Application != nil && backstage.Spec.Application.DynamicPluginsConfigMapName != "" {
		// Get plugins from external ConfigMap
		specPlugins := &p.model.ExternalConfig.DynamicPlugins
		if specPlugins.Data == nil || specPlugins.Data[DynamicPluginsFile] == "" {
			return fmt.Errorf("dynamic plugin configMap expects '%s' Data key", DynamicPluginsFile)
		}
		userPluginsData = specPlugins.Data[DynamicPluginsFile]
	}

	// Process user plugins if present
	if userPluginsData != "" {
		if p.ConfigMap != nil {
			// Merge user plugins with default config
			mergedData, err := MergePluginsData(p.ConfigMap.Data[DynamicPluginsFile], userPluginsData)
			if err != nil {
				return fmt.Errorf("failed to merge dynamic plugins config: %w", err)
			}
			p.ConfigMap.Data[DynamicPluginsFile] = mergedData
		} else {
			// No default config - create a fresh ConfigMap with user plugins
			p.ConfigMap = &corev1.ConfigMap{
				Data: map[string]string{DynamicPluginsFile: userPluginsData},
			}
		}
	}

	if IsOperatorDPProcessing() && p.ConfigMap != nil {

		p.enabledPlugins = make([]DynaPlugin, 0)
		pluginsData, err := GetPluginsData(p.ConfigMap)
		if err != nil {
			return err
		}
		packages := []string{}
		for _, plugin := range pluginsData {
			// Warn if package name contains "!plugin-path" syntax (multi-plugin package)

			if !plugin.IsDisabled() {

				if idx := strings.Index(plugin.Package, "!"); idx != -1 {
					klog.Warningf("package %q contains '!plugin-path' syntax", plugin.Package)
				}
				// Apply mirror transformation to OCI package URLs only
				plugin.Package = ApplyMirror(plugin.Package, p.model.ExternalConfig.Mirrors)

				p.enabledPlugins = append(p.enabledPlugins, plugin)
				// Build package entry: "url integrity"
				// Integrity is respected for HTTP and npm packages, ignored for OCI
				packages = append(packages, plugin.Package+" "+plugin.Integrity)
			}
		}

		p.enabledPluginsCM = &corev1.ConfigMap{
			TypeMeta: metav1.TypeMeta{
				APIVersion: corev1.SchemeGroupVersion.String(),
				Kind:       "ConfigMap",
			},
			ObjectMeta: metav1.ObjectMeta{
				Name:      DynamicPluginsDefaultName(backstage.Name),
				Namespace: backstage.Namespace,
			},
			Data: map[string]string{"packages.txt": strings.Join(packages, "\n")},
		}
		setMetaInfo(p.enabledPluginsCM, backstage, scheme)

	}

	p.setMetaInfo(backstage, scheme)
	// Always add wrapper to model (unconditional)
	model.setRuntimeObject(p)

	return nil
}

// ConfigMap name must be the same as
// (deployment.yaml).spec.template.spec.volumes.name.dynamic-plugins-conf.ConfigMap.name
func (p *DynamicPlugins) updateAndValidate(backstage api.Backstage, scheme *runtime.Scheme) error {

	// Only proceed if there's a ConfigMap to mount or dynamic plugins config in spec
	if p.ConfigMap == nil && (backstage.Spec.Application == nil ||
		(backstage.Spec.Application.DynamicPluginsConfigMapName == "" &&
			len(backstage.Spec.Application.DynamicPlugins) == 0)) {
		// No dynamic plugins configuration, nothing to do
		return nil
	}

	deployment := p.model.getDeployment()
	if deployment == nil {
		return fmt.Errorf("backstage deployment not found in model")
	}

	_, initContainer := p.getInitContainer()
	if initContainer == nil {
		return fmt.Errorf("failed to find initContainer named %s", dynamicPluginInitContainerName)
	}

	if p.enabledPluginsCM != nil {

		if err := deployment.mountFilesFrom(
			containersFilter{names: []string{dynamicPluginInitContainerName}}, ConfigMapObjectKind,
			p.enabledPluginsCM.Name, initContainer.WorkingDir, "packages.txt", true, utils.SortedKeys(p.enabledPluginsCM.Data),
		); err != nil {
			return fmt.Errorf("failed to mount dynamic plugins configMap: %w", err)
		}
		return nil
	}

	if err := deployment.mountFilesFrom(
		containersFilter{names: []string{dynamicPluginInitContainerName}}, ConfigMapObjectKind,
		p.ConfigMap.Name, initContainer.WorkingDir, DynamicPluginsFile, true, utils.SortedKeys(p.ConfigMap.Data),
	); err != nil {
		return fmt.Errorf("failed to mount dynamic plugins configMap: %w", err)
	}

	return nil
}

func (p *DynamicPlugins) setMetaInfo(backstage api.Backstage, scheme *runtime.Scheme) {
	if p.ConfigMap != nil {
		p.ConfigMap.SetName(DynamicPluginsDefaultName(backstage.Name))
		setMetaInfo(p.ConfigMap, backstage, scheme)
	}
}

// Dependencies returns a list of plugin dependencies
func (p *DynamicPlugins) Dependencies() ([]PluginDependency, error) {
	// ps := p.dynaPlugins
	ps, err := GetPluginsData(p.ConfigMap)
	if err != nil {
		return nil, err
	}

	result := make([]PluginDependency, 0)

	for _, pp := range ps {
		if pp.IsDisabled() {
			continue
		}

		result = append(result, pp.Dependencies...)
	}

	return result, nil
}

// returns a list of plugins from the configMap
func GetPluginsData(cm *corev1.ConfigMap) ([]DynaPlugin, error) {
	if cm == nil {
		return []DynaPlugin{}, nil
	}

	data := cm.Data[DynamicPluginsFile]
	if data == "" {
		return []DynaPlugin{}, nil
	}

	var pluginsConfig DynaPluginsConfig
	err := yaml.Unmarshal([]byte(data), &pluginsConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal dynamic plugins data: %w", err)
	}

	return pluginsConfig.Plugins, nil
}

func (p *DynamicPlugins) getInitContainer() (int, *corev1.Container) {
	deployment := p.model.getDeployment()
	if deployment == nil {
		return -1, nil
	}
	i, initContainer := DynamicPluginsInitContainer(deployment.podSpec().InitContainers)
	if initContainer == nil {
		return i, nil
	}
	// Override image with env var, but only when NOT using operator DP processing.
	// When OPERATOR_DP_PROCESSING=true, the init container image is already set
	// to RELATED_IMAGE_plugin_installer in deployment.addToModel() and should not be overwritten.
	if !IsOperatorDPProcessing() && os.Getenv(BackstageImageEnvVar) != "" {
		initContainer.Image = os.Getenv(BackstageImageEnvVar)
	}
	return i, initContainer
}

// returns initContainer supposed to initialize DynamicPlugins
func DynamicPluginsInitContainer(initContainers []corev1.Container) (int, *corev1.Container) {
	for i := range initContainers {
		if initContainers[i].Name == dynamicPluginInitContainerName {
			return i, &initContainers[i]
		}
	}
	return -1, nil
}

// convertInlinePlugins converts API v1alpha5 DynamicPluginConfig to internal DynaPlugin format
// and marshals it to YAML string suitable for merging
func convertInlinePlugins(inlinePlugins []v1alpha5.DynamicPluginConfig) (string, error) {
	if len(inlinePlugins) == 0 {
		return "", nil
	}

	dynaPlugins := make([]DynaPlugin, 0, len(inlinePlugins))

	for _, p := range inlinePlugins {
		dynaPlugin := DynaPlugin{
			Package:   p.Package,
			Enabled:   p.Enabled,
			Integrity: p.Integrity,
		}

		// Convert PluginConfig from JSON to map[string]interface{}
		if p.PluginConfig != nil && len(p.PluginConfig.Raw) > 0 {
			var pluginConfig map[string]interface{}
			if err := json.Unmarshal(p.PluginConfig.Raw, &pluginConfig); err != nil {
				return "", fmt.Errorf("failed to unmarshal pluginConfig for package %s: %w", p.Package, err)
			}
			dynaPlugin.PluginConfig = pluginConfig
		}

		dynaPlugins = append(dynaPlugins, dynaPlugin)
	}

	config := DynaPluginsConfig{
		Plugins: dynaPlugins,
	}

	data, err := yaml.Marshal(config)
	if err != nil {
		return "", fmt.Errorf("failed to marshal inline plugins: %w", err)
	}

	return string(data), nil
}

// MergePluginsData merges the base (default) dynamic plugins data with the
// user overlay. When the Operator processes dynamic plugins itself
// (OPERATOR_DP_PROCESSING=true) all references must resolve inline; otherwise
// unresolved references are left for the installation script to resolve from
// included files.
func MergePluginsData(firstData, secondData string) (string, error) {
	return dpconfig.MergePluginsData(firstData, secondData, !IsOperatorDPProcessing())
}
