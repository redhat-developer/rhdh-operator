package fetcher

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
)

// maxRedirects caps how many redirects are followed. net/http applies its own
// 10-redirect limit only when CheckRedirect is nil, so the limit is enforced here.
const maxRedirects = 10

// Security holds the transport security settings shared by the OCI, HTTP and NPM
// fetchers, so that a single set of flags means the same thing on every protocol.
//
// These settings describe *how a connection is made*, and are deliberately separate
// from the operator-side ALLOW_INSECURE_PACKAGE_URLS check, which validates the
// package URL *as declared in the CR*. The two gate different inputs: a redirect
// target, for example, is chosen by the remote server at fetch time and so can only
// be checked here.
//
// The zero value is the secure default: system CA pool, certificate verification on,
// plaintext HTTP refused.
type Security struct {
	// Insecure allows plaintext HTTP: plain-HTTP OCI registries, and redirects
	// that leave HTTPS for HTTP.
	//
	// Development and testing only. It permits a download that began over HTTPS to
	// finish over an unauthenticated channel where an on-path attacker can substitute
	// the payload. Note that ALLOW_INSECURE_PACKAGE_URLS does not constrain this: a
	// legitimate https:// package URL passes operator validation and only becomes
	// plaintext at redirect time.
	//
	// Insecure does not imply SkipTLSVerify; set both if an HTTPS endpoint with an
	// untrusted certificate is also involved.
	Insecure bool

	// SkipTLSVerify keeps HTTPS but skips certificate verification. The connection
	// stays encrypted; only the identity of the peer goes unchecked.
	//
	// This is deliberately not shared between transports by the caller: an override
	// needed to reach one private registry must not silently disable verification for
	// every other host an install also talks to. See buildSecurity in cmd/plugin-fetch.
	SkipTLSVerify bool

	// CACert is a PEM bundle of additional or replacement trust roots. An unparseable
	// bundle is ignored, falling back to the system pool, so that the failure surfaces
	// as a clear TLS verification error at fetch time rather than as a silently
	// trusting client. How the bundle is applied depends on AppendCACert.
	CACert []byte

	// AppendCACert adds CACert to the system pool instead of replacing it.
	//
	// Replacing (the default) pins trust to exactly the given roots, which is what a
	// caller fetching from one known private registry wants. Appending is for
	// transports that also reach public hosts in the same install - a plugin list can
	// mix a private OCI registry with public HTTPS archives and npmjs.org - where
	// replacing the system pool would make every public download fail verification.
	AppendCACert bool
}

// certPool returns the pool CACert should be added to: the system pool when appending,
// an empty one when replacing.
//
// A nil return means no usable pool, in which case the caller leaves RootCAs unset so
// that verification falls back to the system defaults rather than to a pool holding
// only the configured roots.
func (s Security) certPool() *x509.CertPool {
	if !s.AppendCACert {
		return x509.NewCertPool()
	}
	pool, err := x509.SystemCertPool()
	if err != nil {
		return nil
	}
	return pool
}

// transport builds the RoundTripper described by s.
//
// When no TLS customization applies it returns http.DefaultTransport unchanged;
// otherwise it clones it and replaces only the TLS config, so that proxy handling,
// connection pooling and HTTP/2 negotiation are preserved either way.
//
// Unlike the per-option transports this replaces, the settings compose: CACert and
// SkipTLSVerify can be combined without one silently discarding the other.
func (s Security) transport() http.RoundTripper {
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	customized := false

	if s.SkipTLSVerify {
		tlsConfig.InsecureSkipVerify = true //nolint:gosec // opt-in, documented as development only
		customized = true
	}
	if len(s.CACert) > 0 {
		// An unparseable bundle, or an unreadable system pool, leaves RootCAs unset so
		// the failure shows up as a clear TLS verification error rather than as a
		// silently trusting client or one that has lost its public roots.
		if pool := s.certPool(); pool != nil && pool.AppendCertsFromPEM(s.CACert) {
			tlsConfig.RootCAs = pool
			customized = true
		}
	}

	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok || !customized {
		return http.DefaultTransport
	}

	t := base.Clone()
	t.TLSClientConfig = tlsConfig
	return t
}

// checkRedirect refuses redirects that would downgrade the transfer to plaintext HTTP,
// and caps the length of a redirect chain.
//
// Registries and CDNs routinely redirect to a signed blob URL, so HTTPS-to-HTTPS
// redirects are followed. A caller that needs assurance about *which* host ultimately
// served the bytes should supply an integrity hash rather than rely on this check.
//
// This applies to the HTTP and NPM fetchers only. The OCI path hands a RoundTripper to
// go-containerregistry, which builds its own http.Client internally and so exposes no
// CheckRedirect hook; registry redirects are handled inside that library.
func (s Security) checkRedirect(req *http.Request, via []*http.Request) error {
	// url.Parse lowercases the scheme, so a plain comparison is sufficient.
	if !s.Insecure && req.URL.Scheme != "https" {
		return fmt.Errorf("refusing to follow redirect to non-HTTPS URL %q (redirected from %q)",
			req.URL.Redacted(), via[len(via)-1].URL.Redacted())
	}
	if len(via) >= maxRedirects {
		return fmt.Errorf("stopped after %d redirects", maxRedirects)
	}
	return nil
}

// httpClient builds an http.Client applying both the TLS settings and the redirect
// policy described by s.
func (s Security) httpClient() *http.Client {
	return &http.Client{
		Transport:     s.transport(),
		CheckRedirect: s.checkRedirect,
	}
}
