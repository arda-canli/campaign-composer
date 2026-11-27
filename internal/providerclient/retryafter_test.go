package providerclient

import (
	"net/http"
	"testing"
	"time"
)

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 11, 26, 9, 30, 0, 0, time.UTC)

	tests := []struct {
		name   string
		header string
		want   time.Duration
	}{
		{"seconds", "2", 2 * time.Second},
		{"zero is a valid value", "0", 0},
		{"surrounding whitespace", " 3 ", 3 * time.Second},
		{"exactly the cap", "60", 60 * time.Second},
		{"over the cap", "120", 60 * time.Second},
		{"too large for an int64 is capped, not ignored", "99999999999999999999", 60 * time.Second},
		{"missing", "", time.Second},
		{"negative", "-5", time.Second},
		{"fractional", "1.5", time.Second},
		{"text", "soon", time.Second},
		{"http date in the future", now.Add(30 * time.Second).Format(http.TimeFormat), 30 * time.Second},
		{"http date in GMT form", "Thu, 26 Nov 2026 09:30:45 GMT", 45 * time.Second},
		{"http date over the cap", now.Add(time.Hour).Format(http.TimeFormat), 60 * time.Second},
		{"http date in the past", now.Add(-time.Minute).Format(http.TimeFormat), 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseRetryAfter(tc.header, now); got != tc.want {
				t.Errorf("parseRetryAfter(%q) = %v, want %v", tc.header, got, tc.want)
			}
		})
	}
}
