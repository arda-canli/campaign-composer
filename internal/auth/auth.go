// Package auth is the sign-in of the campaign API (D-017): one demo user
// from configuration, a signed session cookie, and a same-origin check on
// every state-changing request.
//
// This is demo authentication, not a user system. There is no user store, no
// password hashing service and no SSO, and a session cannot be revoked: the
// cookie is a stateless signed token, so DELETE /v1/session only asks the
// browser to forget it, and a copy of the cookie stays valid until it
// expires (Options.TTL).
//
// The cookie is base64url(payload) "." base64url(HMAC-SHA256(secret, payload)),
// both unpadded. The payload is the JSON {"v":1,"u":<username>,"exp":<Unix
// seconds>}. The secret rotates without signing everyone out: cookies are
// always signed with Options.Secret, and verified against it and against
// Options.SecretNext.
//
// Routes registers the three session routes. Require wraps the handlers that
// need a session; the health, metrics and callback routes stay outside it.
package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

// CookieName is the session cookie.
const CookieName = "cc_session"

// Problem codes of the answers (httpx.Problem.Code).
const (
	CodeInvalidCredentials = "invalid_credentials" //nolint:gosec // G101: an error code for the client, not a credential
	CodeUnauthenticated    = "unauthenticated"
	CodeCrossSite          = "cross_site"
	CodeTooManyAttempts    = "too_many_attempts"
)

const (
	defaultTTL       = 12 * time.Hour
	defaultFailLimit = 5

	// failWindow is how long a failed login counts against its client.
	failWindow = time.Minute

	// minSecretBytes is the length of the HMAC-SHA256 key we ask for: one
	// block of entropy, so a weak secret is a startup error, not a quiet risk.
	minSecretBytes = 32

	// maxLoginBody caps the sign-in body; a real one is under 100 bytes.
	maxLoginBody = 4 << 10
)

// User is the signed-in person.
type User struct{ Username, DisplayName string }

// Options configures New.
type Options struct {
	// Username and Password are the demo user's credentials. Required.
	Username string
	Password config.Secret
	// DisplayName is the approver shown in the UI and recorded with an
	// approval. Empty means Username.
	DisplayName string
	// Secret signs and verifies the session cookie: at least 32 bytes.
	Secret config.Secret
	// SecretNext is the secret being rotated in or out. Cookies signed with
	// it are accepted too; none is ever issued with it. Empty means none.
	SecretNext config.Secret
	// TTL is how long a session lasts, from a second up. Zero means 12 hours.
	TTL time.Duration
	// Secure sets the cookie's Secure flag: true behind HTTPS, false for the
	// plain-HTTP localhost demo.
	Secure bool
	// FailLimit is how many failed logins one client may make per minute
	// before it is answered 429. Zero means 5.
	FailLimit int
	// TrustedProxies are the reverse proxies whose X-Real-IP header names the
	// client (see clientIP). Empty trusts none.
	TrustedProxies []netip.Prefix
	// Clock supplies "now" for expiry and the failure window; nil means the
	// system clock.
	Clock clock.Clock
	// Log receives sign-in and refusal records (never a credential, a cookie
	// or a secret); nil discards.
	Log *slog.Logger
	// Registerer receives the metrics; nil leaves them unexposed.
	Registerer prometheus.Registerer
	// PrefillSignIn registers GET /v1/session/demo, which hands the demo
	// credentials to anyone who asks, so the sign-in page can fill itself in.
	// Demo only: the caller must keep it off wherever the password matters.
	PrefillSignIn bool
}

// Auth is the sign-in. It is safe for concurrent use.
type Auth struct {
	user       User
	userDigest [sha256.Size]byte
	passDigest [sha256.Size]byte
	signKey    []byte
	verifyKeys [][]byte
	ttl        time.Duration
	secure     bool
	proxies    []netip.Prefix
	clock      clock.Clock
	log        *slog.Logger
	metrics    *metrics
	throttle   *throttle
	origin     *http.CrossOriginProtection
	// prefill holds the credentials to hand out; zero unless PrefillSignIn.
	prefill *prefillView
}

// New validates o, reporting every problem at once, and returns an Auth.
func New(o Options) (*Auth, error) {
	var problems []error
	bad := func(msg string) { problems = append(problems, errors.New("auth: "+msg)) }

	if o.Username == "" {
		bad("Username is required")
	}
	if o.Password.Value() == "" {
		bad("Password is required")
	}
	if len(o.Secret.Value()) < minSecretBytes {
		bad("Secret must be at least " + strconv.Itoa(minSecretBytes) + " bytes")
	}
	if next := o.SecretNext.Value(); next != "" && len(next) < minSecretBytes {
		bad("SecretNext must be empty or at least " + strconv.Itoa(minSecretBytes) + " bytes")
	}
	ttl := o.TTL
	switch {
	case ttl == 0:
		ttl = defaultTTL
	case ttl < time.Second:
		// Expiry is in whole seconds, and Max-Age 0 would mean "no lifetime".
		bad("TTL must be at least one second (zero means " + defaultTTL.String() + ")")
	}
	failLimit := o.FailLimit
	switch {
	case failLimit == 0:
		failLimit = defaultFailLimit
	case failLimit < 0:
		bad("FailLimit must not be negative (zero means " + strconv.Itoa(defaultFailLimit) + ")")
	}
	for i, p := range o.TrustedProxies {
		// The zero Prefix would match nothing and hide a parsing slip.
		if !p.IsValid() {
			bad("TrustedProxies[" + strconv.Itoa(i) + "] is not a valid prefix")
		}
	}
	m, err := newMetrics(o.Registerer)
	if err != nil {
		problems = append(problems, fmt.Errorf("auth: %w", err))
	}
	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}

	display := o.DisplayName
	if display == "" {
		display = o.Username
	}
	clk := o.Clock
	if clk == nil {
		clk = clock.Real{}
	}
	log := o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	keys := [][]byte{[]byte(o.Secret.Value())}
	if next := o.SecretNext.Value(); next != "" {
		keys = append(keys, []byte(next))
	}
	a := &Auth{
		user:       User{Username: o.Username, DisplayName: display},
		userDigest: sha256.Sum256([]byte(o.Username)),
		passDigest: sha256.Sum256([]byte(o.Password.Value())),
		signKey:    keys[0],
		verifyKeys: keys,
		ttl:        ttl,
		secure:     o.Secure,
		proxies:    slices.Clone(o.TrustedProxies),
		clock:      clk,
		log:        log,
		metrics:    m,
		throttle:   newThrottle(failLimit, failWindow, maxTrackedClients),
		origin:     http.NewCrossOriginProtection(),
	}
	if o.PrefillSignIn {
		a.prefill = &prefillView{Username: o.Username, Password: o.Password.Value()}
	}
	return a, nil
}

// Routes registers the session routes on mux.
func (a *Auth) Routes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/session", a.login)
	mux.HandleFunc("GET /v1/session", a.whoami)
	mux.HandleFunc("DELETE /v1/session", a.logout)
	if a.prefill != nil {
		mux.HandleFunc("GET /v1/session/demo", a.demoCredentials)
	}
}

// prefillView is the body of GET /v1/session/demo.
type prefillView struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// demoCredentials answers the demo user's credentials so the sign-in page can
// fill itself in. It writes no log record: the password must not reach one.
func (a *Auth) demoCredentials(w http.ResponseWriter, _ *http.Request) {
	noStore(w)
	httpx.WriteJSON(w, http.StatusOK, a.prefill)
}

// Require answers 401 unless the request carries a valid session cookie, and
// refuses an unsafe-method request from another origin with 403 before it
// looks at the cookie. On success the User is in the request context
// (UserFrom).
func (a *Auth) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.sameOrigin(w, r) {
			return
		}
		user, _, reason := a.authenticate(r)
		if reason != "" {
			a.metrics.rejected(reason)
			a.log.DebugContext(r.Context(), "request refused", slog.String("reason", reason))
			a.unauthenticated(w, r)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, user)))
	})
}

type userKey struct{}

// UserFrom returns the user that Require put in ctx.
func UserFrom(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(userKey{}).(User)
	return u, ok
}

// sessionView is the body of a successful sign-in and of GET /v1/session.
type sessionView struct {
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
	ExpiresAt   time.Time `json:"expires_at"`
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (a *Auth) login(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	if !a.sameOrigin(w, r) {
		return
	}
	ctx := r.Context()

	// Decoded before the throttle: a body that is not credentials is not a
	// guess, and must not spend the client's budget.
	var req loginRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxLoginBody)
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteDecodeError(w, r, err)
		return
	}

	// The attempt is counted before the password is compared and given back
	// on success. Counting after the comparison would let a burst of parallel
	// guesses all pass the check before any of them was recorded.
	now := a.clock.Now()
	client := a.clientIP(r)
	if retry, ok := a.throttle.reserve(client, now); !ok {
		a.metrics.login(loginThrottled)
		a.log.InfoContext(ctx, "login refused", slog.String("reason", "throttled"))
		w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds(retry)))
		httpx.WriteProblem(w, r, httpx.Problem{Status: http.StatusTooManyRequests, Code: CodeTooManyAttempts,
			Detail: "too many failed sign-in attempts; try again later"})
		return
	}

	if !a.credentialsMatch(req.Username, req.Password) {
		a.metrics.login(loginInvalid)
		a.log.InfoContext(ctx, "login failed", slog.String("reason", "bad_credentials"))
		// One answer whichever field was wrong, so the response does not say
		// whether the username exists.
		httpx.WriteProblem(w, r, httpx.Problem{Status: http.StatusUnauthorized, Code: CodeInvalidCredentials,
			Detail: "the username or password is incorrect"})
		return
	}
	a.throttle.release(client, now)

	expires := time.Unix(now.Add(a.ttl).Unix(), 0).UTC()
	http.SetCookie(w, a.cookie(sealToken(a.signKey, claims{V: tokenVersion, User: a.user.Username, Exp: expires.Unix()}), int(a.ttl/time.Second)))
	a.metrics.login(loginOK)
	a.log.InfoContext(ctx, "login ok", slog.String("username", a.user.Username))
	httpx.WriteJSON(w, http.StatusOK, a.view(expires))
}

func (a *Auth) whoami(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	// This is the page's "am I signed in?" probe: a 401 is its normal answer
	// for a visitor, so it is not counted as a rejection.
	if _, expires, reason := a.authenticate(r); reason != "" {
		a.unauthenticated(w, r)
	} else {
		httpx.WriteJSON(w, http.StatusOK, a.view(expires))
	}
}

func (a *Auth) logout(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	if !a.sameOrigin(w, r) {
		return
	}
	// Max-Age below zero makes the browser drop the cookie. The token itself
	// is not revoked (see the package comment).
	http.SetCookie(w, a.cookie("", -1))
	w.WriteHeader(http.StatusNoContent)
}

// authenticate returns the user of the request's session cookie and when it
// expires, or a reject* reason.
func (a *Auth) authenticate(r *http.Request) (User, time.Time, string) {
	c, err := r.Cookie(CookieName)
	if err != nil || c.Value == "" {
		return User{}, time.Time{}, rejectMissing
	}
	cl, err := openToken(a.verifyKeys, c.Value)
	if err != nil {
		return User{}, time.Time{}, rejectInvalid
	}
	// A valid signature for someone else (a secret shared with another
	// deployment, say) is not a session of this one.
	if given := sha256.Sum256([]byte(cl.User)); subtle.ConstantTimeCompare(given[:], a.userDigest[:]) != 1 {
		return User{}, time.Time{}, rejectInvalid
	}
	expires := time.Unix(cl.Exp, 0).UTC()
	if !a.clock.Now().Before(expires) {
		return User{}, time.Time{}, rejectExpired
	}
	return a.user, expires, ""
}

// credentialsMatch compares both fields every time, on SHA-256 digests, so the
// time taken depends neither on the lengths nor on where the first difference
// is, and a wrong username costs the same as a wrong password.
func (a *Auth) credentialsMatch(username, password string) bool {
	u := sha256.Sum256([]byte(username))
	p := sha256.Sum256([]byte(password))
	return subtle.ConstantTimeCompare(u[:], a.userDigest[:])&subtle.ConstantTimeCompare(p[:], a.passDigest[:]) == 1
}

// cookie builds the session cookie with the attributes every session cookie
// carries: HttpOnly (no script can read it) and SameSite=Strict (a cross-site
// request does not send it).
func (a *Auth) cookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{ //nolint:gosec // G124: Secure follows Options.Secure, which the plain-HTTP localhost demo must set to false
		Name: CookieName, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteStrictMode,
	}
}

func (a *Auth) view(expires time.Time) sessionView {
	return sessionView{Username: a.user.Username, DisplayName: a.user.DisplayName, ExpiresAt: expires}
}

func (a *Auth) unauthenticated(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	httpx.WriteProblem(w, r, httpx.Problem{Status: http.StatusUnauthorized, Code: CodeUnauthenticated,
		Detail: "sign in to continue"})
}

// sameOrigin refuses, with 403, an unsafe-method request that a browser says
// came from another site. It is defence in depth on top of SameSite=Strict.
//
// The check is the standard library's: a Sec-Fetch-Site other than
// same-origin or none is refused; without that header, an Origin whose host
// differs from the request's Host is refused; with neither (curl, tests) the
// request is allowed. A browser sets Sec-Fetch-Site itself and a page cannot
// forge it, so it wins over Origin, which matters behind a proxy that
// rewrites Host.
func (a *Auth) sameOrigin(w http.ResponseWriter, r *http.Request) bool {
	if err := a.origin.Check(r); err != nil {
		a.metrics.rejected(rejectCrossSite)
		a.log.InfoContext(r.Context(), "cross-site request refused", slog.String("reason", rejectCrossSite))
		noStore(w)
		httpx.WriteProblem(w, r, httpx.Problem{Status: http.StatusForbidden, Code: CodeCrossSite,
			Detail: "state-changing requests must come from this site"})
		return false
	}
	return true
}

func noStore(w http.ResponseWriter) { w.Header().Set("Cache-Control", "no-store") }

// clientIP is the address the login throttle counts a request against: the
// host of the connection's peer, except when that peer is one of the trusted
// proxies and names the client in a single, valid X-Real-IP header.
//
// Behind nginx every browser reaches us from nginx's address, so keying on the
// peer would give all of them one shared budget. Only a configured proxy is
// believed, because anyone else could write the header and pick a fresh
// address for every guess. X-Forwarded-For is never used: it is a list the
// client may prepend to, and "which entry is ours" depends on how many
// proxies there are.
func (a *Auth) clientIP(r *http.Request) string {
	peer := canonicalHost(r.RemoteAddr)
	if !peer.valid || !slices.ContainsFunc(a.proxies, func(p netip.Prefix) bool { return p.Contains(peer.addr) }) {
		return peer.text
	}
	// A header sent twice is ambiguous: neither value can be told from a
	// forgery, so the proxy's own address stands.
	values := r.Header.Values("X-Real-IP")
	if len(values) != 1 {
		return peer.text
	}
	claimed, err := netip.ParseAddr(strings.TrimSpace(values[0]))
	if err != nil {
		return peer.text
	}
	return canonical(claimed)
}

// host is a peer address in its one canonical spelling.
type host struct {
	addr  netip.Addr
	valid bool
	text  string
}

// canonicalHost reads the host out of a "host:port" RemoteAddr.
func canonicalHost(remoteAddr string) host {
	h, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		h = remoteAddr
	}
	addr, err := netip.ParseAddr(h)
	if err != nil {
		return host{text: h}
	}
	return host{addr: addr.Unmap().WithZone(""), valid: true, text: canonical(addr)}
}

// canonical is one spelling per client, so "::ffff:192.0.2.1" and "192.0.2.1"
// are one client.
func canonical(addr netip.Addr) string { return addr.Unmap().WithZone("").String() }

// retryAfterSeconds rounds up to whole seconds, and is never 0: "retry after
// 0" would invite an immediate retry that is refused again.
func retryAfterSeconds(d time.Duration) int {
	return max(1, int((d+time.Second-1)/time.Second))
}
