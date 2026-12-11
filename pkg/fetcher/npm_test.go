package fetcher

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ============================================================================
// Tests: parseNPMPackage()
// ============================================================================

func TestParseNPMPackage(t *testing.T) {
	tests := []struct {
		input           string
		expectedName    string
		expectedVersion string
	}{
		// Scoped packages with version
		{"@backstage/plugin-catalog@1.0.0", "@backstage/plugin-catalog", "1.0.0"},
		{"@scope/package@2.3.4", "@scope/package", "2.3.4"},

		// Unscoped packages with version
		{"lodash@4.17.21", "lodash", "4.17.21"},
		{"is-odd@3.0.1", "is-odd", "3.0.1"},

		// Without version (should return "latest")
		{"@backstage/plugin-catalog", "@backstage/plugin-catalog", "latest"},
		{"lodash", "lodash", "latest"},

		// With @npm: prefix
		{"@npm:@backstage/plugin@1.0.0", "@backstage/plugin", "1.0.0"},
		{"@npm:lodash@4.0.0", "lodash", "4.0.0"},

		// Edge cases
		{"@scope/pkg@0.0.1-beta.1", "@scope/pkg", "0.0.1-beta.1"},
		{"pkg@1.0.0-rc.1+build.123", "pkg", "1.0.0-rc.1+build.123"},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			name, version := parseNPMPackage(tt.input)
			assert.Equal(t, tt.expectedName, name, "name mismatch")
			assert.Equal(t, tt.expectedVersion, version, "version mismatch")
		})
	}
}

// ============================================================================
// Tests: parseNPMRC()
// ============================================================================

func TestParseNPMRC(t *testing.T) {
	tests := []struct {
		name             string
		content          string
		expectedRegistry string
		expectedToken    string
	}{
		{
			name:             "default registry when file empty",
			content:          "",
			expectedRegistry: "",
			expectedToken:    "",
		},
		{
			name:             "custom registry",
			content:          "registry=https://npm.example.com",
			expectedRegistry: "https://npm.example.com",
			expectedToken:    "",
		},
		{
			name:             "registry with trailing slash preserved",
			content:          "registry=https://npm.example.com/",
			expectedRegistry: "https://npm.example.com/", // parseNPMRC returns raw value, trimming done in WithNPMConfigFile
			expectedToken:    "",
		},
		{
			name:             "auth token",
			content:          "//registry.npmjs.org/:_authToken=npm_MySecretToken123",
			expectedRegistry: "",
			expectedToken:    "npm_MySecretToken123",
		},
		{
			name: "registry and auth token",
			content: `registry=https://npm.private.com
//npm.private.com/:_authToken=secret_token_456`,
			expectedRegistry: "https://npm.private.com",
			expectedToken:    "secret_token_456",
		},
		{
			name: "quoted values",
			content: `registry="https://npm.quoted.com"
//npm.quoted.com/:_authToken="quoted_token"`,
			expectedRegistry: "https://npm.quoted.com",
			expectedToken:    "quoted_token",
		},
		{
			name: "single quoted values",
			content: `registry='https://npm.single.com'
//npm.single.com/:_authToken='single_token'`,
			expectedRegistry: "https://npm.single.com",
			expectedToken:    "single_token",
		},
		{
			name: "comments ignored",
			content: `# This is a comment
registry=https://npm.example.com
# Another comment
//npm.example.com/:_authToken=my_token`,
			expectedRegistry: "https://npm.example.com",
			expectedToken:    "my_token",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create temp npmrc file
			tmpDir := t.TempDir()
			npmrcPath := filepath.Join(tmpDir, ".npmrc")
			err := os.WriteFile(npmrcPath, []byte(tt.content), 0644)
			require.NoError(t, err)

			registry, token := parseNPMRC(npmrcPath)
			assert.Equal(t, tt.expectedRegistry, registry, "registry mismatch")
			assert.Equal(t, tt.expectedToken, token, "token mismatch")
		})
	}
}

func TestParseNPMRC_FileNotFound(t *testing.T) {
	registry, token := parseNPMRC("/nonexistent/path/.npmrc")
	assert.Empty(t, registry)
	assert.Empty(t, token)
}

// ============================================================================
// Tests: verifyIntegrity()
// ============================================================================

func TestVerifyIntegrity(t *testing.T) {
	testData := []byte("hello world")

	// Pre-compute expected hashes
	sha256Hash := sha256.Sum256(testData)
	sha256Integrity := "sha256-" + base64.StdEncoding.EncodeToString(sha256Hash[:])

	sha512Hash := sha512.Sum512(testData)
	sha512Integrity := "sha512-" + base64.StdEncoding.EncodeToString(sha512Hash[:])

	sha384Hash := sha512.Sum384(testData)
	sha384Integrity := "sha384-" + base64.StdEncoding.EncodeToString(sha384Hash[:])

	tests := []struct {
		name      string
		data      []byte
		integrity string
		wantErr   bool
	}{
		{
			name:      "sha256 valid",
			data:      testData,
			integrity: sha256Integrity,
			wantErr:   false,
		},
		{
			name:      "sha512 valid",
			data:      testData,
			integrity: sha512Integrity,
			wantErr:   false,
		},
		{
			name:      "sha384 valid",
			data:      testData,
			integrity: sha384Integrity,
			wantErr:   false,
		},
		{
			name:      "sha256 invalid",
			data:      testData,
			integrity: "sha256-wronghashAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
			wantErr:   true,
		},
		{
			name:      "unsupported algorithm",
			data:      testData,
			integrity: "md5-XUFAKrxLKna5cZ2REBfFkg==",
			wantErr:   true,
		},
		{
			name:      "invalid format - no dash",
			data:      testData,
			integrity: "sha256nohash",
			wantErr:   true,
		},
		{
			name:      "empty integrity fails format check",
			data:      testData,
			integrity: "", // Empty string checked at caller level (NPMFetcher.FetchWithIntegrity)
			wantErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := verifyIntegrity(tt.data, tt.integrity)
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

// ============================================================================
// Tests: NPMFetcher options
// ============================================================================

func TestNewNPMFetcher(t *testing.T) {
	f := NewNPMFetcher()
	assert.Equal(t, "https://registry.npmjs.org", f.registryURL)
	assert.Empty(t, f.authToken)
	assert.False(t, f.skipIntegrityCheck)
}

func TestWithNPMRegistry(t *testing.T) {
	f := NewNPMFetcher(WithNPMRegistry("https://npm.example.com/"))
	assert.Equal(t, "https://npm.example.com", f.registryURL) // trailing slash removed
}

func TestWithNPMAuthToken(t *testing.T) {
	f := NewNPMFetcher(WithNPMAuthToken("my-token"))
	assert.Equal(t, "my-token", f.authToken)
}

func TestWithSkipIntegrityCheck(t *testing.T) {
	f := NewNPMFetcher(WithSkipIntegrityCheck())
	assert.True(t, f.skipIntegrityCheck)
}

func TestWithNPMConfigFile(t *testing.T) {
	tmpDir := t.TempDir()
	npmrcPath := filepath.Join(tmpDir, ".npmrc")
	content := `registry=https://npm.private.com
//npm.private.com/:_authToken=file_token`
	err := os.WriteFile(npmrcPath, []byte(content), 0644)
	require.NoError(t, err)

	f := NewNPMFetcher(WithNPMConfigFile(npmrcPath))
	assert.Equal(t, "https://npm.private.com", f.registryURL)
	assert.Equal(t, "file_token", f.authToken)
}

// ============================================================================
// Tests: NPMFetcher with mock server
// ============================================================================

func TestNPMFetcher_ResolveLatestVersion(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/is-odd" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"dist-tags": {
					"latest": "3.0.1"
				}
			}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	f := NewNPMFetcher(WithNPMRegistry(server.URL))
	version, err := f.resolveLatestVersion(context.Background(), "is-odd")
	require.NoError(t, err)
	assert.Equal(t, "3.0.1", version)
}

func TestNPMFetcher_GetVersionMetadata(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/is-odd/3.0.1" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"dist": {
					"tarball": "https://registry.npmjs.org/is-odd/-/is-odd-3.0.1.tgz",
					"integrity": "sha512-abc123=="
				}
			}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	f := NewNPMFetcher(WithNPMRegistry(server.URL))
	tarball, integrity, err := f.getVersionMetadata(context.Background(), "is-odd", "3.0.1")
	require.NoError(t, err)
	assert.Equal(t, "https://registry.npmjs.org/is-odd/-/is-odd-3.0.1.tgz", tarball)
	assert.Equal(t, "sha512-abc123==", integrity)
}

func TestNPMFetcher_AuthHeader(t *testing.T) {
	var receivedAuth string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"dist-tags": {"latest": "1.0.0"}}`))
	}))
	defer server.Close()

	f := NewNPMFetcher(
		WithNPMRegistry(server.URL),
		WithNPMAuthToken("my-secret-token"),
	)
	f.client.Transport = server.Client().Transport

	_, err := f.resolveLatestVersion(context.Background(), "test-pkg")
	require.NoError(t, err)
	assert.Equal(t, "Bearer my-secret-token", receivedAuth)
}

// TestNPMFetcher_NoAuthHeaderOverPlaintext pins that a plaintext registry is usable but
// never receives the credential. Pointing NPM_REGISTRY at http:// is an explicit
// choice; putting the token on the wire is not an obvious consequence of it, so the
// header is dropped and the registry answers 401 instead.
func TestNPMFetcher_NoAuthHeaderOverPlaintext(t *testing.T) {
	var receivedAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"dist-tags": {"latest": "1.0.0"}}`))
	}))
	defer server.Close()

	f := NewNPMFetcher(
		WithNPMRegistry(server.URL),
		WithNPMAuthToken("my-secret-token"),
	)

	_, err := f.resolveLatestVersion(context.Background(), "test-pkg")
	require.NoError(t, err)
	assert.Empty(t, receivedAuth, "the bearer token must not travel over a plaintext connection")
}

func TestNPMFetcher_404Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer server.Close()

	f := NewNPMFetcher(WithNPMRegistry(server.URL))
	_, err := f.resolveLatestVersion(context.Background(), "nonexistent-pkg")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "404")
}

// ============================================================================
// Tests: transport security on the NPM path
// ============================================================================

// npmRegistryHandler serves the version metadata and tarball endpoints that
// FetchWithIntegrity walks through, pointing at tarballURL for the download.
func npmRegistryHandler(t *testing.T, tarball []byte, tarballURL string) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/test-plugin/1.0.0" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"dist":{"tarball":"` + tarballURL + `"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(tarball)
	}
}

// TestNPMFetcher_AllowsPlaintextRegistry covers a declared endpoint: NPM_REGISTRY (or
// the registry= line of a mounted .npmrc) is the user's own choice, so a plaintext one
// is honoured rather than second-guessed. A plaintext tarball from a plaintext registry
// is consistent with that choice and is downloaded too.
func TestNPMFetcher_AllowsPlaintextRegistry(t *testing.T) {
	// NPM tarballs wrap their contents in a package/ directory, which the fetcher strips.
	tarball := createTestTarGz(t, map[string]string{"package/index.js": "module.exports = {};"})

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		npmRegistryHandler(t, tarball, server.URL+"/test-plugin-1.0.0.tgz")(w, r)
	}))
	defer server.Close()

	f := NewNPMFetcher(WithNPMRegistry(server.URL), WithSkipIntegrityCheck())

	destDir := t.TempDir()
	err := f.FetchWithIntegrity(context.Background(), "test-plugin@1.0.0", destDir, "")
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(destDir, "index.js"))
}

// TestNPMFetcher_RejectsDowngradedTarballURL covers a derived endpoint: the registry,
// not the user, chooses the tarball URL. An HTTPS registry returning an http:// one is
// the same silent downgrade as a 302 to plaintext, delivered in JSON rather than a
// Location header, so the redirect policy cannot see it.
func TestNPMFetcher_RejectsDowngradedTarballURL(t *testing.T) {
	plaintext := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
	}))
	defer plaintext.Close()

	registry := httptest.NewTLSServer(npmRegistryHandler(t, nil, plaintext.URL+"/test-plugin-1.0.0.tgz"))
	defer registry.Close()

	f := NewNPMFetcher(WithNPMRegistry(registry.URL), WithNPMAuthToken("s3cret"))
	f.client.Transport = registry.Client().Transport

	err := f.FetchWithIntegrity(context.Background(), "test-plugin@1.0.0", t.TempDir(), "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "refusing to download over plaintext")
	assert.NotContains(t, err.Error(), "s3cret")
}

// TestNPMFetcher_RejectsDowngradeAfterRegistryUpgrade is the JSON counterpart of the
// http -> https -> http redirect chain.
//
// A plaintext registry that answers 301 with its HTTPS address is an ordinary server
// setup, and the upgrade is followed. From that point the metadata document has arrived
// over TLS, so a plaintext tarball inside it is a downgrade - even though the registry
// the user declared was itself plaintext. Comparing against the configured URL rather
// than the one that answered would let this through.
func TestNPMFetcher_RejectsDowngradeAfterRegistryUpgrade(t *testing.T) {
	plaintext := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
	}))
	defer plaintext.Close()

	secure := httptest.NewTLSServer(npmRegistryHandler(t, nil, plaintext.URL+"/test-plugin-1.0.0.tgz"))
	defer secure.Close()

	declared := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// NOSONAR - test-controlled redirect destination, not user input.
		http.Redirect(w, r, secure.URL+r.URL.Path, http.StatusMovedPermanently)
	}))
	defer declared.Close()

	f := NewNPMFetcher(WithNPMRegistry(declared.URL), WithSkipIntegrityCheck())
	f.client.Transport = secure.Client().Transport

	err := f.FetchWithIntegrity(context.Background(), "test-plugin@1.0.0", t.TempDir(), "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "refusing to download over plaintext")
}

// TestNPMFetcher_AllowsPlaintextTarballAfterRedirectToHTTP is the other half: the check
// has to follow the connection in both directions. A registry that redirects within
// plaintext never secured anything, so its plaintext tarball stays allowed and the
// stricter rule above does not break a working plain-HTTP setup.
func TestNPMFetcher_AllowsPlaintextTarballAfterRedirectToHTTP(t *testing.T) {
	tarball := createTestTarGz(t, map[string]string{"package/index.js": "module.exports = {};"})

	var actual *httptest.Server
	actual = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		npmRegistryHandler(t, tarball, actual.URL+"/test-plugin-1.0.0.tgz")(w, r)
	}))
	defer actual.Close()

	declared := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// NOSONAR - test-controlled redirect destination, not user input.
		http.Redirect(w, r, actual.URL+r.URL.Path, http.StatusMovedPermanently)
	}))
	defer declared.Close()

	f := NewNPMFetcher(WithNPMRegistry(declared.URL), WithSkipIntegrityCheck())

	destDir := t.TempDir()
	require.NoError(t, f.FetchWithIntegrity(context.Background(), "test-plugin@1.0.0", destDir, ""))
	assert.FileExists(t, filepath.Join(destDir, "index.js"))
}

func TestNPMFetcher_OwnsItsClient(t *testing.T) {
	// The NPM fetcher must not share http.DefaultClient: attaching a redirect policy
	// to that global would reach every other user of it in the process.
	f := NewNPMFetcher()
	assert.NotSame(t, http.DefaultClient, f.client)
	assert.NotNil(t, f.client.CheckRedirect)
}

// TestNPMFetcher_RejectsUntrustedServer is the NPM half of the mixed-source regression
// check: an OCI SKIP_TLS_VERIFY exception must not make npmjs.org, or any other npm
// registry, accept an untrusted certificate.
func TestNPMFetcher_RejectsUntrustedServer(t *testing.T) {
	// Self-signed, and deliberately not added to the fetcher's trust roots.
	registry := httptest.NewTLSServer(npmRegistryHandler(t, nil, ""))
	defer registry.Close()

	f := NewNPMFetcher(
		WithNPMRegistry(registry.URL),
		WithNPMSecurity(Security{Insecure: true, AppendCACert: true}),
	)

	err := f.FetchWithIntegrity(context.Background(), "test-plugin@1.0.0", t.TempDir(), "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "certificate")
}

// TestNPMFetcher_TarballPolicyErrorHidesCredentials covers the npm equivalent of the
// redirect-policy leak: an npm tarball URL is routinely a presigned CDN link, so the
// refusal must not echo its query string back.
func TestNPMFetcher_TarballPolicyErrorHidesCredentials(t *testing.T) {
	plaintext := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
	}))
	defer plaintext.Close()
	tarballURL := plaintext.URL + "/test-plugin-1.0.0.tgz?X-Amz-Signature=" + secretSignature

	registry := httptest.NewTLSServer(npmRegistryHandler(t, nil, tarballURL))
	defer registry.Close()

	f := NewNPMFetcher(WithNPMRegistry(registry.URL), WithNPMAuthToken(secretPassword))
	f.client.Transport = registry.Client().Transport

	err := f.FetchWithIntegrity(context.Background(), "test-plugin@1.0.0", t.TempDir(), "")
	assertNoSecrets(t, err)
	assert.Contains(t, err.Error(), "refusing to download over plaintext")
}

// TestNPMFetcher_RegistryErrorHidesCredentials covers userinfo on the registry URL
// itself, which reaches errors through the *url.Error net/http returns.
func TestNPMFetcher_RegistryErrorHidesCredentials(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	unreachable := server.URL
	server.Close()

	registryURL := strings.Replace(unreachable, "http://",
		"http://"+secretUser+":"+secretPassword+"@", 1)

	f := NewNPMFetcher(WithNPMRegistry(registryURL))

	err := f.FetchWithIntegrity(context.Background(), "test-plugin@1.0.0", t.TempDir(), "")
	assertNoSecrets(t, err)
}

// TestNPMFetcher_NoAuthorizationOverPlaintext covers every way an Authorization header
// can reach a plaintext npm request. Withholding the bearer token is not enough on its
// own: net/http synthesises Authorization: Basic from URL userinfo precisely when the
// header is empty, so suppressing the token is the condition that triggers it.
func TestNPMFetcher_NoAuthorizationOverPlaintext(t *testing.T) {
	tests := []struct {
		name      string
		userinfo  string
		authToken string
	}{
		{name: "token only", authToken: secretPassword},
		{name: "url credentials only", userinfo: secretUser + ":" + secretPassword + "@"},
		{name: "url credentials and token", userinfo: secretUser + ":" + secretPassword + "@", authToken: secretPassword},
		{name: "username-only url credentials", userinfo: secretUser + "@"},
		{name: "neither", userinfo: "", authToken: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var receivedAuth string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				receivedAuth = r.Header.Get("Authorization")
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"dist-tags": {"latest": "1.0.0"}}`))
			}))
			defer server.Close()

			registryURL := strings.Replace(server.URL, "http://", "http://"+tt.userinfo, 1)

			opts := []NPMOption{WithNPMRegistry(registryURL)}
			if tt.authToken != "" {
				opts = append(opts, WithNPMAuthToken(tt.authToken))
			}
			f := NewNPMFetcher(opts...)

			// The unauthenticated plaintext registry must keep working.
			version, err := f.resolveLatestVersion(context.Background(), "test-pkg")
			require.NoError(t, err)
			assert.Equal(t, "1.0.0", version)

			assert.Empty(t, receivedAuth,
				"a plaintext request must not carry an Authorization header")
		})
	}
}

// TestNPMFetcher_NoAuthorizationOnPlaintextRedirect covers a redirect target carrying
// its own userinfo. The hop is dispatched after the call site has finished, so only the
// transport-level guard can catch it.
func TestNPMFetcher_NoAuthorizationOnPlaintextRedirect(t *testing.T) {
	var receivedAuth string
	final := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"dist-tags": {"latest": "1.0.0"}}`))
	}))
	defer final.Close()

	// Redirect to a plaintext URL that embeds credentials.
	target := strings.Replace(final.URL, "http://", "http://"+secretUser+":"+secretPassword+"@", 1)
	entry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// NOSONAR - test-controlled redirect destination, not user input.
		http.Redirect(w, r, target+"/test-pkg", http.StatusFound)
	}))
	defer entry.Close()

	f := NewNPMFetcher(WithNPMRegistry(entry.URL), WithNPMAuthToken(secretPassword))

	version, err := f.resolveLatestVersion(context.Background(), "test-pkg")
	require.NoError(t, err)
	assert.Equal(t, "1.0.0", version)
	assert.Empty(t, receivedAuth,
		"a plaintext redirect target must not carry an Authorization header")
}
