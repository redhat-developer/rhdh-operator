package model

import (
	"errors"
	"fmt"
	"strings"

	"github.com/redhat-developer/rhdh-operator/pkg/utils"
)

const inheritSuffix = ":{{inherit}}"
const refPrefix = "ref://"
const ociPrefix = "oci://"
const httpsPrefix = "https://"

// httpPrefix constant is used to DETECT and REJECT insecure HTTP URLs.
// Not an actual HTTP usage - it's a security check pattern.
const httpPrefix = "http://" // NOSONAR - String constant for security validation, not HTTP usage

const localPrefix = "./"

// filePrefix constant is used to DETECT and REJECT insecure file: URLs.
// Not an actual file: usage - it's a security check pattern.
const filePrefix = "file:" // NOSONAR - String constant for security validation, not file: usage

var (
	errPluginReferenceNotFound = errors.New("plugin not found in default plugins")
	errPluginReferenceNonOCI   = errors.New("only OCI references are supported")
)

// HasSchemePrefix checks if the plugin's package URL starts with the given URI scheme.
// URI schemes are case-insensitive per RFC 3986 (OCI://, oci://, FILE:, file:, etc. all match).
func (p *DynaPlugin) HasSchemePrefix(scheme string) bool {
	return utils.HasSchemePrefix(p.Package, scheme)
}

// resolveReferences resolves all reference types in plugin package URLs.
//
// Supported package URL formats:
//
// Catalog references (resolved by plugin name lookup):
//   - ref://plugin-name: Returns full package URL from base plugins matching by name.
//     Example: ref://backstage-plugin-catalog → oci://quay.io/rhdh/backstage-plugin-catalog@sha256:abc123
//   - oci://...{{inherit}}: Inherits version/digest from base plugins matching by name.
//     The registry/path in the user URL is ignored - only the plugin name matters.
//     Example: oci://any-registry/backstage-plugin-catalog:{{inherit}}
//     → oci://quay.io/rhdh/backstage-plugin-catalog@sha256:abc123
//     User can override !plugin-path: oci://x/plugin:{{inherit}}!custom-path
//     → uses custom-path instead of base's path
//
// Direct links (no resolution needed):
//   - oci://...: OCI image reference (RECOMMENDED for production - digest-pinned)
//   - https://...: HTTPS URL to plugin archive (recommended with integrity hash)
//   - ./path: Local filesystem path (pre-bundled plugins in container image)
//
// Development/testing only (requires ALLOW_INSECURE_PACKAGE_URLS=true):
//   - http://...: HTTP URL to plugin archive (INSECURE - vulnerable to MITM attacks)
//   - file:...: Absolute filesystem path (INSECURE - no integrity verification)
//
// When allowUnresolved is true, references without a matching inline OCI package
// are left for the script to resolve from included files. Formats supported only
// by the installation script are also left unchanged.
func resolveReferences(plugins []DynaPlugin, basePlugins []DynaPlugin, allowUnresolved bool) ([]DynaPlugin, error) {
	resolved := make([]DynaPlugin, len(plugins))
	copy(resolved, plugins)

	for i := range resolved {
		plugin := &resolved[i]
		if plugin.Package == "" {
			continue
		}

		var err error
		var packageURL string

		switch {
		case plugin.HasSchemePrefix(refPrefix):
			// Catalog search by name
			packageURL, err = resolveRefReference(plugin.Package, basePlugins)
		case strings.Contains(plugin.Package, inheritSuffix):
			// Catalog search by name, inherit version/digest
			packageURL, err = resolveInheritReference(plugin.Package, basePlugins)
		case plugin.IsDirectLink():
			// Direct link - validate and continue
			if err := plugin.ValidatePackageURLSecurity(); err != nil {
				return nil, fmt.Errorf("plugin %q: %w", plugin.Name(), err)
			}
			continue
		default:
			if allowUnresolved {
				continue
			}
			return nil, fmt.Errorf(
				"unsupported package URL format %q: must start with oci://, https://, http://, ./ "+
					"or use ref:// for catalog lookup",
				plugin.Package)
		}

		if err != nil {
			if allowUnresolved && (errors.Is(err, errPluginReferenceNotFound) || errors.Is(err, errPluginReferenceNonOCI)) {
				continue
			}
			return nil, err
		}
		plugin.Package = packageURL

		// Validate resolved package URL security (file: and http:// require ALLOW_INSECURE_PACKAGE_URLS=true)
		if err := plugin.ValidatePackageURLSecurity(); err != nil {
			return nil, fmt.Errorf("plugin %q: %w", plugin.Name(), err)
		}
	}

	return resolved, nil
}

// IsDirectLink returns true if the package URL is a direct link that doesn't need resolution.
// URI schemes are case-insensitive per RFC 3986 (OCI://, oci://, HTTPS://, etc. are all matched).
// Local path prefix "./" remains case-sensitive as it's not a URI scheme.
func (p *DynaPlugin) IsDirectLink() bool {
	return p.HasSchemePrefix(ociPrefix) ||
		p.HasSchemePrefix(httpsPrefix) ||
		p.HasSchemePrefix(httpPrefix) ||
		strings.HasPrefix(p.Package, localPrefix) ||
		p.HasSchemePrefix(filePrefix)
}

// ValidatePackageURLSecurity checks if the package URL uses insecure schemes (file: or http://).
// Returns an error if the URL is insecure and ALLOW_INSECURE_PACKAGE_URLS is not set to "true".
// This validation ensures production deployments use secure package sources (oci://, https://).
// URI schemes are case-insensitive per RFC 3986 (FILE:, File:, HTTP:// are all matched).
func (p *DynaPlugin) ValidatePackageURLSecurity() error {
	allowInsecure := utils.BoolEnvVar(AllowInsecurePackageURLsEnvVar, false)

	if p.HasSchemePrefix(filePrefix) && !allowInsecure {
		return fmt.Errorf(
			"file: URLs are not allowed in production (found %q). "+
				"file: URLs lack integrity verification and provenance. "+
				"Use oci:// or https:// with integrity hash instead. "+
				"For development/testing only, set ALLOW_INSECURE_PACKAGE_URLS=true in the operator deployment",
			p.Package)
	}

	if p.HasSchemePrefix(httpPrefix) && !allowInsecure {
		return fmt.Errorf(
			"http:// URLs are not allowed in production (found %q). "+
				"http:// URLs are vulnerable to man-in-the-middle attacks. "+
				"Use https:// or oci:// instead. "+
				"For development/testing only, set ALLOW_INSECURE_PACKAGE_URLS=true in the operator deployment",
			p.Package)
	}

	return nil
}

// resolveInheritReference resolves a single {{inherit}} reference by looking up plugin by name.
// The registry and path in the user's URL are ignored - only the plugin name (last path component) matters.
//
// Examples:
//   - oci://any-registry/path/plugin-foo:{{inherit}} matches base plugin oci://quay.io/rhdh/plugin-foo@sha256:abc
//   - oci://x/plugin-foo:{{inherit}}!custom-path uses base's version but user's plugin-path
func resolveInheritReference(packageURL string, basePlugins []DynaPlugin) (string, error) {
	// Parse package to extract !plugin-path suffix if present
	// Use first ! to split, in case selector itself contains !
	var pluginPath string
	if idx := strings.Index(packageURL, "!"); idx != -1 {
		pluginPath = packageURL[idx:] // includes "!"
		packageURL = packageURL[:idx]
	}

	// Extract plugin name from the package URL (strip :{{inherit}} first)
	tempPackage := strings.Replace(packageURL, inheritSuffix, "", 1)
	tempPlugin := DynaPlugin{Package: tempPackage}
	pluginName := tempPlugin.Name()

	if pluginName == "" {
		return "", fmt.Errorf("cannot resolve {{inherit}} reference: unable to extract plugin name from %q", packageURL)
	}

	// Look up the plugin by name in basePlugins
	for i := range basePlugins {
		plugin := &basePlugins[i]
		if plugin.Package == "" {
			continue
		}
		if plugin.Name() == pluginName {
			if !plugin.HasSchemePrefix(ociPrefix) {
				return "", fmt.Errorf(
					"cannot resolve {{inherit}} reference: plugin %q has non-OCI package URL %q: %w",
					pluginName, plugin.Package, errPluginReferenceNonOCI)
			}
			fullURL := plugin.Package

			// If user specified !plugin-path, use it; otherwise use full default URL
			if pluginPath != "" {
				// Extract image part from default (without !plugin-path)
				// Use first ! to strip, in case selector itself contains !
				if idx := strings.Index(fullURL, "!"); idx != -1 {
					fullURL = fullURL[:idx]
				}
				return fullURL + pluginPath, nil
			}

			return fullURL, nil
		}
	}

	return "", fmt.Errorf("cannot resolve {{inherit}} reference %q: %w", pluginName, errPluginReferenceNotFound)
}

// resolveRefReference resolves a ref:// reference by looking up plugin by name.
// Returns the full package URL from basePlugins for the plugin with matching name.
//
// Example: ref://backstage-plugin-catalog → oci://quay.io/rhdh/backstage-plugin-catalog@sha256:abc123
func resolveRefReference(packageURL string, basePlugins []DynaPlugin) (string, error) {
	// Extract the plugin name from ref://<plugin-name>
	// Need to handle case-insensitive scheme - extract everything after the scheme
	var refName string
	if utils.HasSchemePrefix(packageURL, refPrefix) {
		refName = packageURL[len(refPrefix):]
	}
	if refName == "" {
		return "", fmt.Errorf("invalid ref:// reference: empty plugin name in %q", packageURL)
	}

	// Look up the plugin by name in basePlugins
	for i := range basePlugins {
		plugin := &basePlugins[i]
		if plugin.Package == "" {
			continue
		}
		if plugin.Name() == refName {
			if !plugin.HasSchemePrefix(ociPrefix) {
				return "", fmt.Errorf(
					"cannot resolve ref:// reference: plugin %q has non-OCI package URL %q: %w",
					refName, plugin.Package, errPluginReferenceNonOCI)
			}
			return plugin.Package, nil
		}
	}

	return "", fmt.Errorf("cannot resolve ref:// reference %q: %w", refName, errPluginReferenceNotFound)
}

// Name extracts the plugin name from the package URL.
// For multi-plugin packages with !pluginPath, returns the pluginPath.
// For single-plugin packages, extracts the name from the URL.
// URI schemes are case-insensitive per RFC 3986.
//
// Examples:
//   - oci://quay.io/rhdh/backstage-plugin-techdocs@sha256:abc -> backstage-plugin-techdocs
//   - OCI://quay.io/rhdh/backstage-plugin-techdocs:1.0.0 -> backstage-plugin-techdocs
//   - oci://quay.io/rhdh/multi-plugin:1.0!plugin-A -> plugin-A
//   - https://example.com/path/backstage-plugin-foo-1.0.0.tgz -> backstage-plugin-foo
//   - ./dynamic-plugins/dist/backstage-plugin-techdocs -> backstage-plugin-techdocs
//   - file:/path/to/backstage-plugin-custom -> backstage-plugin-custom
//   - @backstage/plugin-catalog@1.0.0 -> plugin-catalog
//   - my-plugin@2.3.4 -> my-plugin
func (p *DynaPlugin) Name() string {
	packageURL := p.Package

	// If !plugin-path present, return it as the plugin name
	// Use first ! to split, in case selector itself contains !
	if idx := strings.Index(packageURL, "!"); idx != -1 {
		return packageURL[idx+1:]
	}

	// Handle OCI URLs (case-insensitive scheme check)
	if p.HasSchemePrefix(ociPrefix) {
		// Remove scheme prefix - need to find actual length after case-insensitive match
		url := packageURL[len(ociPrefix):]

		// Remove digest (@sha256:...)
		if idx := strings.LastIndex(url, "@"); idx != -1 {
			url = url[:idx]
		}

		// Require a path component (must have "/") - registry-only URLs are invalid
		idx := strings.LastIndex(url, "/")
		if idx == -1 {
			return ""
		}

		// Extract the last path component (the image name, possibly with tag)
		imageName := url[idx+1:]
		if imageName == "" {
			return ""
		}

		// Remove tag (:tag) from image name only (not port from registry)
		if idx := strings.LastIndex(imageName, ":"); idx != -1 {
			imageName = imageName[:idx]
		}

		return imageName
	}

	// Handle HTTP(S) URLs (case-insensitive scheme check)
	if p.HasSchemePrefix(httpsPrefix) || p.HasSchemePrefix(httpPrefix) {
		// Remove scheme - determine which one and remove it
		var url string
		if p.HasSchemePrefix(httpsPrefix) {
			url = packageURL[len(httpsPrefix):]
		} else {
			url = packageURL[len(httpPrefix):]
		}

		// Extract the last path component
		if idx := strings.LastIndex(url, "/"); idx != -1 {
			url = url[idx+1:]
		}

		// Strip query string if present
		if idx := strings.Index(url, "?"); idx != -1 {
			url = url[:idx]
		}

		// Strip common archive extensions
		url = strings.TrimSuffix(url, ".tgz")
		url = strings.TrimSuffix(url, ".tar.gz")

		// Strip version suffix (e.g., -1.0.0, -1.2.3-beta)
		url = stripVersionSuffix(url)

		return url
	}

	// Handle local paths (./path/to/plugin-name)
	if strings.HasPrefix(packageURL, localPrefix) {
		if idx := strings.LastIndex(packageURL, "/"); idx != -1 {
			return packageURL[idx+1:]
		}
		return packageURL
	}

	// Handle file: URLs (case-insensitive scheme check per RFC 3986)
	if p.HasSchemePrefix(filePrefix) {
		// Remove file: prefix
		path := packageURL[len(filePrefix):]
		// Remove trailing path separators (directory URLs can end with /)
		path = strings.TrimRight(path, "/")
		// Extract the last path component
		if idx := strings.LastIndex(path, "/"); idx != -1 {
			return path[idx+1:]
		}
		return path
	}

	// Handle npm packages (@scope/package@version or package@version)
	// npm packages don't have a URL scheme - detect by @ prefix or lack of known schemes
	if strings.HasPrefix(packageURL, "@") || !strings.Contains(packageURL, "://") {
		name := packageURL

		// Remove @npm: prefix if present (as the fetcher does)
		name = strings.TrimPrefix(name, "@npm:")

		// For scoped packages (@scope/package@version), extract after last /
		if strings.HasPrefix(name, "@") {
			if idx := strings.LastIndex(name, "/"); idx != -1 {
				name = name[idx+1:]
			}
		}

		// Remove version (@1.0.0) if present
		if idx := strings.Index(name, "@"); idx != -1 {
			name = name[:idx]
		}

		return name
	}

	// Unknown protocol - return empty string
	return ""
}

// stripVersionSuffix removes a trailing version suffix from a plugin name.
// For example: backstage-plugin-foo-1.0.0 -> backstage-plugin-foo
func stripVersionSuffix(name string) string {
	// Look for pattern: -<digit> which typically starts a version
	for i := len(name) - 1; i >= 0; i-- {
		if name[i] == '-' && i+1 < len(name) && name[i+1] >= '0' && name[i+1] <= '9' {
			return name[:i]
		}
	}
	return name
}
