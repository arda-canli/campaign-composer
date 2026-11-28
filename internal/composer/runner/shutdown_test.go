package runner_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
)

// Row 9: shutdown cancels a hanging run after the grace period, and the run
// persists as canceled.
func TestClose_CancelsAHangingRunAfterTheGracePeriodAndPersistsCanceled(t *testing.T) {
	e := newEnv(t, nil)
	c := e.draft(1)
	other := e.draft(2)
	listener := campaigntest.Listen(t, e.Pool)
	e.Gate.hold(1)
	s := e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`)
	e.Gate.waitEntered(t, 1)

	// The grace period is over before Close starts.
	grace, over := context.WithCancel(t.Context())
	over()
	if err := e.Runner.Close(grace); err != nil {
		t.Fatalf("Close: %v", err)
	}

	frames := s.all(t)
	if diff := cmp.Diff([]string{"run", "done"}, keys(frames)); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
	if got := eventData(t, frames, "done")["end"]; got != "canceled" {
		t.Errorf("done = %v, want canceled", got)
	}
	runs := e.runs(c.ID)
	if len(runs) != 1 || runs[0].End != "canceled" || runs[0].Failure != nil {
		t.Errorf("run records = %+v, want one canceled run", runs)
	}
	if l := e.lease(c.ID); l.RunID != nil || l.Until != nil {
		t.Errorf("the lease was not released: %+v", l)
	}
	if got := e.campaign(c.ID); got.Version != 1 {
		t.Errorf("a canceled run changed the draft: %+v", got)
	}
	if _, ok, _ := e.Store.LoadConversation(t.Context(), c.ID); ok {
		t.Error("a canceled run left a conversation")
	}
	if diff := cmp.Diff([]string{c.ID.String()}, listener.Drain(t)); diff != "" {
		t.Errorf("notifications (-want +got):\n%s", diff)
	}

	// Nothing new is accepted any more.
	r := e.post(other.ID.String(), `{"brief":"x"}`)
	if r.status != http.StatusServiceUnavailable || r.problem(t) != "shutting_down" {
		t.Errorf("%d %s, want 503 shutting_down", r.status, r.body)
	}
	if got := r.header.Get("Retry-After"); got == "" {
		t.Error("a 503 needs a Retry-After")
	}
	if got := e.metric("composer_runner_rejected_total", map[string]string{"reason": "shutting_down"}); got != 1 {
		t.Errorf("composer_runner_rejected_total{reason=shutting_down} = %v, want 1", got)
	}
}

// A run that finishes inside the grace period is not canceled.
func TestClose_LetsARunFinishInsideTheGracePeriod(t *testing.T) {
	e := newEnv(t, []llm.Step{llm.Reply(tools(proposeCall("toolu_1")))})
	c := e.draft(1)
	e.Gate.hold(1)
	s := e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`)
	e.Gate.waitEntered(t, 1)

	closed := make(chan error, 1)
	go func() { closed <- e.Runner.Close(t.Context()) }() // a grace period that outlasts the test

	// Close has begun when new requests are turned away; the run is still
	// going. The probe names a campaign that does not exist, so it is a 404
	// until then and never starts a run of its own.
	ctx := deadline(t)
	for {
		if r := e.post(uuid.NewString(), `{"brief":"x"}`); r.status == http.StatusServiceUnavailable {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("Close never began refusing requests")
		}
	}
	select {
	case err := <-closed:
		t.Fatalf("Close returned (%v) while a run was in flight", err)
	default:
	}

	e.Gate.open()
	frames := s.all(t)
	select {
	case err := <-closed:
		if err != nil {
			t.Errorf("Close = %v, want nil", err)
		}
	case <-ctx.Done():
		t.Fatal("Close did not return after the run finished")
	}
	if got := eventData(t, frames, "done")["end"]; got != "proposed" {
		t.Errorf("done = %v, want proposed: the run was inside the grace period", got)
	}
	if runs := e.runs(c.ID); len(runs) != 1 || runs[0].End != "proposed" {
		t.Errorf("run records = %+v", runs)
	}
}
