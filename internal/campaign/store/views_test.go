package store_test

import (
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

func TestTotalsForCampaigns_CountsPerCampaignChannelAndStateWithZerosFilled(t *testing.T) {
	e := newEnv(t)
	a, b, empty, other := e.createDraft(t, 1), e.createDraft(t, 2), e.createDraft(t, 3), e.createDraft(t, 4)
	e.seed(t, a.ID, 1, domain.ChannelSMS, domain.StateDelivered)
	e.seed(t, a.ID, 2, domain.ChannelSMS, domain.StateDelivered)
	e.seed(t, a.ID, 3, domain.ChannelSMS, domain.StateFailed)
	e.seed(t, a.ID, 4, domain.ChannelEmail, domain.StateQueued)
	e.seed(t, b.ID, 1, domain.ChannelEmail, domain.StateAccepted)
	e.seed(t, other.ID, 1, domain.ChannelSMS, domain.StateDelivered)

	got, err := e.store.TotalsForCampaigns(t.Context(), []uuid.UUID{a.ID, b.ID, empty.ID})
	if err != nil {
		t.Fatalf("TotalsForCampaigns: %v", err)
	}

	wantA, wantB := domain.NewCounts(), domain.NewCounts()
	wantA[domain.ChannelSMS][domain.StateDelivered] = 2
	wantA[domain.ChannelSMS][domain.StateFailed] = 1
	wantA[domain.ChannelEmail][domain.StateQueued] = 1
	wantB[domain.ChannelEmail][domain.StateAccepted] = 1
	want := map[uuid.UUID]domain.Counts{a.ID: wantA, b.ID: wantB, empty.ID: domain.NewCounts()}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("totals mismatch (-want +got):\n%s", diff)
	}
}

func TestTotalsForCampaigns_NoIdsIsAnEmptyAnswer(t *testing.T) {
	e := newEnv(t)

	got, err := e.store.TotalsForCampaigns(t.Context(), nil)

	if err != nil || len(got) != 0 {
		t.Errorf("TotalsForCampaigns(nil) = %v, %v; want an empty map and no error", got, err)
	}
}

// seedMany inserts per messages on ch, all in state, for the customers
// numbered from first.
func (e env) seedMany(t *testing.T, campaignID uuid.UUID, first, per int, ch domain.Channel, state domain.MessageState) []domain.Message {
	t.Helper()
	msgs := make([]domain.Message, per)
	for i := range msgs {
		msgs[i] = message(campaignID, first+i, ch)
		msgs[i].State = state
		if state.Terminal() {
			msgs[i].FinishedAt = ptr(epoch)
		}
	}
	e.insert(t, msgs...)
	return msgs
}

func ids(msgs []domain.Message) []uuid.UUID {
	out := make([]uuid.UUID, len(msgs))
	for i, m := range msgs {
		out[i] = m.ID
	}
	return out
}

// descending sorts ids the way a keyset list over them returns them.
func descending(in []uuid.UUID) []uuid.UUID {
	out := slices.Clone(in)
	slices.SortFunc(out, func(a, b uuid.UUID) int { return -slices.Compare(a[:], b[:]) })
	return out
}

func TestListMessages_FiltersByChannelAndStateAndNeverReturnsAnotherCampaign(t *testing.T) {
	e := newEnv(t)
	c, other := e.createDraft(t, 1), e.createDraft(t, 2)
	smsDelivered := e.seedMany(t, c.ID, 0, 3, domain.ChannelSMS, domain.StateDelivered)
	smsFailed := e.seedMany(t, c.ID, 10, 2, domain.ChannelSMS, domain.StateFailed)
	emailDelivered := e.seedMany(t, c.ID, 20, 2, domain.ChannelEmail, domain.StateDelivered)
	e.seedMany(t, other.ID, 0, 4, domain.ChannelSMS, domain.StateDelivered)

	tests := []struct {
		name    string
		channel domain.Channel
		state   domain.MessageState
		want    []domain.Message
	}{
		{"no filter", "", "", slices.Concat(smsDelivered, smsFailed, emailDelivered)},
		{"channel only", domain.ChannelSMS, "", slices.Concat(smsDelivered, smsFailed)},
		{"state only", "", domain.StateDelivered, slices.Concat(smsDelivered, emailDelivered)},
		{"channel and state", domain.ChannelSMS, domain.StateFailed, smsFailed},
		{"a combination nothing has", domain.ChannelEmail, domain.StateFailed, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := e.store.ListMessages(t.Context(), c.ID, tt.channel, tt.state, 100, nil)
			if err != nil {
				t.Fatalf("ListMessages: %v", err)
			}
			var gotIDs []uuid.UUID
			for _, m := range got {
				gotIDs = append(gotIDs, m.ID)
			}
			if diff := cmp.Diff(descending(ids(tt.want)), gotIDs, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("ids mismatch, want newest id first (-want +got):\n%s", diff)
			}
		})
	}
}

func TestListMessages_ReturnsTheWholeMessage(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	m := e.seed(t, c.ID, 1, domain.ChannelEmail, domain.StateQueued)

	got, err := e.store.ListMessages(t.Context(), c.ID, "", "", 10, nil)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}

	want, err := e.store.GetMessage(t.Context(), m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]domain.Message{want}, got); diff != "" {
		t.Errorf("listed message differs from GetMessage (-want +got):\n%s", diff)
	}
}

func TestListMessages_KeysetPagingWalksEveryMessageOnceInIDOrder(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	all := ids(e.seedMany(t, c.ID, 0, 25, domain.ChannelSMS, domain.StateQueued))

	var walked []uuid.UUID
	var before *uuid.UUID
	for pages := 0; pages < 10; pages++ {
		page, err := e.store.ListMessages(t.Context(), c.ID, "", "", 10, before)
		if err != nil {
			t.Fatalf("ListMessages: %v", err)
		}
		if len(page) == 0 {
			break
		}
		if len(page) > 10 {
			t.Fatalf("a page of %d messages, want at most 10", len(page))
		}
		walked = append(walked, ids(page)...)
		before = &page[len(page)-1].ID
	}

	if diff := cmp.Diff(descending(all), walked); diff != "" {
		t.Errorf("paging walked the wrong ids (-want +got):\n%s", diff)
	}
}

func TestListMessages_LimitIsClampedNotRejected(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	e.seedMany(t, c.ID, 0, store.DefaultListLimit+5, domain.ChannelSMS, domain.StateQueued)

	def, err := e.store.ListMessages(t.Context(), c.ID, "", "", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(def) != store.DefaultListLimit {
		t.Errorf("limit 0 returned %d messages, want the default %d", len(def), store.DefaultListLimit)
	}
	huge, err := e.store.ListMessages(t.Context(), c.ID, "", "", store.MaxMessageListLimit*10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(huge) != store.DefaultListLimit+5 {
		t.Errorf("an oversized limit returned %d messages, want all %d (they fit under the cap)", len(huge), store.DefaultListLimit+5)
	}
}

func TestDeliveryEventsFor_OldestFirstAndOnlyThisMessages(t *testing.T) {
	e := newEnv(t)
	c := e.sending(t, 1)
	m := e.seed(t, c.ID, 1, domain.ChannelSMS, domain.StateAccepted)
	other := e.seed(t, c.ID, 2, domain.ChannelSMS, domain.StateAccepted)

	// The delivered report arrives first and wins; the undelivered one reports
	// an earlier moment but is received later, so it is stale. Oldest first is
	// by when it happened, not by when it was received.
	delivered := eventFor(m, domain.StateDelivered)
	delivered.OccurredAt = epoch.Add(30 * time.Second)
	e.clock.Set(epoch.Add(time.Minute))
	e.apply(t, delivered)
	undelivered := eventFor(m, domain.StateUndelivered)
	undelivered.OccurredAt = epoch.Add(10 * time.Second)
	undelivered.ErrorCode = "30003"
	e.clock.Set(epoch.Add(2 * time.Minute))
	e.apply(t, undelivered)
	e.apply(t, eventFor(other, domain.StateDelivered))

	got, err := e.store.DeliveryEventsFor(t.Context(), m.ID)
	if err != nil {
		t.Fatalf("DeliveryEventsFor: %v", err)
	}

	want := []store.DeliveryEventRecord{
		{EventID: undelivered.EventID, Status: domain.StateUndelivered, Outcome: "stale", OccurredAt: epoch.Add(10 * time.Second), ReceivedAt: epoch.Add(2 * time.Minute)},
		{EventID: delivered.EventID, Status: domain.StateDelivered, Outcome: "applied", OccurredAt: epoch.Add(30 * time.Second), ReceivedAt: epoch.Add(time.Minute)},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("events mismatch (-want +got):\n%s", diff)
	}
}

func TestDeliveryEventsFor_NoEventsIsAnEmptyListNotAnError(t *testing.T) {
	e := newEnv(t)

	got, err := e.store.DeliveryEventsFor(t.Context(), uuid.New())

	if err != nil || len(got) != 0 {
		t.Errorf("DeliveryEventsFor(unknown) = %v, %v; want no events and no error", got, err)
	}
}
