package reconciler_test

import (
	"context"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"

	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/reconciler"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/providerclient"
)

func TestArgs_KindIsStable(t *testing.T) {
	// It is stored in river_job rows, so renaming it would orphan queued jobs.
	if got := (reconciler.ReconcileArgs{}).Kind(); got != "message.reconcile" {
		t.Errorf("Kind = %q", got)
	}
}

// deliveredAt is when the provider says its message reached the handset: after
// it was accepted, long before the reconciler looked.
var deliveredAt = campaigntest.Epoch.Add(-9 * time.Minute)

func TestWork_AppliesADeliveredReportLikeACallback(t *testing.T) {
	h := newHarness(t, nil)
	c := h.env.SendingCampaign(t, 1)
	m, providerID := h.stuck(t, c, 1, domain.ChannelSMS, 10*time.Minute)
	h.sms.report(providerID, contract.StatusDelivered, deliveredAt, "")
	listener := campaigntest.Listen(t, h.env.Pool)

	if err := h.run(t); err != nil {
		t.Fatalf("Work: %v", err)
	}

	got := h.message(t, m.ID)
	if got.State != domain.StateDelivered || got.ProviderMessageID != providerID || got.ErrorCode != "" ||
		got.FinishedAt == nil || !got.FinishedAt.Equal(deliveredAt) {
		t.Errorf("message = state %s, provider id %q, error %q, finished %v; want delivered, %q, none, %v",
			got.State, got.ProviderMessageID, got.ErrorCode, got.FinishedAt, providerID, deliveredAt)
	}
	wantEvents := map[string]eventRow{
		"reconcile:" + m.ID.String() + ":delivered": {
			MessageID: m.ID, Status: "delivered", ProviderID: providerID, Kind: "applied", OccurredAt: deliveredAt,
		},
	}
	if diff := cmp.Diff(wantEvents, h.events(t)); diff != "" {
		t.Errorf("delivery_events (-want +got):\n%s", diff)
	}
	if n := listener.Drain(t); len(n) != 1 || n[0] != c.ID.String() {
		t.Errorf("notifications = %v, want one for the campaign", n)
	}
	if got := h.checked(t, domain.ChannelSMS, "applied"); got != 1 {
		t.Errorf(`reconcile_checked_total{sms,applied} = %v, want 1`, got)
	}
	if sms, email := h.stuckGauge(t, domain.ChannelSMS), h.stuckGauge(t, domain.ChannelEmail); sms != 1 || email != 0 {
		t.Errorf("reconcile_stuck = %v sms, %v email; want 1 and 0", sms, email)
	}
}

func TestWork_StoresTheErrorCodeOfAnUndeliveredReport(t *testing.T) {
	h := newHarness(t, nil)
	c := h.env.SendingCampaign(t, 1)
	m, providerID := h.stuck(t, c, 1, domain.ChannelEmail, 10*time.Minute)
	h.email.report(providerID, contract.StatusUndelivered, deliveredAt, "bounced")

	if err := h.run(t); err != nil {
		t.Fatalf("Work: %v", err)
	}

	got := h.message(t, m.ID)
	if got.State != domain.StateUndelivered || got.ErrorCode != "bounced" {
		t.Errorf("message = state %s, error %q; want undelivered and bounced", got.State, got.ErrorCode)
	}
	code := "bounced"
	wantEvents := map[string]eventRow{
		"reconcile:" + m.ID.String() + ":undelivered": {
			MessageID: m.ID, Status: "undelivered", ProviderID: providerID, Kind: "applied", ErrorCode: &code, OccurredAt: deliveredAt,
		},
	}
	if diff := cmp.Diff(wantEvents, h.events(t)); diff != "" {
		t.Errorf("delivery_events (-want +got):\n%s", diff)
	}
	if got := h.checked(t, domain.ChannelEmail, "applied"); got != 1 {
		t.Errorf(`reconcile_checked_total{email,applied} = %v, want 1`, got)
	}
}

// A report with no time would stamp the message as finished in the year 1.
func TestWork_AReportWithoutATimeIsStampedWithNow(t *testing.T) {
	h := newHarness(t, nil)
	c := h.env.SendingCampaign(t, 1)
	m, providerID := h.stuck(t, c, 1, domain.ChannelSMS, 10*time.Minute)
	h.sms.report(providerID, contract.StatusDelivered, time.Time{}, "")

	if err := h.run(t); err != nil {
		t.Fatalf("Work: %v", err)
	}

	if got := h.message(t, m.ID); got.FinishedAt == nil || !got.FinishedAt.Equal(campaigntest.Epoch) {
		t.Errorf("finished_at = %v, want the clock's now %v", got.FinishedAt, campaigntest.Epoch)
	}
}

// The real callback was only late. It must find the message finished, change
// nothing, and the next run must not ask about it again.
func TestWork_ALateRealCallbackIsStaleAndTheNextRunFindsNothing(t *testing.T) {
	h := newHarness(t, nil)
	c := h.env.SendingCampaign(t, 1)
	m, providerID := h.stuck(t, c, 1, domain.ChannelSMS, 10*time.Minute)
	h.sms.report(providerID, contract.StatusDelivered, deliveredAt, "")
	listener := campaigntest.Listen(t, h.env.Pool)
	if err := h.run(t); err != nil {
		t.Fatalf("Work: %v", err)
	}
	before := h.message(t, m.ID)

	res, err := h.env.Store.ApplyDeliveryEvent(t.Context(), store.DeliveryEvent{
		EventID: "evt_real", ProviderMessageID: providerID, MessageID: m.ID, Channel: domain.ChannelSMS,
		Status: domain.StateDelivered, OccurredAt: deliveredAt.Add(time.Second),
	})
	if err != nil || res != store.ResultStale {
		t.Fatalf("the late callback = %q, %v; want stale", res, err)
	}
	if diff := cmp.Diff(before, h.message(t, m.ID)); diff != "" {
		t.Errorf("the late callback changed the message (-before +after):\n%s", diff)
	}
	if err := h.run(t); err != nil {
		t.Fatalf("second Work: %v", err)
	}

	if got := h.sms.askedIDs(); !slices.Equal(got, []string{providerID}) {
		t.Errorf("the provider was asked about %v, want it once", got)
	}
	if got := h.stuckGauge(t, domain.ChannelSMS); got != 0 {
		t.Errorf("reconcile_stuck{sms} = %v after the second run, want 0", got)
	}
	if got := h.checked(t, domain.ChannelSMS, "applied"); got != 1 {
		t.Errorf(`reconcile_checked_total{sms,applied} = %v, want 1`, got)
	}
	// One effect: the reconciler's notification. The stale callback adds none.
	if n := listener.Drain(t); len(n) != 1 {
		t.Errorf("notifications = %v, want exactly one", n)
	}
}

// Two instances can overlap while leadership changes, and a callback can land
// while a run is mid-way. Both look like a message listed as stuck that has
// since finished: the report must be counted as what it is and change nothing.
func TestWork_AMessageThatFinishedAfterItWasListedIsStaleOrDuplicate(t *testing.T) {
	h := newHarness(t, nil)
	c := h.env.SendingCampaign(t, 1)
	byCallback, byCallbackID := h.stuck(t, c, 1, domain.ChannelSMS, 10*time.Minute)
	byReconciler, byReconcilerID := h.stuck(t, c, 2, domain.ChannelSMS, 10*time.Minute)
	for _, id := range []string{byCallbackID, byReconcilerID} {
		h.sms.report(id, contract.StatusDelivered, deliveredAt, "")
	}
	listed, err := h.env.Store.StuckAccepted(t.Context(), domain.ChannelSMS, campaigntest.Epoch, 10)
	if err != nil || len(listed) != 2 {
		t.Fatalf("StuckAccepted = %v, %v; want both messages", listed, err)
	}
	// One finishes by a real callback, the other by another reconciler run.
	if res, err := h.env.Store.ApplyDeliveryEvent(t.Context(), store.DeliveryEvent{
		EventID: "evt_real", ProviderMessageID: byCallbackID, MessageID: byCallback.ID, Channel: domain.ChannelSMS,
		Status: domain.StateDelivered, OccurredAt: deliveredAt,
	}); err != nil || res != store.ResultApplied {
		t.Fatalf("callback = %q, %v", res, err)
	}
	if res, err := h.env.Store.ApplyDeliveryEvent(t.Context(), store.DeliveryEvent{
		EventID: "reconcile:" + byReconciler.ID.String() + ":delivered", ProviderMessageID: byReconcilerID, MessageID: byReconciler.ID,
		Channel: domain.ChannelSMS, Status: domain.StateDelivered, OccurredAt: deliveredAt,
	}); err != nil || res != store.ResultApplied {
		t.Fatalf("earlier reconcile = %q, %v", res, err)
	}
	stale := newHarnessOn(t, h, func(o *reconciler.Options) {
		o.Store = listedStore{Store: h.env.Store, lists: map[domain.Channel][]store.StuckMessage{domain.ChannelSMS: listed}}
	})
	listener := campaigntest.Listen(t, h.env.Pool)

	if err := stale.run(t); err != nil {
		t.Fatalf("Work: %v", err)
	}

	if got := stale.checked(t, domain.ChannelSMS, "stale"); got != 1 {
		t.Errorf(`reconcile_checked_total{sms,stale} = %v, want 1 (finished by a callback)`, got)
	}
	if got := stale.checked(t, domain.ChannelSMS, "duplicate"); got != 1 {
		t.Errorf(`reconcile_checked_total{sms,duplicate} = %v, want 1 (finished by an earlier reconcile)`, got)
	}
	if got := stale.checked(t, domain.ChannelSMS, "applied"); got != 0 {
		t.Errorf(`reconcile_checked_total{sms,applied} = %v, want 0`, got)
	}
	if n := listener.Drain(t); len(n) != 0 {
		t.Errorf("notifications = %v, want none: nothing changed", n)
	}
}

func TestWork_AMessageStillAcceptedAtTheProviderIsLeftAlone(t *testing.T) {
	h := newHarness(t, nil)
	c := h.env.SendingCampaign(t, 1)
	m, providerID := h.stuck(t, c, 1, domain.ChannelSMS, 10*time.Minute)
	h.sms.report(providerID, contract.StatusAccepted, campaigntest.Epoch.Add(-10*time.Minute), "")
	listener := campaigntest.Listen(t, h.env.Pool)

	if err := h.run(t); err != nil {
		t.Fatalf("Work: %v", err)
	}

	if got := h.message(t, m.ID); got.State != domain.StateAccepted {
		t.Errorf("state = %s, want accepted", got.State)
	}
	if got := h.events(t); len(got) != 0 {
		t.Errorf("delivery_events = %v, want none", got)
	}
	if n := listener.Drain(t); len(n) != 0 {
		t.Errorf("notifications = %v, want none", n)
	}
	if got := h.checked(t, domain.ChannelSMS, "still_accepted"); got != 1 {
		t.Errorf(`reconcile_checked_total{sms,still_accepted} = %v, want 1`, got)
	}
}

// A status outside the contract is the provider's bug; the message is left
// as it is and the report is counted apart from the normal "still accepted".
func TestWork_AStatusOutsideTheContractIsLeftAloneAndCountedApart(t *testing.T) {
	h := newHarness(t, nil)
	c := h.env.SendingCampaign(t, 1)
	m, providerID := h.stuck(t, c, 1, domain.ChannelSMS, 10*time.Minute)
	h.sms.report(providerID, "sent", deliveredAt, "")

	if err := h.run(t); err != nil {
		t.Fatalf("Work: %v", err)
	}

	if got := h.message(t, m.ID); got.State != domain.StateAccepted {
		t.Errorf("state = %s, want accepted", got.State)
	}
	if got := h.checked(t, domain.ChannelSMS, "unknown_status"); got != 1 {
		t.Errorf(`reconcile_checked_total{sms,unknown_status} = %v, want 1`, got)
	}
	if got := h.checked(t, domain.ChannelSMS, "still_accepted"); got != 0 {
		t.Errorf(`reconcile_checked_total{sms,still_accepted} = %v, want 0`, got)
	}
}

func TestWork_AMessageTheProviderDoesNotKnowIsWarnedAboutByIDsOnly(t *testing.T) {
	tests := []struct {
		name string
		err  error // nil: the fake has no answer, which is a 404
	}{
		{"404", nil},
		{"another 4xx", &providerclient.RejectedError{Status: 400, Code: contract.CodeInvalidRequest, Detail: "no"}},
		{"a 410", &providerclient.RejectedError{Status: 410, Detail: "gone"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, nil)
			c := h.env.SendingCampaign(t, 1)
			m, providerID := h.stuck(t, c, 1, domain.ChannelSMS, 10*time.Minute)
			if tc.err != nil {
				h.sms.fail(providerID, tc.err)
			}

			if err := h.run(t); err != nil {
				t.Fatalf("Work: %v", err)
			}

			if got := h.message(t, m.ID); got.State != domain.StateAccepted {
				t.Errorf("state = %s, want accepted", got.State)
			}
			if got := h.checked(t, domain.ChannelSMS, "missing"); got != 1 {
				t.Errorf(`reconcile_checked_total{sms,missing} = %v, want 1`, got)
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
			if h.errorLines() != 0 {
				t.Errorf("a message the provider does not know is a warning, not an error:\n%s", logs)
			}
		})
	}
}

// Our token being wrong is one problem for the whole channel, not one per
// message: every further question would be refused the same way.
func TestWork_ARefusedTokenStopsTheChannelAndIsReportedOnce(t *testing.T) {
	for _, status := range []int{401, 403} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			// One at a time, so that "stops" means the second question is not asked.
			h := newHarness(t, func(o *reconciler.Options) { o.Parallel = 1 })
			c := h.env.SendingCampaign(t, 1)
			var ids []string
			for n := uint(1); n <= 3; n++ {
				_, id := h.stuck(t, c, n, domain.ChannelSMS, time.Duration(40-n*10)*time.Minute)
				h.sms.fail(id, &providerclient.RejectedError{Status: status, Code: contract.CodeUnauthorized, Detail: "bad token"})
				ids = append(ids, id)
			}
			email, emailID := h.stuck(t, c, 4, domain.ChannelEmail, 10*time.Minute)
			h.email.report(emailID, contract.StatusDelivered, deliveredAt, "")

			if err := h.run(t); err != nil {
				t.Fatalf("Work: %v, want nil: a refused token is not a failed job", err)
			}

			if got := h.sms.askedIDs(); !slices.Equal(got, ids[:1]) {
				t.Errorf("sms was asked about %v, want only the oldest, %v", got, ids[:1])
			}
			if got := h.checked(t, domain.ChannelSMS, "unauthorized"); got != 1 {
				t.Errorf(`reconcile_checked_total{sms,unauthorized} = %v, want 1`, got)
			}
			if got := h.checked(t, domain.ChannelSMS, "missing"); got != 0 {
				t.Errorf(`reconcile_checked_total{sms,missing} = %v, want 0`, got)
			}
			if got := h.message(t, email.ID); got.State != domain.StateDelivered {
				t.Errorf("the email message is %s: the other channel did not run", got.State)
			}
			logs := h.logs.String()
			if h.errorLines() != 1 {
				t.Errorf("want exactly one ERROR line, got %d:\n%s", h.errorLines(), logs)
			}
			for _, want := range []string{"channel=sms", "http_status=" + strconv.Itoa(status)} {
				if !strings.Contains(logs, want) {
					t.Errorf("the log lacks %q:\n%s", want, logs)
				}
			}
			for _, id := range ids {
				if strings.Contains(logs, id) {
					t.Errorf("the channel-wide error names a message (%s):\n%s", id, logs)
				}
			}
		})
	}
}

// With questions in flight together every one of them is refused, and still
// there is one error line for the channel.
func TestWork_ARefusedTokenIsReportedOnceEvenWithQuestionsInFlightTogether(t *testing.T) {
	h := newHarness(t, nil)
	c := h.env.SendingCampaign(t, 1)
	// The barrier holds the first four questions until all four are in flight,
	// so all four are refused.
	h.sms.flight = newInflight(4)
	for _, id := range h.seedAccepted(t, c, domain.ChannelSMS, 1, 8, campaigntest.Epoch.Add(-time.Hour)) {
		h.sms.fail(id, &providerclient.RejectedError{Status: 401, Code: contract.CodeUnauthorized})
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	if err := h.worker.Work(ctx, &river.Job[reconciler.ReconcileArgs]{}); err != nil {
		t.Fatalf("Work: %v", err)
	}

	if got := h.checked(t, domain.ChannelSMS, "unauthorized"); got < 4 {
		t.Errorf(`reconcile_checked_total{sms,unauthorized} = %v, want at least the 4 in flight`, got)
	}
	if h.errorLines() != 1 {
		t.Errorf("want exactly one ERROR line for the channel, got %d:\n%s", h.errorLines(), h.logs)
	}
}

// A provider that is down fails every question; asking them all would only
// queue up timeouts. The run gives up on that channel, leaves the other one
// alone, and is not itself a failure: the next run is the retry.
func TestWork_AnUnavailableProviderStopsItsChannelButNotTheOther(t *testing.T) {
	down := map[string]error{
		"5xx":          &providerclient.UnavailableError{Status: 503},
		"timeout":      &providerclient.UnavailableError{Err: context.DeadlineExceeded},
		"unreachable":  &providerclient.UnavailableError{Err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}},
		"rate limited": &providerclient.RateLimitedError{RetryAfter: 5 * time.Second},
	}
	for name, failure := range down {
		t.Run(name, func(t *testing.T) {
			// One at a time, so that "stops" means the second question is not asked.
			h := newHarness(t, func(o *reconciler.Options) { o.Parallel = 1 })
			c := h.env.SendingCampaign(t, 1)
			var smsIDs []string
			for n := uint(1); n <= 3; n++ {
				_, id := h.stuck(t, c, n, domain.ChannelSMS, time.Duration(40-n*10)*time.Minute)
				h.sms.fail(id, failure)
				smsIDs = append(smsIDs, id)
			}
			email, emailID := h.stuck(t, c, 4, domain.ChannelEmail, 10*time.Minute)
			h.email.report(emailID, contract.StatusDelivered, deliveredAt, "")

			if err := h.run(t); err != nil {
				t.Fatalf("Work: %v, want nil: a provider outage is not a failed job", err)
			}

			// The oldest was asked, and nothing after it.
			if got := h.sms.askedIDs(); !slices.Equal(got, smsIDs[:1]) {
				t.Errorf("sms was asked about %v, want only the oldest, %v", got, smsIDs[:1])
			}
			if got := h.checked(t, domain.ChannelSMS, "unavailable"); got != 1 {
				t.Errorf(`reconcile_checked_total{sms,unavailable} = %v, want 1`, got)
			}
			if got := h.stuckGauge(t, domain.ChannelSMS); got != 3 {
				t.Errorf("reconcile_stuck{sms} = %v, want the 3 that were found", got)
			}
			if got := h.message(t, email.ID); got.State != domain.StateDelivered {
				t.Errorf("the email message is %s: the other channel did not run", got.State)
			}
			if got := h.checked(t, domain.ChannelEmail, "applied"); got != 1 {
				t.Errorf(`reconcile_checked_total{email,applied} = %v, want 1`, got)
			}
		})
	}
}

// Shutting down or running out of time cancels the questions in flight. That
// is not the provider being down, so it must not be counted as such.
func TestWork_ACancelledRunIsNotCountedAsAnOutage(t *testing.T) {
	h := newHarness(t, nil)
	c := h.env.SendingCampaign(t, 1)
	_, providerID := h.stuck(t, c, 1, domain.ChannelSMS, 10*time.Minute)
	h.sms.fail(providerID, &providerclient.UnavailableError{Err: context.Canceled})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	h.sms.onGet = cancel

	err := h.worker.Work(ctx, &river.Job[reconciler.ReconcileArgs]{})

	var cancelled *river.JobCancelError
	if !errors.As(err, &cancelled) || !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want a river.JobCancel wrapping the cancellation: the next tick is the retry", err)
	}
	if got := h.checked(t, domain.ChannelSMS, "unavailable"); got != 0 {
		t.Errorf(`reconcile_checked_total{sms,unavailable} = %v, want 0`, got)
	}
}

// The next tick is the retry: River retrying a failed run as well would only
// stack runs up behind the ticks.
func TestWork_AStoreFailureIsCancelledNotRetried(t *testing.T) {
	boom := errors.New("connection reset")
	tests := []struct {
		name   string
		status string // what the provider reports
		store  func(reconciler.Store) reconciler.Store
	}{
		{"listing", contract.StatusDelivered, func(s reconciler.Store) reconciler.Store { return failingStore{Store: s, listErr: boom} }},
		{"applying", contract.StatusDelivered, func(s reconciler.Store) reconciler.Store { return failingStore{Store: s, applyErr: boom} }},
		{"marking", contract.StatusAccepted, func(s reconciler.Store) reconciler.Store { return failingStore{Store: s, markErr: boom} }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, nil)
			c := h.env.SendingCampaign(t, 1)
			_, providerID := h.stuck(t, c, 1, domain.ChannelSMS, 10*time.Minute)
			h.sms.report(providerID, tc.status, deliveredAt, "")
			failing := newHarnessOn(t, h, func(o *reconciler.Options) { o.Store = tc.store(h.env.Store) })

			err := failing.run(t)

			var cancelled *river.JobCancelError
			if !errors.As(err, &cancelled) || !errors.Is(err, boom) {
				t.Fatalf("err = %v, want a river.JobCancel wrapping the store's error", err)
			}
			if !strings.Contains(failing.logs.String(), "level=ERROR") {
				t.Errorf("the failure was not logged as an error:\n%s", failing.logs)
			}
		})
	}
}

func TestWork_OnlyAsksAboutMessagesOlderThanStuckAfter(t *testing.T) {
	tests := []struct {
		name       string
		stuckAfter time.Duration // 0 is the default, two minutes
		wantBoth   bool
	}{
		{"by default a message accepted a minute ago is still in flight", 0, false},
		{"a shorter limit asks about it too", 30 * time.Second, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, func(o *reconciler.Options) { o.StuckAfter = tc.stuckAfter })
			c := h.env.SendingCampaign(t, 1)
			_, recent := h.stuck(t, c, 1, domain.ChannelSMS, time.Minute)
			_, old := h.stuck(t, c, 2, domain.ChannelSMS, 3*time.Minute)

			if err := h.run(t); err != nil {
				t.Fatalf("Work: %v", err)
			}

			want := []string{old}
			if tc.wantBoth {
				want = []string{old, recent}
			}
			// Asked concurrently, so in no particular order.
			slices.Sort(want)
			got := h.sms.askedIDs()
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("asked about %v, want %v", got, want)
			}
		})
	}
}

// 1000 messages are stuck. A run must take its bounded share, oldest first,
// with a bounded number of questions in flight: an outage that stranded
// thousands must not turn into thousands of simultaneous requests.
func TestWork_ChecksABatchPerChannelWithBoundedConcurrency(t *testing.T) {
	const stuck, batch, parallel = 500, 200, 4
	h := newHarness(t, nil)
	c := h.env.SendingCampaign(t, 1)
	// The barrier needs `parallel` questions in flight together, so a bound that
	// is too low cannot pass by running them one at a time.
	flight := newInflight(parallel)
	h.sms.flight, h.email.flight = flight, flight
	// Accepted one second apart in customer order, so that "oldest first" is
	// "lowest n first".
	want := map[domain.Channel][]string{}
	for _, ch := range []domain.Channel{domain.ChannelSMS, domain.ChannelEmail} {
		providerIDs := h.seedAccepted(t, c, ch, 1, stuck, campaigntest.Epoch.Add(-time.Hour))
		for _, id := range providerIDs {
			h.provider(ch).report(id, contract.StatusDelivered, deliveredAt, "")
		}
		want[ch] = providerIDs[:batch]
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	if err := h.worker.Work(ctx, &river.Job[reconciler.ReconcileArgs]{}); err != nil {
		t.Fatalf("Work: %v", err)
	}

	for _, ch := range []domain.Channel{domain.ChannelSMS, domain.ChannelEmail} {
		asked := h.provider(ch).askedIDs()
		slices.Sort(asked)
		wantIDs := slices.Clone(want[ch])
		slices.Sort(wantIDs)
		if diff := cmp.Diff(wantIDs, asked); diff != "" {
			t.Errorf("%s: the questions asked are not the %d oldest (-want +got):\n%s", ch, batch, diff)
		}
		if got := h.checked(t, ch, "applied"); got != batch {
			t.Errorf("reconcile_checked_total{%s,applied} = %v, want %d", ch, got, batch)
		}
		if got := h.stuckGauge(t, ch); got != batch {
			t.Errorf("reconcile_stuck{%s} = %v, want %d (the batch found)", ch, got, batch)
		}
	}
	if got := flight.Peak(); got != parallel {
		t.Errorf("the most questions in flight at once = %d, want exactly %d", got, parallel)
	}
	counts, err := h.env.Store.CountsByState(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range []domain.Channel{domain.ChannelSMS, domain.ChannelEmail} {
		if counts[ch][domain.StateDelivered] != batch || counts[ch][domain.StateAccepted] != stuck-batch {
			t.Errorf("%s: %d delivered and %d accepted, want %d and %d", ch, counts[ch][domain.StateDelivered], counts[ch][domain.StateAccepted], batch, stuck-batch)
		}
	}
}

// The reason the job exists: the completion sweep waits for every message, so
// one lost callback would hold the campaign in sending for ever.
func TestWork_ACampaignWhoseLastCallbackWasLostCompletes(t *testing.T) {
	h := newHarness(t, nil)
	c := h.env.SendingCampaign(t, 1)
	for n := uint(1); n <= 2; n++ {
		m := campaigntest.Message(c.ID, n, domain.ChannelSMS, domain.StateQueued)
		id := "sms_" + m.ID.String()
		h.env.Accept(t, m, id, campaigntest.Epoch.Add(-10*time.Minute))
		res, err := h.env.Store.ApplyDeliveryEvent(t.Context(), store.DeliveryEvent{
			EventID: "evt_" + id, ProviderMessageID: id, MessageID: m.ID, Channel: domain.ChannelSMS,
			Status: domain.StateDelivered, OccurredAt: deliveredAt,
		})
		if err != nil || res != store.ResultApplied {
			t.Fatalf("callback = %q, %v", res, err)
		}
	}
	_, lost := h.stuck(t, c, 3, domain.ChannelSMS, 10*time.Minute)
	h.sms.report(lost, contract.StatusDelivered, deliveredAt, "")

	h.sweep(t)
	if got := h.campaignStatus(t, c.ID); got != domain.StatusSending {
		t.Fatalf("status = %s before the reconcile, want sending: the last message is still accepted", got)
	}
	if err := h.run(t); err != nil {
		t.Fatalf("Work: %v", err)
	}
	h.sweep(t)

	if got := h.campaignStatus(t, c.ID); got != domain.StatusCompleted {
		t.Errorf("status = %s after the reconcile and the sweep, want completed", got)
	}
}

func TestNewWorker_ValidatesItsOptions(t *testing.T) {
	valid := func() reconciler.Options {
		return reconciler.Options{
			Store:     listedStore{},
			Providers: map[domain.Channel]reconciler.Provider{domain.ChannelSMS: newFake(), domain.ChannelEmail: newFake()},
		}
	}
	tests := []struct {
		name string
		tune func(*reconciler.Options)
	}{
		{"no store", func(o *reconciler.Options) { o.Store = nil }},
		{"no sms provider", func(o *reconciler.Options) { delete(o.Providers, domain.ChannelSMS) }},
		{"no email provider", func(o *reconciler.Options) { delete(o.Providers, domain.ChannelEmail) }},
		{"a nil sms provider", func(o *reconciler.Options) { o.Providers[domain.ChannelSMS] = nil }},
		{"negative StuckAfter", func(o *reconciler.Options) { o.StuckAfter = -time.Second }},
		{"negative Batch", func(o *reconciler.Options) { o.Batch = -1 }},
		{"negative Parallel", func(o *reconciler.Options) { o.Parallel = -1 }},
		{"negative GiveUpAfter", func(o *reconciler.Options) { o.GiveUpAfter = -time.Hour }},
		// Giving up on a message before it is even asked about would fail every one.
		{"GiveUpAfter under the default StuckAfter", func(o *reconciler.Options) { o.GiveUpAfter = time.Minute }},
		{"GiveUpAfter under StuckAfter", func(o *reconciler.Options) { o.StuckAfter, o.GiveUpAfter = time.Hour, 30*time.Minute }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			o := valid()
			tc.tune(&o)
			if _, err := reconciler.NewWorker(o); err == nil {
				t.Error("NewWorker accepted the options")
			}
		})
	}

	if _, err := reconciler.NewWorker(valid()); err != nil {
		t.Errorf("defaults for everything optional must be fine: %v", err)
	}
	equal := valid()
	equal.StuckAfter, equal.GiveUpAfter = time.Hour, time.Hour
	if _, err := reconciler.NewWorker(equal); err != nil {
		t.Errorf("GiveUpAfter equal to StuckAfter must be fine: %v", err)
	}
	reg := prometheus.NewRegistry()
	o := valid()
	o.Registerer = reg
	if _, err := reconciler.NewWorker(o); err != nil {
		t.Fatal(err)
	}
	if _, err := reconciler.NewWorker(o); err == nil {
		t.Error("registering the metrics twice did not fail")
	}
}
