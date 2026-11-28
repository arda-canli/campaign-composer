package approval_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"

	"github.com/arda-canli/campaign-composer/internal/campaign/approval"
	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

func ptr[T any](v T) *T { return &v }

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

func newLog() (*slog.Logger, *logBuf) {
	buf := &logBuf{}
	return slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})), buf
}

func discardLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// Copy that fits every limit, and builders for copy that is exactly as long as
// a test needs. The literal part is what counts: {{first_name}} adds the
// recipient's name on top.
const (
	smsTemplate     = "Selam {{first_name}}, sepetindeki ürünler seni bekliyor: %30 indirim!"
	subjectTemplate = "{{first_name}}, sepetinde %30 indirim seni bekliyor"
	bodyTemplate    = "Merhaba {{first_name}},\n\nSepetindeki ürünlere %30 indirim."
)

// padded is a template with a literal part of exactly n characters followed by
// the first name, so its rendered length is n + len(name).
func padded(n int) string { return strings.Repeat("x", n-1) + " {{first_name}}" }

// recipient n of a channel: a deterministic id, name and address.
func recipient(n int, ch domain.Channel, firstName string) crmclient.Recipient {
	r := crmclient.Recipient{ID: campaigntest.SeqID(uint(1_000_000 + n)), FirstName: firstName, Language: "tr"}
	if ch == domain.ChannelSMS {
		r.Address = "+9055500" + pad5(n)
	} else {
		r.Address = "user" + pad5(n) + "@example.com"
	}
	return r
}

func pad5(n int) string {
	s := "00000" + strconv.Itoa(n)
	return s[len(s)-5:]
}

// recipients returns n recipients named "Elif" for ch, numbered from first.
func recipients(ch domain.Channel, first, n int) []crmclient.Recipient {
	out := make([]crmclient.Recipient, n)
	for i := range out {
		out[i] = recipient(first+i, ch, "Elif")
	}
	return out
}

// exportCall is one call the fake CRM answered.
type exportCall struct {
	Channel string
	After   *uuid.UUID
	Limit   int
}

// fakeCRM is an in-memory CRM. Export pages through the recipients of a
// channel in id order with a keyset cursor, the way the real one does.
type fakeCRM struct {
	mu         sync.Mutex
	count      crmclient.Count
	countErr   error
	onCount    func() // runs while "counting", before the answer
	recipients map[domain.Channel][]crmclient.Recipient
	// exportErr is asked before each export call (1-based call number) and
	// may fail it.
	exportErr func(call int, channel string, after *uuid.UUID) error
	// nextOnFullPage reproduces the real CRM's quirk: a page of exactly limit
	// recipients always has a next, even when nothing follows.
	nextOnFullPage bool
	// onExport runs when an export call arrives, before it is answered.
	onExport func(channel string)
	calls    []exportCall
	rules    []segment.Rule
}

func newFakeCRM() *fakeCRM {
	return &fakeCRM{
		count: crmclient.Count{
			// 75 and not the bound 70: the audience holds people with no consent.
			Total: 100, SMS: 80, Email: 90, Both: 75,
			MaxFirstNameLen: crmclient.ChannelInts{SMS: 10, Email: 12},
			NonGSMNames:     &crmclient.ChannelInts{SMS: 4, Email: 1},
		},
		recipients: map[domain.Channel][]crmclient.Recipient{},
	}
}

func (f *fakeCRM) Count(_ context.Context, r segment.Rule) (crmclient.Count, error) {
	f.mu.Lock()
	hook, c, err := f.onCount, f.count, f.countErr
	f.rules = append(f.rules, r)
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	return c, err
}

func (f *fakeCRM) Export(_ context.Context, r segment.Rule, channel string, after *uuid.UUID, limit int) ([]crmclient.Recipient, *uuid.UUID, error) {
	f.mu.Lock()
	f.calls = append(f.calls, exportCall{Channel: channel, After: after, Limit: limit})
	f.rules = append(f.rules, r)
	call := len(f.calls)
	errFn, hook := f.exportErr, f.onExport
	all := f.recipients[domain.Channel(channel)]
	quirk := f.nextOnFullPage
	f.mu.Unlock()

	if hook != nil {
		hook(channel)
	}
	if errFn != nil {
		if err := errFn(call, channel, after); err != nil {
			return nil, nil, err
		}
	}
	start := 0
	if after != nil {
		start = len(all)
		for i, rec := range all {
			if rec.ID == *after {
				start = i + 1
				break
			}
		}
	}
	end := min(start+limit, len(all))
	page := slices.Clone(all[start:end])
	var next *uuid.UUID
	if end < len(all) || (quirk && len(page) == limit) {
		next = ptr(page[len(page)-1].ID)
	}
	return page, next, nil
}

func (f *fakeCRM) exportCalls() []exportCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// fixture is a campaign database, an insert-only River client and a fake CRM.
type fixture struct {
	campaigntest.Env
	jobs *river.Client[pgx.Tx]
	crm  *fakeCRM
	log  *slog.Logger
	logs *logBuf
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	env := campaigntest.NewEnv(t)
	if err := queue.Migrate(t.Context(), env.Pool, discardLog()); err != nil {
		t.Fatalf("river migrations: %v", err)
	}
	jobs, err := queue.NewClient(env.Pool, queue.Options{Role: queue.RoleAPI}, discardLog())
	if err != nil {
		t.Fatalf("insert-only client: %v", err)
	}
	log, logs := newLog()
	return &fixture{Env: env, jobs: jobs, crm: newFakeCRM(), log: log, logs: logs}
}

func (f *fixture) options() approval.Options {
	return approval.Options{Store: f.Store, Jobs: f.jobs, CRM: f.crm, Clock: f.Clock, Log: f.log}
}

func (f *fixture) service(t *testing.T) *approval.Service {
	t.Helper()
	svc, err := approval.NewService(f.options())
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return svc
}

// draftSpec says what a draft campaign carries; the zero value is a complete
// campaign for both channels.
type draftSpec struct {
	noRule       bool
	smsBody      *string
	emailSubject *string
	emailBody    *string
	language     string
	alt          *domain.AltCopy
}

func rule() *segment.Rule {
	days := 30
	return &segment.Rule{Conditions: []segment.Condition{
		{Type: segment.TypeAttribute, Field: "city", Op: segment.OpIn, Values: []string{"İstanbul"}},
		{Type: segment.TypeEvent, Event: "cart_add", Op: segment.OpOccurredWithinDays, Days: &days},
	}}
}

func orDefault(v *string, def string) string {
	if v == nil {
		return def
	}
	return *v
}

// draft stores campaign n as a draft with the given content and returns it as
// read back.
func (f *fixture) draft(t *testing.T, n uint, spec draftSpec) domain.Campaign {
	t.Helper()
	c := domain.Campaign{
		ID: campaigntest.SeqID(n), Name: "Cart reminder", Brief: "remind cart abandoners",
		RuleDescription: "Istanbul customers who added to cart",
		SMSBody:         orDefault(spec.smsBody, smsTemplate),
		EmailSubject:    orDefault(spec.emailSubject, subjectTemplate),
		EmailBody:       orDefault(spec.emailBody, bodyTemplate),
		Language:        spec.language, AltCopy: spec.alt,
	}
	if !spec.noRule {
		c.Rule = rule()
	}
	if err := f.Store.CreateCampaign(t.Context(), c); err != nil {
		t.Fatalf("CreateCampaign: %v", err)
	}
	got, err := f.Store.GetCampaign(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// campaign reads campaign id back.
func (f *fixture) campaign(t *testing.T, id uuid.UUID) domain.Campaign {
	t.Helper()
	c, err := f.Store.GetCampaign(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// jobArgs is a decoded river_job row.
type jobRow struct {
	ID      int64
	Kind    string
	Queue   string
	State   string
	Args    json.RawMessage
	MaxTry  int
	Attempt int
}

// riverJobs returns the river_job rows of kind (all kinds when empty), oldest first.
func (f *fixture) riverJobs(t *testing.T, kind string) []jobRow {
	t.Helper()
	rows, err := f.Pool.Query(t.Context(), `
		SELECT id, kind, queue, state::text, args, max_attempts, attempt
		  FROM river_job WHERE $1 = '' OR kind = $1 ORDER BY id`, kind)
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (jobRow, error) {
		var j jobRow
		err := r.Scan(&j.ID, &j.Kind, &j.Queue, &j.State, &j.Args, &j.MaxTry, &j.Attempt)
		return j, err
	})
	if err != nil {
		t.Fatal(err)
	}
	return jobs
}

// materializeArgs decodes the args of a materialise job.
func materializeArgs(t *testing.T, j jobRow) queue.MaterializeArgs {
	t.Helper()
	var a queue.MaterializeArgs
	if err := json.Unmarshal(j.Args, &a); err != nil {
		t.Fatalf("job %d args %s: %v", j.ID, j.Args, err)
	}
	return a
}

// sendJobsByQueue counts the message.send jobs per queue.
func (f *fixture) sendJobsByQueue(t *testing.T) map[string]int {
	t.Helper()
	out := map[string]int{}
	for _, j := range f.riverJobs(t, "message.send") {
		out[j.Queue]++
	}
	return out
}

// messages returns every message row of the campaign by id, in one query: a
// test with thousands of messages cannot afford a round trip each.
func (f *fixture) messages(t *testing.T, campaignID uuid.UUID) map[uuid.UUID]domain.Message {
	t.Helper()
	rows, err := f.Pool.Query(t.Context(), `
		SELECT id, customer_id, channel, address, vars, language, state, attempts, error_code, error_detail,
		       queued_at, accepted_at, finished_at, updated_at
		  FROM messages WHERE campaign_id = $1`, campaignID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[uuid.UUID]domain.Message{}
	for rows.Next() {
		m := domain.Message{CampaignID: campaignID}
		var channel, state string
		var language, errorCode, errorDetail *string
		if err := rows.Scan(&m.ID, &m.CustomerID, &channel, &m.Address, &m.Vars, &language, &state, &m.Attempts, &errorCode, &errorDetail,
			&m.QueuedAt, &m.AcceptedAt, &m.FinishedAt, &m.UpdatedAt); err != nil {
			t.Fatal(err)
		}
		m.Channel, m.State = domain.Channel(channel), domain.MessageState(state)
		m.QueuedAt, m.UpdatedAt = m.QueuedAt.UTC(), m.UpdatedAt.UTC()
		for dst, src := range map[*string]*string{&m.Language: language, &m.ErrorCode: errorCode, &m.ErrorDetail: errorDetail} {
			if src != nil {
				*dst = *src
			}
		}
		if m.AcceptedAt != nil {
			a := m.AcceptedAt.UTC()
			m.AcceptedAt = &a
		}
		if m.FinishedAt != nil {
			f := m.FinishedAt.UTC()
			m.FinishedAt = &f
		}
		out[m.ID] = m
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func (f *fixture) messageCount(t *testing.T, campaignID uuid.UUID, ch domain.Channel, state domain.MessageState) int {
	t.Helper()
	var n int
	err := f.Pool.QueryRow(t.Context(), `SELECT count(*) FROM messages WHERE campaign_id = $1 AND channel = $2 AND state = $3`,
		campaignID, string(ch), string(state)).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// waitFor is the bound on every wait on River or the database.
const waitFor = 15 * time.Second

// workerRun is a River client that works only the default queue, where the
// materialise jobs are, with the given worker registered. The send jobs the
// worker inserts are never worked: they stay available in river_job, where a
// test counts them by kind and queue.
type workerRun struct {
	events <-chan *river.Event
	// Counts of the job events seen so far; guarded by the test goroutine, the
	// only reader of events.
	completed, retried, cancelled, discarded int
}

func (f *fixture) worker(t *testing.T, mutate ...func(*approval.WorkerOptions)) *approval.Worker {
	t.Helper()
	o := approval.WorkerOptions{Options: f.options(), Registerer: prometheus.NewRegistry()}
	for _, m := range mutate {
		m(&o)
	}
	w, err := approval.NewWorker(o)
	if err != nil {
		t.Fatalf("NewWorker: %v", err)
	}
	return w
}

func (f *fixture) runWorker(t *testing.T, w *approval.Worker) *workerRun {
	t.Helper()
	workers := river.NewWorkers()
	river.AddWorker(workers, w)
	client, err := river.NewClient(riverpgxv5.New(f.Pool), &river.Config{
		Logger:            discardLog(),
		Workers:           workers,
		Queues:            map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 4}},
		FetchCooldown:     10 * time.Millisecond,
		FetchPollInterval: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("river client: %v", err)
	}
	events, cancelSub := client.SubscribeConfig(&river.SubscribeConfig{
		ChanSize: 10_000,
		Kinds:    []river.EventKind{river.EventKindJobCompleted, river.EventKindJobFailed, river.EventKindJobCancelled},
	})
	if err := client.Start(t.Context()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		cancelSub()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 15*time.Second)
		defer cancel()
		if err := client.StopAndCancel(ctx); err != nil {
			t.Errorf("stop: %v", err)
		}
	})
	return &workerRun{events: events}
}

// until reads job events until done reports true. No sleeping: River says
// when a job is finished.
func (r *workerRun) until(t *testing.T, what string, done func(*workerRun) bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), waitFor)
	defer cancel()
	for !done(r) {
		select {
		case ev := <-r.events:
			switch ev.Kind {
			case river.EventKindJobCompleted:
				r.completed++
			case river.EventKindJobCancelled:
				r.cancelled++
			case river.EventKindJobFailed:
				if ev.Job.State == rivertype.JobStateDiscarded {
					r.discarded++
				} else {
					r.retried++
				}
			}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for %s (completed %d, retried %d, cancelled %d, discarded %d)", what, r.completed, r.retried, r.cancelled, r.discarded)
		}
	}
}

func (r *workerRun) untilCompleted(t *testing.T, n int) {
	t.Helper()
	r.until(t, fmt.Sprintf("%d completed jobs", n), func(r *workerRun) bool { return r.completed >= n })
}

// job builds the river.Job a worker is handed, for tests that call Work
// directly.
func job(args queue.MaterializeArgs, attempt int) *river.Job[queue.MaterializeArgs] {
	return &river.Job[queue.MaterializeArgs]{
		JobRow: &rivertype.JobRow{ID: 1, Kind: args.Kind(), Attempt: attempt, MaxAttempts: 12},
		Args:   args,
	}
}

// runInline works every available materialise job on the calling goroutine,
// one after another, until none is left, and returns how many it ran. It
// stands in for the River runtime where a test wants a fixed order.
func (f *fixture) runInline(t *testing.T, w *approval.Worker) int {
	t.Helper()
	ran := 0
	for {
		var next *jobRow
		for _, j := range f.riverJobs(t, "campaign.materialize") {
			if j.State == "available" {
				next = &j
				break
			}
		}
		if next == nil {
			return ran
		}
		if err := w.Work(t.Context(), job(materializeArgs(t, *next), 1)); err != nil {
			t.Fatalf("Work(%+v): %v", materializeArgs(t, *next), err)
		}
		if _, err := f.Pool.Exec(t.Context(), `UPDATE river_job SET state = 'completed', finalized_at = now() WHERE id = $1`, next.ID); err != nil {
			t.Fatal(err)
		}
		ran++
	}
}

// approve approves the draft with the service and returns the campaign.
func (f *fixture) approve(t *testing.T, c domain.Campaign) domain.Campaign {
	t.Helper()
	got, err := f.service(t).Approve(t.Context(), c.ID, marketer, c.Version, nil)
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	return got
}
