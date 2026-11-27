package signing_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/signing"
)

var (
	epoch  = time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	secret = []byte("whsec_test_secret")
	body   = []byte(`{"event_id":"e1","state":"delivered"}`)
)

const tolerance = 5 * time.Minute

func newVerifier(now time.Time, secrets ...[]byte) signing.Verifier {
	return signing.Verifier{
		Secrets:   secrets,
		Tolerance: tolerance,
		Clock:     clock.NewFake(now),
	}
}

// independentMAC recomputes the signature with crypto/hmac directly, so the
// tests do not depend on the code under test to build their expectations.
func independentMAC(key []byte, unix int64, payload []byte) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(strconv.FormatInt(unix, 10) + "."))
	m.Write(payload)
	return hex.EncodeToString(m.Sum(nil))
}

func TestHeaderName(t *testing.T) {
	if signing.Header != "X-Signature" {
		t.Fatalf("Header = %q, want X-Signature", signing.Header)
	}
}

func TestSignGoldenVector(t *testing.T) {
	// The hex literal was produced with `openssl dgst -sha256 -hmac` over
	// "1700000000." + body, so it pins the wire format independently of Go.
	const wantHex = "aecbc681fe3d2604c08ff8e880a0988d997a12367fcf9545e6a3b90c1dfc04b7"
	ts := time.Unix(1700000000, 0)
	got := signing.Sign([]byte("whsec_test_secret"), ts, []byte(`{"a":1}`))
	want := "t=1700000000,v1=" + wantHex
	if got != want {
		t.Fatalf("Sign() = %q, want %q", got, want)
	}
	if indep := "t=1700000000,v1=" + independentMAC([]byte("whsec_test_secret"), 1700000000, []byte(`{"a":1}`)); got != indep {
		t.Fatalf("Sign() = %q, independent computation = %q", got, indep)
	}
}

func TestSignIgnoresSubSecondPrecision(t *testing.T) {
	a := signing.Sign(secret, time.Unix(1700000000, 0), body)
	b := signing.Sign(secret, time.Unix(1700000000, 999_000_000), body)
	if a != b {
		t.Fatalf("sub-second part leaked into the signature: %q vs %q", a, b)
	}
}

func TestVerifyRoundTrip(t *testing.T) {
	header := signing.Sign(secret, epoch, body)
	if err := newVerifier(epoch, secret).Verify(header, body); err != nil {
		t.Fatalf("Verify() = %v, want nil", err)
	}
}

func TestVerifyEmptyBody(t *testing.T) {
	header := signing.Sign(secret, epoch, nil)
	if err := newVerifier(epoch, secret).Verify(header, []byte{}); err != nil {
		t.Fatalf("Verify() with empty body = %v, want nil", err)
	}
}

func TestVerifyBodyChangedByOneByte(t *testing.T) {
	header := signing.Sign(secret, epoch, body)
	tampered := append([]byte(nil), body...)
	tampered[len(tampered)-2] ^= 0x01
	err := newVerifier(epoch, secret).Verify(header, tampered)
	if !errors.Is(err, signing.ErrMismatch) {
		t.Fatalf("Verify() = %v, want ErrMismatch", err)
	}
}

func TestVerifyWrongSecret(t *testing.T) {
	header := signing.Sign([]byte("other"), epoch, body)
	err := newVerifier(epoch, secret).Verify(header, body)
	if !errors.Is(err, signing.ErrMismatch) {
		t.Fatalf("Verify() = %v, want ErrMismatch", err)
	}
}

func TestVerifyTamperedTimestampIsMismatch(t *testing.T) {
	// The timestamp is part of the signed payload; moving it within the
	// tolerance window must not let a replayed signature through.
	header := signing.Sign(secret, epoch, body)
	forged := strings.Replace(header, "t="+strconv.FormatInt(epoch.Unix(), 10), "t="+strconv.FormatInt(epoch.Unix()+1, 10), 1)
	err := newVerifier(epoch, secret).Verify(forged, body)
	if !errors.Is(err, signing.ErrMismatch) {
		t.Fatalf("Verify() = %v, want ErrMismatch", err)
	}
}

func TestVerifyTolerance(t *testing.T) {
	tests := []struct {
		name   string
		offset time.Duration // signed timestamp relative to the verifier's now
		want   error
	}{
		{"exactly at past edge", -tolerance, nil},
		{"exactly at future edge", tolerance, nil},
		{"one second too old", -tolerance - time.Second, signing.ErrStale},
		{"one second too far ahead", tolerance + time.Second, signing.ErrStale},
		{"far in the past", -24 * time.Hour, signing.ErrStale},
		{"far in the future", 24 * time.Hour, signing.ErrStale},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			header := signing.Sign(secret, epoch.Add(tc.offset), body)
			err := newVerifier(epoch, secret).Verify(header, body)
			if tc.want == nil {
				if err != nil {
					t.Fatalf("Verify() = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("Verify() = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestVerifyFollowsInjectedClock(t *testing.T) {
	fake := clock.NewFake(epoch)
	v := signing.Verifier{Secrets: [][]byte{secret}, Tolerance: tolerance, Clock: fake}
	header := signing.Sign(secret, epoch, body)

	if err := v.Verify(header, body); err != nil {
		t.Fatalf("fresh: Verify() = %v, want nil", err)
	}
	fake.Advance(tolerance + time.Second)
	if err := v.Verify(header, body); !errors.Is(err, signing.ErrStale) {
		t.Fatalf("after advancing the clock: Verify() = %v, want ErrStale", err)
	}
}

func TestVerifyNilClockUsesWallClock(t *testing.T) {
	v := signing.Verifier{Secrets: [][]byte{secret}, Tolerance: tolerance}
	if err := v.Verify(signing.Sign(secret, time.Now(), body), body); err != nil {
		t.Fatalf("Verify() with nil Clock = %v, want nil", err)
	}
	if err := v.Verify(signing.Sign(secret, time.Now().Add(-time.Hour), body), body); !errors.Is(err, signing.ErrStale) {
		t.Fatalf("Verify() with nil Clock and old header = %v, want ErrStale", err)
	}
}

func TestVerifyMissingHeader(t *testing.T) {
	for _, h := range []string{"", "   ", "\t"} {
		err := newVerifier(epoch, secret).Verify(h, body)
		if !errors.Is(err, signing.ErrMissing) {
			t.Fatalf("Verify(%q) = %v, want ErrMissing", h, err)
		}
	}
}

func TestVerifyMalformedHeader(t *testing.T) {
	good := independentMAC(secret, epoch.Unix(), body)
	ts := strconv.FormatInt(epoch.Unix(), 10)
	tests := map[string]string{
		"garbage":                "not a signature",
		"just commas":            ",,,",
		"missing t":              "v1=" + good,
		"missing v1":             "t=" + ts,
		"non-numeric t":          "t=yesterday,v1=" + good,
		"empty t":                "t=,v1=" + good,
		"duplicate t":            "t=" + ts + ",t=" + ts + ",v1=" + good,
		"non-hex v1":             "t=" + ts + ",v1=" + strings.Repeat("zz", 32),
		"odd-length hex v1":      "t=" + ts + ",v1=abc",
		"empty v1":               "t=" + ts + ",v1=",
		"one bad among good v1s": "t=" + ts + ",v1=" + good + ",v1=nothex",
		"pair without equals":    "t=" + ts + ",v1" + good,
	}
	for name, header := range tests {
		t.Run(name, func(t *testing.T) {
			err := newVerifier(epoch, secret).Verify(header, body)
			if !errors.Is(err, signing.ErrMalformed) {
				t.Fatalf("Verify(%q) = %v, want ErrMalformed", header, err)
			}
		})
	}
}

func TestVerifyShortButValidHexIsMismatch(t *testing.T) {
	header := fmt.Sprintf("t=%d,v1=abcd", epoch.Unix())
	err := newVerifier(epoch, secret).Verify(header, body)
	if !errors.Is(err, signing.ErrMismatch) {
		t.Fatalf("Verify() = %v, want ErrMismatch", err)
	}
}

func TestVerifyIgnoresUnknownKeysAndSpaces(t *testing.T) {
	good := independentMAC(secret, epoch.Unix(), body)
	header := fmt.Sprintf("v0=whatever, t=%d , kid=2026-11 , v1=%s, extra=", epoch.Unix(), good)
	if err := newVerifier(epoch, secret).Verify(header, body); err != nil {
		t.Fatalf("Verify() = %v, want nil", err)
	}
}

func TestVerifyRotation(t *testing.T) {
	oldSecret := []byte("old-secret")
	newSecret := []byte("new-secret")
	unix := epoch.Unix()
	oldMAC := independentMAC(oldSecret, unix, body)
	newMAC := independentMAC(newSecret, unix, body)

	tests := []struct {
		name    string
		secrets [][]byte
		header  string
		want    error
	}{
		{
			name:    "sender signs with both, verifier knows only the new one",
			secrets: [][]byte{newSecret},
			header:  fmt.Sprintf("t=%d,v1=%s,v1=%s", unix, oldMAC, newMAC),
		},
		{
			name:    "header carries only the second secret's signature",
			secrets: [][]byte{oldSecret, newSecret},
			header:  fmt.Sprintf("t=%d,v1=%s", unix, newMAC),
		},
		{
			name:    "header carries only the first secret's signature",
			secrets: [][]byte{oldSecret, newSecret},
			header:  fmt.Sprintf("t=%d,v1=%s", unix, oldMAC),
		},
		{
			name:    "no known secret matches any v1",
			secrets: [][]byte{[]byte("third")},
			header:  fmt.Sprintf("t=%d,v1=%s,v1=%s", unix, oldMAC, newMAC),
			want:    signing.ErrMismatch,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := newVerifier(epoch, tc.secrets...).Verify(tc.header, body)
			if !errors.Is(err, tc.want) {
				t.Fatalf("Verify() = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestVerifyRejectsEmptySecrets(t *testing.T) {
	// A header signed with an empty key is trivially forgeable, so an empty
	// secret must never validate, whatever the sender did.
	forged := signing.Sign(nil, epoch, body)
	tests := []struct {
		name    string
		secrets [][]byte
		header  string
	}{
		{"no secrets configured", nil, signing.Sign(secret, epoch, body)},
		{"empty secret list", [][]byte{}, signing.Sign(secret, epoch, body)},
		{"only an empty secret, forged header", [][]byte{{}}, forged},
		{"only a nil secret, forged header", [][]byte{nil}, forged},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := newVerifier(epoch, tc.secrets...).Verify(tc.header, body)
			if !errors.Is(err, signing.ErrMismatch) {
				t.Fatalf("Verify() = %v, want ErrMismatch", err)
			}
		})
	}
}

func TestVerifySkipsEmptySecretNextToRealOne(t *testing.T) {
	// During rotation the "old" secret may be unset; that must not disable
	// verification with the real one, nor accept the empty key.
	secrets := [][]byte{{}, secret}
	v := newVerifier(epoch, secrets...)
	if err := v.Verify(signing.Sign(secret, epoch, body), body); err != nil {
		t.Fatalf("real secret: Verify() = %v, want nil", err)
	}
	if err := v.Verify(signing.Sign(nil, epoch, body), body); !errors.Is(err, signing.ErrMismatch) {
		t.Fatalf("empty-key forgery: Verify() = %v, want ErrMismatch", err)
	}
}

func TestSentinelErrorsAreDistinct(t *testing.T) {
	errs := []error{signing.ErrMissing, signing.ErrMalformed, signing.ErrStale, signing.ErrMismatch}
	for i, a := range errs {
		for j, b := range errs {
			if (i == j) != errors.Is(a, b) {
				t.Fatalf("errors.Is(%v, %v) = %v", a, b, errors.Is(a, b))
			}
		}
	}
}
