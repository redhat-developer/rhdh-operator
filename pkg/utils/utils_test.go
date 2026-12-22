package utils

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestToRFC1123Label(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		// The inputs below are all valid names for K8s ConfigMaps or Secrets.

		{
			name: "should replace invalid characters with a dash",
			in:   "kube-root-ca.crt",
			want: "kube-root-ca-crt",
		},
		{
			name: "all-numeric string should remain unchanged",
			in:   "123456789",
			want: "123456789",
		},
		{
			name: "should truncate up to the maximum length and remove leading and trailing dashes",
			in:   "ppxkgq.df-yyatvyrgjtwivunibicne-bvyyotvonbrtfv-awylmrez.ksvqjw-z.xpgdi", /* 70 characters */
			want: "ppxkgq-df-yyatvyrgjtwivunibicne-bvyyotvonbrtfv-awylmrez-ksvqjw",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ToRFC1123Label(tt.in); got != tt.want {
				t.Errorf("ToRFC1123Label() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestBoolEnvVar(t *testing.T) {

	// not defined - true
	assert.True(t, BoolEnvVar("MyVar", true))
	// false
	t.Setenv("MyVar", "false")
	assert.False(t, BoolEnvVar("MyVar", true))
	// anything else than eligible to false - true
	t.Setenv("MyVar", "anything")
	assert.True(t, BoolEnvVar("anything", true))
}

func TestCommaSeparated(t *testing.T) {
	assert.Equal(t, []string{}, ParseCommaSeparated(""))
	assert.Equal(t, []string{"value1"}, ParseCommaSeparated("value1"))
	assert.Equal(t, []string{"value1", "value2", "value3"}, ParseCommaSeparated("value1,value2,value3"))
	assert.Equal(t, []string{"value1", "value2", "value3"}, ParseCommaSeparated("value1, value2, value3"))
	assert.Equal(t, []string{"value1", "value2"}, ParseCommaSeparated(",value1,value2,"))
}

func TestHasSchemePrefix(t *testing.T) {
	tests := []struct {
		name     string
		url      string
		scheme   string
		expected bool
	}{
		// Case-insensitive URI schemes (RFC 3986)
		{"oci lowercase", "oci://registry/image", "oci://", true},
		{"oci uppercase", "OCI://registry/image", "oci://", true},
		{"oci mixed case", "Oci://registry/image", "oci://", true},
		{"https lowercase", "https://example.com", "https://", true},
		{"https uppercase", "HTTPS://example.com", "https://", true},
		{"https mixed case", "Https://example.com", "https://", true},
		{"http lowercase", "http://example.com", "http://", true},
		{"http uppercase", "HTTP://example.com", "http://", true},
		{"file lowercase", "file:/path/to/file", "file:", true},
		{"file uppercase", "FILE:/path/to/file", "file:", true},
		{"file mixed case", "File:/path/to/file", "file:", true},

		// No match cases
		{"wrong scheme", "oci://registry/image", "https://", false},
		{"too short", "oci", "oci://", false},
		{"empty url", "", "oci://", false},
		{"partial match", "oci:/registry", "oci://", false},

		// Local path prefix (not a URI scheme, but included for completeness)
		{"local path", "./path/to/file", "./", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := HasSchemePrefix(tt.url, tt.scheme)
			assert.Equal(t, tt.expected, result, "HasSchemePrefix(%q, %q) = %v, want %v", tt.url, tt.scheme, result, tt.expected)
		})
	}
}
