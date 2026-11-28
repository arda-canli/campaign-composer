package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/composer/llm/demo"
	"github.com/arda-canli/campaign-composer/internal/crm/crmtest"
)

// The additions of T14, each seen through the whole api process: the fields the
// screens had to guess are real over HTTP, and the two new behaviours (the
// pacing of a live snapshot, the compose cancel) are wired to their packages.

// GET /v1/app carries the CRM's size, read from the catalog cache the funnel
// and the composer already use.
func TestUIContract_AppReportsTheCustomersOfTheCrm(t *testing.T) {
	s := newStack(t, stackOptions{customers: append([]crmtest.Customer{cartAbandoner("ayse", "Ayşe")}, bystanders()...)})
	s.login()

	got := getJSON[struct {
		Customers *int `json:"customers"`
	}](s, "/v1/app")

	if got.Customers == nil || *got.Customers != 3 {
		t.Errorf("customers = %v, want the 3 customers of the crm", got.Customers)
	}
}

// The list says which channels a campaign uses and whether it has a rule, and a
// composed draft has both, which a fresh one has neither.
func TestUIContract_TheCampaignListCarriesChannelsRuleAndFailureReason(t *testing.T) {
	s := newStack(t, stackOptions{customers: append([]crmtest.Customer{cartAbandoner("ayse", "Ayşe")}, bystanders()...)})
	s.login()
	fresh := s.createCampaign("a fresh brief that is never composed")
	composed := s.createCampaign(exampleBrief)
	run := s.open(http.MethodPost, "/v1/campaigns/"+composed.ID+"/compose", map[string]string{"brief": exampleBrief})
	run.until(t, "the end of the compose run", func(f frame) bool { return f.event == "done" })

	list := getJSON[struct {
		Campaigns []struct {
			ID            string   `json:"id"`
			FailureReason *string  `json:"failure_reason"`
			Channels      []string `json:"channels"`
			HasRule       bool     `json:"has_rule"`
		} `json:"campaigns"`
	}](s, "/v1/campaigns")

	type facts struct {
		ID       string
		Failure  *string
		Channels []string
		HasRule  bool
	}
	var got []facts
	for _, c := range list.Campaigns {
		got = append(got, facts{c.ID, c.FailureReason, c.Channels, c.HasRule})
	}
	want := []facts{
		{composed.ID, nil, []string{"sms", "email"}, true},
		{fresh.ID, nil, []string{}, false},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("the list (-want +got):\n%s", diff)
	}
}

// A step event carries the number of its tool call, shared by its start and its
// end, so the routing slip can key its rows.
func TestUIContract_ComposeStepEventsCarryASeqSharedByAStartAndItsEnd(t *testing.T) {
	s := newStack(t, stackOptions{customers: append([]crmtest.Customer{cartAbandoner("ayse", "Ayşe")}, bystanders()...)})
	s.login()
	c := s.createCampaign(exampleBrief)

	run := s.open(http.MethodPost, "/v1/campaigns/"+c.ID+"/compose", map[string]string{"brief": exampleBrief})
	frames := run.until(t, "the end of the compose run", func(f frame) bool { return f.event == "done" })

	type step struct {
		Seq   int    `json:"seq"`
		Tool  string `json:"tool"`
		Phase string `json:"phase"`
	}
	var steps []step
	for _, f := range frames {
		if f.event != "step" {
			continue
		}
		var st step
		if err := json.Unmarshal([]byte(f.data), &st); err != nil {
			t.Fatalf("a step event is not JSON: %v\n%s", err, f.data)
		}
		steps = append(steps, st)
	}
	if len(steps) < 2 {
		t.Fatalf("the run had %d step events, want at least a start and an end", len(steps))
	}
	open := map[int]string{}
	last := 0
	for _, st := range steps {
		switch st.Phase {
		case "start":
			if st.Seq != last+1 {
				t.Errorf("step %+v started with seq %d after %d: the numbers must count the calls from 1", st, st.Seq, last)
			}
			last = st.Seq
			open[st.Seq] = st.Tool
		default:
			if open[st.Seq] != st.Tool {
				t.Errorf("step %+v ended seq %d, which started %q: a start and its end share a seq", st, st.Seq, open[st.Seq])
			}
			delete(open, st.Seq)
		}
	}
	if len(open) != 0 {
		t.Errorf("calls that started and never ended: %v", open)
	}
}

// liveSnapshot is the part of a live "status" event the pacing tests read.
type liveSnapshot struct {
	Status string `json:"status"`
	Pacing map[string]struct {
		Paused      bool    `json:"paused"`
		PausedUntil *string `json:"paused_until"`
	} `json:"pacing"`
}

// An approved campaign that nothing sends yet (no worker runs in this stack) is
// approving, and its live snapshots say how each of its channels' throttle
// stands, a pause included: that is the conveyor's jam.
func TestUIContract_TheLiveSnapshotOfAnApprovingCampaignCarriesThePacingOfItsChannels(t *testing.T) {
	s := newStack(t, stackOptions{customers: append([]crmtest.Customer{cartAbandoner("ayse", "Ayşe")}, bystanders()...)})
	s.login()
	c := s.createCampaign(exampleBrief)
	run := s.open(http.MethodPost, "/v1/campaigns/"+c.ID+"/compose", map[string]string{"brief": exampleBrief})
	run.until(t, "the end of the compose run", func(f frame) bool { return f.event == "done" })
	draft := getJSON[campaignView](s, "/v1/campaigns/"+c.ID)

	live := s.open(http.MethodGet, "/v1/campaigns/"+c.ID+"/live", nil)
	first := decodeSnapshot(t, live.next(t, "the first status"))
	if first.Status != "draft" || first.Pacing != nil {
		t.Fatalf("snapshot of a draft = %+v, want pacing null", first)
	}
	if status, body := s.call(http.MethodPost, "/v1/campaigns/"+c.ID+"/approve", map[string]int{"version": draft.Version}); status != http.StatusAccepted {
		t.Fatalf("approve = %d: %s", status, body)
	}

	var approving liveSnapshot
	live.until(t, "a status of the approving campaign with its pacing", func(f frame) bool {
		if f.event != "status" {
			return false
		}
		approving = decodeSnapshot(t, f)
		return approving.Status == "approving" && approving.Pacing != nil
	})
	if p := approving.Pacing; len(p) != 2 || p["sms"].Paused || p["email"].Paused {
		t.Fatalf("pacing = %+v, want both channels present and running", p)
	}

	// A 429's pause on the SMS channel shows on a later snapshot of the same
	// campaign: the hub's heartbeat re-reads campaigns that are still moving.
	if _, err := s.pool.Exec(t.Context(), `UPDATE channel_throttle SET paused_until = clock_timestamp() + interval '1 hour' WHERE channel = 'sms'`); err != nil {
		t.Fatal(err)
	}
	var paused liveSnapshot
	live.until(t, "a status that shows the SMS channel paused", func(f frame) bool {
		if f.event != "status" {
			return false
		}
		paused = decodeSnapshot(t, f)
		return paused.Pacing["sms"].Paused
	})
	if paused.Pacing["sms"].PausedUntil == nil || paused.Pacing["email"].Paused {
		t.Errorf("pacing = %+v, want SMS paused until a time and email running", paused.Pacing)
	}
}

func decodeSnapshot(t *testing.T, f frame) liveSnapshot {
	t.Helper()
	if f.event != "status" {
		t.Fatalf("event = %q, want status", f.event)
	}
	var snap liveSnapshot
	if err := json.Unmarshal([]byte(f.data), &snap); err != nil {
		t.Fatalf("a status event is not JSON: %v\n%s", err, f.data)
	}
	return snap
}

// The Stop button: a live run is cancelled through the api, its stream ends as
// canceled, the draft is as it was, and the campaign can be composed again at
// once.
func TestUIContract_CancelStopsALiveComposeRunAndFreesTheCampaign(t *testing.T) {
	gate := newGatedLLM(t, demo.New(demo.Options{}))
	s := newStack(t, stackOptions{customers: append([]crmtest.Customer{cartAbandoner("ayse", "Ayşe")}, bystanders()...), llm: gate})
	s.login()
	c := s.createCampaign(exampleBrief)
	run := s.open(http.MethodPost, "/v1/campaigns/"+c.ID+"/compose", map[string]string{"brief": exampleBrief})
	run.next(t, "the run's first event")
	gate.waitEntered(t)

	status, body := s.call(http.MethodPost, "/v1/campaigns/"+c.ID+"/compose/cancel", nil)

	if status != http.StatusAccepted {
		t.Fatalf("cancel = %d: %s, want 202", status, body)
	}
	var answer struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal(body, &answer); err != nil || answer.RunID == "" {
		t.Errorf("answer = %s (err %v), want a run_id", body, err)
	}
	frames := run.until(t, "the end of the stream", func(f frame) bool { return f.event == "done" })
	var done struct {
		End string `json:"end"`
	}
	if err := json.Unmarshal([]byte(frames[len(frames)-1].data), &done); err != nil || done.End != "canceled" {
		t.Errorf("done = %s (err %v), want end canceled; events %v", frames[len(frames)-1].data, err, events(frames))
	}
	if slices.Contains(events(frames), "error") {
		t.Errorf("events = %v: a cancel is not an error", events(frames))
	}
	after := getJSON[campaignView](s, "/v1/campaigns/"+c.ID)
	if after.Composing || after.Version != c.Version || after.SMSBody != "" {
		t.Errorf("after the cancel: composing %v, version %d, sms %q; want the draft as it was, free", after.Composing, after.Version, after.SMSBody)
	}

	// Idle now: a second cancel has nothing to stop.
	if status, body := s.call(http.MethodPost, "/v1/campaigns/"+c.ID+"/compose/cancel", nil); status != http.StatusConflict {
		t.Errorf("cancel of an idle campaign = %d: %s, want 409", status, body)
	}
	gate.open()
	again := s.open(http.MethodPost, "/v1/campaigns/"+c.ID+"/compose", map[string]string{"brief": exampleBrief})
	frames = again.until(t, "the end of the next run", func(f frame) bool { return f.event == "done" })
	if err := json.Unmarshal([]byte(frames[len(frames)-1].data), &done); err != nil || done.End != "proposed" {
		t.Errorf("the next run ended %q (err %v), want proposed", done.End, err)
	}
}
