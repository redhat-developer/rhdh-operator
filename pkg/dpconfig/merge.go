package dpconfig

import (
	"fmt"

	"gopkg.in/yaml.v2"
)

// MergePluginsData merges two dynamic-plugins.yaml documents: firstData holds
// the base (default) plugins and secondData the overlay (user) plugins.
//
// References (ref:// and {{inherit}}) in the overlay are resolved against the
// base entries first. When allowUnresolved is true, references without a
// matching inline OCI package are left for a downstream installer to resolve
// from included files; when false, unresolved references and package formats
// that only a downstream installer understands are an error.
//
// The merged plugin list is keyed by the full package string: a tag-only
// override is a distinct entry, not a replacement of the default.
func MergePluginsData(firstData, secondData string, allowUnresolved bool) (string, error) {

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
	resolvedPlugins, err := ResolveReferences(secondPluginsConfig.Plugins, firstPluginsConfig.Plugins, allowUnresolved)
	if err != nil {
		return "", err
	}
	secondPluginsConfig.Plugins = resolvedPlugins

	merged := MergePluginLists(firstPluginsConfig.Plugins, secondPluginsConfig.Plugins)
	mergedPluginsConfig.Plugins = merged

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

// MergePluginLists merges overlay plugins into base plugins.
//
// The full package string is the merge key: entries with different versions
// (tag-only overrides) coexist. For a matching key the overlay supplies
// pluginConfig, dependencies, integrity and the enabled/disabled state, with
// these rules:
//   - pluginConfig replaces the base fragment wholesale when supplied
//   - dependencies replace the base list when supplied (explicit empty clears it)
//   - integrity overrides when non-empty
//   - enabled takes precedence over the deprecated disabled key; an overlay
//     entry without either is enabled
func MergePluginLists(basePlugins, overlayPlugins []DynaPlugin) []DynaPlugin {
	pluginMap := make(map[string]DynaPlugin)
	for _, plugin := range basePlugins {
		pluginMap[plugin.Package] = plugin
	}
	for _, plugin := range overlayPlugins {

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
				existingPlugin.Enabled = boolPtr(true)
				existingPlugin.Disabled = nil
			}
			pluginMap[plugin.Package] = existingPlugin
		} else {
			pluginMap[plugin.Package] = plugin
		}
	}

	mergedPlugins := make([]DynaPlugin, 0, len(pluginMap))
	for _, plugin := range pluginMap {
		mergedPlugins = append(mergedPlugins, plugin)
	}
	return mergedPlugins
}

func boolPtr(b bool) *bool {
	return &b
}
