package auth_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/auth"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
)

// split returns the decoded payload and signature of a cookie value.
func split(t *testing.T, value string) (payload, sig []byte) {
	t.Helper()
	p, s, ok := strings.Cut(value, ".")
	if !ok {
		t.Fatalf("cookie %q has no dot", value)
	}
	var err error
	if payload, err = base64.RawURLEncoding.DecodeString(p); err != nil {
		t.Fatal(err)
	}
	if sig, err = base64.RawURLEncoding.DecodeString(s); err != nil {
		t.Fatal(err)
	}
	return payload, sig
}

func join(payload, sig []byte) string {
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// editPayload changes fields of the signed payload and keeps the signature,
// which is what an attacker without the secret can do. The payload is the
// JSON {"v":1,"u":<username>,"exp":<unix seconds>}.
func editPayload(t *testing.T, value string, edit func(map[string]any)) string {
	t.Helper()
	payload, sig := split(t, value)
	var m map[string]any
	if err := json.Unmarshal(payload, &m); err != nil {
		t.Fatalf("payload is not JSON: %v\n%s", err, payload)
	}
	edit(m)
	edited, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return join(edited, sig)
}

func TestCookie_TamperedOrGarbageValuesAreRefused(t *testing.T) {
	f := newFixture(t)
	good := f.signIn()
	payload, sig := split(t, good)

	flipped := append([]byte(nil), sig...)
	flipped[0] ^= 0x01
	truncated := sig[:len(sig)-1]

	cases := map[string]string{
		"flipped signature byte": join(payload, flipped),
		"truncated signature":    join(payload, truncated),
		"edited expiry": editPayload(t, good, func(m map[string]any) {
			m["exp"] = float64(epoch.Add(24 * 365 * time.Hour).Unix())
		}),
		"edited username": editPayload(t, good, func(m map[string]any) { m["u"] = "mallory" }),
		"empty":           "",
		"garbage":         "garbage",
		"only a dot":      ".",
		"no signature":    base64.RawURLEncoding.EncodeToString(payload) + ".",
		"no payload":      "." + base64.RawURLEncoding.EncodeToString(sig),
		"three parts":     good + ".AAAA",
		"not base64":      "!!!.@@@",
		"padded base64":   base64.URLEncoding.EncodeToString(payload) + "." + base64.URLEncoding.EncodeToString(sig),
		"oversized":       strings.Repeat("A", 5000) + "." + strings.Repeat("A", 5000),
		"trailing byte":   good + "A",
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			before := f.protectedCalls()

			problemOf(t, f.do(http.MethodGet, "/v1/session", withCookie(value)), http.StatusUnauthorized, "unauthenticated")
			problemOf(t, f.do(http.MethodGet, "/protected", withCookie(value)), http.StatusUnauthorized, "unauthenticated")

			if got := f.protectedCalls(); got != before {
				t.Errorf("the protected handler ran %d time(s) for a refused cookie", got-before)
			}
		})
	}

	// The untouched cookie still works, so the cases above failed for their edit.
	if rec := f.do(http.MethodGet, "/v1/session", withCookie(good)); rec.Code != http.StatusOK {
		t.Errorf("the untouched cookie: status = %d, want 200", rec.Code)
	}
}

func TestCookie_AnotherUsersValidSignatureIsStillRefused(t *testing.T) {
	f := newFixture(t)
	// Same secret, so the signature checks out; the name is not the demo user.
	foreign := issuedBy(t, secretA, "mallory")

	problemOf(t, f.do(http.MethodGet, "/protected", withCookie(foreign)), http.StatusUnauthorized, "unauthenticated")
}

func TestCookie_SecretRotation(t *testing.T) {
	// The deployment that just rotated: new secret current, old one still accepted.
	f := newFixture(t, func(o *auth.Options) {
		o.Secret = secretB
		o.SecretNext = secretA
	})

	cases := []struct {
		name  string
		value string
		want  int
	}{
		{"signed with the current secret", f.signIn(), http.StatusOK},
		{"signed with the rotation secret", issuedBy(t, secretA, username), http.StatusOK},
		{"signed with an unknown secret", issuedBy(t, secretC, username), http.StatusUnauthorized},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := f.do(http.MethodGet, "/v1/session", withCookie(c.value)).Code; got != c.want {
				t.Errorf("status = %d, want %d", got, c.want)
			}
		})
	}
}

func TestCookie_IsAlwaysSignedWithTheCurrentSecret(t *testing.T) {
	rotating := newFixture(t, func(o *auth.Options) {
		o.Secret = secretB
		o.SecretNext = secretA
	})
	onlyOld := newFixture(t) // secretA alone
	onlyNew := newFixture(t, func(o *auth.Options) { o.Secret = secretB })
	value := rotating.signIn()

	if got := onlyNew.do(http.MethodGet, "/v1/session", withCookie(value)).Code; got != http.StatusOK {
		t.Errorf("a deployment with only the current secret: status = %d, want 200", got)
	}
	if got := onlyOld.do(http.MethodGet, "/v1/session", withCookie(value)).Code; got != http.StatusUnauthorized {
		t.Errorf("a deployment with only the old secret: status = %d, want 401 (the cookie must not be signed with the rotation secret)", got)
	}
}

func TestCookie_AnEmptyRotationSecretAcceptsNothingExtra(t *testing.T) {
	f := newFixture(t, func(o *auth.Options) { o.SecretNext = config.Secret("") })
	// A cookie MACed with the empty key is trivially forgeable by anyone, so
	// an unset SecretNext must never become an accepted key.
	payload := fmt.Appendf(nil, `{"v":1,"u":%q,"exp":%d}`, username, epoch.Add(time.Hour).Unix())
	mac := hmac.New(sha256.New, nil)
	mac.Write(payload)
	forged := join(payload, mac.Sum(nil))

	problemOf(t, f.do(http.MethodGet, "/v1/session", withCookie(forged)), http.StatusUnauthorized, "unauthenticated")
}

func TestCookie_ExpiresAfterTheTTL(t *testing.T) {
	f := newFixture(t, func(o *auth.Options) { o.TTL = time.Hour })
	value := f.signIn()

	f.clock.Advance(time.Hour - time.Second)
	if got := f.do(http.MethodGet, "/v1/session", withCookie(value)).Code; got != http.StatusOK {
		t.Errorf("one second before the expiry: status = %d, want 200", got)
	}

	f.clock.Advance(time.Second)
	rec := f.do(http.MethodGet, "/v1/session", withCookie(value))
	problemOf(t, rec, http.StatusUnauthorized, "unauthenticated")
	problemOf(t, f.do(http.MethodGet, "/protected", withCookie(value)), http.StatusUnauthorized, "unauthenticated")

	if got := f.protectedCalls(); got != 0 {
		t.Errorf("the protected handler ran %d time(s) for an expired cookie", got)
	}
	f.clock.Advance(24 * time.Hour)
	if got := f.do(http.MethodGet, "/v1/session", withCookie(value)).Code; got != http.StatusUnauthorized {
		t.Errorf("long after the expiry: status = %d, want 401", got)
	}
}

func TestCookie_AFreshLoginAfterExpiryWorks(t *testing.T) {
	f := newFixture(t, func(o *auth.Options) { o.TTL = time.Minute })
	old := f.signIn()
	f.clock.Advance(2 * time.Minute)

	fresh := f.signIn()

	if got := f.do(http.MethodGet, "/v1/session", withCookie(fresh)).Code; got != http.StatusOK {
		t.Errorf("the new cookie: status = %d, want 200", got)
	}
	if got := f.do(http.MethodGet, "/v1/session", withCookie(old)).Code; got != http.StatusUnauthorized {
		t.Errorf("the old cookie: status = %d, want 401", got)
	}
}
