package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
)

const (
	// tokenVersion lets a later change of the payload retire old cookies
	// without guessing at their shape.
	tokenVersion = 1

	// maxTokenLen bounds what is decoded and hashed for a cookie anyone can
	// send. A real token is about 100 bytes.
	maxTokenLen = 1024
)

// claims is the signed payload of a session cookie. Short keys because the
// cookie travels with every request.
type claims struct {
	V    int    `json:"v"`
	User string `json:"u"`
	Exp  int64  `json:"exp"` // Unix seconds
}

// b64 is strict so that every token has exactly one valid spelling: the
// default decoder accepts non-zero padding bits, which would give one MAC
// several accepted cookie values.
var b64 = base64.RawURLEncoding.Strict()

var errInvalidToken = errors.New("auth: invalid session token")

// sealToken returns base64url(payload) "." base64url(HMAC-SHA256(key, payload)).
func sealToken(key []byte, c claims) string {
	// A struct of an int, a string and an int64 always marshals.
	payload, _ := json.Marshal(c)
	return b64.EncodeToString(payload) + "." + b64.EncodeToString(mac(key, payload))
}

// openToken returns the claims of value if its signature matches any of keys
// and its version is ours. It does not look at the expiry or the user: those
// depend on the clock and the configuration, which the caller holds.
func openToken(keys [][]byte, value string) (claims, error) {
	if len(value) > maxTokenLen {
		return claims{}, errInvalidToken
	}
	p, s, ok := strings.Cut(value, ".")
	if !ok || strings.Contains(s, ".") {
		return claims{}, errInvalidToken
	}
	payload, err := b64.DecodeString(p)
	if err != nil {
		return claims{}, errInvalidToken
	}
	sig, err := b64.DecodeString(s)
	if err != nil {
		return claims{}, errInvalidToken
	}

	// The signature is checked before the payload is parsed, so an attacker
	// cannot make us run the JSON decoder on bytes of their choosing.
	matched := 0
	for _, key := range keys {
		// An empty key would make the MAC computable by anyone.
		if len(key) == 0 {
			continue
		}
		// Every key is tried, with no early exit, so the time taken does not
		// say which one (current or rotation) a cookie was signed with.
		matched |= subtle.ConstantTimeCompare(mac(key, payload), sig)
	}
	if matched != 1 {
		return claims{}, errInvalidToken
	}

	var c claims
	if err := json.Unmarshal(payload, &c); err != nil || c.V != tokenVersion {
		return claims{}, errInvalidToken
	}
	return c, nil
}

func mac(key, payload []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write(payload)
	return h.Sum(nil)
}
