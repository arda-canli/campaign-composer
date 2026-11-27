package reconciler_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"

	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/completer"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/reconciler"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/providerclient"
)

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// inflight counts the Get calls in progress across every fake that shares it,
// and the most there ever were at once.
type inflight struct {
	mu        sync.Mutex
	now, peak int
	// barrier, when positive, holds every call until that many are in progress
	// together, once. A bound that is too tight then shows up as a call that
	// never returns (the test's context ends it) instead of as a pass that
	// only happened to be sequential.
	barrier int
	open    chan struct{}
	once    sync.Once
}

func newInflight(barrier int) *inflight {
	return &inflight{barrier: barrier, open: make(chan struct{})}
}

func (f *inflight) enter(ctx context.Context) error {
	f.mu.Lock()
	f.now++
	f.peak = max(f.peak, f.now)
	if f.barrier > 0 && f.now >= f.barrier {
		f.once.Do(func() { close(f.open) })
	}
	f.mu.Unlock()
	if f.barrier == 0 {
		return nil
	}
	select {
	case <-f.open:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (f *inflight) leave() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now--
}

func (f *inflight) Peak() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.peak
}

// fakeProvider is one channel's messaging service: it answers Get from a table
// keyed by provider message id, and a message it has no answer for is a 404.
type fakeProvider struct {
	flight *inflight // optional
	// onGet, when set, runs at the start of every Get.
	onGet func()

	mu      sync.Mutex
	answers map[string]answer
	asked   []string
}

type answer struct {
	msg contract.Message
	err error
}

func newFake() *fakeProvider { return &fakeProvider{answers: map[string]answer{}} }

func (p *fakeProvider) Get(ctx context.Context, id string) (contract.Message, error) {
	if p.onGet != nil {
		p.onGet()
	}
	if p.flight != nil {
		defer p.flight.leave()
		if err := p.flight.enter(ctx); err != nil {
			return contract.Message{}, &providerclient.UnavailableError{Err: err}
		}
	}
	p.mu.Lock()
	p.asked = append(p.asked, id)
	a, ok := p.answers[id]
	p.mu.Unlock()
	if !ok {
		return contract.Message{}, &providerclient.RejectedError{Status: 404, Code: contract.CodeNotFound, Detail: "no such message"}
	}
	return a.msg, a.err
}

// report makes the provider say that the message reached status at updated.
func (p *fakeProvider) report(id, status string, updated time.Time, errorCode string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.answers[id] = answer{msg: contract.Message{ID: id, Status: status, ErrorCode: errorCode, UpdatedAt: updated}}
}

// fail makes every question about id end in err.
func (p *fakeProvider) fail(id string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.answers[id] = answer{err: err}
}

func (p *fakeProvider) askedIDs() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.asked)
}

// harness is a migrated campaign database, a worker on a fake clock and one
// fake provider per channel.
type harness struct {
	env        campaigntest.Env
	reg        *prometheus.Registry
	sms, email *fakeProvider
	logs       *bytes.Buffer
	worker     *reconciler.Worker
}

// newHarness builds the worker with the defaults plus whatever tune changes.
func newHarness(t *testing.T, tune func(*reconciler.Options)) *harness {
	t.Helper()
	h := &harness{
		env: campaigntest.NewEnv(t), reg: prometheus.NewRegistry(),
		sms: newFake(), email: newFake(), logs: &bytes.Buffer{},
	}
	o := reconciler.Options{
		Store:      h.env.Store,
		Providers:  map[domain.Channel]reconciler.Provider{domain.ChannelSMS: h.sms, domain.ChannelEmail: h.email},
		Clock:      h.env.Clock,
		Log:        slog.New(slog.NewTextHandler(h.logs, nil)),
		Registerer: h.reg,
	}
	if tune != nil {
		tune(&o)
	}
	w, err := reconciler.NewWorker(o)
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	h.worker = w
	return h
}

func (h *harness) provider(ch domain.Channel) *fakeProvider {
	if ch == domain.ChannelSMS {
		return h.sms
	}
	return h.email
}

// stuck inserts message n of the campaign as one the provider accepted the
// given time before the clock's now, and returns it with its provider id.
func (h *harness) stuck(t *testing.T, c domain.Campaign, n uint, ch domain.Channel, age time.Duration) (domain.Message, string) {
	t.Helper()
	m := campaigntest.Message(c.ID, n, ch, domain.StateQueued)
	providerID := string(ch) + "_" + m.ID.String()
	h.env.Accept(t, m, providerID, h.env.Clock.Now().Add(-age))
	return m, providerID
}

// run is one run of the job.
func (h *harness) run(t *testing.T) error {
	t.Helper()
	return h.worker.Work(t.Context(), &river.Job[reconciler.ReconcileArgs]{})
}

func (h *harness) checked(t *testing.T, ch domain.Channel, result string) float64 {
	t.Helper()
	return campaigntest.Metric(t, h.reg, "reconcile_checked_total", map[string]string{"channel": string(ch), "result": result})
}

func (h *harness) stuckGauge(t *testing.T, ch domain.Channel) float64 {
	t.Helper()
	return campaigntest.Metric(t, h.reg, "reconcile_stuck", map[string]string{"channel": string(ch)})
}

func (h *harness) message(t *testing.T, id uuid.UUID) domain.Message {
	t.Helper()
	m, err := h.env.Store.GetMessage(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// eventRow is one row of delivery_events.
type eventRow struct {
	MessageID                uuid.UUID
	Status, ProviderID, Kind string
	ErrorCode                *string
	OccurredAt               time.Time
}

func (h *harness) events(t *testing.T) map[string]eventRow {
	t.Helper()
	rows, err := h.env.Pool.Query(t.Context(), `SELECT event_id, message_id, status, provider_message_id, error_code, occurred_at, outcome FROM delivery_events`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]eventRow{}
	for rows.Next() {
		var id string
		var r eventRow
		if err := rows.Scan(&id, &r.MessageID, &r.Status, &r.ProviderID, &r.ErrorCode, &r.OccurredAt, &r.Kind); err != nil {
			t.Fatal(err)
		}
		r.OccurredAt = r.OccurredAt.UTC()
		got[id] = r
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return got
}

// listedStore answers StuckAccepted from fixed lists, as a store would that
// listed the messages before another process got to them.
type listedStore struct {
	reconciler.Store
	lists map[domain.Channel][]store.StuckMessage
}

func (s listedStore) StuckAccepted(_ context.Context, ch domain.Channel, _ time.Time, _ int) ([]store.StuckMessage, error) {
	return s.lists[ch], nil
}

// failingStore fails the calls it is given an error for.
type failingStore struct {
	reconciler.Store
	listErr, applyErr, markErr error
}

func (s failingStore) MarkReconcileChecked(ctx context.Context, ids []uuid.UUID, at time.Time) error {
	if s.markErr != nil {
		return s.markErr
	}
	return s.Store.MarkReconcileChecked(ctx, ids, at)
}

// recordingStore remembers every call to MarkReconcileChecked.
type recordingStore struct {
	reconciler.Store
	mu    sync.Mutex
	marks [][]uuid.UUID
}

func (s *recordingStore) MarkReconcileChecked(ctx context.Context, ids []uuid.UUID, at time.Time) error {
	s.mu.Lock()
	s.marks = append(s.marks, slices.Clone(ids))
	s.mu.Unlock()
	return s.Store.MarkReconcileChecked(ctx, ids, at)
}

func (s *recordingStore) calls() [][]uuid.UUID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.marks)
}

func (s failingStore) StuckAccepted(ctx context.Context, ch domain.Channel, before time.Time, limit int) ([]store.StuckMessage, error) {
	if s.listErr != nil {
		return nil, s.listErr
	}
	return s.Store.StuckAccepted(ctx, ch, before, limit)
}

func (s failingStore) ApplyDeliveryEvent(ctx context.Context, ev store.DeliveryEvent) (store.ApplyResult, error) {
	if s.applyErr != nil {
		return "", s.applyErr
	}
	return s.Store.ApplyDeliveryEvent(ctx, ev)
}

// newHarnessOn is a second worker over the same database and fakes as h, with
// its own metrics and log, for a test that needs the store or options changed
// after the data is set up.
func newHarnessOn(t *testing.T, h *harness, tune func(*reconciler.Options)) *harness {
	t.Helper()
	other := &harness{env: h.env, reg: prometheus.NewRegistry(), sms: h.sms, email: h.email, logs: &bytes.Buffer{}}
	o := reconciler.Options{
		Store:      h.env.Store,
		Providers:  map[domain.Channel]reconciler.Provider{domain.ChannelSMS: h.sms, domain.ChannelEmail: h.email},
		Clock:      h.env.Clock,
		Log:        slog.New(slog.NewTextHandler(other.logs, nil)),
		Registerer: other.reg,
	}
	tune(&o)
	w, err := reconciler.NewWorker(o)
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	other.worker = w
	return other
}

// seedAccepted inserts messages first to last (inclusive) of the campaign on ch
// as accepted ones, the nth accepted n seconds after base, each under the
// provider id ch_<message id>, and returns those ids in order of n.
func (h *harness) seedAccepted(t *testing.T, c domain.Campaign, ch domain.Channel, first, last uint, base time.Time) []string {
	t.Helper()
	var msgs []domain.Message
	var ids []uuid.UUID
	var providerIDs []string
	var accepted []time.Time
	for n := first; n <= last; n++ {
		m := campaigntest.Message(c.ID, n, ch, domain.StateAccepted)
		msgs = append(msgs, m)
		ids = append(ids, m.ID)
		providerIDs = append(providerIDs, string(ch)+"_"+m.ID.String())
		accepted = append(accepted, base.Add(time.Duration(n)*time.Second))
	}
	h.env.Insert(t, msgs...)
	if _, err := h.env.Pool.Exec(t.Context(), `
		UPDATE messages m SET provider_message_id = t.p, accepted_at = t.a
		  FROM unnest($1::uuid[], $2::text[], $3::timestamptz[]) AS t(id, p, a) WHERE m.id = t.id`,
		ids, providerIDs, accepted); err != nil {
		t.Fatal(err)
	}
	return providerIDs
}

// checkedAt is the message's reconcile_checked_at, nil when never stamped.
func (h *harness) checkedAt(t *testing.T, id uuid.UUID) *time.Time {
	t.Helper()
	var at *time.Time
	if err := h.env.Pool.QueryRow(t.Context(), `SELECT reconcile_checked_at FROM messages WHERE id = $1`, id).Scan(&at); err != nil {
		t.Fatal(err)
	}
	if at != nil {
		u := at.UTC()
		at = &u
	}
	return at
}

// sweep runs the completion sweep once.
func (h *harness) sweep(t *testing.T) {
	t.Helper()
	w, err := completer.NewWorker(h.env.Store, discard(), prometheus.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Work(t.Context(), &river.Job[completer.CompleteArgs]{}); err != nil {
		t.Fatalf("completion sweep: %v", err)
	}
}

func (h *harness) campaignStatus(t *testing.T, id uuid.UUID) domain.CampaignStatus {
	t.Helper()
	got, err := h.env.Store.GetCampaign(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return got.Status
}

// errorLines is how many ERROR lines the worker's log holds.
func (h *harness) errorLines() int { return strings.Count(h.logs.String(), "level=ERROR") }
