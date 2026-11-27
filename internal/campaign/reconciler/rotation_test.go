package reconciler_test

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/reconciler"
	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/providerclient"
)

// Messages the provider keeps answering "accepted" to are the oldest, so
// without rotation they would fill every batch and the newer stuck messages
// behind them would never be reached.
func TestWork_RotatesPastMessagesTheProviderCannotResolve(t *testing.T) {
	const unresolved, fresh, batch = 250, 10, 200
	h := newHarness(t, nil)
	c := h.env.SendingCampaign(t, 1)
	// 250 accepted three hours ago that the provider never finishes, and 10
	// accepted later that it has delivered.
	stuckIDs := h.seedAccepted(t, c, domain.ChannelSMS, 1, unresolved, campaigntest.Epoch.Add(-3*time.Hour))
	freshIDs := h.seedAccepted(t, c, domain.ChannelSMS, unresolved+1, unresolved+fresh, campaigntest.Epoch.Add(-30*time.Minute))
	for _, id := range stuckIDs {
		h.sms.report(id, contract.StatusAccepted, deliveredAt, "")
	}
	for _, id := range freshIDs {
		h.sms.report(id, contract.StatusDelivered, deliveredAt, "")
	}
	seen := 0
	asked := func() []string { // what was asked since the last call, in no order
		t.Helper()
		all := h.sms.askedIDs()
		got := slices.Clone(all[seen:])
		seen = len(all)
		slices.Sort(got)
		return got
	}
	sorted := func(parts ...[]string) []string {
		out := slices.Concat(parts...)
		slices.Sort(out)
		return out
	}

	// Run 1: the oldest batch, none of them resolved.
	if err := h.run(t); err != nil {
		t.Fatalf("run 1: %v", err)
	}
	if got, want := asked(), sorted(stuckIDs[:batch]); !slices.Equal(got, want) {
		t.Fatalf("run 1 asked about %d messages, want the %d oldest", len(got), batch)
	}

	// Run 2, well inside StuckAfter: the 200 are held back, so the rest of the
	// unresolved ones and the 10 newer ones are reached, and the 10 are applied.
	h.env.Clock.Advance(30 * time.Second)
	if err := h.run(t); err != nil {
		t.Fatalf("run 2: %v", err)
	}
	if got, want := asked(), sorted(stuckIDs[batch:], freshIDs); !slices.Equal(got, want) {
		t.Fatalf("run 2 asked about %d messages, want the other %d unresolved and the %d newer ones", len(got), unresolved-batch, fresh)
	}
	if got := h.checked(t, domain.ChannelSMS, "applied"); got != fresh {
		t.Errorf(`reconcile_checked_total{sms,applied} = %v after run 2, want %d`, got, fresh)
	}
	if got := h.stuckGauge(t, domain.ChannelSMS); got != unresolved-batch+fresh {
		t.Errorf("reconcile_stuck{sms} = %v after run 2, want %d", got, unresolved-batch+fresh)
	}
	counts, err := h.env.Store.CountsByState(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := counts[domain.ChannelSMS][domain.StateDelivered]; got != fresh {
		t.Errorf("delivered = %d after run 2, want %d", got, fresh)
	}

	// Run 3, still inside StuckAfter of both: everything has had its turn.
	h.env.Clock.Advance(30 * time.Second)
	if err := h.run(t); err != nil {
		t.Fatalf("run 3: %v", err)
	}
	if got := asked(); len(got) != 0 {
		t.Errorf("run 3 asked about %d messages, want none: all were asked less than StuckAfter ago", len(got))
	}
	if got := h.stuckGauge(t, domain.ChannelSMS); got != 0 {
		t.Errorf("reconcile_stuck{sms} = %v after run 3, want 0", got)
	}

	// Run 4, a StuckAfter after run 1: the unresolved ones are due again,
	// oldest first, once each.
	h.env.Clock.Advance(2 * time.Minute)
	if err := h.run(t); err != nil {
		t.Fatalf("run 4: %v", err)
	}
	if got, want := asked(), sorted(stuckIDs[:batch]); !slices.Equal(got, want) {
		t.Errorf("run 4 asked about %d messages, want the %d oldest again", len(got), batch)
	}
}

// Only a question that left the message accepted is a reason to hold it back.
func TestWork_MarksWhatItAskedAboutAndLeftAcceptedInOneStatementPerChannel(t *testing.T) {
	h := newHarness(t, nil)
	c := h.env.SendingCampaign(t, 1)
	still, stillID := h.stuck(t, c, 1, domain.ChannelSMS, 10*time.Minute)
	missing, _ := h.stuck(t, c, 2, domain.ChannelSMS, 10*time.Minute) // the fake has no answer: a 404
	odd, oddID := h.stuck(t, c, 3, domain.ChannelSMS, 10*time.Minute)
	delivered, deliveredID := h.stuck(t, c, 4, domain.ChannelSMS, 10*time.Minute)
	emailStill, emailStillID := h.stuck(t, c, 5, domain.ChannelEmail, 10*time.Minute)
	h.sms.report(stillID, contract.StatusAccepted, deliveredAt, "")
	h.sms.report(oddID, "sent", deliveredAt, "")
	h.sms.report(deliveredID, contract.StatusDelivered, deliveredAt, "")
	h.email.report(emailStillID, contract.StatusAccepted, deliveredAt, "")
	rec := &recordingStore{Store: h.env.Store}
	w := newHarnessOn(t, h, func(o *reconciler.Options) { o.Store = rec })

	if err := w.run(t); err != nil {
		t.Fatalf("Work: %v", err)
	}

	calls := rec.calls()
	for _, ids := range calls {
		slices.SortFunc(ids, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	}
	sortIDs := func(ids ...uuid.UUID) []uuid.UUID {
		slices.SortFunc(ids, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
		return ids
	}
	if len(calls) != 2 || !slices.Equal(calls[0], sortIDs(still.ID, missing.ID, odd.ID)) || !slices.Equal(calls[1], sortIDs(emailStill.ID)) {
		t.Errorf("MarkReconcileChecked calls = %v, want one for sms with the still accepted, missing and unknown-status messages, one for email with its message", calls)
	}
	for name, m := range map[string]domain.Message{"still accepted": still, "missing": missing, "unknown status": odd, "email still accepted": emailStill} {
		if got := w.checkedAt(t, m.ID); got == nil || !got.Equal(campaigntest.Epoch) {
			t.Errorf("%s: reconcile_checked_at = %v, want %v", name, got, campaigntest.Epoch)
		}
	}
	if got := w.checkedAt(t, delivered.ID); got != nil {
		t.Errorf("the delivered message was stamped: %v", got)
	}
}

// A message that was not answered says nothing about the provider's view of
// it, so an outage must not hold it back: the next run asks again.
func TestWork_AnOutageMarksNothing(t *testing.T) {
	h := newHarness(t, func(o *reconciler.Options) { o.Parallel = 1 })
	c := h.env.SendingCampaign(t, 1)
	var msgs []domain.Message
	for n := uint(1); n <= 3; n++ {
		m, id := h.stuck(t, c, n, domain.ChannelSMS, 10*time.Minute)
		h.sms.fail(id, &providerclient.UnavailableError{Status: 503})
		msgs = append(msgs, m)
	}
	rec := &recordingStore{Store: h.env.Store}
	w := newHarnessOn(t, h, func(o *reconciler.Options) { o.Store = rec; o.Parallel = 1 })

	if err := w.run(t); err != nil {
		t.Fatalf("Work: %v", err)
	}

	if calls := rec.calls(); len(calls) != 0 {
		t.Errorf("MarkReconcileChecked was called during an outage: %v", calls)
	}
	for _, m := range msgs {
		if got := w.checkedAt(t, m.ID); got != nil {
			t.Errorf("message %s was stamped: %v", m.ID, got)
		}
	}
}
