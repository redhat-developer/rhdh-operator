package fetcher

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

// maxRedirects caps how many redirects are followed. net/http applies its own
// 10-redirect limit only when CheckRedirect is nil, so the limit is enforced here.
const maxRedirects = 10

// URL schemes. url.Parse lowercases the scheme, so plain comparisons are sufficient.
const (
	schemeHTTP  = "http"
	schemeHTTPS = "https"
)

// ErrRedirectPolicy marks an error produced by checkRedirect, so the fetch boundary can
// recognise it and return it directly instead of letting net/http wrap it in a
// *url.Error carrying the raw Location header. See safeURL for why that matters.
var ErrRedirectPolicy = errors.New("redirect refused by policy")

// safeURL renders a URL for an error message with the userinfo and query string
// removed, keeping the scheme, host and path.
//
// url.URL.Redacted is not enough: it masks only the password, leaving the username and
// the whole query string intact. The query is where credentials actually live on this
// code path - every presigned URL scheme a registry or CDN redirects to signs through
// it (S3 X-Amz-Signature, Azure sig, GCS X-Goog-Signature, CloudFront Signature) - and
// these errors reach operator logs and CR status conditions.
//
// The path is kept because it is what makes a message diagnosable, naming the artifact
// that failed, and because the signing schemes above do not put secrets there. The
// fragment is dropped as well; it is never sent to a server, so it carries no
// information about what went wrong.
func safeURL(u *url.URL) string {
	if u == nil {
		return "<unknown>"
	}
	redacted := *u
	redacted.User = nil
	redacted.RawQuery = ""
	redacted.ForceQuery = false
	redacted.Fragment = ""
	redacted.RawFragment = ""
	return redacted.String()
}

// safeURLString is safeURL for a URL that has not been parsed yet. An unparseable value
// is never echoed back, since it may still contain a credential.
func safeURLString(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "<unparseable URL>"
	}
	return safeURL(u)
}

// unwrapRedirectPolicy returns the policy error inside a *url.Error, or nil if err was
// not caused by checkRedirect.
//
// net/http wraps a CheckRedirect failure in a *url.Error whose URL field is the raw
// Location header. Returning the inner error drops that envelope, keeping the caller's
// message free of a URL the policy itself was careful not to print.
func unwrapRedirectPolicy(err error) error {
	if !errors.Is(err, ErrRedirectPolicy) {
		return nil
	}
	var uerr *url.Error
	if errors.As(err, &uerr) {
		return uerr.Err
	}
	return err
}

// redactURLError rewrites the URL inside a *url.Error to its scheme://host form.
//
// Transport failures - a refused connection, a TLS handshake error - are reported by
// net/http as a *url.Error carrying the full request URL, and net/http strips only the
// password from it. Any query-string credential in the URL being fetched would
// otherwise reach the logs through this path.
func redactURLError(err error) error {
	var uerr *url.Error
	if !errors.As(err, &uerr) {
		return err
	}
	return &url.Error{Op: uerr.Op, URL: safeURLString(uerr.URL), Err: uerr.Err}
}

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
	// Insecure switches OCI registry access to the plain HTTP protocol, for a local
	// development registry that serves no TLS at all.
	//
	// It applies to OCI only, and there is deliberately no equivalent for the archive
	// and NPM download paths: those always require HTTPS once a fetch is under way.
	// NPM requests carry an Authorization bearer token, so an exception taken out to
	// reach a plain-HTTP registry must not be able to put that token on the wire in
	// cleartext. A plaintext package URL is a separate decision made by the operator
	// through ALLOW_INSECURE_PACKAGE_URLS, which admits the URL as declared without
	// also admitting wherever that server may redirect to.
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

// checkRedirect refuses a redirect that would downgrade the transfer to plaintext, and
// caps the length of a redirect chain. There is no opt-out: Security.Insecure governs
// the OCI protocol only.
//
// The rule is never-downgrade rather than always-HTTPS. A URL the user wrote states an
// intent: https:// asks for an authenticated, tamper-proof fetch, and finishing it over
// plaintext would break that intent silently. An http:// URL - which the operator must
// have admitted through ALLOW_INSECURE_PACKAGE_URLS for it to reach this far - states
// the opposite, and a further plaintext hop takes nothing away that the user had.
// Nothing needs to be propagated from the operator for this: the scheme the chain
// starts with is itself the record of what was admitted.
//
// Comparing against the preceding hop is enough to enforce it, because returning to
// plaintext after being secured requires exactly one HTTPS-to-HTTP step:
//
//	https -> http          refused
//	http  -> https -> http refused at the second hop
//	http  -> http          allowed
//
// Cross-host HTTPS-to-HTTPS redirects are followed, since registries and CDNs routinely
// redirect to a signed blob URL. A caller that needs assurance about *which* host
// ultimately served the bytes should supply an integrity hash rather than rely on this.
//
// This applies to the HTTP and NPM fetchers only. The OCI path hands a RoundTripper to
// go-containerregistry, which builds its own http.Client internally and so exposes no
// CheckRedirect hook; registry redirects are handled inside that library.
func (s Security) checkRedirect(req *http.Request, via []*http.Request) error {
	previous := via[len(via)-1].URL

	if req.URL.Scheme != schemeHTTP && req.URL.Scheme != schemeHTTPS {
		return fmt.Errorf("%w: unsupported scheme %q, redirected from %s",
			ErrRedirectPolicy, req.URL.Scheme, safeURL(previous))
	}
	if previous.Scheme == schemeHTTPS && req.URL.Scheme != schemeHTTPS {
		return fmt.Errorf("%w: %s redirected the transfer to plaintext %s",
			ErrRedirectPolicy, safeURL(previous), safeURL(req.URL))
	}
	if len(via) >= maxRedirects {
		return fmt.Errorf("%w: stopped after %d redirects", ErrRedirectPolicy, maxRedirects)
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
