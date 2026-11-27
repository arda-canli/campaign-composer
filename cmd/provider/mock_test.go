package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/service/servicetest"
	"github.com/arda-canli/campaign-composer/internal/provider"
)

func TestLoadConfig_MockDefaults(t *testing.T) {
	cfg, err := loadConfig(envOf(baseEnv()))
	if err != nil {
		t.Fatal(err)
	}

	want := mockConfig{
		LatencyMin: 20 * time.Millisecond, LatencyMax: 120 * time.Millisecond, RateLimit: 120, FaultSeed: 1,
		FaultRates: provider.FaultRates{TooManyRequests: 0.002, Unavailable: 0.01, AckLost: 0.005},
	}
	if diff := cmp.Diff(want, cfg.mockConfig); diff != "" {
		t.Errorf("mock defaults (-want +got):\n%s", diff)
	}
}

func TestLoadConfig_MockOverrides(t *testing.T) {
	env := baseEnv()
	for k, v := range map[string]string{
		"MOCK_LATENCY_MIN": "1ms", "MOCK_LATENCY_MAX": "5ms", "MOCK_RATE_LIMIT": "50", "MOCK_FAULT_SEED": "99",
		"MOCK_FAULT_429_RATE": "0.1", "MOCK_FAULT_5XX_RATE": "0.2", "MOCK_FAULT_ACK_LOST_RATE": "0.3",
	} {
		env[k] = v
	}

	cfg, err := loadConfig(envOf(env))
	if err != nil {
		t.Fatal(err)
	}

	want := mockConfig{
		LatencyMin: time.Millisecond, LatencyMax: 5 * time.Millisecond, RateLimit: 50, FaultSeed: 99,
		FaultRates: provider.FaultRates{TooManyRequests: 0.1, Unavailable: 0.2, AckLost: 0.3},
	}
	if diff := cmp.Diff(want, cfg.mockConfig); diff != "" {
		t.Errorf("mock config (-want +got):\n%s", diff)
	}
}

func TestLoadConfig_MockBoundariesAreAccepted(t *testing.T) {
	for name, set := range map[string]map[string]string{
		"limit 1":              {"MOCK_RATE_LIMIT": "1"},
		"limit 100000":         {"MOCK_RATE_LIMIT": "100000"},
		"rates all zero":       {"MOCK_FAULT_429_RATE": "0", "MOCK_FAULT_5XX_RATE": "0", "MOCK_FAULT_ACK_LOST_RATE": "0"},
		"one rate at 1":        {"MOCK_FAULT_429_RATE": "0", "MOCK_FAULT_5XX_RATE": "1", "MOCK_FAULT_ACK_LOST_RATE": "0"},
		"rates summing to 1":   {"MOCK_FAULT_429_RATE": "0.25", "MOCK_FAULT_5XX_RATE": "0.25", "MOCK_FAULT_ACK_LOST_RATE": "0.5"},
		"latency min == max":   {"MOCK_LATENCY_MIN": "10ms", "MOCK_LATENCY_MAX": "10ms"},
		"no latency":           {"MOCK_LATENCY_MIN": "0s", "MOCK_LATENCY_MAX": "0s"},
		"seed zero":            {"MOCK_FAULT_SEED": "0"},
		"faults explicitly on": {"MOCK_FAULTS": "on"},
	} {
		t.Run(name, func(t *testing.T) {
			env := baseEnv()
			for k, v := range set {
				env[k] = v
			}
			if _, err := loadConfig(envOf(env)); err != nil {
				t.Errorf("rejected a valid configuration: %v", err)
			}
		})
	}
}

func TestLoadConfig_FaultsOffTurnsOffLatencyAndAllThreeFaultsButNotTheLimit(t *testing.T) {
	env := baseEnv()
	env["MOCK_FAULTS"] = "off"
	env["MOCK_RATE_LIMIT"] = "77"

	cfg, err := loadConfig(envOf(env))
	if err != nil {
		t.Fatal(err)
	}

	want := mockConfig{RateLimit: 77, FaultSeed: 1}
	if diff := cmp.Diff(want, cfg.mockConfig); diff != "" {
		t.Errorf("MOCK_FAULTS=off (-want +got):\n%s", diff)
	}
}

func TestLoadConfig_MockProblemsAreAllListed(t *testing.T) {
	tests := []struct {
		name  string
		set   map[string]string
		wants []string
	}{
		{"limit zero", map[string]string{"MOCK_RATE_LIMIT": "0"}, []string{"MOCK_RATE_LIMIT"}},
		{"limit negative", map[string]string{"MOCK_RATE_LIMIT": "-5"}, []string{"MOCK_RATE_LIMIT"}},
		{"limit too high", map[string]string{"MOCK_RATE_LIMIT": "100001"}, []string{"MOCK_RATE_LIMIT"}},
		{"limit not a number", map[string]string{"MOCK_RATE_LIMIT": "fast"}, []string{"MOCK_RATE_LIMIT"}},
		{"429 rate above 1", map[string]string{"MOCK_FAULT_429_RATE": "1.5"}, []string{"MOCK_FAULT_429_RATE"}},
		{"5xx rate negative", map[string]string{"MOCK_FAULT_5XX_RATE": "-0.1"}, []string{"MOCK_FAULT_5XX_RATE"}},
		{"ack-lost rate NaN", map[string]string{"MOCK_FAULT_ACK_LOST_RATE": "NaN"}, []string{"MOCK_FAULT_ACK_LOST_RATE"}},
		{"rate not a number", map[string]string{"MOCK_FAULT_429_RATE": "often"}, []string{"MOCK_FAULT_429_RATE"}},
		{"rates sum above 1", map[string]string{"MOCK_FAULT_429_RATE": "0.5", "MOCK_FAULT_5XX_RATE": "0.4", "MOCK_FAULT_ACK_LOST_RATE": "0.2"}, []string{"sum to at most 1"}},
		{"latency min above max", map[string]string{"MOCK_LATENCY_MIN": "200ms", "MOCK_LATENCY_MAX": "100ms"}, []string{"MOCK_LATENCY_MIN"}},
		{"latency negative", map[string]string{"MOCK_LATENCY_MIN": "-1ms"}, []string{"MOCK_LATENCY_MIN"}},
		{"latency max negative", map[string]string{"MOCK_LATENCY_MAX": "-1ms"}, []string{"MOCK_LATENCY_MAX"}},
		{"latency garbage", map[string]string{"MOCK_LATENCY_MAX": "slow"}, []string{"MOCK_LATENCY_MAX"}},
		{"seed not a number", map[string]string{"MOCK_FAULT_SEED": "abc"}, []string{"MOCK_FAULT_SEED"}},
		{"seed negative", map[string]string{"MOCK_FAULT_SEED": "-1"}, []string{"MOCK_FAULT_SEED"}},
		{"faults switch unknown", map[string]string{"MOCK_FAULTS": "maybe"}, []string{"MOCK_FAULTS"}},
		{
			"everything at once",
			map[string]string{
				"MOCK_LATENCY_MIN": "9s", "MOCK_LATENCY_MAX": "1s", "MOCK_RATE_LIMIT": "0", "MOCK_FAULT_SEED": "x",
				"MOCK_FAULT_429_RATE": "2", "MOCK_FAULT_5XX_RATE": "-1", "MOCK_FAULT_ACK_LOST_RATE": "NaN", "MOCK_FAULTS": "maybe",
			},
			[]string{"MOCK_LATENCY_MIN", "MOCK_RATE_LIMIT", "MOCK_FAULT_SEED", "MOCK_FAULT_429_RATE", "MOCK_FAULT_5XX_RATE", "MOCK_FAULT_ACK_LOST_RATE", "MOCK_FAULTS"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := baseEnv()
			for k, v := range tc.set {
				env[k] = v
			}

			_, err := loadConfig(envOf(env))

			if err == nil {
				t.Fatal("loadConfig accepted an invalid configuration")
			}
			for _, want := range tc.wants {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error should mention %q:\n%v", want, err)
				}
			}
		})
	}
}

func TestLoadConfig_MockProblemsJoinThoseOfTheRestOfTheConfiguration(t *testing.T) {
	env := baseEnv()
	env["MOCK_RATE_LIMIT"] = "0"
	env["MOCK_UNDELIVERED_RATE"] = "2" // a lifecycle knob
	delete(env, "PROVIDER_API_TOKEN")

	_, err := loadConfig(envOf(env))

	if err == nil {
		t.Fatal("loadConfig accepted an invalid configuration")
	}
	for _, name := range []string{"MOCK_RATE_LIMIT", "MOCK_UNDELIVERED_RATE", "PROVIDER_API_TOKEN"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("one startup failure should list %s:\n%v", name, err)
		}
	}
}

func TestLoadConfig_ProdModeIgnoresTheMockKnobs(t *testing.T) {
	env := baseEnv()
	env["PROVIDER_MODE"] = "prod"
	for k, v := range map[string]string{
		"MOCK_LATENCY_MIN": "9s", "MOCK_LATENCY_MAX": "1s", "MOCK_RATE_LIMIT": "0", "MOCK_FAULT_SEED": "x",
		"MOCK_FAULT_429_RATE": "2", "MOCK_FAULT_5XX_RATE": "-1", "MOCK_FAULT_ACK_LOST_RATE": "NaN", "MOCK_FAULTS": "maybe",
	} {
		env[k] = v
	}

	cfg, err := loadConfig(envOf(env))

	if err != nil {
		t.Fatalf("prod mode must not be affected by mock settings: %v", err)
	}
	if cfg.mockConfig != (mockConfig{}) {
		t.Errorf("mock config in prod mode = %+v, want the zero value: nothing of it is used", cfg.mockConfig)
	}
}

func TestNewMockIsBuiltOnlyInMockMode(t *testing.T) {
	cfg, err := loadConfig(envOf(baseEnv()))
	if err != nil {
		t.Fatal(err)
	}
	reg := prometheus.NewRegistry()

	m, err := newMock(cfg, reg)
	if err != nil || m == nil {
		t.Fatalf("mock mode: newMock = %v, %v; want a mock", m, err)
	}

	cfg.Mode = "prod"
	if m, err := newMock(cfg, prometheus.NewRegistry()); err != nil || m != nil {
		t.Errorf("prod mode: newMock = %v, %v; want no mock", m, err)
	}
}

func TestPlannerHasMagicRecipientsOnlyInMockMode(t *testing.T) {
	cfg, err := loadConfig(envOf(baseEnv()))
	if err != nil {
		t.Fatal(err)
	}
	if p := plannerFor(cfg); !p.Magic || p.Seed != cfg.Seed || p.UndeliveredRate != cfg.UndeliveredRate {
		t.Errorf("mock mode planner = %+v, want magic on and the configured seed and rate", p)
	}
	cfg.Mode = "prod"
	if p := plannerFor(cfg); p.Magic {
		t.Errorf("prod mode planner = %+v, want magic off", p)
	}
}

// wiring tests: the real binary, in-process, on an ephemeral port.

func get(t *testing.T, base, path string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, base+path, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(b)
}

const smsBody = `{"to":"+905551230002","body":"Merhaba","tags":{"campaign_id":"camp-1"}}`

func TestRun_MockModeEnforcesItsOwnLimitAndCountsIt(t *testing.T) {
	inst, _, _ := start(t, map[string]string{"PROVIDER_CHANNEL": "sms", "MOCK_RATE_LIMIT": "1"}, io.Discard)
	base := inst.URL("http")

	// One token per second and a burst of one: of twenty requests in a row
	// only the first can be served unless the machine stalls for seconds.
	var accepted, limited int
	for i := range 20 {
		status, hdr, body := postJSON(t, base, testToken, fmt.Sprintf("limit-%d", i), smsBody)
		switch status {
		case http.StatusAccepted:
			accepted++
		case http.StatusTooManyRequests:
			limited++
			if hdr.Get(contract.HeaderRetryAfter) != "1" || !strings.Contains(body, `"code":"rate_limited"`) {
				t.Errorf("429 = Retry-After %q, body %s", hdr.Get(contract.HeaderRetryAfter), body)
			}
		default:
			t.Fatalf("request %d = %d %s", i, status, body)
		}
	}
	if accepted == 0 || limited == 0 {
		t.Fatalf("accepted %d, limited %d; want some of each", accepted, limited)
	}

	status, body := get(t, base, "/v1/stats?campaign_id=camp-1")
	var st provider.Stats
	if err := json.Unmarshal([]byte(body), &st); status != http.StatusOK || err != nil {
		t.Fatalf("stats = %d %s (err %v)", status, body, err)
	}
	if st.Accepted != int64(accepted) || st.RateLimited.Limiter != int64(limited) || st.DuplicateRecipients != 0 {
		t.Errorf("stats = %+v, want %d accepted and %d limiter refusals (the same recipient in every request, but one key per message)", st, accepted, limited)
	}
}

func TestRun_ProdModeHasNeitherTheLimiterNorTheStatsEndpoint(t *testing.T) {
	// The knobs are set to values that would throttle hard, and are ignored.
	inst, _, _ := start(t, map[string]string{
		"PROVIDER_CHANNEL": "sms", "PROVIDER_MODE": "prod", "MOCK_RATE_LIMIT": "1", "MOCK_FAULTS": "on", "MOCK_FAULT_5XX_RATE": "1",
	}, io.Discard)
	base := inst.URL("http")

	for i := range 20 {
		if status, _, body := postJSON(t, base, testToken, fmt.Sprintf("prod-%d", i), smsBody); status != http.StatusAccepted {
			t.Fatalf("request %d = %d %s, want 202: prod mode is untouched by the mock", i, status, body)
		}
	}
	// A "magic" number is an ordinary number in prod mode.
	if status, _, body := postJSON(t, base, testToken, "prod-magic", `{"to":"+905001230000","body":"x"}`); status != http.StatusAccepted {
		t.Errorf("a reserved +90500...0000 number = %d %s, want 202 in prod mode", status, body)
	}
	if status, _ := get(t, base, "/v1/stats"); status != http.StatusNotFound {
		t.Errorf("GET /v1/stats = %d, want 404 in prod mode", status)
	}
}

func TestRun_MockFaultRatesAreWiredToTheService(t *testing.T) {
	t.Run("5xx before storing", func(t *testing.T) {
		inst, pool, _ := start(t, map[string]string{
			"PROVIDER_CHANNEL": "sms", "MOCK_FAULTS": "on", "MOCK_LATENCY_MIN": "0s", "MOCK_LATENCY_MAX": "0s",
			"MOCK_FAULT_429_RATE": "0", "MOCK_FAULT_5XX_RATE": "1", "MOCK_FAULT_ACK_LOST_RATE": "0",
		}, io.Discard)

		status, _, body := postJSON(t, inst.URL("http"), testToken, "k", smsBody)

		if status != http.StatusServiceUnavailable {
			t.Fatalf("= %d %s, want 503", status, body)
		}
		var n int
		if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM provider_messages").Scan(&n); err != nil || n != 0 {
			t.Errorf("rows = %d (err %v), want 0", n, err)
		}
	})

	t.Run("acknowledgement lost after storing", func(t *testing.T) {
		inst, pool, _ := start(t, map[string]string{
			"PROVIDER_CHANNEL": "sms", "MOCK_FAULTS": "on", "MOCK_LATENCY_MIN": "0s", "MOCK_LATENCY_MAX": "0s",
			"MOCK_FAULT_429_RATE": "0", "MOCK_FAULT_5XX_RATE": "0", "MOCK_FAULT_ACK_LOST_RATE": "1",
		}, io.Discard)
		base := inst.URL("http")

		status, _, body := postJSON(t, base, testToken, "k", smsBody)
		if status != http.StatusServiceUnavailable {
			t.Fatalf("first = %d %s, want 503", status, body)
		}
		var n int
		if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM provider_messages WHERE ack_lost").Scan(&n); err != nil || n != 1 {
			t.Fatalf("rows marked ack_lost = %d (err %v), want 1", n, err)
		}
		// Even at rate 1 the retry succeeds: a replay is answered before the faults.
		status, hdr, body := postJSON(t, base, testToken, "k", smsBody)
		if status != http.StatusAccepted || hdr.Get(contract.HeaderReplayed) != "true" {
			t.Errorf("retry = %d replayed=%q %s, want a 202 replay", status, hdr.Get(contract.HeaderReplayed), body)
		}
	})

	t.Run("random 429", func(t *testing.T) {
		inst, _, _ := start(t, map[string]string{
			"PROVIDER_CHANNEL": "sms", "MOCK_FAULTS": "on", "MOCK_LATENCY_MIN": "0s", "MOCK_LATENCY_MAX": "0s",
			"MOCK_FAULT_429_RATE": "1", "MOCK_FAULT_5XX_RATE": "0", "MOCK_FAULT_ACK_LOST_RATE": "0",
		}, io.Discard)

		status, hdr, _ := postJSON(t, inst.URL("http"), testToken, "k", smsBody)

		if status != http.StatusTooManyRequests || hdr.Get(contract.HeaderRetryAfter) != "1" {
			t.Errorf("= %d Retry-After %q, want 429 with 1", status, hdr.Get(contract.HeaderRetryAfter))
		}
	})
}

func TestRun_MockLatencyIsAppliedToEveryRequest(t *testing.T) {
	inst, _, _ := start(t, map[string]string{
		"PROVIDER_CHANNEL": "sms", "MOCK_FAULTS": "on", "MOCK_LATENCY_MIN": "60ms", "MOCK_LATENCY_MAX": "60ms",
		"MOCK_FAULT_429_RATE": "0", "MOCK_FAULT_5XX_RATE": "0", "MOCK_FAULT_ACK_LOST_RATE": "0",
	}, io.Discard)

	began := time.Now()
	status, _, body := postJSON(t, inst.URL("http"), testToken, "k", smsBody)

	if status != http.StatusAccepted {
		t.Fatalf("= %d %s", status, body)
	}
	if took := time.Since(began); took < 60*time.Millisecond {
		t.Errorf("the request took %v, want at least the configured 60ms", took)
	}
}

func TestRun_MockMetricsAreRegistered(t *testing.T) {
	inst, _, _ := start(t, map[string]string{"PROVIDER_CHANNEL": "email"}, io.Discard)

	_, body := servicetest.Get(t, inst.URL("http")+"/metrics")

	for _, want := range []string{
		`provider_faults_injected_total{channel="email",kind="ack_lost"} 0`,
		`provider_faults_injected_total{channel="email",kind="latency"} 0`,
		`provider_rate_limited_total{channel="email",source="limiter"} 0`,
		`provider_magic_total{channel="email",kind="undeliverable"} 0`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/metrics is missing %s", want)
		}
	}
}

// Row 5, through the real binary: the undeliverable magic recipient ends
// undelivered with its code, and the callback says so.
func TestRun_MagicRecipientsThroughTheRealLifecycle(t *testing.T) {
	rcv := newSink(t)
	inst, pool, _ := start(t, map[string]string{
		"PROVIDER_CHANNEL": "sms", "CALLBACK_URL": rcv.srv.URL + "/internal/delivery-events/sms",
		"MOCK_DELAY_MIN": "20ms", "MOCK_DELAY_MAX": "20ms", "MOCK_UNDELIVERED_RATE": "0", "LIFECYCLE_INTERVAL": "10ms",
	}, io.Discard)
	base := inst.URL("http")

	// +90500...0000: refused at send time and never stored.
	status, _, body := postJSON(t, base, testToken, "magic-invalid", `{"to":"+905001230000","body":"x"}`)
	if status != http.StatusBadRequest || !strings.Contains(body, `"code":"invalid_recipient"`) || !strings.Contains(body, "21211") {
		t.Errorf("+90500...0000 = %d %s, want 400 invalid_recipient (21211)", status, body)
	}
	var n int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM provider_messages").Scan(&n); err != nil || n != 0 {
		t.Errorf("rows after the refused magic number = %d (err %v), want 0", n, err)
	}

	// +90500...0001: accepted, then undelivered 30003, although the random rate is 0.
	if status, _, body := postJSON(t, base, testToken, "magic-undeliverable", `{"to":"+905001230001","body":"x"}`); status != http.StatusAccepted {
		t.Fatalf("+90500...0001 = %d %s, want 202", status, body)
	}
	if ev := rcv.next(t); ev.Status != contract.StatusUndelivered || ev.ErrorCode != "30003" || ev.MessageID != "magic-undeliverable" {
		t.Errorf("event = %+v, want undelivered 30003", ev)
	}
}
