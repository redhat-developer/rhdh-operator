package fetcher

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// maxRedirects caps the redirect chain. net/http applies its own 10-redirect limit only
// when CheckRedirect is nil, so setting one means owning the limit too.
const maxRedirects = 10

// URL schemes. url.Parse lowercases the scheme, so plain comparisons are sufficient.
const (
	schemeHTTP  = "http"
	schemeHTTPS = "https"
)

// ErrRedirectPolicy marks an error produced by checkRedirect. See unwrapRedirectPolicy.
var ErrRedirectPolicy = errors.New("redirect refused by policy")

// ErrMalformedRedirect classifies an unparseable redirect target, whose own error text
// cannot be shown. See safeCause.
var ErrMalformedRedirect = errors.New("server returned a malformed Location header")

// safeURL renders a URL for an error message, dropping the userinfo, query and fragment
// and keeping the scheme, host and path.
//
// url.URL.Redacted is NOT a substitute: it masks only the password, leaving the username
// and the entire query string, which is where every presigned URL scheme (S3, Azure,
// GCS, CloudFront) carries its signature. These errors reach operator logs and CR status
// conditions.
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

// unwrapRedirectPolicy returns the policy error inside a *url.Error, or nil if err did
// not come from checkRedirect. net/http wraps a CheckRedirect failure in a *url.Error
// whose URL field is the raw Location; dropping that envelope is what keeps it unprinted.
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

// redactURLError makes a *url.Error safe to print. net/http strips only the password
// from the URL it reports, and its cause may hold a raw header value.
func redactURLError(err error) error {
	var uerr *url.Error
	if !errors.As(err, &uerr) {
		return err
	}
	return &url.Error{Op: uerr.Op, URL: safeURLString(uerr.URL), Err: safeCause(uerr.Err)}
}

// locationParseFailure is net/http's wording for a redirect target it could not parse
// (client.go: "failed to parse Location header %q: %v"). Matching the text is the only
// option: that message uses %v, so the parse error is not wrapped and errors.As cannot
// reach it. TestHTTPFetcher_MalformedRedirectHidesCredentials fails if the wording moves.
const locationParseFailure = "failed to parse Location header"

// safeCause replaces a *url.Error cause that was built from a raw header value.
//
// net/http resolves the Location header at the top of its redirect loop, before
// CheckRedirect is consulted, so a malformed target never reaches the redirect policy.
// It is reported instead as a cause quoting the header verbatim - twice, since
// url.Parse's own error repeats it. The parser's explanation goes too: url.EscapeError
// and url.InvalidHostError quote the fragment of the URL they tripped over.
func safeCause(err error) error {
	if err == nil || !strings.HasPrefix(err.Error(), locationParseFailure) {
		return err
	}
	return ErrMalformedRedirect
}

// Security holds the transport security settings for the OCI, HTTP and NPM fetchers.
// It describes how a connection is made, and is separate from the operator-side
// ALLOW_INSECURE_PACKAGE_URLS check, which validates the URL as declared in the CR.
//
// The zero value is the secure default: system CA pool, verification on, plaintext
// refused. See docs/configuration.md for why the settings are scoped per transport.
type Security struct {
	// Insecure switches OCI registry access to plain HTTP, for a local development
	// registry that serves no TLS. OCI only: the other transports state the scheme in
	// the URL. It does NOT imply SkipTLSVerify - set both if the endpoint also has an
	// untrusted certificate.
	Insecure bool

	// SkipTLSVerify keeps HTTPS but skips certificate verification; the connection stays
	// encrypted. Scoped to OCI by the caller - see buildSecurity in cmd/plugin-fetch.
	SkipTLSVerify bool

	// CACert is a PEM bundle of additional or replacement trust roots. An unparseable
	// bundle is ignored in favour of the system pool, so the failure surfaces as a TLS
	// verification error rather than as a silently trusting client.
	CACert []byte

	// AppendCACert adds CACert to the system pool instead of replacing it. Replacing
	// pins trust to one registry; appending is for transports that also reach public
	// hosts in the same install.
	AppendCACert bool
}

// certPool returns the pool CACert should be added to. A nil return means no usable
// pool, and the caller must then leave RootCAs unset so verification falls back to the
// system defaults rather than to a pool holding only the configured roots.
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

// transport builds the RoundTripper described by s. It returns http.DefaultTransport
// unchanged when nothing applies, and otherwise clones it and replaces only the TLS
// config - building a fresh &http.Transport instead would drop proxy handling,
// connection pooling and HTTP/2. Settings compose rather than overwrite each other.
func (s Security) transport() http.RoundTripper {
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	customized := false

	if s.SkipTLSVerify {
		tlsConfig.InsecureSkipVerify = true //nolint:gosec // opt-in, documented as development only
		customized = true
	}
	if len(s.CACert) > 0 {
		// On failure RootCAs stays unset; see the CACert field.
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
// caps the chain length. There is no opt-out; Security.Insecure governs OCI only.
//
// The rule is never-downgrade, not always-HTTPS, so comparing against the preceding hop
// alone is sufficient - returning to plaintext takes exactly one https->http step:
//
//	https -> http          refused
//	http  -> https -> http refused at the second hop
//	http  -> http          allowed (the operator admitted the http:// URL as declared)
//
// Cross-host https->https is followed, since CDNs routinely redirect to a signed blob.
// Assurance about which host served the bytes comes from an integrity hash, not here.
//
// HTTP and NPM only: the OCI path hands a RoundTripper to go-containerregistry, which
// builds its own http.Client and exposes no CheckRedirect hook.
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

// plaintextAuthGuard removes the Authorization header from any non-HTTPS request.
//
// Withholding the token at the call site is not enough, and is in fact the trigger:
// net/http synthesises Authorization: Basic from URL userinfo precisely when the header
// is empty (send in net/http/client.go), so http://user:pass@registry/ would go out in
// cleartext. That synthesis happens after the request is built, and every redirect hop
// passes through here, so the guard belongs in the RoundTripper.
type plaintextAuthGuard struct {
	base http.RoundTripper
}

func (g plaintextAuthGuard) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != schemeHTTPS && req.Header.Get("Authorization") != "" {
		// A RoundTripper must not modify the request it is given.
		req = req.Clone(req.Context())
		req.Header.Del("Authorization")
	}
	return g.base.RoundTrip(req)
}

// httpClient builds the client for the HTTP and NPM fetchers. OCI uses s.transport()
// directly: INSECURE is a documented opt-in to sending registry credentials over plain
// HTTP, which is the only way to authenticate to a registry serving no TLS.
func (s Security) httpClient() *http.Client {
	return &http.Client{
		Transport:     plaintextAuthGuard{base: s.transport()},
		CheckRedirect: s.checkRedirect,
	}
}
