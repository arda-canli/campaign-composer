package health_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/platform/health"
)

type response struct {
	Status string            `json:"status"`
	Checks map[string]string `json:"checks"`
}

func get(t *testing.T, h http.Handler) (*httptest.ResponseRecorder, response) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
	var body response
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body is not JSON: %q: %v", rec.Body.String(), err)
	}
	return rec, body
}

func pass(context.Context) error { return nil }

func TestLiveIsAlways200EvenWithFailingChecks(t *testing.T) {
	h := health.New(time.Second)
	h.Add("db", func(context.Context) error { return errors.New("down") })

	rec, _ := get(t, h.Live())
	if rec.Code != http.StatusOK || rec.Body.String() != "{\"status\":\"ok\"}\n" {
		t.Errorf("Live = %d %q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
}

func TestReadyWithNoChecksIsOK(t *testing.T) {
	rec, body := get(t, health.New(time.Second).Ready())
	if rec.Code != http.StatusOK || body.Status != "ok" || len(body.Checks) != 0 {
		t.Errorf("Ready = %d %+v", rec.Code, body)
	}
}

func TestReadyAllChecksPass(t *testing.T) {
	h := health.New(time.Second)
	h.Add("db", pass)
	h.Add("queue", pass)

	rec, body := get(t, h.Ready())
	want := response{Status: "ok", Checks: map[string]string{"db": "ok", "queue": "ok"}}
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	if diff := cmp.Diff(want, body); diff != "" {
		t.Errorf("body (-want +got):\n%s", diff)
	}
}

func TestReadyReports503NamingTheFailingCheck(t *testing.T) {
	h := health.New(time.Second)
	h.Add("db", func(context.Context) error { return errors.New("connection refused") })
	h.Add("queue", pass)

	rec, body := get(t, h.Ready())
	want := response{Status: "unavailable", Checks: map[string]string{"db": "fail: connection refused", "queue": "ok"}}
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", rec.Code)
	}
	if diff := cmp.Diff(want, body); diff != "" {
		t.Errorf("body (-want +got):\n%s", diff)
	}
}

func TestReadyTimesOutAHangingCheckWithinTheTimeout(t *testing.T) {
	h := health.New(20 * time.Millisecond)
	stuck := make(chan struct{})
	defer close(stuck)
	h.Add("hang", func(context.Context) error { <-stuck; return nil }) // ignores its context on purpose
	h.Add("db", pass)

	done := make(chan struct {
		rec  *httptest.ResponseRecorder
		body response
	}, 1)
	go func() {
		rec, body := get(t, h.Ready())
		done <- struct {
			rec  *httptest.ResponseRecorder
			body response
		}{rec, body}
	}()

	select {
	case res := <-done:
		if res.rec.Code != http.StatusServiceUnavailable {
			t.Errorf("status = %d, want 503", res.rec.Code)
		}
		if got := res.body.Checks["hang"]; !strings.HasPrefix(got, "fail: ") {
			t.Errorf("hang check = %q, want a fail message", got)
		}
		if res.body.Checks["db"] != "ok" {
			t.Errorf("a healthy check must still be reported: %v", res.body.Checks)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Ready did not return although its timeout is 20ms")
	}
}

func TestReadyPassesACheckContextWithTheTimeoutDeadline(t *testing.T) {
	h := health.New(time.Minute)
	var deadlineSet bool
	h.Add("db", func(ctx context.Context) error {
		_, deadlineSet = ctx.Deadline()
		return nil
	})
	get(t, h.Ready())
	if !deadlineSet {
		t.Error("check context has no deadline")
	}
}

func TestReadyHonoursACheckThatReturnsOnContextExpiry(t *testing.T) {
	h := health.New(10 * time.Millisecond)
	h.Add("db", func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	})
	rec, body := get(t, h.Ready())
	if rec.Code != http.StatusServiceUnavailable || !strings.HasPrefix(body.Checks["db"], "fail: ") {
		t.Errorf("Ready = %d %+v", rec.Code, body)
	}
}

func TestReadyRunsChecksConcurrently(t *testing.T) {
	// Each check blocks until every check has started. Run one after another,
	// the first would wait for a second that never starts until the timeout.
	const n = 4
	var started sync.WaitGroup
	started.Add(n)

	h := health.New(10 * time.Second)
	for _, name := range []string{"a", "b", "c", "d"} {
		h.Add(name, func(context.Context) error {
			started.Done()
			started.Wait()
			return nil
		})
	}

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec, _ := get(t, h.Ready())
		done <- rec
	}()
	select {
	case rec := <-done:
		if rec.Code != http.StatusOK {
			t.Errorf("status = %d, want 200", rec.Code)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("checks did not run concurrently")
	}
}

func TestReadyTurnsAPanickingCheckIntoAFailure(t *testing.T) {
	h := health.New(time.Second)
	h.Add("db", func(context.Context) error { panic("driver exploded") })
	rec, body := get(t, h.Ready())
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(body.Checks["db"], "driver exploded") {
		t.Errorf("Ready = %d %+v", rec.Code, body)
	}
}

func TestAddWithSameNameReplacesTheCheck(t *testing.T) {
	h := health.New(time.Second)
	h.Add("db", func(context.Context) error { return errors.New("old") })
	h.Add("db", pass)
	rec, body := get(t, h.Ready())
	if rec.Code != http.StatusOK || body.Checks["db"] != "ok" {
		t.Errorf("Ready = %d %+v", rec.Code, body)
	}
}

func TestAddWhileServingIsRaceFree(t *testing.T) {
	h := health.New(time.Second)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(2)
		go func() { defer wg.Done(); h.Add("db", pass) }()
		go func() { defer wg.Done(); get(t, h.Ready()) }()
	}
	wg.Wait()
}
