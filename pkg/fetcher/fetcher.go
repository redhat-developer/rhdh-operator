package fetcher

import (
	"context"
	"fmt"
	"strings"

	"github.com/redhat-developer/rhdh-operator/pkg/utils"
)

// Fetcher downloads plugins/artifacts from various sources
type Fetcher struct {
	oci  *OCIFetcher
	http *HTTPFetcher
	npm  *NPMFetcher
}

// FetcherOption configures the Fetcher
type FetcherOption func(*Fetcher)

// New creates a new Fetcher with the given options
func New(opts ...FetcherOption) *Fetcher {
	f := &Fetcher{
		oci:  NewOCIFetcher(),
		http: NewHTTPFetcher(),
		npm:  NewNPMFetcher(),
	}
	for _, opt := range opts {
		opt(f)
	}
	return f
}

// WithOCIOptions configures the OCI fetcher with the given options
func WithOCIOptions(opts ...OCIOption) FetcherOption {
	return func(f *Fetcher) {
		f.oci = NewOCIFetcher(opts...)
	}
}

// WithNPMOptions configures the NPM fetcher with the given options
func WithNPMOptions(opts ...NPMOption) FetcherOption {
	return func(f *Fetcher) {
		f.npm = NewNPMFetcher(opts...)
	}
}

// Fetch downloads from a URL and extracts to destDir
func (f *Fetcher) Fetch(ctx context.Context, url string, destDir string) error {
	return f.FetchWithIntegrity(ctx, url, destDir, "")
}

// FetchWithIntegrity downloads from a URL with optional integrity verification.
// URI schemes are case-insensitive per RFC 3986 (OCI://, oci://, HTTPS://, etc. are all supported).
func (f *Fetcher) FetchWithIntegrity(ctx context.Context, url string, destDir string, integrity string) error {
	switch {
	case utils.HasSchemePrefix(url, "oci://"):
		// OCI uses digest in URL for verification, integrity param ignored
		return f.oci.Fetch(ctx, url[len("oci://"):], destDir)
	case utils.HasSchemePrefix(url, "https://"), utils.HasSchemePrefix(url, "http://"):
		return f.http.FetchWithIntegrity(ctx, url, destDir, integrity)
	case strings.HasPrefix(url, "@") || strings.Contains(url, "@npm:"):
		return f.npm.FetchWithIntegrity(ctx, url, destDir, integrity)
	case utils.HasSchemePrefix(url, "file:"):
		return copyLocal(url[len("file:"):], destDir)
	default:
		return fmt.Errorf("unsupported URL scheme: %s", url)
	}
}
