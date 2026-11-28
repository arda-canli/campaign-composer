package runner_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/runner"
)

func TestNew_RejectsOptionsThatCannotWork(t *testing.T) {
	e := newEnv(t, nil)
	base := func() runner.Options { return runner.Options{Engine: e.Engine, Store: e.Store} }
	tests := []struct {
		name   string
		mutate func(*runner.Options)
		want   string
	}{
		{"no engine", func(o *runner.Options) { o.Engine = nil }, "Engine"},
		{"no store", func(o *runner.Options) { o.Store = nil }, "Store"},
		{"negative runs", func(o *runner.Options) { o.MaxRuns = -1 }, "MaxRuns"},
		{"negative lease", func(o *runner.Options) { o.Lease = -time.Second }, "Lease"},
		{"renewal as slow as the lease", func(o *runner.Options) { o.Lease, o.RenewEvery = 30*time.Second, 30*time.Second }, "RenewEvery"},
		{"renewal slower than the lease", func(o *runner.Options) { o.Lease, o.RenewEvery = 10*time.Second, time.Minute }, "RenewEvery"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			o := base()
			tc.mutate(&o)
			if _, err := runner.New(o); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("New = %v, want an error naming %s", err, tc.want)
			}
		})
	}
	if _, err := runner.New(base()); err != nil {
		t.Errorf("New with only the required options: %v", err)
	}
}

func TestNew_ARegistryThatAlreadyHasTheMetricsIsAnErrorAndIsLeftAsFound(t *testing.T) {
	e := newEnv(t, nil) // registered its runner's metrics on e.Reg
	if _, err := runner.New(runner.Options{Engine: e.Engine, Store: e.Store, Registerer: e.Reg}); err == nil {
		t.Fatal("New registered the same metrics twice")
	}
	reg := prometheus.NewRegistry()
	if _, err := runner.New(runner.Options{Engine: e.Engine, Store: e.Store, Registerer: reg}); err != nil {
		t.Errorf("a fresh registry: %v", err)
	}
}

// brokenStore fails one method of the store.
type brokenStore struct {
	runner.Store
	acquire, get, load bool
}

var errBroken = errors.New("db down: Failing row contains (Sepet hatırlatma)")

func (s brokenStore) AcquireComposeLease(ctx context.Context, id, run uuid.UUID, until time.Time) error {
	if s.acquire {
		return errBroken
	}
	return s.Store.AcquireComposeLease(ctx, id, run, until)
}

func (s brokenStore) GetCampaign(ctx context.Context, id uuid.UUID) (domain.Campaign, error) {
	if s.get {
		return domain.Campaign{}, errBroken
	}
	return s.Store.GetCampaign(ctx, id)
}

func (s brokenStore) LoadConversation(ctx context.Context, id uuid.UUID) (store.Conversation, bool, error) {
	if s.load {
		return store.Conversation{}, false, errBroken
	}
	return s.Store.LoadConversation(ctx, id)
}

// A store failure before the stream is a 500 with a fixed message, and a lease
// that was taken is given back.
func TestCompose_AStoreFailureBeforeTheStreamIsA500AndGivesTheLeaseBack(t *testing.T) {
	for name, broken := range map[string]brokenStore{
		"taking the lease":         {acquire: true},
		"reading the campaign":     {get: true},
		"loading the conversation": {load: true},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, nil, func(o *envOptions) {
				o.wrapStore = func(s runner.Store) runner.Store { broken.Store = s; return broken }
			})
			c := e.draft(1)

			r := e.post(c.ID.String(), `{"brief":"x"}`)

			if r.status != 500 || r.problem(t) != "internal" {
				t.Fatalf("%d %s, want 500 internal", r.status, r.body)
			}
			if strings.Contains(string(r.body), "db down") || strings.Contains(string(r.body), "Sepet") {
				t.Errorf("the answer quotes the database error: %s", r.body)
			}
			if l := e.lease(c.ID); l.RunID != nil || l.Until != nil || l.Runs != 0 {
				t.Errorf("lease = %+v, want it free and no run counted", l)
			}
			if got := e.metric("composer_runner_rejected_total", map[string]string{"reason": "internal"}); got != 1 {
				t.Errorf("composer_runner_rejected_total{reason=internal} = %v, want 1", got)
			}
		})
	}
}

// The CRM's size is read for a brief's context and remembered for five
// minutes; a CRM that cannot say leaves the figure out and does not stop the
// run.
func TestCompose_TheCustomerCountIsCachedForFiveMinutes(t *testing.T) {
	var calls atomic.Int64
	size := atomic.Int64{}
	size.Store(5000)
	var failing atomic.Bool
	e := newEnv(t, []llm.Step{
		llm.Reply(tools(proposeCall("toolu_1"))), llm.Reply(tools(proposeCall("toolu_2"))),
		llm.Reply(tools(proposeCall("toolu_3"))), llm.Reply(tools(proposeCall("toolu_4"))), llm.Reply(tools(proposeCall("toolu_5"))),
	}, func(o *envOptions) {
		o.runner = func(r *runner.Options) {
			r.CustomerCount = func(context.Context) (int, error) {
				calls.Add(1)
				if failing.Load() {
					return 0, errors.New("crm down")
				}
				return int(size.Load()), nil
			}
		}
	})
	context := func(i int) string { return e.Script.Requests()[i].Messages[1].Blocks[0].Text }
	brief := `{"brief":` + jsonString(exampleBrief) + `}`

	e.open(e.draft(1).ID, brief).all(t)
	size.Store(7000)
	e.Clock.Advance(4 * time.Minute)
	e.open(e.draft(2).ID, brief).all(t)

	if got := calls.Load(); got != 1 {
		t.Errorf("the CRM was asked %d times within five minutes, want 1", got)
	}
	if !strings.Contains(context(0), "holds 5,000 customers") || !strings.Contains(context(1), "holds 5,000 customers") {
		t.Errorf("the cached figure was not used:\n%s\n%s", context(0), context(1))
	}

	e.Clock.Advance(2 * time.Minute) // six minutes since the read
	e.open(e.draft(3).ID, brief).all(t)
	if got := calls.Load(); got != 2 || !strings.Contains(context(2), "holds 7,000 customers") {
		t.Errorf("after the TTL: %d reads, context %q; want a fresh read of 7,000", got, context(2))
	}

	failing.Store(true)
	e.Clock.Advance(10 * time.Minute)
	frames := e.open(e.draft(4).ID, brief).all(t)
	if got := eventData(t, frames, "done")["end"]; got != "proposed" {
		t.Errorf("a CRM that cannot say how big it is must not fail the run: done = %v", got)
	}
	if strings.Contains(context(3), "customers.") && strings.Contains(context(3), "holds") {
		t.Errorf("the context states a size that is not known:\n%s", context(3))
	}
	e.open(e.draft(5).ID, brief).all(t) // a failure is not cached: it asks again
	if got := calls.Load(); got != 4 {
		t.Errorf("reads = %d, want 4 (the failure was retried, not remembered)", got)
	}
}

// One log line per run says which campaign, which run, how it ended, whether
// that was saved and with which model: the ids, never the words.
func TestCompose_LogsOneLinePerRunWithoutPrivateText(t *testing.T) {
	e := newEnv(t, []llm.Step{llm.Reply(tools(proposeCall("toolu_1")))})
	c := e.draft(1)
	e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`).all(t)
	e.settled()

	var lines []string
	for _, l := range strings.Split(e.Logs.String(), "\n") {
		if strings.Contains(l, "compose: run finished") {
			lines = append(lines, l)
		}
	}
	if len(lines) != 1 {
		t.Fatalf("%d run-finished lines, want 1:\n%s", len(lines), e.Logs.String())
	}
	for _, want := range []string{
		`"campaign_id":"` + c.ID.String() + `"`, `"run_id":"` + runID(1).String() + `"`, `"end":"proposed"`,
		`"persisted":true`, `"model":"claude-test-1"`,
	} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("the line lacks %s:\n%s", want, lines[0])
		}
	}
}

// deadlineProbe is a model that records the deadline of the context it is
// called with.
type deadlineProbe struct {
	inner    llm.LLM
	deadline chan time.Time
}

func (p *deadlineProbe) Turn(ctx context.Context, req llm.TurnRequest, onDelta func(llm.Delta)) (llm.Turn, error) {
	if d, ok := ctx.Deadline(); ok {
		p.deadline <- d
	}
	return p.inner.Turn(ctx, req, onDelta)
}

// The run's context lasts the engine's budget plus a margin, so that the
// engine's own timeout, which fails the run with a code and a message, is
// what ends a slow run and not the runner's. The engine's budget here is
// longer than the runner's, so the model sees the runner's deadline.
func TestCompose_TheRunsContextOutlastsTheWallClockByAMargin(t *testing.T) {
	probe := &deadlineProbe{deadline: make(chan time.Time, 4)}
	e := newEnv(t, []llm.Step{llm.Reply(tools(proposeCall("toolu_1")))}, func(o *envOptions) {
		o.llm = func(inner llm.LLM) llm.LLM { probe.inner = inner; return probe }
		o.engineBudgets.WallClock = 3 * time.Hour
		o.runner = func(r *runner.Options) { r.WallClock = time.Hour }
	})
	c := e.draft(1)

	e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`).all(t)

	d := time.Until(<-probe.deadline)
	if d <= time.Hour+5*time.Second || d > time.Hour+10*time.Second {
		t.Errorf("the run's deadline is %v away, want the wall clock (1h) plus a 10 s margin", d)
	}
}
