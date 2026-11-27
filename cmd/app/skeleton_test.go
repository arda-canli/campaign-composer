package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/crm/crmtest"
	"github.com/arda-canli/campaign-composer/internal/platform/service/servicetest"
)

// statusEvent is a "status" event of the live stream.
type statusEvent struct {
	Status string         `json:"status"`
	Totals map[string]int `json:"totals"`
}

// providerStats is GET /v1/campaigns/{id}/provider-stats.
type providerStats struct {
	SMS   *channelStats `json:"sms"`
	Email *channelStats `json:"email"`
}

type channelStats struct {
	Accepted            int `json:"accepted"`
	DuplicateRecipients int `json:"duplicate_recipients"`
	MaxPerRecipient     int `json:"max_per_recipient"`
}

// Row 2, the walking skeleton proven in-process: a marketer signs in, writes a
// brief, Claude (the demo LLM) proposes the audience and the copy over a
// stream, the marketer approves, a worker sends through the two services,
// their callbacks complete the campaign, and the services themselves report
// that nobody got a message twice.
//
// Every process of the stack runs as it does under compose (the crm, both
// services, the api role and a worker role), on real databases and real HTTP;
// only the container boundary is missing. Nothing here sleeps: each wait is on
// a condition, with a generous deadline.
func TestWalkingSkeleton_BriefToDeliveredWithNobodyMessagedTwice(t *testing.T) {
	audience := []crmtest.Customer{cartAbandoner("ayse", "Ayşe"), cartAbandoner("bora", "Bora"), cartAbandoner("cem", "Cem")}
	s := newStack(t, stackOptions{customers: append(audience, bystanders()...), worker: true})

	// Nothing is reachable before signing in.
	if status, _ := anonymous(t, s, http.MethodGet, "/v1/campaigns", nil); status != http.StatusUnauthorized {
		t.Fatalf("GET /v1/campaigns without a session = %d, want 401", status)
	}
	s.login()
	app := getJSON[struct {
		Environment string `json:"environment"`
		LLM         struct{ Mode, Model string }
		User        struct {
			DisplayName string `json:"display_name"`
		} `json:"user"`
	}](s, "/v1/app")
	if app.Environment != "demo" || app.LLM.Mode != "demo" || app.User.DisplayName != demoName {
		t.Fatalf("GET /v1/app = %+v, want the demo with the mock LLM, signed in as %q", app, demoName)
	}

	// F1/F2: the brief becomes a validated audience and streamed copy.
	created := s.createCampaign(caseBrief)
	if created.Status != "draft" {
		t.Fatalf("a new campaign is %q, want draft", created.Status)
	}
	run := s.open(http.MethodPost, "/v1/campaigns/"+created.ID+"/compose", map[string]string{"brief": caseBrief})
	frames := run.until(t, "the end of the compose run", func(f frame) bool { return f.event == "done" })
	names := events(frames)
	proposal, done := slices.Index(names, "proposal"), slices.Index(names, "done")
	if proposal < 0 || proposal > done || !slices.Contains(names, "draft") {
		t.Fatalf("the run's events were %v, want streamed draft events and a proposal before done", names)
	}
	var end struct {
		End string `json:"end"`
	}
	if err := json.Unmarshal([]byte(frames[done].data), &end); err != nil || end.End != "proposed" {
		t.Fatalf("the run ended %q (err %v), want proposed; events %v", end.End, err, names)
	}

	// F3: the draft is saved, valid, and sized.
	draft := getJSON[campaignView](s, "/v1/campaigns/"+created.ID)
	if draft.Status != "draft" || draft.Composing || draft.Rule == nil || len(draft.Rule.Conditions) != 3 {
		t.Fatalf("draft = %+v, want a finished draft with the spec's three-condition rule", draft)
	}
	if draft.SMSBody == "" || draft.EmailSubject == "" || draft.EmailBody == "" || !slices.Equal(draft.Channels, []string{"sms", "email"}) {
		t.Fatalf("draft copy = sms %q, subject %q, channels %v; want both channels written", draft.SMSBody, draft.EmailSubject, draft.Channels)
	}
	if draft.Audience == nil || draft.Audience.Total != 3 || draft.Audience.SMS != 3 || draft.Audience.Email != 3 {
		t.Fatalf("audience = %+v, want the three customers of the crm who added to their cart in İstanbul and did not buy", draft.Audience)
	}

	// F3/F4/F5: approve, and watch the campaign send and complete on the live stream.
	live := s.open(http.MethodGet, "/v1/campaigns/"+created.ID+"/live", nil)
	status, body := s.call(http.MethodPost, "/v1/campaigns/"+created.ID+"/approve", map[string]int{"version": draft.Version})
	if status != http.StatusAccepted {
		t.Fatalf("approve = %d: %s, want 202", status, body)
	}
	var approved campaignView
	if err := json.Unmarshal(body, &approved); err != nil || approved.Status != "approving" || approved.ApprovedBy == nil || *approved.ApprovedBy != demoName {
		t.Fatalf("approved campaign = %s (err %v), want approving, approved by %q", body, err, demoName)
	}

	var last statusEvent
	live.until(t, "the campaign to complete", func(f frame) bool {
		if f.event != "status" {
			return false
		}
		if err := json.Unmarshal([]byte(f.data), &last); err != nil {
			t.Fatalf("a status event is not JSON: %v\n%s", err, f.data)
		}
		return last.Status == "completed" || last.Status == "failed"
	})
	if last.Status != "completed" {
		t.Fatalf("the campaign ended %q, want completed; last status %+v", last.Status, last)
	}

	final := getJSON[campaignView](s, "/v1/campaigns/"+created.ID)
	if final.Status != "completed" || final.FailureReason != nil {
		t.Fatalf("final campaign = %+v, want completed with no failure", final)
	}
	for _, ch := range []string{"sms", "email"} {
		if got := final.Counts[ch]["delivered"]; got != 3 {
			t.Fatalf("%s delivered = %d, want 3 (counts %v)", ch, got, final.Counts[ch])
		}
	}

	// The completion came from the services' signed callbacks, which the api
	// received without a session and verified, and not from the reconciler that
	// recovers lost ones.
	_, metrics := servicetest.Get(t, s.url("/metrics"))
	for _, want := range []string{
		`callbacks_total{channel="sms",result="applied"} 3`, `callbacks_total{channel="email",result="applied"} 3`,
		`callback_signature_failures_total{channel="sms",reason="mismatch"} 0`, `callback_signature_failures_total{channel="email",reason="mismatch"} 0`,
	} {
		if !strings.Contains(metrics, want) {
			t.Errorf("the api's /metrics lacks %q:\n%s", want, grepLines(metrics, "callback"))
		}
	}
	if strings.Contains(s.workerLogs.String(), "reconciled a message") {
		t.Error("the worker's reconciler had to recover messages: the callbacks did not arrive")
	}

	// S2, measured by the services themselves and read through the api: each
	// accepted three messages, and no recipient got more than one.
	stats := getJSON[providerStats](s, "/v1/campaigns/"+created.ID+"/provider-stats")
	for name, ch := range map[string]*channelStats{"sms": stats.SMS, "email": stats.Email} {
		switch {
		case ch == nil:
			t.Errorf("%s stats are null, want the service's numbers", name)
		case ch.Accepted != 3 || ch.DuplicateRecipients != 0 || ch.MaxPerRecipient != 1:
			t.Errorf("%s stats = %+v, want 3 accepted, 0 duplicate recipients and at most 1 message per recipient", name, *ch)
		}
	}

	// The marketer's words, the copy and the customers' names stay out of the
	// logs (rules §6).
	for name, logs := range map[string]string{"api": s.logs.String(), "worker": s.workerLogs.String()} {
		for _, private := range []string{"sepetine ürün ekleyip", "Ayşe", "Bora", "Cem", draft.SMSBody, draft.EmailSubject, "@example.com", "+90555"} {
			if strings.Contains(logs, private) {
				t.Errorf("the %s logs carry %q", name, private)
			}
		}
	}
}
