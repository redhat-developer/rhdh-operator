package fetcher

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"crypto/tls"
	"crypto/x509"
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

func TestNewHTTPFetcher(t *testing.T) {
	f := NewHTTPFetcher()
	assert.NotNil(t, f)
	assert.NotNil(t, f.client)
}

func TestHTTPFetcher_FetchTarGz(t *testing.T) {
	// Create a test tarball
	tarball := createTestTarGz(t, map[string]string{
		"package.json": `{"name": "test-plugin"}`,
		"index.js":     "module.exports = {};",
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(tarball)
	}))
	defer server.Close()

	f := NewHTTPFetcher()
	destDir := t.TempDir()

	err := f.Fetch(context.Background(), server.URL+"/plugin.tar.gz", destDir)
	require.NoError(t, err)

	// Verify files were extracted
	data, err := os.ReadFile(filepath.Join(destDir, "package.json"))
	require.NoError(t, err)
	assert.Contains(t, string(data), "test-plugin")
}

func TestHTTPFetcher_RejectsNonTarball(t *testing.T) {
	content := []byte("console.log('hello');")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript")
		_, _ = w.Write(content)
	}))
	defer server.Close()

	f := NewHTTPFetcher()
	destDir := t.TempDir()

	err := f.Fetch(context.Background(), server.URL+"/script.js", destDir)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "not a tarball")
}

func TestHTTPFetcher_404Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer server.Close()

	f := NewHTTPFetcher()
	destDir := t.TempDir()

	err := f.Fetch(context.Background(), server.URL+"/nonexistent.tar.gz", destDir)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "404")
}

func TestHTTPFetcher_WithIntegrity(t *testing.T) {
	tarball := createTestTarGz(t, map[string]string{"test.txt": "test content"})
	integrity := "sha512-" + computeSHA512Base64(tarball)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(tarball)
	}))
	defer server.Close()

	f := NewHTTPFetcher()
	destDir := t.TempDir()

	// Should succeed with correct integrity
	err := f.FetchWithIntegrity(context.Background(), server.URL+"/file.tar.gz", destDir, integrity)
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(destDir, "test.txt"))
}

func TestHTTPFetcher_IntegrityMismatch(t *testing.T) {
	content := []byte("actual content")
	wrongIntegrity := "sha512-wronghashAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=="

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(createTestTarGz(t, map[string]string{"test.txt": string(content)}))
	}))
	defer server.Close()

	f := NewHTTPFetcher()
	destDir := t.TempDir()

	err := f.FetchWithIntegrity(context.Background(), server.URL+"/file.tar.gz", destDir, wrongIntegrity)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "integrity")
}

func TestHTTPFetcher_ContextCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Wait for context cancellation
		<-r.Context().Done()
	}))
	defer server.Close()

	f := NewHTTPFetcher()
	destDir := t.TempDir()

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel immediately

	err := f.Fetch(ctx, server.URL+"/slow.tar.gz", destDir)
	assert.Error(t, err)
}

func TestIsTarball(t *testing.T) {
	tests := []struct {
		url         string
		contentType string
		expected    bool
	}{
		// URL-based detection
		{"/plugin.tar.gz", "", true},
		{"/plugin.tgz", "", true},
		{"/plugin.tar", "", true},
		{"/plugin.js", "", false},
		{"/plugin.json", "", false},

		// Content-type based detection
		{"/plugin", "application/gzip", true},
		{"/plugin", "application/x-gzip", true},
		{"/plugin", "application/x-tar", true},
		{"/plugin", "application/x-compressed-tar", true},
		{"/plugin", "application/json", false},
		{"/plugin", "text/plain", false},

		// Case insensitive URL
		{"/plugin.TAR.GZ", "", true},
		{"/plugin.TGZ", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.url+":"+tt.contentType, func(t *testing.T) {
			result := isTarball(tt.url, tt.contentType)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestIsGzipped(t *testing.T) {
	tests := []struct {
		url         string
		contentType string
		expected    bool
	}{
		// Gzipped
		{"/plugin.tar.gz", "", true},
		{"/plugin.tgz", "", true},
		{"/plugin", "application/gzip", true},
		{"/plugin", "application/x-gzip", true},
		{"/plugin", "application/x-compressed-tar", true},

		// Not gzipped (uncompressed tar or other)
		{"/plugin.tar", "", false},
		{"/plugin", "application/x-tar", false},
		{"/plugin.js", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.url+":"+tt.contentType, func(t *testing.T) {
			result := isGzipped(tt.url, tt.contentType)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestHTTPFetcher_FetchUncompressedTar(t *testing.T) {
	// Create an uncompressed tar archive
	tarball := createTestTar(t, map[string]string{
		"package.json": `{"name": "uncompressed-plugin"}`,
		"index.js":     "module.exports = {};",
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-tar")
		_, _ = w.Write(tarball)
	}))
	defer server.Close()

	f := NewHTTPFetcher()
	destDir := t.TempDir()

	err := f.Fetch(context.Background(), server.URL+"/plugin.tar", destDir)
	require.NoError(t, err)

	// Verify files were extracted
	data, err := os.ReadFile(filepath.Join(destDir, "package.json"))
	require.NoError(t, err)
	assert.Contains(t, string(data), "uncompressed-plugin")
}

// ============================================================================
// Helper functions
// ============================================================================

func createTestTarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()

	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)

	for name, content := range files {
		hdr := &tar.Header{
			Name: name,
			Mode: 0644,
			Size: int64(len(content)),
		}
		err := tw.WriteHeader(hdr)
		require.NoError(t, err)
		_, err = tw.Write([]byte(content))
		require.NoError(t, err)
	}

	require.NoError(t, tw.Close())
	require.NoError(t, gw.Close())

	return buf.Bytes()
}

func createTestTar(t *testing.T, files map[string]string) []byte {
	t.Helper()

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)

	for name, content := range files {
		hdr := &tar.Header{
			Name: name,
			Mode: 0644,
			Size: int64(len(content)),
		}
		err := tw.WriteHeader(hdr)
		require.NoError(t, err)
		_, err = tw.Write([]byte(content))
		require.NoError(t, err)
	}

	require.NoError(t, tw.Close())
	return buf.Bytes()
}

func computeSHA512Base64(data []byte) string {
	hash := sha512.Sum512(data)
	return base64.StdEncoding.EncodeToString(hash[:])
}

// ============================================================================
// Redirect policy tests
// ============================================================================

// trustTLS points the fetcher's client at the given TLS test servers' certificates,
// so that an HTTPS redirect chain can be exercised without disabling verification.
func trustTLS(t *testing.T, f *HTTPFetcher, servers ...*httptest.Server) {
	t.Helper()
	pool := x509.NewCertPool()
	for _, s := range servers {
		pool.AddCert(s.Certificate())
	}
	f.client.Transport = &http.Transport{TLSClientConfig: &tls.Config{
		RootCAs:    pool,
		MinVersion: tls.VersionTLS12,
	}}
}

// TestHTTPFetcher_BlocksDowngradeFromHTTPS covers the case the policy exists for: the
// user asked for an authenticated fetch by writing https://, so finishing over
// plaintext would break that intent silently. Security.Insecure is set to show it is an
// OCI protocol switch and carries no authority over the redirect policy.
func TestHTTPFetcher_BlocksDowngradeFromHTTPS(t *testing.T) {
	tarball := createTestTarGz(t, map[string]string{"test.txt": "content"})

	// Plaintext server that would serve the tarball
	finalServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(tarball)
	}))
	defer finalServer.Close()

	// HTTPS server that downgrades the transfer to plaintext
	redirectServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// NOSONAR - This is test code for a mock HTTP server, not user-facing redirect.
		// The redirect destination (finalServer.URL) is controlled by the test, not user input.
		http.Redirect(w, r, finalServer.URL+"/plugin.tar.gz", http.StatusFound)
	}))
	defer redirectServer.Close()

	f := NewHTTPFetcher(WithHTTPSecurity(Security{Insecure: true}))
	trustTLS(t, f, redirectServer)
	destDir := t.TempDir()

	err := f.Fetch(context.Background(), redirectServer.URL+"/plugin.tar.gz", destDir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "redirected the transfer to plaintext")
	assert.NoFileExists(t, filepath.Join(destDir, "test.txt"))
}

func TestHTTPFetcher_FollowsRedirectToHTTPS(t *testing.T) {
	tarball := createTestTarGz(t, map[string]string{"test.txt": "redirected"})

	finalServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(tarball)
	}))
	defer finalServer.Close()

	// Mirrors the common registry/CDN pattern: redirect to a blob URL on another host.
	redirectServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// NOSONAR - test-controlled redirect destination, not user input.
		http.Redirect(w, r, finalServer.URL+"/blob.tar.gz", http.StatusFound)
	}))
	defer redirectServer.Close()

	f := NewHTTPFetcher()
	trustTLS(t, f, redirectServer, finalServer)
	destDir := t.TempDir()

	err := f.Fetch(context.Background(), redirectServer.URL+"/plugin.tar.gz", destDir)
	require.NoError(t, err)

	data, err := os.ReadFile(filepath.Join(destDir, "test.txt"))
	require.NoError(t, err)
	assert.Equal(t, "redirected", string(data))
}

// TestHTTPFetcher_AllowsHTTPToHTTPRedirect covers a chain that was never secured. The
// operator must have admitted the http:// package URL through
// ALLOW_INSECURE_PACKAGE_URLS for it to reach the fetcher at all, so a further
// plaintext hop takes away nothing the user had. No flag is involved: the scheme the
// chain starts with is itself the record of what was admitted.
func TestHTTPFetcher_AllowsHTTPToHTTPRedirect(t *testing.T) {
	tarball := createTestTarGz(t, map[string]string{"test.txt": "plaintext all the way"})

	finalServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(tarball)
	}))
	defer finalServer.Close()

	redirectServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// NOSONAR - test-controlled redirect destination, not user input.
		http.Redirect(w, r, finalServer.URL+"/plugin.tar.gz", http.StatusFound)
	}))
	defer redirectServer.Close()

	f := NewHTTPFetcher()
	destDir := t.TempDir()

	err := f.Fetch(context.Background(), redirectServer.URL+"/plugin.tar.gz", destDir)
	require.NoError(t, err)

	data, err := os.ReadFile(filepath.Join(destDir, "test.txt"))
	require.NoError(t, err)
	assert.Equal(t, "plaintext all the way", string(data))
}

// TestHTTPFetcher_BlocksDowngradeAfterUpgrade covers http -> https -> http. Once a hop
// has been secured the chain may not return to plaintext, so starting in the clear is
// not a licence for the rest of the chain.
func TestHTTPFetcher_BlocksDowngradeAfterUpgrade(t *testing.T) {
	tarball := createTestTarGz(t, map[string]string{"test.txt": "content"})

	plaintextFinal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(tarball)
	}))
	defer plaintextFinal.Close()

	// Second hop: HTTPS, then hands the download back to plaintext.
	secureHop := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// NOSONAR - test-controlled redirect destination, not user input.
		http.Redirect(w, r, plaintextFinal.URL+"/plugin.tar.gz", http.StatusFound)
	}))
	defer secureHop.Close()

	// First hop: plaintext, upgrading to the HTTPS server.
	entry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// NOSONAR - test-controlled redirect destination, not user input.
		http.Redirect(w, r, secureHop.URL+"/plugin.tar.gz", http.StatusFound)
	}))
	defer entry.Close()

	f := NewHTTPFetcher()
	trustTLS(t, f, secureHop)
	destDir := t.TempDir()

	err := f.Fetch(context.Background(), entry.URL+"/plugin.tar.gz", destDir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "redirected the transfer to plaintext")
	assert.NoFileExists(t, filepath.Join(destDir, "test.txt"))
}

// TestHTTPFetcher_CapsRedirectChain covers the limit net/http applies only when
// CheckRedirect is nil, and which therefore has to be enforced by the policy itself.
func TestHTTPFetcher_CapsRedirectChain(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// NOSONAR - test-controlled redirect destination, not user input.
		http.Redirect(w, r, server.URL+"/again.tar.gz", http.StatusFound)
	}))
	defer server.Close()

	f := NewHTTPFetcher()
	trustTLS(t, f, server)

	err := f.Fetch(context.Background(), server.URL+"/plugin.tar.gz", t.TempDir())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "stopped after 10 redirects")
}

func TestHTTPFetcher_DirectURLWorks(t *testing.T) {
	// Create tarball
	tarball := createTestTarGz(t, map[string]string{"test.txt": "direct download"})

	// Server that serves tarball directly (no redirect)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(tarball)
	}))
	defer server.Close()

	f := NewHTTPFetcher()
	destDir := t.TempDir()

	// Should succeed - direct URLs work fine
	err := f.Fetch(context.Background(), server.URL+"/plugin.tar.gz", destDir)
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(destDir, "test.txt"))

	data, err := os.ReadFile(filepath.Join(destDir, "test.txt"))
	require.NoError(t, err)
	assert.Equal(t, "direct download", string(data))
}

// TestHTTPFetcher_RejectsUntrustedServer is the HTTPS half of the mixed-source
// regression check: SKIP_TLS_VERIFY is scoped to OCI, so an untrusted certificate on
// an HTTPS archive host must still be refused. The fetcher is built from the download
// Security value, which never carries SkipTLSVerify.
func TestHTTPFetcher_RejectsUntrustedServer(t *testing.T) {
	tarball := createTestTarGz(t, map[string]string{"test.txt": "content"})

	// Self-signed, and deliberately not added to the fetcher's trust roots.
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(tarball)
	}))
	defer server.Close()

	// Insecure is set to show it governs plaintext only, not certificate verification.
	f := NewHTTPFetcher(WithHTTPSecurity(Security{Insecure: true, AppendCACert: true}))
	destDir := t.TempDir()

	err := f.Fetch(context.Background(), server.URL+"/plugin.tar.gz", destDir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "certificate")
	assert.NoFileExists(t, filepath.Join(destDir, "test.txt"))
}

// TestHTTPFetcher_PrivateCADoesNotBlockOtherRoots covers the other direction: a CA
// supplied for a private registry is appended, so it must not be the *only* root the
// HTTPS fetcher will accept.
func TestHTTPFetcher_PrivateCADoesNotBlockOtherRoots(t *testing.T) {
	tarball := createTestTarGz(t, map[string]string{"test.txt": "content"})

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(tarball)
	}))
	defer server.Close()

	// Stands in for the system pool: a root unrelated to the private CA_FILE bundle.
	f := NewHTTPFetcher(WithHTTPSecurity(Security{CACert: testCACert(t), AppendCACert: true}))
	pool := x509.NewCertPool()
	pool.AddCert(server.Certificate())
	require.True(t, pool.AppendCertsFromPEM(testCACert(t)))
	f.client.Transport = &http.Transport{TLSClientConfig: &tls.Config{
		RootCAs:    pool,
		MinVersion: tls.VersionTLS12,
	}}

	destDir := t.TempDir()
	require.NoError(t, f.Fetch(context.Background(), server.URL+"/plugin.tar.gz", destDir))
	assert.FileExists(t, filepath.Join(destDir, "test.txt"))
}

// ============================================================================
// Error redaction tests
// ============================================================================

// secretsInURL are the credential shapes a package URL can legitimately carry. A
// presigned CDN blob puts its signature in the query string, which url.URL.Redacted
// does NOT mask - it only masks the password in userinfo.
const (
	secretSignature = "s3cret-signature"
	secretUser      = "s3cret-user"
	secretPassword  = "s3cret-password"
)

// assertNoSecrets fails if any credential shape survived into the error text.
func assertNoSecrets(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	for _, secret := range []string{secretSignature, secretUser, secretPassword} {
		assert.NotContains(t, err.Error(), secret,
			"error must not disclose credentials from the URL: %v", err)
	}
}

// TestHTTPFetcher_RedirectErrorHidesCredentials covers the full returned error, not just
// the policy message: net/http wraps a CheckRedirect failure in a *url.Error carrying
// the raw Location, so the fetch boundary has to unwrap it rather than rewrap it.
func TestHTTPFetcher_RedirectErrorHidesCredentials(t *testing.T) {
	// Destination: a presigned plaintext blob, signature in the query.
	finalServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
	}))
	defer finalServer.Close()
	destination := finalServer.URL + "/blob.tar.gz?X-Amz-Signature=" + secretSignature

	redirectServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// NOSONAR - test-controlled redirect destination, not user input.
		http.Redirect(w, r, destination, http.StatusFound)
	}))
	defer redirectServer.Close()

	// Source: userinfo plus a query credential of its own.
	source := strings.Replace(redirectServer.URL, "https://",
		"https://"+secretUser+":"+secretPassword+"@", 1) + "/plugin.tar.gz?token=" + secretSignature

	f := NewHTTPFetcher()
	trustTLS(t, f, redirectServer)

	err := f.Fetch(context.Background(), source, t.TempDir())
	assertNoSecrets(t, err)
	assert.Contains(t, err.Error(), "redirected the transfer to plaintext")
}

// TestHTTPFetcher_MalformedRedirectHidesCredentials covers the one error net/http
// assembles out of a raw header value rather than out of a parsed URL.
//
// The redirect policy cannot help here: net/http resolves the Location at the top of
// its redirect loop, before CheckRedirect is consulted, so a target it cannot parse is
// rejected without the policy ever seeing it. Redacting the *url.Error's URL field is
// not enough either, because the header survives in the cause.
//
// This asserts on the whole returned error, which is also what pins the detection in
// safeCause: it matches on net/http's wording, so a change to that wording has to fail
// here rather than silently start printing the header again.
func TestHTTPFetcher_MalformedRedirectHidesCredentials(t *testing.T) {
	// A presigned CDN URL that arrived mangled: %zz is not a valid escape, so the path
	// fails to parse while the signature still sits in the query.
	malformed := "https://cdn.example.com/blob%zz.tar.gz?X-Amz-Signature=" + secretSignature

	redirectServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Set directly rather than through http.Redirect, which would rewrite the value.
		w.Header().Set("Location", malformed)
		w.WriteHeader(http.StatusFound)
	}))
	defer redirectServer.Close()

	source := strings.Replace(redirectServer.URL, "https://",
		"https://"+secretUser+":"+secretPassword+"@", 1) + "/plugin.tar.gz"

	f := NewHTTPFetcher()
	trustTLS(t, f, redirectServer)

	err := f.Fetch(context.Background(), source, t.TempDir())
	assertNoSecrets(t, err)
	assert.NotContains(t, err.Error(), "cdn.example.com",
		"the whole header is dropped, not just its query string: %v", err)
	assert.ErrorIs(t, err, ErrMalformedRedirect,
		"callers keep a classification even though the text is generic")
}

// TestHTTPFetcher_TransportErrorHidesCredentials covers the other path into a
// *url.Error: a connection that never completes still reports the full request URL.
func TestHTTPFetcher_TransportErrorHidesCredentials(t *testing.T) {
	// Closed immediately, so the connection is refused.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	unreachable := server.URL
	server.Close()

	source := strings.Replace(unreachable, "http://",
		"http://"+secretUser+":"+secretPassword+"@", 1) + "/plugin.tar.gz?token=" + secretSignature

	f := NewHTTPFetcher()
	err := f.Fetch(context.Background(), source, t.TempDir())
	assertNoSecrets(t, err)
}

// TestHTTPFetcher_StatusErrorHidesCredentials covers the non-url.Error path, where the
// fetcher prints the URL itself rather than receiving one from net/http.
func TestHTTPFetcher_StatusErrorHidesCredentials(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer server.Close()

	source := server.URL + "/plugin.tar.gz?X-Amz-Signature=" + secretSignature

	f := NewHTTPFetcher()
	err := f.Fetch(context.Background(), source, t.TempDir())
	assertNoSecrets(t, err)
	assert.Contains(t, err.Error(), "HTTP 404")
}
