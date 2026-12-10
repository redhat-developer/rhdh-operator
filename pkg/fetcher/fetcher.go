package fetcher

import (
	"context"
	"fmt"
	"strings"

	"github.com/redhat-developer/rhdh-operator/pkg/utils"
)

// Fetcher downloads plugins/artifacts from various sources
type Fetcher struct {
	sec      Security
	ociOpts  []OCIOption
	httpOpts []HTTPOption
	npmOpts  []NPMOption

	oci  *OCIFetcher
	http *HTTPFetcher
	npm  *NPMFetcher
}

// FetcherOption configures the Fetcher
type FetcherOption func(*Fetcher)

// New creates a new Fetcher with the given options.
//
// Options are collected first and the per-protocol fetchers built afterwards, so that
// the order in which they are passed does not matter and WithSecurity is not undone by
// a later WithOCIOptions.
func New(opts ...FetcherOption) *Fetcher {
	f := &Fetcher{}
	for _, opt := range opts {
		opt(f)
	}

	// Security first, so an explicit per-protocol option can still override it.
	f.oci = NewOCIFetcher(append([]OCIOption{WithOCISecurity(f.sec)}, f.ociOpts...)...)
	f.http = NewHTTPFetcher(append([]HTTPOption{WithHTTPSecurity(f.sec)}, f.httpOpts...)...)
	f.npm = NewNPMFetcher(append([]NPMOption{WithNPMSecurity(f.sec)}, f.npmOpts...)...)

	return f
}

// WithSecurity applies the same transport security settings to every protocol, so that
// one set of flags means the same thing whether a plugin arrives over OCI, HTTPS or NPM.
//
// Note that the redirect policy in Security reaches the HTTP and NPM fetchers only: the
// OCI path hands a RoundTripper to go-containerregistry, which builds its own
// http.Client internally and exposes no CheckRedirect hook. The TLS settings apply to
// all three.
func WithSecurity(sec Security) FetcherOption {
	return func(f *Fetcher) {
		f.sec = sec
	}
}

// WithOCIOptions configures the OCI fetcher with the given options
func WithOCIOptions(opts ...OCIOption) FetcherOption {
	return func(f *Fetcher) {
		f.ociOpts = append(f.ociOpts, opts...)
	}
}

// WithHTTPOptions configures the HTTP fetcher with the given options
func WithHTTPOptions(opts ...HTTPOption) FetcherOption {
	return func(f *Fetcher) {
		f.httpOpts = append(f.httpOpts, opts...)
	}
}

// WithNPMOptions configures the NPM fetcher with the given options
func WithNPMOptions(opts ...NPMOption) FetcherOption {
	return func(f *Fetcher) {
		f.npmOpts = append(f.npmOpts, opts...)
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
