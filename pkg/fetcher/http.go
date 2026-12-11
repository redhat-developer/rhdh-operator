package fetcher

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
)

// HTTPFetcher downloads plugins from HTTP/HTTPS URLs
type HTTPFetcher struct {
	sec    Security
	client *http.Client
}

// HTTPOption configures the HTTP fetcher
type HTTPOption func(*HTTPFetcher)

// NewHTTPFetcher creates a new HTTP fetcher.
//
// By default it follows redirects only to HTTPS targets, capped at maxRedirects.
// The package URL itself is validated by the operator before reaching this fetcher
// (see DynaPlugin.ValidatePackageURLSecurity), but a redirect target is chosen by the
// remote server at fetch time and can only be checked here. See Security.
func NewHTTPFetcher(opts ...HTTPOption) *HTTPFetcher {
	f := &HTTPFetcher{}
	for _, opt := range opts {
		opt(f)
	}
	f.client = f.sec.httpClient()
	return f
}

// WithHTTPSecurity applies shared transport security settings (see Security).
func WithHTTPSecurity(sec Security) HTTPOption {
	return func(f *HTTPFetcher) {
		f.sec = sec
	}
}

// Fetch downloads from HTTP URL and extracts to destDir
func (f *HTTPFetcher) Fetch(ctx context.Context, url string, destDir string) error {
	return f.FetchWithIntegrity(ctx, url, destDir, "")
}

// FetchWithIntegrity downloads from HTTP URL with optional integrity verification
func (f *HTTPFetcher) FetchWithIntegrity(ctx context.Context, url string, destDir string, integrity string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := f.client.Do(req)
	if err != nil {
		// A redirect-policy failure is returned unwrapped. net/http packages it in a
		// *url.Error whose URL field is the raw Location, stripped of its password but
		// not of its query string - which is where a presigned CDN blob carries its
		// signature. The policy error already names the hosts involved.
		if policyErr := unwrapRedirectPolicy(err); policyErr != nil {
			return policyErr
		}
		// Everything else keeps the *url.Error envelope, redacted on both sides: its
		// URL field, and its cause, which for an unparseable redirect target is built
		// from the raw Location header.
		return fmt.Errorf("failed to download from %s: %w", safeURLString(url), redactURLError(err))
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d from %s", resp.StatusCode, safeURLString(url))
	}

	// Create dest directory
	if err := os.MkdirAll(destDir, 0755); err != nil {
		return err
	}

	// Verify it's a tarball - plugins must be tarballs
	contentType := resp.Header.Get("Content-Type")
	if !isTarball(url, contentType) {
		return fmt.Errorf("HTTP response from %s is not a tarball (Content-Type: %s)",
			safeURLString(url), contentType)
	}

	// Read body into memory for integrity check
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read response: %w", err)
	}

	// Verify integrity if provided
	if integrity != "" {
		if err := verifyIntegrity(data, integrity); err != nil {
			return fmt.Errorf("integrity verification failed: %w", err)
		}
	}

	// Extract based on compression type
	if isGzipped(url, contentType) {
		return extractTarGzBytes(data, destDir)
	}
	return extractTarBytes(data, destDir)
}

// isTarball checks if the URL or content type indicates a tarball
func isTarball(url, contentType string) bool {
	return isGzipped(url, contentType) || isUncompressedTar(url, contentType)
}

// isGzipped checks if the URL or content type indicates gzip-compressed content
func isGzipped(url, contentType string) bool {
	lowerURL := strings.ToLower(url)
	if strings.HasSuffix(lowerURL, ".tar.gz") || strings.HasSuffix(lowerURL, ".tgz") {
		return true
	}
	if strings.Contains(contentType, "application/gzip") ||
		strings.Contains(contentType, "application/x-gzip") ||
		strings.Contains(contentType, "application/x-compressed-tar") {
		return true
	}
	return false
}

// isUncompressedTar checks if the URL or content type indicates an uncompressed tar
func isUncompressedTar(url, contentType string) bool {
	if strings.HasSuffix(strings.ToLower(url), ".tar") {
		return true
	}
	if strings.Contains(contentType, "application/x-tar") {
		return true
	}
	return false
}
