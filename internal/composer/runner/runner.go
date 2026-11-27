// Package runner turns composer.Engine into a service the browser calls: POST
// /v1/campaigns/{id}/compose answers with the run as a server-sent event
// stream. It owns what the engine, by design, does not: the Postgres lease
// that allows one run per campaign, the stored conversation that is replayed
// byte for byte, and the single transaction that persists a run's outcome.
//
// The run outlives the request. A client that disconnects stops only the
// writing; the run finishes, persists, and the UI recovers by polling the
// campaign (design §6).
package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/composer"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
)

// RoutePattern is the route the handler serves. The handler reads the
// campaign id from the "id" path value, so it is mounted on a mux with this
// pattern, behind auth.Require.
const RoutePattern = "POST /v1/campaigns/{id}/compose"

// CancelRoutePattern is the route CancelHandler serves, mounted like
// RoutePattern.
const CancelRoutePattern = "POST /v1/campaigns/{id}/compose/cancel"

const (
	defaultMaxRuns    = 8
	defaultLease      = 45 * time.Second
	defaultRenewEvery = 15 * time.Second
	defaultKeepAlive  = 15 * time.Second
	defaultWallClock  = 120 * time.Second

	// runMargin is added to the engine's wall clock for the run's own
	// context, so that the engine's timeout, which fails the run with a code,
	// is what ends a slow run and not ours.
	runMargin = 10 * time.Second
	// persistTimeout bounds the transaction that persists a run's outcome. It
	// runs on a context of its own: the run may have ended because its
	// context did, and its outcome still has to be written.
	persistTimeout = 15 * time.Second
	// releaseTimeout bounds giving a lease back after a refused request.
	releaseTimeout = 5 * time.Second
	// countTTL is how long the CRM's size is remembered.
	countTTL = 5 * time.Minute
)

// The tool names the runner needs to know: the result owed to a proposal is
// filled by the runner, and a pending question tells which kind of request
// continues the conversation. The engine's tests pin them in its tool list.
const (
	toolPropose = "propose_campaign"
	toolAsk     = "ask_marketer"
)

// Store is what the runner needs from the campaign store. *store.Store
// satisfies it.
type Store interface {
	GetCampaign(ctx context.Context, id uuid.UUID) (domain.Campaign, error)
	AcquireComposeLease(ctx context.Context, id, runID uuid.UUID, until time.Time) error
	RenewComposeLease(ctx context.Context, id, runID uuid.UUID, until time.Time) (bool, error)
	ReleaseComposeLease(ctx context.Context, id, runID uuid.UUID) error
	LoadConversation(ctx context.Context, id uuid.UUID) (store.Conversation, bool, error)
	FinishComposeRun(ctx context.Context, f store.FinishRun) (int, error)
}

// Options configures New. A zero field takes the default shown.
type Options struct {
	Engine *composer.Engine
	Store  Store
	// Clock is the system clock when nil.
	Clock clock.Clock
	// NewID makes run ids; nil means uuid.NewV7.
	NewID func() uuid.UUID
	// Model is the model's id, for the log line of each run. The engine's
	// fingerprint already covers it, and the LLM implementation owns the id
	// it calls.
	Model string

	// MaxRuns is how many runs one process serves at once; the next request
	// is answered 503. Default 8.
	MaxRuns int
	// Lease is how long a run's lease lasts without a renewal, and RenewEvery
	// how often a running run renews it. Defaults 45 s and 15 s: a lease
	// survives two missed renewals.
	Lease      time.Duration
	RenewEvery time.Duration
	// KeepAlive is how often an idle stream gets a comment line, so that no
	// proxy closes it. Default 15 s.
	KeepAlive time.Duration
	// WallClock is the engine's own budget for a run (its Budgets.WallClock);
	// the run's context gets this plus a margin. Default 120 s.
	WallClock time.Duration
	// Location is the marketer's time zone, for "today". Default UTC.
	Location *time.Location
	// CustomerCount is the size of the CRM, for the context of a brief. The
	// answer is cached for five minutes; a failure leaves the figure out of
	// the context and is not cached. Nil means unknown.
	CustomerCount func(ctx context.Context) (int, error)
	// Ticker makes a ticker for a period; tests inject one they fire by
	// hand. Nil uses time.NewTicker.
	Ticker func(d time.Duration) (<-chan time.Time, func())

	// Log receives one line per run and the failures of the runner itself.
	// It never gets a brief, a message, the copy or customer data. Nil
	// discards.
	Log *slog.Logger
	// Registerer receives the metrics; nil keeps them to itself.
	Registerer prometheus.Registerer
}

// Runner serves compose runs. It is safe for concurrent use.
type Runner struct {
	o       Options
	metrics *metrics
	sem     chan struct{}

	// base is the parent of every run's context: Close cancels it after the
	// grace period.
	base   context.Context
	cancel context.CancelFunc

	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup // the runs in flight

	// running is the engine run in flight for each campaign in this process,
	// which is what a cancel request can stop. It is this process's view only:
	// the lease that keeps a campaign to one run lives in the database and
	// spans processes, but the context to cancel does not. With several api
	// processes, a cancel must reach the one that holds the lease; nothing
	// routes it there yet (one api process runs under compose).
	runMu   sync.Mutex
	running map[uuid.UUID]activeRun

	count countCache
}

// activeRun is the way to stop one run.
type activeRun struct {
	runID  uuid.UUID
	cancel context.CancelFunc
}

// New validates o, filling its defaults, and returns a Runner.
func New(o Options) (*Runner, error) {
	if o.Engine == nil || o.Store == nil {
		return nil, errors.New("runner: Engine and Store are required")
	}
	for _, f := range []struct {
		name string
		v    int64
	}{
		{"MaxRuns", int64(o.MaxRuns)}, {"Lease", int64(o.Lease)}, {"RenewEvery", int64(o.RenewEvery)},
		{"KeepAlive", int64(o.KeepAlive)}, {"WallClock", int64(o.WallClock)},
	} {
		if f.v < 0 {
			return nil, fmt.Errorf("runner: %s must not be negative", f.name)
		}
	}
	if o.Clock == nil {
		o.Clock = clock.Real{}
	}
	if o.NewID == nil {
		o.NewID = newV7
	}
	if o.MaxRuns == 0 {
		o.MaxRuns = defaultMaxRuns
	}
	if o.Lease == 0 {
		o.Lease = defaultLease
	}
	if o.RenewEvery == 0 {
		o.RenewEvery = defaultRenewEvery
	}
	if o.KeepAlive == 0 {
		o.KeepAlive = defaultKeepAlive
	}
	if o.WallClock == 0 {
		o.WallClock = defaultWallClock
	}
	// A lease that lapses between two renewals would let another run in while
	// this one is working.
	if o.RenewEvery >= o.Lease {
		return nil, errors.New("runner: RenewEvery must be shorter than Lease, or the lease would lapse between renewals")
	}
	if o.Location == nil {
		o.Location = time.UTC
	}
	if o.Ticker == nil {
		o.Ticker = realTicker
	}
	if o.Log == nil {
		o.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if o.Registerer == nil {
		o.Registerer = prometheus.NewRegistry()
	}
	m, err := newMetrics(o.Registerer)
	if err != nil {
		return nil, fmt.Errorf("runner: register metrics: %w", err)
	}
	base, cancel := context.WithCancel(context.Background())
	return &Runner{
		o: o, metrics: m, sem: make(chan struct{}, o.MaxRuns), base: base, cancel: cancel,
		running: make(map[uuid.UUID]activeRun),
	}, nil
}

func newV7() uuid.UUID {
	id, err := uuid.NewV7()
	if err != nil {
		// Only a failing random source gets here; a run id need not sort.
		return uuid.New()
	}
	return id
}

func realTicker(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTicker(d)
	return t.C, t.Stop
}

// Handler serves RoutePattern.
func (r *Runner) Handler() http.Handler { return http.HandlerFunc(r.serve) }

// CancelHandler serves CancelRoutePattern.
func (r *Runner) CancelHandler() http.Handler { return http.HandlerFunc(r.serveCancel) }

// Close stops accepting runs and waits for those in flight. They get until
// ctx ends to finish; after that they are canceled, which still persists them
// (as canceled), and Close waits for that too. Close returns when no run is
// left.
func (r *Runner) Close(ctx context.Context) error {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()

	done := make(chan struct{})
	go func() {
		r.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		r.cancel()
		<-done
	}
	return nil
}

// track makes a run cancellable. It happens before the run's goroutine starts,
// so that a client that has just been told the run's id can already stop it.
func (r *Runner) track(campaignID, runID uuid.UUID, cancel context.CancelFunc) {
	r.runMu.Lock()
	defer r.runMu.Unlock()
	r.running[campaignID] = activeRun{runID: runID, cancel: cancel}
}

// untrack forgets a run, but only if it is still the one tracked for its
// campaign: a run whose lease was taken over must not drop its successor.
func (r *Runner) untrack(campaignID, runID uuid.UUID) {
	r.runMu.Lock()
	defer r.runMu.Unlock()
	if cur, ok := r.running[campaignID]; ok && cur.runID == runID {
		delete(r.running, campaignID)
	}
}

// cancelRun stops the campaign's engine run, if this process has one, and
// returns its id. The run then ends the way a shutdown cancel does.
func (r *Runner) cancelRun(campaignID uuid.UUID) (runID uuid.UUID, ok bool) {
	r.runMu.Lock()
	cur, ok := r.running[campaignID]
	r.runMu.Unlock()
	if !ok {
		return uuid.UUID{}, false
	}
	cur.cancel()
	return cur.runID, true
}

// admit takes a run slot, or says why not. A slot is held until release.
func (r *Runner) admit() (reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return reasonShuttingDown
	}
	select {
	case r.sem <- struct{}{}:
	default:
		return reasonBusy
	}
	r.wg.Add(1)
	r.metrics.active.Inc()
	return ""
}

func (r *Runner) release() {
	r.metrics.active.Dec()
	<-r.sem
	r.wg.Done()
}
