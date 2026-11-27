package auth_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/auth"
)

func TestMetrics_EverySeriesExistsBeforeTheFirstRequest(t *testing.T) {
	f := newFixture(t)

	for _, result := range []string{"ok", "invalid", "throttled"} {
		if got := f.metric("auth_logins_total", map[string]string{"result": result}); got != 0 {
			t.Errorf("auth_logins_total{%s} = %v, want 0", result, got)
		}
	}
	for _, reason := range []string{"missing", "invalid", "expired", "cross_site"} {
		if got := f.metric("auth_rejections_total", map[string]string{"reason": reason}); got != 0 {
			t.Errorf("auth_rejections_total{%s} = %v, want 0", reason, got)
		}
	}
}

func TestMetrics_CountLoginsAndRejections(t *testing.T) {
	f := newFixture(t, func(o *auth.Options) { o.FailLimit = 2; o.TTL = time.Hour })
	good := f.signIn()
	f.login(username, password)
	f.login(username, "wrong", withRemote(clientA))
	f.login("mallory", "wrong", withRemote(clientA))
	f.login(username, password, withRemote(clientA)) // throttled
	f.do(http.MethodGet, "/protected")
	f.do(http.MethodGet, "/protected", withCookie(good+"x"))
	f.do(http.MethodGet, "/protected", withCookie("garbage"))
	f.do(http.MethodPost, "/protected", withCookie(good), withHeader("Sec-Fetch-Site", "cross-site"))
	f.login(username, password, withHeader("Origin", "http://evil.example"))
	f.clock.Advance(time.Hour)
	f.do(http.MethodGet, "/protected", withCookie(good))

	logins := map[string]float64{"ok": 2, "invalid": 2, "throttled": 1}
	for result, want := range logins {
		if got := f.metric("auth_logins_total", map[string]string{"result": result}); got != want {
			t.Errorf("auth_logins_total{%s} = %v, want %v", result, got, want)
		}
	}
	rejections := map[string]float64{"missing": 1, "invalid": 2, "expired": 1, "cross_site": 2}
	for reason, want := range rejections {
		if got := f.metric("auth_rejections_total", map[string]string{"reason": reason}); got != want {
			t.Errorf("auth_rejections_total{%s} = %v, want %v", reason, got, want)
		}
	}
}

// GET /v1/session is how the page asks "am I signed in?"; a 401 there is the
// normal answer for a visitor, not a refusal worth counting.
func TestMetrics_TheSessionProbeDoesNotCountAsARejection(t *testing.T) {
	f := newFixture(t)

	for range 3 {
		f.do(http.MethodGet, "/v1/session")
	}

	if got := f.metric("auth_rejections_total", map[string]string{"reason": "missing"}); got != 0 {
		t.Errorf("auth_rejections_total{missing} = %v, want 0", got)
	}
}
