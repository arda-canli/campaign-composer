package api_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

// fakeRunStats answers the stats route from a script.
type fakeRunStats struct {
	answer func(ctx context.Context, id uuid.UUID) (store.CampaignStats, error)
	asked  []uuid.UUID
}

func (f *fakeRunStats) CampaignStats(ctx context.Context, id uuid.UUID) (store.CampaignStats, error) {
	f.asked = append(f.asked, id)
	return f.answer(ctx, id)
}

func statsOf(s store.CampaignStats) *fakeRunStats {
	return &fakeRunStats{answer: func(context.Context, uuid.UUID) (store.CampaignStats, error) { return s, nil }}
}

func withRunStats(r *fakeRunStats) func(*fixtureOptions) {
	return func(o *fixtureOptions) { o.campaignStats = r }
}

func p64(n int64) *int64 { return &n }

// runStatsJSON is GET /v1/campaigns/{id}/stats as the UI reads it.
type runStatsJSON struct {
	GeneratedAt string `json:"generated_at"`
	Channels    struct {
		SMS   *channelRunJSON `json:"sms"`
		Email *channelRunJSON `json:"email"`
	} `json:"channels"`
	People struct {
		Targeted  int `json:"targeted"`
		Sent      int `json:"sent"`
		Delivered int `json:"delivered"`
	} `json:"people"`
}

type channelRunJSON struct {
	Total   int            `json:"total"`
	States  map[string]int `json:"states"`
	Reasons []struct {
		State string `json:"state"`
		Code  string `json:"code"`
		Label string `json:"label"`
		Count int    `json:"count"`
	} `json:"reasons"`
	Attempts []struct {
		Attempts int `json:"attempts"`
		Count    int `json:"count"`
	} `json:"attempts"`
	Retries   int `json:"retries"`
	Languages []struct {
		Language *string        `json:"language"`
		Total    int            `json:"total"`
		States   map[string]int `json:"states"`
	} `json:"languages"`
	LatencyMS struct {
		QueueToAccept     latencyJSON `json:"queue_to_accept"`
		AcceptToDelivered latencyJSON `json:"accept_to_delivered"`
	} `json:"latency_ms"`
	Rate struct {
		BucketSeconds int `json:"bucket_seconds"`
		PeakPerSecond int `json:"peak_per_second"`
		Series        []struct {
			T string `json:"t"`
			N int    `json:"n"`
		} `json:"series"`
	} `json:"rate"`
}

type latencyJSON struct {
	N   int    `json:"n"`
	P50 *int64 `json:"p50"`
	P95 *int64 `json:"p95"`
	Max *int64 `json:"max"`
}

func statsPath(c domain.Campaign) string { return "/v1/campaigns/" + c.ID.String() + "/stats" }

func allStates(n map[domain.MessageState]int) map[domain.MessageState]int {
	out := map[domain.MessageState]int{}
	for _, s := range domain.AllMessageStates() {
		out[s] = n[s]
	}
	return out
}

// Row 3: the stats route shows what the store counted, in words a marketer can
// read: every reason carries its label.
func TestRunStats_ShowsWhatTheStoreCountedWithLabelledReasons(t *testing.T) {
	epoch := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	f := newFixture(t, withRunStats(statsOf(store.CampaignStats{People: store.People{Targeted: 1000, Sent: 990, Delivered: 975}, Channels: map[domain.Channel]*store.ChannelStats{
		domain.ChannelSMS: {
			Total:  1210,
			States: allStates(map[domain.MessageState]int{domain.StateDelivered: 1180, domain.StateUndelivered: 12, domain.StateFailed: 6, domain.StateSkipped: 12}),
			Reasons: []store.Reason{
				{State: domain.StateSkipped, Code: "consent_revoked", Count: 12},
				{State: domain.StateFailed, Code: "too_many_tries", Count: 6},
				{State: domain.StateUndelivered, Code: "a_code_nobody_knows", Count: 12},
			},
			Attempts:          []store.AttemptCount{{Attempts: 1, Count: 1170}, {Attempts: 2, Count: 38}, {Attempts: 3, Count: 2}},
			Retries:           42,
			QueueToAccept:     store.Latency{N: 1198, P50: p64(6200), P95: p64(12800), Max: p64(13400)},
			AcceptToDelivered: store.Latency{N: 1180, P50: p64(140), P95: p64(610), Max: p64(1900)},
			Rate: store.Rate{BucketSeconds: 1, PeakPerSecond: 90, Series: []store.RatePoint{
				{T: epoch, N: 88}, {T: epoch.Add(time.Second), N: 0}, {T: epoch.Add(2 * time.Second), N: 90},
			}},
		},
	}})))
	c := f.seed(1, nil)

	rec := f.do(http.MethodGet, statsPath(c), nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
	}
	if diff := cmp.Diff(sorted("generated_at", "channels", "people"), keysOf(t, rec.Body.Bytes())); diff != "" {
		t.Errorf("keys (-want +got):\n%s", diff)
	}
	got := decode[runStatsJSON](t, rec)
	if got.People.Targeted != 1000 || got.People.Sent != 990 || got.People.Delivered != 975 {
		t.Errorf("people = %+v, want 1000 targeted, 990 sent, 975 delivered", got.People)
	}
	if got.GeneratedAt != rfc3339(f.env.Clock.Now()) {
		t.Errorf("generated_at = %q, want the clock's %q", got.GeneratedAt, rfc3339(f.env.Clock.Now()))
	}
	if got.Channels.Email != nil || !strings.Contains(rec.Body.String(), `"email":null`) {
		t.Errorf("email = %+v, want an explicit null for a channel with no messages", got.Channels.Email)
	}
	sms := got.Channels.SMS
	if sms == nil {
		t.Fatal("sms is null")
	}
	if sms.Total != 1210 || sms.Retries != 42 || len(sms.States) != 7 || sms.States["delivered"] != 1180 || sms.States["queued"] != 0 {
		t.Errorf("total %d, retries %d, states %v; want 1210, 42 and all seven states", sms.Total, sms.Retries, sms.States)
	}
	type reason = struct {
		State string `json:"state"`
		Code  string `json:"code"`
		Label string `json:"label"`
		Count int    `json:"count"`
	}
	wantReasons := []reason{
		{"skipped", "consent_revoked", "Consent withdrawn before sending", 12},
		{"failed", "too_many_tries", "Gave up after the retry limit", 6},
		{"undelivered", "a_code_nobody_knows", "a_code_nobody_knows", 12}, // an unknown code is its own label
	}
	if diff := cmp.Diff(wantReasons, sms.Reasons); diff != "" {
		t.Errorf("reasons (-want +got):\n%s", diff)
	}
	if len(sms.Attempts) != 3 || sms.Attempts[1].Attempts != 2 || sms.Attempts[1].Count != 38 {
		t.Errorf("attempts = %+v", sms.Attempts)
	}
	if q := sms.LatencyMS.QueueToAccept; q.N != 1198 || *q.P50 != 6200 || *q.P95 != 12800 || *q.Max != 13400 {
		t.Errorf("queue_to_accept = %+v", q)
	}
	if d := sms.LatencyMS.AcceptToDelivered; d.N != 1180 || *d.P50 != 140 || *d.P95 != 610 || *d.Max != 1900 {
		t.Errorf("accept_to_delivered = %+v", d)
	}
	if sms.Rate.BucketSeconds != 1 || sms.Rate.PeakPerSecond != 90 || len(sms.Rate.Series) != 3 ||
		sms.Rate.Series[0].T != "2026-11-26T12:00:00Z" || sms.Rate.Series[1].N != 0 || sms.Rate.Series[2].N != 90 {
		t.Errorf("rate = %+v", sms.Rate)
	}
}

// A channel that has messages but nothing accepted yet still has the full
// shape: empty arrays (never null) and null latencies, so the UI needs no guard.
func TestRunStats_AChannelWithNothingAcceptedKeepsItsShape(t *testing.T) {
	f := newFixture(t, withRunStats(statsOf(store.CampaignStats{Channels: map[domain.Channel]*store.ChannelStats{
		domain.ChannelEmail: {Total: 5, States: allStates(map[domain.MessageState]int{domain.StateQueued: 5}), Rate: store.Rate{BucketSeconds: 1}},
	}})))
	c := f.seed(1, nil)

	body := f.do(http.MethodGet, statsPath(c), nil).Body.String()

	for _, want := range []string{
		`"reasons":[]`, `"attempts":[]`, `"series":[]`, `"retries":0`,
		`"queue_to_accept":{"n":0,"p50":null,"p95":null,"max":null}`,
		`"accept_to_delivered":{"n":0,"p50":null,"p95":null,"max":null}`,
		`"bucket_seconds":1,"peak_per_second":0`,
		`"sms":null`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the answer lacks %s:\n%s", want, body)
		}
	}
}

// A draft has no messages: every channel is null, and nothing is an error.
func TestRunStats_ADraftHasNullChannels(t *testing.T) {
	f := newFixture(t) // the real store
	c := f.seed(1, nil)

	rec := f.do(http.MethodGet, statsPath(c), nil)

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"channels":{"sms":null,"email":null}`) ||
		!strings.Contains(rec.Body.String(), `"people":{"targeted":0,"sent":0,"delivered":0}`) {
		t.Errorf("status = %d, body = %s; want 200 with both channels null", rec.Code, rec.Body)
	}
}

// The route end to end on real rows: the store behind it is the one the app
// wires, so what it counts reaches the browser in the shape the UI reads.
func TestRunStats_OnRealMessagesThroughTheStore(t *testing.T) {
	f := newFixture(t)
	c := f.env.SendingCampaign(t, 1)
	delivered := campaigntest.Message(c.ID, 1, domain.ChannelSMS, domain.StateQueued)
	f.env.Accept(t, delivered, "p1", epoch.Add(2*time.Second))
	finish := epoch.Add(2500 * time.Millisecond)
	if _, err := f.env.Store.TransitionMessage(t.Context(), delivered.ID, domain.StateDelivered, domain.ActorCallback,
		domain.MessagePatch{FinishedAt: &finish}); err != nil {
		t.Fatal(err)
	}
	f.env.Insert(t, campaigntest.Message(c.ID, 2, domain.ChannelSMS, domain.StateSkipped))
	if _, err := f.env.Pool.Exec(t.Context(), `UPDATE messages SET error_code = 'consent_revoked' WHERE state = 'skipped'`); err != nil {
		t.Fatal(err)
	}

	rec := f.do(http.MethodGet, statsPath(c), nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
	}
	got := decode[runStatsJSON](t, rec)
	sms := got.Channels.SMS
	if got.Channels.Email != nil || sms == nil || sms.Total != 2 || sms.States["delivered"] != 1 || sms.States["skipped"] != 1 {
		t.Fatalf("channels = %+v, want sms only with one delivered and one skipped", got.Channels)
	}
	if len(sms.Reasons) != 1 || sms.Reasons[0].Code != "consent_revoked" || sms.Reasons[0].Label != "Consent withdrawn before sending" {
		t.Errorf("reasons = %+v, want the consent skip with its label", sms.Reasons)
	}
	if q := sms.LatencyMS.QueueToAccept; q.N != 1 || *q.P50 != 2000 {
		t.Errorf("queue_to_accept = %+v, want one message at 2000 ms", q)
	}
	if d := sms.LatencyMS.AcceptToDelivered; d.N != 1 || *d.P50 != 500 {
		t.Errorf("accept_to_delivered = %+v, want one message at 500 ms", d)
	}
	if len(sms.Rate.Series) != 1 || sms.Rate.Series[0].T != "2026-11-26T12:00:02Z" || sms.Rate.PeakPerSecond != 1 {
		t.Errorf("rate = %+v, want one acceptance at 12:00:02", sms.Rate)
	}
}

func TestRunStats_AnUnknownCampaignIs404AndTheStoreIsNotAsked(t *testing.T) {
	r := statsOf(store.CampaignStats{})
	f := newFixture(t, withRunStats(r))

	for _, id := range []string{uuid.NewString(), "not-a-uuid"} {
		wantProblem(t, f.do(http.MethodGet, "/v1/campaigns/"+id+"/stats", nil), http.StatusNotFound, "not_found")
	}
	if len(r.asked) != 0 {
		t.Errorf("the stats were read for a campaign that does not exist: %v", r.asked)
	}
}

func TestRunStats_WithoutAReaderTheRouteIs503(t *testing.T) {
	f := newFixture(t, func(o *fixtureOptions) { o.noRunStats = true })
	c := f.seed(1, nil)

	wantProblem(t, f.do(http.MethodGet, statsPath(c), nil), http.StatusServiceUnavailable, "unavailable")
}

func TestRunStats_AFailedReadIsA500AndItsCauseStaysInTheLogs(t *testing.T) {
	f := newFixture(t, withRunStats(&fakeRunStats{answer: func(context.Context, uuid.UUID) (store.CampaignStats, error) {
		return store.CampaignStats{}, errors.New("dial tcp 10.9.8.7:5432: connection refused")
	}}))
	c := f.seed(1, nil)

	rec := f.do(http.MethodGet, statsPath(c), nil)

	wantProblem(t, rec, http.StatusInternalServerError, "internal")
	if strings.Contains(rec.Body.String(), "10.9.8.7") || !strings.Contains(f.logs.String(), "stats") {
		t.Errorf("body = %s\nlogs = %s; want the cause only in the logs", rec.Body, f.logs)
	}
}

func TestRunStats_RequiresASessionAndIsNotCached(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, nil)

	wantProblem(t, f.anonymous(http.MethodGet, statsPath(c), nil), http.StatusUnauthorized, "unauthenticated")
	if cc := f.do(http.MethodGet, statsPath(c), nil).Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
}
