package fetcher

import (
	"crypto/x509"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rootCAs returns the trust roots the Security value's transport would use, or nil if
// it leaves the system defaults in place.
func rootCAs(t *testing.T, sec Security) *x509.CertPool {
	t.Helper()
	transport, ok := sec.transport().(*http.Transport)
	require.True(t, ok)
	if transport.TLSClientConfig == nil {
		return nil
	}
	return transport.TLSClientConfig.RootCAs
}

// TestCACertReplacesRootsByDefault pins the OCI behaviour: trust is pinned to exactly
// the configured CA, so a registry presenting a publicly-issued certificate is not
// accepted just because the system trusts it.
func TestCACertReplacesRootsByDefault(t *testing.T) {
	caCert := testCACert(t)

	pool := rootCAs(t, Security{CACert: caCert})
	require.NotNil(t, pool)

	onlyPrivate := x509.NewCertPool()
	require.True(t, onlyPrivate.AppendCertsFromPEM(caCert))
	assert.True(t, pool.Equal(onlyPrivate), "default mode should trust only the configured CA")
}

// TestAppendCACertKeepsSystemRoots covers the mixed-source install: a private OCI
// registry CA supplied through CA_FILE must not stop HTTPS archives and npmjs.org,
// which chain to public roots, from verifying.
func TestAppendCACertKeepsSystemRoots(t *testing.T) {
	systemPool, err := x509.SystemCertPool()
	require.NoError(t, err, "test needs a readable system pool")

	caCert := testCACert(t)
	pool := rootCAs(t, Security{CACert: caCert, AppendCACert: true})
	require.NotNil(t, pool)

	onlyPrivate := x509.NewCertPool()
	require.True(t, onlyPrivate.AppendCertsFromPEM(caCert))

	// Public roots survive, so system-trusted download hosts still verify...
	assert.False(t, pool.Equal(onlyPrivate), "appending must not discard the system roots")
	// ...and the private CA was genuinely added on top of them.
	assert.False(t, pool.Equal(systemPool), "the configured CA should be added to the system roots")
}

// TestInvalidCACertKeepsSystemDefaults checks that an unreadable bundle degrades to the
// system pool rather than to a pool that trusts nothing or trusts everything.
func TestInvalidCACertKeepsSystemDefaults(t *testing.T) {
	invalid := []byte("-----BEGIN CERTIFICATE-----\nNOT_A_CERTIFICATE\n-----END CERTIFICATE-----")

	for _, mode := range []struct {
		name   string
		append bool
	}{
		{"replace", false},
		{"append", true},
	} {
		t.Run(mode.name, func(t *testing.T) {
			sec := Security{CACert: invalid, AppendCACert: mode.append}
			assert.Equal(t, http.DefaultTransport, sec.transport())
		})
	}
}

// TestSkipTLSVerifyIsNotImpliedByOtherSettings guards the scoping decision: nothing
// except SkipTLSVerify itself may turn certificate verification off.
func TestSkipTLSVerifyIsNotImpliedByOtherSettings(t *testing.T) {
	for _, tc := range []struct {
		name string
		sec  Security
	}{
		{"insecure", Security{Insecure: true}},
		{"ca cert", Security{CACert: testCACert(t)}},
		{"ca cert appended", Security{CACert: testCACert(t), AppendCACert: true}},
		{"insecure with ca cert", Security{Insecure: true, CACert: testCACert(t), AppendCACert: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			transport, ok := tc.sec.transport().(*http.Transport)
			require.True(t, ok)
			if transport.TLSClientConfig != nil {
				assert.False(t, transport.TLSClientConfig.InsecureSkipVerify)
			}
		})
	}
}

// TestSafeURL pins what a redacted URL keeps and what it drops: enough to identify the
// artifact that failed, nothing that authenticates a request.
func TestSafeURL(t *testing.T) {
	tests := []struct {
		name     string
		rawURL   string
		expected string
	}{
		{
			name:     "drops userinfo, query and fragment",
			rawURL:   "https://user:pass@cdn.example.com/blob/plugin-1.0.0.tgz?X-Amz-Signature=abc#frag",
			expected: "https://cdn.example.com/blob/plugin-1.0.0.tgz",
		},
		{
			name:     "keeps the path, which names the artifact",
			rawURL:   "http://localhost:4873/@scope/pkg/-/pkg-1.0.0.tgz",
			expected: "http://localhost:4873/@scope/pkg/-/pkg-1.0.0.tgz",
		},
		{
			name:     "drops a username even without a password",
			rawURL:   "https://token@registry.example.com/plugin.tgz",
			expected: "https://registry.example.com/plugin.tgz",
		},
		{
			name:     "host only",
			rawURL:   "https://registry.example.com",
			expected: "https://registry.example.com",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, err := url.Parse(tt.rawURL)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, safeURL(u))
		})
	}
}

func TestSafeURLString_Unparseable(t *testing.T) {
	// An unparseable value is never echoed back: it may still hold a credential.
	assert.Equal(t, "<unparseable URL>", safeURLString("://%%not a url"))
	assert.Equal(t, "<unknown>", safeURL(nil))
}
