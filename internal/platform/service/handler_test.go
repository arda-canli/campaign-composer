package service_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/platform/health"
	"github.com/arda-canli/campaign-composer/internal/platform/logging"
	"github.com/arda-canli/campaign-composer/internal/platform/metrics"
	"github.com/arda-canli/campaign-composer/internal/platform/service"
)

func newHandler(t *testing.T, h *health.Health, routes func(*http.ServeMux)) http.Handler {
	t.Helper()
	return service.Handler(service.HandlerOptions{
		Name:     "testsvc",
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Registry: metrics.NewRegistry(),
		Health:   h,
		Routes:   routes,
	})
}

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, http.NoBody))
	return rec
}

func TestHandler_OperationalEndpoints(t *testing.T) {
	h := newHandler(t, health.New(time.Second), nil)

	for _, path := range []string{"/healthz", "/readyz", "/metrics"} {
		if rec := get(h, path); rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", path, rec.Code)
		}
	}
}

func TestHandler_ReadyzReflectsChecks(t *testing.T) {
	hl := health.New(time.Second)
	hl.Add("postgres", func(context.Context) error { return errors.New("connection refused") })
	h := newHandler(t, hl, nil)

	if rec := get(h, "/readyz"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("/readyz = %d, want 503 with a failing check", rec.Code)
	}
	// Liveness must not depend on the database, or an outage would restart
	// healthy processes.
	if rec := get(h, "/healthz"); rec.Code != http.StatusOK {
		t.Errorf("/healthz = %d, want 200", rec.Code)
	}
}

func TestHandler_MiddlewareChainIsApplied(t *testing.T) {
	h := newHandler(t, health.New(time.Second), func(mux *http.ServeMux) {
		mux.HandleFunc("GET /boom", func(http.ResponseWriter, *http.Request) { panic("kaboom") })
	})

	healthz := get(h, "/healthz")
	if healthz.Header().Get("X-Request-ID") == "" {
		t.Error("RequestID middleware missing")
	}
	if rec := get(h, "/boom"); rec.Code != http.StatusInternalServerError {
		t.Errorf("panic route = %d, want 500 from Recover", rec.Code)
	}

	body := get(h, "/metrics").Body.String()
	for _, want := range []string{`http_requests_total{`, `service="testsvc"`, `route="GET /healthz"`, `route="GET /boom"`} {
		if !strings.Contains(body, want) {
			t.Errorf("/metrics missing %s", want)
		}
	}
}

func TestHandler_ExtraRoutesAreServed(t *testing.T) {
	h := newHandler(t, health.New(time.Second), func(mux *http.ServeMux) {
		mux.HandleFunc("GET /hello", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "hi") })
	})
	if rec := get(h, "/hello"); rec.Code != http.StatusOK || rec.Body.String() != "hi" {
		t.Errorf("GET /hello = %d %q", rec.Code, rec.Body.String())
	}
}

func TestHandler_ProbesAreQuietButOtherRoutesAreLogged(t *testing.T) {
	buf := &bytes.Buffer{}
	h := service.Handler(service.HandlerOptions{
		Name:     "testsvc",
		Log:      logging.New(buf, logging.Options{Format: "json"}), // Info level, as in production
		Registry: metrics.NewRegistry(),
		Health:   health.New(time.Second),
		Routes: func(mux *http.ServeMux) {
			mux.HandleFunc("GET /v1/things", func(http.ResponseWriter, *http.Request) {})
		},
	})

	for _, path := range []string{"/healthz", "/readyz", "/metrics", "/v1/things"} {
		if rec := get(h, path); rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", path, rec.Code)
		}
	}

	var routes []string
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("log line is not JSON: %q", line)
		}
		route, _ := rec["route"].(string)
		routes = append(routes, route)
	}
	if len(routes) != 1 || routes[0] != "GET /v1/things" {
		t.Errorf("access log routes = %v, want only [GET /v1/things]; probes must log at Debug", routes)
	}
}
