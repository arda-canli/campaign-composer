package store_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

// inFlight inserts a queued message of campaign c and moves it to sending the
// way the worker does, which counts the first attempt.
func (e env) inFlight(t *testing.T, c domain.Campaign, n int, ch domain.Channel) domain.Message {
	t.Helper()
	m := message(c.ID, n, ch)
	e.insert(t, m)
	changed, err := e.store.TransitionMessage(t.Context(), m.ID, domain.StateSending, domain.ActorWorker, domain.MessagePatch{IncrementAttempts: true})
	if err != nil || !changed {
		t.Fatalf("mark sending: changed = %v, err = %v", changed, err)
	}
	return m
}

// attemptRow is a row of message_attempts, read with SQL and not with the
// store, so a test of the store's writes does not lean on the store's reads.
type attemptRow struct {
	CampaignID uuid.UUID
	Channel    string
	Number     int
	Outcome    string
	HTTPStatus *int
	ErrorCode  *string
	StartedAt  time.Time
	DurationMS int
}

func (e env) attemptRows(t *testing.T, messageID uuid.UUID) []attemptRow {
	t.Helper()
	rows, err := e.pool.Query(t.Context(), `SELECT campaign_id, channel, attempt, outcome, http_status, error_code, started_at, duration_ms
		FROM message_attempts WHERE message_id = $1 ORDER BY attempt`, messageID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []attemptRow
	for rows.Next() {
		var r attemptRow
		if err := rows.Scan(&r.CampaignID, &r.Channel, &r.Number, &r.Outcome, &r.HTTPStatus, &r.ErrorCode, &r.StartedAt, &r.DurationMS); err != nil {
			t.Fatal(err)
		}
		r.StartedAt = r.StartedAt.UTC()
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func accepted(n int) *domain.Attempt {
	return &domain.Attempt{Number: n, Outcome: domain.AttemptAccepted, HTTPStatus: 202, StartedAt: epoch.Add(time.Second), Duration: 120 * time.Millisecond}
}

func TestTransitionMessage_RecordsTheAttemptWithTheStateChange(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	m := e.inFlight(t, c, 1, domain.ChannelEmail)
	pid := "email_1"

	changed, err := e.store.TransitionMessage(t.Context(), m.ID, domain.StateAccepted, domain.ActorWorker,
		domain.MessagePatch{ProviderMessageID: &pid, Attempt: accepted(1)})

	if err != nil || !changed {
		t.Fatalf("changed = %v, err = %v; want a state change", changed, err)
	}
	got, err := e.store.GetMessage(t.Context(), m.ID)
	if err != nil || got.State != domain.StateAccepted {
		t.Fatalf("state = %v (err %v), want accepted", got.State, err)
	}
	want := []attemptRow{{CampaignID: c.ID, Channel: "email", Number: 1, Outcome: "accepted", HTTPStatus: new(202), StartedAt: epoch.Add(time.Second), DurationMS: 120}}
	if diff := cmp.Diff(want, e.attemptRows(t, m.ID)); diff != "" {
		t.Errorf("attempt rows (-want +got):\n%s", diff)
	}
}

// What the row does not know is NULL and not a made-up value: no status when no
// response arrived, no code when nothing went wrong.
func TestTransitionMessage_AnAttemptWithoutAResponseStoresNulls(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	m := e.inFlight(t, c, 1, domain.ChannelSMS)

	_, err := e.store.TransitionMessage(t.Context(), m.ID, domain.StateQueued, domain.ActorWorker, domain.MessagePatch{
		Attempt: &domain.Attempt{Number: 1, Outcome: domain.AttemptTimeout, StartedAt: epoch, Duration: 10 * time.Second},
	})

	if err != nil {
		t.Fatal(err)
	}
	rows := e.attemptRows(t, m.ID)
	if len(rows) != 1 || rows[0].HTTPStatus != nil || rows[0].ErrorCode != nil || rows[0].DurationMS != 10_000 || rows[0].Outcome != "timeout" {
		t.Errorf("rows = %+v, want one timeout with no status, no code and 10000 ms", rows)
	}
}

func TestTransitionMessage_ARejectionKeepsTheProvidersCode(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	m := e.inFlight(t, c, 1, domain.ChannelSMS)
	code := "invalid_recipient"

	_, err := e.store.TransitionMessage(t.Context(), m.ID, domain.StateFailed, domain.ActorWorker, domain.MessagePatch{
		ErrorCode: &code,
		Attempt:   &domain.Attempt{Number: 1, Outcome: domain.AttemptRejected, HTTPStatus: 400, ErrorCode: code, StartedAt: epoch, Duration: 7 * time.Millisecond},
	})

	if err != nil {
		t.Fatal(err)
	}
	rows := e.attemptRows(t, m.ID)
	if len(rows) != 1 || rows[0].ErrorCode == nil || *rows[0].ErrorCode != code || rows[0].HTTPStatus == nil || *rows[0].HTTPStatus != 400 {
		t.Errorf("rows = %+v, want one rejection, HTTP 400, invalid_recipient", rows)
	}
}

// The call happened whatever became of the state change: a delivery report
// that finished the message first must not erase the retry that got a replay.
func TestTransitionMessage_ARefusedTransitionStillRecordsItsAttempt(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	m := e.inFlight(t, c, 1, domain.ChannelSMS)
	if _, err := e.pool.Exec(t.Context(), `UPDATE messages SET state = 'delivered', finished_at = $2 WHERE id = $1`, m.ID, epoch); err != nil {
		t.Fatal(err)
	}

	changed, err := e.store.TransitionMessage(t.Context(), m.ID, domain.StateAccepted, domain.ActorWorker, domain.MessagePatch{
		Attempt: &domain.Attempt{Number: 1, Outcome: domain.AttemptReplayed, HTTPStatus: 202, StartedAt: epoch, Duration: time.Millisecond},
	})

	if err != nil || changed {
		t.Fatalf("changed = %v, err = %v; want a quiet refusal", changed, err)
	}
	got, _ := e.store.GetMessage(t.Context(), m.ID)
	if got.State != domain.StateDelivered {
		t.Errorf("state = %s, want the delivery to stand", got.State)
	}
	rows := e.attemptRows(t, m.ID)
	if len(rows) != 1 || rows[0].Outcome != "replayed" {
		t.Errorf("rows = %+v, want the replay recorded", rows)
	}
}

// River can hand the same attempt out again (a crash after the write, before
// the job was marked done). The second write must not fail the job and must not
// change what was recorded.
func TestTransitionMessage_AReDeliveredAttemptIsWrittenOnce(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	m := e.inFlight(t, c, 1, domain.ChannelSMS)
	first := domain.MessagePatch{Attempt: &domain.Attempt{Number: 1, Outcome: domain.AttemptUnavailable, HTTPStatus: 503, StartedAt: epoch, Duration: 9 * time.Millisecond}}
	again := domain.MessagePatch{Attempt: &domain.Attempt{Number: 1, Outcome: domain.AttemptAccepted, HTTPStatus: 202, StartedAt: epoch.Add(time.Minute), Duration: time.Second}}

	if _, err := e.store.TransitionMessage(t.Context(), m.ID, domain.StateQueued, domain.ActorWorker, first); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.TransitionMessage(t.Context(), m.ID, domain.StateQueued, domain.ActorWorker, again); err != nil {
		t.Fatalf("the re-delivered attempt failed: %v", err)
	}

	rows := e.attemptRows(t, m.ID)
	if len(rows) != 1 || rows[0].Outcome != "unavailable" || rows[0].DurationMS != 9 {
		t.Errorf("rows = %+v, want the first write only", rows)
	}
}

// A trigger stands in for any failure of the attempt's insert: the transition
// that travels with it must roll back, or the record and the state disagree.
func TestTransitionMessage_AFailedAttemptInsertRollsTheTransitionBack(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	m := e.inFlight(t, c, 1, domain.ChannelSMS)
	e.failOn(t, "message_attempts", "INSERT", "true")
	pid := "sms_1"

	changed, err := e.store.TransitionMessage(t.Context(), m.ID, domain.StateAccepted, domain.ActorWorker,
		domain.MessagePatch{ProviderMessageID: &pid, Attempt: accepted(1)})

	if err == nil || changed {
		t.Fatalf("changed = %v, err = %v; want an error", changed, err)
	}
	got, _ := e.store.GetMessage(t.Context(), m.ID)
	if got.State != domain.StateSending || got.ProviderMessageID != "" || got.AcceptedAt != nil {
		t.Errorf("message = %s, provider id %q, accepted at %v; want it untouched, still sending", got.State, got.ProviderMessageID, got.AcceptedAt)
	}
}

// And the other way round: a state change that fails takes its attempt with it.
func TestTransitionMessage_AFailedStateChangeRollsTheAttemptBack(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	m := e.inFlight(t, c, 1, domain.ChannelSMS)
	e.failOn(t, "messages", "UPDATE", "NEW.state = 'accepted'")

	_, err := e.store.TransitionMessage(t.Context(), m.ID, domain.StateAccepted, domain.ActorWorker, domain.MessagePatch{Attempt: accepted(1)})

	if err == nil {
		t.Fatal("want an error")
	}
	if rows := e.attemptRows(t, m.ID); len(rows) != 0 {
		t.Errorf("rows = %+v, want none: the state change did not happen", rows)
	}
}

// failOn makes statements of kind on table fail when cond holds.
func (e env) failOn(t *testing.T, table, kind, cond string) {
	t.Helper()
	for _, q := range []string{
		`CREATE FUNCTION refuse_write() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused by the test'; END $$`,
		`CREATE TRIGGER refuse BEFORE ` + kind + ` ON ` + table + ` FOR EACH ROW WHEN (` + cond + `) EXECUTE FUNCTION refuse_write()`,
	} {
		if _, err := e.pool.Exec(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

func TestTransitionMessage_AnUnknownMessageRecordsNoAttempt(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	// Another message exists, so an attempt for the unknown one would have a
	// campaign to hang on if the insert were not tied to the message.
	e.insert(t, message(c.ID, 1, domain.ChannelSMS))
	unknown := uuid.New()

	_, err := e.store.TransitionMessage(t.Context(), unknown, domain.StateAccepted, domain.ActorWorker, domain.MessagePatch{Attempt: accepted(1)})

	if !errors.Is(err, store.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
	var rows int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM message_attempts`).Scan(&rows); err != nil || rows != 0 {
		t.Errorf("attempt rows = %d (err %v), want none", rows, err)
	}
}

func TestTransitionMessage_RefusesAnAttemptTheDatabaseWouldRefuse(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	m := e.inFlight(t, c, 1, domain.ChannelSMS)

	for name, a := range map[string]*domain.Attempt{
		"an outcome outside the set": {Number: 1, Outcome: "delivered", StartedAt: epoch},
		"attempt zero":               {Number: 0, Outcome: domain.AttemptAccepted, StartedAt: epoch},
		"a negative duration":        {Number: 1, Outcome: domain.AttemptAccepted, StartedAt: epoch, Duration: -time.Second},
		"no start time":              {Number: 1, Outcome: domain.AttemptAccepted},
	} {
		changed, err := e.store.TransitionMessage(t.Context(), m.ID, domain.StateAccepted, domain.ActorWorker, domain.MessagePatch{Attempt: a})
		if err == nil || changed {
			t.Errorf("%s: changed = %v, err = %v; want an error", name, changed, err)
		}
	}
	if got, _ := e.store.GetMessage(t.Context(), m.ID); got.State != domain.StateSending {
		t.Errorf("state = %s, want sending: nothing was applied", got.State)
	}
}

func TestAttemptsFor_ListsThemInAttemptOrderWithEveryField(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	m := e.inFlight(t, c, 1, domain.ChannelEmail)
	other := e.inFlight(t, c, 2, domain.ChannelEmail)
	record := func(id uuid.UUID, to domain.MessageState, a domain.Attempt) {
		t.Helper()
		if _, err := e.store.TransitionMessage(t.Context(), id, to, domain.ActorWorker, domain.MessagePatch{Attempt: &a}); err != nil {
			t.Fatal(err)
		}
	}
	// Written out of order on purpose: the read orders them.
	record(m.ID, domain.StateQueued, domain.Attempt{Number: 2, Outcome: domain.AttemptRateLimited, HTTPStatus: 429, StartedAt: epoch.Add(2 * time.Second), Duration: 4 * time.Millisecond})
	record(m.ID, domain.StateQueued, domain.Attempt{Number: 1, Outcome: domain.AttemptUnavailable, HTTPStatus: 503, StartedAt: epoch.Add(time.Second), Duration: 31 * time.Millisecond})
	record(m.ID, domain.StateQueued, domain.Attempt{Number: 3, Outcome: domain.AttemptNetwork, ErrorCode: "canceled", StartedAt: epoch.Add(3 * time.Second), Duration: time.Millisecond})
	record(other.ID, domain.StateQueued, domain.Attempt{Number: 1, Outcome: domain.AttemptTimeout, StartedAt: epoch, Duration: time.Second})

	got, err := e.store.AttemptsFor(t.Context(), m.ID)

	if err != nil {
		t.Fatal(err)
	}
	want := []domain.Attempt{
		{Number: 1, Outcome: domain.AttemptUnavailable, HTTPStatus: 503, StartedAt: epoch.Add(time.Second), Duration: 31 * time.Millisecond},
		{Number: 2, Outcome: domain.AttemptRateLimited, HTTPStatus: 429, StartedAt: epoch.Add(2 * time.Second), Duration: 4 * time.Millisecond},
		{Number: 3, Outcome: domain.AttemptNetwork, ErrorCode: "canceled", StartedAt: epoch.Add(3 * time.Second), Duration: time.Millisecond},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("attempts (-want +got):\n%s", diff)
	}
}

func TestAttemptsFor_AMessageWithNoneHasAnEmptyList(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	m := message(c.ID, 1, domain.ChannelSMS)
	e.insert(t, m)

	got, err := e.store.AttemptsFor(t.Context(), m.ID)

	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("= %v (nil: %v), %v; want an empty, non-nil list", got, got == nil, err)
	}
}

// The worker's writes race with callbacks, with other jobs of the same
// campaign and with each other's retries: whatever interleaves, an attempt is
// recorded exactly once and the message keeps one state.
func TestTransitionMessage_ConcurrentAttemptsOfDifferentMessagesAreAllRecorded(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	const n = 40
	msgs := make([]domain.Message, n)
	for i := range msgs {
		msgs[i] = e.inFlight(t, c, i, domain.ChannelSMS)
	}

	var wg sync.WaitGroup
	for _, m := range msgs {
		wg.Go(func() {
			pid := "sms_" + m.ID.String()
			if _, err := e.store.TransitionMessage(t.Context(), m.ID, domain.StateAccepted, domain.ActorWorker,
				domain.MessagePatch{ProviderMessageID: &pid, Attempt: accepted(1)}); err != nil {
				t.Errorf("message %s: %v", m.ID, err)
			}
		})
	}
	wg.Wait()

	var rows int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM message_attempts WHERE campaign_id = $1`, c.ID).Scan(&rows); err != nil || rows != n {
		t.Errorf("attempt rows = %d (err %v), want %d", rows, err, n)
	}
}
