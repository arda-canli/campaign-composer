package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres/pgtest"
	"github.com/arda-canli/campaign-composer/internal/platform/service"
	"github.com/arda-canli/campaign-composer/internal/platform/service/servicetest"
)

const (
	testToken     = "wiring-test-token-0123456789"
	testTokenNext = "wiring-next-token-0123456789"
	// testCallbackSecret is 38 bytes: over the 32-byte minimum.
	testCallbackSecret = "wiring-callback-secret-0123456789-abc"
)

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

// start runs the provider on an ephemeral port against a fresh database.
func start(t *testing.T, extra map[string]string, stdout io.Writer) (*servicetest.Instance, *pgxpool.Pool, string) {
	t.Helper()
	url, pool := pgtest.New(t)
	env := map[string]string{
		"DATABASE_URL": url, "HTTP_ADDR": "127.0.0.1:0", "PROVIDER_API_TOKEN": testToken,
		// Nothing listens here, and nothing becomes due within the test, so by
		// default the lifecycle loops idle; tests of the lifecycle override these.
		"CALLBACK_URL": "http://127.0.0.1:1/internal/delivery-events/test", "CALLBACK_SECRET": testCallbackSecret,
		"MOCK_DELAY_MIN": "1h", "MOCK_DELAY_MAX": "1h",
		// No latency and no random faults unless a test asks for them: the
		// tests of the wiring assert exact outcomes.
		"MOCK_FAULTS": "off",
	}
	for k, v := range extra {
		env[k] = v
	}
	inst := servicetest.Start(t, []string{"http"}, func(ctx context.Context, on service.ListenFunc) error {
		return runWith(ctx, nil, envOf(env), stdout, on)
	})
	return inst, pool, url
}

func TestRun_ServesOperationalEndpoints(t *testing.T) {
	for _, channel := range []string{"sms", "email"} {
		t.Run(channel, func(t *testing.T) {
			t.Parallel()
			inst, _, _ := start(t, map[string]string{"PROVIDER_CHANNEL": channel}, io.Discard)

			for _, path := range []string{"/healthz", "/readyz", "/metrics"} {
				if status, body := servicetest.Get(t, inst.URL("http")+path); status != 200 {
					t.Errorf("GET %s = %d: %s", path, status, body)
				}
			}
			if err := inst.Stop(); err != nil {
				t.Fatalf("shutdown: %v", err)
			}
		})
	}
}

func TestRun_MigratesTheMessagingDatabase(t *testing.T) {
	_, pool, _ := start(t, map[string]string{"PROVIDER_CHANNEL": "sms"}, io.Discard)

	var owner string
	if err := pool.QueryRow(t.Context(), "SELECT service FROM schema_info").Scan(&owner); err != nil {
		t.Fatalf("schema_info: %v", err)
	}
	if owner != "messaging" {
		t.Errorf("schema_info.service = %q, want messaging", owner)
	}
}

func TestRun_LogsCarryTheChannelServiceName(t *testing.T) {
	tests := []struct{ channel, mode, wantService string }{
		{"sms", "", "sms-service"},
		{"email", "mock", "email-service"},
		{"email", "prod", "email-service"},
	}
	for _, tc := range tests {
		t.Run(tc.channel+"/"+tc.mode, func(t *testing.T) {
			logs := &servicetest.Buffer{}
			inst, _, url := start(t, map[string]string{"PROVIDER_CHANNEL": tc.channel, "PROVIDER_MODE": tc.mode}, logs)
			if err := inst.Stop(); err != nil {
				t.Fatal(err)
			}

			var starting map[string]any
			for _, rec := range logs.Records(t) {
				if rec["service"] != tc.wantService {
					t.Errorf("record %v has service %v, want %s on every line", rec["msg"], rec["service"], tc.wantService)
				}
				if rec["msg"] == "starting" {
					starting = rec
				}
			}
			if starting == nil {
				t.Fatalf("no starting line:\n%s", logs)
			}
			wantMode := tc.mode
			if wantMode == "" {
				wantMode = "mock"
			}
			if starting["channel"] != tc.channel || starting["mode"] != wantMode || starting["version"] == nil {
				t.Errorf("starting line = %v", starting)
			}
			if strings.Contains(logs.String(), url) || strings.Contains(logs.String(), "postgres://") {
				t.Errorf("the connection string reached the logs:\n%s", logs)
			}
		})
	}
}

func TestRun_InvalidConfigNamesEveryBadVariable(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want []string
	}{
		{"nothing set", map[string]string{}, []string{"PROVIDER_CHANNEL", "PROVIDER_API_TOKEN", "DATABASE_URL", "CALLBACK_URL", "CALLBACK_SECRET"}},
		{
			"only the token missing",
			map[string]string{
				"PROVIDER_CHANNEL": "sms", "DATABASE_URL": "postgres://u:p@localhost/db",
				"CALLBACK_URL": "http://api:8080/x", "CALLBACK_SECRET": testCallbackSecret,
			},
			[]string{"PROVIDER_API_TOKEN"},
		},
		{
			"everything wrong",
			map[string]string{
				"PROVIDER_CHANNEL": "fax", "PROVIDER_MODE": "staging", "DATABASE_URL": "%%%",
				"HTTP_ADDR": "9090", "LOG_LEVEL": "loud", "LOG_FORMAT": "xml",
			},
			[]string{"PROVIDER_CHANNEL", "PROVIDER_MODE", "PROVIDER_API_TOKEN", "DATABASE_URL", "HTTP_ADDR", "LOG_LEVEL", "LOG_FORMAT"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := run(t.Context(), nil, envOf(tc.env), io.Discard)

			if err == nil {
				t.Fatal("run accepted an invalid configuration")
			}
			for _, name := range tc.want {
				if !strings.Contains(err.Error(), name) {
					t.Errorf("error should name %s:\n%v", name, err)
				}
			}
		})
	}
}

func TestRun_UnknownCommand(t *testing.T) {
	err := run(t.Context(), []string{"explode"}, envOf(nil), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "explode") {
		t.Fatalf("err = %v, want it to name the unknown command", err)
	}
}

func TestHealthcheck(t *testing.T) {
	t.Run("healthy server", func(t *testing.T) {
		inst, _, _ := start(t, map[string]string{"PROVIDER_CHANNEL": "sms"}, io.Discard)
		env := map[string]string{"HTTP_ADDR": inst.Addr("http")}

		if err := run(t.Context(), []string{"healthcheck"}, envOf(env), io.Discard); err != nil {
			t.Fatalf("healthy server: %v", err)
		}
	})

	t.Run("closed port fails", func(t *testing.T) {
		ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := ln.Addr().String()
		_ = ln.Close()

		if err := run(t.Context(), []string{"healthcheck"}, envOf(map[string]string{"HTTP_ADDR": addr}), io.Discard); err == nil {
			t.Fatal("a closed port must fail the healthcheck")
		}
	})

	t.Run("bad address is reported", func(t *testing.T) {
		err := run(t.Context(), []string{"healthcheck"}, envOf(map[string]string{"HTTP_ADDR": "nope"}), io.Discard)
		if err == nil || !strings.Contains(err.Error(), "HTTP_ADDR") {
			t.Fatalf("err = %v, want it to name HTTP_ADDR", err)
		}
	})
}

// postJSON sends one message through the running binary.
func postJSON(t *testing.T, base, bearer, key, body string) (int, http.Header, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+"/v1/messages", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(contract.HeaderIdempotencyKey, key)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header, string(raw)
}

func TestRun_AcceptsMessagesThroughTheRealWiring(t *testing.T) {
	tests := []struct{ channel, body string }{
		{"sms", `{"to":"+905551234567","body":"Merhaba","tags":{"campaign_id":"camp-1"}}`},
		{"email", `{"to":"elif@example.com","subject":"Merhaba","text":"Selam","tags":{"campaign_id":"camp-1"}}`},
	}
	for _, tc := range tests {
		t.Run(tc.channel, func(t *testing.T) {
			logs := &servicetest.Buffer{}
			inst, pool, _ := start(t, map[string]string{
				"PROVIDER_CHANNEL": tc.channel, "PROVIDER_API_TOKEN_NEXT": testTokenNext,
			}, logs)
			base := inst.URL("http")

			status, _, first := postJSON(t, base, testToken, "wiring-1", tc.body)
			if status != http.StatusAccepted || !strings.Contains(first, `"id":"`+tc.channel+`_`) {
				t.Fatalf("first send = %d %s", status, first)
			}
			status, hdr, replay := postJSON(t, base, testTokenNext, "wiring-1", tc.body)
			if status != http.StatusAccepted || hdr.Get(contract.HeaderReplayed) != "true" || replay != first {
				t.Errorf("replay = %d replayed=%q identical=%v", status, hdr.Get(contract.HeaderReplayed), replay == first)
			}
			if status, _, _ := postJSON(t, base, "", "wiring-2", tc.body); status != http.StatusUnauthorized {
				t.Errorf("no token = %d, want 401", status)
			}
			if status, _, _ := postJSON(t, base, "wrong", "wiring-2", tc.body); status != http.StatusUnauthorized {
				t.Errorf("wrong token = %d, want 401", status)
			}

			var rows int
			if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM provider_messages WHERE campaign_ref = 'camp-1' AND channel = $1", tc.channel).Scan(&rows); err != nil || rows != 1 {
				t.Errorf("rows = %d (err %v), want 1", rows, err)
			}

			_, metricsBody := servicetest.Get(t, base+"/metrics")
			for _, want := range []string{
				`provider_requests_total{channel="` + tc.channel + `",code="202",mode="mock"} 2`,
				`provider_requests_total{channel="` + tc.channel + `",code="401",mode="mock"} 2`,
				`provider_idempotent_replays_total{channel="` + tc.channel + `"} 1`,
			} {
				if !strings.Contains(metricsBody, want) {
					t.Errorf("/metrics is missing %s", want)
				}
			}
		})
	}
}

func TestRun_ProbesDoNotFloodTheInfoLog(t *testing.T) {
	logs := &servicetest.Buffer{}
	inst, _, _ := start(t, map[string]string{"PROVIDER_CHANNEL": "sms"}, logs)
	base := inst.URL("http")

	for _, path := range []string{"/healthz", "/readyz", "/metrics"} {
		servicetest.Get(t, base+path)
	}
	postJSON(t, base, testToken, "k", `{"to":"+905551234567","body":"x"}`)
	if err := inst.Stop(); err != nil {
		t.Fatal(err)
	}

	var routes []string
	for _, rec := range logs.Records(t) {
		if rec["msg"] == "request" {
			route, _ := rec["route"].(string)
			routes = append(routes, route)
		}
	}
	if len(routes) != 1 || routes[0] != "POST /v1/messages" {
		t.Errorf("access log routes = %v, want only the POST", routes)
	}
}

func TestRun_ProdModeIsNotImplementedYetAndSaysSo(t *testing.T) {
	logs := &servicetest.Buffer{}
	inst, _, _ := start(t, map[string]string{"PROVIDER_CHANNEL": "email", "PROVIDER_MODE": "prod"}, logs)
	if err := inst.Stop(); err != nil {
		t.Fatal(err)
	}

	var warned bool
	for _, rec := range logs.Records(t) {
		if rec["level"] == "WARN" && strings.Contains(fmt.Sprint(rec["msg"]), "prod mode") {
			warned = true
		}
	}
	if !warned {
		t.Errorf("no warning that prod mode only records messages:\n%s", logs)
	}
}
