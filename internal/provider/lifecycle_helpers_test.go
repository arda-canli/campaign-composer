package provider_test

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/logging"
	"github.com/arda-canli/campaign-composer/internal/platform/service/servicetest"
	"github.com/arda-canli/campaign-composer/internal/provider"
)

// lifecycleStart is the fake clock's starting time in the lifecycle tests.
var lifecycleStart = time.Date(2026, 11, 26, 9, 30, 0, 0, time.UTC)

// lifecycleBase is everything a lifecycle test needs except a database, so
// tests that fake the store (and check for leaked goroutines) can avoid the
// connection pool.
type lifecycleBase struct {
	clk  *clock.Fake
	reg  *prometheus.Registry
	m    *provider.LifecycleMetrics
	logs *servicetest.Buffer
	log  *slog.Logger
}

func newLifecycleBase(ch contract.Channel) *lifecycleBase {
	logs := &servicetest.Buffer{}
	reg := prometheus.NewRegistry()
	return &lifecycleBase{
		clk:  clock.NewFake(lifecycleStart),
		reg:  reg,
		m:    provider.NewLifecycleMetrics(reg, ch),
		logs: logs,
		log:  logging.New(logs, logging.Options{Level: slog.LevelDebug, Format: "json"}),
	}
}

// lifecycleFixture adds a migrated database.
type lifecycleFixture struct {
	*lifecycleBase
	store *provider.PostgresStore
	pool  *pgxpool.Pool
}

func newLifecycleFixture(t *testing.T, ch contract.Channel) *lifecycleFixture {
	t.Helper()
	store, pool := newStore(t)
	return &lifecycleFixture{lifecycleBase: newLifecycleBase(ch), store: store, pool: pool}
}

// planned is a message accepted with a plan.
type planned struct {
	id, key  string
	channel  contract.Channel
	status   string // planned final status
	errCode  string
	dueAfter time.Duration // next_transition_at relative to the fixture clock
}

// insert stores m as the service would have on accept.
func (f *lifecycleFixture) insert(t *testing.T, m planned) {
	t.Helper()
	rec := sampleRecord(m.id, m.key)
	if m.channel != "" {
		rec.Channel = m.channel
	}
	rec.AcceptedAt = f.clk.Now()
	rec.UpdatedAt = rec.AcceptedAt
	rec.PlannedStatus = m.status
	if rec.PlannedStatus == "" {
		rec.PlannedStatus = contract.StatusDelivered
	}
	rec.PlannedErrorCode = m.errCode
	rec.NextTransitionAt = f.clk.Now().Add(m.dueAfter)
	if _, created, err := f.store.Insert(t.Context(), rec); err != nil || !created {
		t.Fatalf("insert %s: created=%v err=%v", m.id, created, err)
	}
}

// insertMany adds n due messages in one statement; per-row Insert calls would
// dominate the runtime of the concurrency tests.
func (f *lifecycleFixture) insertMany(t *testing.T, ch contract.Channel, n int, dueAfter time.Duration) {
	t.Helper()
	_, err := f.pool.Exec(t.Context(), `
		INSERT INTO provider_messages
		  (id, channel, idempotency_key, request_hash, recipient, payload, status, response,
		   accepted_at, updated_at, planned_status, next_transition_at)
		SELECT $1 || '_' || g, $1, 'key-' || g, '\x00', 'r', '{}', 'accepted', '{}',
		       $2, $2, 'delivered', $2::timestamptz + $3::interval
		FROM generate_series(1, $4) AS g`,
		string(ch), f.clk.Now(), fmt.Sprintf("%d microseconds", dueAfter.Microseconds()), n)
	if err != nil {
		t.Fatalf("insertMany: %v", err)
	}
}

// row is the lifecycle state of one message.
type row struct {
	Status, ErrorCode string
	NextTransitionAt  *time.Time
	UpdatedAt         time.Time
	CallbackState     string
	CallbackAttempts  int
	CallbackDueAt     *time.Time
	CallbackLastError *string
}

func (f *lifecycleFixture) row(t *testing.T, id string) row {
	t.Helper()
	var r row
	var code *string
	err := f.pool.QueryRow(t.Context(), `
		SELECT status, error_code, next_transition_at, updated_at,
		       callback_state, callback_attempts, callback_due_at, callback_last_error
		FROM provider_messages WHERE id = $1`, id).Scan(
		&r.Status, &code, &r.NextTransitionAt, &r.UpdatedAt,
		&r.CallbackState, &r.CallbackAttempts, &r.CallbackDueAt, &r.CallbackLastError)
	if err != nil {
		t.Fatalf("row %s: %v", id, err)
	}
	if code != nil {
		r.ErrorCode = *code
	}
	r.UpdatedAt = r.UpdatedAt.UTC()
	return r
}

// metric returns the value of the sample of name whose labels include want:
// a counter's or gauge's value, or a histogram's observation count. A metric
// that has no such sample reads as 0.
func metric(t *testing.T, reg *prometheus.Registry, name string, want map[string]string) float64 {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, fam := range families {
		if fam.GetName() != name {
			continue
		}
	samples:
		for _, m := range fam.GetMetric() {
			have := map[string]string{}
			for _, l := range m.GetLabel() {
				have[l.GetName()] = l.GetValue()
			}
			for k, v := range want {
				if have[k] != v {
					continue samples
				}
			}
			switch {
			case m.GetCounter() != nil:
				return m.GetCounter().GetValue()
			case m.GetGauge() != nil:
				return m.GetGauge().GetValue()
			case m.GetHistogram() != nil:
				return float64(m.GetHistogram().GetSampleCount())
			}
		}
	}
	return 0
}

// histogramSum returns the sum of the observations of the (single) histogram
// called name.
func histogramSum(t *testing.T, reg *prometheus.Registry, name string) float64 {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, fam := range families {
		if fam.GetName() == name && len(fam.GetMetric()) > 0 {
			return fam.GetMetric()[0].GetHistogram().GetSampleSum()
		}
	}
	return 0
}

// recordingStore wraps a TransitionStore and remembers every message id it
// advanced, so tests can prove no row was advanced twice.
type recordingStore struct {
	provider.TransitionStore
	mu  sync.Mutex
	ids []string
}

func (s *recordingStore) Advance(ctx context.Context, ch contract.Channel, now time.Time, limit int) ([]provider.Transition, error) {
	moved, err := s.TransitionStore.Advance(ctx, ch, now, limit)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range moved {
		s.ids = append(s.ids, m.ID)
	}
	return moved, err
}
