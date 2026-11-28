package store_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
)

// row is one message of a stats scenario, written the way the system leaves it
// rather than through the state machine: the stats read what is stored, so the
// scenarios say exactly what is stored.
type row struct {
	channel  domain.Channel
	state    domain.MessageState
	attempts int
	code     string
	language string
	queued   time.Time
	accepted *time.Time
	finished *time.Time
	// customer is the person the message is for; zero means a new one.
	customer uuid.UUID
}

// ms is a moment the given milliseconds after the fake clock's start, which is
// a whole second and, being 12:00:00, aligned to every bucket width.
func ms(n int) *time.Time {
	t := epoch.Add(time.Duration(n) * time.Millisecond)
	return &t
}

// insertRows stores rows for campaign c, one customer each, and returns their
// ids in order.
func (e env) insertRows(t *testing.T, c domain.Campaign, rows ...row) []uuid.UUID {
	t.Helper()
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		customer := r.customer
		if customer == uuid.Nil {
			customer = uuid.New()
		}
		// ids do not matter to the stats; a second batch must not collide with the first
		queued := r.queued
		if queued.IsZero() {
			queued = epoch
		}
		ids[i] = domain.MessageID(c.ID, customer, r.channel)
		_, err := e.pool.Exec(t.Context(), `
			INSERT INTO messages (id, campaign_id, customer_id, channel, address, vars, state, attempts, error_code,
				queued_at, accepted_at, finished_at, updated_at, language)
			VALUES ($1, $2, $3, $4, '+905550000000', '{}', $5, $6, NULLIF($7, ''), $8, $9, $10, $8, NULLIF($11, ''))`,
			ids[i], c.ID, customer, string(r.channel), string(r.state), r.attempts, r.code,
			queued, r.accepted, r.finished, r.language)
		if err != nil {
			t.Fatalf("insert row %d: %v", i, err)
		}
	}
	return ids
}

// craftedCampaign is a campaign whose every number is known by hand. SMS holds
// every state, attempts of 1 to 3, five error codes and timestamps chosen so
// that the percentiles are easy to compute:
//
//	queue to accept, 14 messages: 100, 200, ... 1000 ms, then 2000, 2100, 2200 and 5000
//	accept to delivered, 10 messages: 50, 150, ... 950 ms
func craftedCampaign(t *testing.T, e env) domain.Campaign {
	t.Helper()
	c := e.createDraft(t, 1)
	var rows []row
	for i := range 10 {
		attempts := 1
		switch {
		case i == 9:
			attempts = 3
		case i >= 6:
			attempts = 2
		}
		accepted := ms(100 * (i + 1))
		finished := accepted.Add(time.Duration(100*i+50) * time.Millisecond)
		rows = append(rows, row{channel: domain.ChannelSMS, state: domain.StateDelivered, attempts: attempts, accepted: accepted, finished: &finished})
	}
	for i, code := range []string{"30003", "30003", "30005"} {
		accepted := ms(2000 + 100*i)
		finished := accepted.Add(300 * time.Millisecond)
		rows = append(rows, row{channel: domain.ChannelSMS, state: domain.StateUndelivered, attempts: 1, code: code, accepted: accepted, finished: &finished})
	}
	rows = append(rows,
		row{channel: domain.ChannelSMS, state: domain.StateFailed, attempts: 3, code: "too_many_tries", finished: ms(1000)},
		row{channel: domain.ChannelSMS, state: domain.StateFailed, attempts: 1, code: "invalid_recipient", finished: ms(1000)},
		row{channel: domain.ChannelSMS, state: domain.StateSkipped, code: "consent_revoked", finished: ms(1000)},
		row{channel: domain.ChannelSMS, state: domain.StateSkipped, code: "consent_revoked", finished: ms(1000)},
		row{channel: domain.ChannelSMS, state: domain.StateSkipped, code: "consent_revoked", finished: ms(1000)},
		row{channel: domain.ChannelSMS, state: domain.StateAccepted, attempts: 1, accepted: ms(5000)},
		row{channel: domain.ChannelSMS, state: domain.StateSending, attempts: 1},
		row{channel: domain.ChannelSMS, state: domain.StateQueued},

		// Email: three accepted at 200, 400 and 600 ms, two of them delivered.
		row{channel: domain.ChannelEmail, state: domain.StateDelivered, attempts: 1, accepted: ms(200), finished: ms(300)},
		row{channel: domain.ChannelEmail, state: domain.StateDelivered, attempts: 1, accepted: ms(400), finished: ms(700)},
		row{channel: domain.ChannelEmail, state: domain.StateUndelivered, attempts: 1, code: "bounced", accepted: ms(600), finished: ms(650)},
		row{channel: domain.ChannelEmail, state: domain.StateSkipped, code: "consent_revoked", finished: ms(1000)},
	)
	e.insertRows(t, c, rows...)
	return c
}

func i64(n int64) *int64 { return &n }

// Row 3: a crafted campaign gives exact reasons, attempts, retries, percentiles
// (computed by hand above) and a series with its gaps filled.
func TestCampaignStats_ACraftedCampaignGivesExactNumbers(t *testing.T) {
	e := newEnv(t)
	c := craftedCampaign(t, e)

	got, err := e.store.CampaignStats(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}

	want := store.CampaignStats{People: store.People{Targeted: 25, Sent: 17, Delivered: 12}, Channels: map[domain.Channel]*store.ChannelStats{
		domain.ChannelSMS: {
			Total: 21,
			States: map[domain.MessageState]int{
				domain.StateQueued: 1, domain.StateSending: 1, domain.StateAccepted: 1, domain.StateDelivered: 10,
				domain.StateUndelivered: 3, domain.StateFailed: 2, domain.StateSkipped: 3,
			},
			// Count descending, then code.
			Reasons: []store.Reason{
				{State: domain.StateSkipped, Code: "consent_revoked", Count: 3},
				{State: domain.StateUndelivered, Code: "30003", Count: 2},
				{State: domain.StateUndelivered, Code: "30005", Count: 1},
				{State: domain.StateFailed, Code: "invalid_recipient", Count: 1},
				{State: domain.StateFailed, Code: "too_many_tries", Count: 1},
			},
			// Skipped and queued messages have used no attempt and are not here.
			Attempts: []store.AttemptCount{{Attempts: 1, Count: 12}, {Attempts: 2, Count: 3}, {Attempts: 3, Count: 2}},
			Retries:  3*1 + 2*2,
			// 14 values: p50 is halfway between the 7th and 8th (700, 800), p95
			// is 35% of the way from the 13th (2200) to the 14th (5000).
			QueueToAccept:     store.Latency{N: 14, P50: i64(750), P95: i64(3180), Max: i64(5000)},
			AcceptToDelivered: store.Latency{N: 10, P50: i64(500), P95: i64(905), Max: i64(950)},
			Rate: store.Rate{
				BucketSeconds: 1, PeakPerSecond: 9,
				Series: []store.RatePoint{
					{T: *ms(0), N: 9}, {T: *ms(1000), N: 1}, {T: *ms(2000), N: 3},
					{T: *ms(3000), N: 0}, {T: *ms(4000), N: 0}, {T: *ms(5000), N: 1},
				},
			},
			// Everything was queued at the start; the acceptances run from 100 ms
			// to 5 s; the last report (the third undelivered) is at 2500 ms.
			Timing: store.Timing{FirstQueued: ms(0), FirstAccepted: ms(100), LastAccepted: ms(5000), LastFinished: ms(2500)},
		},
		domain.ChannelEmail: {
			Total: 4,
			States: map[domain.MessageState]int{
				domain.StateQueued: 0, domain.StateSending: 0, domain.StateAccepted: 0, domain.StateDelivered: 2,
				domain.StateUndelivered: 1, domain.StateFailed: 0, domain.StateSkipped: 1,
			},
			Reasons: []store.Reason{
				{State: domain.StateUndelivered, Code: "bounced", Count: 1},
				{State: domain.StateSkipped, Code: "consent_revoked", Count: 1},
			},
			Attempts:          []store.AttemptCount{{Attempts: 1, Count: 3}},
			Retries:           0,
			QueueToAccept:     store.Latency{N: 3, P50: i64(400), P95: i64(580), Max: i64(600)},
			AcceptToDelivered: store.Latency{N: 2, P50: i64(200), P95: i64(290), Max: i64(300)},
			Rate:              store.Rate{BucketSeconds: 1, PeakPerSecond: 3, Series: []store.RatePoint{{T: *ms(0), N: 3}}},
			Timing:            store.Timing{FirstQueued: ms(0), FirstAccepted: ms(200), LastAccepted: ms(600), LastFinished: ms(1000)},
		},
	}}
	// The language split has a test of its own (stats_language_test.go); every
	// row here has no language.
	if diff := cmp.Diff(want, got, cmpopts.IgnoreFields(store.ChannelStats{}, "Languages")); diff != "" {
		t.Errorf("CampaignStats (-want +got):\n%s", diff)
	}
}

func TestCampaignStats_ACampaignWithNoMessagesHasNoChannels(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)

	got, err := e.store.CampaignStats(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}

	if len(got.Channels) != 0 {
		t.Errorf("Channels = %v, want none for a draft", got.Channels)
	}
}

// One channel with messages and the other with none: the quiet channel is
// absent, not an empty one.
func TestCampaignStats_ACampaignWithOneChannelHasOnlyThatChannel(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	e.insertRows(t, c, row{channel: domain.ChannelEmail, state: domain.StateQueued})

	got, err := e.store.CampaignStats(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}

	if _, ok := got.Channels[domain.ChannelSMS]; ok || got.Channels[domain.ChannelEmail] == nil {
		t.Errorf("Channels = %v, want email only", got.Channels)
	}
}

// Nothing accepted yet: the latencies have no values, the rate has no points,
// and none of them is made up.
func TestCampaignStats_NothingAcceptedYetHasNoLatenciesAndNoSeries(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	e.insertRows(t, c,
		row{channel: domain.ChannelSMS, state: domain.StateQueued},
		row{channel: domain.ChannelSMS, state: domain.StateSkipped, code: "consent_revoked", finished: ms(10)},
	)

	got, err := e.store.CampaignStats(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}

	sms := got.Channels[domain.ChannelSMS]
	if sms == nil {
		t.Fatal("no sms stats")
	}
	if diff := cmp.Diff(store.Latency{}, sms.QueueToAccept); diff != "" {
		t.Errorf("QueueToAccept (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(store.Latency{}, sms.AcceptToDelivered); diff != "" {
		t.Errorf("AcceptToDelivered (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(store.Rate{BucketSeconds: 1}, sms.Rate); diff != "" {
		t.Errorf("Rate (-want +got):\n%s", diff)
	}
	if len(sms.Attempts) != 0 || sms.Retries != 0 {
		t.Errorf("attempts %v, retries %d; want none", sms.Attempts, sms.Retries)
	}
}

// Only the campaign asked about is counted.
func TestCampaignStats_OtherCampaignsAreNotCounted(t *testing.T) {
	e := newEnv(t)
	c := craftedCampaign(t, e)
	other := e.createDraft(t, 2)
	e.insertRows(t, other, row{channel: domain.ChannelSMS, state: domain.StateDelivered, attempts: 1, accepted: ms(10), finished: ms(20)})

	got, err := e.store.CampaignStats(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}

	sms, email := got.Channels[domain.ChannelSMS], got.Channels[domain.ChannelEmail]
	if sms == nil || email == nil || sms.Total != 21 || email.Total != 4 {
		t.Errorf("channels = %+v, want sms 21 and email 4", got.Channels)
	}
	if unknown, err := e.store.CampaignStats(t.Context(), uuid.New()); err != nil || len(unknown.Channels) != 0 {
		t.Errorf("an unknown campaign = %v, %v; want no channels and no error", unknown, err)
	}
}

// A delivery report that arrives before the clock of the provider agrees with
// ours would give a negative latency: it is read as no wait at all.
func TestCampaignStats_ANegativeLatencyFromClockSkewIsZero(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	early := epoch.Add(-3 * time.Second)
	e.insertRows(t, c, row{channel: domain.ChannelSMS, state: domain.StateDelivered, attempts: 1, accepted: &early, finished: ms(0)})

	got, err := e.store.CampaignStats(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}

	sms := got.Channels[domain.ChannelSMS]
	if sms == nil {
		t.Fatal("no sms stats")
	}
	if q := sms.QueueToAccept; q.N != 1 || q.Max == nil || *q.Max != 0 {
		t.Errorf("QueueToAccept = %+v, want one message at 0 ms", q)
	}
}

// acceptedAt accepts n messages on SMS at each offset in milliseconds (the key)
// and returns the channel's stats.
func (e env) acceptedAt(t *testing.T, offsetsMS map[int]int) store.ChannelStats {
	t.Helper()
	c := e.createDraft(t, 1)
	var rows []row
	for offset, n := range offsetsMS {
		for range n {
			rows = append(rows, row{channel: domain.ChannelSMS, state: domain.StateAccepted, attempts: 1, accepted: ms(offset)})
		}
	}
	e.insertRows(t, c, rows...)
	got, err := e.store.CampaignStats(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	sms := got.Channels[domain.ChannelSMS]
	if sms == nil {
		t.Fatal("no sms stats")
	}
	return *sms
}

// The series never has more than 900 points: a long run is shown in wider
// buckets, 1, 2, 5, 10, 30 and 60 seconds, and beyond that in whole minutes.
func TestCampaignStats_TheBucketWidensToKeepTheSeriesAtOrUnder900Points(t *testing.T) {
	tests := []struct {
		name   string
		spanMS int // from the first to the last acceptance
		width  int
		points int
	}{
		{"900 one-second points fit", 899_000, 1, 900},
		{"901 do not: 2 s", 900_000, 2, 451},
		{"a span that needs 5 s", 2_700_000, 5, 541},
		{"a span that needs 10 s", 5_000_000, 10, 501},
		{"a span that needs 30 s", 20_000_000, 30, 667},
		{"a span that needs 60 s", 50_000_000, 60, 834},
		// 100,000 s is 27 hours: past a minute, the width grows by whole minutes.
		{"past 60 s: two minutes", 100_000_000, 120, 834},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)

			got := e.acceptedAt(t, map[int]int{0: 1, tt.spanMS: 1})

			if got.Rate.BucketSeconds != tt.width || len(got.Rate.Series) != tt.points {
				t.Errorf("bucket_seconds = %d with %d points, want %d with %d", got.Rate.BucketSeconds, len(got.Rate.Series), tt.width, tt.points)
			}
			if len(got.Rate.Series) > 900 {
				t.Errorf("%d points, want at most 900", len(got.Rate.Series))
			}
			// Every message is in some bucket, however wide.
			total := 0
			for _, p := range got.Rate.Series {
				total += p.N
			}
			if total != 2 {
				t.Errorf("the series holds %d messages, want 2", total)
			}
			// Buckets are aligned to the epoch, so a bucket of w seconds starts
			// at a multiple of w and the series is evenly spaced.
			for i, p := range got.Rate.Series {
				if p.T.Unix()%int64(tt.width) != 0 || (i > 0 && p.T.Sub(got.Rate.Series[i-1].T) != time.Duration(tt.width)*time.Second) {
					t.Errorf("point %d starts at %s: not aligned or not evenly spaced for %d s buckets", i, p.T, tt.width)
					break
				}
			}
		})
	}
}

// The busiest second is measured in whole seconds whatever the buckets are: a
// 5-second bucket holds 110, and no single second held more than 70.
func TestCampaignStats_ThePeakIsPerSecondEvenWhenTheBucketsAreWider(t *testing.T) {
	e := newEnv(t)

	got := e.acceptedAt(t, map[int]int{
		0:         1,
		2_000_000: 70, // second 2000
		2_001_000: 40, // second 2001: 110 within 5 s, at most 70 in one
		2_700_000: 1,  // stretches the span so the bucket is 5 s
	})

	if got.Rate.BucketSeconds != 5 {
		t.Fatalf("bucket_seconds = %d, want 5", got.Rate.BucketSeconds)
	}
	if got.Rate.PeakPerSecond != 70 {
		t.Errorf("peak_per_second = %d, want 70 (the busiest calendar second, not the busiest bucket)", got.Rate.PeakPerSecond)
	}
	busiest := 0
	for _, p := range got.Rate.Series {
		busiest = max(busiest, p.N)
	}
	if busiest != 110 {
		t.Errorf("the busiest 5 s bucket = %d, want 110", busiest)
	}
}

// The stats are one consistent reading: the totals agree with the states even
// while the campaign is being written.
func TestCampaignStats_ThePerStateCountsSumToTheTotal(t *testing.T) {
	e := newEnv(t)
	c := craftedCampaign(t, e)

	got, err := e.store.CampaignStats(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}

	for ch, s := range got.Channels {
		sum := 0
		for _, n := range s.States {
			sum += n
		}
		if sum != s.Total || len(s.States) != len(domain.AllMessageStates()) {
			t.Errorf("%s: states sum to %d over %d states, total %d; want every state present and summing to the total", ch, sum, len(s.States), s.Total)
		}
	}
}

func TestCampaignStats_AFailedReadSaysWhichCampaign(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := e.store.CampaignStats(ctx, seqID(1))

	if err == nil {
		t.Fatal("a cancelled context gave no error")
	}
	if want := "campaign stats of " + seqID(1).String(); !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want it to contain %q", err, want)
	}
}

// afterFirstQuery runs hook once, when the first statement of the stats has
// finished: the moment a campaign being written to would change between two of
// the statements.
type afterFirstQuery struct {
	once sync.Once
	hook func()
}

func (a *afterFirstQuery) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	return ctx
}

func (a *afterFirstQuery) TraceQueryEnd(_ context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	if data.Err == nil && strings.Contains(data.CommandTag.String(), "SELECT") {
		a.once.Do(a.hook)
	}
}

// tracedStore is a store on its own pool, whose statements the tracer sees.
func tracedStore(t *testing.T, e env, tracer pgx.QueryTracer) *store.Store {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(e.url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Tracer = tracer
	traced, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(traced.Close)
	return store.New(traced, clock.NewFake(epoch))
}

// The numbers describe one instant: a message that arrives after the stats
// have started is in none of them, not in the latencies and the series while
// missing from the totals.
func TestCampaignStats_AMessageThatArrivesMidwayIsInNoneOfTheNumbers(t *testing.T) {
	e := newEnv(t)
	c := craftedCampaign(t, e)
	tracer := &afterFirstQuery{hook: func() {
		e.insertRows(t, c, row{channel: domain.ChannelSMS, state: domain.StateAccepted, attempts: 1, accepted: ms(9000)})
	}}
	traced := tracedStore(t, e, tracer)

	got, err := traced.CampaignStats(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}

	sms := got.Channels[domain.ChannelSMS]
	if sms == nil {
		t.Fatal("no sms stats")
	}
	var accepted int
	for _, p := range sms.Rate.Series {
		accepted += p.N
	}
	if sms.Total != 21 || sms.QueueToAccept.N != 14 || accepted != 14 {
		t.Errorf("total %d, %d latencies, %d in the series; want 21, 14 and 14: the late message must be in none", sms.Total, sms.QueueToAccept.N, accepted)
	}
	if again, err := e.store.CampaignStats(t.Context(), c.ID); err != nil || again.Channels[domain.ChannelSMS].Total != 22 {
		t.Errorf("a second read = %+v, %v; want the late message counted now (22)", again, err)
	}
}

// People are customers, not messages: two channels for one person count once,
// a person counts as sent or delivered if any one message of theirs did, and a
// person with only failed or skipped messages is only targeted.
func TestCampaignStats_PeopleAreCountedOnceAcrossChannelsAndStates(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	other := e.createDraft(t, 2)
	p1, p2, p3, p4, p5, p6 := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	acc, fin := ms(100), ms(200)
	e.insertRows(t, c,
		// p1: delivered by SMS, accepted by email.
		row{customer: p1, channel: domain.ChannelSMS, state: domain.StateDelivered, attempts: 1, accepted: acc, finished: fin},
		row{customer: p1, channel: domain.ChannelEmail, state: domain.StateAccepted, attempts: 1, accepted: acc},
		// p2: undelivered by SMS, failed by email: sent, never delivered.
		row{customer: p2, channel: domain.ChannelSMS, state: domain.StateUndelivered, attempts: 1, code: "30003", accepted: acc, finished: fin},
		row{customer: p2, channel: domain.ChannelEmail, state: domain.StateFailed, attempts: 3, code: "too_many_tries", finished: fin},
		// p3: only failed and skipped.
		row{customer: p3, channel: domain.ChannelSMS, state: domain.StateFailed, attempts: 1, code: "invalid_recipient", finished: fin},
		row{customer: p3, channel: domain.ChannelEmail, state: domain.StateSkipped, code: "consent_revoked", finished: fin},
		// p4: still queued; p6: sending.
		row{customer: p4, channel: domain.ChannelSMS, state: domain.StateQueued},
		row{customer: p6, channel: domain.ChannelEmail, state: domain.StateSending, attempts: 1},
		// p5: delivered by both channels.
		row{customer: p5, channel: domain.ChannelSMS, state: domain.StateDelivered, attempts: 1, accepted: acc, finished: fin},
		row{customer: p5, channel: domain.ChannelEmail, state: domain.StateDelivered, attempts: 1, accepted: acc, finished: fin},
	)
	// Another campaign's messages to the same people count for nothing here.
	e.insertRows(t, other,
		row{customer: p3, channel: domain.ChannelSMS, state: domain.StateDelivered, attempts: 1, accepted: acc, finished: fin},
		row{customer: p4, channel: domain.ChannelSMS, state: domain.StateDelivered, attempts: 1, accepted: acc, finished: fin},
	)

	got, err := e.store.CampaignStats(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}

	if want := (store.People{Targeted: 6, Sent: 3, Delivered: 2}); got.People != want {
		t.Errorf("People = %+v, want %+v", got.People, want)
	}
}
