package auth_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/auth"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
)

// A whole second, so Unix-second expiries compare exactly with the clock.
var epoch = time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)

const (
	username    = "elif"
	password    = "demo-password-1"
	displayName = "Elif K."

	// Distinct, each over the 32-byte minimum.
	secretA = "secret-a-0123456789-0123456789-aaaa"
	secretB = "secret-b-0123456789-0123456789-bbbb"
	secretC = "secret-c-0123456789-0123456789-cccc"
)

// syncBuffer lets the server goroutines of a real httptest.Server write logs
// while the test reads them.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type fixture struct {
	t     *testing.T
	auth  *auth.Auth
	mux   *http.ServeMux
	clock *clock.Fake
	reg   *prometheus.Registry
	logs  *syncBuffer

	mu    sync.Mutex
	calls int
	seen  []auth.User
}

func baseOptions() auth.Options {
	return auth.Options{Username: username, Password: password, DisplayName: displayName, Secret: secretA}
}

// newFixture mounts the session routes and one protected route (/protected,
// every method) on a mux. mods change the options before New.
func newFixture(t *testing.T, mods ...func(*auth.Options)) *fixture {
	t.Helper()
	f := &fixture{t: t, mux: http.NewServeMux(), clock: clock.NewFake(epoch), reg: prometheus.NewRegistry(), logs: &syncBuffer{}}
	o := baseOptions()
	o.Clock = f.clock
	o.Log = slog.New(slog.NewJSONHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	o.Registerer = f.reg
	for _, m := range mods {
		m(&o)
	}
	a, err := auth.New(o)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	f.auth = a
	a.Routes(f.mux)
	f.mux.Handle("/protected", a.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := auth.UserFrom(r.Context())
		f.mu.Lock()
		f.calls++
		if ok {
			f.seen = append(f.seen, u)
		}
		f.mu.Unlock()
		_, _ = io.WriteString(w, "ok")
	})))
	return f
}

func (f *fixture) protectedCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fixture) protectedUsers() []auth.User {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]auth.User(nil), f.seen...)
}

// do serves one request through the mux without a network.
func (f *fixture) do(method, path string, opts ...func(*http.Request)) *httptest.ResponseRecorder {
	f.t.Helper()
	r := httptest.NewRequestWithContext(f.t.Context(), method, path, nil)
	for _, o := range opts {
		o(r)
	}
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, r)
	return rec
}

func withCookie(value string) func(*http.Request) {
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: value}) }
}

func withHeader(key, value string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set(key, value) }
}

func withRemote(addr string) func(*http.Request) {
	return func(r *http.Request) { r.RemoteAddr = addr }
}

func withJSONBody(body string) func(*http.Request) {
	return func(r *http.Request) {
		r.Body = io.NopCloser(strings.NewReader(body))
		r.ContentLength = int64(len(body))
		r.Header.Set("Content-Type", "application/json")
	}
}

func credentials(user, pass string) string {
	b, err := json.Marshal(map[string]string{"username": user, "password": pass})
	if err != nil {
		panic(err)
	}
	return string(b)
}

func (f *fixture) login(user, pass string, opts ...func(*http.Request)) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.do(http.MethodPost, "/v1/session", append([]func(*http.Request){withJSONBody(credentials(user, pass))}, opts...)...)
}

// signIn logs the demo user in and returns the cookie value.
func (f *fixture) signIn() string {
	f.t.Helper()
	rec := f.login(username, password)
	if rec.Code != http.StatusOK {
		f.t.Fatalf("sign-in status = %d, want 200: %s", rec.Code, rec.Body)
	}
	return sessionCookie(f.t, rec).Value
}

func sessionCookie(t testing.TB, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.CookieName {
			return c
		}
	}
	t.Fatalf("no %s cookie in the response (Set-Cookie: %q)", auth.CookieName, rec.Header().Values("Set-Cookie"))
	return nil
}

func hasSessionCookie(rec *httptest.ResponseRecorder) bool {
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.CookieName {
			return true
		}
	}
	return false
}

// problem is the part of a problem document the tests look at.
type problem struct {
	Status int    `json:"status"`
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

func problemOf(t testing.TB, rec *httptest.ResponseRecorder, wantStatus int, wantCode string) problem {
	t.Helper()
	if rec.Code != wantStatus {
		t.Fatalf("status = %d, want %d: %s", rec.Code, wantStatus, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("Content-Type = %q, want application/problem+json", ct)
	}
	var p problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatalf("not a problem document: %v\n%s", err, rec.Body)
	}
	if p.Code != wantCode {
		t.Errorf("problem code = %q, want %q", p.Code, wantCode)
	}
	if p.Status != wantStatus {
		t.Errorf("problem status = %d, want %d", p.Status, wantStatus)
	}
	return p
}

type sessionBody struct {
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
	ExpiresAt   time.Time `json:"expires_at"`
}

func decodeSession(t testing.TB, body []byte) sessionBody {
	t.Helper()
	var s sessionBody
	if err := json.Unmarshal(body, &s); err != nil {
		t.Fatalf("not a session body: %v\n%s", err, body)
	}
	return s
}

// metric reads one counter sample, or 0 when it does not exist.
func (f *fixture) metric(name string, labels map[string]string) float64 {
	f.t.Helper()
	families, err := f.reg.Gather()
	if err != nil {
		f.t.Fatal(err)
	}
	for _, fam := range families {
		if fam.GetName() != name {
			continue
		}
	samples:
		for _, m := range fam.GetMetric() {
			have := map[string]string{}
			for _, l := range m.GetLabel() {
				have[l.GetName()] = l.GetValue()
			}
			for k, v := range labels {
				if have[k] != v {
					continue samples
				}
			}
			return m.GetCounter().GetValue()
		}
	}
	f.t.Errorf("metric %s%v not found", name, labels)
	return 0
}

// issuedBy returns a cookie value signed by a fresh Auth with the given
// secret and username, which is how the tests get a cookie from "another
// deployment" without knowing the cookie format.
func issuedBy(t *testing.T, secret, user string) string {
	t.Helper()
	other := newFixture(t, func(o *auth.Options) {
		o.Secret = config.Secret(secret)
		o.Username = user
	})
	rec := other.login(user, password)
	if rec.Code != http.StatusOK {
		t.Fatalf("sign-in on the other deployment: status %d: %s", rec.Code, rec.Body)
	}
	return sessionCookie(t, rec).Value
}

// postLogin logs the demo user in through mux, for tests that build their own Auth.
func postLogin(t *testing.T, mux *http.ServeMux) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/session", strings.NewReader(credentials(username, password)))
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, r)
	return rec
}
