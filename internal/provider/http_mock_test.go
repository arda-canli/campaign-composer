package provider_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/provider"
	"github.com/arda-canli/campaign-composer/internal/provider/providertest"
)

// startMock starts a provider in mock mode with quiet defaults: no latency
// (and a recording-free no-op sleep), a limit nobody reaches, no random faults.
func startMock(t *testing.T, ch contract.Channel, mo provider.MockOptions, planner *provider.Planner) *providertest.Server {
	t.Helper()
	if mo.Sleep == nil {
		mo.Sleep = func(context.Context, time.Duration) error { return nil }
	}
	if mo.RateLimit == 0 {
		mo.RateLimit = 100000
	}
	return providertest.Start(t, providertest.Options{
		Channel: ch, Token: tokenPrimary, TokenNext: tokenNext, Mock: &mo, Planner: planner,
	})
}

func smsTo(to, campaign string) contract.SendRequest {
	return contract.SendRequest{To: to, Body: "Merhaba", Tags: map[string]string{"campaign_id": campaign}}
}

func (r reply) stats(t *testing.T) provider.Stats {
	t.Helper()
	if r.status != http.StatusOK {
		t.Fatalf("stats status = %d: %s", r.status, r.body)
	}
	var st provider.Stats
	if err := json.Unmarshal(r.body, &st); err != nil {
		t.Fatalf("stats body: %v: %s", err, r.body)
	}
	return st
}

func getStats(t *testing.T, srv *providertest.Server, campaign string) reply {
	t.Helper()
	path := "/v1/stats"
	if campaign != "" {
		path += "?campaign_id=" + campaign
	}
	return call(t, srv, http.MethodGet, path, nil)
}

func TestAPILimiterAnswers429WithRetryAfterAndAProviderStyleProblem(t *testing.T) {
	tests := []struct {
		ch         contract.Channel
		req        contract.SendRequest
		wantDetail string
	}{
		{contract.ChannelSMS, smsTo("+905551230002", "c1"), "20429 Too Many Requests"},
		{contract.ChannelEmail, contract.SendRequest{To: "elif@example.com", Subject: "S", Text: "T"}, "Too many requests. You can only make 10 requests per second."},
	}
	for _, tc := range tests {
		t.Run(string(tc.ch), func(t *testing.T) {
			srv := startMock(t, tc.ch, provider.MockOptions{RateLimit: 10}, nil) // burst 1

			if r := post(t, srv, "k1", tc.req); r.status != http.StatusAccepted {
				t.Fatalf("first = %d: %s", r.status, r.body)
			}
			r := post(t, srv, "k2", tc.req)

			if r.status != http.StatusTooManyRequests {
				t.Fatalf("second = %d, want 429: %s", r.status, r.body)
			}
			if got := r.header.Get(contract.HeaderRetryAfter); got != "1" {
				t.Errorf("Retry-After = %q, want 1", got)
			}
			p := r.problem(t)
			if p.Code != contract.CodeRateLimited || !strings.HasPrefix(p.Detail, tc.wantDetail) || p.Status != 429 {
				t.Errorf("problem = %+v, want code rate_limited and detail %q...", p, tc.wantDetail)
			}
			if rowCount(t, srv.Pool) != 1 {
				t.Errorf("%d rows stored, want 1", rowCount(t, srv.Pool))
			}

			// A replay is still answered with the bucket empty.
			if r := post(t, srv, "k1", tc.req); r.status != http.StatusAccepted || r.header.Get(contract.HeaderReplayed) != "true" {
				t.Errorf("replay with an empty bucket = %d replayed=%q, want 202 true", r.status, r.header.Get(contract.HeaderReplayed))
			}

			srv.Clock.Advance(time.Second)
			if r := post(t, srv, "k2", tc.req); r.status != http.StatusAccepted {
				t.Errorf("after a second = %d, want 202: %s", r.status, r.body)
			}
		})
	}
}

func TestAPIRandom429SaysRetryAfterOne(t *testing.T) {
	srv := startMock(t, contract.ChannelSMS, provider.MockOptions{Faults: &scriptedFaults{seq: []provider.Fault{provider.Fault429}}}, nil)

	r := post(t, srv, "k", smsTo("+905551230002", "c1"))

	if r.status != http.StatusTooManyRequests || r.header.Get(contract.HeaderRetryAfter) != "1" || r.problem(t).Code != contract.CodeRateLimited {
		t.Errorf("= %d Retry-After=%q, want 429 with 1", r.status, r.header.Get(contract.HeaderRetryAfter))
	}
	if r := post(t, srv, "k", smsTo("+905551230002", "c1")); r.status != http.StatusAccepted || r.header.Get(contract.HeaderReplayed) != "" {
		t.Errorf("the retry = %d replayed=%q, want a first 202", r.status, r.header.Get(contract.HeaderReplayed))
	}
}

// Row 4 over HTTP: the 503 stored nothing, the retry is a first acceptance.
func TestAPI5xxStoresNothingAndTheRetryIsFirst(t *testing.T) {
	srv := startMock(t, contract.ChannelSMS, provider.MockOptions{Faults: &scriptedFaults{seq: []provider.Fault{provider.Fault5xx}}}, nil)

	r := post(t, srv, "k", smsTo("+905551230002", "c1"))

	if r.status != http.StatusServiceUnavailable || r.problem(t).Code != contract.CodeUnavailable {
		t.Fatalf("= %d, want 503 unavailable: %s", r.status, r.body)
	}
	if n := rowCount(t, srv.Pool); n != 0 {
		t.Fatalf("%d rows after a 5xx, want 0", n)
	}
	r = post(t, srv, "k", smsTo("+905551230002", "c1"))
	if r.status != http.StatusAccepted || r.header.Get(contract.HeaderReplayed) != "" {
		t.Errorf("retry = %d replayed=%q, want a first 202 (not a replay)", r.status, r.header.Get(contract.HeaderReplayed))
	}
	st := getStats(t, srv, "").stats(t)
	if st.Faults.FiveXX != 1 || st.Accepted != 1 || st.Replays.Idempotent != 0 || st.Replays.AfterAckLost != 0 {
		t.Errorf("stats = %+v, want one 5xx, one accepted, no replays", st)
	}
}

// Row 3 over HTTP: stored, then 503; the retry gets the stored 202 as a replay.
func TestAPIAckLostStoresThenAnswers503AndTheRetryIsAReplay(t *testing.T) {
	srv := startMock(t, contract.ChannelSMS, provider.MockOptions{Faults: &scriptedFaults{seq: []provider.Fault{provider.FaultAckLost}}}, nil)
	req := smsTo("+905551230002", "c1")

	first := post(t, srv, "k", req)

	if first.status != http.StatusServiceUnavailable || first.problem(t).Code != contract.CodeUnavailable {
		t.Fatalf("first = %d, want 503: %s", first.status, first.body)
	}
	if n := rowCount(t, srv.Pool); n != 1 {
		t.Fatalf("%d rows after the lost acknowledgement, want the message stored", n)
	}
	// Nothing the service logs names the recipient in the clear.
	if strings.Contains(srv.Logs.String(), "+905551230002") {
		t.Errorf("the recipient reached the logs unmasked:\n%s", srv.Logs)
	}
	// The 503 must not reveal that the message was accepted.
	if strings.Contains(string(first.body), "sms_") || strings.Contains(string(first.body), "accepted") {
		t.Errorf("the 503 leaks the acceptance: %s", first.body)
	}

	second := post(t, srv, "k", req)

	if second.status != http.StatusAccepted || second.header.Get(contract.HeaderReplayed) != "true" {
		t.Fatalf("retry = %d replayed=%q, want 202 true", second.status, second.header.Get(contract.HeaderReplayed))
	}
	st := getStats(t, srv, "c1").stats(t)
	want := provider.Stats{
		Accepted: 1, Replays: provider.ReplayStats{AfterAckLost: 1}, Rejected: map[string]int64{},
		Faults: provider.FaultStats{AckLost: 1}, MaxPerRecipient: 1, MaxInAnySecond: 1,
	}
	if diff := cmp.Diff(want, st); diff != "" {
		t.Errorf("stats (-want +got):\n%s", diff)
	}
	if got := metric(t, srv.Registry, "provider_faults_injected_total", map[string]string{"kind": "ack_lost"}); got != 1 {
		t.Errorf("faults_injected{ack_lost} = %v, want 1", got)
	}
}

func TestAPIMagicInvalidRecipientsAre400AndNeverStored(t *testing.T) {
	for _, tc := range []struct {
		ch  contract.Channel
		req contract.SendRequest
	}{
		{contract.ChannelSMS, smsTo("+905001230000", "c1")},
		{contract.ChannelEmail, contract.SendRequest{To: "invalid@example.com", Subject: "S", Text: "T"}},
	} {
		t.Run(string(tc.ch), func(t *testing.T) {
			srv := startMock(t, tc.ch, provider.MockOptions{}, nil)

			r := post(t, srv, "k", tc.req)

			if r.status != http.StatusBadRequest {
				t.Fatalf("= %d, want 400: %s", r.status, r.body)
			}
			if p := r.problem(t); p.Code != contract.CodeInvalidRecipient || len(p.Errors) != 1 || p.Errors[0].Field != "to" {
				t.Errorf("problem = %+v, want invalid_recipient on \"to\"", p)
			}
			if rowCount(t, srv.Pool) != 0 {
				t.Error("a magic invalid recipient was stored")
			}
			st := getStats(t, srv, "").stats(t)
			if st.Rejected[contract.CodeInvalidRecipient] != 1 {
				t.Errorf("rejected = %v, want invalid_recipient: 1", st.Rejected)
			}
		})
	}
}

// Row 5, end to end: the undeliverable magic recipients end undelivered with
// the right code after the lifecycle runs; an ordinary recipient is delivered.
func TestAPIMagicUndeliverableRecipientsEndUndeliveredThroughTheAdvancer(t *testing.T) {
	tests := []struct {
		ch       contract.Channel
		to       string
		wantCode string
	}{
		{contract.ChannelSMS, "+905001230001", "30003"},
		{contract.ChannelEmail, "bounce@example.com", "bounced"},
		{contract.ChannelSMS, "+905001230002", ""},
		{contract.ChannelSMS, "+905551230001", ""}, // seed-shaped: not magic
		{contract.ChannelEmail, "elif@example.com", ""},
	}
	for _, tc := range tests {
		t.Run(string(tc.ch)+"/"+tc.to, func(t *testing.T) {
			planner := &provider.Planner{Seed: 1, MinDelay: time.Second, MaxDelay: time.Second, UndeliveredRate: 0, Magic: true}
			srv := startMock(t, tc.ch, provider.MockOptions{}, planner)
			req := smsTo(tc.to, "c1")
			if tc.ch == contract.ChannelEmail {
				req = contract.SendRequest{To: tc.to, Subject: "S", Text: "T", Tags: map[string]string{"campaign_id": "c1"}}
			}
			r := post(t, srv, "k", req)
			if r.status != http.StatusAccepted {
				t.Fatalf("post = %d: %s", r.status, r.body)
			}
			id := r.sendResponse(t).ID

			adv, err := provider.NewAdvancer(provider.AdvancerOptions{
				Channel: tc.ch, Store: provider.NewPostgresStore(srv.Pool), Clock: srv.Clock, Batch: 10,
				Metrics: provider.NewLifecycleMetrics(prometheus.NewRegistry(), tc.ch),
			})
			if err != nil {
				t.Fatal(err)
			}
			srv.Clock.Advance(time.Second)
			if n, err := adv.Tick(t.Context()); err != nil || n != 1 {
				t.Fatalf("Tick = %d, %v; want the one message moved", n, err)
			}

			var msg contract.Message
			g := call(t, srv, http.MethodGet, "/v1/messages/"+id, nil)
			if err := json.Unmarshal(g.body, &msg); err != nil {
				t.Fatal(err)
			}
			wantStatus := contract.StatusDelivered
			if tc.wantCode != "" {
				wantStatus = contract.StatusUndelivered
			}
			if msg.Status != wantStatus || msg.ErrorCode != tc.wantCode {
				t.Errorf("message = %q %q, want %q %q", msg.Status, msg.ErrorCode, wantStatus, tc.wantCode)
			}
		})
	}
}

// Row 6 over HTTP: the same key twice is not a duplicate; two keys for one
// (recipient, campaign) are.
func TestAPIStatsDetectDuplicateRecipients(t *testing.T) {
	srv := startMock(t, contract.ChannelSMS, provider.MockOptions{}, nil)
	req := smsTo("+905551230002", "c1")

	post(t, srv, "c1:cust-1:sms", req)
	post(t, srv, "c1:cust-1:sms", req)
	st := getStats(t, srv, "c1").stats(t)
	if st.DuplicateRecipients != 0 || st.MaxPerRecipient != 1 || st.Accepted != 1 || st.Replays.Idempotent != 1 {
		t.Fatalf("same key twice: %+v, want no duplicate and one idempotent replay", st)
	}

	post(t, srv, "c1:cust-1:sms:oops", req)
	st = getStats(t, srv, "c1").stats(t)
	if st.DuplicateRecipients != 1 || st.MaxPerRecipient != 2 || st.Accepted != 2 {
		t.Errorf("two keys, one recipient: %+v, want duplicate_recipients 1 and max_per_recipient 2", st)
	}
}

func TestAPIStatsEndpointShapeAuthAndFilter(t *testing.T) {
	srv := startMock(t, contract.ChannelSMS, provider.MockOptions{RateLimit: 100}, nil)
	post(t, srv, "a", smsTo("+905551230002", "c1"))
	post(t, srv, "b", smsTo("+905551230003", "c2"))
	post(t, srv, "bad", contract.SendRequest{To: "+905551230004", Body: ""}) // 422 invalid_request

	t.Run("needs the bearer token", func(t *testing.T) {
		for _, mut := range []func(*http.Request){
			func(r *http.Request) { r.Header.Del("Authorization") },
			func(r *http.Request) { r.Header.Set("Authorization", "Bearer wrong") },
		} {
			if r := call(t, srv, http.MethodGet, "/v1/stats", nil, mut); r.status != http.StatusUnauthorized {
				t.Errorf("status = %d, want 401", r.status)
			}
		}
		if r := call(t, srv, http.MethodGet, "/v1/stats", nil, func(r *http.Request) {
			r.Header.Set("Authorization", "Bearer "+tokenNext)
		}); r.status != http.StatusOK {
			t.Errorf("the rotation token = %d, want 200", r.status)
		}
	})

	t.Run("json shape", func(t *testing.T) {
		r := getStats(t, srv, "")
		if ct := r.header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type = %q", ct)
		}
		var raw map[string]any
		if err := json.Unmarshal(r.body, &raw); err != nil {
			t.Fatal(err)
		}
		keys := func(m map[string]any) []string {
			var out []string
			for k := range m {
				out = append(out, k)
			}
			slices.Sort(out)
			return out
		}
		if diff := cmp.Diff([]string{"accepted", "duplicate_recipients", "faults", "max_in_any_second", "max_per_recipient", "rate_limited", "rejected", "replays"}, keys(raw)); diff != "" {
			t.Errorf("top-level keys (-want +got):\n%s", diff)
		}
		for name, want := range map[string][]string{
			"replays":      {"after_ack_lost", "idempotent"},
			"rate_limited": {"limiter", "random"},
			"faults":       {"5xx", "ack_lost"},
		} {
			sub, ok := raw[name].(map[string]any)
			if !ok {
				t.Fatalf("%s is %T, want an object", name, raw[name])
			}
			if diff := cmp.Diff(want, keys(sub)); diff != "" {
				t.Errorf("%s keys (-want +got):\n%s", name, diff)
			}
		}
		if rej, ok := raw["rejected"].(map[string]any); !ok || rej["invalid_request"] != float64(1) {
			t.Errorf("rejected = %v, want an object with invalid_request: 1", raw["rejected"])
		}
	})

	t.Run("campaign filter", func(t *testing.T) {
		if all := getStats(t, srv, "").stats(t); all.Accepted != 2 {
			t.Errorf("all: accepted = %d, want 2", all.Accepted)
		}
		if c1 := getStats(t, srv, "c1").stats(t); c1.Accepted != 1 || c1.MaxPerRecipient != 1 || c1.MaxInAnySecond != 1 {
			t.Errorf("c1: %+v, want one message", c1)
		}
		if none := getStats(t, srv, "nope").stats(t); none.Accepted != 0 || none.MaxPerRecipient != 0 {
			t.Errorf("unknown campaign: %+v, want zeros", none)
		}
	})

	t.Run("limiter refusals are counted", func(t *testing.T) {
		limited := startMock(t, contract.ChannelSMS, provider.MockOptions{RateLimit: 10}, nil)
		post(t, limited, "a", smsTo("+905551230002", "c1"))
		for range 3 {
			post(t, limited, "b", smsTo("+905551230003", "c1"))
		}
		if st := getStats(t, limited, "").stats(t); st.RateLimited.Limiter != 3 || st.RateLimited.Random != 0 {
			t.Errorf("rate_limited = %+v, want limiter 3", st.RateLimited)
		}
	})

	t.Run("an overlong campaign id is refused", func(t *testing.T) {
		if r := getStats(t, srv, strings.Repeat("x", 201)); r.status != http.StatusUnprocessableEntity || r.problem(t).Code != contract.CodeInvalidRequest {
			t.Errorf("status = %d: %s, want 422 invalid_request", r.status, r.body)
		}
	})
}

func TestAPIHasNoStatsEndpointWithoutAMock(t *testing.T) {
	srv := start(t, contract.ChannelSMS) // plain service, as in prod mode
	if r := call(t, srv, http.MethodGet, "/v1/stats", nil); r.status != http.StatusNotFound && r.status != http.StatusMethodNotAllowed {
		t.Errorf("GET /v1/stats without a mock = %d, want it not to exist", r.status)
	}
}

func TestAPIMockMetricsAreExposed(t *testing.T) {
	srv := startMock(t, contract.ChannelSMS, provider.MockOptions{}, nil)
	families, err := srv.Registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]int{}
	for _, f := range families {
		have[f.GetName()] = len(f.GetMetric())
	}
	for name, series := range map[string]int{
		"provider_faults_injected_total": 4, // latency, 429, 5xx, ack_lost
		"provider_rate_limited_total":    2, // limiter, random
		"provider_magic_total":           2, // invalid_recipient, undeliverable
	} {
		if have[name] != series {
			t.Errorf("%s has %d series, want %d (created at zero so they exist before the first event)", name, have[name], series)
		}
	}
}
