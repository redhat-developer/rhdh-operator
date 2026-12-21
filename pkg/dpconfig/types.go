package dpconfig

import "gopkg.in/yaml.v2"

// DynaPluginsConfig is the on-disk format of dynamic-plugins.yaml files:
// a list of relative includes plus the plugin entries of that file.
type DynaPluginsConfig struct {
	// We do not really support nested Includes here; includes are processed
	// by the caller (installation script or Operator), which loads them in
	// declared order before merging the plugin entries.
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

// IsDisabled resolves the effective disabled state from the Enabled and
// Disabled fields. Enabled takes precedence when both are set. When neither
// is set the plugin is considered enabled (not disabled), preserving previous behaviour.
func (p DynaPlugin) IsDisabled() bool {
	if p.Enabled != nil {
		return !*p.Enabled
	}
	return p.Disabled != nil && *p.Disabled
}

// ParsePluginsConfig parses dynamic-plugins.yaml content.
func ParsePluginsConfig(data string) (DynaPluginsConfig, error) {
	var config DynaPluginsConfig
	if err := yaml.Unmarshal([]byte(data), &config); err != nil {
		return DynaPluginsConfig{}, err
	}
	return config, nil
}
