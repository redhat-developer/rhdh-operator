package dpconfig

// MergePluginConfigs recursively merges src plugin config into dst. Maps are merged deeply, other values are
// overwritten.
func MergePluginConfigs(dst, src map[string]interface{}) {
	for k, srcVal := range src {
		srcMap := toStringKeyedMap(srcVal)
		if dstVal, exists := dst[k]; exists {
			dstMap := toStringKeyedMap(dstVal)
			if srcMap != nil && dstMap != nil {
				MergePluginConfigs(dstMap, srcMap)
				dst[k] = dstMap
				continue
			}
		}
		// Assign new value, converting maps to string-keyed
		if srcMap != nil {
			dst[k] = srcMap
		} else {
			dst[k] = srcVal
		}
	}
}

// toStringKeyedMap converts map[interface{}]interface{} (from yaml.v2) to map[string]interface{}.
// Returns the map as-is if already string-keyed, or nil if not a map.
func toStringKeyedMap(v interface{}) map[string]interface{} {
	switch m := v.(type) {
	case map[string]interface{}:
		return m
	case map[interface{}]interface{}:
		result := make(map[string]interface{})
		for key, val := range m {
			result[key.(string)] = val
		}
		return result
	}
	return nil
}
