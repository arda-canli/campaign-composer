package store_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

func (e env) insertReturning(t *testing.T, msgs []domain.Message) []uuid.UUID {
	t.Helper()
	var ids []uuid.UUID
	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		var err error
		ids, err = e.store.InsertMessages(t.Context(), tx, msgs)
		return err
	})
	if err != nil {
		t.Fatalf("InsertMessages: %v", err)
	}
	return ids
}

func TestInsertMessages_ThousandRowsInOneCallThenOnlyTheNewOnesOnRerun(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	first := make([]domain.Message, 1000)
	for i := range first {
		first[i] = message(c.ID, i, domain.ChannelSMS)
	}

	inserted := e.insertReturning(t, first)

	if len(inserted) != 1000 {
		t.Fatalf("first insert returned %d ids, want 1000", len(inserted))
	}
	again := slices.Clone(first)
	for i := 1000; i < 1010; i++ {
		again = append(again, message(c.ID, i, domain.ChannelSMS))
	}

	inserted = e.insertReturning(t, again)

	var wantNew []uuid.UUID
	for _, m := range again[1000:] {
		wantNew = append(wantNew, m.ID)
	}
	byString := func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) }
	slices.SortFunc(inserted, byString)
	slices.SortFunc(wantNew, byString)
	if diff := cmp.Diff(wantNew, inserted); diff != "" {
		t.Errorf("re-insert returned (-want only the 10 new +got):\n%s", diff)
	}
	var rows int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM messages WHERE campaign_id = $1", c.ID).Scan(&rows); err != nil || rows != 1010 {
		t.Errorf("rows = %d (err %v), want 1010", rows, err)
	}
}

func TestInsertMessages_StoresEveryFieldCorrectly(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	e.clock.Advance(5 * time.Minute)
	finished := epoch.Add(2 * time.Minute)

	queued := message(c.ID, 1, domain.ChannelEmail)
	queued.Address = "elif@example.com"
	queued.Language = "tr"
	queued.QueuedAt = epoch.Add(time.Minute)
	tooLong := message(c.ID, 2, domain.ChannelSMS)
	tooLong.State = domain.StateFailed
	tooLong.ErrorCode = "too_long_after_render"
	tooLong.ErrorDetail = "rendered 170 characters, limit 160"
	tooLong.FinishedAt = &finished
	noVars := message(c.ID, 3, domain.ChannelSMS)
	noVars.Vars = nil

	e.insert(t, queued, tooLong, noVars)

	now := epoch.Add(5 * time.Minute)
	wantQueued := queued
	wantQueued.UpdatedAt = now
	wantTooLong := tooLong
	wantTooLong.UpdatedAt = now
	wantNoVars := noVars
	wantNoVars.Vars = map[string]string{}
	wantNoVars.UpdatedAt = now
	for _, want := range []domain.Message{wantQueued, wantTooLong, wantNoVars} {
		got, err := e.store.GetMessage(t.Context(), want.ID)
		if err != nil {
			t.Fatalf("GetMessage(%s): %v", want.ID, err)
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("message %s (-want +got):\n%s", want.ID, diff)
		}
	}
}

func TestInsertMessages_EmptyBatchIsANoOp(t *testing.T) {
	e := newEnv(t)

	ids := e.insertReturning(t, nil)

	if len(ids) != 0 {
		t.Errorf("ids = %v, want none", ids)
	}
}

func TestInsertMessages_RejectsAnIDThatIsNotTheMessageIdentity(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	bad := message(c.ID, 1, domain.ChannelSMS)
	bad.ID = uuid.New() // would defeat the exactly-once guarantee (S2)

	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		_, err := e.store.InsertMessages(t.Context(), tx, []domain.Message{bad})
		return err
	})

	if err == nil {
		t.Fatal("a message whose id is not MessageID(campaign, customer, channel) was accepted")
	}
}

func TestInsertMessages_RollsBackWithItsTransaction(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	boom := errors.New("boom")

	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		if _, err := e.store.InsertMessages(t.Context(), tx, []domain.Message{message(c.ID, 1, domain.ChannelSMS)}); err != nil {
			return err
		}
		return boom
	})

	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if _, err := e.store.GetMessage(t.Context(), message(c.ID, 1, domain.ChannelSMS).ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetMessage err = %v, want ErrNotFound after rollback", err)
	}
}

func TestInsertMessages_UnknownCampaignFails(t *testing.T) {
	e := newEnv(t)

	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		_, err := e.store.InsertMessages(t.Context(), tx, []domain.Message{message(uuid.New(), 1, domain.ChannelSMS)})
		return err
	})

	if err == nil {
		t.Fatal("a message for a campaign that does not exist was accepted")
	}
}

func TestGetMessage_UnknownIsErrNotFound(t *testing.T) {
	e := newEnv(t)

	_, err := e.store.GetMessage(t.Context(), uuid.New())

	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

// seed inserts one message that is already in state, however unreachable.
func (e env) seed(t *testing.T, campaignID uuid.UUID, n int, ch domain.Channel, state domain.MessageState) domain.Message {
	t.Helper()
	m := message(campaignID, n, ch)
	m.State = state
	if state.Terminal() {
		m.FinishedAt = ptr(epoch)
	}
	e.insert(t, m)
	return m
}

func TestTransitionMessage_ForwardOnlyScenarios(t *testing.T) {
	tests := []struct {
		name        string
		from        domain.MessageState
		steps       []step
		wantState   domain.MessageState
		wantChanged []bool
	}{
		{
			"a callback delivered on a queued message applies",
			domain.StateQueued,
			[]step{{domain.StateDelivered, domain.ActorCallback}},
			domain.StateDelivered, []bool{true},
		},
		{
			"a callback delivered on a sending message applies",
			domain.StateSending,
			[]step{{domain.StateDelivered, domain.ActorCallback}},
			domain.StateDelivered, []bool{true},
		},
		{
			"a callback delivered on an accepted message applies",
			domain.StateAccepted,
			[]step{{domain.StateDelivered, domain.ActorCallback}},
			domain.StateDelivered, []bool{true},
		},
		{
			"a callback undelivered on an accepted message applies",
			domain.StateAccepted,
			[]step{{domain.StateUndelivered, domain.ActorCallback}},
			domain.StateUndelivered, []bool{true},
		},
		{
			"the worker's late accepted after delivered does not apply",
			domain.StateSending,
			[]step{{domain.StateDelivered, domain.ActorCallback}, {domain.StateAccepted, domain.ActorWorker}},
			domain.StateDelivered, []bool{true, false},
		},
		{
			"a worker moves a sending message back to queued",
			domain.StateSending,
			[]step{{domain.StateQueued, domain.ActorWorker}},
			domain.StateQueued, []bool{true},
		},
		{
			"a callback cannot turn delivered into undelivered",
			domain.StateAccepted,
			[]step{{domain.StateDelivered, domain.ActorCallback}, {domain.StateUndelivered, domain.ActorCallback}},
			domain.StateDelivered, []bool{true, false},
		},
		{
			"a repeated callback is a stale no-change",
			domain.StateAccepted,
			[]step{{domain.StateDelivered, domain.ActorCallback}, {domain.StateDelivered, domain.ActorCallback}},
			domain.StateDelivered, []bool{true, false},
		},
		{
			"the normal worker path",
			domain.StateQueued,
			[]step{{domain.StateSending, domain.ActorWorker}, {domain.StateAccepted, domain.ActorWorker}, {domain.StateDelivered, domain.ActorCallback}},
			domain.StateDelivered, []bool{true, true, true},
		},
		{
			"a worker skips a sending message whose retry finds consent revoked",
			domain.StateSending,
			[]step{{domain.StateSkipped, domain.ActorWorker}},
			domain.StateSkipped, []bool{true},
		},
		{
			"a worker cannot skip a message the provider already accepted",
			domain.StateAccepted,
			[]step{{domain.StateSkipped, domain.ActorWorker}},
			domain.StateAccepted, []bool{false},
		},
		{
			"a worker cannot take a failed message back to queued",
			domain.StateFailed,
			[]step{{domain.StateQueued, domain.ActorWorker}},
			domain.StateFailed, []bool{false},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			c := e.createDraft(t, 1)
			m := e.seed(t, c.ID, 1, domain.ChannelSMS, tc.from)

			for i, s := range tc.steps {
				changed, err := e.store.TransitionMessage(t.Context(), m.ID, s.to, s.by, domain.MessagePatch{})
				if err != nil {
					t.Fatalf("step %d: %v", i, err)
				}
				if changed != tc.wantChanged[i] {
					t.Errorf("step %d (%s): changed = %v, want %v", i, s.to, changed, tc.wantChanged[i])
				}
			}

			got, _ := e.store.GetMessage(t.Context(), m.ID)
			if got.State != tc.wantState {
				t.Errorf("final state = %s, want %s", got.State, tc.wantState)
			}
		})
	}
}

type step struct {
	to domain.MessageState
	by domain.Actor
}

// The database must agree with domain.CanTransition on every pair. This is
// the test that stops the SQL guard and the documented state machine from
// drifting apart.
func TestTransitionMessage_DatabaseAgreesWithTheDomainTableOnEveryPair(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	n := 0
	for _, from := range domain.AllMessageStates() {
		for _, to := range domain.AllMessageStates() {
			for _, by := range []domain.Actor{domain.ActorWorker, domain.ActorCallback} {
				n++
				m := e.seed(t, c.ID, n, domain.ChannelSMS, from)

				changed, err := e.store.TransitionMessage(t.Context(), m.ID, to, by, domain.MessagePatch{})

				name := fmt.Sprintf("%s -> %s by actor %d", from, to, by)
				if err != nil {
					t.Errorf("%s: %v", name, err)
					continue
				}
				if want := domain.CanTransition(from, to, by); changed != want {
					t.Errorf("%s: changed = %v, domain says %v", name, changed, want)
				}
				got, _ := e.store.GetMessage(t.Context(), m.ID)
				wantState := from
				if changed {
					wantState = to
				}
				if got.State != wantState {
					t.Errorf("%s: state = %s, want %s", name, got.State, wantState)
				}
			}
		}
	}
}

func TestTransitionMessage_AppliesThePatchWhenItChangesAndOnlyThen(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	m := e.seed(t, c.ID, 1, domain.ChannelEmail, domain.StateQueued)
	e.clock.Advance(time.Minute)

	// A retry that fails: the attempt is counted and the reason recorded.
	_, err := e.store.TransitionMessage(t.Context(), m.ID, domain.StateSending, domain.ActorWorker, domain.MessagePatch{IncrementAttempts: true})
	if err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(time.Minute)
	_, err = e.store.TransitionMessage(t.Context(), m.ID, domain.StateQueued, domain.ActorWorker, domain.MessagePatch{
		ErrorCode: ptr("provider_timeout"), ErrorDetail: ptr("no answer in 10s"),
	})
	if err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(time.Minute)
	_, err = e.store.TransitionMessage(t.Context(), m.ID, domain.StateSending, domain.ActorWorker, domain.MessagePatch{IncrementAttempts: true})
	if err != nil {
		t.Fatal(err)
	}
	acceptedAt := epoch.Add(10 * time.Minute)
	changed, err := e.store.TransitionMessage(t.Context(), m.ID, domain.StateAccepted, domain.ActorWorker, domain.MessagePatch{
		ProviderMessageID: ptr("re_123"), AcceptedAt: &acceptedAt,
	})
	if err != nil || !changed {
		t.Fatalf("accepted: changed = %v, err = %v", changed, err)
	}

	got, _ := e.store.GetMessage(t.Context(), m.ID)
	if got.Attempts != 2 || got.ProviderMessageID != "re_123" || got.ErrorCode != "provider_timeout" || got.ErrorDetail != "no answer in 10s" {
		t.Errorf("patch not applied: %+v", got)
	}
	if got.AcceptedAt == nil || !got.AcceptedAt.Equal(acceptedAt) {
		t.Errorf("AcceptedAt = %v, want the patch's %v", got.AcceptedAt, acceptedAt)
	}
	if got.FinishedAt != nil {
		t.Errorf("FinishedAt = %v on a non-terminal message", got.FinishedAt)
	}
	if want := epoch.Add(3 * time.Minute); !got.UpdatedAt.Equal(want) {
		t.Errorf("UpdatedAt = %v, want the injected clock's %v", got.UpdatedAt, want)
	}
}

func TestTransitionMessage_RefusedTransitionIgnoresItsPatch(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	m := e.seed(t, c.ID, 1, domain.ChannelSMS, domain.StateDelivered)
	before, _ := e.store.GetMessage(t.Context(), m.ID)
	e.clock.Advance(time.Hour)

	changed, err := e.store.TransitionMessage(t.Context(), m.ID, domain.StateAccepted, domain.ActorWorker, domain.MessagePatch{
		IncrementAttempts: true, ProviderMessageID: ptr("late"), ErrorCode: ptr("late"),
	})

	if err != nil || changed {
		t.Fatalf("changed = %v, err = %v; want a quiet refusal", changed, err)
	}
	after, _ := e.store.GetMessage(t.Context(), m.ID)
	if diff := cmp.Diff(before, after); diff != "" {
		t.Errorf("a terminal message was modified (-before +after):\n%s", diff)
	}
}

func TestTransitionMessage_StampsAcceptedAndFinishedWhenThePatchLeavesThemOut(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	m := e.seed(t, c.ID, 1, domain.ChannelSMS, domain.StateSending)
	e.clock.Advance(time.Minute)
	if _, err := e.store.TransitionMessage(t.Context(), m.ID, domain.StateAccepted, domain.ActorWorker, domain.MessagePatch{}); err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(time.Minute)
	if _, err := e.store.TransitionMessage(t.Context(), m.ID, domain.StateDelivered, domain.ActorCallback, domain.MessagePatch{}); err != nil {
		t.Fatal(err)
	}

	got, _ := e.store.GetMessage(t.Context(), m.ID)

	if got.AcceptedAt == nil || !got.AcceptedAt.Equal(epoch.Add(time.Minute)) {
		t.Errorf("AcceptedAt = %v, want %v", got.AcceptedAt, epoch.Add(time.Minute))
	}
	if got.FinishedAt == nil || !got.FinishedAt.Equal(epoch.Add(2*time.Minute)) {
		t.Errorf("FinishedAt = %v, want %v", got.FinishedAt, epoch.Add(2*time.Minute))
	}
}

func TestTransitionMessage_UnknownMessageIsErrNotFound(t *testing.T) {
	e := newEnv(t)

	changed, err := e.store.TransitionMessage(t.Context(), uuid.New(), domain.StateSending, domain.ActorWorker, domain.MessagePatch{})

	if !errors.Is(err, store.ErrNotFound) || changed {
		t.Fatalf("changed = %v, err = %v; want false and ErrNotFound", changed, err)
	}
}

// A callback and the worker's own bookkeeping can race. Whatever order the
// database sees them in, the message must end delivered and the callback must
// never be the one refused.
func TestTransitionMessage_CallbackRacingTheWorkerAlwaysWins(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)

	for i := range 30 {
		m := e.seed(t, c.ID, i, domain.ChannelSMS, domain.StateSending)
		var wg sync.WaitGroup
		start := make(chan struct{})
		var cbChanged bool
		var cbErr, workerErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			cbChanged, cbErr = e.store.TransitionMessage(t.Context(), m.ID, domain.StateDelivered, domain.ActorCallback, domain.MessagePatch{})
		}()
		go func() {
			defer wg.Done()
			<-start
			_, workerErr = e.store.TransitionMessage(t.Context(), m.ID, domain.StateAccepted, domain.ActorWorker, domain.MessagePatch{ProviderMessageID: ptr("p")})
		}()
		close(start)
		wg.Wait()

		if cbErr != nil || workerErr != nil {
			t.Fatalf("round %d: errors %v / %v", i, cbErr, workerErr)
		}
		got, _ := e.store.GetMessage(t.Context(), m.ID)
		if got.State != domain.StateDelivered || !cbChanged {
			t.Fatalf("round %d: state = %s, callback changed = %v; want delivered and true", i, got.State, cbChanged)
		}
	}
}

func TestCountsByState_PerChannelAndStateOnAMixedDataset(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	other := e.createDraft(t, 2)
	n := 0
	add := func(campaignID uuid.UUID, ch domain.Channel, state domain.MessageState, count int) {
		for range count {
			n++
			e.seed(t, campaignID, n, ch, state)
		}
	}
	add(c.ID, domain.ChannelSMS, domain.StateQueued, 3)
	add(c.ID, domain.ChannelSMS, domain.StateDelivered, 5)
	add(c.ID, domain.ChannelSMS, domain.StateFailed, 1)
	add(c.ID, domain.ChannelEmail, domain.StateAccepted, 2)
	add(c.ID, domain.ChannelEmail, domain.StateUndelivered, 4)
	add(c.ID, domain.ChannelEmail, domain.StateSkipped, 1)
	add(other.ID, domain.ChannelSMS, domain.StateQueued, 7) // must not leak into c's counts

	got, err := e.store.CountsByState(t.Context(), c.ID)
	if err != nil {
		t.Fatalf("CountsByState: %v", err)
	}

	want := domain.NewCounts()
	want[domain.ChannelSMS][domain.StateQueued] = 3
	want[domain.ChannelSMS][domain.StateDelivered] = 5
	want[domain.ChannelSMS][domain.StateFailed] = 1
	want[domain.ChannelEmail][domain.StateAccepted] = 2
	want[domain.ChannelEmail][domain.StateUndelivered] = 4
	want[domain.ChannelEmail][domain.StateSkipped] = 1
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("counts (-want +got):\n%s", diff)
	}
}

func TestCountsByState_CampaignWithNoMessagesIsAllZeros(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)

	got, err := e.store.CountsByState(t.Context(), c.ID)

	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(domain.NewCounts(), got); diff != "" {
		t.Errorf("counts (-want +got):\n%s", diff)
	}
}

func TestTransitionMessage_UnknownActorIsAnErrorNotAQuietRefusal(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	m := e.seed(t, c.ID, 1, domain.ChannelSMS, domain.StateQueued)

	// A zero-value Actor is a forgotten argument; refusing it quietly would
	// look exactly like "the message already moved on".
	changed, err := e.store.TransitionMessage(t.Context(), m.ID, domain.StateSending, domain.Actor(0), domain.MessagePatch{})

	if err == nil || changed {
		t.Fatalf("changed = %v, err = %v; want false and an error", changed, err)
	}
}
