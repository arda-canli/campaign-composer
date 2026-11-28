package runner_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
)

// cancel asks the runner to stop the live run of a campaign, as the signed-in
// user, and reads the whole answer.
func (e *env) cancel(id string) reply {
	e.t.Helper()
	return e.cancelWith(e.Client, id)
}

func (e *env) cancelWith(c *http.Client, id string) reply {
	e.t.Helper()
	req, err := http.NewRequestWithContext(e.t.Context(), http.MethodPost, e.Srv.URL+"/v1/campaigns/"+id+"/compose/cancel", http.NoBody)
	if err != nil {
		e.t.Fatal(err)
	}
	resp, err := c.Do(req)
	if err != nil {
		e.t.Fatalf("POST compose/cancel: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatalf("reading the answer: %v", err)
	}
	return reply{status: resp.StatusCode, header: resp.Header, body: b}
}

// T14 row 7: the compose screen's Stop button. A run outlives its request, so
// closing the stream does not stop it; this does.
func TestCancel_StopsALiveRunWhoseStreamEndsCanceledAndAFreshComposeStartsAtOnce(t *testing.T) {
	e := newEnv(t, []llm.Step{llm.Reply(tools(proposeCall("toolu_1")))})
	c := e.draft(1)
	listener := campaigntest.Listen(t, e.Pool)
	e.Gate.hold(1)
	s := e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`)
	e.Gate.waitEntered(t, 1)

	r := e.cancel(c.ID.String())

	if r.status != http.StatusAccepted {
		t.Fatalf("cancel = %d %s, want 202", r.status, r.body)
	}
	if got := r.header.Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
	var answer map[string]string
	if err := json.Unmarshal(r.body, &answer); err != nil || len(answer) != 1 || answer["run_id"] != runID(1).String() {
		t.Errorf("answer = %s (err %v), want exactly the run's id %s", r.body, err, runID(1))
	}

	// The stream ends the way a shutdown cancel does: no error, done canceled.
	frames := s.all(t)
	if diff := cmp.Diff([]string{"run", "done"}, keys(frames)); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
	if got := eventData(t, frames, "done")["end"]; got != "canceled" {
		t.Errorf("done = %v, want canceled", got)
	}
	// Persisted as canceled, with the draft and the conversation untouched.
	runs := e.runs(c.ID)
	if len(runs) != 1 || runs[0].End != "canceled" || runs[0].Failure != nil {
		t.Errorf("run records = %+v, want one canceled run", runs)
	}
	if got := e.campaign(c.ID); got.Version != 1 || got.SMSBody != "" || got.Name != c.Name {
		t.Errorf("a canceled run changed the draft: %+v", got)
	}
	if _, ok, _ := e.Store.LoadConversation(t.Context(), c.ID); ok {
		t.Error("a canceled run left a conversation")
	}
	if l := e.lease(c.ID); l.RunID != nil || l.Until != nil {
		t.Errorf("the lease was not released: %+v", l)
	}
	if diff := cmp.Diff([]string{c.ID.String()}, listener.Drain(t)); diff != "" {
		t.Errorf("notifications (-want +got):\n%s", diff)
	}

	// The lease is free, so the marketer can ask again right away.
	again := e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`).all(t)
	if got := eventData(t, again, "done")["end"]; got != "proposed" {
		t.Errorf("the next compose: done = %v (%v), want proposed", got, keys(again))
	}
	e.settled()
}

func TestCancel_WithNoLiveRunIsAConflict(t *testing.T) {
	e := newEnv(t, nil)
	c := e.draft(1)

	r := e.cancel(c.ID.String())

	if r.status != http.StatusConflict || r.problem(t) != "conflict" {
		t.Fatalf("cancel of an idle campaign = %d %s, want 409 conflict", r.status, r.body)
	}
	var p struct {
		Detail string `json:"detail"`
	}
	if err := json.Unmarshal(r.body, &p); err != nil || p.Detail != "no compose run is in progress for this campaign" {
		t.Errorf("detail = %q (err %v), want %q", p.Detail, err, "no compose run is in progress for this campaign")
	}
	if got := e.metric("composer_runner_rejected_total", map[string]string{"reason": "no_run"}); got != 1 {
		t.Errorf("composer_runner_rejected_total{reason=no_run} = %v, want 1", got)
	}
}

// A run that has finished is not live: there is nothing left to stop.
func TestCancel_AfterTheRunEndedIsAConflict(t *testing.T) {
	e := newEnv(t, []llm.Step{llm.Reply(tools(proposeCall("toolu_1")))})
	c := e.draft(1)
	e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`).all(t)

	r := e.cancel(c.ID.String())

	if r.status != http.StatusConflict || r.problem(t) != "conflict" {
		t.Errorf("cancel after the run ended = %d %s, want 409 conflict", r.status, r.body)
	}
	if runs := e.runs(c.ID); len(runs) != 1 || runs[0].End != "proposed" {
		t.Errorf("run records = %+v, want the one proposed run, untouched", runs)
	}
}

func TestCancel_AnUnknownOrMalformedCampaignIsNotFound(t *testing.T) {
	e := newEnv(t, nil)
	e.draft(1)
	for _, id := range []string{uuid.NewString(), "not-a-uuid", "{" + uuid.NewString() + "}", "123"} {
		t.Run(id, func(t *testing.T) {
			r := e.cancel(id)

			if r.status != http.StatusNotFound || r.problem(t) != "not_found" {
				t.Errorf("cancel of %q = %d %s, want 404 not_found", id, r.status, r.body)
			}
		})
	}
}

func TestCancel_NeedsASession(t *testing.T) {
	e := newEnv(t, nil)
	c := e.draft(1)

	r := e.cancelWith(&http.Client{}, c.ID.String())

	if r.status != http.StatusUnauthorized || r.problem(t) != "unauthenticated" {
		t.Errorf("cancel without a session = %d %s, want 401 unauthenticated", r.status, r.body)
	}
}

// The handler checks for a user itself, as the compose handler does, so that a
// route mounted without the session middleware by mistake cannot be used.
func TestCancel_RefusesARequestThatReachedItWithoutAUser(t *testing.T) {
	e := newEnv(t, nil, func(o *envOptions) { o.withoutAuth = true })
	c := e.draft(1)

	r := e.cancel(c.ID.String())

	if r.status != http.StatusUnauthorized || r.problem(t) != "unauthenticated" {
		t.Errorf("cancel without a user = %d %s, want 401 unauthenticated", r.status, r.body)
	}
}

// The run to stop is the named campaign's: another campaign's run goes on.
func TestCancel_StopsOnlyTheNamedCampaignsRun(t *testing.T) {
	e := newEnv(t, []llm.Step{llm.Reply(tools(proposeCall("toolu_1")))})
	one, two := e.draft(1), e.draft(2)
	e.Gate.hold(2)
	first := e.open(one.ID, `{"brief":`+jsonString(exampleBrief)+`}`)
	second := e.open(two.ID, `{"brief":`+jsonString(exampleBrief)+`}`)
	e.Gate.waitEntered(t, 2)

	if r := e.cancel(one.ID.String()); r.status != http.StatusAccepted {
		t.Fatalf("cancel = %d %s, want 202", r.status, r.body)
	}

	if got := eventData(t, first.all(t), "done")["end"]; got != "canceled" {
		t.Errorf("campaign 1's run: done = %v, want canceled", got)
	}
	e.Gate.open()
	if got := eventData(t, second.all(t), "done")["end"]; got != "proposed" {
		t.Errorf("campaign 2's run: done = %v, want proposed: it was not the one to stop", got)
	}
	if got := e.campaign(two.ID); got.Version != 2 {
		t.Errorf("campaign 2 = %+v, want its proposal saved", got)
	}
	e.settled()
}

// A run whose lease was taken over ends on its own, and must not take the
// entry of the run that replaced it down with it: the Stop button has to find
// the new run.
func TestCancel_ARunThatLostItsLeaseDoesNotHideItsSuccessor(t *testing.T) {
	e := newEnv(t, nil)
	c := e.draft(1)
	e.Gate.hold(2)
	old := e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`)
	e.Gate.waitEntered(t, 1)
	e.Clock.Advance(leaseFor + time.Second) // nobody renewed run 1's lease
	taker := e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`)
	e.Gate.waitEntered(t, 1)

	// Both runs renew; run 2's succeeds and run 1's finds the lease gone, so
	// run 1 stops and persists nothing.
	e.Tick.fire(t, renewEvery, 2)
	e.waitMetric("composer_runner_lease_lost_total", nil, 1)
	if got := eventData(t, old.all(t), "done")["end"]; got != "failed" {
		t.Fatalf("run 1: done = %v, want failed", got)
	}

	r := e.cancel(c.ID.String())

	var answer map[string]string
	if err := json.Unmarshal(r.body, &answer); err != nil || r.status != http.StatusAccepted || answer["run_id"] != runID(2).String() {
		t.Fatalf("cancel = %d %s, want 202 for run 2 (%s)", r.status, r.body, runID(2))
	}
	if got := eventData(t, taker.all(t), "done")["end"]; got != "canceled" {
		t.Errorf("run 2: done = %v, want canceled", got)
	}
}
