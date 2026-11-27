package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/pacer"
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

// queueView is the depth of one job queue.
type queueView struct {
	Name      string `json:"name"`
	Available int    `json:"available"`
	Running   int    `json:"running"`
	Retryable int    `json:"retryable"`
	Scheduled int    `json:"scheduled"`
}

// pacerView is one channel's throttle: the rate the pacer aims at, whether a
// 429 has paused it and until when, and how far ahead its slots are booked.
type pacerView struct {
	Channel         domain.Channel `json:"channel"`
	TargetPerSec    float64        `json:"target_per_sec"`
	Paused          bool           `json:"paused"`
	PausedUntil     *time.Time     `json:"paused_until"`
	ReservedAheadMS int64          `json:"reserved_ahead_ms"`
}

// systemView is the status screen: the services, and the two parts that live in
// our own database. A part that could not be read is null (not an empty list,
// which would claim that all is quiet) and the rest of the answer stands.
type systemView struct {
	Services  []serviceView `json:"services"`
	Queues    []queueView   `json:"queues"`
	Pacer     []pacerView   `json:"pacer"`
	CheckedAt time.Time     `json:"checked_at"`
}

// probeResult is what one probe goroutine reports.
type probeResult struct {
	index   int
	up      bool
	elapsed time.Duration
}

// part is one piece of the status fetched in its own goroutine under the
// status's deadline. The result channel is buffered so that a part that
// finishes after the response was sent ends its goroutine instead of blocking
// on a channel nobody reads.
type part[T any] struct {
	result chan partResult[T]
}

type partResult[T any] struct {
	value T
	ok    bool
}

// startPart runs fetch under ctx. A nil fetch is a part that has no source:
// null, like one that failed. The cause of a failure is logged and never
// returned: it can name hosts.
func startPart[T any](ctx context.Context, a *API, name string, fetch func(context.Context) (T, error)) *part[T] {
	p := &part[T]{result: make(chan partResult[T], 1)}
	if fetch == nil {
		p.result <- partResult[T]{}
		return p
	}
	go func() {
		v, err := fetch(ctx)
		if err != nil {
			a.log.DebugContext(ctx, "system part failed", slog.String("part", name), slog.Any("error", err))
		}
		p.result <- partResult[T]{value: v, ok: err == nil}
	}()
	return p
}

// wait returns the part's value, and false when it failed, had no source or did
// not finish by the deadline. It does not wait for a part that ignores its
// context: that part is null when the deadline passes.
func (p *part[T]) wait(ctx context.Context) (T, bool) {
	select {
	case r := <-p.result:
		return r.value, r.ok
	case <-ctx.Done():
		// Take what finished at the very moment the deadline passed.
		select {
		case r := <-p.result:
			return r.value, r.ok
		default:
			var zero T
			return zero, false
		}
	}
}

// system reports whether each service answers, how deep the job queues are and
// what the pacer is doing. The probes and the two database parts run at the
// same time under one deadline, so the status screen is never slower than the
// slowest allowed probe, and the response does not wait for one that ignores
// its context: it is reported down (or null) when the deadline passes. The
// response never carries an error text, which can name hosts, and it answers
// even when the database is down: that is when it is wanted most.
func (a *API) system(w http.ResponseWriter, r *http.Request) {
	started := a.clock.Now()
	ctx, cancel := context.WithTimeout(r.Context(), a.probeTimeout)
	defer cancel()

	var queuesFetch func(context.Context) ([]queueView, error)
	if a.queues != nil {
		queuesFetch = a.fetchQueues
	}
	var pacerFetch func(context.Context) ([]pacerView, error)
	if a.pacer != nil {
		pacerFetch = a.fetchPacer
	}
	queues := startPart(ctx, a, "queues", queuesFetch)
	pacers := startPart(ctx, a, "pacer", pacerFetch)

	services := a.probeServices(ctx, started)

	view := systemView{Services: services, CheckedAt: started}
	if v, ok := queues.wait(ctx); ok {
		view.Queues = v
	}
	if v, ok := pacers.wait(ctx); ok {
		view.Pacer = v
	}
	httpx.WriteJSON(w, http.StatusOK, view)
}

func (a *API) fetchQueues(ctx context.Context) ([]queueView, error) {
	depths, err := a.queues.Depths(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]queueView, len(depths))
	for i, d := range depths {
		out[i] = queueView{Name: d.Name, Available: d.Available, Running: d.Running, Retryable: d.Retryable, Scheduled: d.Scheduled}
	}
	return out, nil
}

// fetchPacer joins the throttle rows with the rate each channel is aimed at,
// which the pacer's database rows do not hold: it comes from the settings the
// worker was started with, which the app reports in /v1/app too.
func (a *API) fetchPacer(ctx context.Context) ([]pacerView, error) {
	states, err := a.pacer.States(ctx)
	if err != nil {
		return nil, err
	}
	p := newPacingView(a.app.Pacing)
	out := make([]pacerView, len(states))
	for i, s := range states {
		out[i] = newPacerView(s, p)
	}
	return out, nil
}

func newPacerView(s pacer.State, p pacingView) pacerView {
	rate := p.TargetSMSPerSec
	if s.Channel == domain.ChannelEmail {
		rate = p.TargetEmailPerSec
	}
	return pacerView{
		Channel: s.Channel, TargetPerSec: rate, Paused: s.Paused, PausedUntil: s.PausedUntil,
		ReservedAheadMS: max(0, s.ReservedAhead.Milliseconds()),
	}
}

// probeServices runs every probe at the same time under ctx and returns them in
// the order given.
func (a *API) probeServices(ctx context.Context, started time.Time) []serviceView {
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
	return services
}
