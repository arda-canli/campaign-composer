package auth_test

import (
	"net/http"
	"net/netip"
	"strings"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/auth"
)

const (
	// proxyAddr is where nginx connects from, inside the trusted prefix below.
	proxyAddr = "172.18.0.5:44000"
	// browserA and browserB are two real clients, as the proxy would report
	// them in X-Real-IP.
	browserA = "203.0.113.7"
	browserB = "203.0.113.8"
)

var trustedNet = netip.MustParsePrefix("172.18.0.0/16")

func behindProxy(o *auth.Options) { o.TrustedProxies = []netip.Prefix{trustedNet} }

// failFrom makes n failed logins that arrive through remote with X-Real-IP
// set to realIP (not set when empty), and returns the last status.
func failFrom(f *fixture, n int, remote, realIP string) int {
	f.t.Helper()
	var code int
	for range n {
		opts := []func(*http.Request){withRemote(remote)}
		if realIP != "" {
			opts = append(opts, withHeader("X-Real-IP", realIP))
		}
		code = f.login(username, "wrong", opts...).Code
	}
	return code
}

// Row 5: behind a trusted proxy every browser reaches us from the proxy's
// address, so the client is the one the proxy names.
func TestTrustedProxies_TheThrottleKeysOnTheClientTheProxyNames(t *testing.T) {
	f := newFixture(t, behindProxy)
	failFrom(f, 5, proxyAddr, browserA)

	if got := f.login(username, "wrong", withRemote(proxyAddr), withHeader("X-Real-IP", browserA)).Code; got != http.StatusTooManyRequests {
		t.Errorf("sixth failure of one browser: status = %d, want 429", got)
	}
	// One browser's failures must not lock everyone else out, which is what a
	// throttle keyed on the proxy's address would do.
	if got := f.login(username, "wrong", withRemote(proxyAddr), withHeader("X-Real-IP", browserB)).Code; got != http.StatusUnauthorized {
		t.Errorf("another browser through the same proxy: status = %d, want 401", got)
	}
}

func TestTrustedProxies_ASpoofedHeaderFromAnUntrustedPeerIsIgnored(t *testing.T) {
	f := newFixture(t, behindProxy)
	const stranger = "192.0.2.9:50000"
	// Five failures, each claiming to be someone else.
	for _, claimed := range []string{"198.51.100.1", "198.51.100.2", "198.51.100.3", "198.51.100.4", "198.51.100.5"} {
		f.login(username, "wrong", withRemote(stranger), withHeader("X-Real-IP", claimed))
	}

	got := f.login(username, "wrong", withRemote(stranger), withHeader("X-Real-IP", "198.51.100.99")).Code

	if got != http.StatusTooManyRequests {
		t.Errorf("a fresh X-Real-IP from an untrusted peer: status = %d, want 429 (the header is client-controlled)", got)
	}
}

func TestTrustedProxies_WithNoneConfiguredTheHeaderIsNeverTrusted(t *testing.T) {
	f := newFixture(t)
	failFrom(f, 5, proxyAddr, browserA)

	if got := f.login(username, "wrong", withRemote(proxyAddr), withHeader("X-Real-IP", browserB)).Code; got != http.StatusTooManyRequests {
		t.Errorf("another X-Real-IP with no trusted proxy: status = %d, want 429", got)
	}
}

func TestTrustedProxies_AMissingOrMalformedHeaderFallsBackToThePeer(t *testing.T) {
	for name, header := range map[string]string{
		"missing":          "",
		"not an address":   "not-an-ip",
		"a list":           "203.0.113.7, 198.51.100.1",
		"an address+port":  "203.0.113.7:4000",
		"empty after trim": "   ",
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, behindProxy)
			failFrom(f, 5, proxyAddr, header)

			// The proxy's own address is the client now, so the sixth request
			// without a usable header is refused.
			opts := []func(*http.Request){withRemote(proxyAddr)}
			if header != "" {
				opts = append(opts, withHeader("X-Real-IP", header))
			}
			got := f.login(username, "wrong", opts...).Code
			if got != http.StatusTooManyRequests {
				t.Errorf("status = %d, want 429: the five bad headers were counted against the proxy's address", got)
			}
		})
	}
}

func TestTrustedProxies_SeveralHeaderValuesAreAmbiguousAndFallBackToThePeer(t *testing.T) {
	f := newFixture(t, behindProxy)
	two := func(r *http.Request) { r.Header.Add("X-Real-IP", browserA); r.Header.Add("X-Real-IP", browserB) }
	for range 5 {
		f.login(username, "wrong", withRemote(proxyAddr), two)
	}

	if got := f.login(username, "wrong", withRemote(proxyAddr), two).Code; got != http.StatusTooManyRequests {
		t.Errorf("sixth request with the header twice: status = %d, want 429 (counted against the proxy's address)", got)
	}
	// Neither of the two values was taken as a client: the first one has no
	// failures of its own.
	if got := f.login(username, "wrong", withRemote(proxyAddr), withHeader("X-Real-IP", browserA)).Code; got != http.StatusUnauthorized {
		t.Errorf("the first value as a single header: status = %d, want 401: the doubled header must not have been read as that client", got)
	}
}

func TestTrustedProxies_XForwardedForIsNeverUsedEvenBehindATrustedProxy(t *testing.T) {
	f := newFixture(t, behindProxy)
	for _, claimed := range []string{"198.51.100.1", "198.51.100.2", "198.51.100.3", "198.51.100.4", "198.51.100.5"} {
		f.login(username, "wrong", withRemote(proxyAddr), withHeader("X-Forwarded-For", claimed))
	}

	got := f.login(username, "wrong", withRemote(proxyAddr), withHeader("X-Forwarded-For", "198.51.100.99")).Code

	if got != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429: X-Forwarded-For must not name the client", got)
	}
}

func TestTrustedProxies_OneClientHasOneSpelling(t *testing.T) {
	f := newFixture(t, behindProxy)
	spellings := []string{"203.0.113.7", "::ffff:203.0.113.7", "203.0.113.7", "::ffff:203.0.113.7", "203.0.113.7"}
	for _, s := range spellings {
		f.login(username, "wrong", withRemote(proxyAddr), withHeader("X-Real-IP", s))
	}

	got := f.login(username, "wrong", withRemote(proxyAddr), withHeader("X-Real-IP", browserA)).Code

	if got != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429: the IPv4-mapped spelling is the same client", got)
	}
}

func TestTrustedProxies_AnIPv6ProxyAndClient(t *testing.T) {
	f := newFixture(t, func(o *auth.Options) { o.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("fd00::/8")} })
	const proxy6 = "[fd00::5]:44000"
	failFrom(f, 5, proxy6, "2001:db8::7")

	if got := f.login(username, "wrong", withRemote(proxy6), withHeader("X-Real-IP", "2001:db8::7")).Code; got != http.StatusTooManyRequests {
		t.Errorf("sixth failure of an IPv6 client: status = %d, want 429", got)
	}
	if got := f.login(username, "wrong", withRemote(proxy6), withHeader("X-Real-IP", "2001:db8::8")).Code; got != http.StatusUnauthorized {
		t.Errorf("another IPv6 client: status = %d, want 401", got)
	}
}

func TestNew_RejectsAnInvalidTrustedProxyPrefix(t *testing.T) {
	o := baseOptions()
	o.TrustedProxies = []netip.Prefix{trustedNet, {}}

	_, err := auth.New(o)

	if err == nil || !strings.Contains(err.Error(), "TrustedProxies") {
		t.Fatalf("err = %v, want one that mentions TrustedProxies", err)
	}
}
