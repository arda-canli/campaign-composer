package providerclient

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// defaultRetryAfter applies when a 429 carries no usable Retry-After:
	// long enough to back off, short enough not to stall a channel.
	defaultRetryAfter = time.Second
	// maxRetryAfter caps what a provider can ask for. The worker pauses the
	// whole channel for this long, so an absurd value (or a hostile one)
	// must not be able to park sending for hours.
	maxRetryAfter = time.Minute
)

// parseRetryAfter reads a Retry-After value, which is either a number of
// seconds or an HTTP date (RFC 9110 section 10.2.3). A missing or malformed
// value yields defaultRetryAfter; anything larger than maxRetryAfter is
// capped; a date in the past means "now".
func parseRetryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return defaultRetryAfter
	}
	if isDigits(v) {
		secs, err := strconv.ParseInt(v, 10, 64)
		// Only range errors can occur here (the string is all digits), and
		// they mean "huge", not "invalid".
		if err != nil || secs > int64(maxRetryAfter/time.Second) {
			return maxRetryAfter
		}
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		return min(max(t.Sub(now), 0), maxRetryAfter)
	}
	return defaultRetryAfter
}

func isDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}
