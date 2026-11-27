package store_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

// accept leaves m, inserted as queued, the way the send worker leaves a sent
// message: accepted at the given time under the provider's id. A nil id is a
// message accepted without one recorded.
func (e env) accept(t *testing.T, m domain.Message, providerID *string, at time.Time) {
	t.Helper()
	e.insert(t, m)
	for _, step := range []struct {
		to    domain.MessageState
		patch domain.MessagePatch
	}{
		{domain.StateSending, domain.MessagePatch{}},
		{domain.StateAccepted, domain.MessagePatch{ProviderMessageID: providerID, AcceptedAt: &at}},
	} {
		changed, err := e.store.TransitionMessage(t.Context(), m.ID, step.to, domain.ActorWorker, step.patch)
		if err != nil || !changed {
			t.Fatalf("move message to %s: changed = %v, err = %v", step.to, changed, err)
		}
	}
}

// What the reconciler asks for: the messages whose report is overdue, and no
// others. Each excluded row differs from an included one in exactly one way.
func TestStuckAccepted_ReturnsOnlyOverdueAcceptedMessagesWithAProviderIDOldestFirst(t *testing.T) {
	e := newEnv(t)
	first, second := e.sending(t, 1), e.sending(t, 2)
	cutoff := epoch.Add(-2 * time.Minute)
	ago := func(d time.Duration) time.Time { return cutoff.Add(-d) }

	// Included, listed here out of order.
	e.accept(t, message(first.ID, 1, domain.ChannelSMS), ptr("sms_a"), ago(3*time.Minute))
	e.accept(t, message(first.ID, 2, domain.ChannelSMS), ptr("sms_b"), ago(10*time.Minute))
	e.accept(t, message(second.ID, 3, domain.ChannelSMS), ptr("sms_c"), ago(time.Minute))
	// Excluded: not older than the cutoff (the bound is strict), newer than it.
	e.accept(t, message(first.ID, 4, domain.ChannelSMS), ptr("sms_at_cutoff"), cutoff)
	e.accept(t, message(first.ID, 5, domain.ChannelSMS), ptr("sms_newer"), cutoff.Add(time.Minute))
	// Excluded: nothing to ask the provider about.
	e.accept(t, message(first.ID, 6, domain.ChannelSMS), nil, ago(time.Hour))
	e.accept(t, message(first.ID, 7, domain.ChannelSMS), ptr(""), ago(time.Hour))
	// Excluded: already finished, whatever their age.
	delivered := message(first.ID, 8, domain.ChannelSMS)
	e.accept(t, delivered, ptr("sms_delivered"), ago(time.Hour))
	e.apply(t, eventFor(delivered, domain.StateDelivered))
	undelivered := message(first.ID, 9, domain.ChannelSMS)
	e.accept(t, undelivered, ptr("sms_undelivered"), ago(time.Hour))
	e.apply(t, eventFor(undelivered, domain.StateUndelivered))
	// Excluded: not accepted yet.
	e.insert(t, message(first.ID, 10, domain.ChannelSMS))
	sending := message(first.ID, 11, domain.ChannelSMS)
	e.insert(t, sending)
	if _, err := e.store.TransitionMessage(t.Context(), sending.ID, domain.StateSending, domain.ActorWorker, domain.MessagePatch{}); err != nil {
		t.Fatal(err)
	}
	// Another channel: asked for separately.
	e.accept(t, message(first.ID, 12, domain.ChannelEmail), ptr("email_a"), ago(time.Hour))

	byID := func(n int, ch domain.Channel, campaign uuid.UUID) uuid.UUID {
		return domain.MessageID(campaign, message(campaign, n, ch).CustomerID, ch)
	}
	tests := []struct {
		name  string
		ch    domain.Channel
		limit int
		want  []store.StuckMessage
	}{
		{"sms, oldest first, across campaigns", domain.ChannelSMS, 10, []store.StuckMessage{
			{ID: byID(2, domain.ChannelSMS, first.ID), CampaignID: first.ID, ProviderMessageID: "sms_b", AcceptedAt: ago(10 * time.Minute)},
			{ID: byID(1, domain.ChannelSMS, first.ID), CampaignID: first.ID, ProviderMessageID: "sms_a", AcceptedAt: ago(3 * time.Minute)},
			{ID: byID(3, domain.ChannelSMS, second.ID), CampaignID: second.ID, ProviderMessageID: "sms_c", AcceptedAt: ago(time.Minute)},
		}},
		{"the limit keeps the oldest", domain.ChannelSMS, 2, []store.StuckMessage{
			{ID: byID(2, domain.ChannelSMS, first.ID), CampaignID: first.ID, ProviderMessageID: "sms_b", AcceptedAt: ago(10 * time.Minute)},
			{ID: byID(1, domain.ChannelSMS, first.ID), CampaignID: first.ID, ProviderMessageID: "sms_a", AcceptedAt: ago(3 * time.Minute)},
		}},
		{"email", domain.ChannelEmail, 10, []store.StuckMessage{
			{ID: byID(12, domain.ChannelEmail, first.ID), CampaignID: first.ID, ProviderMessageID: "email_a", AcceptedAt: ago(time.Hour)},
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := e.store.StuckAccepted(t.Context(), tc.ch, cutoff, tc.limit)

			if err != nil {
				t.Fatalf("StuckAccepted: %v", err)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("stuck messages (-want +got):\n%s", diff)
			}
		})
	}
}

// checkedAt is the message's reconcile_checked_at, nil when never stamped.
func (e env) checkedAt(t *testing.T, id uuid.UUID) *time.Time {
	t.Helper()
	var at *time.Time
	if err := e.pool.QueryRow(t.Context(), `SELECT reconcile_checked_at FROM messages WHERE id = $1`, id).Scan(&at); err != nil {
		t.Fatal(err)
	}
	if at != nil {
		u := at.UTC()
		at = &u
	}
	return at
}

// A message the provider could not resolve must give way to the others: it is
// asked about again only once a StuckAfter has passed, which the cutoff is
// the end of.
func TestStuckAccepted_SkipsMessagesAskedSinceTheCutoff(t *testing.T) {
	e := newEnv(t)
	c := e.sending(t, 1)
	cutoff := epoch.Add(-2 * time.Minute)
	old := cutoff.Add(-time.Hour)
	ids := map[string]uuid.UUID{}
	for i, name := range []string{"never", "before", "at", "after"} {
		m := message(c.ID, i+1, domain.ChannelSMS)
		e.accept(t, m, ptr("sms_"+name), old.Add(time.Duration(i)*time.Minute))
		ids[name] = m.ID
	}
	stamp := func(name string, at time.Time) {
		t.Helper()
		if _, err := e.pool.Exec(t.Context(), `UPDATE messages SET reconcile_checked_at = $2 WHERE id = $1`, ids[name], at); err != nil {
			t.Fatal(err)
		}
	}
	stamp("before", cutoff.Add(-time.Second)) // asked, but more than a StuckAfter ago
	stamp("at", cutoff)                       // the bound is strict, as it is for accepted_at
	stamp("after", cutoff.Add(time.Minute))   // asked recently

	got, err := e.store.StuckAccepted(t.Context(), domain.ChannelSMS, cutoff, 10)

	if err != nil {
		t.Fatalf("StuckAccepted: %v", err)
	}
	var names []string
	for _, m := range got {
		names = append(names, m.ProviderMessageID)
	}
	if want := []string{"sms_never", "sms_before"}; !slices.Equal(names, want) {
		t.Errorf("stuck = %v, want %v (never asked, and asked before the cutoff; oldest first)", names, want)
	}
}

func TestMarkReconcileChecked_StampsTheAcceptedMessagesItIsGivenAndNothingElse(t *testing.T) {
	e := newEnv(t)
	c := e.sending(t, 1)
	old := epoch.Add(-time.Hour)
	asked1, asked2 := message(c.ID, 1, domain.ChannelSMS), message(c.ID, 2, domain.ChannelSMS)
	notAsked := message(c.ID, 3, domain.ChannelSMS)
	finished := message(c.ID, 4, domain.ChannelSMS)
	for i, m := range []domain.Message{asked1, asked2, notAsked, finished} {
		e.accept(t, m, ptr("sms_"+string(rune('a'+i))), old)
	}
	e.apply(t, eventFor(finished, domain.StateDelivered))
	before, err := e.store.GetMessage(t.Context(), asked1.ID)
	if err != nil {
		t.Fatal(err)
	}
	at := epoch.Add(5 * time.Minute)

	// A duplicate id and a finished message are harmless.
	err = e.store.MarkReconcileChecked(t.Context(), []uuid.UUID{asked1.ID, asked2.ID, asked1.ID, finished.ID}, at)

	if err != nil {
		t.Fatalf("MarkReconcileChecked: %v", err)
	}
	for name, want := range map[string]*time.Time{"asked1": &at, "asked2": &at} {
		id := map[string]uuid.UUID{"asked1": asked1.ID, "asked2": asked2.ID}[name]
		if got := e.checkedAt(t, id); got == nil || !got.Equal(*want) {
			t.Errorf("%s: reconcile_checked_at = %v, want %v", name, got, at)
		}
	}
	if got := e.checkedAt(t, notAsked.ID); got != nil {
		t.Errorf("a message that was not given was stamped: %v", got)
	}
	if got := e.checkedAt(t, finished.ID); got != nil {
		t.Errorf("a finished message was stamped: %v", got)
	}
	after, err := e.store.GetMessage(t.Context(), asked1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(before, after); diff != "" {
		t.Errorf("stamping changed the message itself (-before +after):\n%s", diff)
	}
	if err := e.store.MarkReconcileChecked(t.Context(), nil, at); err != nil {
		t.Errorf("no ids: %v", err)
	}
}

// The stamp holds a message back for exactly one StuckAfter: it is visible
// again to a cutoff later than the stamp.
func TestMarkReconcileChecked_HoldsAMessageBackForOneStuckAfter(t *testing.T) {
	e := newEnv(t)
	c := e.sending(t, 1)
	m := message(c.ID, 1, domain.ChannelSMS)
	e.accept(t, m, ptr("sms_a"), epoch.Add(-time.Hour))
	asked := epoch
	if err := e.store.MarkReconcileChecked(t.Context(), []uuid.UUID{m.ID}, asked); err != nil {
		t.Fatal(err)
	}

	// Now is a minute later and StuckAfter is two: the stamp is within it.
	held, err := e.store.StuckAccepted(t.Context(), domain.ChannelSMS, asked.Add(time.Minute-2*time.Minute), 10)
	if err != nil {
		t.Fatal(err)
	}
	// Now is three minutes later: the stamp is older than a StuckAfter.
	back, err := e.store.StuckAccepted(t.Context(), domain.ChannelSMS, asked.Add(3*time.Minute-2*time.Minute), 10)
	if err != nil {
		t.Fatal(err)
	}

	if len(held) != 0 || len(back) != 1 {
		t.Errorf("stuck after a minute = %d, after three = %d; want 0 and 1", len(held), len(back))
	}
}

func TestStuckAccepted_RefusesWhatCannotBeAskedFor(t *testing.T) {
	e := newEnv(t)
	for _, tc := range []struct {
		name  string
		ch    domain.Channel
		limit int
	}{
		{"no limit", domain.ChannelSMS, 0},
		{"a negative limit", domain.ChannelSMS, -1},
		{"an unknown channel", domain.Channel("push"), 10},
	} {
		if _, err := e.store.StuckAccepted(t.Context(), tc.ch, epoch, tc.limit); err == nil {
			t.Errorf("%s was accepted", tc.name)
		}
	}
}

// The query runs every few seconds for as long as the app is up, over a table
// that ends up holding every message ever sent, nearly all of them finished.
// It must cost a walk of the few accepted ones, not a scan of the table.
func TestStuckAccepted_UsesThePartialIndexInsteadOfScanning(t *testing.T) {
	e := newEnv(t)
	const campaigns, perCampaign, stuck = 20, 1000, 5
	cutoff := epoch.Add(-2 * time.Minute)
	for c := 1; c <= campaigns; c++ {
		camp := e.createDraft(t, c)
		batch := make([]domain.Message, perCampaign)
		for i := range batch {
			batch[i] = message(camp.ID, i, domain.ChannelSMS)
			if i%2 == 0 {
				batch[i].Channel = domain.ChannelEmail
				batch[i].ID = domain.MessageID(camp.ID, batch[i].CustomerID, domain.ChannelEmail)
			}
			batch[i].State = domain.StateDelivered
			if i < 2*stuck {
				batch[i].State = domain.StateAccepted
			}
		}
		e.insert(t, batch...)
	}
	// Half the accepted ones are overdue, half are in flight; a third of them
	// have been asked about recently.
	if _, err := e.pool.Exec(t.Context(), `UPDATE messages SET provider_message_id = 'p_' || id::text,
		accepted_at = CASE WHEN hashtext(id::text) % 2 = 0 THEN $1::timestamptz ELSE $2::timestamptz END,
		reconcile_checked_at = CASE WHEN hashtext(id::text) % 3 = 0 THEN $2::timestamptz END
		WHERE state = 'accepted'`, cutoff.Add(-time.Hour), cutoff.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	// Statistics and the visibility map are what a settled table looks like.
	if _, err := e.pool.Exec(t.Context(), "VACUUM ANALYZE messages"); err != nil {
		t.Fatal(err)
	}

	rows, err := e.pool.Query(t.Context(), "EXPLAIN (COSTS OFF) "+store.StuckAcceptedSQL, "sms", cutoff, 200)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	text := strings.Join(plan, "\n")
	t.Logf("EXPLAIN of StuckAccepted with %d messages, %d of them accepted:\n%s", campaigns*perCampaign, campaigns*2*stuck, text)

	if !strings.Contains(text, "messages_accepted_by_channel") || strings.Contains(text, "Seq Scan") {
		t.Errorf("StuckAccepted should use the partial index messages_accepted_by_channel without a sequential scan:\n%s", text)
	}
}
