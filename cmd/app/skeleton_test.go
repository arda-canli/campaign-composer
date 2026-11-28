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
	MaxInAnySecond      int `json:"max_in_any_second"`
}

// The insight routes of the report screens (T13), read after the run.
type funnelAnswer struct {
	RuleVersion int `json:"rule_version"`
	Customers   int `json:"customers"`
	Steps       []struct {
		Label string `json:"label"`
		Total int    `json:"total"`
		SMS   *int   `json:"sms"`
		Email *int   `json:"email"`
		Both  *int   `json:"both"`
	} `json:"steps"`
	Without []struct {
		Index int    `json:"index"`
		Total int    `json:"total"`
		SMS   *int   `json:"sms"`
		Email *int   `json:"email"`
		Label string `json:"label"`
	} `json:"without"`
	Narrowest *int `json:"narrowest"`
}

type sampleAnswer struct {
	RuleVersion int `json:"rule_version"`
	Customers   []struct {
		FirstName string `json:"first_name"`
		Email     string `json:"email"`
		Phone     string `json:"phone"`
	} `json:"customers"`
}

type channelRun struct {
	Total   int            `json:"total"`
	States  map[string]int `json:"states"`
	Retries int            `json:"retries"`
	Latency struct {
		QueueToAccept     struct{ N int } `json:"queue_to_accept"`
		AcceptToDelivered struct{ N int } `json:"accept_to_delivered"`
	} `json:"latency_ms"`
	Rate struct {
		PeakPerSecond int `json:"peak_per_second"`
		Series        []struct{ N int }
	} `json:"rate"`
}

type runAnswer struct {
	Channels struct {
		SMS   *channelRun `json:"sms"`
		Email *channelRun `json:"email"`
	} `json:"channels"`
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
	created := s.createCampaign(exampleBrief)
	if created.Status != "draft" {
		t.Fatalf("a new campaign is %q, want draft", created.Status)
	}
	run := s.open(http.MethodPost, "/v1/campaigns/"+created.ID+"/compose", map[string]string{"brief": exampleBrief})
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
		t.Fatalf("draft = %+v, want a finished draft with the example's three-condition rule", draft)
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

	// T13: the report screens' numbers, read once after the run, agree with the
	// run itself.
	t.Run("the insight routes agree with the run", func(t *testing.T) {
		// The funnel narrows to exactly the audience, and counts each channel's
		// consented share of it (all three of them consented).
		fun := getJSON[funnelAnswer](s, "/v1/campaigns/"+created.ID+"/funnel")
		last := fun.Steps[len(fun.Steps)-1]
		if fun.RuleVersion != final.Version || len(fun.Steps) != 4 || len(fun.Without) != 3 {
			t.Fatalf("funnel = %+v, want 4 steps and 3 leave-one-outs for the example's three conditions", fun)
		}
		if last.Total != 3 || last.SMS == nil || *last.SMS != 3 || last.Email == nil || *last.Email != 3 {
			t.Errorf("the funnel's last step = %+v, want the audience: 3 customers, 3 on each channel", last)
		}
		if fun.Steps[0].Label != "All customers" || fun.Steps[0].Total != fun.Customers || fun.Steps[0].SMS != nil {
			t.Errorf("the funnel's first step = %+v, want everyone with no per-channel count", fun.Steps[0])
		}
		if fun.Narrowest == nil || *fun.Narrowest < 0 || *fun.Narrowest > 2 {
			t.Errorf("narrowest = %v, want the index of one of the three conditions", fun.Narrowest)
		}

		// The sample is the audience's own people, with their addresses masked.
		sample := getJSON[sampleAnswer](s, "/v1/campaigns/"+created.ID+"/sample")
		if len(sample.Customers) != 3 {
			t.Fatalf("sample = %+v, want the three customers of the audience", sample)
		}
		for _, c := range sample.Customers {
			if !strings.Contains(c.Email, "*") || !strings.Contains(c.Phone, "*") || strings.Contains(c.Email, "ayse@") || strings.Contains(c.Email, "bora@") || strings.Contains(c.Email, "cem@") {
				t.Errorf("sample customer %+v: want the email and the phone masked", c)
			}
		}
		if first := getJSON[sampleAnswer](s, "/v1/campaigns/"+created.ID+"/sample"); first.Customers[0].FirstName != sample.Customers[0].FirstName {
			t.Errorf("two reads of the sample began with %q and %q, want the same people", sample.Customers[0].FirstName, first.Customers[0].FirstName)
		}

		// The stats are our database's own count of the run.
		run := getJSON[runAnswer](s, "/v1/campaigns/"+created.ID+"/stats")
		for name, ch := range map[string]*channelRun{"sms": run.Channels.SMS, "email": run.Channels.Email} {
			if ch == nil {
				t.Errorf("%s stats are null after a run that sent on it", name)
				continue
			}
			if ch.Total != 3 || ch.States["delivered"] != final.Counts[name]["delivered"] || ch.States["delivered"] != 3 {
				t.Errorf("%s stats: total %d, delivered %d; want 3 and 3, as the campaign's own counts say", name, ch.Total, ch.States["delivered"])
			}
			if ch.Latency.QueueToAccept.N != 3 || ch.Latency.AcceptToDelivered.N != 3 || ch.Retries != 0 {
				t.Errorf("%s latency counts %d and %d, retries %d; want 3, 3 and 0", name, ch.Latency.QueueToAccept.N, ch.Latency.AcceptToDelivered.N, ch.Retries)
			}
			accepted := 0
			for _, p := range ch.Rate.Series {
				accepted += p.N
			}
			if accepted != 3 || ch.Rate.PeakPerSecond < 1 || ch.Rate.PeakPerSecond > 3 {
				t.Errorf("%s rate: %d accepted in the series, peak %d a second; want 3 and 1 to 3", name, accepted, ch.Rate.PeakPerSecond)
			}
		}

		// S1, measured by the provider: nothing it accepted exceeded the cap, and
		// it saw at least the one burst there was.
		for name, ch := range map[string]*channelStats{"sms": stats.SMS, "email": stats.Email} {
			if ch == nil || ch.MaxInAnySecond < 1 || ch.MaxInAnySecond > 3 || ch.MaxInAnySecond > defaultRatePerSec {
				t.Errorf("%s max_in_any_second = %+v, want between 1 and 3 and never over the %d a second cap", name, ch, defaultRatePerSec)
			}
		}

		// The status screen: every queue is listed, the send queues have drained,
		// and the pacer is at its target and not paused.
		sys := getJSON[systemOf](s, "/v1/system")
		var queues []string
		for _, q := range sys.Queues {
			queues = append(queues, q.Name)
			if (q.Name == "send_sms" || q.Name == "send_email") && q.Available+q.Running+q.Retryable+q.Scheduled != 0 {
				t.Errorf("queue %+v still holds work after the campaign completed", q)
			}
		}
		if !slices.Equal(queues, []string{"send_sms", "send_email", "default"}) {
			t.Errorf("queues = %v, want the three of ours in order", queues)
		}
		if len(sys.Pacer) != 2 {
			t.Errorf("pacer = %+v, want both channels", sys.Pacer)
		}
		for _, p := range sys.Pacer {
			if p.TargetPerSec != 90 || p.Paused {
				t.Errorf("pacer %+v, want the default target of 90 a second and no pause", p)
			}
		}
	})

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
