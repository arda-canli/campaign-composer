package runner_test

import (
	"errors"
	"net/http"
	"runtime"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
)

// Row 4: one run per campaign at a time.
func TestCompose_ASecondRunAndAManualEditAreRefusedWhileARunHoldsTheLease(t *testing.T) {
	e := newEnv(t, []llm.Step{llm.Reply(tools(proposeCall("toolu_1")))})
	c := e.draft(1)
	e.Gate.hold(1)
	running := e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`)
	e.Gate.waitEntered(t, 1)

	r := e.post(c.ID.String(), `{"brief":`+jsonString(exampleBrief)+`}`)

	if r.status != http.StatusConflict || r.problem(t) != "composing" {
		t.Errorf("a second compose while one runs: %d %s, want 409 composing", r.status, r.body)
	}
	_, err := e.Store.UpdateDraft(t.Context(), c.ID, c.Version, domain.Draft{Name: "typed by hand"})
	var le *store.LeaseError
	if !errors.As(err, &le) || le.Reason != "composing" || !errors.Is(err, store.ErrConflict) {
		t.Errorf("a manual edit during the run: %v, want a composing conflict (a 409 through errors.Is(ErrConflict))", err)
	}
	if got := e.lease(c.ID); got.RunID == nil || *got.RunID != runID(1) || got.Runs != 1 {
		t.Errorf("lease = %+v, want run 1's, undisturbed by the refused requests", got)
	}

	e.Gate.open()
	running.all(t)
	if got := e.campaign(c.ID); got.Version != 2 || got.Name == "typed by hand" {
		t.Errorf("draft = %+v: the run's proposal must be saved and the edit must not have been", got)
	}
}

func TestCompose_ARunWhoseLeaseWasTakenOverWritesNothingAndStops(t *testing.T) {
	e := newEnv(t, []llm.Step{llm.Reply(tools(proposeCall("toolu_1")))})
	c := e.draft(1)
	e.Gate.hold(1)
	old := e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`) // run 1 hangs at the model
	e.Gate.waitEntered(t, 1)

	// Its lease lapses (nobody renewed it) and another run takes the campaign.
	e.Clock.Advance(leaseFor + time.Second)
	taker := e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`).all(t)
	if got := eventData(t, taker, "done")["end"]; got != "proposed" {
		t.Fatalf("the second run: done = %v (%v)", got, keys(taker))
	}
	if got := e.lease(c.ID); got.Runs != 2 || got.RunID != nil {
		t.Fatalf("lease = %+v, want 2 runs started and none holding", got)
	}
	turnsAfterTaker := e.turnCount(c.ID)

	// The old run's next renewal finds the lease gone, so it stops; its
	// finish then fails and writes nothing.
	e.Tick.fire(t, renewEvery, 1)
	e.waitMetric("composer_runner_lease_lost_total", nil, 1)

	frames := old.all(t)
	wantKeys := []string{"run", "error", "done"}
	if diff := cmp.Diff(wantKeys, keys(frames)); diff != "" {
		t.Errorf("the old run's events (-want +got):\n%s", diff)
	}
	if got := eventData(t, frames, "error")["code"]; got != "lease_lost" {
		t.Errorf("error code = %v, want lease_lost", got)
	}
	if got := eventData(t, frames, "done")["end"]; got != "failed" {
		t.Errorf("done = %v, want failed: the old run's result was discarded", got)
	}
	runs := e.runs(c.ID)
	if len(runs) != 1 || runs[0].ID != runID(2) {
		t.Errorf("run records = %+v, want only the second run's", runs)
	}
	if got := e.turnCount(c.ID); got != turnsAfterTaker {
		t.Errorf("turns = %d, want the second run's %d: the old run wrote some", got, turnsAfterTaker)
	}
	if got := e.metric("composer_runner_lease_lost_total", nil); got != 1 {
		t.Errorf("composer_runner_lease_lost_total = %v, want exactly 1", got)
	}
}

func TestCompose_RefusesAThirtyFirstRunAndACampaignThatIsNotADraft(t *testing.T) {
	e := newEnv(t, nil)
	body := `{"brief":` + jsonString(exampleBrief) + `}`

	t.Run("run limit", func(t *testing.T) {
		c := e.draft(1)
		if _, err := e.Pool.Exec(t.Context(), `UPDATE campaigns SET compose_runs = $2 WHERE id = $1`, c.ID, store.MaxComposeRuns); err != nil {
			t.Fatal(err)
		}
		r := e.post(c.ID.String(), body)
		if r.status != http.StatusConflict || r.problem(t) != "run_limit" {
			t.Errorf("%d %s, want 409 run_limit", r.status, r.body)
		}
	})
	t.Run("not a draft", func(t *testing.T) {
		c := e.draft(2)
		err := e.Store.InTx(t.Context(), func(tx pgx.Tx) error {
			return e.Store.TransitionCampaign(t.Context(), tx, c.ID, domain.StatusDraft, domain.StatusApproving, domain.CampaignPatch{})
		})
		if err != nil {
			t.Fatal(err)
		}
		r := e.post(c.ID.String(), body)
		if r.status != http.StatusConflict || r.problem(t) != "not_draft" {
			t.Errorf("%d %s, want 409 not_draft", r.status, r.body)
		}
	})
	t.Run("scheduled", func(t *testing.T) {
		c := e.draft(3)
		err := e.Store.InTx(t.Context(), func(tx pgx.Tx) error {
			return e.Store.ScheduleCampaign(t.Context(), tx, c.ID, c.Version, store.Schedule{
				ApprovedBy: "marketer", ApprovedAt: c.CreatedAt, SendAt: c.CreatedAt.Add(time.Hour), ScheduleID: uuid.New(),
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		r := e.post(c.ID.String(), body)
		if r.status != http.StatusConflict || r.problem(t) != "scheduled" {
			t.Errorf("%d %s, want 409 scheduled (D-023: unschedule it first)", r.status, r.body)
		}
	})
	if got := e.Script.Requests(); len(got) != 0 {
		t.Errorf("the model was called %d times for refused requests", len(got))
	}
}

func TestCompose_ARunningRunRenewsItsLease(t *testing.T) {
	e := newEnv(t, []llm.Step{llm.Reply(tools(proposeCall("toolu_1")))})
	c := e.draft(1)
	e.Gate.hold(1)
	running := e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`)
	e.Gate.waitEntered(t, 1)
	if got := e.lease(c.ID); got.Until == nil || !got.Until.Equal(e.Clock.Now().Add(leaseFor)) {
		t.Fatalf("lease = %+v, want it to last %v from now", got, leaseFor)
	}

	e.Clock.Advance(15 * time.Second)
	e.Tick.fire(t, renewEvery, 1)

	want := e.Clock.Now().Add(leaseFor)
	ctx := deadline(t)
	for {
		if got := e.lease(c.ID); got.Until != nil && got.Until.Equal(want) {
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("the lease never moved to %s: %+v", want, e.lease(c.ID))
		}
		runtime.Gosched()
	}
	// A refused request meanwhile still sees a live lease: the renewal kept
	// it past what the first deadline would have been.
	e.Clock.Advance(35 * time.Second) // now epoch+50s: past the original deadline (45s), before the renewed one (60s)
	if r := e.post(c.ID.String(), `{"brief":"x"}`); r.status != http.StatusConflict {
		t.Errorf("a compose after the original deadline: %d, want 409: the lease was renewed", r.status)
	}

	e.Gate.open()
	running.all(t)
}

func TestCompose_AnIdleStreamGetsKeepAliveComments(t *testing.T) {
	e := newEnv(t, []llm.Step{llm.Reply(tools(proposeCall("toolu_1")))})
	c := e.draft(1)
	e.Gate.hold(1)
	s := e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`)
	if first := s.next(t); first.event != "run" {
		t.Fatalf("first frame = %+v, want the run event", first)
	}
	e.Gate.waitEntered(t, 1)

	e.Tick.fire(t, keepAlive, 1)

	if f := s.next(t); f.event != "" || f.comment != "keep-alive" {
		t.Errorf("frame on the keep-alive tick = %+v, want a keep-alive comment", f)
	}
	e.Gate.open()
	s.all(t)
}

// The server's WriteTimeout would end a stream that is meant to live for
// minutes, so every write moves the deadline on. A deadline is a moment on the
// real clock that no fake clock moves, so this is the one test that waits for
// real time.
func TestCompose_StreamsPastTheServersWriteTimeout(t *testing.T) {
	const writeTimeout = 250 * time.Millisecond
	e := newEnv(t, []llm.Step{llm.Reply(tools(proposeCall("toolu_1")))}, func(o *envOptions) { o.serverTimeout = writeTimeout })
	c := e.draft(1)
	e.Gate.hold(1)
	s := e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`)
	if first := s.next(t); first.event != "run" {
		t.Fatalf("first frame = %+v", first)
	}
	e.Gate.waitEntered(t, 1)

	elapse(t, 3*writeTimeout)
	e.Tick.fire(t, keepAlive, 1)

	if f := s.next(t); f.comment != "keep-alive" {
		t.Errorf("frame after the server's deadline = %+v, want a keep-alive: the write deadline must move on with every write", f)
	}
	e.Gate.open()
	frames := s.all(t)
	if got := eventData(t, frames, "done")["end"]; got != "proposed" {
		t.Errorf("done = %v", got)
	}
}

func elapse(t testing.TB, d time.Duration) {
	t.Helper()
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-t.Context().Done():
	}
}

// Approval does not take the compose lease, so it can win the race with a run
// that is still working. The proposal then must not overwrite the campaign,
// and the marketer is told why.
func TestCompose_AProposalIsNotSavedOverACampaignThatLeftDraftMidRun(t *testing.T) {
	e := newEnv(t, []llm.Step{llm.Reply(tools(proposeCall("toolu_1")))})
	c := e.draft(1)
	e.Gate.hold(1)
	s := e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`)
	e.Gate.waitEntered(t, 1)
	err := e.Store.InTx(t.Context(), func(tx pgx.Tx) error {
		return e.Store.TransitionCampaign(t.Context(), tx, c.ID, domain.StatusDraft, domain.StatusApproving, domain.CampaignPatch{})
	})
	if err != nil {
		t.Fatal(err)
	}

	e.Gate.open()
	frames := s.all(t)

	if diff := cmp.Diff([]string{"run", "step", "step", "error", "done"}, withoutDrafts(keys(frames))); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
	if got := eventData(t, frames, "error")["code"]; got != "not_draft" {
		t.Errorf("error code = %v, want not_draft", got)
	}
	if got := e.campaign(c.ID); got.SMSBody != "" || got.Name != c.Name || got.Status != domain.StatusApproving {
		t.Errorf("the approved campaign was overwritten: %+v", got)
	}
	if got := e.metric("composer_runner_lease_lost_total", nil); got != 0 {
		t.Errorf("composer_runner_lease_lost_total = %v: this was not a lost lease", got)
	}
}
