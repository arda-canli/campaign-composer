package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"go.uber.org/goleak"

	"github.com/arda-canli/campaign-composer/internal/auth"
	"github.com/arda-canli/campaign-composer/internal/campaign/api"
	"github.com/arda-canli/campaign-composer/internal/campaign/approval"
	"github.com/arda-canli/campaign-composer/internal/campaign/callbacks"
	"github.com/arda-canli/campaign-composer/internal/campaign/live"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/demo"
	"github.com/arda-canli/campaign-composer/internal/composer/runner"
	"github.com/arda-canli/campaign-composer/internal/crm/crmtest"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// allRoutes is every route the api role serves behind the session, from the
// packages' own lists, so a route added there cannot be missed here.
func allRoutes(t *testing.T) []string {
	t.Helper()
	// Only Patterns is used, so the dependencies are typed nils.
	a, err := api.New(api.Options{
		Store: store.New(nil, clock.Real{}), Approver: (*approval.Service)(nil), CRM: (*crmclient.Client)(nil),
		Catalog: func() segment.Catalog { return segment.Catalog{} },
	})
	if err != nil {
		t.Fatalf("api.New: %v", err)
	}
	return append(a.Patterns(), runner.RoutePattern, runner.CancelRoutePattern, live.RoutePattern)
}

// concrete turns a pattern into a method and a path with ids filled in.
func concrete(pattern string) (method, path string) {
	method, path, _ = strings.Cut(pattern, " ")
	return method, strings.NewReplacer("{id}", uuid.NewString(), "{mid}", uuid.NewString()).Replace(path)
}

// Row 3: the callback intake answers without a session (its own HMAC is its
// authentication), and every other route needs one.
func TestRoutes_EverythingButTheCallbacksAndTheOperationalEndpointsNeedsASession(t *testing.T) {
	s := newStack(t, stackOptions{})
	patterns := allRoutes(t)
	if len(patterns) < 12 {
		t.Fatalf("only %d patterns: %v", len(patterns), patterns)
	}
	for _, want := range []string{
		"GET /v1/app", "GET /v1/campaigns/{id}/provider-stats", runner.RoutePattern, runner.CancelRoutePattern, live.RoutePattern,
		// The insight routes (T13) are walked like all the others.
		"GET /v1/campaigns/{id}/funnel", "GET /v1/campaigns/{id}/sample", "GET /v1/campaigns/{id}/stats",
		// Claude's last proposal and the compose run records (T15).
		"GET /v1/campaigns/{id}/proposal", "GET /v1/campaigns/{id}/runs",
	} {
		if !slices.Contains(patterns, want) {
			t.Errorf("the route list lacks %q: %v", want, patterns)
		}
	}

	for _, pattern := range patterns {
		t.Run("without a session "+pattern, func(t *testing.T) {
			method, path := concrete(pattern)

			status, body := anonymous(t, s, method, path, `{}`)

			if status != http.StatusUnauthorized || !strings.Contains(string(body), `"code":"`+auth.CodeUnauthenticated+`"`) {
				t.Errorf("status = %d, body = %s; want 401 %s", status, body, auth.CodeUnauthenticated)
			}
		})
	}

	// The same routes are really mounted: with a session none of them is
	// the mux's own plain 404 or 405.
	s.login()
	for _, pattern := range patterns {
		t.Run("with a session "+pattern, func(t *testing.T) {
			method, path := concrete(pattern)

			status, body := s.call(method, path, `{}`)

			if status == http.StatusUnauthorized || status == http.StatusMethodNotAllowed || bytes.Equal(body, []byte("404 page not found\n")) {
				t.Errorf("status = %d, body = %q: the route is not mounted behind the session", status, body)
			}
		})
	}

	t.Run("the callback intake is reached without a session and answers for its own signature", func(t *testing.T) {
		for _, ch := range []string{"sms", "email"} {
			status, body := anonymous(t, s, http.MethodPost, "/internal/delivery-events/"+ch, `{}`)

			if status != http.StatusUnauthorized || !strings.Contains(string(body), `"code":"invalid_signature"`) {
				t.Errorf("%s: status = %d, body = %s; want the callback handler's own 401 invalid_signature", ch, status, body)
			}
		}
		if !strings.Contains(callbacks.RoutePattern, "/internal/delivery-events/{channel}") {
			t.Errorf("callbacks.RoutePattern = %q: update this test", callbacks.RoutePattern)
		}
	})

	t.Run("health and metrics stay open on the internal network", func(t *testing.T) {
		for _, path := range []string{"/healthz", "/readyz", "/metrics"} {
			if status, body := anonymous(t, s, http.MethodGet, path, nil); status != http.StatusOK {
				t.Errorf("GET %s = %d: %s", path, status, body)
			}
		}
	})

	t.Run("the session routes themselves are open to sign in", func(t *testing.T) {
		status, body := anonymous(t, s, http.MethodPost, "/v1/session", map[string]string{"username": demoUser, "password": "wrong"})
		if status != http.StatusUnauthorized || !strings.Contains(string(body), auth.CodeInvalidCredentials) {
			t.Errorf("POST /v1/session = %d %s, want the sign-in's own 401 %s", status, body, auth.CodeInvalidCredentials)
		}
	})
}

// anonymous performs a request with no cookie at all.
func anonymous(t *testing.T, s *stack, method, path string, body any) (int, []byte) {
	t.Helper()
	fresh := &stack{t: t, api: s.api, client: &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}, logs: s.logs, workerLogs: s.workerLogs}
	return fresh.call(method, path, body)
}

// Row 4: while Claude composes, the campaign says so, and approving is refused
// by the real approval service behind the real API.
func TestComposing_TheFlagAndTheRefusalFollowARunThroughTheWiredAPI(t *testing.T) {
	gate := newGatedLLM(t, demo.New(demo.Options{}))
	s := newStack(t, stackOptions{customers: append([]crmtest.Customer{cartAbandoner("ayse", "Ayşe"), cartAbandoner("bora", "Bora")}, bystanders()...), llm: gate})
	s.login()
	c := s.createCampaign(exampleBrief)

	run := s.open(http.MethodPost, "/v1/campaigns/"+c.ID+"/compose", map[string]string{"brief": exampleBrief})
	if first := run.next(t, "the run's first event"); first.event != "run" {
		t.Fatalf("first event = %q, want run", first.event)
	}
	gate.waitEntered(t)

	busy := getJSON[campaignView](s, "/v1/campaigns/"+c.ID)
	if !busy.Composing {
		t.Error("composing = false while a run is in flight")
	}
	list := getJSON[struct {
		Campaigns []campaignView `json:"campaigns"`
	}](s, "/v1/campaigns")
	if len(list.Campaigns) != 1 || !list.Campaigns[0].Composing {
		t.Errorf("the list says %+v, want the one campaign composing", list.Campaigns)
	}
	// Approve and edit are both refused while it lasts, and nothing changed.
	if status, body := s.call(http.MethodPost, "/v1/campaigns/"+c.ID+"/approve", map[string]int{"version": busy.Version}); status != http.StatusConflict {
		t.Errorf("approve during a run = %d: %s, want 409", status, body)
	}
	if status, body := s.call(http.MethodPatch, "/v1/campaigns/"+c.ID, map[string]any{"version": busy.Version, "name": "x"}); status != http.StatusConflict {
		t.Errorf("edit during a run = %d: %s, want 409", status, body)
	}
	if got := getJSON[campaignView](s, "/v1/campaigns/"+c.ID); got.Status != "draft" || got.Version != busy.Version {
		t.Errorf("the refused requests changed the campaign: %+v", got)
	}

	// The run ends, the flag drops, and the draft can be approved again.
	gate.open()
	frames := run.until(t, "the end of the run", func(f frame) bool { return f.event == "done" })
	if !slices.Contains(events(frames), "proposal") {
		t.Fatalf("the run ended without a proposal: %v", events(frames))
	}
	done := getJSON[campaignView](s, "/v1/campaigns/"+c.ID)
	if done.Composing || done.Status != "draft" || done.SMSBody == "" {
		t.Errorf("after the run: composing %v, status %s, sms %q; want a finished draft", done.Composing, done.Status, done.SMSBody)
	}
	if status, body := s.call(http.MethodPost, "/v1/campaigns/"+c.ID+"/approve", map[string]int{"version": done.Version}); status != http.StatusAccepted {
		t.Errorf("approve after the run = %d: %s, want 202", status, body)
	}
}

// Row 5, as configured: the proxies named by TRUSTED_PROXIES reach the login
// throttle.
func TestTrustedProxies_AreConfiguredByTheEnvironment(t *testing.T) {
	failures := func(s *stack, realIP string, n int) int {
		t.Helper()
		var status int
		for range n {
			req := s.request(t.Context(), http.MethodPost, "/v1/session", map[string]string{"username": demoUser, "password": "wrong"})
			req.Header.Set("X-Real-IP", realIP)
			resp, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			status = resp.StatusCode
		}
		return status
	}

	t.Run("behind a trusted proxy each client has its own budget", func(t *testing.T) {
		s := newStack(t, stackOptions{env: map[string]string{"TRUSTED_PROXIES": "127.0.0.0/8"}})

		failures(s, "203.0.113.7", 5)

		if got := failures(s, "203.0.113.7", 1); got != http.StatusTooManyRequests {
			t.Errorf("sixth failure of one client = %d, want 429", got)
		}
		if got := failures(s, "203.0.113.8", 1); got != http.StatusUnauthorized {
			t.Errorf("another client through the same proxy = %d, want 401", got)
		}
	})

	t.Run("with no proxy named X-Real-IP is ignored", func(t *testing.T) {
		s := newStack(t, stackOptions{})

		failures(s, "203.0.113.7", 5)

		if got := failures(s, "203.0.113.8", 1); got != http.StatusTooManyRequests {
			t.Errorf("another X-Real-IP = %d, want 429: without a trusted proxy everyone is the connection's peer", got)
		}
	})
}

// GET /v1/app tells the UI what it is talking to.
func TestApp_ReportsTheConfiguredDeploymentAndTheSignedInUser(t *testing.T) {
	s := newStack(t, stackOptions{env: map[string]string{"APP_ENV": "uat", "LLM_MODEL": "claude-test-1"}})
	s.login()

	got := getJSON[struct {
		Environment string `json:"environment"`
		LLM         struct{ Mode, Model string }
		User        struct {
			Username    string `json:"username"`
			DisplayName string `json:"display_name"`
		} `json:"user"`
		Version string `json:"version"`
	}](s, "/v1/app")

	if got.Environment != "uat" || got.LLM.Mode != "demo" || got.LLM.Model != "claude-test-1" {
		t.Errorf("app = %+v, want uat and the demo LLM named claude-test-1", got)
	}
	if got.User.Username != demoUser || got.User.DisplayName != demoName || got.Version == "" {
		t.Errorf("app = %+v, want the signed-in user and a version", got)
	}
}

// The approve screen's estimate uses the rates the worker is paced at, so the
// api reads the worker's own variables.
func TestApp_ReportsThePacingFromTheWorkersSettings(t *testing.T) {
	type pacing struct {
		SMSPerSec         int     `json:"sms_per_sec"`
		EmailPerSec       int     `json:"email_per_sec"`
		Headroom          float64 `json:"headroom"`
		TargetSMSPerSec   float64 `json:"target_sms_per_sec"`
		TargetEmailPerSec float64 `json:"target_email_per_sec"`
	}
	// Takes the subtest's t: a skip (no database) must stop that subtest, not
	// be called on the parent from another goroutine.
	read := func(t *testing.T, env map[string]string) pacing {
		t.Helper()
		s := newStack(t, stackOptions{env: env})
		s.login()
		return getJSON[struct {
			Pacing pacing `json:"pacing"`
		}](s, "/v1/app").Pacing
	}

	t.Run("the defaults are the worker's: 100 a second at the pacer's 10% headroom", func(t *testing.T) {
		got := read(t, nil)

		if want := (pacing{100, 100, 0.10, 90, 90}); got != want {
			t.Errorf("pacing = %+v, want %+v", got, want)
		}
	})
	t.Run("a blank headroom is the default, as compose passes it", func(t *testing.T) {
		got := read(t, map[string]string{"PACER_HEADROOM": ""})

		if got.Headroom != 0.10 || got.TargetSMSPerSec != 90 {
			t.Errorf("pacing = %+v, want the default 10%% headroom", got)
		}
	})
	t.Run("explicit settings are reported with the rate aimed at", func(t *testing.T) {
		got := read(t, map[string]string{"SMS_RATE_PER_SEC": "50", "EMAIL_RATE_PER_SEC": "20", "PACER_HEADROOM": "0.25"})

		if want := (pacing{50, 20, 0.25, 37.5, 15}); got != want {
			t.Errorf("pacing = %+v, want %+v", got, want)
		}
	})
}

// systemOf is the part of /v1/system the wiring tests read.
type systemOf struct {
	Services []struct{ Name, Mode, Status string }
	Queues   []struct {
		Name                                     string
		Available, Running, Retryable, Scheduled int
	}
	Pacer []struct {
		Channel         string
		TargetPerSec    float64 `json:"target_per_sec"`
		Paused          bool
		PausedUntil     *string `json:"paused_until"`
		ReservedAheadMS int64   `json:"reserved_ahead_ms"`
	}
}

type serviceRow = struct{ Name, Mode, Status string }

// /v1/system probes the api itself, the database and the crm and both services
// over their /readyz, in the order the status screen lists them. The worker is
// listed only where the deployment says where it is (WORKER_URL).
func TestSystem_ProbesTheApiThePostgresAndTheServicesInOrderAndOmitsAnUnsetWorker(t *testing.T) {
	s := newStack(t, stackOptions{env: map[string]string{"SMS_SERVICE_MODE": "prod", "APP_ENV": "uat"}})
	s.login()

	got := getJSON[systemOf](s, "/v1/system")

	want := []serviceRow{
		{"api", "uat", "up"}, {"postgres", "", "up"}, {"crm", "mock", "up"}, {"sms-service", "prod", "up"}, {"email-service", "mock", "up"},
	}
	if diff := cmp.Diff(want, got.Services); diff != "" {
		t.Errorf("services (-want +got):\n%s", diff)
	}
}

// The postgres probe is the database's own ping, not a stand-in that says yes:
// with the database down the status says so.
func TestProbes_PostgresIsThePoolsPingAndTheApiIsAlwaysUp(t *testing.T) {
	down := errors.New("the database is down")
	probes := (appConfig{apiConfig: apiConfig{AppEnv: "uat"}}).probes(pinger{err: down}, http.DefaultClient)

	var names []string
	checks := map[string]error{}
	for _, p := range probes {
		names = append(names, p.Name)
		checks[p.Name] = p.Check(t.Context())
	}
	if diff := cmp.Diff([]string{"api", "postgres", "crm", "sms-service", "email-service"}, names); diff != "" {
		t.Errorf("probes (-want +got):\n%s", diff)
	}
	if checks["api"] != nil || !errors.Is(checks["postgres"], down) {
		t.Errorf("api = %v, postgres = %v; want the api up whatever the database does, and postgres to report the ping's error", checks["api"], checks["postgres"])
	}
}

type pinger struct{ err error }

func (p pinger) Ping(context.Context) error { return p.err }

func TestSystem_TheWorkerIsProbedAtWorkerURLBetweenPostgresAndTheCrm(t *testing.T) {
	var asked atomic.Int32
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/readyz" {
			asked.Add(1)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(worker.Close)
	s := newStack(t, stackOptions{env: map[string]string{"WORKER_URL": worker.URL}})
	s.login()

	got := getJSON[systemOf](s, "/v1/system")

	var names []string
	for _, svc := range got.Services {
		names = append(names, svc.Name+"="+svc.Status)
	}
	want := []string{"api=up", "postgres=up", "worker=up", "crm=up", "sms-service=up", "email-service=up"}
	if diff := cmp.Diff(want, names); diff != "" {
		t.Errorf("services (-want +got):\n%s", diff)
	}
	if asked.Load() != 1 {
		t.Errorf("the worker's /readyz was asked %d times, want once", asked.Load())
	}
}

func TestSystem_AWorkerThatIsDownIsReportedDown(t *testing.T) {
	s := newStack(t, stackOptions{env: map[string]string{"WORKER_URL": "http://" + deadAddr(t)}})
	s.login()

	got := getJSON[systemOf](s, "/v1/system")

	status := map[string]string{}
	for _, svc := range got.Services {
		status[svc.Name] = svc.Status
	}
	if status["worker"] != "down" || status["api"] != "up" || status["postgres"] != "up" || status["crm"] != "up" {
		t.Errorf("services = %v, want only the worker down", status)
	}
}

// The queues and the pacer come from the api's own database, through the
// packages that own them: every queue is listed, and the pacer's targets are
// the worker's settings.
func TestSystem_ReportsTheQueuesAndThePacerFromTheDatabase(t *testing.T) {
	s := newStack(t, stackOptions{env: map[string]string{"SMS_RATE_PER_SEC": "50", "EMAIL_RATE_PER_SEC": "20", "PACER_HEADROOM": "0.25"}})
	s.login()

	got := getJSON[systemOf](s, "/v1/system")

	var queues []string
	for _, q := range got.Queues {
		queues = append(queues, q.Name)
	}
	if diff := cmp.Diff([]string{"send_sms", "send_email", "default"}, queues); diff != "" {
		t.Errorf("queues (-want +got):\n%s", diff)
	}
	if len(got.Pacer) != 2 || got.Pacer[0].Channel != "sms" || got.Pacer[0].TargetPerSec != 37.5 ||
		got.Pacer[1].Channel != "email" || got.Pacer[1].TargetPerSec != 15 || got.Pacer[0].Paused || got.Pacer[1].PausedUntil != nil {
		t.Errorf("pacer = %+v, want sms at 37.5 and email at 15, neither paused", got.Pacer)
	}
}

func TestSystem_AServiceThatIsDownIsReportedDown(t *testing.T) {
	s := newStack(t, stackOptions{env: map[string]string{"SMS_SERVICE_URL": "http://" + deadAddr(t)}})
	s.login()

	got := getJSON[struct {
		Services []struct{ Name, Status string }
	}](s, "/v1/system")

	status := map[string]string{}
	for _, svc := range got.Services {
		status[svc.Name] = svc.Status
	}
	if status["sms-service"] != "down" || status["crm"] != "up" || status["email-service"] != "up" {
		t.Errorf("services = %v, want only sms-service down", status)
	}
}

// Row 6, through the binary: the api starts even though the crm answers 503 for
// its first requests.
func TestRun_TheAPIRoleWaitsForACrmThatIsStillStarting(t *testing.T) {
	var asked atomic.Int32
	slept := make(chan time.Duration, 16)
	s := newStack(t, stackOptions{
		catalog: func(o *catalogOptions) {
			o.Sleep = func(ctx context.Context, d time.Duration) error { slept <- d; return ctx.Err() }
			o.Source = &flakySchema{inner: o.Source, failFirst: 3, asked: &asked}
		},
	})
	s.login()

	if got := getJSON[struct {
		Services []struct{ Name, Status string }
	}](s, "/v1/system"); len(got.Services) != 5 {
		t.Fatalf("services = %+v, want the api, postgres, the crm and the two messaging services", got.Services)
	}
	if n := asked.Load(); n < 4 {
		t.Errorf("the crm was asked %d times, want the 3 failures and a success", n)
	}
	if n := len(slept); n != 3 {
		t.Errorf("startup waited %d times, want 3 (once after each failure)", n)
	}
}

type flakySchema struct {
	inner     schemaSource
	failFirst int32
	asked     *atomic.Int32
}

func (f *flakySchema) Schema(ctx context.Context) (crmclient.Schema, error) {
	if f.asked.Add(1) <= f.failFirst {
		return crmclient.Schema{}, &crmclient.UnavailableError{Status: http.StatusServiceUnavailable}
	}
	return f.inner.Schema(ctx)
}

// Row 7: a cancelled root context shuts the api role down in order. The live
// hub ends its streams itself (the server waits for them), a compose run that
// is in flight is allowed to finish and persist before the runner is closed,
// and only then does the pool go: nothing is left running.
func TestShutdown_ARunInFlightFinishesThenTheRunnerTheHubAndThePoolAreReleasedInOrder(t *testing.T) {
	gate := newGatedLLM(t, demo.New(demo.Options{}))
	s := newStack(t, stackOptions{customers: append([]crmtest.Customer{cartAbandoner("ayse", "Ayşe")}, bystanders()...), llm: gate})
	s.login()
	c := s.createCampaign(exampleBrief)

	watching := s.open(http.MethodGet, "/v1/campaigns/"+c.ID+"/live", nil)
	if first := watching.next(t, "the first status"); first.event != "status" {
		t.Fatalf("first live event = %q, want status", first.event)
	}
	run := s.open(http.MethodPost, "/v1/campaigns/"+c.ID+"/compose", map[string]string{"brief": exampleBrief})
	run.next(t, "the run's first event")
	gate.waitEntered(t)

	stopped := make(chan error, 1)
	go func() { stopped <- s.api.Stop() }()
	waitFor(t, "the server to begin shutting down", func() bool { return strings.Contains(s.logs.String(), "http server shutting down") })

	// The hub ends the live stream on the shutdown signal. The server is
	// waiting for it and for the run, and would otherwise cut it off.
	if !watching.ended(t) {
		t.Fatalf("the live stream was not ended by the shutdown")
	}
	select {
	case err := <-stopped:
		t.Fatalf("the app stopped (%v) while a compose run was still in flight", err)
	default:
	}

	gate.open()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatalf("shutdown: %v", err)
		}
	case <-time.After(waitBudget):
		t.Fatalf("the app did not stop after the run was allowed to finish")
	}

	// The run finished and was written before the pool was closed.
	frames := run.until(t, "the end of the run", func(f frame) bool { return f.event == "done" })
	var done struct {
		End string `json:"end"`
	}
	if err := json.Unmarshal([]byte(frames[len(frames)-1].data), &done); err != nil || done.End != "proposed" {
		t.Errorf("the run ended %q (err %v), want proposed", done.End, err)
	}
	var end string
	if err := s.pool.QueryRow(t.Context(), `SELECT end_state FROM composer_runs WHERE campaign_id = $1`, c.ID).Scan(&end); err != nil || end != "proposed" {
		t.Errorf("stored run = %q (err %v), want proposed: the run must persist before the pool closes", end, err)
	}

	// Order: the server stops accepting, the runner has nothing left, the hub
	// is gone, and only then does the process release the pool.
	var order []string
	for _, rec := range s.logs.Records(t) {
		if m, ok := rec["msg"].(string); ok {
			order = append(order, m)
		}
	}
	shutting, runnerClosed, hubClosed := slices.Index(order, "http server shutting down"), slices.Index(order, "compose runner closed"), slices.Index(order, "live hub closed")
	ordered := shutting < runnerClosed && runnerClosed < hubClosed
	if shutting < 0 || runnerClosed < 0 || hubClosed < 0 || !ordered {
		t.Errorf("log order = %v; want %q, then %q, then %q", order, "http server shutting down", "compose runner closed", "live hub closed")
	}

	s.client.CloseIdleConnections()
	// Nothing that started with the api is still running: not the hub's
	// listener, not a run, not the pool or an idle connection to a service.
	if err := goleak.Find(s.beforeAPI); err != nil {
		t.Errorf("goroutines left behind by the shutdown: %v", err)
	}
}

// DEMO_SIGNIN_PREFILL reaches the sign-in: with it, the demo credentials are
// served without a session; without it the route does not exist.
func TestSignInPrefill_IsServedOnlyWhenTheFlagIsOn(t *testing.T) {
	on := newStack(t, stackOptions{env: map[string]string{"DEMO_SIGNIN_PREFILL": "true"}})
	status, hdr, body := on.callHeader(http.MethodGet, "/v1/session/demo", nil)
	if status != http.StatusOK || hdr.Get("Cache-Control") != "no-store" || !strings.Contains(string(body), `"username":"`+demoUser+`"`) {
		t.Errorf("flag on: %d %q %s, want 200, no-store and the username", status, hdr.Get("Cache-Control"), body)
	}

	off := newStack(t, stackOptions{})
	if status, _ := off.call(http.MethodGet, "/v1/session/demo", nil); status != http.StatusNotFound {
		t.Errorf("flag off: status = %d, want 404", status)
	}
}
