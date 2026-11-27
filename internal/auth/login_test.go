package auth_test

import (
	"encoding/base64"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/auth"
)

// The cookie's value is two unpadded base64url segments: the payload and its
// HMAC-SHA256.
var setCookieHeader = regexp.MustCompile(`^cc_session=[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+; Path=/; Max-Age=43200; HttpOnly; SameSite=Strict$`)

func TestLogin_SetsASignedSessionCookieAndTheJarSendsItBack(t *testing.T) {
	f := newFixture(t)
	srv := httptest.NewServer(f.mux)
	t.Cleanup(srv.Close)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}

	resp := roundTrip(t, client, http.MethodPost, srv.URL+"/v1/session", credentials(username, password))

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login status = %d, want 200: %s", resp.StatusCode, resp.Body)
	}
	want := sessionBody{Username: username, DisplayName: displayName, ExpiresAt: epoch.Add(12 * time.Hour)}
	if got := decodeSession(t, []byte(resp.Body)); got != want {
		t.Errorf("login body = %+v, want %+v", got, want)
	}
	headers := resp.Header.Values("Set-Cookie")
	if len(headers) != 1 || !setCookieHeader.MatchString(headers[0]) {
		t.Fatalf("Set-Cookie = %q, want one matching %s", headers, setCookieHeader)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	sig := strings.Split(strings.SplitN(strings.TrimPrefix(headers[0], auth.CookieName+"="), ";", 2)[0], ".")[1]
	if raw, err := base64.RawURLEncoding.DecodeString(sig); err != nil || len(raw) != 32 {
		t.Errorf("signature = %d bytes, err %v; want 32 bytes of HMAC-SHA256", len(raw), err)
	}

	// The jar now holds the cookie, so the same client is signed in.
	who := roundTrip(t, client, http.MethodGet, srv.URL+"/v1/session", "")
	if who.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/session status = %d, want 200: %s", who.StatusCode, who.Body)
	}
	if got := decodeSession(t, []byte(who.Body)); got != want {
		t.Errorf("GET /v1/session body = %+v, want %+v", got, want)
	}
	if got := roundTrip(t, client, http.MethodGet, srv.URL+"/protected", ""); got.StatusCode != http.StatusOK {
		t.Errorf("protected route status = %d, want 200", got.StatusCode)
	}
}

func TestLogin_SecureFlagFollowsTheOption(t *testing.T) {
	for _, secure := range []bool{false, true} {
		f := newFixture(t, func(o *auth.Options) { o.Secure = secure })

		c := sessionCookie(t, f.login(username, password))

		if c.Secure != secure {
			t.Errorf("Secure option %v: cookie Secure = %v", secure, c.Secure)
		}
	}
}

func TestLogin_TTLSetsTheCookieLifetimeAndTheReportedExpiry(t *testing.T) {
	f := newFixture(t, func(o *auth.Options) { o.TTL = 90 * time.Minute })

	rec := f.login(username, password)

	if c := sessionCookie(t, rec); c.MaxAge != 5400 {
		t.Errorf("Max-Age = %d, want 5400", c.MaxAge)
	}
	if got := decodeSession(t, rec.Body.Bytes()).ExpiresAt; !got.Equal(epoch.Add(90 * time.Minute)) {
		t.Errorf("expires_at = %v, want %v", got, epoch.Add(90*time.Minute))
	}
}

func TestSession_WithoutACookieIsUnauthenticated(t *testing.T) {
	f := newFixture(t)

	rec := f.do(http.MethodGet, "/v1/session")

	problemOf(t, rec, http.StatusUnauthorized, "unauthenticated")
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
}

func TestLogin_BadCredentialsAllAnswerTheSame(t *testing.T) {
	f := newFixture(t)
	attempts := []struct{ name, user, pass string }{
		{"wrong user", "mallory", password},
		{"wrong password", username, "not-the-password"},
		{"both wrong", "mallory", "not-the-password"},
		{"empty", "", ""},
		{"password is a prefix", username, password[:len(password)-1]},
		{"password has a suffix", username, password + "x"},
	}

	var first string
	for i, a := range attempts {
		t.Run(a.name, func(t *testing.T) {
			rec := f.login(a.user, a.pass, withRemote(distinctRemote(i)))

			problemOf(t, rec, http.StatusUnauthorized, "invalid_credentials")
			if hasSessionCookie(rec) {
				t.Error("a failed login must not set the cookie")
			}
			if first == "" {
				first = rec.Body.String()
			}
			if got := rec.Body.String(); got != first {
				t.Errorf("body differs between failures:\n%s\n%s", first, got)
			}
			if strings.Contains(rec.Body.String(), a.pass) && a.pass != "" {
				t.Errorf("the answer echoes the attempted password: %s", rec.Body)
			}
		})
	}
}

func TestLogin_AMalformedRequestIsRefusedWithoutCountingAsAGuess(t *testing.T) {
	f := newFixture(t, func(o *auth.Options) { o.FailLimit = 2 })
	cases := []struct {
		name   string
		opts   []func(*http.Request)
		status int
	}{
		{"not JSON", []func(*http.Request){withJSONBody(`{"username":`)}, http.StatusBadRequest},
		{"empty body", []func(*http.Request){withJSONBody(``)}, http.StatusBadRequest},
		{"unknown field", []func(*http.Request){withJSONBody(`{"username":"a","password":"b","admin":true}`)}, http.StatusBadRequest},
		{"wrong content type", []func(*http.Request){withJSONBody(credentials(username, password)), withHeader("Content-Type", "text/plain")}, http.StatusUnsupportedMediaType},
		{"oversized", []func(*http.Request){withJSONBody(`{"username":"` + strings.Repeat("a", 64<<10) + `"}`)}, http.StatusRequestEntityTooLarge},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := f.do(http.MethodPost, "/v1/session", c.opts...)

			problemOf(t, rec, c.status, "invalid_request")
			if hasSessionCookie(rec) {
				t.Error("a refused request must not set the cookie")
			}
		})
	}

	// None of the above evaluated a credential, so the budget is untouched.
	if rec := f.login(username, "wrong"); rec.Code != http.StatusUnauthorized {
		t.Errorf("first wrong password: status = %d, want 401 (the malformed requests must not count)", rec.Code)
	}
	if rec := f.login(username, password); rec.Code != http.StatusOK {
		t.Errorf("right password: status = %d, want 200", rec.Code)
	}
}

func TestLogout_ClearsTheCookie(t *testing.T) {
	f := newFixture(t)
	srv := httptest.NewServer(f.mux)
	t.Cleanup(srv.Close)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	roundTrip(t, client, http.MethodPost, srv.URL+"/v1/session", credentials(username, password))

	resp := roundTrip(t, client, http.MethodDelete, srv.URL+"/v1/session", "")

	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("logout status = %d, want 204: %s", resp.StatusCode, resp.Body)
	}
	cleared := cookieNamed(resp.Cookies(), auth.CookieName)
	if cleared == nil {
		t.Fatalf("logout sent no %s cookie (Set-Cookie: %q)", auth.CookieName, resp.Header.Values("Set-Cookie"))
	}
	if cleared.MaxAge >= 0 || cleared.Value != "" {
		t.Errorf("cleared cookie: Max-Age = %d, value = %q; want a negative Max-Age and no value", cleared.MaxAge, cleared.Value)
	}
	if !cleared.HttpOnly || cleared.SameSite != http.SameSiteStrictMode || cleared.Path != "/" {
		t.Errorf("cleared cookie must carry the same attributes as the original: %+v", cleared)
	}
	if got := roundTrip(t, client, http.MethodGet, srv.URL+"/v1/session", ""); got.StatusCode != http.StatusUnauthorized {
		t.Errorf("after logout GET /v1/session = %d, want 401 (the jar must have dropped the cookie)", got.StatusCode)
	}
}

// Sessions are stateless (D-017: no user store), so logout only asks the
// browser to forget the cookie. This test records that known limit.
func TestLogout_IsStatelessSoACopiedCookieStaysValidUntilItExpires(t *testing.T) {
	f := newFixture(t)
	value := f.signIn()

	if rec := f.do(http.MethodDelete, "/v1/session", withCookie(value)); rec.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d, want 204", rec.Code)
	}

	if rec := f.do(http.MethodGet, "/v1/session", withCookie(value)); rec.Code != http.StatusOK {
		t.Errorf("a copy of the cookie after logout: status = %d, want 200 until it expires", rec.Code)
	}
	f.clock.Advance(12 * time.Hour)
	if rec := f.do(http.MethodGet, "/v1/session", withCookie(value)); rec.Code != http.StatusUnauthorized {
		t.Errorf("the copy at its expiry: status = %d, want 401", rec.Code)
	}
}

func TestLogout_WorksWithoutASession(t *testing.T) {
	f := newFixture(t)

	rec := f.do(http.MethodDelete, "/v1/session")

	if rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204 (logging out twice is not an error)", rec.Code)
	}
}

// reply is a response with its body read.
type reply struct {
	*http.Response
	Body string
}

func roundTrip(t *testing.T, c *http.Client, method, url, body string) reply {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return reply{Response: resp, Body: string(b)}
}

func cookieNamed(cookies []*http.Cookie, name string) *http.Cookie {
	for _, c := range cookies {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// distinctRemote gives each attempt its own client address, so a test about
// the credentials is not also a test of the throttle.
func distinctRemote(i int) string {
	return "198.51.100." + string(rune('0'+i)) + ":4000"
}
