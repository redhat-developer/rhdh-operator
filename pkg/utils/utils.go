// Package utils holds helpers with no Kubernetes dependencies.
//
// Keep it that way. Go links at package granularity, so a single Kubernetes
// import here is paid for by every importer - including the plugin-installer
// binary, which only wants the env var helpers. Anything needing apimachinery,
// controller-runtime or kustomize belongs in pkg/utils/kubeutils.
package utils

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/exp/maps"
)

const maxK8sResourceNameLength = 63

const (
	BackstageAppLabel      = "app.kubernetes.io/name"
	BackstageAppName       = "backstage"
	BackstageDBAppName     = "backstage-psql"
	BackstageInstanceLabel = "app.kubernetes.io/instance"

	// OpenShift topology view labels and annotations.
	// See https://github.com/redhat-developer/app-labels/blob/master/labels-annotation-for-openshift.adoc
	OpenShiftRuntimeLabel   = "app.openshift.io/runtime"
	OpenShiftConnectsToAnno = "app.openshift.io/connects-to"
)

func SetKubeLabels(labels map[string]string, backstageName string) map[string]string {
	if labels == nil {
		labels = map[string]string{}
	}
	labels[BackstageAppLabel] = BackstageAppName
	labels[BackstageInstanceLabel] = backstageName

	return labels
}

// GenerateLabel generates backstage-{Id} for labels or selectors
func GenerateLabel(labels *map[string]string, name string, value string) {
	if *labels == nil {
		*labels = map[string]string{}
	}
	(*labels)[name] = value
}

// GenerateRuntimeObjectName generates name using BackstageCR name and objectType which is ConfigObject Key without
// '.yaml' (like 'deployment')
func GenerateRuntimeObjectName(backstageCRName string, objectType string) string {
	return fmt.Sprintf("%s-%s", objectType, backstageCRName)
}

// GenerateVolumeNameFromCmOrSecret generates volume name for mounting ConfigMap or Secret.
//
// It does so by converting the input name to an RFC 1123-compliant value, which is required by Kubernetes,
// even if the input CM/Secret name can be a valid DNS subdomain.
//
// See https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names
func GenerateVolumeNameFromCmOrSecret(cmOrSecretName string) string {
	return ToRFC1123Label(cmOrSecretName)
}

func BackstageAppLabelValue(backstageName string) string {
	return fmt.Sprintf("%s-%s", BackstageAppName, backstageName)
}

func BackstageDbAppLabelValue(backstageName string) string {
	return fmt.Sprintf("%s-%s", BackstageDBAppName, backstageName)
}

// ReadPlatformPatch reads the platform-specific patch file if it exists
func ReadPlatformPatch(path string, platformExt string) ([]byte, error) {
	fpath := filepath.Clean(path + "." + platformExt)
	b, err := os.ReadFile(fpath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to read platform patch: %w", err)
	}
	return b, nil
}

func DefFile(key string) string {
	return filepath.Join(os.Getenv("LOCALBIN"), "default-config", key)
}

func GeneratePassword(length int) (string, error) {
	buff := make([]byte, length)
	if _, err := rand.Read(buff); err != nil {
		return "", err
	}
	// Encode the password to prevent special characters
	return base64.StdEncoding.EncodeToString(buff), nil
}

// ToRFC1123Label converts the given string into a valid Kubernetes label name (RFC 1123-compliant).
// See https://kubernetes.io/docs/concepts/overview/working-with-objects/names/ for more details about the requirements.
// It will replace any invalid characters with a dash and drop any leading or trailing dashes.
func ToRFC1123Label(str string) string {
	const dash = "-"

	name := strings.ToLower(str)

	// Replace all invalid characters with a dash
	re := regexp.MustCompile(`[^a-z0-9-]`)
	name = re.ReplaceAllString(name, dash)

	// Replace consecutive dashes with a single dash
	reConsecutiveDashes := regexp.MustCompile(`-+`)
	name = reConsecutiveDashes.ReplaceAllString(name, dash)

	// Truncate to maxK8sResourceNameLength characters if necessary
	if len(name) > maxK8sResourceNameLength {
		name = name[:maxK8sResourceNameLength]
	}

	// Continue trimming leading and trailing dashes if necessary
	for strings.HasPrefix(name, dash) || strings.HasSuffix(name, dash) {
		name = strings.Trim(name, dash)
	}

	return name
}

// SortedKeys returns the keys of a map in sorted order.
func SortedKeys[M ~map[K]V, K ~string, V any](m M) []K {
	keys := maps.Keys(m)
	slices.Sort(keys)
	return keys
}

func BoolEnvVar(envvar string, def bool) bool {
	if envValue, ok := os.LookupEnv(envvar); ok {
		if ret, err := strconv.ParseBool(envValue); err == nil {
			return ret
		}
	}
	return def
}

func IntEnvVar(envvar string, def int) int {
	if envValue, ok := os.LookupEnv(envvar); ok {
		if ret, err := strconv.Atoi(envValue); err == nil {
			return ret
		}
	}
	return def
}

func StringEnvVar(envvar string, def string) string {
	if envValue, ok := os.LookupEnv(envvar); ok {
		return envValue
	}
	return def
}

// ParseCommaSeparatedString parses a comma-separated string into a slice of strings.
// It trims whitespace from each part and ignores empty parts.
func ParseCommaSeparated(input string) []string {
	result := make([]string, 0)
	for _, part := range strings.Split(input, ",") {
		t := strings.TrimSpace(part)
		if t != "" {
			result = append(result, t)
		}
	}
	return result
}

// HasSchemePrefix checks if url starts with the given URI scheme (case-insensitive per RFC 3986).
// URI schemes are case-insensitive, so this handles FILE:, File:, OCI://, oci://, HTTPS://, etc.
// Local path prefix "./" is NOT a URI scheme and should be checked case-sensitively.
func HasSchemePrefix(url, scheme string) bool {
	if len(url) < len(scheme) {
		return false
	}
	return strings.EqualFold(url[:len(scheme)], scheme)
}

func IsYamlFile(filename string) bool {
	ext := filepath.Ext(filename)
	return ext == ".yaml" || ext == ".yml"
}

func DirectoryExists(path string) bool {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return false
	}
	return info.IsDir()
}
