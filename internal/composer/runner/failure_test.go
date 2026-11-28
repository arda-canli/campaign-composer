package runner_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/runner"
)

// Row 8: a run that fails is persisted as a failure and changes nothing else.
func TestCompose_AFailedRunIsRecordedAndChangesNothingElse(t *testing.T) {
	e := newEnv(t, []llm.Step{llm.Fail(&llm.APIError{Kind: llm.ErrOverloaded, Status: 529, Message: "overloaded"})})
	c := e.draft(1)
	listener := campaigntest.Listen(t, e.Pool)

	frames := e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`).all(t)

	if diff := cmp.Diff([]string{"run", "error", "done"}, keys(frames)); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
	if got := eventData(t, frames, "error")["code"]; got != "llm_unavailable" {
		t.Errorf("error code = %v, want llm_unavailable", got)
	}
	if got := eventData(t, frames, "done")["end"]; got != "failed" {
		t.Errorf("done = %v, want failed", got)
	}

	if got := e.campaign(c.ID); got.Version != c.Version || got.Name != c.Name || got.SMSBody != "" {
		t.Errorf("the draft changed: %+v", got)
	}
	if _, ok, _ := e.Store.LoadConversation(t.Context(), c.ID); ok || e.turnCount(c.ID) != 0 {
		t.Error("a failed run left a conversation")
	}
	runs := e.runs(c.ID)
	if len(runs) != 1 || runs[0].End != "failed" || runs[0].Failure == nil || *runs[0].Failure != "llm_unavailable" || runs[0].Turns != 1 {
		t.Errorf("run records = %+v, want one failed run with its failure code", runs)
	}
	if l := e.lease(c.ID); l.RunID != nil || l.Until != nil || l.Runs != 1 {
		t.Errorf("lease = %+v, want it cleared", l)
	}
	if diff := cmp.Diff([]string{c.ID.String()}, listener.Drain(t)); diff != "" {
		t.Errorf("notifications (-want +got):\n%s", diff)
	}
}

// panicking is a model that crashes: a run is a goroutine of its own, so a
// panic in it must become a failed run and not end the process.
type panicking struct{}

func (panicking) Turn(context.Context, llm.TurnRequest, func(llm.Delta)) (llm.Turn, error) {
	panic("the model client crashed")
}

func TestCompose_APanicInARunBecomesAFailedRun(t *testing.T) {
	e := newEnv(t, nil, func(o *envOptions) { o.llm = func(llm.LLM) llm.LLM { return panicking{} } })
	c := e.draft(1)

	frames := e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`).all(t)

	if diff := cmp.Diff([]string{"run", "error", "done"}, keys(frames)); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
	if got := eventData(t, frames, "error")["code"]; got != "internal" {
		t.Errorf("error code = %v, want internal", got)
	}
	runs := e.runs(c.ID)
	if len(runs) != 1 || runs[0].End != "failed" || runs[0].Failure == nil || *runs[0].Failure != "internal" {
		t.Errorf("run records = %+v", runs)
	}
	if l := e.lease(c.ID); l.RunID != nil {
		t.Errorf("the lease was not released after a panic: %+v", l)
	}
	e.settled()
}

// failingFinish is a store whose finishing transaction fails.
type failingFinish struct {
	runner.Store
	err error
}

func (f failingFinish) FinishComposeRun(context.Context, store.FinishRun) (int, error) {
	return 0, f.err
}

// If the outcome cannot be persisted the marketer is told so, instead of being
// shown a proposal that was never saved.
func TestCompose_AnOutcomeThatCannotBePersistedIsReportedAsAFailure(t *testing.T) {
	e := newEnv(t, []llm.Step{llm.Reply(tools(proposeCall("toolu_1")))}, func(o *envOptions) {
		o.wrapStore = func(s runner.Store) runner.Store {
			return failingFinish{Store: s, err: errors.New("db down: Failing row contains (Sepet hatırlatma)")}
		}
	})
	c := e.draft(1)

	frames := e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`).all(t)

	if diff := cmp.Diff([]string{"run", "step", "step", "error", "done"}, withoutDrafts(keys(frames))); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
	for _, f := range frames {
		if f.event == "proposal" {
			t.Error("a proposal that was not saved was shown")
		}
	}
	if got := eventData(t, frames, "error")["code"]; got != "persist_failed" {
		t.Errorf("error code = %v, want persist_failed", got)
	}
	if got := eventData(t, frames, "done")["end"]; got != "failed" {
		t.Errorf("done = %v", got)
	}
	e.settled()
	// The database error's text can quote rows; it must not reach the log
	// (newEnv checks every log line against the private strings).
}
