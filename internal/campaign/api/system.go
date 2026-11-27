package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

// Status of one service in /v1/system.
const (
	statusUp   = "up"
	statusDown = "down"
)

type serviceView struct {
	Name      string `json:"name"`
	Mode      string `json:"mode"`
	Status    string `json:"status"`
	LatencyMS int64  `json:"latency_ms"`
}

type systemView struct {
	Services  []serviceView `json:"services"`
	CheckedAt time.Time     `json:"checked_at"`
}

// probeResult is what one probe goroutine reports.
type probeResult struct {
	index   int
	up      bool
	elapsed time.Duration
}

// system reports whether each service answers. The probes run at the same
// time under one deadline, so the status screen is never slower than the
// slowest allowed probe, and the response does not wait for a probe that
// ignores its context: it is reported down when the deadline passes. The
// response never carries a probe's error text, which can name hosts.
func (a *API) system(w http.ResponseWriter, r *http.Request) {
	started := a.clock.Now()
	ctx, cancel := context.WithTimeout(r.Context(), a.probeTimeout)
	defer cancel()

	// Buffered so a probe that finishes after the response was sent never
	// blocks: its goroutine ends instead of leaking on a channel nobody reads.
	results := make(chan probeResult, len(a.probes))
	for i, p := range a.probes {
		go func() {
			began := a.clock.Now()
			err := p.Check(ctx)
			if err != nil {
				a.log.DebugContext(ctx, "probe failed", slog.String("service", p.Name), slog.Any("error", err))
			}
			results <- probeResult{index: i, up: err == nil, elapsed: a.clock.Now().Sub(began)}
		}()
	}

	services := make([]serviceView, len(a.probes))
	for i, p := range a.probes {
		services[i] = serviceView{Name: p.Name, Mode: p.Mode, Status: statusDown}
	}
	answered := make([]bool, len(a.probes))
	record := func(res probeResult) {
		answered[res.index] = true
		services[res.index].LatencyMS = max(0, res.elapsed.Milliseconds())
		if res.up {
			services[res.index].Status = statusUp
		}
	}
	pending := len(a.probes)
collect:
	for pending > 0 {
		select {
		case res := <-results:
			record(res)
			pending--
		case <-ctx.Done():
			// Take what finished at the very moment the deadline passed, then
			// give up on the rest: a probe still running is down.
			for pending > 0 {
				select {
				case res := <-results:
					record(res)
					pending--
				default:
					break collect
				}
			}
		}
	}
	// A service that never answered took as long as we waited for it.
	waited := max(0, a.clock.Now().Sub(started).Milliseconds())
	for i := range services {
		if !answered[i] {
			services[i].LatencyMS = waited
		}
	}
	httpx.WriteJSON(w, http.StatusOK, systemView{Services: services, CheckedAt: started})
}
