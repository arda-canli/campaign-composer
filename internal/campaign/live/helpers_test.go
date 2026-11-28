package live_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"
	"go.uber.org/goleak"

	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/live"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

const (
	sms   = domain.ChannelSMS
	email = domain.ChannelEmail

	// The three tick periods differ, so the fake tickers can tell the hub's
	// debounce, heartbeat and keep-alive apart by the duration asked for.
	debounce  = 250 * time.Millisecond
	heartbeat = 2 * time.Second
	keepAlive = 15 * time.Second

	// waitFor bounds every wait for something the hub does on its own. A
	// healthy run takes milliseconds.
	waitFor = 15 * time.Second
)

// leakCheck fails the test if it leaves goroutines behind. It is registered
// as a cleanup so that it runs after every other cleanup: the pool, the
// servers and the hub have all been shut down by then.
func leakCheck(t *testing.T) {
	t.Helper()
	before := goleak.IgnoreCurrent()
	t.Cleanup(func() { goleak.VerifyNone(t, before) })
}

// deadline is a context that ends when a wait should give up.
func deadline(t testing.TB) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), waitFor)
	t.Cleanup(cancel)
	return ctx
}

// tickers are the injected Options.Ticker: one channel per period, shared by
// the hub and the test, so the test fires a tick by sending on it. The channel
// is unbuffered, so a send completes only when the hub has taken the tick.
type tickers struct {
	mu    sync.Mutex
	chans map[time.Duration]chan time.Time
}

func (k *tickers) ch(d time.Duration) chan time.Time {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.chans == nil {
		k.chans = map[time.Duration]chan time.Time{}
	}
	c, ok := k.chans[d]
	if !ok {
		c = make(chan time.Time)
		k.chans[d] = c
	}
	return c
}

// New is the Options.Ticker.
func (k *tickers) New(d time.Duration) (<-chan time.Time, func()) {
	return k.ch(d), func() {}
}

// fire delivers one tick of period d.
func (k *tickers) fire(t testing.TB, d time.Duration) {
	t.Helper()
	ctx := deadline(t)
	select {
	case k.ch(d) <- time.Time{}:
	case <-ctx.Done():
		t.Fatalf("the hub never took a tick of %v", d)
	}
}

// settle fires the debounce tick twice. The hub handles ticks one at a time
// and a send completes when the hub receives it, so when the second send
// returns the first tick's reads and pushes are all done. The second tick
// itself finds nothing dirty and does nothing.
func (k *tickers) settle(t testing.TB) {
	t.Helper()
	k.fire(t, debounce)
	k.fire(t, debounce)
}

// countingStore counts the reads the hub makes.
type countingStore struct {
	live.Store
	campaigns, counts atomic.Int64

	mu       sync.Mutex
	failures int
}

// failNext makes the next n CountsByState calls fail.
func (s *countingStore) failNext(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failures = n
}

func (s *countingStore) GetCampaign(ctx context.Context, id uuid.UUID) (domain.Campaign, error) {
	s.campaigns.Add(1)
	return s.Store.GetCampaign(ctx, id)
}

func (s *countingStore) CountsByState(ctx context.Context, id uuid.UUID) (domain.Counts, error) {
	s.counts.Add(1)
	s.mu.Lock()
	fail := s.failures > 0
	if fail {
		s.failures--
	}
	s.mu.Unlock()
	if fail {
		return nil, errors.New("counts unavailable")
	}
	return s.Store.CountsByState(ctx, id)
}

// reads is the number of snapshots read, with a check that the two queries
// of one snapshot always go together.
func (s *countingStore) reads(t testing.TB) int64 {
	t.Helper()
	c, n := s.campaigns.Load(), s.counts.Load()
	if c != n {
		t.Fatalf("GetCampaign was called %d times and CountsByState %d times: a snapshot is one of each", c, n)
	}
	return c
}

// gate is the injected Options.Sleep: every wait before a reconnect parks
// until the test lets it through, so the test decides when the hub tries
// again.
type gate struct {
	asked   chan time.Duration
	release chan struct{}
}

func newGate() *gate {
	return &gate{asked: make(chan time.Duration, 16), release: make(chan struct{})}
}

func (g *gate) sleep(ctx context.Context, d time.Duration) error {
	select {
	case g.asked <- d:
	default:
	}
	select {
	case <-g.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// env is a hub on a freshly migrated database, with the clock, the tickers and
// the metrics under the test's control.
type env struct {
	campaigntest.Env
	t     *testing.T
	Hub   *live.Hub
	Reg   *prometheus.Registry
	Tick  *tickers
	Reads *countingStore
	Gate  *gate
	opts  live.Options
	done  chan error
}

func discardLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// newEnv builds the hub; tweak may change the options before it is built.
// The hub is not running yet: see start.
func newEnv(t *testing.T, tweak ...func(*live.Options)) *env {
	t.Helper()
	base := campaigntest.NewEnv(t)
	e := &env{
		Env: base, t: t, Reg: prometheus.NewRegistry(), Tick: &tickers{}, Gate: newGate(),
		Reads: &countingStore{Store: base.Store},
	}
	e.opts = live.Options{
		Pool: base.Pool, Store: e.Reads, Clock: base.Clock,
		Debounce: debounce, Heartbeat: heartbeat, KeepAlive: keepAlive,
		Ticker: e.Tick.New, Sleep: e.Gate.sleep,
		Log: discardLog(), Registerer: e.Reg,
	}
	for _, f := range tweak {
		f(&e.opts)
	}
	hub, err := live.NewHub(e.opts)
	if err != nil {
		t.Fatalf("NewHub: %v", err)
	}
	e.Hub = hub
	return e
}

// start runs the hub until the test ends and waits for Run to return then.
func (e *env) start() context.CancelFunc {
	e.t.Helper()
	ctx, cancel := context.WithCancel(e.t.Context())
	e.done = make(chan error, 1)
	go func() { e.done <- e.Hub.Run(ctx) }()
	e.t.Cleanup(func() {
		cancel()
		select {
		case err := <-e.done:
			if err != nil {
				e.t.Errorf("Run returned %v after its context ended, want nil", err)
			}
		case <-time.After(waitFor):
			e.t.Error("Run did not return after its context ended")
		}
	})
	return cancel
}

// listening waits until the hub holds its LISTEN connection.
func (e *env) listening() {
	e.t.Helper()
	e.waitMetric("live_listening", nil, 1)
}

// waitMetric blocks, yielding the processor, until the metric reaches at
// least want. The hub is already running, so this ends as soon as the
// scheduler has run it; there is no sleep.
func (e *env) waitMetric(name string, labels map[string]string, want float64) {
	e.t.Helper()
	ctx := deadline(e.t)
	for campaigntest.Metric(e.t, e.Reg, name, labels) < want {
		if ctx.Err() != nil {
			e.t.Fatalf("%s%v never reached %v (is %v)", name, labels, want, campaigntest.Metric(e.t, e.Reg, name, labels))
		}
		runtime.Gosched()
	}
}

func (e *env) metric(name string, labels map[string]string) float64 {
	e.t.Helper()
	return campaigntest.Metric(e.t, e.Reg, name, labels)
}

// notify sends a NOTIFY on the campaign_events channel, as the store does.
func (e *env) notify(id uuid.UUID) {
	e.t.Helper()
	if _, err := e.Pool.Exec(e.t.Context(), `SELECT pg_notify($1, $2)`, store.CampaignEventsChannel, id.String()); err != nil {
		e.t.Fatalf("notify: %v", err)
	}
}

// move changes the state of message n of the campaign directly in the table,
// without a notification: what the send worker does.
func (e *env) move(campaignID uuid.UUID, n uint, ch domain.Channel, to domain.MessageState) {
	e.t.Helper()
	id := campaigntest.Message(campaignID, n, ch, domain.StateQueued).ID
	tag, err := e.Pool.Exec(e.t.Context(), `UPDATE messages SET state = $2 WHERE id = $1`, id, string(to))
	if err != nil || tag.RowsAffected() != 1 {
		e.t.Fatalf("move message %d to %s: rows=%d err=%v", n, to, tag.RowsAffected(), err)
	}
}

// campaignWith returns a sending campaign n with one queued message per given
// channel, numbered from 1 in order.
func (e *env) campaignWith(n uint, channels ...domain.Channel) domain.Campaign {
	e.t.Helper()
	c := e.SendingCampaign(e.t, n)
	var msgs []domain.Message
	for i, ch := range channels {
		msgs = append(msgs, campaigntest.Message(c.ID, uint(i+1), ch, domain.StateQueued))
	}
	e.Insert(e.t, msgs...)
	return c
}

// subscribe subscribes and arranges for the subscription to end with the test.
func (e *env) subscribe(id uuid.UUID) (<-chan live.Snapshot, func()) {
	e.t.Helper()
	ch, unsub, err := e.Hub.Subscribe(e.t.Context(), id)
	if err != nil {
		e.t.Fatalf("Subscribe: %v", err)
	}
	e.t.Cleanup(unsub)
	return ch, unsub
}

// recv returns the next snapshot, or fails if none comes.
func recv(t testing.TB, ch <-chan live.Snapshot) live.Snapshot {
	t.Helper()
	ctx := deadline(t)
	select {
	case s, ok := <-ch:
		if !ok {
			t.Fatal("the subscription ended while a snapshot was expected")
		}
		return s
	case <-ctx.Done():
		t.Fatal("no snapshot arrived")
		return live.Snapshot{}
	}
}

// requireQuiet fails if a snapshot is waiting. Call it only after something
// that makes sure the hub has finished (see tickers.settle).
func requireQuiet(t testing.TB, ch <-chan live.Snapshot) {
	t.Helper()
	select {
	case s, ok := <-ch:
		if ok {
			t.Fatalf("an unexpected snapshot arrived: %+v", s)
		}
		t.Fatal("the subscription ended unexpectedly")
	default:
	}
}

// count returns the number of messages in one channel and state.
func count(s live.Snapshot, ch domain.Channel, state domain.MessageState) int {
	return s.Counts[ch][state]
}

// waitGauge blocks, yielding the processor, until the metric equals want
// exactly: unlike waitMetric it also waits for a value to come down.
func (e *env) waitGauge(name string, want float64) {
	e.t.Helper()
	ctx := deadline(e.t)
	for campaigntest.Metric(e.t, e.Reg, name, nil) != want {
		if ctx.Err() != nil {
			e.t.Fatalf("%s never became %v (is %v)", name, want, campaigntest.Metric(e.t, e.Reg, name, nil))
		}
		runtime.Gosched()
	}
}

// asking waits until the hub is parked in a backoff sleep and returns how long
// it asked to sleep.
func (g *gate) asking(t testing.TB) time.Duration {
	t.Helper()
	ctx := deadline(t)
	select {
	case d := <-g.asked:
		return d
	case <-ctx.Done():
		t.Fatal("the hub never started a backoff wait")
		return 0
	}
}

// let ends one backoff sleep.
func (g *gate) let(t testing.TB) {
	t.Helper()
	ctx := deadline(t)
	select {
	case g.release <- struct{}{}:
	case <-ctx.Done():
		t.Fatal("no backoff wait was waiting to be let through")
	}
}

// campaignIn returns a campaign n that has been taken to status through the
// store's own transitions, with one queued sms message.
func (e *env) campaignIn(n uint, status domain.CampaignStatus) domain.Campaign {
	e.t.Helper()
	return e.campaignWithCopyIn(n, status)
}

// campaignWithCopyIn is campaignIn for a campaign that has copy for the given
// channels, which is what makes them its enabled channels.
func (e *env) campaignWithCopyIn(n uint, status domain.CampaignStatus, channels ...domain.Channel) domain.Campaign {
	e.t.Helper()
	path := map[domain.CampaignStatus][]domain.CampaignStatus{
		domain.StatusDraft:     {},
		domain.StatusScheduled: {domain.StatusScheduled},
		domain.StatusApproving: {domain.StatusApproving},
		domain.StatusSending:   {domain.StatusApproving, domain.StatusSending},
		domain.StatusCompleted: {domain.StatusApproving, domain.StatusSending, domain.StatusCompleted},
		domain.StatusFailed:    {domain.StatusApproving, domain.StatusFailed},
	}[status]
	c := domain.Campaign{ID: campaigntest.SeqID(n), Name: "campaign", Brief: "a brief"}
	for _, ch := range channels {
		if ch == sms {
			c.SMSBody = "Hi {{first_name}}"
		} else {
			c.EmailSubject, c.EmailBody = "Subject", "Body"
		}
	}
	if err := e.Store.CreateCampaign(e.t.Context(), c); err != nil {
		e.t.Fatalf("CreateCampaign: %v", err)
	}
	from := domain.StatusDraft
	for _, next := range path {
		patch := domain.CampaignPatch{}
		if next == domain.StatusFailed {
			reason := "audience export failed"
			patch.FailureReason = &reason
		}
		err := e.Store.InTx(e.t.Context(), func(tx pgx.Tx) error {
			return e.Store.TransitionCampaign(e.t.Context(), tx, c.ID, from, next, patch)
		})
		if err != nil {
			e.t.Fatalf("transition campaign %d to %s: %v", n, next, err)
		}
		from = next
	}
	e.Insert(e.t, campaigntest.Message(c.ID, 1, sms, domain.StateQueued))
	return c
}
