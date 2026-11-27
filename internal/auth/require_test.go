package auth_test

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/auth"
)

func TestRequire_PutsTheConfiguredUserInTheContext(t *testing.T) {
	f := newFixture(t)
	srv := httptest.NewServer(f.mux)
	t.Cleanup(srv.Close)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	roundTrip(t, client, http.MethodPost, srv.URL+"/v1/session", credentials(username, password))

	resp := roundTrip(t, client, http.MethodGet, srv.URL+"/protected", "")

	if resp.StatusCode != http.StatusOK || resp.Body != "ok" {
		t.Fatalf("protected route = %d %q, want 200 ok", resp.StatusCode, resp.Body)
	}
	want := []auth.User{{Username: username, DisplayName: displayName}}
	if diff := cmp.Diff(want, f.protectedUsers()); diff != "" {
		t.Errorf("users seen by the handler (-want +got):\n%s", diff)
	}
}

func TestRequire_RefusesARequestWithoutACookieAndNeverCallsTheHandler(t *testing.T) {
	f := newFixture(t)

	rec := f.do(http.MethodGet, "/protected")

	problemOf(t, rec, http.StatusUnauthorized, "unauthenticated")
	if got := f.protectedCalls(); got != 0 {
		t.Errorf("handler calls = %d, want 0", got)
	}
}

func TestUserFrom_IsEmptyWithoutASession(t *testing.T) {
	if u, ok := auth.UserFrom(context.Background()); ok || u != (auth.User{}) {
		t.Errorf("UserFrom(empty context) = %+v, %v; want the zero user and false", u, ok)
	}
}

func TestRequire_DoesNotTouchTheOtherRoutes(t *testing.T) {
	f := newFixture(t)
	f.mux.HandleFunc("GET /open", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })

	if got := f.do(http.MethodGet, "/open").Code; got != http.StatusNoContent {
		t.Errorf("a route outside Require: status = %d, want 204", got)
	}
}

func TestSameOrigin_UnsafeMethodsMustComeFromTheSameOrigin(t *testing.T) {
	cases := []struct {
		name    string
		headers map[string]string
		want    int
	}{
		{"neither header (curl, tests)", nil, http.StatusOK},
		{"Sec-Fetch-Site same-origin", map[string]string{"Sec-Fetch-Site": "same-origin"}, http.StatusOK},
		{"Sec-Fetch-Site none (typed URL)", map[string]string{"Sec-Fetch-Site": "none"}, http.StatusOK},
		{"Sec-Fetch-Site cross-site", map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{"Sec-Fetch-Site same-site (a sibling subdomain)", map[string]string{"Sec-Fetch-Site": "same-site"}, http.StatusForbidden},
		{"Origin of another site", map[string]string{"Origin": "http://evil.example"}, http.StatusForbidden},
		{"Origin of the same host", map[string]string{"Origin": "http://example.com"}, http.StatusOK},
		{"Origin of the same host on another port", map[string]string{"Origin": "http://example.com:8080"}, http.StatusForbidden},
		{"Origin null (a sandboxed frame)", map[string]string{"Origin": "null"}, http.StatusForbidden},
		// A browser sets Sec-Fetch-Site itself and a page cannot forge it, so it
		// wins over Origin: behind a proxy that rewrites Host, Origin and Host
		// differ for a perfectly same-origin request.
		{"same-origin Sec-Fetch-Site beats a different Origin", map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "http://other.example"}, http.StatusOK},
		{"cross-site Sec-Fetch-Site beats a matching Origin", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "http://example.com"}, http.StatusForbidden},
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		for _, c := range cases {
			t.Run(method+"/"+c.name, func(t *testing.T) {
				f := newFixture(t)
				value := f.signIn()
				opts := []func(*http.Request){withCookie(value)}
				for k, v := range c.headers {
					opts = append(opts, withHeader(k, v))
				}

				rec := f.do(method, "/protected", opts...)

				if c.want == http.StatusForbidden {
					problemOf(t, rec, http.StatusForbidden, "cross_site")
					if got := f.protectedCalls(); got != 0 {
						t.Errorf("handler calls = %d, want 0 for a cross-site request", got)
					}
					return
				}
				if rec.Code != http.StatusOK {
					t.Errorf("status = %d, want 200: %s", rec.Code, rec.Body)
				}
			})
		}
	}
}

func TestSameOrigin_SafeMethodsAreNotChecked(t *testing.T) {
	f := newFixture(t)
	value := f.signIn()

	rec := f.do(http.MethodGet, "/protected", withCookie(value),
		withHeader("Sec-Fetch-Site", "cross-site"), withHeader("Origin", "http://evil.example"))

	if rec.Code != http.StatusOK {
		t.Errorf("GET with a cross-site origin: status = %d, want 200 (safe methods change nothing)", rec.Code)
	}
}

func TestSameOrigin_TheCrossSiteCheckComesBeforeTheCookieCheck(t *testing.T) {
	f := newFixture(t)

	// No cookie at all: a cross-site caller learns nothing about the session.
	rec := f.do(http.MethodPost, "/protected", withHeader("Sec-Fetch-Site", "cross-site"))

	problemOf(t, rec, http.StatusForbidden, "cross_site")
}

func TestSameOrigin_AppliesToTheLoginAndTheLogoutToo(t *testing.T) {
	f := newFixture(t)
	value := f.signIn()
	crossSite := withHeader("Sec-Fetch-Site", "cross-site")

	login := f.login(username, password, crossSite)
	logout := f.do(http.MethodDelete, "/v1/session", withCookie(value), crossSite)

	problemOf(t, login, http.StatusForbidden, "cross_site")
	if hasSessionCookie(login) {
		t.Error("a cross-site login must not set the cookie")
	}
	problemOf(t, logout, http.StatusForbidden, "cross_site")
	if hasSessionCookie(logout) {
		t.Error("a cross-site logout must not touch the cookie")
	}
	if got := f.login(username, password, withHeader("Origin", "http://evil.example")).Code; got != http.StatusForbidden {
		t.Errorf("login with a foreign Origin: status = %d, want 403", got)
	}
	if got := f.login(username, password, withHeader("Sec-Fetch-Site", "same-origin")).Code; got != http.StatusOK {
		t.Errorf("same-origin login: status = %d, want 200", got)
	}
}

func TestSameOrigin_ACrossSiteLoginIsNotAGuessAndDoesNotSpendTheBudget(t *testing.T) {
	f := newFixture(t, func(o *auth.Options) { o.FailLimit = 2 })

	for range 10 {
		f.login(username, "wrong", withHeader("Sec-Fetch-Site", "cross-site"))
	}

	if got := f.login(username, "wrong").Code; got != http.StatusUnauthorized {
		t.Errorf("first real wrong password: status = %d, want 401", got)
	}
}
