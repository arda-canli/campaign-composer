package api_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/campaign/api"
	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

// recordAttempt stores an attempt of m the way the worker leaves it.
func (f *fixture) recordAttempt(m domain.Message, a domain.Attempt) {
	f.t.Helper()
	if _, err := f.env.Store.TransitionMessage(f.t.Context(), m.ID, domain.StateSending, domain.ActorWorker, domain.MessagePatch{IncrementAttempts: true}); err != nil {
		f.t.Fatal(err)
	}
	// A refused transition (the message is not sending any more) still records
	// the attempt, which is what a test that only wants the row relies on.
	if _, err := f.env.Store.TransitionMessage(f.t.Context(), m.ID, domain.StateQueued, domain.ActorWorker, domain.MessagePatch{Attempt: &a}); err != nil {
		f.t.Fatal(err)
	}
}

type attemptJSON struct {
	Attempt    int     `json:"attempt"`
	Outcome    string  `json:"outcome"`
	HTTPStatus *int    `json:"http_status"`
	ErrorCode  *string `json:"error_code"`
	Label      string  `json:"label"`
	StartedAt  string  `json:"started_at"`
	DurationMS int     `json:"duration_ms"`
}

type detailWithAttempts struct {
	AttemptLog []attemptJSON `json:"attempt_log"`
}

func detailPath(c domain.Campaign, m domain.Message) string {
	return "/v1/campaigns/" + c.ID.String() + "/messages/" + m.ID.String()
}

// Row 5: the inspector's timeline of calls, in order, each with its words.
func TestMessageDetail_ListsTheAttemptsInOrderWithTheirLabels(t *testing.T) {
	f := newFixture(t)
	c := f.sendingWithCopy(1)
	m := f.recipient(c, 1, domain.ChannelSMS, domain.StateQueued)
	other := f.recipient(c, 2, domain.ChannelSMS, domain.StateQueued)
	at := func(s int) time.Time { return epoch.Add(time.Duration(s) * time.Second) }
	f.recordAttempt(m, domain.Attempt{Number: 1, Outcome: domain.AttemptUnavailable, HTTPStatus: 503, StartedAt: at(1), Duration: 31 * time.Millisecond})
	f.recordAttempt(m, domain.Attempt{Number: 2, Outcome: domain.AttemptTimeout, StartedAt: at(2), Duration: 10 * time.Second})
	f.recordAttempt(m, domain.Attempt{Number: 3, Outcome: domain.AttemptRateLimited, HTTPStatus: 429, StartedAt: at(3), Duration: 4 * time.Millisecond})
	f.recordAttempt(m, domain.Attempt{Number: 4, Outcome: domain.AttemptReplayed, HTTPStatus: 202, StartedAt: at(4), Duration: 12 * time.Millisecond})
	f.recordAttempt(other, domain.Attempt{Number: 1, Outcome: domain.AttemptRejected, HTTPStatus: 422, ErrorCode: "invalid_recipient", StartedAt: at(9), Duration: time.Millisecond})

	rec := f.do(http.MethodGet, detailPath(c, m), nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
	}
	status := func(n int) *int { return &n }
	want := []attemptJSON{
		{1, "unavailable", status(503), nil, "Service unavailable (HTTP 503)", rfc3339(at(1)), 31},
		{2, "timeout", nil, nil, "Timed out: no answer in time", rfc3339(at(2)), 10_000},
		{3, "rate_limited", status(429), nil, "Rate limited (429): the channel paused", rfc3339(at(3)), 4},
		{4, "replayed", status(202), nil, "Replayed: the service had already accepted this key", rfc3339(at(4)), 12},
	}
	got := decode[detailWithAttempts](t, rec)
	if diff := cmp.Diff(want, got.AttemptLog); diff != "" {
		t.Errorf("attempt_log (-want +got):\n%s", diff)
	}
	// What is on one attempt, pinned key by key like every other shape.
	var raw struct {
		AttemptLog []map[string]any `json:"attempt_log"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw.AttemptLog) == 0 {
		t.Fatal("no attempts in the answer")
	}
	keys := slices.Sorted(maps.Keys(raw.AttemptLog[0]))
	if diff := cmp.Diff(sorted("attempt", "outcome", "http_status", "error_code", "label", "started_at", "duration_ms"), keys); diff != "" {
		t.Errorf("keys of an attempt (-want +got):\n%s", diff)
	}
	// The integer count of the message row is untouched.
	if n := decode[detailJSON](t, rec).Attempts; n != 4 {
		t.Errorf("attempts = %d, want the counter the row has always had (4)", n)
	}
}

func TestMessageDetail_ARejectedAttemptNamesTheReasonItFailedWith(t *testing.T) {
	f := newFixture(t)
	c := f.sendingWithCopy(1)
	m := f.recipient(c, 1, domain.ChannelEmail, domain.StateQueued)
	f.recordAttempt(m, domain.Attempt{Number: 1, Outcome: domain.AttemptRejected, HTTPStatus: 422, ErrorCode: "invalid_recipient", StartedAt: epoch, Duration: time.Millisecond})

	got := decode[detailWithAttempts](t, f.do(http.MethodGet, detailPath(c, m), nil))

	if len(got.AttemptLog) != 1 || got.AttemptLog[0].Label != "Rejected: Invalid phone number or email address" ||
		got.AttemptLog[0].ErrorCode == nil || *got.AttemptLog[0].ErrorCode != "invalid_recipient" {
		t.Errorf("attempt_log = %+v, want the code and a label that carries the reason's words", got.AttemptLog)
	}
}

// A message nothing was sent for has an empty list, never null.
func TestMessageDetail_AMessageWithNoAttemptsHasAnEmptyList(t *testing.T) {
	f := newFixture(t)
	c := f.sendingWithCopy(1)
	m := f.recipient(c, 1, domain.ChannelSMS, domain.StateQueued)

	rec := f.do(http.MethodGet, detailPath(c, m), nil)

	if !strings.Contains(rec.Body.String(), `"attempt_log":[]`) {
		t.Errorf("body = %s, want an empty attempt_log array", rec.Body)
	}
}

// Every outcome the database allows has a label, so the inspector never shows a
// bare identifier.
func TestAttemptLabel_EveryOutcomeHasAPlainEnglishLabel(t *testing.T) {
	for _, o := range domain.AllAttemptOutcomes() {
		label := api.AttemptLabel(domain.Attempt{Outcome: o})
		if label == "" || label == string(o) {
			t.Errorf("outcome %q has the label %q, want words", o, label)
		}
	}
}

func TestAttemptLabel_SaysWhatHappenedAndWhy(t *testing.T) {
	tests := []struct {
		a    domain.Attempt
		want string
	}{
		{domain.Attempt{Outcome: domain.AttemptAccepted, HTTPStatus: 202}, "Accepted"},
		{domain.Attempt{Outcome: domain.AttemptReplayed, HTTPStatus: 202}, "Replayed: the service had already accepted this key"},
		{domain.Attempt{Outcome: domain.AttemptRateLimited, HTTPStatus: 429}, "Rate limited (429): the channel paused"},
		{domain.Attempt{Outcome: domain.AttemptUnavailable, HTTPStatus: 503}, "Service unavailable (HTTP 503)"},
		{domain.Attempt{Outcome: domain.AttemptUnavailable}, "Service unavailable"},
		{domain.Attempt{Outcome: domain.AttemptUnavailable, HTTPStatus: 200, ErrorCode: "bad_response"}, "The service's answer could not be read (HTTP 200)"},
		{domain.Attempt{Outcome: domain.AttemptTimeout}, "Timed out: no answer in time"},
		{domain.Attempt{Outcome: domain.AttemptNetwork}, "No connection to the service"},
		{domain.Attempt{Outcome: domain.AttemptNetwork, ErrorCode: "not_sent"}, "Not sent: the service could not be reached"},
		{domain.Attempt{Outcome: domain.AttemptNetwork, ErrorCode: "canceled"}, "Cut short: the sender was stopping"},
		{domain.Attempt{Outcome: domain.AttemptNetwork, ErrorCode: "unexpected"}, "Failed before an answer (unexpected error)"},
		{domain.Attempt{Outcome: domain.AttemptRejected, HTTPStatus: 422, ErrorCode: "invalid_recipient"}, "Rejected: Invalid phone number or email address"},
		{domain.Attempt{Outcome: domain.AttemptRejected, HTTPStatus: 403, ErrorCode: "http_403"}, "Rejected: The messaging service refused the request (HTTP 403)"},
		{domain.Attempt{Outcome: domain.AttemptRejected, HTTPStatus: 400}, "Rejected by the service (HTTP 400)"},
	}
	for _, tc := range tests {
		if got := api.AttemptLabel(tc.a); got != tc.want {
			t.Errorf("AttemptLabel(%+v) = %q, want %q", tc.a, got, tc.want)
		}
	}
}

// ---- stats ----

type channelAttemptsJSON struct {
	RetriesByCause map[string]int `json:"retries_by_cause"`
	Reports        map[string]int `json:"reports"`
	Timing         map[string]any `json:"timing"`
}

type attemptStatsJSON struct {
	Channels struct {
		SMS   *channelAttemptsJSON `json:"sms"`
		Email *channelAttemptsJSON `json:"email"`
	} `json:"channels"`
}

func TestRunStats_ShowsRetriesByCauseReportsAndTiming(t *testing.T) {
	first, last := epoch.Add(time.Second), epoch.Add(90*time.Second)
	f := newFixture(t, withRunStats(statsOf(store.CampaignStats{Channels: map[domain.Channel]*store.ChannelStats{
		domain.ChannelSMS: {
			Total: 10, States: allStates(map[domain.MessageState]int{domain.StateDelivered: 10}), Rate: store.Rate{BucketSeconds: 1},
			RetriesByCause: store.RetriesByCause{RateLimited: 4, Unavailable: 17, Timeout: 2, Network: 1, Replays: 5},
			Reports:        store.Reports{Applied: 9, Stale: 1},
			Timing:         store.Timing{FirstQueued: &epoch, FirstAccepted: &first, LastAccepted: &last, LastFinished: &last},
		},
		domain.ChannelEmail: {Total: 1, States: allStates(map[domain.MessageState]int{domain.StateQueued: 1}), Rate: store.Rate{BucketSeconds: 1}},
	}})))
	c := f.seed(1, nil)

	rec := f.do(http.MethodGet, statsPath(c), nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
	}
	got := decode[attemptStatsJSON](t, rec)
	sms := got.Channels.SMS
	wantRetries := map[string]int{"rate_limited": 4, "unavailable": 17, "timeout": 2, "network": 1, "replays": 5}
	if diff := cmp.Diff(wantRetries, sms.RetriesByCause); diff != "" {
		t.Errorf("retries_by_cause (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(map[string]int{"applied": 9, "stale": 1}, sms.Reports); diff != "" {
		t.Errorf("reports (-want +got):\n%s", diff)
	}
	wantTiming := map[string]any{
		"first_queued": rfc3339(epoch), "first_accepted": rfc3339(first), "last_accepted": rfc3339(last), "last_finished": rfc3339(last),
	}
	if diff := cmp.Diff(wantTiming, sms.Timing); diff != "" {
		t.Errorf("timing (-want +got):\n%s", diff)
	}
	// A channel nothing has happened on still has the whole shape: zeros and
	// nulls, so the UI needs no guards.
	body := rec.Body.String()
	for _, want := range []string{
		`"retries_by_cause":{"rate_limited":0,"unavailable":0,"timeout":0,"network":0,"replays":0}`,
		`"reports":{"applied":0,"stale":0}`,
		`"timing":{"first_queued":null,"first_accepted":null,"last_accepted":null,"last_finished":null}`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the answer lacks %s:\n%s", want, body)
		}
	}
}

// The route end to end on real rows: attempts and reports written through the
// store reach the browser as retries by cause.
func TestRunStats_RetriesByCauseOnRealAttemptsThroughTheStore(t *testing.T) {
	f := newFixture(t)
	c := f.env.SendingCampaign(t, 1)
	m := campaigntest.Message(c.ID, 1, domain.ChannelSMS, domain.StateQueued)
	f.env.Insert(t, m)
	f.recordAttempt(m, domain.Attempt{Number: 1, Outcome: domain.AttemptUnavailable, HTTPStatus: 503, StartedAt: epoch})
	f.recordAttempt(m, domain.Attempt{Number: 2, Outcome: domain.AttemptRateLimited, HTTPStatus: 429, StartedAt: epoch})
	f.recordAttempt(m, domain.Attempt{Number: 3, Outcome: domain.AttemptReplayed, HTTPStatus: 202, StartedAt: epoch})

	rec := f.do(http.MethodGet, statsPath(c), nil)

	got := decode[attemptStatsJSON](t, rec).Channels.SMS
	want := map[string]int{"rate_limited": 1, "unavailable": 1, "timeout": 0, "network": 0, "replays": 1}
	if got == nil || cmp.Diff(want, got.RetriesByCause) != "" {
		t.Errorf("retries_by_cause = %+v, want %v", got, want)
	}
}
