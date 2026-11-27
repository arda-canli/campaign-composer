package provider_test

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/provider"
)

// msg is one accepted message in a stats scenario.
type msg struct {
	id, key, to, campaign string
	channel               contract.Channel
	ackLost               bool
	// at is when the provider accepted it; zero keeps sampleRecord's moment,
	// so messages that do not say share one.
	at time.Time
}

func insertMsg(t *testing.T, store *provider.PostgresStore, m msg) {
	t.Helper()
	rec := sampleRecord(m.id, m.key)
	rec.Recipient, rec.CampaignRef, rec.AckLost = m.to, m.campaign, m.ackLost
	if !m.at.IsZero() {
		rec.AcceptedAt = m.at
	}
	if m.channel != "" {
		rec.Channel = m.channel
	}
	if _, created, err := store.Insert(t.Context(), rec); err != nil || !created {
		t.Fatalf("insert %s: created=%v err=%v", m.id, created, err)
	}
}

func TestStoreInsertKeepsAckLostAndAReplayDoesNotChangeIt(t *testing.T) {
	store, _ := newStore(t)
	rec := sampleRecord("sms_a", "k")
	rec.AckLost = true

	stored, created, err := store.Insert(t.Context(), rec)
	if err != nil || !created || !stored.AckLost {
		t.Fatalf("Insert = %+v, created=%v, err=%v; want AckLost kept", stored, created, err)
	}
	got, err := store.Get(t.Context(), "sms_a")
	if err != nil || !got.AckLost {
		t.Errorf("Get = %+v, %v; want AckLost true", got, err)
	}

	// The retry arrives with a record that was not marked: the stored row
	// wins, so the flag keeps describing the first acceptance.
	again := sampleRecord("sms_b", "k")
	stored, created, err = store.Insert(t.Context(), again)
	if err != nil || created || !stored.AckLost || stored.ID != "sms_a" {
		t.Errorf("repeated Insert = %+v, created=%v, err=%v; want the original, marked row", stored, created, err)
	}
}

func TestStoreHasKeyIsPerChannel(t *testing.T) {
	store, _ := newStore(t)
	ctx := t.Context()
	if ok, err := store.HasKey(ctx, contract.ChannelSMS, "k"); err != nil || ok {
		t.Fatalf("HasKey on an empty store = %v, %v; want false", ok, err)
	}

	insertMsg(t, store, msg{id: "sms_a", key: "k", to: "+905551230002", campaign: "c1"})

	if ok, err := store.HasKey(ctx, contract.ChannelSMS, "k"); err != nil || !ok {
		t.Errorf("HasKey(sms, k) = %v, %v; want true", ok, err)
	}
	if ok, err := store.HasKey(ctx, contract.ChannelEmail, "k"); err != nil || ok {
		t.Errorf("HasKey(email, k) = %v, %v; want false: keys are scoped per channel", ok, err)
	}
	if ok, err := store.HasKey(ctx, contract.ChannelSMS, "other"); err != nil || ok {
		t.Errorf("HasKey(sms, other) = %v, %v; want false", ok, err)
	}
}

func TestStoreRecordReplayCountsEveryReplay(t *testing.T) {
	store, pool := newStore(t)
	insertMsg(t, store, msg{id: "sms_a", key: "k", to: "+905551230002", campaign: "c1"})

	for range 3 {
		if err := store.RecordReplay(t.Context(), "sms_a"); err != nil {
			t.Fatal(err)
		}
	}

	var n int
	if err := pool.QueryRow(t.Context(), "SELECT replay_count FROM provider_messages WHERE id = 'sms_a'").Scan(&n); err != nil || n != 3 {
		t.Errorf("replay_count = %d (err %v), want 3", n, err)
	}
	if err := store.RecordReplay(t.Context(), "sms_missing"); !errors.Is(err, provider.ErrNotFound) {
		t.Errorf("RecordReplay of an unknown id = %v, want ErrNotFound", err)
	}
}

func TestStoreStatsOfAnEmptyStoreAreZero(t *testing.T) {
	store, _ := newStore(t)
	for _, campaign := range []string{"", "c1"} {
		got, err := store.Stats(t.Context(), contract.ChannelSMS, campaign)
		if err != nil || got != (provider.StoreStats{}) {
			t.Errorf("Stats(%q) = %+v, %v; want zeros", campaign, got, err)
		}
	}
}

// Two different keys accepted for one (recipient, campaign) is the duplicate
// S2 forbids; the same key twice is one message and no duplicate.
func TestStoreStatsDetectDuplicatesAtTheRecipient(t *testing.T) {
	store, _ := newStore(t)
	insertMsg(t, store, msg{id: "sms_1", key: "c1:cust-1:sms", to: "+905551230002", campaign: "c1"})
	insertMsg(t, store, msg{id: "sms_2", key: "c1:cust-2:sms", to: "+905551230003", campaign: "c1"})

	got, err := store.Stats(t.Context(), contract.ChannelSMS, "c1")
	if err != nil {
		t.Fatal(err)
	}
	if want := (provider.StoreStats{Messages: 2, MaxPerRecipient: 1, MaxInAnySecond: 2}); got != want {
		t.Fatalf("two recipients, one message each: %+v, want %+v", got, want)
	}

	// The same key a second time creates no row, so nothing changes.
	if _, created, err := store.Insert(t.Context(), func() provider.Record {
		r := sampleRecord("sms_1b", "c1:cust-1:sms")
		r.Recipient, r.CampaignRef = "+905551230002", "c1"
		return r
	}()); err != nil || created {
		t.Fatalf("repeated key: created=%v err=%v", created, err)
	}
	if got, _ := store.Stats(t.Context(), contract.ChannelSMS, "c1"); got.DuplicateRecipients != 0 || got.MaxPerRecipient != 1 {
		t.Errorf("after the same key twice: %+v, want no duplicates", got)
	}

	// A different key for the same person and campaign: a real duplicate.
	insertMsg(t, store, msg{id: "sms_3", key: "c1:cust-1:sms:again", to: "+905551230002", campaign: "c1"})
	got, err = store.Stats(t.Context(), contract.ChannelSMS, "c1")
	if err != nil {
		t.Fatal(err)
	}
	if want := (provider.StoreStats{Messages: 3, DuplicateRecipients: 1, MaxPerRecipient: 2, MaxInAnySecond: 3}); got != want {
		t.Errorf("after a second key for one recipient: %+v, want %+v", got, want)
	}
}

func TestStoreStatsScopeByCampaignAndChannel(t *testing.T) {
	store, _ := newStore(t)
	// c1: recipient A twice (a duplicate), B once.
	insertMsg(t, store, msg{id: "sms_1", key: "k1", to: "+905551230002", campaign: "c1"})
	insertMsg(t, store, msg{id: "sms_2", key: "k2", to: "+905551230002", campaign: "c1"})
	insertMsg(t, store, msg{id: "sms_3", key: "k3", to: "+905551230003", campaign: "c1"})
	// c2: recipient A once. The same person in another campaign is not a duplicate.
	insertMsg(t, store, msg{id: "sms_4", key: "k4", to: "+905551230002", campaign: "c2"})
	// An untagged message counts as accepted but cannot be a duplicate.
	insertMsg(t, store, msg{id: "sms_5", key: "k5", to: "+905551230002"})
	insertMsg(t, store, msg{id: "sms_6", key: "k6", to: "+905551230002"})
	// The other channel: an email to the same campaign is not an SMS duplicate.
	insertMsg(t, store, msg{id: "email_1", key: "k1", to: "+905551230002", campaign: "c1", channel: contract.ChannelEmail})

	tests := []struct {
		name     string
		channel  contract.Channel
		campaign string
		want     provider.StoreStats
	}{
		{"sms c1", contract.ChannelSMS, "c1", provider.StoreStats{Messages: 3, DuplicateRecipients: 1, MaxPerRecipient: 2, MaxInAnySecond: 3}},
		{"sms c2", contract.ChannelSMS, "c2", provider.StoreStats{Messages: 1, MaxPerRecipient: 1, MaxInAnySecond: 1}},
		{"sms, all campaigns", contract.ChannelSMS, "", provider.StoreStats{Messages: 6, DuplicateRecipients: 1, MaxPerRecipient: 2, MaxInAnySecond: 6}},
		{"email c1", contract.ChannelEmail, "c1", provider.StoreStats{Messages: 1, MaxPerRecipient: 1, MaxInAnySecond: 1}},
		{"sms, unknown campaign", contract.ChannelSMS, "nope", provider.StoreStats{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := store.Stats(t.Context(), tc.channel, tc.campaign)
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("Stats (-want +got):\n%s", diff)
			}
		})
	}
}

func TestStoreStatsCountReplaysAndRecoveredAckLosses(t *testing.T) {
	store, _ := newStore(t)
	ctx := t.Context()
	insertMsg(t, store, msg{id: "sms_1", key: "k1", to: "+905551230002", campaign: "c1", ackLost: true}) // lost, then retried twice
	insertMsg(t, store, msg{id: "sms_2", key: "k2", to: "+905551230003", campaign: "c1", ackLost: true}) // lost, never retried yet
	insertMsg(t, store, msg{id: "sms_3", key: "k3", to: "+905551230004", campaign: "c1"})                // replayed once for another reason
	insertMsg(t, store, msg{id: "sms_4", key: "k4", to: "+905551230005", campaign: "c1"})                // never replayed
	for _, id := range []string{"sms_1", "sms_1", "sms_3"} {
		if err := store.RecordReplay(ctx, id); err != nil {
			t.Fatal(err)
		}
	}

	got, err := store.Stats(ctx, contract.ChannelSMS, "c1")
	if err != nil {
		t.Fatal(err)
	}
	want := provider.StoreStats{Messages: 4, Replays: 3, AckLost: 2, AckLostRecovered: 1, MaxPerRecipient: 1, MaxInAnySecond: 4}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Stats (-want +got):\n%s", diff)
	}
}

// slidingFrom inserts n messages of campaign c, accepted from start on, one
// microsecond apart, each to its own recipient.
func slidingFrom(t *testing.T, store *provider.PostgresStore, campaign, prefix string, start time.Time, n int) {
	t.Helper()
	for i := range n {
		id := prefix + strconv.Itoa(i)
		insertMsg(t, store, msg{
			id: "sms_" + id, key: campaign + ":" + id, to: "+90555" + id, campaign: campaign,
			at: start.Add(time.Duration(i) * time.Microsecond),
		})
	}
}

// S1 as the provider saw it: the busiest second is the busiest window of one
// second wherever it starts, not the busiest calendar second. A sender that
// puts 60 messages at the end of one second and 40 at the start of the next
// sent 100 within about a second; calendar buckets would call it 60.
func TestStoreStatsMaxInAnySecondIsASlidingWindowNotCalendarSeconds(t *testing.T) {
	store, _ := newStore(t)
	t0 := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	slidingFrom(t, store, "c1", "a", t0.Add(500*time.Millisecond), 60)  // second 0: 60
	slidingFrom(t, store, "c1", "b", t0.Add(1300*time.Millisecond), 40) // second 1: 40

	got, err := store.Stats(t.Context(), contract.ChannelSMS, "c1")
	if err != nil {
		t.Fatal(err)
	}

	if got.Messages != 100 || got.MaxInAnySecond != 100 {
		t.Errorf("Messages = %d, MaxInAnySecond = %d, want 100 and 100 (the calendar seconds hold 60 and 40)", got.Messages, got.MaxInAnySecond)
	}
}

// A window is one second wide and half open: a message exactly one second
// after another is not in the same window; one microsecond sooner is.
func TestStoreStatsMaxInAnySecondTheWindowEndsExactlyOneSecondLater(t *testing.T) {
	t0 := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name  string
		gap   time.Duration
		wants int64
	}{
		{"exactly 1.000000 s apart", time.Second, 1},
		{"0.999999 s apart", time.Second - time.Microsecond, 2},
		{"the same microsecond", 0, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, _ := newStore(t)
			insertMsg(t, store, msg{id: "sms_1", key: "k1", to: "+905551230002", campaign: "c1", at: t0})
			insertMsg(t, store, msg{id: "sms_2", key: "k2", to: "+905551230003", campaign: "c1", at: t0.Add(tc.gap)})

			got, err := store.Stats(t.Context(), contract.ChannelSMS, "c1")
			if err != nil {
				t.Fatal(err)
			}

			if got.MaxInAnySecond != tc.wants {
				t.Errorf("MaxInAnySecond = %d, want %d", got.MaxInAnySecond, tc.wants)
			}
		})
	}
}

// The window counts the campaign's own messages on the channel asked about:
// another campaign's or the other channel's burst in the same second is not
// this campaign's rate.
func TestStoreStatsMaxInAnySecondIsScopedByCampaignAndChannel(t *testing.T) {
	store, _ := newStore(t)
	t0 := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	slidingFrom(t, store, "c1", "a", t0, 5)
	slidingFrom(t, store, "c2", "b", t0, 7)
	for i := range 3 {
		id := "mail_" + strconv.Itoa(i)
		insertMsg(t, store, msg{id: id, key: "c1:" + id, to: id + "@example.com", campaign: "c1", channel: contract.ChannelEmail, at: t0.Add(time.Duration(i) * time.Microsecond)})
	}

	for _, tc := range []struct {
		channel  contract.Channel
		campaign string
		want     int64
	}{
		{contract.ChannelSMS, "c1", 5},
		{contract.ChannelSMS, "c2", 7},
		{contract.ChannelSMS, "", 12}, // the whole channel
		{contract.ChannelEmail, "c1", 3},
		{contract.ChannelSMS, "nope", 0},
	} {
		got, err := store.Stats(t.Context(), tc.channel, tc.campaign)
		if err != nil {
			t.Fatal(err)
		}
		if got.MaxInAnySecond != tc.want {
			t.Errorf("Stats(%s, %q).MaxInAnySecond = %d, want %d", tc.channel, tc.campaign, got.MaxInAnySecond, tc.want)
		}
	}
}
