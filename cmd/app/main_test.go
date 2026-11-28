package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/crm/contract"
	messaging "github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres/pgtest"
	"github.com/arda-canli/campaign-composer/internal/platform/service"
	"github.com/arda-canli/campaign-composer/internal/platform/service/servicetest"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

func discardLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

// servicesEnv are the settings every role needs to reach the crm and the two
// messaging services, plus what the api role needs to sign people in and to
// verify the services' callbacks. Tests that do not exercise them point at
// addresses nothing listens on; startOn replaces the crm's with a stub when an
// api role has to read its schema at startup.
func servicesEnv() map[string]string {
	return map[string]string{
		"CRM_URL": "http://127.0.0.1:9", "CRM_API_TOKEN": "crm-token-0123456789",
		"SMS_SERVICE_URL": "http://127.0.0.1:9", "SMS_SERVICE_TOKEN": "sms-token-0123456789",
		"EMAIL_SERVICE_URL": "http://127.0.0.1:9", "EMAIL_SERVICE_TOKEN": "email-token-0123456789",
		"DEMO_USERNAME": "elif", "DEMO_PASSWORD": "demo-password-1", "DEMO_DISPLAY_NAME": "Elif K.",
		"SESSION_SECRET":      "session-secret-0123456789-0123456789",
		"SMS_CALLBACK_SECRET": "sms-callback-secret-0123456789-abcd", "EMAIL_CALLBACK_SECRET": "email-callback-secret-0123456789-abc",
	}
}

// withServices returns m plus the services settings.
func withServices(m map[string]string) map[string]string {
	out := servicesEnv()
	maps.Copy(out, m)
	return out
}

// start runs the app against a fresh database on ephemeral ports.
func start(t *testing.T, role string, servers []string, stdout io.Writer) (*servicetest.Instance, *pgxpool.Pool, string) {
	t.Helper()
	return startWith(t, role, servers, stdout, nil)
}

// startWith is start with extra environment, which wins over the defaults.
func startWith(t *testing.T, role string, servers []string, stdout io.Writer, env map[string]string) (*servicetest.Instance, *pgxpool.Pool, string) {
	t.Helper()
	url, pool := pgtest.New(t)
	return startOn(t, url, role, servers, stdout, env), pool, url
}

// startOn is startWith on a database the test already has, so that it can seed
// it, and listen to it, before the app starts.
func startOn(t *testing.T, url, role string, servers []string, stdout io.Writer, env map[string]string) *servicetest.Instance {
	t.Helper()
	return startOnOverriding(t, url, role, servers, stdout, env, overrides{})
}

// startOnOverriding is startOn with parts of the api role replaced. A role that
// serves the api reads the crm's schema at startup and waits for it, so unless
// the test brings its own crm it gets a stub that answers that one request.
func startOnOverriding(t *testing.T, url, role string, servers []string, stdout io.Writer, env map[string]string, ov overrides) *servicetest.Instance {
	t.Helper()
	vars := withServices(map[string]string{
		"DATABASE_URL":     url,
		"HTTP_ADDR":        "127.0.0.1:0",
		"WORKER_HTTP_ADDR": "127.0.0.1:0",
		"APP_ROLE":         role,
	})
	maps.Copy(vars, env)
	if role != "worker" && env["CRM_URL"] == "" {
		vars["CRM_URL"] = crmSchemaStub(t).URL
	}
	getenv := envOf(vars)
	return servicetest.Start(t, servers, func(ctx context.Context, on service.ListenFunc) error {
		return runOverriding(ctx, nil, getenv, stdout, on, ov)
	})
}

// crmSchemaStub is a crm that answers GET /v1/audience/schema and nothing else:
// what an api role needs to finish starting.
func crmSchemaStub(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audience/schema" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(contract.Schema{Catalog: segment.DefaultCatalog([]string{"İstanbul", "Ankara"}), Today: "2026-11-27", Customers: 100})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestRun_ServesOperationalEndpointsPerRole(t *testing.T) {
	tests := []struct {
		role    string
		servers []string
	}{
		{"api", []string{"api"}},
		{"worker", []string{"worker"}},
		{"all", []string{"api", "worker"}},
		{"", []string{"api", "worker"}}, // default is all
	}
	for _, tc := range tests {
		t.Run("role="+tc.role, func(t *testing.T) {
			t.Parallel()
			inst, _, _ := start(t, tc.role, tc.servers, io.Discard)

			for _, server := range tc.servers {
				for _, path := range []string{"/healthz", "/readyz", "/metrics"} {
					if status, body := servicetest.Get(t, inst.URL(server)+path); status != 200 {
						t.Errorf("%s GET %s = %d: %s", server, path, status, body)
					}
				}
			}
			if err := inst.Stop(); err != nil {
				t.Fatalf("shutdown: %v", err)
			}
		})
	}
}

func TestRun_ReadinessReportsDatabase(t *testing.T) {
	inst, _, _ := start(t, "api", []string{"api"}, io.Discard)

	_, body := servicetest.Get(t, inst.URL("api")+"/readyz")

	if !strings.Contains(body, `"postgres":"ok"`) {
		t.Errorf("/readyz should report the postgres check, got %s", body)
	}
}

func TestRun_MigratesTheCampaignDatabase(t *testing.T) {
	_, pool, _ := start(t, "api", []string{"api"}, io.Discard)

	var owner string
	if err := pool.QueryRow(t.Context(), "SELECT service FROM schema_info").Scan(&owner); err != nil {
		t.Fatalf("schema_info: %v", err)
	}
	if owner != "campaign" {
		t.Errorf("schema_info.service = %q, want campaign", owner)
	}
}

func TestRun_StartingLineCarriesServiceAndBuildInfoButNoDSN(t *testing.T) {
	tests := []struct{ role, wantService string }{{"api", "api"}, {"worker", "worker"}, {"all", "app"}}
	for _, tc := range tests {
		t.Run(tc.role, func(t *testing.T) {
			logs := &servicetest.Buffer{}
			inst, _, url := start(t, tc.role, map[string][]string{"api": {"api"}, "worker": {"worker"}, "all": {"api", "worker"}}[tc.role], logs)
			if err := inst.Stop(); err != nil {
				t.Fatal(err)
			}

			var starting map[string]any
			for _, rec := range logs.Records(t) {
				if rec["msg"] == "starting" {
					starting = rec
				}
			}
			if starting == nil {
				t.Fatalf("no starting line in logs:\n%s", logs)
			}
			if starting["service"] != tc.wantService || starting["role"] != tc.role {
				t.Errorf("starting line = %v, want service %q role %q", starting, tc.wantService, tc.role)
			}
			if starting["version"] == nil || starting["go_version"] == nil {
				t.Errorf("starting line should carry version info: %v", starting)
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
		{"nothing set", map[string]string{}, []string{"DATABASE_URL"}},
		{
			"everything wrong",
			map[string]string{
				"DATABASE_URL": "%%%", "HTTP_ADDR": "8080", "WORKER_HTTP_ADDR": "nope",
				"APP_ROLE": "boss", "LOG_LEVEL": "loud", "LOG_FORMAT": "xml",
				"SMS_WORKERS": "many", "EMAIL_WORKERS": "0", "JOB_TIMEOUT": "soon", "RESCUE_STUCK_AFTER": "-1s",
			},
			[]string{
				"DATABASE_URL", "HTTP_ADDR", "WORKER_HTTP_ADDR", "APP_ROLE", "LOG_LEVEL", "LOG_FORMAT",
				"SMS_WORKERS", "EMAIL_WORKERS", "JOB_TIMEOUT", "RESCUE_STUCK_AFTER",
			},
		},
		{
			"rescue shorter than the job timeout",
			map[string]string{"DATABASE_URL": "postgres://u:p@localhost/db", "JOB_TIMEOUT": "30s", "RESCUE_STUCK_AFTER": "20s"},
			[]string{"RESCUE_STUCK_AFTER", "JOB_TIMEOUT"},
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
	t.Run("api role probes HTTP_ADDR", func(t *testing.T) {
		inst, _, _ := start(t, "api", []string{"api"}, io.Discard)
		env := map[string]string{"APP_ROLE": "api", "HTTP_ADDR": inst.Addr("api")}

		if err := run(t.Context(), []string{"healthcheck"}, envOf(env), io.Discard); err != nil {
			t.Fatalf("healthy server: %v", err)
		}
	})

	t.Run("worker role probes WORKER_HTTP_ADDR", func(t *testing.T) {
		inst, _, _ := start(t, "worker", []string{"worker"}, io.Discard)
		// HTTP_ADDR points at a dead port: only the worker address may matter.
		env := map[string]string{"APP_ROLE": "worker", "HTTP_ADDR": deadAddr(t), "WORKER_HTTP_ADDR": inst.Addr("worker")}

		if err := run(t.Context(), []string{"healthcheck"}, envOf(env), io.Discard); err != nil {
			t.Fatalf("healthy worker: %v", err)
		}
	})

	t.Run("closed port fails", func(t *testing.T) {
		env := map[string]string{"APP_ROLE": "api", "HTTP_ADDR": deadAddr(t)}
		if err := run(t.Context(), []string{"healthcheck"}, envOf(env), io.Discard); err == nil {
			t.Fatal("a closed port must fail the healthcheck")
		}
	})

	t.Run("works without DATABASE_URL", func(t *testing.T) {
		// The probe only needs to know where to knock.
		env := map[string]string{"APP_ROLE": "api", "HTTP_ADDR": deadAddr(t)}
		err := run(t.Context(), []string{"healthcheck"}, envOf(env), io.Discard)
		if err != nil && strings.Contains(err.Error(), "DATABASE_URL") {
			t.Fatalf("healthcheck must not require DATABASE_URL: %v", err)
		}
	})

	t.Run("bad role is reported", func(t *testing.T) {
		err := run(t.Context(), []string{"healthcheck"}, envOf(map[string]string{"APP_ROLE": "boss"}), io.Discard)
		if err == nil || !strings.Contains(err.Error(), "APP_ROLE") {
			t.Fatalf("err = %v, want it to name APP_ROLE", err)
		}
	})
}

// deadAddr returns a loopback address nothing listens on.
func deadAddr(t *testing.T) string {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

func TestLoadConfig_QueueSettingsAndTheirDefaults(t *testing.T) {
	base := withServices(map[string]string{"DATABASE_URL": "postgres://u:p@localhost/db"})

	cfg, err := loadConfig(envOf(base))
	if err != nil {
		t.Fatalf("defaults: %v", err)
	}
	// 64 per channel is the 100 sends a second the cap allows times the 500 ms
	// the pacer books ahead, plus the time of a send: 50 dipped under the rate.
	if cfg.SMSWorkers != 64 || cfg.EmailWorkers != 64 || cfg.JobTimeout != 45*time.Second || cfg.RescueAfter != 60*time.Second {
		t.Errorf("defaults = %d/%d workers, %s/%s timeouts; want 64/64, 45s/60s", cfg.SMSWorkers, cfg.EmailWorkers, cfg.JobTimeout, cfg.RescueAfter)
	}

	base["SMS_WORKERS"], base["EMAIL_WORKERS"], base["JOB_TIMEOUT"], base["RESCUE_STUCK_AFTER"] = "7", "9", "10s", "10s"
	cfg, err = loadConfig(envOf(base))
	if err != nil {
		t.Fatalf("explicit: %v", err)
	}
	if cfg.SMSWorkers != 7 || cfg.EmailWorkers != 9 || cfg.JobTimeout != 10*time.Second || cfg.RescueAfter != 10*time.Second {
		t.Errorf("explicit = %d/%d workers, %s/%s timeouts", cfg.SMSWorkers, cfg.EmailWorkers, cfg.JobTimeout, cfg.RescueAfter)
	}
}

func TestRun_QueueReadinessIsReportedByTheWorkerRoles(t *testing.T) {
	tests := []struct {
		role      string
		servers   []string
		wantQueue bool
	}{
		{"api", []string{"api"}, false},
		{"worker", []string{"worker"}, true},
		{"all", []string{"api", "worker"}, true},
	}
	for _, tc := range tests {
		t.Run(tc.role, func(t *testing.T) {
			t.Parallel()
			inst, _, _ := start(t, tc.role, tc.servers, io.Discard)

			for _, server := range tc.servers {
				status, body := servicetest.Get(t, inst.URL(server)+"/readyz")

				if status != 200 {
					t.Fatalf("%s /readyz = %d: %s", server, status, body)
				}
				if got := strings.Contains(body, `"queue":"ok"`); got != tc.wantQueue {
					t.Errorf("%s /readyz reports the queue = %v, want %v: %s", server, got, tc.wantQueue, body)
				}
			}
			if err := inst.Stop(); err != nil {
				t.Fatalf("shutdown: %v", err)
			}
		})
	}
}

func TestRun_EveryRoleMigratesRiversTables(t *testing.T) {
	for _, role := range []string{"api", "worker", "all"} {
		t.Run(role, func(t *testing.T) {
			t.Parallel()
			servers := map[string][]string{"api": {"api"}, "worker": {"worker"}, "all": {"api", "worker"}}[role]
			_, pool, _ := start(t, role, servers, io.Discard)

			var n int
			if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM pg_tables WHERE tablename IN ('river_job', 'river_leader', 'river_queue', 'campaigns', 'messages')").Scan(&n); err != nil || n != 5 {
				t.Errorf("tables present = %d of 5 (err %v)", n, err)
			}
		})
	}
}

func TestRun_WorkerRoleLogsItsQueueLifecycle(t *testing.T) {
	logs := &servicetest.Buffer{}
	inst, _, _ := start(t, "worker", []string{"worker"}, logs)
	if err := inst.Stop(); err != nil {
		t.Fatal(err)
	}

	var msgs []string
	for _, rec := range logs.Records(t) {
		if m, ok := rec["msg"].(string); ok {
			msgs = append(msgs, m)
		}
	}
	for _, want := range []string{"queue client started", "queue client stopped"} {
		if !slices.Contains(msgs, want) {
			t.Errorf("no %q log line in %v", want, msgs)
		}
	}
}

// Two containers (api and worker) start against one database at the same
// moment; both must get through goose and River's migrations.
func TestRun_ConcurrentStartupsOnOneDatabaseBothSucceed(t *testing.T) {
	url, pool := pgtest.New(t)
	roles := []string{"api", "worker", "all"}

	type result struct {
		role string
		err  error
	}
	listening := make(chan string, 2*len(roles))
	done := make(chan result, len(roles))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// The api roles read the crm's schema before they listen.
	crmURL := crmSchemaStub(t).URL
	for _, role := range roles {
		getenv := envOf(withServices(map[string]string{
			"DATABASE_URL": url, "HTTP_ADDR": "127.0.0.1:0", "WORKER_HTTP_ADDR": "127.0.0.1:0", "APP_ROLE": role, "CRM_URL": crmURL,
		}))
		go func() {
			err := runWith(ctx, nil, getenv, io.Discard, func(name string, _ net.Addr) { listening <- role + "/" + name })
			done <- result{role, err}
		}()
	}

	// Every process must reach "listening", which happens after its
	// migrations; a startup that failed returns early instead.
	wantListening := 4 // api, worker, all(api+worker)
	for wantListening > 0 {
		select {
		case <-listening:
			wantListening--
		case r := <-done:
			t.Fatalf("%s exited during startup: %v", r.role, r.err)
		}
	}
	cancel()
	for range roles {
		if r := <-done; r.err != nil {
			t.Errorf("%s shutdown: %v", r.role, r.err)
		}
	}

	var n int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM river_migration").Scan(&n); err != nil || n == 0 {
		t.Errorf("river_migration rows = %d (err %v)", n, err)
	}
}

func TestLoadConfig_EveryRoleNeedsTheCrmAndBothMessagingServices(t *testing.T) {
	onlyDB := map[string]string{"DATABASE_URL": "postgres://u:p@localhost/db"}
	allSix := []string{"CRM_URL", "CRM_API_TOKEN", "SMS_SERVICE_URL", "SMS_SERVICE_TOKEN", "EMAIL_SERVICE_URL", "EMAIL_SERVICE_TOKEN"}
	tests := []struct {
		name    string
		env     map[string]string
		wantErr []string // every one of these must be named, together
	}{
		{"worker role", map[string]string{"APP_ROLE": "worker"}, allSix},
		{"all role (the default)", map[string]string{}, allSix},
		{"api role needs them too (probes, provider stats and the catalog)", map[string]string{"APP_ROLE": "api"}, allSix},
		{
			"every bad value is listed together",
			map[string]string{
				"APP_ROLE": "worker",
				"CRM_URL":  "not a url", "CRM_API_TOKEN": "t", "SMS_SERVICE_URL": "ftp://sms:8090", "SMS_SERVICE_TOKEN": "t",
				"EMAIL_SERVICE_URL": "http://", "EMAIL_SERVICE_TOKEN": "t", "COMPLETER_INTERVAL": "soon",
			},
			[]string{"CRM_URL", "SMS_SERVICE_URL", "EMAIL_SERVICE_URL", "COMPLETER_INTERVAL"},
		},
		{
			"a completion interval under River's floor",
			map[string]string{"APP_ROLE": "worker", "COMPLETER_INTERVAL": "500ms"},
			append([]string{"COMPLETER_INTERVAL"}, allSix...),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{}
			maps.Copy(env, onlyDB)
			maps.Copy(env, tc.env)

			_, err := loadConfig(envOf(env))

			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("loadConfig: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("loadConfig accepted the settings")
			}
			for _, name := range tc.wantErr {
				if !strings.Contains(err.Error(), name) {
					t.Errorf("the error should name %s:\n%v", name, err)
				}
			}
			for _, secret := range []string{"crm-token", "sms-token"} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("the error leaks a token: %v", err)
				}
			}
		})
	}
}

func TestLoadConfig_ServiceSettingsAndTheCompletionIntervalDefault(t *testing.T) {
	cfg, err := loadConfig(envOf(withServices(map[string]string{"DATABASE_URL": "postgres://u:p@localhost/db"})))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CRMURL != "http://127.0.0.1:9" || cfg.CRMToken.Value() != "crm-token-0123456789" ||
		cfg.SMSServiceURL != "http://127.0.0.1:9" || cfg.SMSServiceToken.Value() != "sms-token-0123456789" ||
		cfg.EmailServiceURL != "http://127.0.0.1:9" || cfg.EmailServiceToken.Value() != "email-token-0123456789" {
		t.Errorf("service settings not read: %+v", cfg)
	}
	if cfg.CompleterInterval != 2*time.Second {
		t.Errorf("COMPLETER_INTERVAL default = %s, want 2s", cfg.CompleterInterval)
	}

	cfg, err = loadConfig(envOf(withServices(map[string]string{"DATABASE_URL": "postgres://u:p@localhost/db", "COMPLETER_INTERVAL": "5s"})))
	if err != nil || cfg.CompleterInterval != 5*time.Second {
		t.Errorf("explicit COMPLETER_INTERVAL = %s (err %v), want 5s", cfg.CompleterInterval, err)
	}
}

func TestAppConfig_OnlyTheWorkerRolesCarryThePeriodicSweeps(t *testing.T) {
	for _, role := range []string{"api", "worker", "all"} {
		cfg, err := loadConfig(envOf(withServices(map[string]string{"DATABASE_URL": "postgres://u:p@localhost/db", "APP_ROLE": role})))
		if err != nil {
			t.Fatal(err)
		}

		o := cfg.queueOptions(river.NewWorkers())

		// The completion sweep and the reconciler.
		want := 2
		if role == "api" {
			want = 0
		}
		if len(o.PeriodicJobs) != want {
			t.Errorf("role %s: periodic jobs = %d, want %d", role, len(o.PeriodicJobs), want)
		}
	}
}

func TestLoadConfig_ReconcilerSettingsAndTheirDefaults(t *testing.T) {
	base := withServices(map[string]string{"DATABASE_URL": "postgres://u:p@localhost/db"})

	cfg, err := loadConfig(envOf(base))
	if err != nil {
		t.Fatalf("defaults: %v", err)
	}
	if cfg.ReconcileInterval != 30*time.Second || cfg.ReconcileStuckAfter != 2*time.Minute || cfg.ReconcileGiveUpAfter != 24*time.Hour {
		t.Errorf("defaults = every %s, stuck after %s, give up after %s; want 30s, 2m and 24h", cfg.ReconcileInterval, cfg.ReconcileStuckAfter, cfg.ReconcileGiveUpAfter)
	}

	// Compose passes both as empty strings when .env does not set them: that
	// must read as unset, not as a bad value.
	blank := mergeEnv(base, map[string]string{"RECONCILE_INTERVAL": "", "RECONCILE_STUCK_AFTER": "", "RECONCILE_GIVE_UP_AFTER": ""})
	if cfg, err := loadConfig(envOf(blank)); err != nil || cfg.ReconcileInterval != 30*time.Second || cfg.ReconcileStuckAfter != 2*time.Minute || cfg.ReconcileGiveUpAfter != 24*time.Hour {
		t.Errorf("blank settings: %v, every %s, stuck after %s, give up after %s; want the defaults", err, cfg.ReconcileInterval, cfg.ReconcileStuckAfter, cfg.ReconcileGiveUpAfter)
	}

	// The lowest each one allows; giving up may equal the stuck-after time.
	explicit := mergeEnv(base, map[string]string{"RECONCILE_INTERVAL": "1s", "RECONCILE_STUCK_AFTER": "10s", "RECONCILE_GIVE_UP_AFTER": "10s"})
	cfg, err = loadConfig(envOf(explicit))
	if err != nil {
		t.Fatalf("explicit: %v", err)
	}
	if cfg.ReconcileInterval != time.Second || cfg.ReconcileStuckAfter != 10*time.Second || cfg.ReconcileGiveUpAfter != 10*time.Second {
		t.Errorf("explicit = every %s, stuck after %s, give up after %s; want 1s, 10s and 10s", cfg.ReconcileInterval, cfg.ReconcileStuckAfter, cfg.ReconcileGiveUpAfter)
	}
}

func TestLoadConfig_ReconcilerBoundsAreEnforcedAndListedTogether(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want []string
	}{
		// River refuses a unique period under a second, and a job it cannot
		// insert never runs.
		{"an interval under River's floor", map[string]string{"RECONCILE_INTERVAL": "999ms"}, []string{"RECONCILE_INTERVAL"}},
		{"a zero interval", map[string]string{"RECONCILE_INTERVAL": "0s"}, []string{"RECONCILE_INTERVAL"}},
		// Under ten seconds it would ask about messages whose callback is simply
		// still on its way.
		{"a stuck-after under ten seconds", map[string]string{"RECONCILE_STUCK_AFTER": "9s"}, []string{"RECONCILE_STUCK_AFTER"}},
		{"a negative stuck-after", map[string]string{"RECONCILE_STUCK_AFTER": "-2m"}, []string{"RECONCILE_STUCK_AFTER"}},
		// Every message would be given up on before it was asked about.
		{"giving up before the default stuck-after time", map[string]string{"RECONCILE_GIVE_UP_AFTER": "1m"}, []string{"RECONCILE_GIVE_UP_AFTER"}},
		{
			"giving up before an explicit stuck-after time",
			map[string]string{"RECONCILE_STUCK_AFTER": "2h", "RECONCILE_GIVE_UP_AFTER": "1h"},
			[]string{"RECONCILE_GIVE_UP_AFTER"},
		},
		{"a stuck-after time beyond the default give-up time", map[string]string{"RECONCILE_STUCK_AFTER": "48h"}, []string{"RECONCILE_GIVE_UP_AFTER"}},
		{"a negative give-up time", map[string]string{"RECONCILE_GIVE_UP_AFTER": "-24h"}, []string{"RECONCILE_GIVE_UP_AFTER"}},
		{
			"every bad value is listed together",
			map[string]string{
				"RECONCILE_INTERVAL": "soon", "RECONCILE_STUCK_AFTER": "1s", "RECONCILE_GIVE_UP_AFTER": "someday",
				"COMPLETER_INTERVAL": "0s", "PACER_HORIZON": "-1s",
			},
			[]string{"RECONCILE_INTERVAL", "RECONCILE_STUCK_AFTER", "RECONCILE_GIVE_UP_AFTER", "COMPLETER_INTERVAL", "PACER_HORIZON"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := withServices(mergeEnv(map[string]string{"DATABASE_URL": "postgres://u:p@localhost/db"}, tc.env))

			_, err := loadConfig(envOf(env))

			if err == nil {
				t.Fatal("loadConfig accepted the settings")
			}
			for _, name := range tc.want {
				if !strings.Contains(err.Error(), name) {
					t.Errorf("the error should name %s:\n%v", name, err)
				}
			}
		})
	}
}

// sentMessage is what the stub SMS service received.
type sentMessage struct {
	key, auth, to, body string
}

// Acceptance 12: a worker process built by main reaches the crm and the SMS
// service with the settings it was given, and works the materialise and send
// jobs. The crm and the service are stubs that check the bearer token.
func TestRun_WorkerRoleMaterialisesAndSendsThroughItsServices(t *testing.T) {
	const crmToken, smsToken = "crm-token-0123456789", "sms-token-0123456789"
	recipient := contract.Recipient{ID: campaigntest.SeqID(7), FirstName: "Elif", Address: "+905550000007", Language: "tr"}
	crmStub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+crmToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1/audience/export":
			_ = json.NewEncoder(w).Encode(contract.ExportPage{Recipients: []contract.Recipient{recipient}})
		case "/v1/consents/check":
			var req contract.ConsentCheckRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("consent check body: %v", err)
			}
			_ = json.NewEncoder(w).Encode(contract.ConsentCheckResponse{Consented: req.CustomerIDs})
		default:
			t.Errorf("the crm stub got %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(crmStub.Close)
	sent := make(chan sentMessage, 4)
	smsStub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req messaging.SendRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("send body: %v", err)
		}
		key := r.Header.Get(messaging.HeaderIdempotencyKey)
		sent <- sentMessage{key: key, auth: r.Header.Get("Authorization"), to: req.To, body: req.Body}
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(messaging.SendResponse{ID: "sms_0190", Status: "queued", IdempotencyKey: key, AcceptedAt: time.Now()})
	}))
	t.Cleanup(smsStub.Close)
	inst, pool, _ := startWith(t, "worker", []string{"worker"}, io.Discard, map[string]string{
		"CRM_URL": crmStub.URL, "CRM_API_TOKEN": crmToken, "SMS_SERVICE_URL": smsStub.URL, "SMS_SERVICE_TOKEN": smsToken,
	})

	// What Approve leaves behind: an approving campaign and its first page job.
	st := store.New(pool, clock.Real{})
	rule := segment.Rule{Conditions: []segment.Condition{{Type: segment.TypeAttribute, Field: "city", Op: segment.OpIn, Values: []string{"İstanbul"}}}}
	c := domain.Campaign{ID: campaigntest.SeqID(1), Name: "wiring", Brief: "b", Rule: &rule, SMSBody: "Selam {{first_name}}, %30 indirim!"}
	if err := st.CreateCampaign(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	jobs, err := queue.NewClient(pool, queue.Options{Role: queue.RoleAPI}, discardLog())
	if err != nil {
		t.Fatal(err)
	}
	err = st.InTx(t.Context(), func(tx pgx.Tx) error {
		if err := st.TransitionCampaign(t.Context(), tx, c.ID, domain.StatusDraft, domain.StatusApproving, domain.CampaignPatch{}); err != nil {
			return err
		}
		_, err := jobs.InsertTx(t.Context(), tx, queue.MaterializeArgs{CampaignID: c.ID, Channel: domain.ChannelSMS}, nil)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	// The worker exports the page, writes the message, re-checks consent with
	// the crm, and calls the SMS service: all of it on the settings main read.
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	select {
	case got := <-sent:
		want := sentMessage{
			key: domain.MessageID(c.ID, recipient.ID, domain.ChannelSMS).String(), auth: "Bearer " + smsToken,
			to: recipient.Address, body: "Selam Elif, %30 indirim!",
		}
		if got != want {
			t.Errorf("the SMS service received %+v, want %+v", got, want)
		}
	case <-ctx.Done():
		t.Fatal("the SMS service never received the message: the worker role did not run the materialise and send jobs")
	}
	if got, err := st.GetCampaign(t.Context(), c.ID); err != nil || got.Status != domain.StatusSending {
		t.Errorf("campaign = %v (err %v), want sending", got.Status, err)
	}
	// The send went through the pacer: it reserved a slot of the SMS channel
	// before the call, and the email channel's is untouched. At least one, not
	// exactly one: under CPU starvation the send-time guard (D-022) gives up a
	// slot that is more than 30 ms late and reserves another.
	_, metrics := servicetest.Get(t, inst.URL("worker")+"/metrics")
	if !regexp.MustCompile(`(?m)^pacer_slots_total\{channel="sms"\} [1-9][0-9]*$`).MatchString(metrics) ||
		!strings.Contains(metrics, `pacer_slots_total{channel="email"} 0`) {
		t.Errorf("the send did not take a pacer slot; pacer_slots_total in /metrics:\n%s", grepLines(metrics, "pacer_slots_total"))
	}
}

// A worker process built by main finds a message whose callback never came,
// asks the SMS service about it with the token it was given, and applies the
// answer, so that the campaign completes. Nothing here inserts a job: River's
// leader does, from the periodic job main registered. The data is in place,
// and the test listens, before the app starts, so no notification can be missed.
func TestRun_WorkerRoleReconcilesAMessageWhoseCallbackWasLost(t *testing.T) {
	const smsToken = "sms-token-0123456789"
	var (
		mu    sync.Mutex
		asked []string
	)
	smsStub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(messaging.Message{ID: "sms_lost", Status: messaging.StatusDelivered, UpdatedAt: time.Now()})
	}))
	t.Cleanup(smsStub.Close)

	env := campaigntest.NewEnv(t)
	c := env.SendingCampaign(t, 1)
	m := campaigntest.Message(c.ID, 1, domain.ChannelSMS, domain.StateQueued)
	// The worker runs on the real clock, so "accepted long ago" is relative to it.
	env.Accept(t, m, "sms_lost", time.Now().Add(-time.Hour))
	listener := campaigntest.Listen(t, env.Pool)
	inst := startOn(t, env.Pool.Config().ConnString(), "worker", []string{"worker"}, io.Discard, map[string]string{
		"SMS_SERVICE_URL": smsStub.URL, "SMS_SERVICE_TOKEN": smsToken,
		"RECONCILE_INTERVAL": "1s", "RECONCILE_STUCK_AFTER": "10s", "COMPLETER_INTERVAL": "1s",
	})

	// The reconcile notifies, then the completion sweep that follows it.
	for {
		got, err := env.Store.GetCampaign(t.Context(), c.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status == domain.StatusCompleted {
			break
		}
		listener.WaitFor(t, c.ID.String())
	}

	msg, err := env.Store.GetMessage(t.Context(), m.ID)
	if err != nil || msg.State != domain.StateDelivered {
		t.Errorf("message = %v (err %v), want delivered", msg.State, err)
	}
	var events int
	if err := env.Pool.QueryRow(t.Context(), `SELECT count(*) FROM delivery_events WHERE event_id = $1`,
		"reconcile:"+m.ID.String()+":delivered").Scan(&events); err != nil || events != 1 {
		t.Errorf("reconcile events = %d (err %v), want 1", events, err)
	}
	mu.Lock()
	first := ""
	if len(asked) > 0 {
		first = asked[0]
	}
	mu.Unlock()
	if want := "GET /v1/messages/sms_lost Bearer " + smsToken; first != want {
		t.Errorf("the SMS service was first asked %q, want %q", first, want)
	}
	_, metrics := servicetest.Get(t, inst.URL("worker")+"/metrics")
	if !strings.Contains(metrics, `reconcile_checked_total{channel="sms",result="applied"} 1`) {
		t.Errorf("the reconcile did not show in /metrics:\n%s", grepLines(metrics, "reconcile_"))
	}
}

// The give-up time reaches the reconciler: a message the provider still calls
// accepted is failed once it is older than RECONCILE_GIVE_UP_AFTER, which here
// is shorter than the day it would otherwise be, so the campaign completes.
func TestRun_WorkerRoleGivesUpOnAMessageTheProviderNeverResolves(t *testing.T) {
	smsStub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(messaging.Message{ID: "sms_lost", Status: messaging.StatusAccepted, UpdatedAt: time.Now()})
	}))
	t.Cleanup(smsStub.Close)

	env := campaigntest.NewEnv(t)
	c := env.SendingCampaign(t, 1)
	m := campaigntest.Message(c.ID, 1, domain.ChannelSMS, domain.StateQueued)
	// Two hours old: past the one hour set below, well inside the default day.
	env.Accept(t, m, "sms_lost", time.Now().Add(-2*time.Hour))
	listener := campaigntest.Listen(t, env.Pool)
	inst := startOn(t, env.Pool.Config().ConnString(), "worker", []string{"worker"}, io.Discard, map[string]string{
		"SMS_SERVICE_URL":    smsStub.URL,
		"RECONCILE_INTERVAL": "1s", "RECONCILE_STUCK_AFTER": "10s", "RECONCILE_GIVE_UP_AFTER": "1h", "COMPLETER_INTERVAL": "1s",
	})

	for {
		got, err := env.Store.GetCampaign(t.Context(), c.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status == domain.StatusCompleted {
			break
		}
		listener.WaitFor(t, c.ID.String())
	}

	msg, err := env.Store.GetMessage(t.Context(), m.ID)
	if err != nil || msg.State != domain.StateUndelivered || msg.ErrorCode != "status_unknown" {
		t.Errorf("message = %v, error %q (err %v), want undelivered and status_unknown", msg.State, msg.ErrorCode, err)
	}
	_, metrics := servicetest.Get(t, inst.URL("worker")+"/metrics")
	if !strings.Contains(metrics, `reconcile_checked_total{channel="sms",result="expired"} 1`) {
		t.Errorf("the give-up did not show in /metrics:\n%s", grepLines(metrics, "reconcile_"))
	}
}

// grepLines returns the lines of s that contain sub.
func grepLines(s, sub string) string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if strings.Contains(line, sub) {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// Nothing in this process inserts the sweep job by hand: River's leader does,
// from the periodic job main registered.
func TestRun_WorkerRoleCompletesACampaignWithNothingLeftToDo(t *testing.T) {
	_, pool, _ := startWith(t, "worker", []string{"worker"}, io.Discard, map[string]string{"COMPLETER_INTERVAL": "1s"})
	clk := clock.NewFake(campaigntest.Epoch)
	env := campaigntest.Env{Pool: pool, Clock: clk, Store: store.New(pool, clk)}
	listener := campaigntest.Listen(t, pool)
	c := env.SendingCampaign(t, 1)

	// Each status change of the campaign notifies; the completion is the third.
	for {
		got, err := env.Store.GetCampaign(t.Context(), c.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status == domain.StatusCompleted {
			break
		}
		listener.WaitFor(t, c.ID.String())
	}
}

// The consent batcher serves the send jobs, so it closes after River has
// stopped (and before the pool does).
func TestRun_WorkerRoleStopsTheQueueBeforeTheConsentBatcher(t *testing.T) {
	logs := &servicetest.Buffer{}
	inst, _, _ := start(t, "worker", []string{"worker"}, logs)
	if err := inst.Stop(); err != nil {
		t.Fatal(err)
	}

	var msgs []string
	for _, rec := range logs.Records(t) {
		if m, ok := rec["msg"].(string); ok {
			msgs = append(msgs, m)
		}
	}
	stopped, closed := slices.Index(msgs, "queue client stopped"), slices.Index(msgs, "consent batcher closed")
	if stopped < 0 || closed < 0 || stopped > closed {
		t.Errorf("log order = %v; want %q before %q", msgs, "queue client stopped", "consent batcher closed")
	}
}

func TestLoadConfig_PacerSettingsAndTheirDefaults(t *testing.T) {
	base := map[string]string{"DATABASE_URL": "postgres://u:p@localhost/db"}

	cfg, err := loadConfig(envOf(withServices(base)))
	if err != nil {
		t.Fatalf("defaults: %v", err)
	}
	if cfg.SMSRatePerSec != 100 || cfg.EmailRatePerSec != 100 || cfg.PacerHeadroom != 0 || cfg.PacerHorizon != 0 {
		t.Errorf("defaults = %d/%d per second, headroom %v, horizon %s; want 100/100, 0 and 0 (the pacer's own defaults)",
			cfg.SMSRatePerSec, cfg.EmailRatePerSec, cfg.PacerHeadroom, cfg.PacerHorizon)
	}

	// Compose passes the two optional settings as empty strings when .env does
	// not set them: that must read as unset, not as a bad value.
	blank := withServices(base)
	blank["PACER_HEADROOM"], blank["PACER_HORIZON"] = "", ""
	if cfg, err := loadConfig(envOf(blank)); err != nil || cfg.PacerHeadroom != 0 || cfg.PacerHorizon != 0 {
		t.Errorf("blank headroom and horizon: %v, %v/%s; want the defaults", err, cfg.PacerHeadroom, cfg.PacerHorizon)
	}

	explicit := withServices(base)
	explicit["SMS_RATE_PER_SEC"], explicit["EMAIL_RATE_PER_SEC"] = "250", "10000"
	explicit["PACER_HEADROOM"], explicit["PACER_HORIZON"] = "0.25", "1s"
	cfg, err = loadConfig(envOf(explicit))
	if err != nil {
		t.Fatalf("explicit: %v", err)
	}
	if cfg.SMSRatePerSec != 250 || cfg.EmailRatePerSec != 10000 || cfg.PacerHeadroom != 0.25 || cfg.PacerHorizon != time.Second {
		t.Errorf("explicit = %d/%d per second, headroom %v, horizon %s", cfg.SMSRatePerSec, cfg.EmailRatePerSec, cfg.PacerHeadroom, cfg.PacerHorizon)
	}
}

func TestLoadConfig_PacerBoundsAreEnforcedAndListedTogether(t *testing.T) {
	valid := []map[string]string{
		{"SMS_RATE_PER_SEC": "1", "EMAIL_RATE_PER_SEC": "10000"},
		{"PACER_HEADROOM": "0", "PACER_HORIZON": "0s"},
		{"PACER_HEADROOM": "0.49"},
	}
	for _, env := range valid {
		if _, err := loadConfig(envOf(withServices(mergeEnv(map[string]string{"DATABASE_URL": "postgres://u:p@localhost/db"}, env)))); err != nil {
			t.Errorf("%v rejected: %v", env, err)
		}
	}

	tests := []struct {
		name string
		env  map[string]string
		want []string
	}{
		{"sms rate below 1", map[string]string{"SMS_RATE_PER_SEC": "0"}, []string{"SMS_RATE_PER_SEC"}},
		{"email rate above 10000", map[string]string{"EMAIL_RATE_PER_SEC": "10001"}, []string{"EMAIL_RATE_PER_SEC"}},
		{"headroom of one half", map[string]string{"PACER_HEADROOM": "0.5"}, []string{"PACER_HEADROOM"}},
		{"negative headroom", map[string]string{"PACER_HEADROOM": "-0.1"}, []string{"PACER_HEADROOM"}},
		{"headroom that is not a number", map[string]string{"PACER_HEADROOM": "NaN"}, []string{"PACER_HEADROOM"}},
		{"negative horizon", map[string]string{"PACER_HORIZON": "-1s"}, []string{"PACER_HORIZON"}},
		{
			"everything wrong at once",
			map[string]string{"SMS_RATE_PER_SEC": "fast", "EMAIL_RATE_PER_SEC": "-5", "PACER_HEADROOM": "lots", "PACER_HORIZON": "-3s", "COMPLETER_INTERVAL": "soon"},
			[]string{"SMS_RATE_PER_SEC", "EMAIL_RATE_PER_SEC", "PACER_HEADROOM", "PACER_HORIZON", "COMPLETER_INTERVAL"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := withServices(mergeEnv(map[string]string{"DATABASE_URL": "postgres://u:p@localhost/db"}, tc.env))

			_, err := loadConfig(envOf(env))

			if err == nil {
				t.Fatal("loadConfig accepted the settings")
			}
			for _, name := range tc.want {
				if !strings.Contains(err.Error(), name) {
					t.Errorf("the error should name %s:\n%v", name, err)
				}
			}
		})
	}
}

func mergeEnv(a, b map[string]string) map[string]string {
	out := map[string]string{}
	maps.Copy(out, a)
	maps.Copy(out, b)
	return out
}

func TestAppConfig_PacerOptionsCarryTheSettings(t *testing.T) {
	cfg, err := loadConfig(envOf(withServices(map[string]string{
		"DATABASE_URL": "postgres://u:p@localhost/db", "SMS_RATE_PER_SEC": "40", "EMAIL_RATE_PER_SEC": "7",
		"PACER_HEADROOM": "0.2", "PACER_HORIZON": "250ms",
	})))
	if err != nil {
		t.Fatal(err)
	}

	o := cfg.pacerOptions(nil, nil, nil)

	if o.RatePerSec[domain.ChannelSMS] != 40 || o.RatePerSec[domain.ChannelEmail] != 7 || len(o.RatePerSec) != 2 ||
		o.Headroom != 0.2 || o.Horizon != 250*time.Millisecond {
		t.Errorf("pacer options = %+v, want rates 40 and 7, headroom 0.2, horizon 250ms", o)
	}
}

// The pacer is what keeps the send rate under the cap (S1), so the worker role
// must build one: it is the process that sends. The send also reserves a slot
// of it, which the metric shows.
func TestRun_WorkerRoleBuildsAPacerAndOnlyTheWorkerRoleDoes(t *testing.T) {
	tests := []struct {
		role      string
		servers   []string
		wantSlots bool
	}{
		{"api", []string{"api"}, false},
		{"worker", []string{"worker"}, true},
		{"all", []string{"api", "worker"}, true},
	}
	for _, tc := range tests {
		t.Run(tc.role, func(t *testing.T) {
			t.Parallel()
			inst, _, _ := start(t, tc.role, tc.servers, io.Discard)

			_, body := servicetest.Get(t, inst.URL(tc.servers[0])+"/metrics")

			if got := strings.Contains(body, `pacer_slots_total{channel="sms"} 0`) && strings.Contains(body, `pacer_slots_total{channel="email"} 0`); got != tc.wantSlots {
				t.Errorf("%s /metrics exposes the pacer's metrics = %v, want %v", tc.role, got, tc.wantSlots)
			}
		})
	}
}
