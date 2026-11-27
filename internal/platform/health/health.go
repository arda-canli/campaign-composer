// Package health provides liveness and readiness endpoints.
//
// Liveness answers "is the process running?" and must never depend on other
// systems, or an outage of a dependency would get healthy pods restarted.
// Readiness answers "can it serve traffic?" and runs the registered checks.
package health

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

// defaultTimeout applies when New is given a non-positive timeout; a zero
// timeout would otherwise make every check fail instantly.
const defaultTimeout = 2 * time.Second

// Check reports whether one dependency is usable. It should return when ctx is
// done; a check that ignores ctx is abandoned (not stopped) when it times out.
type Check func(ctx context.Context) error

// Health holds the readiness checks of one service.
type Health struct {
	timeout time.Duration

	mu     sync.RWMutex
	checks map[string]Check
}

// New returns a Health whose checks are each bounded by timeout.
func New(timeout time.Duration) *Health {
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	return &Health{timeout: timeout, checks: make(map[string]Check)}
}

// Add registers a readiness check under name, replacing any earlier check with
// the same name. It is safe to call while the handlers are serving.
func (h *Health) Add(name string, c Check) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.checks[name] = c
}

type liveResponse struct {
	Status string `json:"status"`
}

type readyResponse struct {
	Status string            `json:"status"`
	Checks map[string]string `json:"checks"`
}

// Live returns the liveness handler: 200 {"status":"ok"} whenever the process
// can answer at all.
func (h *Health) Live() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, liveResponse{Status: "ok"})
	})
}

// Ready returns the readiness handler. It runs every check concurrently, each
// bounded by the timeout, and answers 200 if all pass or 503 naming the
// failures. Running them in parallel keeps the probe's latency at the slowest
// check rather than the sum, which matters because probes have their own
// timeouts.
func (h *Health) Ready() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		results := h.run(r.Context())

		status, code := "ok", http.StatusOK
		for _, res := range results {
			if res != "ok" {
				status, code = "unavailable", http.StatusServiceUnavailable
				break
			}
		}
		httpx.WriteJSON(w, code, readyResponse{Status: status, Checks: results})
	})
}

func (h *Health) run(parent context.Context) map[string]string {
	h.mu.RLock()
	checks := make(map[string]Check, len(h.checks))
	for name, c := range h.checks {
		checks[name] = c
	}
	h.mu.RUnlock()

	ctx, cancel := context.WithTimeout(parent, h.timeout)
	defer cancel()

	type outcome struct{ name, result string }
	// Buffered so an abandoned check can still deliver its result and exit.
	done := make(chan outcome, len(checks))
	for name, c := range checks {
		go func() { done <- outcome{name, runCheck(ctx, c)} }()
	}

	results := make(map[string]string, len(checks))
	for len(results) < len(checks) {
		select {
		case o := <-done:
			results[o.name] = o.result
		case <-ctx.Done():
			for name := range checks {
				if _, ok := results[name]; !ok {
					results[name] = fmt.Sprintf("fail: timed out after %s", h.timeout)
				}
			}
		}
	}
	return results
}

// runCheck converts a check's outcome, including a panic, into its report.
func runCheck(ctx context.Context, c Check) (result string) {
	defer func() {
		if r := recover(); r != nil {
			result = fmt.Sprintf("fail: panic: %v", r)
		}
	}()
	if err := c(ctx); err != nil {
		return "fail: " + err.Error()
	}
	return "ok"
}
