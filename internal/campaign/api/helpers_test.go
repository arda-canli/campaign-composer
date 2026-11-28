package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/auth"
	"github.com/arda-canli/campaign-composer/internal/campaign/api"
	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

const (
	demoUser     = "elif"
	demoPassword = "demo-password-1"
	demoName     = "Elif K."
	// Over the 32-byte minimum of the session secret.
	sessionSecret = "secret-a-0123456789-0123456789-aaaa"
)

var (
	epoch   = campaigntest.Epoch
	catalog = segment.DefaultCatalog([]string{"İstanbul", "Ankara", "İzmir"})
)

// istanbul is a valid rule; the spelling is whatever the marketer typed, which
// the API normalises to the catalog's.
func istanbul(spelling string) segment.Rule {
	return segment.Rule{Conditions: []segment.Condition{{Type: segment.TypeAttribute, Field: "city", Op: segment.OpIn, Values: []string{spelling}}}}
}

// crmAnswer is what the fake CRM says by default: a thousand people, the
// longest first name 12 characters on SMS and 14 on email. Both is 750, not the
// bound sms + email - total (700): the audience holds people with no consent.
// None of the names has a letter outside GSM-7, so an SMS keeps its encoding.
func crmAnswer(r segment.Rule) crmclient.Count {
	return crmclient.Count{
		Rule: r, Description: "the crm's own description", Total: 1000, SMS: 800, Email: 900, Both: 750,
		MaxFirstNameLen: crmclient.ChannelInts{SMS: 12, Email: 14},
		NonGSMNames:     &crmclient.ChannelInts{},
	}
}

// syncBuffer lets the handlers' goroutines write logs while a test reads them.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// fakeCRM answers Count from a script and remembers the rules it was asked.
type fakeCRM struct {
	mu    sync.Mutex
	rules []segment.Rule
	count func(segment.Rule) (crmclient.Count, error)
	// countCtx, when set, answers instead of count and sees the call's
	// context, which the funnel's deadline and concurrency tests need.
	countCtx func(context.Context, segment.Rule) (crmclient.Count, error)
}

func (f *fakeCRM) Count(ctx context.Context, r segment.Rule) (crmclient.Count, error) {
	f.mu.Lock()
	f.rules = append(f.rules, r)
	count, countCtx := f.count, f.countCtx
	f.mu.Unlock()
	switch {
	case countCtx != nil:
		return countCtx(ctx, r)
	case count != nil:
		return count(r)
	}
	return crmAnswer(r), nil
}

func (f *fakeCRM) asked() []segment.Rule {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.rules)
}

func (f *fakeCRM) script(fn func(segment.Rule) (crmclient.Count, error)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.count = fn
}

func (f *fakeCRM) scriptCtx(fn func(context.Context, segment.Rule) (crmclient.Count, error)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.countCtx = fn
}

type approveCall struct {
	ID       uuid.UUID
	Approver string
	Version  int
	SendAt   *time.Time
}

// fakeApprover records what it is asked and answers from a script. By default
// it returns the campaign as approving, which is what the real service does.
type fakeApprover struct {
	mu     sync.Mutex
	calls  []approveCall
	result func(approveCall) (domain.Campaign, error)
}

func (f *fakeApprover) Approve(_ context.Context, id uuid.UUID, approver string, version int, sendAt *time.Time) (domain.Campaign, error) {
	call := approveCall{id, approver, version, sendAt}
	f.mu.Lock()
	f.calls = append(f.calls, call)
	result := f.result
	f.mu.Unlock()
	if result == nil {
		return domain.Campaign{ID: id, Name: "approved", Brief: "b", Status: domain.StatusApproving, Version: version + 1,
			ApprovedBy: approver, ApprovedAt: &epochCopy, CreatedAt: epoch, UpdatedAt: epoch}, nil
	}
	return result(call)
}

func (f *fakeApprover) script(fn func(approveCall) (domain.Campaign, error)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.result = fn
}

func (f *fakeApprover) asked() []approveCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

var epochCopy = epoch

// spyStore wraps the real store: it counts every call, can fail a method on
// demand, and can run a hook right after GetCampaign returns, which is how a
// test makes a concurrent edit land between the API's read and its write.
type spyStore struct {
	api.Store

	mu           sync.Mutex
	calls        map[string]int
	fail         map[string]error
	afterGetOnce func()
}

func (s *spyStore) enter(method string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.calls == nil {
		s.calls = map[string]int{}
	}
	s.calls[method]++
	return s.fail[method]
}

func (s *spyStore) count(method string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[method]
}

func (s *spyStore) total() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.calls {
		n += c
	}
	return n
}

func (s *spyStore) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = map[string]int{}
}

func (s *spyStore) failWith(method string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail == nil {
		s.fail = map[string]error{}
	}
	s.fail[method] = err
}

func (s *spyStore) CreateCampaign(ctx context.Context, c domain.Campaign) error {
	if err := s.enter("CreateCampaign"); err != nil {
		return err
	}
	return s.Store.CreateCampaign(ctx, c)
}

func (s *spyStore) GetCampaign(ctx context.Context, id uuid.UUID) (domain.Campaign, error) {
	if err := s.enter("GetCampaign"); err != nil {
		return domain.Campaign{}, err
	}
	c, err := s.Store.GetCampaign(ctx, id)
	s.mu.Lock()
	hook := s.afterGetOnce
	s.afterGetOnce = nil
	s.mu.Unlock()
	if hook != nil {
		hook()
	}
	return c, err
}

func (s *spyStore) ListCampaigns(ctx context.Context, limit int, before *uuid.UUID) ([]domain.CampaignSummary, error) {
	if err := s.enter("ListCampaigns"); err != nil {
		return nil, err
	}
	return s.Store.ListCampaigns(ctx, limit, before)
}

func (s *spyStore) UpdateDraft(ctx context.Context, id uuid.UUID, version int, d domain.Draft) (domain.Campaign, error) {
	if err := s.enter("UpdateDraft"); err != nil {
		return domain.Campaign{}, err
	}
	return s.Store.UpdateDraft(ctx, id, version, d)
}

func (s *spyStore) CountsByState(ctx context.Context, campaignID uuid.UUID) (domain.Counts, error) {
	if err := s.enter("CountsByState"); err != nil {
		return nil, err
	}
	return s.Store.CountsByState(ctx, campaignID)
}

func (s *spyStore) TotalsForCampaigns(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]domain.Counts, error) {
	if err := s.enter("TotalsForCampaigns"); err != nil {
		return nil, err
	}
	return s.Store.TotalsForCampaigns(ctx, ids)
}

func (s *spyStore) GetMessage(ctx context.Context, id uuid.UUID) (domain.Message, error) {
	if err := s.enter("GetMessage"); err != nil {
		return domain.Message{}, err
	}
	return s.Store.GetMessage(ctx, id)
}

func (s *spyStore) ListMessages(ctx context.Context, campaignID uuid.UUID, channel domain.Channel, state domain.MessageState, limit int, before *uuid.UUID) ([]domain.Message, error) {
	if err := s.enter("ListMessages"); err != nil {
		return nil, err
	}
	return s.Store.ListMessages(ctx, campaignID, channel, state, limit, before)
}

func (s *spyStore) DeliveryEventsFor(ctx context.Context, messageID uuid.UUID) ([]store.DeliveryEventRecord, error) {
	if err := s.enter("DeliveryEventsFor"); err != nil {
		return nil, err
	}
	return s.Store.DeliveryEventsFor(ctx, messageID)
}

// fixture is the API on a real campaign database, behind the real session
// check, with the CRM, the approver and the probes faked. Requests carry the
// demo user's session cookie unless a test says otherwise.
type fixture struct {
	t        *testing.T
	env      campaigntest.Env
	spy      *spyStore
	crm      *fakeCRM
	approver *fakeApprover
	auth     *auth.Auth
	api      *api.API
	mux      *http.ServeMux
	reg      *prometheus.Registry
	logs     *syncBuffer
	cookie   *http.Cookie
}

type fixtureOptions struct {
	probes       []api.Probe
	probeTimeout time.Duration
	app          api.AppInfo
	stats        map[domain.Channel]api.StatsSource
	statsTimeout time.Duration
	customers    func(context.Context) (int, error)
	funnelTime   time.Duration
	sampler      api.Sampler
	// campaignStats replaces the real store as the stats reader; noRunStats
	// leaves it out, which the route answers with 503.
	campaignStats api.CampaignStatsReader
	noRunStats    bool
	// noComposeRecords leaves the proposal and runs reader out, which the two
	// routes answer with 503.
	noComposeRecords bool
	queues           api.QueueDepth
	pacer            api.PacerState
}

func newFixture(t *testing.T, mods ...func(*fixtureOptions)) *fixture {
	t.Helper()
	var fo fixtureOptions
	for _, m := range mods {
		m(&fo)
	}
	env := campaigntest.NewEnv(t)
	f := &fixture{
		t: t, env: env, spy: &spyStore{Store: env.Store}, crm: &fakeCRM{}, approver: &fakeApprover{},
		mux: http.NewServeMux(), reg: prometheus.NewRegistry(), logs: &syncBuffer{},
	}
	a, err := auth.New(auth.Options{
		Username: demoUser, Password: demoPassword, DisplayName: demoName, Secret: sessionSecret, Clock: env.Clock,
	})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	f.auth = a
	var runStats api.CampaignStatsReader = env.Store
	switch {
	case fo.noRunStats:
		runStats = nil
	case fo.campaignStats != nil:
		runStats = fo.campaignStats
	}
	var records api.ComposeRecords = env.Store
	if fo.noComposeRecords {
		records = nil
	}
	f.api, err = api.New(api.Options{
		Store: f.spy, Approver: f.approver, CRM: f.crm, Catalog: func() segment.Catalog { return catalog },
		Probes: fo.probes, ProbeTimeout: fo.probeTimeout, App: fo.app, Stats: fo.stats, StatsTimeout: fo.statsTimeout,
		CustomerCount: fo.customers, FunnelTimeout: fo.funnelTime, Sampler: fo.sampler, CampaignStats: runStats, ComposeRecords: records, Queues: fo.queues, Pacer: fo.pacer, Clock: env.Clock,
		Log:        slog.New(slog.NewJSONHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Registerer: f.reg,
	})
	if err != nil {
		t.Fatalf("api.New: %v", err)
	}
	a.Routes(f.mux)
	f.api.Routes(f.mux, a.Require)
	f.cookie = f.login()
	return f
}

func (f *fixture) login() *http.Cookie {
	f.t.Helper()
	body, err := json.Marshal(map[string]string{"username": demoUser, "password": demoPassword})
	if err != nil {
		f.t.Fatal(err)
	}
	r := httptest.NewRequestWithContext(f.t.Context(), http.MethodPost, "/v1/session", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, r)
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.CookieName {
			return c
		}
	}
	f.t.Fatalf("login set no session cookie: %d %s", rec.Code, rec.Body)
	return nil
}

// do serves one request as the signed-in user. body is sent as JSON: a string
// is sent as it is, anything else is marshalled; nil sends no body.
func (f *fixture) do(method, path string, body any, mods ...func(*http.Request)) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.serve(method, path, body, append([]func(*http.Request){func(r *http.Request) { r.AddCookie(f.cookie) }}, mods...)...)
}

// anonymous serves one request without a session.
func (f *fixture) anonymous(method, path string, body any, mods ...func(*http.Request)) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.serve(method, path, body, mods...)
}

func (f *fixture) serve(method, path string, body any, mods ...func(*http.Request)) *httptest.ResponseRecorder {
	f.t.Helper()
	var reader io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		reader = strings.NewReader(b)
	default:
		encoded, err := json.Marshal(b)
		if err != nil {
			f.t.Fatal(err)
		}
		reader = bytes.NewReader(encoded)
	}
	r := httptest.NewRequestWithContext(f.t.Context(), method, path, reader)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	for _, m := range mods {
		m(r)
	}
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, r)
	return rec
}

// seed stores a draft campaign n with the given changes. Ids sort by n.
func (f *fixture) seed(n uint, mod func(*domain.Campaign)) domain.Campaign {
	f.t.Helper()
	c := domain.Campaign{ID: campaigntest.SeqID(n), Name: "campaign " + strings.Repeat("x", int(n)), Brief: "brief of " + campaigntest.SeqID(n).String()}
	if mod != nil {
		mod(&c)
	}
	if err := f.env.Store.CreateCampaign(f.t.Context(), c); err != nil {
		f.t.Fatalf("CreateCampaign: %v", err)
	}
	got, err := f.env.Store.GetCampaign(f.t.Context(), c.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return got
}

// approveInStore moves the campaign to approving, the way approval does, so a
// test has a campaign that is no longer a draft.
func (f *fixture) approveInStore(id uuid.UUID) {
	f.t.Helper()
	err := f.env.Store.InTx(f.t.Context(), func(tx pgx.Tx) error {
		return f.env.Store.TransitionCampaign(f.t.Context(), tx, id, domain.StatusDraft, domain.StatusApproving, domain.CampaignPatch{})
	})
	if err != nil {
		f.t.Fatalf("approve in store: %v", err)
	}
}

// campaign reads the campaign straight from the database.
func (f *fixture) campaign(id uuid.UUID) domain.Campaign {
	f.t.Helper()
	c, err := f.env.Store.GetCampaign(f.t.Context(), id)
	if err != nil {
		f.t.Fatal(err)
	}
	return c
}

// problemJSON is the part of every problem document the tests read.
type problemJSON struct {
	Type   string `json:"type"`
	Title  string `json:"title"`
	Status int    `json:"status"`
	Detail string `json:"detail"`
	Code   string `json:"code"`
	Errors []struct {
		Field   string `json:"field"`
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"errors"`
	Issues     []issueJSON `json:"issues"`
	RuleIssues []issueJSON `json:"rule_issues"`
	Warnings   []struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"warnings"`
	Reason string `json:"reason"`
}

type issueJSON struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return v
}

// keysOf decodes the response as a JSON object and returns its keys, sorted:
// the shapes are the UI's contract, so tests pin them key by key.
func keysOf(t *testing.T, raw []byte) []string {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("decode %q: %v", raw, err)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func sorted(keys ...string) []string {
	slices.Sort(keys)
	return keys
}

// wantProblem asserts the status and code of a problem document and returns it.
func wantProblem(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) problemJSON {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, status, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("Content-Type = %q, want application/problem+json", ct)
	}
	p := decode[problemJSON](t, rec)
	if p.Code != code || p.Status != status {
		t.Errorf("problem code/status = %q/%d, want %q/%d", p.Code, p.Status, code, status)
	}
	return p
}

// campaignJSON is a Campaign as the UI receives it.
type campaignJSON struct {
	ID              string                    `json:"id"`
	Name            string                    `json:"name"`
	Brief           string                    `json:"brief"`
	Status          string                    `json:"status"`
	Version         int                       `json:"version"`
	Rule            *segment.Rule             `json:"rule"`
	RuleDescription string                    `json:"rule_description"`
	SMSBody         string                    `json:"sms_body"`
	EmailSubject    string                    `json:"email_subject"`
	EmailBody       string                    `json:"email_body"`
	Channels        []string                  `json:"channels"`
	Audience        *domain.Audience          `json:"audience"`
	ApprovedBy      *string                   `json:"approved_by"`
	ApprovedAt      *string                   `json:"approved_at"`
	SendAt          *string                   `json:"send_at"`
	MaterializedAt  *string                   `json:"materialized_at"`
	CompletedAt     *string                   `json:"completed_at"`
	FailureReason   *string                   `json:"failure_reason"`
	CreatedAt       string                    `json:"created_at"`
	UpdatedAt       string                    `json:"updated_at"`
	Counts          map[string]map[string]int `json:"counts"`
	Composing       bool                      `json:"composing"`
	Language        *string                   `json:"language"`
	AltCopy         *domain.AltCopy           `json:"alt_copy"`
}

// campaignKeys are the keys of a Campaign, as the task spec lists them.
var campaignKeys = sorted("id", "name", "brief", "status", "version", "rule", "rule_description", "sms_body", "email_subject",
	"email_body", "channels", "audience", "approved_by", "approved_at", "send_at", "materialized_at", "completed_at", "failure_reason",
	"created_at", "updated_at", "counts", "composing", "pending_question", "language", "alt_copy", "scheduled_audience")

// stateNames are the seven states of a message, as JSON keys of counts.
var stateNames = []string{"queued", "sending", "accepted", "delivered", "undelivered", "failed", "skipped"}

func rfc3339(t time.Time) string { return t.UTC().Format(time.RFC3339) }
