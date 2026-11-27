package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/service/servicetest"
	"github.com/arda-canli/campaign-composer/internal/signing"
)

// baseEnv is the least a valid configuration needs.
func baseEnv() map[string]string {
	return map[string]string{
		"PROVIDER_CHANNEL": "sms", "PROVIDER_API_TOKEN": testToken, "DATABASE_URL": "postgres://u:p@localhost/db",
		"CALLBACK_URL": "http://api:8080/internal/delivery-events/sms", "CALLBACK_SECRET": testCallbackSecret,
	}
}

func TestLoadConfig_LifecycleDefaults(t *testing.T) {
	cfg, err := loadConfig(envOf(baseEnv()))
	if err != nil {
		t.Fatal(err)
	}

	want := lifecycleConfig{
		CallbackURL: "http://api:8080/internal/delivery-events/sms", CallbackSecret: testCallbackSecret,
		Seed: 1, DelayMin: 300 * time.Millisecond, DelayMax: 3 * time.Second, UndeliveredRate: 0.01,
		Interval: 100 * time.Millisecond, Batch: 500, Workers: 16,
		CallbackTimeout: 5 * time.Second, MaxAttempts: 8, Lease: 30 * time.Second,
	}
	if diff := cmp.Diff(want, cfg.lifecycleConfig); diff != "" {
		t.Errorf("lifecycle defaults (-want +got):\n%s", diff)
	}
}

func TestLoadConfig_LifecycleOverrides(t *testing.T) {
	env := baseEnv()
	for k, v := range map[string]string{
		"MOCK_SEED": "42", "MOCK_DELAY_MIN": "10ms", "MOCK_DELAY_MAX": "20ms", "MOCK_UNDELIVERED_RATE": "0.5",
		"LIFECYCLE_INTERVAL": "5ms", "LIFECYCLE_BATCH": "7", "CALLBACK_WORKERS": "3",
		"CALLBACK_TIMEOUT": "1s", "CALLBACK_MAX_ATTEMPTS": "9", "CALLBACK_LEASE": "10s",
	} {
		env[k] = v
	}

	cfg, err := loadConfig(envOf(env))
	if err != nil {
		t.Fatal(err)
	}

	want := lifecycleConfig{
		CallbackURL: "http://api:8080/internal/delivery-events/sms", CallbackSecret: testCallbackSecret,
		Seed: 42, DelayMin: 10 * time.Millisecond, DelayMax: 20 * time.Millisecond, UndeliveredRate: 0.5,
		Interval: 5 * time.Millisecond, Batch: 7, Workers: 3, CallbackTimeout: time.Second, MaxAttempts: 9, Lease: 10 * time.Second,
	}
	if diff := cmp.Diff(want, cfg.lifecycleConfig); diff != "" {
		t.Errorf("lifecycle config (-want +got):\n%s", diff)
	}
}

func TestLoadConfig_LifecycleProblemsAreAllListed(t *testing.T) {
	tests := []struct {
		name  string
		set   map[string]string
		wants []string
	}{
		{"url not absolute", map[string]string{"CALLBACK_URL": "/internal/delivery-events"}, []string{"CALLBACK_URL"}},
		{"url wrong scheme", map[string]string{"CALLBACK_URL": "ftp://api/x"}, []string{"CALLBACK_URL"}},
		{"secret too short", map[string]string{"CALLBACK_SECRET": "only-31-bytes-0123456789-abcdef"}, []string{"CALLBACK_SECRET"}},
		{"seed not a number", map[string]string{"MOCK_SEED": "abc"}, []string{"MOCK_SEED"}},
		{"seed negative", map[string]string{"MOCK_SEED": "-1"}, []string{"MOCK_SEED"}},
		{"min above max", map[string]string{"MOCK_DELAY_MIN": "5s", "MOCK_DELAY_MAX": "1s"}, []string{"MOCK_DELAY_MIN"}},
		{"negative delay", map[string]string{"MOCK_DELAY_MIN": "-1s"}, []string{"MOCK_DELAY_MIN"}},
		{"rate above 1", map[string]string{"MOCK_UNDELIVERED_RATE": "1.5"}, []string{"MOCK_UNDELIVERED_RATE"}},
		{"rate negative", map[string]string{"MOCK_UNDELIVERED_RATE": "-0.1"}, []string{"MOCK_UNDELIVERED_RATE"}},
		{"rate NaN", map[string]string{"MOCK_UNDELIVERED_RATE": "NaN"}, []string{"MOCK_UNDELIVERED_RATE"}},
		{"interval zero", map[string]string{"LIFECYCLE_INTERVAL": "0s"}, []string{"LIFECYCLE_INTERVAL"}},
		{"interval garbage", map[string]string{"LIFECYCLE_INTERVAL": "soon"}, []string{"LIFECYCLE_INTERVAL"}},
		{"batch zero", map[string]string{"LIFECYCLE_BATCH": "0"}, []string{"LIFECYCLE_BATCH"}},
		{"workers zero", map[string]string{"CALLBACK_WORKERS": "0"}, []string{"CALLBACK_WORKERS"}},
		{"timeout zero", map[string]string{"CALLBACK_TIMEOUT": "0s"}, []string{"CALLBACK_TIMEOUT"}},
		{"attempts zero", map[string]string{"CALLBACK_MAX_ATTEMPTS": "0"}, []string{"CALLBACK_MAX_ATTEMPTS"}},
		{"lease zero", map[string]string{"CALLBACK_LEASE": "0s"}, []string{"CALLBACK_LEASE"}},
		{"lease not above two timeouts", map[string]string{"CALLBACK_TIMEOUT": "10s", "CALLBACK_LEASE": "20s"}, []string{"CALLBACK_LEASE"}},
		{
			"everything at once",
			map[string]string{
				"CALLBACK_URL": "nope", "CALLBACK_SECRET": "short", "MOCK_SEED": "x", "MOCK_DELAY_MIN": "9s", "MOCK_DELAY_MAX": "1s",
				"MOCK_UNDELIVERED_RATE": "2", "LIFECYCLE_INTERVAL": "0s", "LIFECYCLE_BATCH": "0", "CALLBACK_WORKERS": "0",
				"CALLBACK_TIMEOUT": "0s", "CALLBACK_MAX_ATTEMPTS": "0", "CALLBACK_LEASE": "0s",
			},
			[]string{
				"CALLBACK_URL", "CALLBACK_SECRET", "MOCK_SEED", "MOCK_DELAY_MIN", "MOCK_UNDELIVERED_RATE", "LIFECYCLE_INTERVAL",
				"LIFECYCLE_BATCH", "CALLBACK_WORKERS", "CALLBACK_TIMEOUT", "CALLBACK_MAX_ATTEMPTS", "CALLBACK_LEASE",
			},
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
			for _, name := range tc.wants {
				if !strings.Contains(err.Error(), name) {
					t.Errorf("error should name %s:\n%v", name, err)
				}
			}
			for _, secret := range []string{tc.set["CALLBACK_SECRET"], testCallbackSecret} {
				if secret != "" && strings.Contains(err.Error(), secret) {
					t.Errorf("the callback secret leaked into the error:\n%v", err)
				}
			}
		})
	}
}

// sink stands in for the app's callback intake: it verifies the signature as
// the app will and hands over each event.
type sink struct {
	srv    *httptest.Server
	events chan contract.CallbackEvent
	bad    chan error
}

func newSink(t *testing.T) *sink {
	t.Helper()
	s := &sink{events: make(chan contract.CallbackEvent, 16), bad: make(chan error, 16)}
	verifier := signing.Verifier{Secrets: [][]byte{[]byte(testCallbackSecret)}, Tolerance: 5 * time.Minute}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err == nil {
			err = verifier.Verify(r.Header.Get(signing.Header), body)
		}
		var ev contract.CallbackEvent
		if err == nil {
			err = json.Unmarshal(body, &ev)
		}
		if err != nil {
			s.bad <- err
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		s.events <- ev
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *sink) next(t *testing.T) contract.CallbackEvent {
	t.Helper()
	select {
	case ev := <-s.events:
		return ev
	case err := <-s.bad:
		t.Fatalf("callback rejected: %v", err)
	case <-time.After(15 * time.Second):
		t.Fatal("no callback arrived")
	}
	return contract.CallbackEvent{}
}

func TestRun_DeliversASignedCallbackForAnAcceptedMessage(t *testing.T) {
	tests := []struct {
		channel, body string
		rate          string
		wantStatus    string
		wantCodes     []string
	}{
		{"sms", `{"to":"+905551234567","body":"Merhaba","tags":{"campaign_id":"camp-1"}}`, "0", contract.StatusDelivered, []string{""}},
		{"email", `{"to":"elif@example.com","subject":"Merhaba","text":"Selam"}`, "0", contract.StatusDelivered, []string{""}},
		{"sms", `{"to":"+905551234567","body":"Merhaba"}`, "1", contract.StatusUndelivered, []string{"30003", "30005"}},
		{"email", `{"to":"elif@example.com","subject":"Merhaba","text":"Selam"}`, "1", contract.StatusUndelivered, []string{"bounced"}},
	}
	for _, tc := range tests {
		t.Run(tc.channel+"/"+tc.wantStatus, func(t *testing.T) {
			rcv := newSink(t)
			logs := &servicetest.Buffer{}
			inst, pool, _ := start(t, map[string]string{
				"PROVIDER_CHANNEL": tc.channel, "CALLBACK_URL": rcv.srv.URL + "/internal/delivery-events/" + tc.channel,
				"MOCK_DELAY_MIN": "20ms", "MOCK_DELAY_MAX": "20ms", "MOCK_UNDELIVERED_RATE": tc.rate, "LIFECYCLE_INTERVAL": "10ms",
			}, logs)
			base := inst.URL("http")

			status, _, resp := postJSON(t, base, testToken, "e2e-key-1", tc.body)
			if status != http.StatusAccepted {
				t.Fatalf("send = %d %s", status, resp)
			}
			var accepted contract.SendResponse
			if err := json.Unmarshal([]byte(resp), &accepted); err != nil {
				t.Fatal(err)
			}

			ev := rcv.next(t)
			if ev.Status != tc.wantStatus || ev.MessageID != "e2e-key-1" || ev.ProviderMessageID != accepted.ID ||
				ev.Channel != contract.Channel(tc.channel) || !strings.HasPrefix(ev.EventID, "evt_") {
				t.Errorf("event = %+v, want %s for %s", ev, tc.wantStatus, accepted.ID)
			}
			if !slices.Contains(tc.wantCodes, ev.ErrorCode) {
				t.Errorf("error_code = %q, want one of %v", ev.ErrorCode, tc.wantCodes)
			}
			if !ev.OccurredAt.After(accepted.AcceptedAt) {
				t.Errorf("occurred_at %v is not after accepted_at %v", ev.OccurredAt, accepted.AcceptedAt)
			}

			// The message API reports the same final status.
			get := mustGet(t, base+"/v1/messages/"+accepted.ID, testToken)
			var msg contract.Message
			if err := json.Unmarshal([]byte(get), &msg); err != nil || msg.Status != tc.wantStatus {
				t.Errorf("GET message = %s (err %v), want status %s", get, err, tc.wantStatus)
			}

			// A graceful stop waits for in-flight posts and their bookkeeping.
			if err := inst.Stop(); err != nil {
				t.Fatalf("shutdown: %v", err)
			}
			var state string
			var attempts int
			if err := pool.QueryRow(t.Context(), "SELECT callback_state, callback_attempts FROM provider_messages WHERE id = $1", accepted.ID).Scan(&state, &attempts); err != nil {
				t.Fatal(err)
			}
			if state != "delivered" || attempts != 1 {
				t.Errorf("callback_state = %q after %d attempts, want delivered after 1", state, attempts)
			}
			if strings.Contains(logs.String(), testCallbackSecret) {
				t.Errorf("the callback secret reached the logs:\n%s", logs)
			}
		})
	}
}

func TestRun_RegistersTheLifecycleMetrics(t *testing.T) {
	inst, _, _ := start(t, map[string]string{"PROVIDER_CHANNEL": "email"}, io.Discard)

	_, body := servicetest.Get(t, inst.URL("http")+"/metrics")

	// Plain gauges and histograms are exposed from the start; the labelled
	// counters appear with their first observation, which the provider
	// package's own tests cover.
	for _, want := range []string{
		`provider_callback_backlog{channel="email"} 0`,
		`provider_lifecycle_lag_seconds_count{channel="email"} 0`,
		`provider_callback_duration_seconds_count{channel="email"} 0`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/metrics is missing %s", want)
		}
	}
}

func mustGet(t *testing.T, url, bearer string) string {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s = %d: %s", url, resp.StatusCode, b)
	}
	return string(b)
}
