package httpx_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
	"github.com/arda-canli/campaign-composer/internal/platform/logging"
)

// withValue is a middleware that, like RequestID, hands the next handler a
// *copy* of the request via WithContext. That copy is what hides the mux's
// r.Pattern from anything outside it.
type ctxKey struct{}

func withValue() httpx.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, "v")))
		})
	}
}

func newMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /items/{id}", ok)
	mux.HandleFunc("POST /v1/messages", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte("queued"))
	})
	mux.HandleFunc("/healthz", ok)
	return mux
}

func TestObserveReportsMuxPatternWhateverTheMiddlewareOrder(t *testing.T) {
	var got httpx.Observation
	obs := httpx.Observe(func(_ context.Context, o httpx.Observation) { got = o })

	orders := map[string][]httpx.Middleware{
		"observe outermost":           {obs, httpx.RequestID(), withValue()},
		"observe in the middle":       {httpx.RequestID(), obs, withValue()},
		"observe innermost":           {httpx.RequestID(), withValue(), obs},
		"context copies all around":   {withValue(), obs, withValue(), httpx.RequestID()},
		"observe only":                {obs},
		"after a body limit and auth": {httpx.RequestID(), httpx.BodyLimit(10), obs, httpx.BearerAuth("t")},
	}
	for name, mws := range orders {
		t.Run(name, func(t *testing.T) {
			got = httpx.Observation{}
			h := httpx.Chain(newMux(), mws...)
			r := newRequest(t, http.MethodGet, "/items/12345?token=secret", nil)
			r.Header.Set("Authorization", "Bearer t")
			h.ServeHTTP(httptest.NewRecorder(), r)

			if got.Route != "GET /items/{id}" {
				t.Errorf("Route = %q, want the pattern, never the raw path", got.Route)
			}
			if got.Method != http.MethodGet || got.Status != http.StatusOK {
				t.Errorf("observation = %+v", got)
			}
		})
	}
}

func TestObserveWrappingTheMuxDirectlyAlsoFindsThePattern(t *testing.T) {
	var got httpx.Observation
	h := httpx.Observe(func(_ context.Context, o httpx.Observation) { got = o })(newMux())
	h.ServeHTTP(httptest.NewRecorder(), newRequest(t, http.MethodGet, "/items/1", nil))
	if got.Route != "GET /items/{id}" {
		t.Errorf("Route = %q", got.Route)
	}
}

func TestObserveLabelsUnmatchedRequests(t *testing.T) {
	var got []httpx.Observation
	h := httpx.Chain(newMux(),
		httpx.RequestID(),
		httpx.Observe(func(_ context.Context, o httpx.Observation) { got = append(got, o) }),
	)

	h.ServeHTTP(httptest.NewRecorder(), newRequest(t, http.MethodGet, "/no/such/path/9f8e7d", nil))
	h.ServeHTTP(httptest.NewRecorder(), newRequest(t, http.MethodDelete, "/items/1", nil)) // 405

	for i, o := range got {
		if o.Route != "unmatched" {
			t.Errorf("observation %d Route = %q, want unmatched", i, o.Route)
		}
	}
	if got[0].Status != http.StatusNotFound || got[1].Status != http.StatusMethodNotAllowed {
		t.Errorf("statuses = %d, %d", got[0].Status, got[1].Status)
	}
}

func TestObserveRecordsStatusBytesAndDuration(t *testing.T) {
	var got httpx.Observation
	h := httpx.Chain(newMux(), httpx.Observe(func(_ context.Context, o httpx.Observation) { got = o }))
	h.ServeHTTP(httptest.NewRecorder(), newRequest(t, http.MethodPost, "/v1/messages", strings.NewReader("{}")))

	if got.Status != http.StatusAccepted || got.Bytes != int64(len("queued")) {
		t.Errorf("observation = %+v, want 202 and 6 bytes", got)
	}
	if got.Route != "POST /v1/messages" || got.Duration < 0 {
		t.Errorf("observation = %+v", got)
	}
}

func TestObserveReportsImplicit200ForHandlersThatWriteNothing(t *testing.T) {
	var got httpx.Observation
	h := httpx.Observe(func(_ context.Context, o httpx.Observation) { got = o })(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	h.ServeHTTP(httptest.NewRecorder(), newRequest(t, http.MethodGet, "/", nil))
	if got.Status != http.StatusOK {
		t.Errorf("Status = %d, want 200", got.Status)
	}
}

func TestObserveCountsAPanicAs500AndRepanics(t *testing.T) {
	var got httpx.Observation
	calls := 0
	h := httpx.Observe(func(_ context.Context, o httpx.Observation) { got = o; calls++ })(
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") }))

	func() {
		defer func() {
			if r := recover(); r != "boom" {
				t.Errorf("recovered %v, want the original panic value", r)
			}
		}()
		h.ServeHTTP(httptest.NewRecorder(), newRequest(t, http.MethodGet, "/", nil))
	}()

	if calls != 1 || got.Status != http.StatusInternalServerError {
		t.Errorf("calls = %d, observation = %+v; want one observation with status 500", calls, got)
	}
}

func TestPanicIsObservedAs500WhenRecoverIsOutsideAndKeepsItsStack(t *testing.T) {
	// The documented order puts Recover outside the access log; the log line
	// must still say 500, and Recover must still see the original stack.
	buf, records := newLogger(t)
	log := jsonLogger(buf)
	h := httpx.Chain(newPanickyMux(), httpx.RequestID(), httpx.Recover(log), httpx.AccessLog(log))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newRequest(t, http.MethodGet, "/boom", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	var access, panicRec map[string]any
	for _, r := range records() {
		switch r["msg"] {
		case "request":
			access = r
		default:
			panicRec = r
		}
	}
	if access == nil || access["status"] != float64(500) || access["level"] != "ERROR" || access["route"] != "GET /boom" {
		t.Errorf("access log = %v, want an ERROR line with status 500 and route", access)
	}
	if panicRec == nil {
		t.Fatalf("no panic record in %v", buf.String())
	}
	if stack, _ := panicRec["stack"].(string); !strings.Contains(stack, "explodeInHandler") {
		t.Errorf("stack lost the panicking frame after passing through AccessLog:\n%s", stack)
	}
}

func newPanickyMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /boom", explodeInHandler)
	return mux
}

func TestAccessLogFields(t *testing.T) {
	buf, records := newLogger(t)
	h := httpx.Chain(newMux(), httpx.RequestID(), httpx.AccessLog(jsonLogger(buf)))

	r := newRequest(t, http.MethodPost, "/v1/messages?api_key=hunter2", strings.NewReader(`{"to":"+905551234567"}`))
	r.Header.Set("X-Request-ID", "req-1")
	h.ServeHTTP(httptest.NewRecorder(), r)

	recs := records()
	if len(recs) != 1 {
		t.Fatalf("got %d records, want 1", len(recs))
	}
	rec := recs[0]
	want := map[string]any{
		"msg": "request", "level": "INFO", "method": "POST", "route": "POST /v1/messages",
		"status": float64(202), "bytes": float64(6), "request_id": "req-1",
	}
	for k, v := range want {
		if rec[k] != v {
			t.Errorf("%s = %v, want %v (record %v)", k, rec[k], v, rec)
		}
	}
	if d, ok := rec["duration_ms"].(float64); !ok || d < 0 {
		t.Errorf("duration_ms = %v, want a non-negative number", rec["duration_ms"])
	}
	for _, leak := range []string{"hunter2", "api_key", "905551234567", "/v1/messages?"} {
		if strings.Contains(buf.String(), leak) {
			t.Errorf("access log leaked %q: %s", leak, buf.String())
		}
	}
}

func TestAccessLogLevelFollowsStatus(t *testing.T) {
	mux := http.NewServeMux()
	for pattern, status := range map[string]int{
		"GET /ok": 200, "GET /missing": 404, "GET /teapot": 418, "GET /fail": 500, "GET /unavailable": 503,
	} {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })
	}

	buf, records := newLogger(t)
	h := httpx.Chain(mux, httpx.AccessLog(jsonLogger(buf)))
	for _, path := range []string{"/ok", "/missing", "/teapot", "/fail", "/unavailable"} {
		h.ServeHTTP(httptest.NewRecorder(), newRequest(t, http.MethodGet, path, nil))
	}

	wantLevel := map[string]string{"GET /ok": "INFO", "GET /missing": "INFO", "GET /teapot": "INFO", "GET /fail": "ERROR", "GET /unavailable": "ERROR"}
	for _, r := range records() {
		route, _ := r["route"].(string)
		if r["level"] != wantLevel[route] {
			t.Errorf("%s logged at %v, want %s", route, r["level"], wantLevel[route])
		}
	}
}

func TestAccessLogCarriesRequestIDWhicheverSideOfRequestIDItSitsOn(t *testing.T) {
	for name, mws := range map[string]func(httpx.Middleware) []httpx.Middleware{
		"access log outside": func(al httpx.Middleware) []httpx.Middleware { return []httpx.Middleware{al, httpx.RequestID()} },
		"access log inside":  func(al httpx.Middleware) []httpx.Middleware { return []httpx.Middleware{httpx.RequestID(), al} },
	} {
		t.Run(name, func(t *testing.T) {
			buf, records := newLogger(t)
			h := httpx.Chain(newMux(), mws(httpx.AccessLog(jsonLogger(buf)))...)
			r := newRequest(t, http.MethodGet, "/items/1", nil)
			r.Header.Set("X-Request-ID", "req-xyz")
			h.ServeHTTP(httptest.NewRecorder(), r)

			if got := records()[0]["request_id"]; got != "req-xyz" {
				t.Errorf("request_id = %v, want req-xyz", got)
			}
			if got := strings.Count(buf.String(), "request_id"); got != 1 {
				t.Errorf("request_id appears %d times, want exactly once: %s", got, buf.String())
			}
		})
	}
}

func TestFlushWorksThroughTheFullChain(t *testing.T) {
	buf, _ := newLogger(t)
	log := jsonLogger(buf)

	release := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /stream", func(w http.ResponseWriter, _ *http.Request) {
		flusher, isFlusher := w.(http.Flusher)
		if !isFlusher {
			http.Error(w, "writer is not a Flusher", http.StatusInternalServerError)
			return
		}
		_, _ = io.WriteString(w, "first")
		flusher.Flush()
		<-release
		_, _ = io.WriteString(w, "second")
	})
	mux.HandleFunc("GET /controller", func(w http.ResponseWriter, _ *http.Request) {
		rc := http.NewResponseController(w)
		if err := rc.SetWriteDeadline(time.Now().Add(time.Minute)); err != nil {
			http.Error(w, "SetWriteDeadline: "+err.Error(), http.StatusInternalServerError)
			return
		}
		_, _ = io.WriteString(w, "first")
		if err := rc.Flush(); err != nil {
			http.Error(w, "Flush: "+err.Error(), http.StatusInternalServerError)
			return
		}
		<-release
		_, _ = io.WriteString(w, "second")
	})

	srv := httptest.NewServer(httpx.Chain(mux,
		httpx.RequestID(), httpx.Recover(log), httpx.AccessLog(log),
		httpx.Observe(func(context.Context, httpx.Observation) {}), httpx.BodyLimit(1<<20),
	))
	defer srv.Close()

	for _, path := range []string{"/stream", "/controller"} {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		// If Flush did not reach the client, the response headers and first
		// chunk would never arrive and this call would block until the
		// context expires.
		resp, err := srv.Client().Do(req)
		if err != nil {
			cancel()
			t.Fatalf("%s: %v (chunk was not flushed through the chain)", path, err)
		}
		first := make([]byte, len("first"))
		if _, err := io.ReadFull(resp.Body, first); err != nil || string(first) != "first" {
			cancel()
			t.Fatalf("%s: first chunk = %q, err = %v", path, first, err)
		}

		release <- struct{}{}
		rest, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		cancel()
		if err != nil || string(rest) != "second" {
			t.Errorf("%s: rest = %q, err = %v", path, rest, err)
		}
	}
}

// probeMux serves routes of three kinds: probes (quiet), a normal route and a
// probe that fails.
func probeMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", ok)
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
	mux.HandleFunc("GET /items/{id}", ok)
	return mux
}

func TestAccessLogQuietLogsNamedRoutesAtDebug(t *testing.T) {
	quiet := httpx.AccessLogQuiet("GET /healthz", "GET /readyz")

	tests := []struct {
		name      string
		level     slog.Level
		path      string
		wantLevel string // "" means no line at all
	}{
		{"probe at info level is silent", slog.LevelInfo, "/healthz", ""},
		{"probe at debug level is logged as DEBUG", slog.LevelDebug, "/healthz", "DEBUG"},
		{"other route stays INFO", slog.LevelInfo, "/items/1", "INFO"},
		{"quiet failing probe is still an ERROR", slog.LevelInfo, "/readyz", "ERROR"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			buf, records := newLogger(t)
			log := logging.New(buf, logging.Options{Level: tc.level, Format: "json"})
			h := httpx.Chain(probeMux(), httpx.RequestID(), httpx.AccessLog(log, quiet))

			h.ServeHTTP(httptest.NewRecorder(), newRequest(t, http.MethodGet, tc.path, nil))

			recs := records()
			if tc.wantLevel == "" {
				if len(recs) != 0 {
					t.Fatalf("expected no line, got %v", recs)
				}
				return
			}
			if len(recs) != 1 || recs[0]["level"] != tc.wantLevel {
				t.Fatalf("records = %v, want one %s line", recs, tc.wantLevel)
			}
		})
	}
}

func TestAccessLogWithoutOptionsKeepsEveryRouteAtInfo(t *testing.T) {
	buf, records := newLogger(t)
	h := httpx.Chain(probeMux(), httpx.AccessLog(jsonLogger(buf)))

	h.ServeHTTP(httptest.NewRecorder(), newRequest(t, http.MethodGet, "/healthz", nil))

	if recs := records(); len(recs) != 1 || recs[0]["level"] != "INFO" {
		t.Fatalf("records = %v, want one INFO line", recs)
	}
}

func TestAccessLogQuietMatchesThePatternNotTheRawPath(t *testing.T) {
	// A request for a quiet route's path with another method, or an
	// unmatched path, must not slip into the quiet set.
	buf, records := newLogger(t)
	h := httpx.Chain(probeMux(), httpx.AccessLog(jsonLogger(buf), httpx.AccessLogQuiet("GET /healthz")))

	h.ServeHTTP(httptest.NewRecorder(), newRequest(t, http.MethodPost, "/healthz", nil))
	h.ServeHTTP(httptest.NewRecorder(), newRequest(t, http.MethodGet, "/healthz/extra", nil))

	if got := len(records()); got != 2 {
		t.Fatalf("got %d lines, want 2 (neither request matches the quiet pattern)", got)
	}
}
