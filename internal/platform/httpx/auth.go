package httpx

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/arda-canli/campaign-composer/internal/platform/config"
)

// BearerAuth requires an "Authorization: Bearer <token>" header matching one
// of tokens. Several tokens are accepted so a credential can be rotated
// without downtime. Empty tokens are ignored, and when none is left every
// request is rejected: a missing secret must fail closed, never open.
func BearerAuth(tokens ...config.Secret) Middleware {
	var digests [][sha256.Size]byte
	for _, t := range tokens {
		if t.Value() != "" {
			digests = append(digests, sha256.Sum256([]byte(t.Value())))
		}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, ok := bearerToken(r.Header.Get("Authorization"))
			if !ok || !matchesAny(digests, token) {
				w.Header().Set("WWW-Authenticate", "Bearer")
				WriteProblem(w, r, Problem{
					Status: http.StatusUnauthorized,
					Title:  http.StatusText(http.StatusUnauthorized),
					Detail: "missing or invalid bearer token",
					Code:   "unauthorized",
				})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func bearerToken(header string) (string, bool) {
	const prefix = "Bearer "
	if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return "", false
	}
	return header[len(prefix):], true
}

// matchesAny compares SHA-256 digests in constant time, and always visits
// every configured digest. Hashing first makes the comparison length-blind,
// so neither a token's length nor how much of it matched leaks through timing.
func matchesAny(digests [][sha256.Size]byte, token string) bool {
	sum := sha256.Sum256([]byte(token))
	match := 0
	for _, d := range digests {
		match |= subtle.ConstantTimeCompare(sum[:], d[:])
	}
	return match == 1
}
