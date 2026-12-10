package fetcher

import (
	"context"
	"fmt"
	"strings"

	"github.com/redhat-developer/rhdh-operator/pkg/utils"
)

// Fetcher downloads plugins/artifacts from various sources
type Fetcher struct {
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
// There is deliberately no option that applies one Security value to every protocol.
// A single plugin list routinely mixes sources - a private OCI registry alongside
// public HTTPS archives and npmjs.org - so a trust override needed to reach one of
// them must be requested per transport rather than weakening all of them at once.
// See buildSecurity in cmd/plugin-fetch for how the environment variables map on.
//
// Options are collected first and the per-protocol fetchers built afterwards, so the
// order in which they are passed does not matter.
func New(opts ...FetcherOption) *Fetcher {
	f := &Fetcher{}
	for _, opt := range opts {
		opt(f)
	}

	f.oci = NewOCIFetcher(f.ociOpts...)
	f.http = NewHTTPFetcher(f.httpOpts...)
	f.npm = NewNPMFetcher(f.npmOpts...)

	return f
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
		// Reported as scheme://host: an unroutable value may still carry a credential
		// in its userinfo or query string.
		return fmt.Errorf("unsupported URL scheme: %s", safeURLString(url))
	}
}
