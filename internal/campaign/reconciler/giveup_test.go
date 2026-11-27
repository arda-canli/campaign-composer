package reconciler_test

import (
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/reconciler"
	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/providerclient"
)

// How the provider can fail to resolve a message it was asked about: it says
// the message is still accepted, or it has no such message.
var unresolvedAnswers = []struct {
	name     string
	answer   func(p *fakeProvider, id string)
	asResult string // what a message that is not given up on is counted as
}{
	{"still accepted", func(p *fakeProvider, id string) { p.report(id, contract.StatusAccepted, deliveredAt, "") }, "still_accepted"},
	{"a 404", func(*fakeProvider, string) {}, "missing"}, // the fake answers 404 to what it does not know
}

func TestWork_GivesUpOnAMessageTheProviderCannotResolveAfterGiveUpAfter(t *testing.T) {
	for _, tc := range unresolvedAnswers {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, nil) // GiveUpAfter defaults to 24 hours
			c := h.env.SendingCampaign(t, 1)
			m, providerID := h.stuck(t, c, 1, domain.ChannelSMS, 25*time.Hour)
			tc.answer(h.sms, providerID)
			listener := campaigntest.Listen(t, h.env.Pool)

			if err := h.run(t); err != nil {
				t.Fatalf("Work: %v", err)
			}

			got := h.message(t, m.ID)
			if got.State != domain.StateUndelivered || got.ErrorCode != "status_unknown" || got.ProviderMessageID != providerID ||
				got.FinishedAt == nil || !got.FinishedAt.Equal(campaigntest.Epoch) {
				t.Errorf("message = state %s, error %q, provider id %q, finished %v; want undelivered, status_unknown, %q, %v",
					got.State, got.ErrorCode, got.ProviderMessageID, got.FinishedAt, providerID, campaigntest.Epoch)
			}
			code := "status_unknown"
			wantEvents := map[string]eventRow{
				"reconcile:" + m.ID.String() + ":expired": {
					MessageID: m.ID, Status: "undelivered", ProviderID: providerID, Kind: "applied", ErrorCode: &code, OccurredAt: campaigntest.Epoch,
				},
			}
			if diff := cmp.Diff(wantEvents, h.events(t)); diff != "" {
				t.Errorf("delivery_events (-want +got):\n%s", diff)
			}
			if got := h.checked(t, domain.ChannelSMS, "expired"); got != 1 {
				t.Errorf(`reconcile_checked_total{sms,expired} = %v, want 1`, got)
			}
			if got := h.checked(t, domain.ChannelSMS, tc.asResult); got != 0 {
				t.Errorf(`reconcile_checked_total{sms,%s} = %v, want 0: it was given up on, not merely left`, tc.asResult, got)
			}
			logs := h.logs.String()
			for _, want := range []string{"level=WARN", m.ID.String(), providerID} {
				if !strings.Contains(logs, want) {
					t.Errorf("the log lacks %q:\n%s", want, logs)
				}
			}
			if strings.Contains(logs, m.Address) {
				t.Errorf("the log carries the recipient's address:\n%s", logs)
			}
			if n := listener.Drain(t); len(n) != 1 || n[0] != c.ID.String() {
				t.Errorf("notifications = %v, want one for the campaign", n)
			}
			// What the give-up is for: the campaign no longer waits for a message
			// nobody will ever resolve.
			h.sweep(t)
			if got := h.campaignStatus(t, c.ID); got != domain.StatusCompleted {
				t.Errorf("campaign = %s after the sweep, want completed", got)
			}
		})
	}
}

func TestWork_DoesNotGiveUpOnAYoungMessage(t *testing.T) {
	for _, tc := range unresolvedAnswers {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, nil)
			c := h.env.SendingCampaign(t, 1)
			m, providerID := h.stuck(t, c, 1, domain.ChannelSMS, 23*time.Hour)
			tc.answer(h.sms, providerID)

			if err := h.run(t); err != nil {
				t.Fatalf("Work: %v", err)
			}

			if got := h.message(t, m.ID); got.State != domain.StateAccepted {
				t.Errorf("state = %s, want accepted: it is younger than GiveUpAfter", got.State)
			}
			if got := h.checked(t, domain.ChannelSMS, tc.asResult); got != 1 {
				t.Errorf(`reconcile_checked_total{sms,%s} = %v, want 1`, tc.asResult, got)
			}
			if got := h.checked(t, domain.ChannelSMS, "expired"); got != 0 {
				t.Errorf(`reconcile_checked_total{sms,expired} = %v, want 0`, got)
			}
			if got := h.events(t); len(got) != 0 {
				t.Errorf("delivery_events = %v, want none", got)
			}
		})
	}
}

// "Accepted before now - GiveUpAfter" is strict, and the limit is the option's.
func TestWork_GiveUpAfterIsTheOptionsAndItsBoundIsStrict(t *testing.T) {
	h := newHarness(t, func(o *reconciler.Options) { o.GiveUpAfter = time.Hour })
	c := h.env.SendingCampaign(t, 1)
	exactly, exactlyID := h.stuck(t, c, 1, domain.ChannelSMS, time.Hour)
	over, overID := h.stuck(t, c, 2, domain.ChannelSMS, time.Hour+time.Second)
	for _, id := range []string{exactlyID, overID} {
		h.sms.report(id, contract.StatusAccepted, deliveredAt, "")
	}

	if err := h.run(t); err != nil {
		t.Fatalf("Work: %v", err)
	}

	if got := h.message(t, exactly.ID).State; got != domain.StateAccepted {
		t.Errorf("a message accepted exactly GiveUpAfter ago is %s, want accepted", got)
	}
	if got := h.message(t, over.ID).State; got != domain.StateUndelivered {
		t.Errorf("a message accepted a second longer than GiveUpAfter ago is %s, want undelivered", got)
	}
}

// Giving up needs the provider's own word that it cannot resolve the message.
func TestWork_NeverGivesUpWhenTheProviderCannotAnswer(t *testing.T) {
	failures := map[string]error{
		"unavailable":  &providerclient.UnavailableError{Status: 503},
		"rate limited": &providerclient.RateLimitedError{RetryAfter: time.Second},
		"unauthorized": &providerclient.RejectedError{Status: 401, Code: contract.CodeUnauthorized},
		// Another refusal says nothing about whether the message exists.
		"another 4xx": &providerclient.RejectedError{Status: 400, Code: contract.CodeInvalidRequest},
	}
	for name, failure := range failures {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, nil)
			c := h.env.SendingCampaign(t, 1)
			m, providerID := h.stuck(t, c, 1, domain.ChannelSMS, 48*time.Hour)
			h.sms.fail(providerID, failure)

			if err := h.run(t); err != nil {
				t.Fatalf("Work: %v", err)
			}

			if got := h.message(t, m.ID); got.State != domain.StateAccepted {
				t.Errorf("state = %s, want accepted: a provider that cannot answer proves nothing", got.State)
			}
			if got := h.checked(t, domain.ChannelSMS, "expired"); got != 0 {
				t.Errorf(`reconcile_checked_total{sms,expired} = %v, want 0`, got)
			}
			if got := h.events(t); len(got) != 0 {
				t.Errorf("delivery_events = %v, want none", got)
			}
		})
	}
}

// A message that finished is a message that finished, however old.
func TestWork_AnOldMessageTheProviderDeliveredIsDeliveredNotGivenUpOn(t *testing.T) {
	h := newHarness(t, nil)
	c := h.env.SendingCampaign(t, 1)
	m, providerID := h.stuck(t, c, 1, domain.ChannelSMS, 48*time.Hour)
	h.sms.report(providerID, contract.StatusDelivered, deliveredAt, "")

	if err := h.run(t); err != nil {
		t.Fatalf("Work: %v", err)
	}

	got := h.message(t, m.ID)
	if got.State != domain.StateDelivered || got.ErrorCode != "" {
		t.Errorf("message = %s, error %q; want delivered", got.State, got.ErrorCode)
	}
	if got := h.checked(t, domain.ChannelSMS, "expired"); got != 0 {
		t.Errorf(`reconcile_checked_total{sms,expired} = %v, want 0`, got)
	}
}
