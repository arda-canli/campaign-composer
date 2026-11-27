package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

// approving creates campaign n and moves it to approving.
func (e env) approving(t *testing.T, n int) domain.Campaign {
	t.Helper()
	c := e.createDraft(t, n)
	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		return e.store.TransitionCampaign(t.Context(), tx, c.ID, domain.StatusDraft, domain.StatusApproving, domain.CampaignPatch{})
	})
	if err != nil {
		t.Fatalf("transition to approving: %v", err)
	}
	got, err := e.store.GetCampaign(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestGetCampaignForUpdate_ReturnsTheCampaign(t *testing.T) {
	e := newEnv(t)
	c := e.approving(t, 1)

	var got domain.Campaign
	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		var err error
		got, err = e.store.GetCampaignForUpdate(t.Context(), tx, c.ID)
		return err
	})

	if err != nil {
		t.Fatalf("GetCampaignForUpdate: %v", err)
	}
	if diff := cmp.Diff(c, got); diff != "" {
		t.Errorf("campaign (-want +got):\n%s", diff)
	}
}

func TestGetCampaignForUpdate_UnknownIsErrNotFound(t *testing.T) {
	e := newEnv(t)

	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		_, err := e.store.GetCampaignForUpdate(t.Context(), tx, uuid.New())
		return err
	})

	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

// The lock is the point of the method: two materialise jobs finishing their
// channels at the same moment must take turns, or both could miss that the
// other one is done.
func TestGetCampaignForUpdate_LocksTheRowUntilTheTransactionEnds(t *testing.T) {
	e := newEnv(t)
	c := e.approving(t, 1)

	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		if _, err := e.store.GetCampaignForUpdate(t.Context(), tx, c.ID); err != nil {
			return err
		}
		// NOWAIT turns "would wait for the lock" into an immediate error, so
		// the test needs no timing.
		_, probeErr := e.pool.Exec(t.Context(), `SELECT 1 FROM campaigns WHERE id = $1 FOR UPDATE NOWAIT`, c.ID)
		var pgErr *pgconn.PgError
		if !errors.As(probeErr, &pgErr) || pgErr.Code != "55P03" {
			t.Errorf("a second locker got %v, want lock_not_available (55P03): the row is not locked", probeErr)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := e.pool.Exec(t.Context(), `SELECT 1 FROM campaigns WHERE id = $1 FOR UPDATE NOWAIT`, c.ID); err != nil {
		t.Errorf("the lock outlived the transaction: %v", err)
	}
}

func (e env) mergeCursor(t *testing.T, id uuid.UUID, patch string) error {
	t.Helper()
	return e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		return e.store.MergeMaterializeCursor(t.Context(), tx, id, json.RawMessage(patch))
	})
}

func TestMergeMaterializeCursor_AddsKeysWithoutTouchingTheOthers(t *testing.T) {
	e := newEnv(t)
	c := e.approving(t, 1)
	e.clock.Advance(time.Minute)

	if err := e.mergeCursor(t, c.ID, `{"sms": {"done": true}}`); err != nil {
		t.Fatalf("first merge: %v", err)
	}
	if err := e.mergeCursor(t, c.ID, `{"email": {"done": true}}`); err != nil {
		t.Fatalf("second merge: %v", err)
	}

	got, _ := e.store.GetCampaign(t.Context(), c.ID)
	var cursor map[string]map[string]bool
	if err := json.Unmarshal(got.MaterializeCursor, &cursor); err != nil {
		t.Fatalf("cursor %s: %v", got.MaterializeCursor, err)
	}
	want := map[string]map[string]bool{"sms": {"done": true}, "email": {"done": true}}
	if diff := cmp.Diff(want, cursor); diff != "" {
		t.Errorf("cursor (-want +got):\n%s", diff)
	}
	if !got.UpdatedAt.Equal(epoch.Add(time.Minute)) {
		t.Errorf("updated_at = %s, want the merge time %s", got.UpdatedAt, epoch.Add(time.Minute))
	}
}

// The version belongs to draft editing and to status changes; a page of
// progress is neither, and bumping it would make every page a "change" for
// anything comparing versions.
func TestMergeMaterializeCursor_DoesNotBumpTheVersion(t *testing.T) {
	e := newEnv(t)
	c := e.approving(t, 1)

	if err := e.mergeCursor(t, c.ID, `{"sms": {"done": true}}`); err != nil {
		t.Fatal(err)
	}

	got, _ := e.store.GetCampaign(t.Context(), c.ID)
	if got.Version != c.Version {
		t.Errorf("version = %d, want it unchanged at %d", got.Version, c.Version)
	}
}

func TestMergeMaterializeCursor_OnlyWhileApproving(t *testing.T) {
	e := newEnv(t)
	draft := e.createDraft(t, 1)
	sending := e.sending(t, 2)

	for name, id := range map[string]uuid.UUID{"draft": draft.ID, "sending": sending.ID} {
		err := e.mergeCursor(t, id, `{"sms": {"done": true}}`)

		if !errors.Is(err, store.ErrConflict) {
			t.Errorf("%s: err = %v, want ErrConflict", name, err)
		}
		got, _ := e.store.GetCampaign(t.Context(), id)
		if string(got.MaterializeCursor) != `{}` {
			t.Errorf("%s: a refused merge changed the cursor to %s", name, got.MaterializeCursor)
		}
	}
}

func TestMergeMaterializeCursor_UnknownIsErrNotFound(t *testing.T) {
	e := newEnv(t)

	err := e.mergeCursor(t, uuid.New(), `{"sms": {"done": true}}`)

	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestMergeMaterializeCursor_RollsBackWithItsTransaction(t *testing.T) {
	e := newEnv(t)
	c := e.approving(t, 1)
	boom := errors.New("boom")

	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		if err := e.store.MergeMaterializeCursor(t.Context(), tx, c.ID, json.RawMessage(`{"sms": {"done": true}}`)); err != nil {
			return err
		}
		return boom
	})

	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	got, _ := e.store.GetCampaign(t.Context(), c.ID)
	if string(got.MaterializeCursor) != `{}` {
		t.Errorf("cursor = %s, want it rolled back to {}", got.MaterializeCursor)
	}
}

// Acceptance 13: the live dashboard wakes on campaign_events, so every status
// change must say so, exactly once, and only when it took effect.
func TestTransitionCampaign_NotifiesOncePerChange(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	other := e.createDraft(t, 2)
	listener := campaigntest.Listen(t, e.pool)

	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		return e.store.TransitionCampaign(t.Context(), tx, c.ID, domain.StatusDraft, domain.StatusApproving, domain.CampaignPatch{})
	})
	if err != nil {
		t.Fatal(err)
	}

	if diff := cmp.Diff([]string{c.ID.String()}, listener.Drain(t)); diff != "" {
		t.Errorf("notifications (-want +got):\n%s", diff)
	}

	// A second change is a second notification, for its own campaign.
	err = e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		return e.store.TransitionCampaign(t.Context(), tx, other.ID, domain.StatusDraft, domain.StatusApproving, domain.CampaignPatch{})
	})
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{other.ID.String()}, listener.Drain(t)); diff != "" {
		t.Errorf("notifications (-want +got):\n%s", diff)
	}
}

func TestTransitionCampaign_RefusedChangesDoNotNotify(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	boom := errors.New("boom")
	listener := campaigntest.Listen(t, e.pool)

	// Wrong current status, a forbidden edge and an unknown campaign are
	// refused, and the transaction here commits anyway (a caller that swallows
	// the error): a refusal must not leave a notification behind even then.
	refused := func(id uuid.UUID, from, to domain.CampaignStatus) {
		t.Helper()
		var got error
		err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
			got = e.store.TransitionCampaign(t.Context(), tx, id, from, to, domain.CampaignPatch{})
			return nil
		})
		if err != nil || got == nil {
			t.Fatalf("commit = %v, transition = %v; want a commit and a refusal", err, got)
		}
	}
	refused(c.ID, domain.StatusApproving, domain.StatusSending)
	refused(c.ID, domain.StatusDraft, domain.StatusCompleted)
	refused(uuid.New(), domain.StatusDraft, domain.StatusApproving)
	// A change whose transaction rolls back never happened either.
	_ = e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		if err := e.store.TransitionCampaign(t.Context(), tx, c.ID, domain.StatusDraft, domain.StatusApproving, domain.CampaignPatch{}); err != nil {
			return err
		}
		return boom
	})

	if got := listener.Drain(t); len(got) != 0 {
		t.Errorf("notifications = %v, want none", got)
	}
}

func TestHasUnfinishedMessages(t *testing.T) {
	has := func(t *testing.T, e env, id uuid.UUID) bool {
		t.Helper()
		var got bool
		err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
			var err error
			got, err = e.store.HasUnfinishedMessages(t.Context(), tx, id)
			return err
		})
		if err != nil {
			t.Fatalf("HasUnfinishedMessages: %v", err)
		}
		return got
	}

	t.Run("a campaign with no messages has none", func(t *testing.T) {
		e := newEnv(t)
		c := e.approving(t, 1)
		if has(t, e, c.ID) {
			t.Error("true for a campaign with no messages")
		}
	})
	t.Run("each live state counts, on either channel", func(t *testing.T) {
		for _, ch := range []domain.Channel{domain.ChannelSMS, domain.ChannelEmail} {
			for _, st := range []domain.MessageState{domain.StateQueued, domain.StateSending, domain.StateAccepted} {
				e := newEnv(t)
				c := e.approving(t, 1)
				e.insert(t, message(c.ID, 1, ch))
				if _, err := e.pool.Exec(t.Context(), `UPDATE messages SET state = $1`, string(st)); err != nil {
					t.Fatal(err)
				}
				if !has(t, e, c.ID) {
					t.Errorf("%s/%s: false, want true", ch, st)
				}
			}
		}
	})
	t.Run("terminal messages do not count", func(t *testing.T) {
		e := newEnv(t)
		c := e.approving(t, 1)
		for i, st := range []domain.MessageState{domain.StateDelivered, domain.StateUndelivered, domain.StateFailed, domain.StateSkipped} {
			m := message(c.ID, i, domain.ChannelSMS)
			m.State = st
			fin := epoch
			m.FinishedAt = &fin
			e.insert(t, m)
		}
		if has(t, e, c.ID) {
			t.Error("true when every message is terminal")
		}
	})
	t.Run("another campaign's messages do not count", func(t *testing.T) {
		e := newEnv(t)
		c := e.approving(t, 1)
		other := e.approving(t, 2)
		e.insert(t, message(other.ID, 1, domain.ChannelSMS))
		if has(t, e, c.ID) {
			t.Error("true because of another campaign's queued message")
		}
		if !has(t, e, other.ID) {
			t.Error("false for the campaign that owns the queued message")
		}
	})
	t.Run("it sees the transaction's own uncommitted rows", func(t *testing.T) {
		e := newEnv(t)
		c := e.approving(t, 1)
		var got bool
		err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
			if _, err := e.store.InsertMessages(t.Context(), tx, []domain.Message{message(c.ID, 1, domain.ChannelEmail)}); err != nil {
				return err
			}
			var err error
			got, err = e.store.HasUnfinishedMessages(t.Context(), tx, c.ID)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if !got {
			t.Error("false: the check must run inside the transaction that inserted the page")
		}
	})
}

// || on anything but two objects would turn the cursor into an array or a
// scalar, and every later merge would fail with it.
func TestMergeMaterializeCursor_RejectsWhatIsNotAnObject(t *testing.T) {
	for _, patch := range []string{`[1]`, `"x"`, `null`, `7`, ``, `{`} {
		e := newEnv(t)
		c := e.approving(t, 1)

		err := e.mergeCursor(t, c.ID, patch)

		if err == nil {
			t.Errorf("patch %q: accepted, want an error", patch)
		}
		got, _ := e.store.GetCampaign(t.Context(), c.ID)
		if string(got.MaterializeCursor) != `{}` {
			t.Errorf("patch %q: cursor = %s, want it untouched", patch, got.MaterializeCursor)
		}
	}
}

// The last materialise page asks this once per campaign, with the campaign's
// whole audience already in messages: it must be a couple of index probes, not
// a scan of them.
func TestHasUnfinishedMessages_ProbesTheMessagesIndexInsteadOfScanning(t *testing.T) {
	e := newEnv(t)
	const campaigns, perCampaign = 10, 1000
	var target uuid.UUID
	for c := 1; c <= campaigns; c++ {
		camp := e.approving(t, c)
		target = camp.ID
		batch := make([]domain.Message, perCampaign)
		for i := range batch {
			batch[i] = message(camp.ID, i, domain.ChannelSMS)
			if i%2 == 0 {
				batch[i].Channel = domain.ChannelEmail
				batch[i].ID = domain.MessageID(camp.ID, batch[i].CustomerID, domain.ChannelEmail)
			}
			batch[i].State = domain.StateDelivered
		}
		e.insert(t, batch...)
	}
	if _, err := e.pool.Exec(t.Context(), "VACUUM ANALYZE messages, campaigns"); err != nil {
		t.Fatal(err)
	}

	rows, err := e.pool.Query(t.Context(), "EXPLAIN (COSTS OFF) "+store.HasUnfinishedSQL, target)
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
	t.Logf("EXPLAIN of the unfinished check, %d campaigns of %d messages, all finished:\n%s", campaigns, perCampaign, text)

	if !strings.Contains(text, "messages_campaign_channel_state") || strings.Contains(text, "Seq Scan on messages") {
		t.Errorf("the check should probe messages_campaign_channel_state and never scan messages:\n%s", text)
	}
}

func (e env) countIn(t *testing.T, campaignID uuid.UUID, state domain.MessageState) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM messages WHERE campaign_id = $1 AND state = $2`, campaignID, string(state)).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (e env) failQueued(t *testing.T, campaignID uuid.UUID, code string) int64 {
	t.Helper()
	var n int64
	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		var err error
		n, err = e.store.FailQueuedMessages(t.Context(), tx, campaignID, code)
		return err
	})
	if err != nil {
		t.Fatalf("FailQueuedMessages: %v", err)
	}
	return n
}

// A failed campaign must not go on sending: the messages that have not started
// are failed in the same transaction as the campaign.
func TestFailQueuedMessages_FailsOnlyTheQueuedOnesOfThatCampaign(t *testing.T) {
	e := newEnv(t)
	c := e.approving(t, 1)
	other := e.approving(t, 2)
	queuedSMS := e.seed(t, c.ID, 1, domain.ChannelSMS, domain.StateQueued)
	queuedEmail := e.seed(t, c.ID, 2, domain.ChannelEmail, domain.StateQueued)
	// Messages already on their way cannot be recalled: they finish normally.
	untouched := map[domain.MessageState]domain.Message{}
	for i, st := range []domain.MessageState{domain.StateSending, domain.StateAccepted, domain.StateDelivered, domain.StateUndelivered, domain.StateFailed, domain.StateSkipped} {
		untouched[st] = e.seed(t, c.ID, 10+i, domain.ChannelSMS, st)
	}
	otherQueued := e.seed(t, other.ID, 1, domain.ChannelSMS, domain.StateQueued)
	otherAccepted := e.seed(t, other.ID, 2, domain.ChannelSMS, domain.StateAccepted)
	e.clock.Advance(time.Hour)
	now := e.clock.Now()
	before := map[uuid.UUID]domain.Message{}
	for _, m := range untouched {
		before[m.ID] = e.message(t, m.ID)
	}
	before[otherQueued.ID], before[otherAccepted.ID] = e.message(t, otherQueued.ID), e.message(t, otherAccepted.ID)

	n := e.failQueued(t, c.ID, "campaign_failed")

	if n != 2 {
		t.Errorf("failed %d messages, want the 2 queued ones", n)
	}
	for _, q := range []domain.Message{queuedSMS, queuedEmail} {
		got := e.message(t, q.ID)
		if got.State != domain.StateFailed || got.ErrorCode != "campaign_failed" || got.FinishedAt == nil || !got.FinishedAt.Equal(now) || !got.UpdatedAt.Equal(now) || got.Attempts != 0 {
			t.Errorf("queued message %s = %s/%q finished %v updated %v attempts %d, want failed/campaign_failed finished and updated at %s",
				q.ID, got.State, got.ErrorCode, got.FinishedAt, got.UpdatedAt, got.Attempts, now)
		}
	}
	for id, want := range before {
		if diff := cmp.Diff(want, e.message(t, id)); diff != "" {
			t.Errorf("message %s changed (-before +after):\n%s", id, diff)
		}
	}
	if got := e.countIn(t, other.ID, domain.StateQueued); got != 1 {
		t.Errorf("the other campaign has %d queued messages, want its 1", got)
	}
}

func TestFailQueuedMessages_WithNothingQueuedFailsNothing(t *testing.T) {
	e := newEnv(t)
	c := e.approving(t, 1)
	e.seed(t, c.ID, 1, domain.ChannelSMS, domain.StateAccepted)

	if n := e.failQueued(t, c.ID, "campaign_failed"); n != 0 {
		t.Errorf("failed %d messages, want 0", n)
	}
	if n := e.failQueued(t, uuid.New(), "campaign_failed"); n != 0 {
		t.Errorf("an unknown campaign: failed %d messages, want 0", n)
	}
}

func TestFailQueuedMessages_RollsBackWithItsTransaction(t *testing.T) {
	e := newEnv(t)
	c := e.approving(t, 1)
	m := e.seed(t, c.ID, 1, domain.ChannelSMS, domain.StateQueued)
	boom := errors.New("boom")

	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		if _, err := e.store.FailQueuedMessages(t.Context(), tx, c.ID, "campaign_failed"); err != nil {
			return err
		}
		return boom
	})

	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if got := e.message(t, m.ID); got.State != domain.StateQueued {
		t.Errorf("state = %s, want queued: the failure must roll back with its transaction", got.State)
	}
}

func TestFailQueuedMessages_RequiresACode(t *testing.T) {
	e := newEnv(t)
	c := e.approving(t, 1)
	m := e.seed(t, c.ID, 1, domain.ChannelSMS, domain.StateQueued)

	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		_, err := e.store.FailQueuedMessages(t.Context(), tx, c.ID, "")
		return err
	})

	if err == nil {
		t.Error("accepted an empty error code")
	}
	if got := e.message(t, m.ID); got.State != domain.StateQueued {
		t.Errorf("state = %s, want queued", got.State)
	}
}

// A message the worker has already moved to sending is not "queued" any more,
// so the bulk update skips it even when the two race: the guard is re-checked
// on the row as it is after the worker's update.
func TestFailQueuedMessages_DoesNotTakeAMessageTheWorkerJustStarted(t *testing.T) {
	e := newEnv(t)
	c := e.approving(t, 1)
	starting := e.seed(t, c.ID, 1, domain.ChannelSMS, domain.StateQueued)
	waiting := e.seed(t, c.ID, 2, domain.ChannelSMS, domain.StateQueued)

	// The worker's transition is open (uncommitted) when the bulk update runs.
	workerTx, err := e.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = workerTx.Rollback(t.Context()) }()
	if _, err := workerTx.Exec(t.Context(), `UPDATE messages SET state = 'sending' WHERE id = $1`, starting.ID); err != nil {
		t.Fatal(err)
	}
	done := make(chan int64, 1)
	go func() {
		var n int64
		_ = e.store.InTx(t.Context(), func(tx pgx.Tx) error {
			var err error
			n, err = e.store.FailQueuedMessages(t.Context(), tx, c.ID, "campaign_failed")
			return err
		})
		done <- n
	}()
	// The bulk update blocks on the worker's row lock; release it once it does.
	waitUntilBlocked(t, e)
	if err := workerTx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}

	if n := <-done; n != 1 {
		t.Errorf("failed %d messages, want only the one still queued", n)
	}
	if got := e.message(t, starting.ID); got.State != domain.StateSending {
		t.Errorf("the started message is %s, want sending", got.State)
	}
	if got := e.message(t, waiting.ID); got.State != domain.StateFailed {
		t.Errorf("the waiting message is %s, want failed", got.State)
	}
}

// waitUntilBlocked returns once some backend of the test database waits on a
// lock, which is how a test releases a lock at the right moment without
// sleeping.
func waitUntilBlocked(t *testing.T, e env) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for {
		var n int
		err := e.pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&n)
		if err != nil {
			t.Fatalf("waiting for a blocked request: %v", err)
		}
		if n > 0 {
			return
		}
		runtime.Gosched()
	}
}

// Failing a campaign must cost the campaign's own rows, not a scan of the
// table every other campaign's messages are in.
func TestFailQueuedMessages_UsesTheCampaignIndexInsteadOfScanning(t *testing.T) {
	e := newEnv(t)
	const campaigns, perCampaign = 10, 1000
	var target uuid.UUID
	for c := 1; c <= campaigns; c++ {
		camp := e.approving(t, c)
		target = camp.ID
		batch := make([]domain.Message, perCampaign)
		for i := range batch {
			batch[i] = message(camp.ID, i, domain.ChannelSMS)
			if i%2 == 0 {
				batch[i].Channel = domain.ChannelEmail
				batch[i].ID = domain.MessageID(camp.ID, batch[i].CustomerID, domain.ChannelEmail)
			}
		}
		e.insert(t, batch...)
	}
	if _, err := e.pool.Exec(t.Context(), "VACUUM ANALYZE messages, campaigns"); err != nil {
		t.Fatal(err)
	}

	rows, err := e.pool.Query(t.Context(), "EXPLAIN (COSTS OFF) "+store.FailQueuedSQL, target, "campaign_failed", e.clock.Now())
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
	t.Logf("EXPLAIN of failing a campaign's queued messages, %d campaigns of %d messages:\n%s", campaigns, perCampaign, text)

	if !strings.Contains(text, "messages_campaign_channel_state") || !strings.Contains(text, "campaign_id") || strings.Contains(text, "Seq Scan on messages") {
		t.Errorf("the update should reach its rows through messages_campaign_channel_state by campaign and never scan messages:\n%s", text)
	}
}
