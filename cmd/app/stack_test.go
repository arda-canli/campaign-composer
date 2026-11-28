package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/goleak"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/crm/apitest"
	"github.com/arda-canli/campaign-composer/internal/crm/crmtest"
	messaging "github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres/pgtest"
	"github.com/arda-canli/campaign-composer/internal/platform/service/servicetest"
	"github.com/arda-canli/campaign-composer/internal/provider"
	"github.com/arda-canli/campaign-composer/internal/provider/providertest"
)

// The stack is the product in one process, the way compose runs it: the real
// crm API on its own database, the real sms and email service handlers on theirs,
// and the app (the api role, and a worker role when asked) on the campaign
// database, all over real HTTP. Only the processes are folded into the test.
const (
	smsToken   = "sms-service-token-0123456789"
	emailToken = "email-service-token-0123456789"

	// These are servicesEnv's callback secrets: the provider fakes sign with
	// them, so the app's verification is the real one.
	smsCallbackSecret   = "sms-callback-secret-0123456789-abcd"
	emailCallbackSecret = "email-callback-secret-0123456789-abc"

	demoUser     = "elif"
	demoPassword = "demo-password-1"
	demoName     = "Elif K."

	// waitBudget bounds every wait for something the stack does by itself. A
	// healthy run of the whole flow takes a few seconds.
	waitBudget = 90 * time.Second

	exampleBrief = "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."
)

// cartAbandoner is a customer the example brief reaches: in İstanbul, a cart add
// five days before the crm's "now" and no purchase, consenting on both channels.
func cartAbandoner(key, first string) crmtest.Customer {
	return crmtest.Customer{
		Key: key, First: first, City: "İstanbul",
		Events:   []crmtest.Event{{Type: "cart_add", At: crmtest.Now().Add(-5 * crmtest.Days(1))}},
		Consents: map[string]bool{"sms": true, "email": true},
	}
}

// bystanders are customers it does not: another city, and one who bought.
func bystanders() []crmtest.Customer {
	return []crmtest.Customer{
		{Key: "ankara", First: "Ece", City: "Ankara", Events: []crmtest.Event{{Type: "cart_add", At: crmtest.Now().Add(-2 * crmtest.Days(1))}},
			Consents: map[string]bool{"sms": true, "email": true}},
		{Key: "buyer", First: "Fatih", City: "İstanbul",
			Events: []crmtest.Event{
				{Type: "cart_add", At: crmtest.Now().Add(-6 * crmtest.Days(1))},
				{Type: "purchase", At: crmtest.Now().Add(-5 * crmtest.Days(1)), Amount: 250},
			},
			Consents: map[string]bool{"sms": true, "email": true}},
	}
}

type stackOptions struct {
	customers []crmtest.Customer
	// llm replaces the demo LLM the api would use.
	llm llm.LLM
	// worker also starts a worker-role app and the two services' delivery
	// lifecycles, which call the api back.
	worker bool
	// env is added to the api's environment (and wins over the defaults).
	env map[string]string
	// catalog replaces the catalog cache's seams.
	catalog func(*catalogOptions)
}

type stack struct {
	t          *testing.T
	crm        *apitest.Server
	sms, email *providertest.Server
	pool       *pgxpool.Pool
	dbURL      string
	api        *servicetest.Instance
	// beforeAPI is what was running just before the api started, for a test
	// that checks the api left nothing behind.
	beforeAPI  goleak.Option
	logs       *servicetest.Buffer // the api's
	workerLogs *servicetest.Buffer
	client     *http.Client
}

func newStack(t *testing.T, o stackOptions) *stack {
	t.Helper()
	s := &stack{t: t, logs: &servicetest.Buffer{}, workerLogs: &servicetest.Buffer{}}
	// The cause of a failed stack test is usually in what the processes
	// logged. Registered first, so it runs after the processes have stopped
	// and their last lines are in.
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("--- api logs ---\n%s\n--- worker logs ---\n%s", s.logs.String(), s.workerLogs.String())
		}
	})

	s.crm = apitest.Start(t, apitest.Options{Customers: o.customers})
	// Faults and latency off, a high rate limit: the stack is about wiring,
	// and the mock's own behaviour has its own tests.
	mock := &provider.MockOptions{RateLimit: 100_000}
	planner := &provider.Planner{Seed: 1, UndeliveredRate: 0}
	s.sms = providertest.Start(t, providertest.Options{Channel: messaging.ChannelSMS, Token: smsToken, Mock: mock, Planner: planner})
	s.email = providertest.Start(t, providertest.Options{Channel: messaging.ChannelEmail, Token: emailToken, Mock: mock, Planner: planner})

	s.dbURL, s.pool = pgtest.New(t)
	env := map[string]string{
		"CRM_URL": s.crm.URL, "CRM_API_TOKEN": s.crm.Token,
		"SMS_SERVICE_URL": s.sms.URL, "SMS_SERVICE_TOKEN": smsToken,
		"EMAIL_SERVICE_URL": s.email.URL, "EMAIL_SERVICE_TOKEN": emailToken,
	}
	for k, v := range o.env {
		env[k] = v
	}
	ov := overrides{LLM: o.llm, Catalog: o.catalog}
	s.beforeAPI = goleak.IgnoreCurrent()
	s.api = startOnOverriding(t, s.dbURL, "api", []string{"api"}, s.logs, env, ov)

	if o.worker {
		s.startLifecycle(messaging.ChannelSMS, s.sms, smsCallbackSecret)
		s.startLifecycle(messaging.ChannelEmail, s.email, emailCallbackSecret)
		workerEnv := map[string]string{
			"COMPLETER_INTERVAL": "1s",
			// The reconciler recovers messages whose callback was lost, which
			// would quietly complete a campaign whose callbacks never arrived:
			// a test of the callback path must see the callbacks do it. The
			// service fakes' clock is a day behind, so every message looks
			// long overdue to it, and only a long interval keeps it quiet.
			"RECONCILE_INTERVAL": "1h", "RECONCILE_STUCK_AFTER": "1h",
			"CRM_URL": s.crm.URL, "CRM_API_TOKEN": s.crm.Token,
			"SMS_SERVICE_URL": s.sms.URL, "SMS_SERVICE_TOKEN": smsToken,
			"EMAIL_SERVICE_URL": s.email.URL, "EMAIL_SERVICE_TOKEN": emailToken,
		}
		startOn(t, s.dbURL, "worker", []string{"worker"}, s.workerLogs, workerEnv)
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	s.client = &http.Client{Jar: jar, Transport: &http.Transport{}}
	t.Cleanup(s.client.CloseIdleConnections)
	return s
}

// startLifecycle plays one service's mock delivery: it moves accepted messages
// to their final status and posts the signed callbacks to the api, which is the
// path a real service's webhooks take.
func (s *stack) startLifecycle(ch messaging.Channel, srv *providertest.Server, secret string) {
	s.t.Helper()
	store := provider.NewPostgresStore(srv.Pool)
	metrics := provider.NewLifecycleMetrics(srv.Registry, ch)
	// The real clock: the app checks a callback's signed time against it, and
	// the service fake's own clock is a fixed day.
	advancer, err := provider.NewAdvancer(provider.AdvancerOptions{Channel: ch, Store: store, Clock: clock.Real{}, Batch: 100, Metrics: metrics})
	if err != nil {
		s.t.Fatal(err)
	}
	dispatcher, err := provider.NewDispatcher(provider.DispatcherOptions{
		Channel: ch, Store: store, Clock: clock.Real{}, URL: s.api.URL("api") + "/internal/delivery-events/" + string(ch),
		Secret: config.Secret(secret), Policy: provider.DefaultCallbackPolicy(), Workers: 4, Timeout: 5 * time.Second,
		Lease: 30 * time.Second, MaxAttempts: 5, Metrics: metrics,
	})
	if err != nil {
		s.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(s.t.Context())
	var wg sync.WaitGroup
	for _, loop := range []func(context.Context, time.Duration) error{advancer.Run, dispatcher.Run} {
		wg.Go(func() {
			if err := loop(ctx, 10*time.Millisecond); err != nil {
				s.t.Errorf("%s lifecycle: %v", ch, err)
			}
		})
	}
	// Registered after the service's own cleanups, so it runs before them: the
	// loops stop before the database goes.
	s.t.Cleanup(func() {
		cancel()
		wg.Wait()
	})
}

func (s *stack) url(path string) string { return s.api.URL("api") + path }

// call performs one request on the api as the signed-in user. A body that is a
// string is sent as it is, anything else as JSON; nil sends none.
func (s *stack) call(method, path string, body any) (int, []byte) {
	s.t.Helper()
	status, _, b := s.callHeader(method, path, body)
	return status, b
}

func (s *stack) callHeader(method, path string, body any) (int, http.Header, []byte) {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(s.t.Context(), 30*time.Second)
	defer cancel()
	req := s.request(ctx, method, path, body)
	resp, err := s.client.Do(req)
	if err != nil {
		s.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		s.t.Fatalf("%s %s: reading the answer: %v", method, path, err)
	}
	return resp.StatusCode, resp.Header, b
}

func (s *stack) request(ctx context.Context, method, path string, body any) *http.Request {
	s.t.Helper()
	var reader io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		reader = strings.NewReader(b)
	default:
		encoded, err := json.Marshal(b)
		if err != nil {
			s.t.Fatal(err)
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.url(path), reader)
	if err != nil {
		s.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}

// getJSON reads one resource, which must answer 200.
func getJSON[T any](s *stack, path string) T {
	s.t.Helper()
	status, body := s.call(http.MethodGet, path, nil)
	if status != http.StatusOK {
		s.t.Fatalf("GET %s = %d: %s", path, status, body)
	}
	var v T
	if err := json.Unmarshal(body, &v); err != nil {
		s.t.Fatalf("GET %s: not the expected JSON: %v\n%s", path, err, body)
	}
	return v
}

func (s *stack) login() {
	s.t.Helper()
	status, body := s.call(http.MethodPost, "/v1/session", map[string]string{"username": demoUser, "password": demoPassword})
	if status != http.StatusOK {
		s.t.Fatalf("login = %d: %s", status, body)
	}
}

// campaignView is the part of a campaign the stack's tests read.
type campaignView struct {
	ID        string `json:"id"`
	Status    string `json:"status"`
	Version   int    `json:"version"`
	Composing bool   `json:"composing"`
	Rule      *struct {
		Conditions []json.RawMessage `json:"conditions"`
	} `json:"rule"`
	SMSBody      string   `json:"sms_body"`
	EmailSubject string   `json:"email_subject"`
	EmailBody    string   `json:"email_body"`
	Channels     []string `json:"channels"`
	Audience     *struct {
		Total int `json:"total"`
		SMS   int `json:"sms"`
		Email int `json:"email"`
	} `json:"audience"`
	ApprovedBy    *string                   `json:"approved_by"`
	FailureReason *string                   `json:"failure_reason"`
	Counts        map[string]map[string]int `json:"counts"`
}

func (s *stack) createCampaign(brief string) campaignView {
	s.t.Helper()
	status, body := s.call(http.MethodPost, "/v1/campaigns", map[string]string{"brief": brief})
	if status != http.StatusCreated {
		s.t.Fatalf("create campaign = %d: %s", status, body)
	}
	var c campaignView
	if err := json.Unmarshal(body, &c); err != nil {
		s.t.Fatalf("create campaign: %v\n%s", err, body)
	}
	return c
}

// frame is one event of a server-sent event stream.
type frame struct{ event, data string }

// eventStream is a client reading an event stream in the background.
type eventStream struct {
	frames chan frame
}

// open starts a request whose answer is an event stream and reads it until it
// ends or the test does.
func (s *stack) open(method, path string, body any) *eventStream {
	s.t.Helper()
	req := s.request(s.t.Context(), method, path, body)
	resp, err := s.client.Do(req)
	if err != nil {
		s.t.Fatalf("%s %s: %v", method, path, err)
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		s.t.Fatalf("%s %s = %d: %s", method, path, resp.StatusCode, b)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		_ = resp.Body.Close()
		s.t.Fatalf("%s %s answered %q, want an event stream", method, path, ct)
	}
	st := &eventStream{frames: make(chan frame, 1024)}
	// Closed when the test ends too, which also ends a reader a test stopped
	// caring about.
	s.t.Cleanup(func() { _ = resp.Body.Close() })
	go func() {
		defer close(st.frames)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		var cur frame
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == "":
				if cur != (frame{}) {
					st.frames <- cur
				}
				cur = frame{}
			case strings.HasPrefix(line, "event:"):
				cur.event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			case strings.HasPrefix(line, "data:"):
				cur.data = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			}
		}
	}()
	return st
}

// next returns the next event, or fails when the stream ends or stalls.
func (e *eventStream) next(t *testing.T, what string) frame {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), waitBudget)
	defer cancel()
	return e.nextBefore(ctx, t, what)
}

func (e *eventStream) nextBefore(ctx context.Context, t *testing.T, what string) frame {
	t.Helper()
	select {
	case f, ok := <-e.frames:
		if !ok {
			t.Fatalf("the stream ended while waiting for %s", what)
		}
		return f
	case <-ctx.Done():
		t.Fatalf("no event arrived in time while waiting for %s", what)
		return frame{}
	}
}

// until reads events until one satisfies done, and returns every event read
// including that one. It fails if the stream ends first, or if the whole wait
// takes longer than the budget: a live stream keeps sending heartbeats, so
// "something arrived" is not progress.
func (e *eventStream) until(t *testing.T, what string, done func(frame) bool) []frame {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), waitBudget)
	defer cancel()
	var got []frame
	for {
		f := e.nextBefore(ctx, t, what)
		got = append(got, f)
		if done(f) {
			return got
		}
	}
}

// ended waits for the stream to end and reports whether it did before the
// budget ran out.
func (e *eventStream) ended(t *testing.T) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), waitBudget)
	defer cancel()
	for {
		select {
		case _, ok := <-e.frames:
			if !ok {
				return true
			}
		case <-ctx.Done():
			return false
		}
	}
}

// events lists the event names of frames, for failure messages.
func events(frames []frame) []string {
	out := make([]string, len(frames))
	for i, f := range frames {
		out[i] = f.event
	}
	return out
}

// gatedLLM holds the first model call of a run until the test lets it go, so a
// test can look at the system while a compose run is in flight, and then lets
// the run finish normally (a run that is only ever cancelled is a slow test).
type gatedLLM struct {
	inner   llm.LLM
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func newGatedLLM(t *testing.T, inner llm.LLM) *gatedLLM {
	g := &gatedLLM{inner: inner, entered: make(chan struct{}, 16), release: make(chan struct{})}
	// A test that fails while the run is held must not leave it held.
	t.Cleanup(g.open)
	return g
}

func (g *gatedLLM) open() { g.once.Do(func() { close(g.release) }) }

func (g *gatedLLM) Turn(ctx context.Context, req llm.TurnRequest, onDelta func(llm.Delta)) (llm.Turn, error) {
	select {
	case g.entered <- struct{}{}:
	default:
	}
	select {
	case <-g.release:
	case <-ctx.Done():
		return llm.Turn{}, ctx.Err()
	}
	return g.inner.Turn(ctx, req, onDelta)
}

// waitEntered blocks until a run has reached the model.
func (g *gatedLLM) waitEntered(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), waitBudget)
	defer cancel()
	select {
	case <-g.entered:
	case <-ctx.Done():
		t.Fatal("the compose run never reached the model")
	}
}
