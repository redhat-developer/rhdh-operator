package fetcher

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
// Redirect security tests
// ============================================================================

func TestHTTPFetcher_BlocksHTTPStoHTTPRedirect(t *testing.T) {
	// Create tarball for final destination
	tarball := createTestTarGz(t, map[string]string{"test.txt": "content"})

	// HTTP server that serves the tarball
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(tarball)
	}))
	defer httpServer.Close()

	// HTTPS server that redirects to HTTP
	httpsServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, httpServer.URL+"/plugin.tar.gz", http.StatusFound)
	}))
	defer httpsServer.Close()

	f := NewHTTPFetcher()
	// Use the HTTPS server's client to trust its self-signed cert
	f.client.Transport = httpsServer.Client().Transport

	destDir := t.TempDir()

	// Should fail - HTTPS → HTTP redirect blocked
	err := f.Fetch(context.Background(), httpsServer.URL+"/plugin.tar.gz", destDir)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "redirect from HTTPS to HTTP blocked")
	assert.Contains(t, err.Error(), "man-in-the-middle")
}

func TestHTTPFetcher_AllowsHTTPStoHTTPRedirectWithEnvVar(t *testing.T) {
	// Set environment variable to allow insecure redirects
	t.Setenv("ALLOW_INSECURE_PACKAGE_URLS", "true")

	// Create tarball for final destination
	tarball := createTestTarGz(t, map[string]string{"test.txt": "content"})

	// HTTP server that serves the tarball
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(tarball)
	}))
	defer httpServer.Close()

	// HTTPS server that redirects to HTTP
	httpsServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, httpServer.URL+"/plugin.tar.gz", http.StatusFound)
	}))
	defer httpsServer.Close()

	f := NewHTTPFetcher()
	// Use the HTTPS server's client to trust its self-signed cert
	f.client.Transport = httpsServer.Client().Transport

	destDir := t.TempDir()

	// Should succeed with env var set
	err := f.Fetch(context.Background(), httpsServer.URL+"/plugin.tar.gz", destDir)
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(destDir, "test.txt"))
}

func TestHTTPFetcher_AllowsHTTPStoHTTPSRedirect(t *testing.T) {
	// Create tarball for final destination
	tarball := createTestTarGz(t, map[string]string{"test.txt": "redirected content"})

	// Second HTTPS server (final destination)
	finalServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(tarball)
	}))
	defer finalServer.Close()

	// First HTTPS server that redirects to another HTTPS server
	redirectServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, finalServer.URL+"/plugin.tar.gz", http.StatusFound)
	}))
	defer redirectServer.Close()

	f := NewHTTPFetcher()
	// Configure client to trust both self-signed certs
	f.client.Transport = redirectServer.Client().Transport

	destDir := t.TempDir()

	// Should succeed - HTTPS → HTTPS is safe
	err := f.Fetch(context.Background(), redirectServer.URL+"/plugin.tar.gz", destDir)
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(destDir, "test.txt"))
}

func TestHTTPFetcher_AllowsHTTPtoHTTPRedirect(t *testing.T) {
	// Create tarball for final destination
	tarball := createTestTarGz(t, map[string]string{"test.txt": "content"})

	// Second HTTP server (final destination)
	finalServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(tarball)
	}))
	defer finalServer.Close()

	// First HTTP server that redirects to another HTTP server
	redirectServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, finalServer.URL+"/plugin.tar.gz", http.StatusFound)
	}))
	defer redirectServer.Close()

	f := NewHTTPFetcher()
	destDir := t.TempDir()

	// Should succeed - HTTP → HTTP doesn't trigger the security check
	// (though the original HTTP URL would be caught by validation)
	err := f.Fetch(context.Background(), redirectServer.URL+"/plugin.tar.gz", destDir)
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(destDir, "test.txt"))
}

func TestHTTPFetcher_TooManyRedirects(t *testing.T) {
	// Create a redirect loop
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Always redirect to itself
		http.Redirect(w, r, r.URL.String(), http.StatusFound)
	}))
	defer server.Close()

	f := NewHTTPFetcher()
	destDir := t.TempDir()

	err := f.Fetch(context.Background(), server.URL+"/loop.tar.gz", destDir)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "stopped after 10 redirects")
}
