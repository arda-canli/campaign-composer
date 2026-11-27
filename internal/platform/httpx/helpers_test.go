package httpx_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/platform/logging"
)

// logBuf captures JSON log output for assertions.
type logBuf struct{ bytes.Buffer }

func newLogger(t *testing.T) (*logBuf, func() []map[string]any) {
	t.Helper()
	buf := &logBuf{}
	records := func() []map[string]any {
		var out []map[string]any
		for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
			if line == "" {
				continue
			}
			var m map[string]any
			if err := json.Unmarshal([]byte(line), &m); err != nil {
				t.Fatalf("log line is not JSON: %q: %v", line, err)
			}
			out = append(out, m)
		}
		return out
	}
	return buf, records
}

func jsonLogger(buf *logBuf) *slog.Logger { return logging.New(buf, logging.Options{Format: "json"}) }

func newRequest(t *testing.T, method, target string, body io.Reader) *http.Request {
	t.Helper()
	return httptest.NewRequestWithContext(t.Context(), method, target, body)
}

func jsonRequest(t *testing.T, body string) *http.Request {
	t.Helper()
	r := newRequest(t, http.MethodPost, "/", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	return r
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("body is not JSON: %q: %v", rec.Body.String(), err)
	}
	return m
}

func ok(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }
