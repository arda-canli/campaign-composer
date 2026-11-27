package sender_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/arda-canli/campaign-composer/internal/campaign"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/pacer"
	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
	"github.com/arda-canli/campaign-composer/internal/campaign/sender"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/logging"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres/pgtest"
	"github.com/arda-canli/campaign-composer/internal/platform/retry"
	"github.com/arda-canli/campaign-composer/internal/providerclient"
)

var epoch = time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

// The copy the fixture's campaign carries. The first name is the only
// variable, and "Merhaba" is its fallback (content.DefaultVars).
const (
	smsTemplate     = "Selam {{first_name}}, sepetindeki ürünler seni bekliyor: %30 indirim!"
	subjectTemplate = "{{first_name}}, sepetinde %30 indirim seni bekliyor"
	bodyTemplate    = "Merhaba {{first_name}},\n\nSepetindeki ürünlere %30 indirim."

	rawPhone = "+905551234567"
	rawEmail = "elif.kaya@example.com"
)

// logBuf is a goroutine-safe log sink.
type logBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// records parses every JSON log line.
func (l *logBuf) records(t *testing.T) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(l.String()), "\n") {
		if line == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("log line is not JSON: %q: %v", line, err)
		}
		out = append(out, rec)
	}
	return out
}

// withOutcome returns the log records carrying outcome=outcome.
func (l *logBuf) withOutcome(t *testing.T, outcome string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, rec := range l.records(t) {
		if rec["outcome"] == outcome {
			out = append(out, rec)
		}
	}
	return out
}

// stepKind says how the fake provider answers one call.
type stepKind int

const (
	accept stepKind = iota
	// acceptThenUnavailable records the acceptance and then answers 503, the
	// "ack lost" fault: the provider has the message, the sender does not
	// know it.
	acceptThenUnavailable
	unavailable
	rateLimited
	rejected
	// notSent is a dial that failed: nothing reached the service.
	notSent
)

type step struct {
	kind       stepKind
	retryAfter time.Duration
	status     int
	code       string
	detail     string
}

type providerCall struct {
	key string
	req contract.SendRequest
	// at is when the call arrived, on the real clock (monotonic), for the
	// rate tests.
	at time.Time
}

// fakeProvider is a messaging service that keeps what a real one keeps: one
// acceptance per Idempotency-Key, and a replay flag on repeats. plan decides,
// per call, how it answers; the default is to accept.
type fakeProvider struct {
	prefix string
	plan   func(call int, key string) step
	// onSend runs inside every call, before the answer is decided.
	onSend func(ctx context.Context, key string)

	mu      sync.Mutex
	calls   []providerCall
	ids     map[string]string
	accepts map[string]int
}

func newFakeProvider(prefix string, steps ...step) *fakeProvider {
	return &fakeProvider{
		prefix: prefix,
		ids:    map[string]string{}, accepts: map[string]int{},
		plan: func(call int, _ string) step {
			if call <= len(steps) {
				return steps[call-1]
			}
			return step{kind: accept}
		},
	}
}

func (p *fakeProvider) Send(ctx context.Context, key string, req contract.SendRequest) (providerclient.Result, error) {
	p.mu.Lock()
	p.calls = append(p.calls, providerCall{key: key, req: req, at: time.Now()})
	st := p.plan(len(p.calls), key)
	hook := p.onSend
	p.mu.Unlock()
	if hook != nil {
		hook(ctx, key)
	}

	switch st.kind {
	case unavailable:
		return providerclient.Result{}, &providerclient.UnavailableError{Status: 503}
	case notSent:
		return providerclient.Result{}, &providerclient.NotSentError{Err: errors.New("dial tcp: connection refused")}
	case rateLimited:
		return providerclient.Result{}, &providerclient.RateLimitedError{RetryAfter: st.retryAfter}
	case rejected:
		return providerclient.Result{}, &providerclient.RejectedError{Status: st.status, Code: st.code, Detail: st.detail}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	id, seen := p.ids[key]
	if !seen {
		id = fmt.Sprintf("%s_%d", p.prefix, len(p.ids)+1)
		p.ids[key] = id
		p.accepts[key]++
	}
	if st.kind == acceptThenUnavailable {
		return providerclient.Result{}, &providerclient.UnavailableError{Status: 503}
	}
	return providerclient.Result{ID: id, Status: contract.StatusAccepted, HTTPStatus: 202, Replayed: seen, AcceptedAt: epoch.Add(time.Second)}, nil
}

func (p *fakeProvider) callLog() []providerCall {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]providerCall(nil), p.calls...)
}

func (p *fakeProvider) callCount() int { return len(p.callLog()) }

// arrivals are the times of every call, oldest first.
func (p *fakeProvider) arrivals() []time.Time {
	calls := p.callLog()
	at := make([]time.Time, len(calls))
	for i, c := range calls {
		at[i] = c.at
	}
	slices.SortFunc(at, func(a, b time.Time) int { return a.Compare(b) })
	return at
}

// acceptancesOf is how many times the provider newly accepted key.
func (p *fakeProvider) acceptancesOf(key string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.accepts[key]
}

// fakeCRM is the consent check. It consents to everyone except the customers
// in revoked, and records every call.
type fakeCRM struct {
	mu      sync.Mutex
	revoked map[uuid.UUID]bool
	err     error
	calls   []consentCall
	// onCall runs inside every call, before it answers.
	onCall func()
}

func (c *fakeCRM) ConsentedIDs(_ context.Context, channel string, ids []uuid.UUID) ([]uuid.UUID, error) {
	if c.onCall != nil {
		c.onCall()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, consentCall{channel: channel, ids: append([]uuid.UUID(nil), ids...)})
	if c.err != nil {
		return nil, c.err
	}
	var out []uuid.UUID
	for _, id := range ids {
		if !c.revoked[id] {
			out = append(out, id)
		}
	}
	return out, nil
}

func (c *fakeCRM) callCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.calls)
}

func (c *fakeCRM) setErr(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.err = err
}

func (c *fakeCRM) revoke(id uuid.UUID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.revoked[id] = true
}

// immediate is a BatchOptions.After whose window has always already ended, so
// a batcher flushes as soon as its first customer joins.
func immediate(time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	ch <- time.Time{}
	return ch
}

// pause is one call to Pacer.Pause.
type pause struct {
	channel domain.Channel
	d       time.Duration
	// ctxErr is the context's error at the time of the call: a pause must not
	// be lost because the job's own context has ended.
	ctxErr error
}

// waitAnswer is one scripted answer of fakePacer.Wait: a go-ahead whose slot
// was lateness late at the (fake) second look, or a snooze, or an error.
type waitAnswer struct {
	lateness time.Duration
	snooze   time.Duration
	err      error
}

// fakePacer answers Wait from a script and records the channels it saw and the
// pauses it was asked for. Once the script is used up it answers with snooze
// and err; a go-ahead then carries a slot that is never late, unless clk is set,
// which stamps each slot's re-read with the fake clock so a test can make it
// late by advancing that clock.
type fakePacer struct {
	mu       sync.Mutex
	snooze   time.Duration
	err      error
	script   []waitAnswer
	clk      clock.Clock
	stamps   []time.Time // the local time of each go-ahead's second look
	channel  []domain.Channel
	pauses   []pause
	pauseErr error
}

func (p *fakePacer) Pause(ctx context.Context, ch domain.Channel, d time.Duration) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pauses = append(p.pauses, pause{ch, d, ctx.Err()})
	return p.pauseErr
}

func (p *fakePacer) pausesSeen() []pause {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]pause(nil), p.pauses...)
}

func (p *fakePacer) Wait(_ context.Context, ch domain.Channel) (pacer.Slot, time.Duration, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.channel = append(p.channel, ch)
	ans := waitAnswer{snooze: p.snooze, err: p.err}
	if len(p.script) > 0 {
		ans, p.script = p.script[0], p.script[1:]
	}
	if ans.err != nil || ans.snooze > 0 || p.clk == nil {
		return pacer.Slot{}, ans.snooze, ans.err
	}
	at := p.clk.Now()
	p.stamps = append(p.stamps, at)
	return pacer.NewSlot(ans.lateness, at, pacer.DefaultLateTolerance), 0, nil
}

func (p *fakePacer) calls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.channel)
}

// half is the injected randomness: every jitter draw is 0.5, so delays are
// exactly half the exponential value.
func half() float64 { return 0.5 }

func testPolicy() retry.Policy {
	return retry.Policy{Base: time.Second, Multiplier: 2, Max: time.Minute, Jitter: retry.FullJitter, Rand: half}
}

// fixture is a worker on a real campaign database with fake services around
// it.
type fixture struct {
	t        *testing.T
	pool     *pgxpool.Pool
	store    *store.Store
	clock    *clock.Fake
	campaign domain.Campaign
	sms      *fakeProvider
	email    *fakeProvider
	crm      *fakeCRM
	reg      *prometheus.Registry
	logs     *logBuf
	worker   *sender.Worker
}

// fixtureConfig lets a test change what the fixture builds before it builds it.
type fixtureConfig struct {
	campaign domain.Campaign
	options  func(f *fixture, o *sender.Options)
}

type fixtureOpt func(*fixtureConfig)

func withCampaignText(sms, subject, body string) fixtureOpt {
	return func(c *fixtureConfig) {
		c.campaign.SMSBody, c.campaign.EmailSubject, c.campaign.EmailBody = sms, subject, body
	}
}

func withOptions(fn func(f *fixture, o *sender.Options)) fixtureOpt {
	return func(c *fixtureConfig) { c.options = fn }
}

func newFixture(t *testing.T, opts ...fixtureOpt) *fixture {
	t.Helper()
	_, pool := pgtest.New(t)
	if err := postgres.Migrate(t.Context(), pool, campaign.MigrationsFS, campaign.MigrationsDir); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	clk := clock.NewFake(epoch)
	st := store.New(pool, clk)

	cfg := fixtureConfig{campaign: domain.Campaign{
		ID: uuid.MustParse("01900000-0000-7000-8000-000000000001"), Name: "cart reminder", Brief: "a brief",
		SMSBody: smsTemplate, EmailSubject: subjectTemplate, EmailBody: bodyTemplate,
	}}
	for _, o := range opts {
		o(&cfg)
	}
	if err := st.CreateCampaign(t.Context(), cfg.campaign); err != nil {
		t.Fatalf("CreateCampaign: %v", err)
	}

	f := &fixture{
		t: t, pool: pool, store: st, clock: clk, campaign: cfg.campaign,
		sms: newFakeProvider("sms"), email: newFakeProvider("email"),
		crm: &fakeCRM{revoked: map[uuid.UUID]bool{}}, reg: prometheus.NewRegistry(), logs: &logBuf{},
	}
	f.worker = f.build(cfg.options)
	return f
}

// options are the fixture's parts as worker options, with a fresh metrics
// registry (f.reg) so that a test can build more than one worker.
func (f *fixture) options() sender.Options {
	f.t.Helper()
	log := logging.New(f.logs, logging.Options{Level: slog.LevelDebug, Format: "json"})
	batcher := sender.NewConsentBatcher(f.crm, sender.BatchOptions{After: immediate}, log, prometheus.NewRegistry())
	f.t.Cleanup(batcher.Close)
	f.reg = prometheus.NewRegistry()
	return sender.Options{
		Store:      f.store,
		Senders:    map[domain.Channel]sender.Sender{domain.ChannelSMS: f.sms, domain.ChannelEmail: f.email},
		Consent:    batcher,
		Clock:      f.clock,
		Retry:      testPolicy(),
		Log:        log,
		Registerer: f.reg,
	}
}

// build makes a worker from the fixture's parts; tweak may change the options
// first.
func (f *fixture) build(tweak func(f *fixture, o *sender.Options)) *sender.Worker {
	f.t.Helper()
	o := f.options()
	if tweak != nil {
		tweak(f, &o)
	}
	w, err := sender.NewWorker(o)
	if err != nil {
		f.t.Fatalf("NewWorker: %v", err)
	}
	return w
}

func customerID(n int) uuid.UUID {
	return uuid.MustParse(fmt.Sprintf("01900000-0000-7000-8000-%012x", 0x1000+n))
}

// message builds the n-th customer's message on ch.
func (f *fixture) message(n int, ch domain.Channel, state domain.MessageState, vars map[string]string) domain.Message {
	addr := rawPhone
	if ch == domain.ChannelEmail {
		addr = rawEmail
	}
	cust := customerID(n)
	m := domain.Message{
		ID: domain.MessageID(f.campaign.ID, cust, ch), CampaignID: f.campaign.ID, CustomerID: cust,
		Channel: ch, Address: addr, Vars: vars, State: state, QueuedAt: epoch,
	}
	if state.Terminal() {
		fin := epoch
		m.FinishedAt = &fin
	}
	return m
}

// add inserts a message and returns it as stored.
func (f *fixture) add(m domain.Message) domain.Message {
	f.t.Helper()
	err := f.store.InTx(f.t.Context(), func(tx pgx.Tx) error {
		_, err := f.store.InsertMessages(f.t.Context(), tx, []domain.Message{m})
		return err
	})
	if err != nil {
		f.t.Fatalf("InsertMessages: %v", err)
	}
	return f.get(m.ID)
}

// queued adds a queued message for the n-th customer with first name "Elif".
func (f *fixture) queued(n int, ch domain.Channel) domain.Message {
	f.t.Helper()
	return f.add(f.message(n, ch, domain.StateQueued, map[string]string{"first_name": "Elif"}))
}

func (f *fixture) get(id uuid.UUID) domain.Message {
	f.t.Helper()
	m, err := f.store.GetMessage(f.t.Context(), id)
	if err != nil {
		f.t.Fatalf("GetMessage: %v", err)
	}
	return m
}

// setAttempts puts a message in the state a crashed worker leaves it in:
// sending, with its attempts counted.
func (f *fixture) setSendingWithAttempts(id uuid.UUID, attempts int) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.t.Context(), `UPDATE messages SET state = 'sending', attempts = $2 WHERE id = $1`, id, attempts); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) setAttempts(id uuid.UUID, attempts int) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.t.Context(), `UPDATE messages SET attempts = $2 WHERE id = $1`, id, attempts); err != nil {
		f.t.Fatal(err)
	}
}

// work runs the worker on message m as job attempt number attempt of 6.
func (f *fixture) work(m domain.Message, attempt int) error {
	f.t.Helper()
	return f.worker.Work(f.t.Context(), jobFor(m, attempt))
}

// jobFor builds the job River would hand the worker.
func jobFor(m domain.Message, attempt int) *river.Job[queue.SendArgs] {
	return &river.Job[queue.SendArgs]{
		JobRow: &rivertype.JobRow{ID: 1, Kind: queue.SendArgs{}.Kind(), Attempt: attempt, MaxAttempts: 6},
		Args:   queue.SendArgs{MessageID: m.ID, Channel: m.Channel},
	}
}

func (f *fixture) provider(ch domain.Channel) *fakeProvider {
	if ch == domain.ChannelSMS {
		return f.sms
	}
	return f.email
}

func (f *fixture) jobs(ch domain.Channel, outcome string) float64 {
	f.t.Helper()
	return metric(f.t, f.reg, "sender_jobs_total", map[string]string{"channel": string(ch), "outcome": outcome})
}
