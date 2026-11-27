package pacer_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"math"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/pacer"
)

const (
	sms   = domain.ChannelSMS
	email = domain.ChannelEmail

	// interval90 is the spacing at the default settings: a cap of 100 and 10%
	// headroom make a target of 90 per second, and 1 s / 90 = 11111.1 µs
	// rounds up to a whole microsecond, which is the resolution Postgres keeps.
	interval90 = 11112 * time.Microsecond
)

// sleeper is the injected Options.Sleep: it records every sleep and returns at
// once, optionally after running hook (which may touch the database or cancel
// a context, to model what happens while a worker waits for its slot).
type sleeper struct {
	mu    sync.Mutex
	slept []time.Duration
	hook  func(ctx context.Context, d time.Duration) error
}

func (s *sleeper) Sleep(ctx context.Context, d time.Duration) error {
	s.mu.Lock()
	s.slept = append(s.slept, d)
	hook := s.hook
	s.mu.Unlock()
	if hook != nil {
		return hook(ctx, d)
	}
	return nil
}

func (s *sleeper) durations() []time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]time.Duration(nil), s.slept...)
}

// env is a pacer on a freshly migrated database.
type env struct {
	t      *testing.T
	pool   *pgxpool.Pool
	reg    *prometheus.Registry
	sleeps *sleeper
	p      *pacer.Pacer
}

// newEnv builds the pacer with the sleeper injected and every jitter draw
// fixed at 0.5; tweak may change the options.
func newEnv(t *testing.T, tweak ...func(*pacer.Options)) *env {
	t.Helper()
	e := &env{t: t, pool: campaigntest.NewEnv(t).Pool, reg: prometheus.NewRegistry(), sleeps: &sleeper{}}
	o := pacer.Options{
		Pool:       e.pool,
		Sleep:      e.sleeps.Sleep,
		Rand:       func() float64 { return 0.5 },
		Registerer: e.reg,
	}
	for _, f := range tweak {
		f(&o)
	}
	p, err := pacer.New(o)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	e.p = p
	return e
}

func withHorizon(h time.Duration) func(*pacer.Options) {
	return func(o *pacer.Options) { o.Horizon = h }
}

// aheadBy moves ch's next_slot to d after the database's current time.
func (e *env) aheadBy(ch domain.Channel, d time.Duration) {
	e.t.Helper()
	_, err := e.pool.Exec(e.t.Context(),
		`UPDATE channel_throttle SET next_slot = clock_timestamp() + $2::bigint * interval '1 microsecond' WHERE channel = $1`,
		string(ch), d.Microseconds())
	if err != nil {
		e.t.Fatal(err)
	}
}

// state reads ch's two columns, with the database's current time. A column
// that is -infinity (never paused) reads as the Unix epoch, because pgx cannot
// scan an infinite timestamp into a time.Time.
func (e *env) state(ch domain.Channel) (nextSlot, pausedUntil, now time.Time) {
	e.t.Helper()
	err := e.pool.QueryRow(e.t.Context(),
		`SELECT GREATEST(next_slot, 'epoch'::timestamptz), GREATEST(paused_until, 'epoch'::timestamptz), clock_timestamp() FROM channel_throttle WHERE channel = $1`,
		string(ch)).Scan(&nextSlot, &pausedUntil, &now)
	if err != nil {
		e.t.Fatal(err)
	}
	return nextSlot, pausedUntil, now
}

// dbNow is the database's clock.
func (e *env) dbNow() time.Time {
	e.t.Helper()
	_, _, now := e.state(sms)
	return now
}

// pausedUntil is ch's paused_until (the Unix epoch while the channel has never
// been paused).
func (e *env) pausedUntil(ch domain.Channel) time.Time {
	e.t.Helper()
	_, p, _ := e.state(ch)
	return p
}

// acquire reserves one slot and fails the test if it is not granted.
func (e *env) acquire(ch domain.Channel) pacer.Acquisition {
	e.t.Helper()
	a, err := e.p.Acquire(e.t.Context(), ch)
	if err != nil {
		e.t.Fatalf("Acquire: %v", err)
	}
	if !a.Granted {
		e.t.Fatalf("slot not granted: %+v", a)
	}
	return a
}

func (e *env) metric(name string, labels map[string]string) float64 {
	e.t.Helper()
	return campaigntest.Metric(e.t, e.reg, name, labels)
}

func nan() float64 { return math.NaN() }

func prometheusRegistry() *prometheus.Registry { return prometheus.NewRegistry() }

func contains(s, sub string) bool { return strings.Contains(s, sub) }

// logBuffer is a goroutine-safe log sink.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func newLogger(w io.Writer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// waitUntilABackendWaitsOnALock returns once some request is blocked on a row
// lock, so a test can release the lock at exactly that moment without
// sleeping. It polls Postgres, which is cheap and bounded.
func (e *env) waitUntilABackendWaitsOnALock() {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(e.t.Context(), 10*time.Second)
	defer cancel()
	for {
		var n int
		err := e.pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&n)
		if err != nil {
			e.t.Fatalf("waiting for a blocked request: %v", err)
		}
		if n > 0 {
			return
		}
		runtime.Gosched()
	}
}
