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
	"k8s.io/utils/ptr"

	"github.com/redhat-developer/rhdh-operator/api"
	"github.com/redhat-developer/rhdh-operator/api/v1alpha5"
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
const CatalogIndexImageEnvVar = "CATALOG_INDEX_IMAGE"

// PackagesFile is the resolved plugin list for the init container: enabled only, references resolved, mirrors applied
const PackagesFile = "packages.yaml"
const OperatorDPProcessingEnvVar = "OPERATOR_DP_PROCESSING"
const InstallDpImageEnvVar = "RELATED_IMAGE_plugin_installer"
const AllowInsecurePackageURLsEnvVar = "ALLOW_INSECURE_PACKAGE_URLS"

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

type DynaPluginsConfig struct {
	// we do not really support Includes here, that's what is processed by the installation script
	// in the dynamic-plugins container. Keeping it here for the sake of completeness
	Includes []string     `yaml:"includes,omitempty"`
	Plugins  []DynaPlugin `yaml:"plugins,omitempty"`
}

// DynaPlugin represents a dynamic plugin entry. Disabled is deprecated; nil
// means the legacy key was not supplied in YAML.
type DynaPlugin struct {
	Package      string                 `yaml:"package,omitempty"`
	Integrity    string                 `yaml:"integrity,omitempty"`
	Enabled      *bool                  `yaml:"enabled,omitempty"`
	Disabled     *bool                  `yaml:"disabled,omitempty"`
	PluginConfig map[string]interface{} `yaml:"pluginConfig,omitempty"`
	Dependencies []PluginDependency     `yaml:"dependencies,omitempty"`
}

type PluginDependency struct {
	Ref string `yaml:"ref"`
}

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
		packages := DynaPluginsConfig{}
		for _, plugin := range pluginsData {
			// Warn if package name contains "!plugin-path" syntax (multi-plugin package)

			if !plugin.IsDisabled() {

				if idx := strings.Index(plugin.Package, "!"); idx != -1 {
					klog.Warningf("package %q contains '!plugin-path' syntax", plugin.Package)
				}
				// Apply mirror transformation to OCI package URLs only
				plugin.Package = ApplyMirror(plugin.Package, p.model.ExternalConfig.Mirrors, false)

				p.enabledPlugins = append(p.enabledPlugins, plugin)
				// Integrity is respected for HTTP and npm packages, ignored for OCI
				packages.Plugins = append(packages.Plugins,
					DynaPlugin{Package: plugin.Package, Integrity: plugin.Integrity})
			}
		}

		packagesData, err := yaml.Marshal(packages)
		if err != nil {
			return fmt.Errorf("failed to marshal resolved plugin packages: %w", err)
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
			Data: map[string]string{PackagesFile: string(packagesData)},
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

	_, initContainer := p.getInitContainer()
	if initContainer == nil {
		return fmt.Errorf("failed to find initContainer named %s", dynamicPluginInitContainerName)
	}

	// The init container pulls the catalog index itself - it writes catalog entities to a
	// volume the backstage container reads - so it needs the mirrored reference, not ours.
	mirrorCatalogIndexImage(initContainer, p.model.ExternalConfig.Mirrors)

	deployment := p.model.getDeployment()
	if deployment == nil {
		return fmt.Errorf("backstage deployment not found in model")
	}

	if p.enabledPluginsCM != nil {

		if err := deployment.mountFilesFrom(
			containersFilter{names: []string{dynamicPluginInitContainerName}}, ConfigMapObjectKind,
			p.enabledPluginsCM.Name, initContainer.WorkingDir, PackagesFile, true, utils.SortedKeys(p.enabledPluginsCM.Data),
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

// IsDisabled resolves the effective disabled state from the Enabled and
// Disabled fields. Enabled takes precedence when both are set. When neither
// is set the plugin is considered enabled (not disabled), preserving previous behaviour.
func (p DynaPlugin) IsDisabled() bool {
	if p.Enabled != nil {
		return !*p.Enabled
	}
	return p.Disabled != nil && *p.Disabled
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

func MergePluginsData(firstData, secondData string) (string, error) {

	if firstData == "" {
		return secondData, nil
	}

	if secondData == "" {
		return firstData, nil
	}

	var firstPluginsConfig, secondPluginsConfig, mergedPluginsConfig DynaPluginsConfig

	if err := yaml.Unmarshal([]byte(firstData), &firstPluginsConfig); err != nil {
		return "", fmt.Errorf("failed to unmarshal first ConfigMap data: %w", err)
	}

	if err := yaml.Unmarshal([]byte(secondData), &secondPluginsConfig); err != nil {
		return "", fmt.Errorf("failed to unmarshal second ConfigMap data: %w", err)
	}

	// Resolve references against inline OCI catalog entries before merging, even
	// when the installation script handles plugin installation. References without
	// a matching inline OCI package are left for the script to resolve from included files.
	var (
		resolvedPlugins []DynaPlugin
		err             error
	)
	if IsOperatorDPProcessing() {
		// Operator processing requires all references to resolve here.
		resolvedPlugins, err = resolveReferences(secondPluginsConfig.Plugins, firstPluginsConfig.Plugins, false)
	} else {
		// The init container can resolve references from included files.
		resolvedPlugins, err = resolveReferences(secondPluginsConfig.Plugins, firstPluginsConfig.Plugins, true)
	}
	if err != nil {
		return "", err
	}
	secondPluginsConfig.Plugins = resolvedPlugins

	// Merge Plugins by package field
	pluginMap := make(map[string]DynaPlugin)
	for _, plugin := range firstPluginsConfig.Plugins {
		pluginMap[plugin.Package] = plugin
	}
	for _, plugin := range secondPluginsConfig.Plugins {

		if existingPlugin, found := pluginMap[plugin.Package]; found {
			if plugin.PluginConfig != nil {
				existingPlugin.PluginConfig = plugin.PluginConfig
			}
			if plugin.Dependencies != nil {
				if len(plugin.Dependencies) > 0 {
					existingPlugin.Dependencies = plugin.Dependencies
				} else {
					// if dependencies is explicitly set to empty, clear it
					existingPlugin.Dependencies = []PluginDependency{}
				}
			}
			if plugin.Integrity != "" {
				existingPlugin.Integrity = plugin.Integrity
			}
			if plugin.Enabled != nil {
				existingPlugin.Enabled = plugin.Enabled
				// Drop a deprecated key inherited from the base, but preserve
				// one explicitly declared alongside enabled in the overlay.
				existingPlugin.Disabled = plugin.Disabled
			} else if plugin.Disabled != nil {
				// Preserve an explicitly supplied disabled value, including false.
				existingPlugin.Disabled = plugin.Disabled
				existingPlugin.Enabled = nil
			} else {
				// User added this plugin to overlay without specifying enabled/disabled
				// Default to enabled
				existingPlugin.Enabled = ptr.To(true)
				existingPlugin.Disabled = nil
			}
			pluginMap[plugin.Package] = existingPlugin
		} else {
			pluginMap[plugin.Package] = plugin
		}
	}
	mergedPluginsConfig.Plugins = make([]DynaPlugin, 0, len(pluginMap))
	for _, plugin := range pluginMap {
		mergedPluginsConfig.Plugins = append(mergedPluginsConfig.Plugins, plugin)
	}

	if secondPluginsConfig.Includes != nil && len(secondPluginsConfig.Includes) == 0 {
		// if includes is empty explicitly, clean it
		mergedPluginsConfig.Includes = make([]string, 0)
	} else {
		// otherwise merge ensuring uniqueness
		includeSet := make(map[string]struct{})
		for _, include := range firstPluginsConfig.Includes {
			includeSet[include] = struct{}{}
		}
		for _, include := range secondPluginsConfig.Includes {
			includeSet[include] = struct{}{}
		}
		mergedPluginsConfig.Includes = make([]string, 0, len(includeSet))
		for include := range includeSet {
			mergedPluginsConfig.Includes = append(mergedPluginsConfig.Includes, include)
		}
	}

	// Marshal the merged data back to YAML
	mergedData, err := yaml.Marshal(mergedPluginsConfig)
	if err != nil {
		return "", fmt.Errorf("failed to marshal merged plugins config: %w", err)
	}

	return string(mergedData), nil
}

// mirrorCatalogIndexImage rewrites the init container's CATALOG_INDEX_IMAGE through the
// configured registry mirrors. The value is always an OCI image, so the oci:// scheme is
// not required for it to be mirrored.
func mirrorCatalogIndexImage(initContainer *corev1.Container, mirrors *ImageDigestMirrors) {
	if mirrors == nil {
		return
	}
	for i := range initContainer.Env {
		env := &initContainer.Env[i]
		if env.Name != CatalogIndexImageEnvVar || env.Value == "" {
			continue
		}
		if mirrored := ApplyMirror(env.Value, mirrors, true); mirrored != env.Value {
			klog.V(1).Infof("catalog index image rewritten to mirror: %s -> %s", env.Value, mirrored)
			env.Value = mirrored
		}
		return
	}
}
