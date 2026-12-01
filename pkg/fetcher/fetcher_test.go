package fetcher

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValidatePackageURLSecurity(t *testing.T) {
	tests := []struct {
		name        string
		url         string
		envValue    string
		expectError bool
		errorMsg    string
	}{
		{
			name:        "file: URL blocked by default",
			url:         "file:/tmp/plugin.tgz",
			envValue:    "",
			expectError: true,
			errorMsg:    "file: URLs are not allowed",
		},
		{
			name:        "file: URL allowed with env var",
			url:         "file:/tmp/plugin.tgz",
			envValue:    "true",
			expectError: false,
		},
		{
			name:        "http:// URL blocked by default",
			url:         "http://example.com/plugin.tgz",
			envValue:    "",
			expectError: true,
			errorMsg:    "http:// URLs are not allowed",
		},
		{
			name:        "http:// URL allowed with env var",
			url:         "http://example.com/plugin.tgz",
			envValue:    "true",
			expectError: false,
		},
		{
			name:        "https:// URL always allowed",
			url:         "https://example.com/plugin.tgz",
			envValue:    "",
			expectError: false,
		},
		{
			name:        "oci:// URL always allowed",
			url:         "oci://quay.io/plugin@sha256:abc",
			envValue:    "",
			expectError: false,
		},
		{
			name:        "npm package always allowed",
			url:         "@backstage/plugin-catalog",
			envValue:    "",
			expectError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("ALLOW_INSECURE_PACKAGE_URLS", tt.envValue)

			err := validatePackageURLSecurity(tt.url)

			if tt.expectError {
				assert.Error(t, err)
				assert.Contains(t, err.Error(), tt.errorMsg)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}
