package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRetryAfterSeconds(t *testing.T) {
	cases := []struct {
		in   time.Duration
		want int
	}{
		{-time.Second, 1},
		{0, 1},
		{time.Nanosecond, 1},
		{time.Second, 1},
		{time.Second + time.Nanosecond, 2},
		{59500 * time.Millisecond, 60},
		{time.Minute, 60},
	}
	for _, c := range cases {
		if got := retryAfterSeconds(c.in); got != c.want {
			t.Errorf("retryAfterSeconds(%v) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestClientIP(t *testing.T) {
	cases := []struct{ remote, want string }{
		{"203.0.113.7:51000", "203.0.113.7"},
		{"203.0.113.7", "203.0.113.7"},
		{"[2001:db8::7]:51000", "2001:db8::7"},
		{"[::ffff:203.0.113.7]:51000", "203.0.113.7"},
		{"[fe80::1%eth0]:51000", "fe80::1"},
		{"@", "@"}, // a unix socket peer: still one stable key
	}
	for _, c := range cases {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		r.RemoteAddr = c.remote
		r.Header.Set("X-Forwarded-For", "198.51.100.99")

		if got := (&Auth{}).clientIP(r); got != c.want {
			t.Errorf("clientIP(%q) = %q, want %q", c.remote, got, c.want)
		}
	}
}
