package httpx_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

// explodeInHandler is a named function so the stack trace assertion has
// something unambiguous to look for.
func explodeInHandler(http.ResponseWriter, *http.Request) {
	panic("kaboom: secret-internal-detail")
}

func TestRecoverTurnsPanicIntoProblem500AndLogsStack(t *testing.T) {
	buf, records := newLogger(t)
	h := httpx.Chain(http.HandlerFunc(explodeInHandler), httpx.RequestID(), httpx.Recover(jsonLogger(buf)))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newRequest(t, http.MethodGet, "/", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("Content-Type = %q", ct)
	}
	body := decodeBody(t, rec)
	if body["status"] != float64(500) || body["title"] != "Internal Server Error" || body["code"] != "internal_error" {
		t.Errorf("problem = %v", body)
	}
	if strings.Contains(rec.Body.String(), "secret-internal-detail") {
		t.Errorf("response leaked the panic value: %s", rec.Body.String())
	}
	if body["instance"] != rec.Header().Get("X-Request-ID") {
		t.Errorf("instance = %v, want the request id %q", body["instance"], rec.Header().Get("X-Request-ID"))
	}

	recs := records()
	if len(recs) != 1 || recs[0]["level"] != "ERROR" {
		t.Fatalf("log records = %v, want one ERROR", recs)
	}
	if got, _ := recs[0]["panic"].(string); !strings.Contains(got, "kaboom") {
		t.Errorf("log lacks the panic value: %v", recs[0])
	}
	if got, _ := recs[0]["stack"].(string); !strings.Contains(got, "explodeInHandler") {
		t.Errorf("stack does not show the panicking function:\n%v", recs[0]["stack"])
	}
	if recs[0]["request_id"] == nil {
		t.Errorf("log record lacks request_id: %v", recs[0])
	}
}

func TestRecoverRepanicsErrAbortHandler(t *testing.T) {
	buf, records := newLogger(t)
	h := httpx.Recover(jsonLogger(buf))(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	}))

	defer func() {
		if r := recover(); r != http.ErrAbortHandler { //nolint:errorlint // the sentinel itself is what net/http compares against
			t.Fatalf("recovered %v, want http.ErrAbortHandler", r)
		}
		if got := records(); len(got) != 0 {
			t.Errorf("an intentional abort must not be logged as an error: %v", got)
		}
	}()
	h.ServeHTTP(httptest.NewRecorder(), newRequest(t, http.MethodGet, "/", nil))
	t.Fatal("expected a panic")
}

func TestRecoverAbortsConnectionWhenResponseAlreadyStarted(t *testing.T) {
	buf, records := newLogger(t)
	h := httpx.Recover(jsonLogger(buf))(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("partial"))
		panic(errors.New("late failure"))
	}))

	rec := httptest.NewRecorder()
	defer func() {
		// A truncated body must not look like a complete response, so the
		// connection is aborted instead of appending a problem document.
		if r := recover(); r != http.ErrAbortHandler { //nolint:errorlint // sentinel identity check
			t.Fatalf("recovered %v, want http.ErrAbortHandler", r)
		}
		if got := rec.Body.String(); got != "partial" {
			t.Errorf("body = %q, want only the already-written bytes", got)
		}
		if got := records(); len(got) != 1 || got[0]["level"] != "ERROR" {
			t.Errorf("log records = %v, want one ERROR", got)
		}
	}()
	h.ServeHTTP(rec, newRequest(t, http.MethodGet, "/", nil))
	t.Fatal("expected a panic")
}

func TestRecoverPassesThroughNormalRequests(t *testing.T) {
	buf, _ := newLogger(t)
	h := httpx.Recover(jsonLogger(buf))(http.HandlerFunc(ok))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newRequest(t, http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "ok" {
		t.Errorf("got %d %q", rec.Code, rec.Body.String())
	}
}
