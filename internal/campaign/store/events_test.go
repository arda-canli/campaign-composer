package store_test

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

// sending creates campaign n and moves it to sending, the way approval and
// materialisation leave it.
func (e env) sending(t *testing.T, n int) domain.Campaign {
	t.Helper()
	c := e.createDraft(t, n)
	for _, step := range [][2]domain.CampaignStatus{
		{domain.StatusDraft, domain.StatusApproving},
		{domain.StatusApproving, domain.StatusSending},
	} {
		err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
			return e.store.TransitionCampaign(t.Context(), tx, c.ID, step[0], step[1], domain.CampaignPatch{})
		})
		if err != nil {
			t.Fatalf("transition to %s: %v", step[1], err)
		}
	}
	got, err := e.store.GetCampaign(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// occurredAt is when the provider says the delivery happened: later than the
// message's creation and earlier than the store's clock, as in real life.
var occurredAt = epoch.Add(90 * time.Second)

// eventFor is the provider's event that message m reached status.
func eventFor(m domain.Message, status domain.MessageState) store.DeliveryEvent {
	return store.DeliveryEvent{
		EventID:           "evt_" + m.ID.String() + "_" + string(status),
		ProviderMessageID: "prov_" + m.ID.String(),
		MessageID:         m.ID,
		Channel:           m.Channel,
		Status:            status,
		OccurredAt:        occurredAt,
	}
}

func (e env) apply(t *testing.T, ev store.DeliveryEvent) store.ApplyResult {
	t.Helper()
	got, err := e.store.ApplyDeliveryEvent(t.Context(), ev)
	if err != nil {
		t.Fatalf("ApplyDeliveryEvent(%s): %v", ev.EventID, err)
	}
	return got
}

// eventRow is one row of delivery_events.
type eventRow struct {
	MessageID                 uuid.UUID
	Channel, Status, Provider string
	ErrorCode                 *string
	OccurredAt, ReceivedAt    time.Time
	Outcome                   string
}

func (e env) eventRows(t *testing.T) map[string]eventRow {
	t.Helper()
	rows, err := e.pool.Query(t.Context(), `SELECT event_id, message_id, channel, status, provider_message_id, error_code,
		occurred_at, received_at, outcome FROM delivery_events`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]eventRow{}
	for rows.Next() {
		var id string
		var r eventRow
		if err := rows.Scan(&id, &r.MessageID, &r.Channel, &r.Status, &r.Provider, &r.ErrorCode, &r.OccurredAt, &r.ReceivedAt, &r.Outcome); err != nil {
			t.Fatal(err)
		}
		r.OccurredAt, r.ReceivedAt = r.OccurredAt.UTC(), r.ReceivedAt.UTC()
		got[id] = r
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return got
}

// auditUpdates makes every UPDATE of a message leave a row in message_updates,
// so a test can count how many times a message really was written. The audit
// rows live in the writer's transaction: a rolled-back update leaves none.
func (e env) auditUpdates(t *testing.T) {
	t.Helper()
	_, err := e.pool.Exec(t.Context(), `
		CREATE TABLE message_updates (message_id uuid NOT NULL, state text NOT NULL);
		CREATE FUNCTION audit_message_update() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN INSERT INTO message_updates VALUES (NEW.id, NEW.state); RETURN NEW; END $$;
		CREATE TRIGGER messages_audit AFTER UPDATE ON messages FOR EACH ROW EXECUTE FUNCTION audit_message_update();`)
	if err != nil {
		t.Fatalf("audit trigger: %v", err)
	}
}

func (e env) updatesOf(t *testing.T, id uuid.UUID) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM message_updates WHERE message_id = $1`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (e env) message(t *testing.T, id uuid.UUID) domain.Message {
	t.Helper()
	m, err := e.store.GetMessage(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestApplyDeliveryEvent_DeliveredFromAcceptedAppliesAndNotifiesOnce(t *testing.T) {
	e := newEnv(t)
	c := e.sending(t, 1)
	m := e.seed(t, c.ID, 1, domain.ChannelSMS, domain.StateAccepted)
	listener := campaigntest.Listen(t, e.pool)
	e.clock.Advance(5 * time.Minute)
	ev := eventFor(m, domain.StateDelivered)

	got := e.apply(t, ev)

	if got != store.ResultApplied {
		t.Fatalf("result = %q, want applied", got)
	}
	msg := e.message(t, m.ID)
	if msg.State != domain.StateDelivered {
		t.Errorf("state = %s, want delivered", msg.State)
	}
	if msg.FinishedAt == nil || !msg.FinishedAt.Equal(occurredAt) {
		t.Errorf("finished_at = %v, want the provider's occurred_at %v", msg.FinishedAt, occurredAt)
	}
	if want := epoch.Add(5 * time.Minute); !msg.UpdatedAt.Equal(want) {
		t.Errorf("updated_at = %v, want %v", msg.UpdatedAt, want)
	}
	if msg.ProviderMessageID != ev.ProviderMessageID || msg.ErrorCode != "" {
		t.Errorf("provider id %q, error code %q; want %q and none", msg.ProviderMessageID, msg.ErrorCode, ev.ProviderMessageID)
	}
	wantRows := map[string]eventRow{ev.EventID: {
		MessageID: m.ID, Channel: "sms", Status: "delivered", Provider: ev.ProviderMessageID,
		OccurredAt: occurredAt, ReceivedAt: epoch.Add(5 * time.Minute), Outcome: "applied",
	}}
	if diff := cmp.Diff(wantRows, e.eventRows(t)); diff != "" {
		t.Errorf("delivery_events (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{c.ID.String()}, listener.Drain(t)); diff != "" {
		t.Errorf("notifications (-want +got):\n%s", diff)
	}
}

func TestApplyDeliveryEvent_UndeliveredStoresTheErrorCode(t *testing.T) {
	e := newEnv(t)
	c := e.sending(t, 1)
	m := e.seed(t, c.ID, 1, domain.ChannelEmail, domain.StateAccepted)
	ev := eventFor(m, domain.StateUndelivered)
	ev.ErrorCode = "mailbox_full"

	got := e.apply(t, ev)

	if got != store.ResultApplied {
		t.Fatalf("result = %q, want applied", got)
	}
	msg := e.message(t, m.ID)
	if msg.State != domain.StateUndelivered || msg.ErrorCode != "mailbox_full" {
		t.Errorf("state %s, error code %q; want undelivered and mailbox_full", msg.State, msg.ErrorCode)
	}
	row := e.eventRows(t)[ev.EventID]
	if row.ErrorCode == nil || *row.ErrorCode != "mailbox_full" || row.Status != "undelivered" {
		t.Errorf("event row = %+v, want undelivered with the error code", row)
	}
}

// A delivery report is good news; an error code riding along is noise that
// must not make a delivered message look failed.
func TestApplyDeliveryEvent_DeliveredIgnoresAnErrorCode(t *testing.T) {
	e := newEnv(t)
	c := e.sending(t, 1)
	m := e.seed(t, c.ID, 1, domain.ChannelSMS, domain.StateAccepted)
	ev := eventFor(m, domain.StateDelivered)
	ev.ErrorCode = "odd"

	e.apply(t, ev)

	if got := e.message(t, m.ID).ErrorCode; got != "" {
		t.Errorf("message error code = %q, want none", got)
	}
	if row := e.eventRows(t)[ev.EventID]; row.ErrorCode != nil {
		t.Errorf("event error code = %q, want none", *row.ErrorCode)
	}
}

// The provider can report delivery before the worker has recorded the
// acceptance (or even that it sent): the report must still win.
func TestApplyDeliveryEvent_CallbackBeatingTheWorkerApplies(t *testing.T) {
	for _, from := range []domain.MessageState{domain.StateQueued, domain.StateSending} {
		t.Run(string(from), func(t *testing.T) {
			e := newEnv(t)
			c := e.sending(t, 1)
			m := e.seed(t, c.ID, 1, domain.ChannelSMS, from)

			got := e.apply(t, eventFor(m, domain.StateDelivered))

			if got != store.ResultApplied {
				t.Fatalf("result = %q, want applied", got)
			}
			if st := e.message(t, m.ID).State; st != domain.StateDelivered {
				t.Errorf("state = %s, want delivered", st)
			}
			// The worker's late acceptance of the same message is refused, so
			// the provider id has to come from the callback.
			if id := e.message(t, m.ID).ProviderMessageID; id == "" {
				t.Error("provider_message_id was not recorded")
			}
		})
	}
}

func TestApplyDeliveryEvent_SameEventTwiceIsADuplicate(t *testing.T) {
	e := newEnv(t)
	c := e.sending(t, 1)
	m := e.seed(t, c.ID, 1, domain.ChannelSMS, domain.StateAccepted)
	ev := eventFor(m, domain.StateDelivered)
	e.apply(t, ev)
	listener := campaigntest.Listen(t, e.pool)
	before := e.message(t, m.ID)
	e.clock.Advance(time.Hour)

	got := e.apply(t, ev)

	if got != store.ResultDuplicate {
		t.Fatalf("result = %q, want duplicate", got)
	}
	if diff := cmp.Diff(before, e.message(t, m.ID)); diff != "" {
		t.Errorf("message changed on a duplicate (-before +after):\n%s", diff)
	}
	if rows := e.eventRows(t); len(rows) != 1 || rows[ev.EventID].Outcome != "applied" {
		t.Errorf("delivery_events = %+v, want the one applied row untouched", rows)
	}
	if n := listener.Drain(t); len(n) != 0 {
		t.Errorf("a duplicate notified %v", n)
	}
}

// A terminal message cannot change, whatever the provider reports later. The
// report is kept for the record, as stale, and nobody is told.
func TestApplyDeliveryEvent_MessageAlreadyTerminalIsStale(t *testing.T) {
	for _, state := range []domain.MessageState{
		domain.StateFailed, domain.StateSkipped, domain.StateDelivered, domain.StateUndelivered,
	} {
		t.Run(string(state), func(t *testing.T) {
			e := newEnv(t)
			c := e.sending(t, 1)
			m := e.seed(t, c.ID, 1, domain.ChannelSMS, state)
			listener := campaigntest.Listen(t, e.pool)
			before := e.message(t, m.ID)
			e.clock.Advance(time.Hour)
			ev := eventFor(m, domain.StateDelivered)
			ev.ProviderMessageID = "late"

			got := e.apply(t, ev)

			if got != store.ResultStale {
				t.Fatalf("result = %q, want stale", got)
			}
			if diff := cmp.Diff(before, e.message(t, m.ID)); diff != "" {
				t.Errorf("a stale event changed the message (-before +after):\n%s", diff)
			}
			row, ok := e.eventRows(t)[ev.EventID]
			if !ok || row.Outcome != "stale" {
				t.Errorf("event row = %+v (stored %v), want one with outcome stale", row, ok)
			}
			if n := listener.Drain(t); len(n) != 0 {
				t.Errorf("a stale event notified %v", n)
			}
		})
	}
}

func TestApplyDeliveryEvent_UnknownMessageOrWrongChannelIsIgnored(t *testing.T) {
	e := newEnv(t)
	c := e.sending(t, 1)
	m := e.seed(t, c.ID, 1, domain.ChannelSMS, domain.StateAccepted)
	listener := campaigntest.Listen(t, e.pool)
	before := e.message(t, m.ID)

	unknown := eventFor(m, domain.StateDelivered)
	unknown.MessageID = uuid.New()
	wrongChannel := eventFor(m, domain.StateDelivered)
	wrongChannel.EventID = "evt_other"
	wrongChannel.Channel = domain.ChannelEmail

	for name, ev := range map[string]store.DeliveryEvent{"unknown message": unknown, "channel mismatch": wrongChannel} {
		if got := e.apply(t, ev); got != store.ResultIgnored {
			t.Errorf("%s: result = %q, want ignored", name, got)
		}
	}

	if rows := e.eventRows(t); len(rows) != 0 {
		t.Errorf("ignored events were stored: %+v", rows)
	}
	if diff := cmp.Diff(before, e.message(t, m.ID)); diff != "" {
		t.Errorf("an ignored event changed the message (-before +after):\n%s", diff)
	}
	if n := listener.Drain(t); len(n) != 0 {
		t.Errorf("ignored events notified %v", n)
	}
}

// Step 1 runs before the insert, so a duplicate would move the message if the
// transaction were not rolled back. A duplicate is only ever seen after the
// message already moved, so the row is planted by hand to make the rollback
// the only thing standing between the event and the message.
func TestApplyDeliveryEvent_DuplicateIsRolledBackNotJustSkipped(t *testing.T) {
	e := newEnv(t)
	c := e.sending(t, 1)
	m := e.seed(t, c.ID, 1, domain.ChannelSMS, domain.StateAccepted)
	e.auditUpdates(t)
	ev := eventFor(m, domain.StateDelivered)
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO delivery_events (event_id, message_id, channel, status, provider_message_id, occurred_at, received_at, outcome)
		VALUES ($1, $2, 'sms', 'delivered', 'p', now(), now(), 'applied')`, ev.EventID, m.ID); err != nil {
		t.Fatal(err)
	}
	listener := campaigntest.Listen(t, e.pool)

	got := e.apply(t, ev)

	if got != store.ResultDuplicate {
		t.Fatalf("result = %q, want duplicate", got)
	}
	if st := e.message(t, m.ID).State; st != domain.StateAccepted {
		t.Errorf("state = %s: the duplicate's update was not rolled back", st)
	}
	if n := e.updatesOf(t, m.ID); n != 0 {
		t.Errorf("message was written %d times by a duplicate, want 0", n)
	}
	if n := listener.Drain(t); len(n) != 0 {
		t.Errorf("a duplicate notified %v", n)
	}
}

func TestApplyDeliveryEvent_OnlyDeliveryStatusesAreAccepted(t *testing.T) {
	e := newEnv(t)
	c := e.sending(t, 1)
	m := e.seed(t, c.ID, 1, domain.ChannelSMS, domain.StateAccepted)
	for _, status := range []domain.MessageState{domain.StateAccepted, domain.StateFailed, domain.StateQueued, "", "bogus"} {
		ev := eventFor(m, status)
		got, err := e.store.ApplyDeliveryEvent(t.Context(), ev)
		if err == nil {
			t.Errorf("status %q: result = %q, want an error (a programming error, not an event outcome)", status, got)
		}
	}
	ev := eventFor(m, domain.StateDelivered)
	ev.Channel = "push"
	if _, err := e.store.ApplyDeliveryEvent(t.Context(), ev); err == nil {
		t.Error("an unknown channel was accepted")
	}
	if st := e.message(t, m.ID).State; st != domain.StateAccepted || len(e.eventRows(t)) != 0 {
		t.Errorf("state %s with %d events: a refused call left something behind", st, len(e.eventRows(t)))
	}
}

func TestApplyDeliveryEvent_DatabaseFailureIsAnErrorNotAResult(t *testing.T) {
	e := newEnv(t)
	c := e.sending(t, 1)
	m := e.seed(t, c.ID, 1, domain.ChannelSMS, domain.StateAccepted)
	e.pool.Close()

	got, err := e.store.ApplyDeliveryEvent(t.Context(), eventFor(m, domain.StateDelivered))

	if err == nil {
		t.Fatalf("result = %q, want an error so the provider retries", got)
	}
}

func TestApplyDeliveryEvent_OppositeReportsAfterEachOtherAreStale(t *testing.T) {
	e := newEnv(t)
	c := e.sending(t, 1)
	m := e.seed(t, c.ID, 1, domain.ChannelSMS, domain.StateAccepted)
	undelivered := eventFor(m, domain.StateUndelivered)
	undelivered.ErrorCode = "carrier_rejected"

	first := e.apply(t, undelivered)
	second := e.apply(t, eventFor(m, domain.StateDelivered))

	if first != store.ResultApplied || second != store.ResultStale {
		t.Fatalf("results = %q then %q, want applied then stale", first, second)
	}
	if msg := e.message(t, m.ID); msg.State != domain.StateUndelivered || msg.ErrorCode != "carrier_rejected" {
		t.Errorf("message = %s / %q, want the first report to stand", msg.State, msg.ErrorCode)
	}
}

func TestApplyDeliveryEvent_FiftyConcurrentCopiesApplyExactlyOnce(t *testing.T) {
	e := newEnv(t)
	c := e.sending(t, 1)
	m := e.seed(t, c.ID, 1, domain.ChannelSMS, domain.StateAccepted)
	e.auditUpdates(t)
	listener := campaigntest.Listen(t, e.pool)
	e.clock.Advance(time.Hour)
	ev := eventFor(m, domain.StateDelivered)

	const copies = 50
	results := make([]store.ApplyResult, copies)
	errs := make([]error, copies)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range copies {
		wg.Go(func() {
			<-start
			results[i], errs[i] = e.store.ApplyDeliveryEvent(t.Context(), ev)
		})
	}
	close(start)
	wg.Wait()

	tally := map[store.ApplyResult]int{}
	for i, err := range errs {
		if err != nil {
			t.Fatalf("copy %d: %v", i, err)
		}
		tally[results[i]]++
	}
	if want := (map[store.ApplyResult]int{store.ResultApplied: 1, store.ResultDuplicate: copies - 1}); !cmp.Equal(want, tally) {
		t.Errorf("results = %v, want exactly one applied and %d duplicates", tally, copies-1)
	}
	if n := e.updatesOf(t, m.ID); n != 1 {
		t.Errorf("the message was written %d times, want 1", n)
	}
	if got := e.message(t, m.ID); got.State != domain.StateDelivered || !got.UpdatedAt.Equal(epoch.Add(time.Hour)) {
		t.Errorf("message = %s updated %v, want delivered at the one apply", got.State, got.UpdatedAt)
	}
	if rows := e.eventRows(t); len(rows) != 1 {
		t.Errorf("delivery_events has %d rows, want 1", len(rows))
	}
	if diff := cmp.Diff([]string{c.ID.String()}, listener.Drain(t)); diff != "" {
		t.Errorf("notifications (-want +got):\n%s", diff)
	}
}

// Delivered and undelivered for one message race: whichever the database lets
// in first wins, and the other must be stale rather than overwrite it.
func TestApplyDeliveryEvent_OppositeReportsRacingHaveOneWinner(t *testing.T) {
	e := newEnv(t)
	c := e.sending(t, 1)
	e.auditUpdates(t)
	listener := campaigntest.Listen(t, e.pool)

	const rounds = 20
	for i := range rounds {
		m := e.seed(t, c.ID, i, domain.ChannelSMS, domain.StateAccepted)
		events := []store.DeliveryEvent{eventFor(m, domain.StateDelivered), eventFor(m, domain.StateUndelivered)}
		results := make([]store.ApplyResult, len(events))
		errs := make([]error, len(events))
		var wg sync.WaitGroup
		start := make(chan struct{})
		for j := range events {
			wg.Go(func() {
				<-start
				results[j], errs[j] = e.store.ApplyDeliveryEvent(t.Context(), events[j])
			})
		}
		close(start)
		wg.Wait()

		if errs[0] != nil || errs[1] != nil {
			t.Fatalf("round %d: %v / %v", i, errs[0], errs[1])
		}
		slices.Sort(results)
		if want := []store.ApplyResult{store.ResultApplied, store.ResultStale}; !slices.Equal(results, want) {
			t.Fatalf("round %d: results = %v, want one applied and one stale", i, results)
		}
		if n := e.updatesOf(t, m.ID); n != 1 {
			t.Fatalf("round %d: the message was written %d times, want 1", i, n)
		}
	}

	notified := listener.Drain(t)
	if len(notified) != rounds {
		t.Errorf("%d notifications for %d winners", len(notified), rounds)
	}
	for _, payload := range notified {
		if payload != c.ID.String() {
			t.Errorf("notification payload %q, want the campaign id", payload)
		}
	}
}

func (e env) complete(t *testing.T) []uuid.UUID {
	t.Helper()
	ids, err := e.store.CompleteFinishedCampaigns(t.Context())
	if err != nil {
		t.Fatalf("CompleteFinishedCampaigns: %v", err)
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	return ids
}

func (e env) campaign(t *testing.T, id uuid.UUID) domain.Campaign {
	t.Helper()
	c, err := e.store.GetCampaign(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCompleteFinishedCampaigns_AllMessagesFinalCompletesAndNotifiesOnce(t *testing.T) {
	e := newEnv(t)
	c := e.sending(t, 1)
	for i, st := range []domain.MessageState{domain.StateDelivered, domain.StateUndelivered, domain.StateFailed, domain.StateSkipped} {
		e.seed(t, c.ID, i, domain.ChannelSMS, st)
	}
	e.seed(t, c.ID, 10, domain.ChannelEmail, domain.StateDelivered)
	listener := campaigntest.Listen(t, e.pool)
	e.clock.Advance(time.Minute)

	got := e.complete(t)

	if diff := cmp.Diff([]uuid.UUID{c.ID}, got); diff != "" {
		t.Errorf("completed (-want +got):\n%s", diff)
	}
	after := e.campaign(t, c.ID)
	if after.Status != domain.StatusCompleted || after.CompletedAt == nil || !after.CompletedAt.Equal(epoch.Add(time.Minute)) {
		t.Errorf("status %s completed_at %v, want completed at the clock's now", after.Status, after.CompletedAt)
	}
	if after.Version != c.Version+1 || !after.UpdatedAt.Equal(epoch.Add(time.Minute)) {
		t.Errorf("version %d (was %d) updated %v, want a bumped version and updated_at", after.Version, c.Version, after.UpdatedAt)
	}
	if diff := cmp.Diff([]string{c.ID.String()}, listener.Drain(t)); diff != "" {
		t.Errorf("notifications (-want +got):\n%s", diff)
	}
}

// Each of the three states can still change, and either channel can hold one.
func TestCompleteFinishedCampaigns_AnyMessageThatCanStillChangeKeepsItSending(t *testing.T) {
	for _, ch := range []domain.Channel{domain.ChannelSMS, domain.ChannelEmail} {
		for _, st := range []domain.MessageState{domain.StateQueued, domain.StateSending, domain.StateAccepted} {
			t.Run(string(ch)+"/"+string(st), func(t *testing.T) {
				e := newEnv(t)
				c := e.sending(t, 1)
				e.seed(t, c.ID, 1, domain.ChannelSMS, domain.StateDelivered)
				e.seed(t, c.ID, 2, domain.ChannelEmail, domain.StateDelivered)
				e.seed(t, c.ID, 3, ch, st)
				listener := campaigntest.Listen(t, e.pool)

				got := e.complete(t)

				if len(got) != 0 {
					t.Errorf("completed %v, want nothing", got)
				}
				if status := e.campaign(t, c.ID).Status; status != domain.StatusSending {
					t.Errorf("status = %s, want sending", status)
				}
				if n := listener.Drain(t); len(n) != 0 {
					t.Errorf("notified %v", n)
				}
			})
		}
	}
}

func TestCompleteFinishedCampaigns_CompletesWhenTheLastMessageFinishes(t *testing.T) {
	e := newEnv(t)
	c := e.sending(t, 1)
	last := e.seed(t, c.ID, 1, domain.ChannelSMS, domain.StateAccepted)
	e.seed(t, c.ID, 2, domain.ChannelSMS, domain.StateDelivered)
	if got := e.complete(t); len(got) != 0 {
		t.Fatalf("completed %v with a message still accepted", got)
	}

	e.apply(t, eventFor(last, domain.StateDelivered))

	if got := e.complete(t); !slices.Equal(got, []uuid.UUID{c.ID}) {
		t.Errorf("completed %v, want %v", got, c.ID)
	}
}

func TestCompleteFinishedCampaigns_SendingCampaignWithoutMessagesCompletes(t *testing.T) {
	e := newEnv(t)
	c := e.sending(t, 1)

	got := e.complete(t)

	if !slices.Equal(got, []uuid.UUID{c.ID}) {
		t.Errorf("completed %v, want %v", got, c.ID)
	}
}

func TestCompleteFinishedCampaigns_RerunChangesNothing(t *testing.T) {
	e := newEnv(t)
	c := e.sending(t, 1)
	e.seed(t, c.ID, 1, domain.ChannelSMS, domain.StateDelivered)
	e.complete(t)
	first := e.campaign(t, c.ID)
	listener := campaigntest.Listen(t, e.pool)
	e.clock.Advance(time.Hour)

	got := e.complete(t)

	if len(got) != 0 {
		t.Errorf("a second run completed %v", got)
	}
	if diff := cmp.Diff(first, e.campaign(t, c.ID)); diff != "" {
		t.Errorf("the campaign changed on a rerun (-first +second):\n%s", diff)
	}
	if n := listener.Drain(t); len(n) != 0 {
		t.Errorf("a rerun notified %v", n)
	}
}

// Only a sending campaign can complete. A draft or an approving campaign has
// no messages yet (or only some), which must not read as "finished".
func TestCompleteFinishedCampaigns_OnlySendingCampaignsAreTouched(t *testing.T) {
	e := newEnv(t)
	draft := e.createDraft(t, 1)
	approving := e.createDraft(t, 2)
	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		return e.store.TransitionCampaign(t.Context(), tx, approving.ID, domain.StatusDraft, domain.StatusApproving, domain.CampaignPatch{})
	})
	if err != nil {
		t.Fatal(err)
	}
	failed := e.createDraft(t, 3)
	for _, to := range []domain.CampaignStatus{domain.StatusApproving, domain.StatusFailed} {
		from := domain.StatusDraft
		if to == domain.StatusFailed {
			from = domain.StatusApproving
		}
		err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
			return e.store.TransitionCampaign(t.Context(), tx, failed.ID, from, to, domain.CampaignPatch{})
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	e.seed(t, approving.ID, 1, domain.ChannelSMS, domain.StateDelivered)
	before := map[uuid.UUID]domain.Campaign{
		draft.ID: e.campaign(t, draft.ID), approving.ID: e.campaign(t, approving.ID), failed.ID: e.campaign(t, failed.ID),
	}

	got := e.complete(t)

	if len(got) != 0 {
		t.Errorf("completed %v, want nothing", got)
	}
	for id, was := range before {
		if diff := cmp.Diff(was, e.campaign(t, id)); diff != "" {
			t.Errorf("campaign %s (%s) changed (-before +after):\n%s", id, was.Status, diff)
		}
	}
}

func TestCompleteFinishedCampaigns_OnlyTheFinishedOnesOfSeveralComplete(t *testing.T) {
	e := newEnv(t)
	done1, done2, busy := e.sending(t, 1), e.sending(t, 2), e.sending(t, 3)
	e.seed(t, done1.ID, 1, domain.ChannelSMS, domain.StateDelivered)
	e.seed(t, done2.ID, 1, domain.ChannelEmail, domain.StateFailed)
	e.seed(t, busy.ID, 1, domain.ChannelSMS, domain.StateDelivered)
	e.seed(t, busy.ID, 2, domain.ChannelSMS, domain.StateAccepted)
	listener := campaigntest.Listen(t, e.pool)

	got := e.complete(t)

	want := []uuid.UUID{done1.ID, done2.ID}
	if !slices.Equal(got, want) {
		t.Errorf("completed %v, want %v", got, want)
	}
	if status := e.campaign(t, busy.ID).Status; status != domain.StatusSending {
		t.Errorf("busy campaign is %s, want sending", status)
	}
	notified := listener.Drain(t)
	slices.Sort(notified)
	wantNotified := []string{done1.ID.String(), done2.ID.String()}
	slices.Sort(wantNotified)
	if diff := cmp.Diff(wantNotified, notified); diff != "" {
		t.Errorf("notifications (-want +got):\n%s", diff)
	}
}

// Several sweeps at once (every app replica runs one until River elects a
// leader, and a leader change overlaps two) must still complete a campaign
// and announce it once.
func TestCompleteFinishedCampaigns_ConcurrentSweepsCompleteEachCampaignOnce(t *testing.T) {
	e := newEnv(t)
	var want []uuid.UUID
	for n := 1; n <= 5; n++ {
		c := e.sending(t, n)
		e.seed(t, c.ID, 1, domain.ChannelSMS, domain.StateDelivered)
		want = append(want, c.ID)
	}
	listener := campaigntest.Listen(t, e.pool)

	const sweeps = 6
	results := make([][]uuid.UUID, sweeps)
	errs := make([]error, sweeps)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range sweeps {
		wg.Go(func() {
			<-start
			results[i], errs[i] = e.store.CompleteFinishedCampaigns(t.Context())
		})
	}
	close(start)
	wg.Wait()

	var all []uuid.UUID
	for i, err := range errs {
		if err != nil {
			t.Fatalf("sweep %d: %v", i, err)
		}
		all = append(all, results[i]...)
	}
	slices.SortFunc(all, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	if diff := cmp.Diff(want, all); diff != "" {
		t.Errorf("campaigns completed across all sweeps (-want +got):\n%s", diff)
	}
	if n := listener.Drain(t); len(n) != len(want) {
		t.Errorf("%d notifications for %d campaigns: %v", len(n), len(want), n)
	}
}

func TestCompleteFinishedCampaigns_DatabaseFailureIsAnError(t *testing.T) {
	e := newEnv(t)
	e.pool.Close()

	if _, err := e.store.CompleteFinishedCampaigns(t.Context()); err == nil {
		t.Fatal("no error from a closed pool")
	}
}
