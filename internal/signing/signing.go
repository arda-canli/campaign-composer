// Package signing signs and verifies the HMAC-SHA256 header that
// authenticates delivery-status callbacks between our services (D-007).
//
// The header looks like Stripe's, which is a well-trodden format:
//
//	X-Signature: t=<unix seconds>,v1=<hex HMAC-SHA256(secret, "<unix>.<body>")>
//
// Binding the timestamp into the MAC lets the receiver reject replays that
// fall outside a tolerance window without keeping any state.
package signing

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/arda-canli/campaign-composer/internal/platform/clock"
)

// Header is the HTTP header that carries the signature.
const Header = "X-Signature"

// Sentinel errors returned by Verifier.Verify; test them with errors.Is.
var (
	// ErrMissing means the header was absent or blank.
	ErrMissing = errors.New("signing: signature header missing")
	// ErrMalformed means the header could not be parsed: no usable
	// timestamp, no v1 value, or a v1 value that is not hex.
	ErrMalformed = errors.New("signing: signature header malformed")
	// ErrStale means the timestamp is outside the verifier's tolerance.
	ErrStale = errors.New("signing: signature timestamp outside tolerance")
	// ErrMismatch means no known secret produced any of the supplied
	// signatures (or no usable secret is configured).
	ErrMismatch = errors.New("signing: signature mismatch")
)

const (
	keyTimestamp = "t"
	keySignature = "v1"
)

// Sign returns the header value for body, signed with secret at time t.
// Sub-second precision of t is dropped: the wire format is whole seconds.
func Sign(secret []byte, t time.Time, body []byte) string {
	unix := t.Unix()
	return keyTimestamp + "=" + strconv.FormatInt(unix, 10) +
		"," + keySignature + "=" + hex.EncodeToString(mac(secret, unix, body))
}

// mac computes HMAC-SHA256(secret, "<unix>.<body>").
func mac(secret []byte, unix int64, body []byte) []byte {
	h := hmac.New(sha256.New, secret)
	h.Write([]byte(strconv.FormatInt(unix, 10)))
	h.Write([]byte{'.'})
	h.Write(body)
	return h.Sum(nil)
}

// Verifier checks signed requests. The zero value rejects everything
// (no secrets), so a forgotten configuration fails closed.
type Verifier struct {
	// Secrets holds every secret currently accepted. More than one is used
	// during rotation; a signature made with any of them passes. Empty
	// secrets are ignored: a MAC keyed with nothing is forgeable by anyone,
	// so it must never count as authentication.
	Secrets [][]byte
	// Tolerance is how far the signed timestamp may differ from Clock.Now(),
	// in either direction (the sender's clock may run ahead as well as
	// behind). A timestamp exactly Tolerance away is still accepted.
	Tolerance time.Duration
	// Clock supplies "now". A nil Clock means the system clock.
	Clock clock.Clock
}

// Verify checks header against body. It returns nil only when the timestamp
// is within Tolerance and at least one v1 value in the header matches the
// MAC of one configured secret. The error is one of ErrMissing, ErrMalformed,
// ErrStale or ErrMismatch.
//
// The signature is checked before the timestamp: a header that is not
// authentic says nothing trustworthy about when it was made, so it reports
// ErrMismatch rather than ErrStale.
func (v Verifier) Verify(header string, body []byte) error {
	if strings.TrimSpace(header) == "" {
		return ErrMissing
	}
	unix, sigs, err := parseHeader(header)
	if err != nil {
		return err
	}

	// Every secret is evaluated (no early exit) so timing does not reveal
	// which one matched. hmac.Equal compares in constant time.
	matched := false
	for _, secret := range v.Secrets {
		if len(secret) == 0 {
			continue
		}
		want := mac(secret, unix, body)
		for _, got := range sigs {
			if hmac.Equal(want, got) {
				matched = true
			}
		}
	}
	if !matched {
		return ErrMismatch
	}

	clk := v.Clock
	if clk == nil {
		clk = clock.Real{}
	}
	skew := clk.Now().Sub(time.Unix(unix, 0))
	if skew < 0 {
		skew = -skew
	}
	if skew > v.Tolerance {
		return ErrStale
	}
	return nil
}

// parseHeader extracts the timestamp and the decoded v1 values. Unknown keys
// are ignored so the format can grow (new schemes, key IDs) without breaking
// older receivers.
func parseHeader(header string) (unix int64, sigs [][]byte, err error) {
	haveT := false
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key, val, ok := strings.Cut(part, "=")
		if !ok {
			return 0, nil, ErrMalformed
		}
		switch strings.TrimSpace(key) {
		case keyTimestamp:
			// Two timestamps would make "which one was signed?" ambiguous.
			if haveT {
				return 0, nil, ErrMalformed
			}
			unix, err = strconv.ParseInt(strings.TrimSpace(val), 10, 64)
			if err != nil {
				return 0, nil, ErrMalformed
			}
			haveT = true
		case keySignature:
			sig, err := hex.DecodeString(strings.TrimSpace(val))
			if err != nil || len(sig) == 0 {
				return 0, nil, ErrMalformed
			}
			sigs = append(sigs, sig)
		}
	}
	if !haveT || len(sigs) == 0 {
		return 0, nil, ErrMalformed
	}
	return unix, sigs, nil
}
