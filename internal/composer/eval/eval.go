// Package eval is the mini-eval of the composer: how the project answers "how
// do you verify AI output". It runs real briefs through the real engine, the
// real runner and a real CRM (the production handler chain over a seeded
// database) and checks what the model produced against what each brief asked
// for: the city, the day window, the events, the channels, the language and
// the limits of C1 after personalisation.
//
// The model is whatever [llm.LLM] it is given. The test of this package gives
// it a scripted one, so the harness is proven in make test; the live eval
// (build tag live) gives it the Anthropic client with the user's key, which
// costs money and is never part of make test.
//
// Besides the quality of each answer it checks, on every turn, what no model
// can excuse: the API reported no input_transformations (so our history never
// drifted), cache reads started on the second turn of a conversation (so the
// frozen prefix really caches), and the conversation stored in Postgres is
// byte-identical to what the client returned.
package eval

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/auth"
	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/composer"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/runner"
	"github.com/arda-canli/campaign-composer/internal/crm/apitest"
	"github.com/arda-canli/campaign-composer/internal/crm/seed"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// Prices are what a token costs, for the estimate printed with the results.
// They are configuration, not knowledge of this package: a model's prices
// change, and the cache multipliers depend on the TTL in use.
type Prices struct {
	// InputPerMTok and OutputPerMTok are USD per million uncached input
	// tokens and per million output tokens (thinking included).
	InputPerMTok, OutputPerMTok float64
	// CacheReadMult and CacheWriteMult multiply the input price for tokens
	// read from and written to the cache.
	CacheReadMult, CacheWriteMult float64
}

// DefaultPrices are claude-opus-5-5 with the 1-hour cache the client uses:
// $4 and $20 per MTok, reads at 0.05x and 1-hour writes at 2x the input price
// (the claude-api skill, shared/prompt-caching.md and models.md, 2026-10).
func DefaultPrices() Prices {
	return Prices{InputPerMTok: 4, OutputPerMTok: 20, CacheReadMult: 0.05, CacheWriteMult: 2}
}

// Cost is the estimated price of u in USD.
func (p Prices) Cost(u llm.Usage) float64 {
	const mtok = 1_000_000
	return (float64(u.InputTokens)*p.InputPerMTok +
		float64(u.OutputTokens)*p.OutputPerMTok +
		float64(u.CacheReadTokens)*p.InputPerMTok*p.CacheReadMult +
		float64(u.CacheWriteTokens)*p.InputPerMTok*p.CacheWriteMult) / mtok
}

// EventExpect is an event condition a rule must contain.
type EventExpect struct {
	Event string // cart_add, purchase or product_view
	Op    string // segment.OpOccurredWithinDays or segment.OpNotOccurredWithinDays
}

// Expect is what a brief asks for, checked on the proposal the engine
// validated.
type Expect struct {
	// City is the one city the audience must be limited to; "" for none.
	City string
	// Days is the window every event condition must use; 0 leaves it open.
	Days int
	// Events are the event conditions the rule must contain.
	Events []EventExpect
	// Channels is exactly the channels the proposal must use.
	Channels []string
	// Language is "tr" or "en", the language of the brief. The copy's language
	// follows the audience (Turkish when Turkish speakers are reached, D-024),
	// and this is expected only when the count shows no languages.
	Language string
}

// Case is one brief of the eval.
type Case struct {
	Name  string
	Brief string
	Want  Expect
	// Refine, when set, is sent as a second run on the same campaign. It
	// reads the conversation back from Postgres and replays it, which one run
	// alone never exercises. The refined proposal must still meet Want.
	Refine string
}

// DefaultCases are the five briefs of the live eval: three Turkish, the example's
// own among them, and two English.
func DefaultCases() []Case {
	cartNoBuy := []EventExpect{
		{Event: "cart_add", Op: segment.OpOccurredWithinDays},
		{Event: "purchase", Op: segment.OpNotOccurredWithinDays},
	}
	both := []string{"sms", "email"}
	return []Case{
		{
			Name:   "example brief (tr)",
			Brief:  "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun.",
			Want:   Expect{City: "İstanbul", Days: 30, Events: cartNoBuy, Channels: both, Language: "tr"},
			Refine: "SMS'i biraz daha kısa yap ve indirimi vurgula.",
		},
		{
			Name:  "thanks by SMS (tr)",
			Brief: "Son 14 günde alışveriş yapan Ankara'daki müşterilere teşekkür etmek için sadece SMS gönder. Kısa ve samimi olsun.",
			Want: Expect{City: "Ankara", Days: 14, Events: []EventExpect{{Event: "purchase", Op: segment.OpOccurredWithinDays}},
				Channels: []string{"sms"}, Language: "tr"},
		},
		{
			Name:  "new season by email (tr)",
			Brief: "İzmir'de son 7 günde ürün sayfalarına bakıp sepete eklemeyen müşterilere yeni sezon koleksiyonunu duyuran bir e-posta hazırla, SMS gönderme.",
			Want: Expect{City: "İzmir", Days: 7, Events: []EventExpect{
				{Event: "product_view", Op: segment.OpOccurredWithinDays},
				{Event: "cart_add", Op: segment.OpNotOccurredWithinDays},
			}, Channels: []string{"email"}, Language: "tr"},
		},
		{
			Name:  "cart reminder (en)",
			Brief: "Remind customers in Istanbul who added something to their cart in the last 30 days and did not buy about it, with a 15% discount. Friendly and short, both SMS and email.",
			Want:  Expect{City: "İstanbul", Days: 30, Events: cartNoBuy, Channels: both, Language: "en"},
		},
		{
			Name:  "thank-you email (en)",
			Brief: "Email customers in Bursa who bought something in the last 60 days to thank them. No SMS.",
			Want: Expect{City: "Bursa", Days: 60, Events: []EventExpect{{Event: "purchase", Op: segment.OpOccurredWithinDays}},
				Channels: []string{"email"}, Language: "en"},
		},
	}
}

// Check is one expectation and whether it held.
type Check struct {
	Name   string
	OK     bool
	Detail string
}

// CaseResult is how one brief went.
type CaseResult struct {
	Case   Case
	Ended  composer.End
	Checks []Check
	// RefineChecks are the checks of the refined proposal, when there is one.
	RefineChecks []Check
	Turns        int // model calls over every run of the case
	Repairs      int
	Usage        llm.Usage
	Cost         float64
	Failure      string
}

// Passed says whether every expectation of the case held.
func (c CaseResult) Passed() bool {
	if c.Ended != composer.EndProposed {
		return false
	}
	for _, ch := range append(slices.Clone(c.Checks), c.RefineChecks...) {
		if !ch.OK {
			return false
		}
	}
	return true
}

// Report is the result of a whole eval.
type Report struct {
	Cases []CaseResult
	// Hygiene are the checks of what no model excuses; any failure is a bug of
	// ours.
	Hygiene []Check
	Prices  Prices
}

// Passed counts the cases whose every expectation held.
func (r Report) Passed() int {
	n := 0
	for _, c := range r.Cases {
		if c.Passed() {
			n++
		}
	}
	return n
}

// HygieneOK says whether every hygiene check held.
func (r Report) HygieneOK() bool {
	for _, h := range r.Hygiene {
		if !h.OK {
			return false
		}
	}
	return true
}

// TotalCost is the estimated cost of the whole eval in USD.
func (r Report) TotalCost() float64 {
	var sum float64
	for _, c := range r.Cases {
		sum += c.Cost
	}
	return sum
}

// Table renders the report: one row per case, what failed under it, the
// hygiene checks, and the totals.
func (r Report) Table() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%-26s %-9s %5s %7s %8s %8s %9s %9s %8s\n",
		"case", "result", "turns", "repairs", "input", "output", "cache-rd", "cache-wr", "cost")
	for _, c := range r.Cases {
		verdict := "PASS"
		if !c.Passed() {
			verdict = "FAIL"
		}
		fmt.Fprintf(&b, "%-26s %-9s %5d %7d %8d %8d %9d %9d %8s\n",
			c.Case.Name, verdict, c.Turns, c.Repairs,
			c.Usage.InputTokens, c.Usage.OutputTokens, c.Usage.CacheReadTokens, c.Usage.CacheWriteTokens, fmt.Sprintf("$%.3f", c.Cost))
		if c.Failure != "" {
			fmt.Fprintf(&b, "    run: %s\n", c.Failure)
		}
		for _, ch := range append(slices.Clone(c.Checks), c.RefineChecks...) {
			if !ch.OK {
				fmt.Fprintf(&b, "    x %s: %s\n", ch.Name, ch.Detail)
			}
		}
	}
	fmt.Fprintf(&b, "\nhygiene (every turn, no model to blame):\n")
	for _, h := range r.Hygiene {
		mark := "ok"
		if !h.OK {
			mark = "FAILED"
		}
		fmt.Fprintf(&b, "  %-7s %s", mark, h.Name)
		if h.Detail != "" {
			fmt.Fprintf(&b, ": %s", h.Detail)
		}
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "\nbriefs passed %d of %d; estimated cost $%.3f (input $%.2f/MTok, output $%.2f/MTok, cache read x%.2f, write x%.2f)\n",
		r.Passed(), len(r.Cases), r.TotalCost(), r.Prices.InputPerMTok, r.Prices.OutputPerMTok, r.Prices.CacheReadMult, r.Prices.CacheWriteMult)
	return b.String()
}

// Options configures [Run].
type Options struct {
	// LLM is the model under test.
	LLM llm.LLM
	// Model and Effort are for the engine's fingerprint and logs; the LLM owns
	// the model it calls.
	Model, Effort string
	Prices        Prices
	Cases         []Case
	// Customers is the size of the seeded CRM; 3000 when zero.
	Customers int
}

// Tap sits in front of an LLM and keeps every finished turn, labelled with
// the case that was running, so that the checks that apply to each turn of a
// conversation can be made afterwards.
type Tap struct {
	inner llm.LLM

	mu    sync.Mutex
	label string
	turns []TappedTurn
}

// TappedTurn is one model turn seen by a [Tap].
type TappedTurn struct {
	Case string
	// N counts the turns of the example's conversation, from 1.
	N    int
	Turn llm.Turn
}

// NewTap wraps inner.
func NewTap(inner llm.LLM) *Tap { return &Tap{inner: inner} }

// Begin labels the turns that follow.
func (t *Tap) Begin(label string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.label = label
}

// Turn implements [llm.LLM].
func (t *Tap) Turn(ctx context.Context, req llm.TurnRequest, onDelta func(llm.Delta)) (llm.Turn, error) {
	turn, err := t.inner.Turn(ctx, req, onDelta)
	if err != nil {
		return turn, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	n := 1
	for _, prev := range t.turns {
		if prev.Case == t.label {
			n++
		}
	}
	t.turns = append(t.turns, TappedTurn{Case: t.label, N: n, Turn: turn})
	return turn, nil
}

// Turns returns what was seen so far for one case, in order.
func (t *Tap) Turns(label string) []TappedTurn {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []TappedTurn
	for _, tt := range t.turns {
		if tt.Case == label {
			out = append(out, tt)
		}
	}
	return out
}

const (
	evalUser     = "eval"
	evalPassword = "eval-password-0123456789"
	evalSecret   = "eval-session-secret-0123456789-0123456789"
	waitBudget   = 4 * time.Minute
)

// Run runs the cases and returns the report. It starts its own CRM (the real
// API over a seeded database) and campaign database, so it needs the test
// Postgres, and it only reports: judging the pass rate is the caller's.
func Run(t testing.TB, o Options) Report {
	t.Helper()
	if o.Customers == 0 {
		o.Customers = 3000
	}
	if o.Prices == (Prices{}) {
		o.Prices = DefaultPrices()
	}
	ctx, cancel := context.WithTimeout(t.Context(), waitBudget*time.Duration(len(o.Cases)+1))
	defer cancel()

	crm := apitest.Start(t, apitest.Options{})
	// The seed is dated to the CRM's own clock, so that "the last 30 days" of a
	// brief reaches the customers the seed made.
	if _, err := seed.Load(ctx, crm.Pool, seed.Options{Customers: o.Customers, Now: crm.Clock.Now()}, seed.WithReset()); err != nil {
		t.Fatalf("eval: seeding the CRM: %v", err)
	}
	if err := crm.API.RefreshCatalog(ctx); err != nil {
		t.Fatalf("eval: refreshing the catalog: %v", err)
	}
	client, err := crmclient.New(crmclient.Options{BaseURL: crm.URL, Token: config.Secret(crm.Token)})
	if err != nil {
		t.Fatalf("eval: crm client: %v", err)
	}
	schema, err := client.Schema(ctx)
	if err != nil {
		t.Fatalf("eval: the CRM's schema: %v", err)
	}

	env := campaigntest.NewEnv(t)
	env.Clock.Set(crm.Clock.Now())
	tap := NewTap(o.LLM)
	engine, err := composer.NewEngine(composer.Options{
		LLM: tap, CRM: client, Catalog: schema.Catalog, Model: o.Model, Effort: o.Effort,
		Clock: env.Clock, Registerer: prometheus.NewRegistry(),
	})
	if err != nil {
		t.Fatalf("eval: engine: %v", err)
	}
	run, err := runner.New(runner.Options{
		Engine: engine, Store: env.Store, Clock: env.Clock, Model: o.Model,
		Location:      time.FixedZone("Europe/Istanbul", 3*3600),
		CustomerCount: func(context.Context) (int, error) { return schema.Customers, nil },
		Registerer:    prometheus.NewRegistry(),
	})
	if err != nil {
		t.Fatalf("eval: runner: %v", err)
	}
	t.Cleanup(func() {
		stopped, stop := context.WithCancel(context.Background())
		stop()
		_ = run.Close(stopped)
	})
	h := newHarness(t, run)

	rep := Report{Prices: o.Prices}
	for i, c := range o.Cases {
		id := campaigntest.SeqID(uint(i + 1))
		if err := env.Store.CreateCampaign(ctx, domain.Campaign{ID: id, Name: "Eval " + c.Name, Brief: c.Brief}); err != nil {
			t.Fatalf("eval: creating a campaign: %v", err)
		}
		tap.Begin(c.Name)
		rep.Cases = append(rep.Cases, h.runCase(c, id, tap, o.Prices))
		rep.Hygiene = append(rep.Hygiene, hygiene(ctx, c, id, tap, env)...)
	}
	return rep
}

// harness drives the compose endpoint of a runner over real HTTP, signed in
// like the browser.
type harness struct {
	t      testing.TB
	server *httptest.Server
	client *http.Client
}

func newHarness(t testing.TB, r *runner.Runner) *harness {
	t.Helper()
	a, err := auth.New(auth.Options{Username: evalUser, Password: config.Secret(evalPassword), Secret: config.Secret(evalSecret)})
	if err != nil {
		t.Fatalf("eval: auth: %v", err)
	}
	mux := http.NewServeMux()
	a.Routes(mux)
	mux.Handle(runner.RoutePattern, a.Require(r.Handler()))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, server: srv, client: &http.Client{Jar: jar}}
	h.post("/v1/session", fmt.Sprintf(`{"username":%q,"password":%q}`, evalUser, evalPassword), nil)
	return h
}

func (h *harness) post(path, body string, sink func(io.Reader)) {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(h.t.Context(), waitBudget)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.server.URL+path, strings.NewReader(body))
	if err != nil {
		h.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.client.Do(req)
	if err != nil {
		h.t.Fatalf("eval: POST %s: %v", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		h.t.Fatalf("eval: POST %s = %d: %s", path, resp.StatusCode, b)
	}
	if sink != nil {
		sink(resp.Body)
	}
}

// outcome is what a compose stream said.
type outcome struct {
	end      composer.End
	proposal *proposalView
	failure  string
	repairs  int
}

// proposalView is the part of the proposal event the checks read.
type proposalView struct {
	Rule         segment.Rule `json:"rule"`
	Channels     []string     `json:"channels"`
	Language     string       `json:"language"`
	SMSBody      string       `json:"sms_body"`
	EmailSubject string       `json:"email_subject"`
	AltLanguage  string       `json:"alt_language"`
	AltSMSBody   string       `json:"alt_sms_body"`
	AltSubject   string       `json:"alt_email_subject"`
	AltBody      string       `json:"alt_email_body"`
	Count        struct {
		Languages []struct {
			Language string `json:"language"`
			SMS      int    `json:"sms"`
			Email    int    `json:"email"`
		} `json:"languages"`
		Total           int `json:"total"`
		MaxFirstNameLen struct {
			SMS   int `json:"sms"`
			Email int `json:"email"`
		} `json:"max_first_name_len"`
	} `json:"count"`
}

// compose sends one request to the compose endpoint of a campaign and reads
// its event stream to the end.
func (h *harness) compose(id uuid.UUID, body string) outcome {
	h.t.Helper()
	var out outcome
	h.post("/v1/campaigns/"+id.String()+"/compose", body, func(r io.Reader) {
		for _, f := range frames(r) {
			switch f.event {
			case composer.EventProposal:
				var p proposalView
				if err := json.Unmarshal([]byte(f.data), &p); err != nil {
					h.t.Fatalf("eval: a proposal event that does not decode: %v\n%s", err, f.data)
				}
				out.proposal = &p
			case composer.EventValidation:
				var v composer.ValidationEvent
				if err := json.Unmarshal([]byte(f.data), &v); err == nil && !v.OK {
					out.repairs = max(out.repairs, v.Repair)
				}
			case composer.EventError:
				var e composer.ErrorEvent
				_ = json.Unmarshal([]byte(f.data), &e)
				out.failure = e.Code + ": " + e.Message
			case composer.EventDone:
				var d composer.DoneEvent
				_ = json.Unmarshal([]byte(f.data), &d)
				out.end = d.End
			}
		}
	})
	return out
}

type frame struct{ event, data string }

// frames reads server-sent events, ignoring the comments that keep a stream
// alive.
func frames(r io.Reader) []frame {
	var out []frame
	var cur frame
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if cur.event != "" {
				out = append(out, cur)
			}
			cur = frame{}
		case strings.HasPrefix(line, "event: "):
			cur.event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			cur.data += strings.TrimPrefix(line, "data: ")
		}
	}
	return out
}

func (h *harness) runCase(c Case, id uuid.UUID, tap *Tap, prices Prices) CaseResult {
	h.t.Helper()
	res := CaseResult{Case: c}

	first := h.compose(id, jsonBody("brief", c.Brief))
	res.Ended, res.Failure, res.Repairs = first.end, first.failure, first.repairs
	if first.proposal != nil {
		res.Checks = check(c.Want, *first.proposal)
	}

	if c.Refine != "" && first.end == composer.EndProposed {
		second := h.compose(id, jsonBody("message", c.Refine))
		res.Repairs += second.repairs
		if second.end != composer.EndProposed || second.proposal == nil {
			res.Ended, res.Failure = second.end, "the refine: "+second.failure
		} else {
			res.RefineChecks = check(c.Want, *second.proposal)
			for i := range res.RefineChecks {
				res.RefineChecks[i].Name = "refine: " + res.RefineChecks[i].Name
			}
		}
	}

	for _, tt := range tap.Turns(c.Name) {
		res.Turns++
		res.Usage.InputTokens += tt.Turn.Usage.InputTokens
		res.Usage.OutputTokens += tt.Turn.Usage.OutputTokens
		res.Usage.CacheReadTokens += tt.Turn.Usage.CacheReadTokens
		res.Usage.CacheWriteTokens += tt.Turn.Usage.CacheWriteTokens
	}
	res.Cost = prices.Cost(res.Usage)
	return res
}

func jsonBody(field, text string) string {
	b, _ := json.Marshal(map[string]string{field: text})
	return string(b)
}

// check compares a proposal with what its brief asked for.
func check(want Expect, p proposalView) []Check {
	var out []Check
	add := func(name string, ok bool, detail string, args ...any) {
		out = append(out, Check{Name: name, OK: ok, Detail: fmt.Sprintf(detail, args...)})
	}

	add("the audience is not empty", p.Count.Total > 0, "the rule reaches %d people", p.Count.Total)

	if want.City != "" {
		var cities []string
		for _, c := range p.Rule.Conditions {
			if c.Type == segment.TypeAttribute && c.Field == "city" && c.Op == segment.OpIn {
				cities = append(cities, c.Values...)
			}
		}
		add("city", slices.Equal(cities, []string{want.City}), "want the one city %q, the rule has %q", want.City, cities)
	}
	for _, ev := range want.Events {
		var found *segment.Condition
		for i, c := range p.Rule.Conditions {
			if c.Type == segment.TypeEvent && c.Event == ev.Event && c.Op == ev.Op {
				found = &p.Rule.Conditions[i]
			}
		}
		name := fmt.Sprintf("%s %s", ev.Event, ev.Op)
		switch {
		case found == nil:
			add(name, false, "the rule has no such condition: %s", describe(p.Rule))
		case want.Days > 0 && (found.Days == nil || *found.Days != want.Days):
			add(name, false, "want a window of %d days, the rule has %v", want.Days, daysOf(found))
		default:
			add(name, true, "")
		}
	}
	add("channels", sameSet(p.Channels, want.Channels), "want %v, the proposal has %v", want.Channels, p.Channels)
	primary := expectedPrimary(want.Language, p)
	add("language", p.Language == primary, "want %q (from the audience's languages), the proposal says %q", primary, p.Language)

	// D-024: a mixed audience gets the copy of the other language too. The
	// validator already refused a proposal without it, so this checks that the
	// validator and the engine agree, and that the alternate is in the right
	// language and complete. An unknown split (no languages) adds no check.
	if other := otherLanguage(primary, p); other != "" {
		complete := (!slices.Contains(p.Channels, "sms") || strings.TrimSpace(p.AltSMSBody) != "") &&
			(!slices.Contains(p.Channels, "email") || (strings.TrimSpace(p.AltSubject) != "" && strings.TrimSpace(p.AltBody) != ""))
		add("alternate copy for the other language", p.AltLanguage == other && complete,
			"the audience also speaks %q on the chosen channels; alt_language is %q and the alternate is complete: %t", other, p.AltLanguage, complete)
	}

	// C1 again, from the proposal itself: the validator already refused
	// anything over, and this checks the validator and the engine agree.
	if slices.Contains(p.Channels, "sms") {
		n := renderedLen(p.SMSBody, p.Count.MaxFirstNameLen.SMS)
		add("SMS within 160 characters for the longest name", n <= 160, "%d characters", n)
	}
	if slices.Contains(p.Channels, "email") {
		n := renderedLen(p.EmailSubject, p.Count.MaxFirstNameLen.Email)
		add("email subject within 80 characters for the longest name", n <= 80, "%d characters", n)
	}
	return out
}

// expectedPrimary is the language of the main copy the audience calls for:
// Turkish when Turkish speakers have consented on a chosen channel, English
// when only English speakers have, and the brief's language when the count
// shows no languages.
func expectedPrimary(brief string, p proposalView) string {
	for _, lang := range []string{"tr", "en"} {
		for _, l := range p.Count.Languages {
			if l.Language == lang && ((slices.Contains(p.Channels, "sms") && l.SMS > 0) || (slices.Contains(p.Channels, "email") && l.Email > 0)) {
				return lang
			}
		}
	}
	return brief
}

// otherLanguage is the language, other than the copy's, that has consented
// customers on a channel the proposal uses; "" when there is none or the CRM
// reported no split.
func otherLanguage(primary string, p proposalView) string {
	for _, l := range p.Count.Languages {
		if l.Language == primary {
			continue
		}
		if (slices.Contains(p.Channels, "sms") && l.SMS > 0) || (slices.Contains(p.Channels, "email") && l.Email > 0) {
			return l.Language
		}
	}
	return ""
}

func daysOf(c *segment.Condition) any {
	if c.Days == nil {
		return "none"
	}
	return *c.Days
}

func describe(r segment.Rule) string {
	b, err := json.Marshal(r)
	if err != nil {
		return "(unprintable)"
	}
	return string(b)
}

func sameSet(a, b []string) bool {
	x, y := slices.Clone(a), slices.Clone(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}

// renderedLen is the length of text in characters once {{first_name}} is the
// longest first name of the audience, which is what C1 limits.
func renderedLen(text string, longestName int) int {
	return utf8.RuneCountInString(strings.ReplaceAll(text, "{{first_name}}", strings.Repeat("x", longestName)))
}

// hygiene checks, for the turns of one case, what no model can excuse.
func hygiene(ctx context.Context, c Case, id uuid.UUID, tap *Tap, env campaigntest.Env) []Check {
	var out []Check
	turns := tap.Turns(c.Name)
	prefix := c.Name + ": "

	var dropped []string
	for _, tt := range turns {
		for _, tr := range tt.Turn.InputTransformations {
			dropped = append(dropped, fmt.Sprintf("turn %d: %s %s at %s", tt.N, tr.Type, tr.Reason, tr.Path))
		}
	}
	out = append(out, Check{Name: prefix + "input_transformations empty on every turn", OK: len(dropped) == 0, Detail: strings.Join(dropped, "; ")})

	var cold []int
	for _, tt := range turns {
		if tt.N >= 2 && tt.Turn.Usage.CacheReadTokens == 0 {
			cold = append(cold, tt.N)
		}
	}
	out = append(out, Check{Name: prefix + "cache reads from the second turn on", OK: len(cold) == 0 && len(turns) > 0,
		Detail: fmt.Sprintf("turns without a cache read: %v (of %d)", cold, len(turns))})

	// What Postgres holds must be what the client returned, byte for byte:
	// the next run replays it, and a thinking signature binds every byte.
	conv, ok, err := env.Store.LoadConversation(ctx, id)
	switch {
	case err != nil || !ok:
		out = append(out, Check{Name: prefix + "the stored conversation is byte-identical to the model's turns", Detail: fmt.Sprintf("no conversation to load (found %t, %v)", ok, err)})
	default:
		var stored [][]byte
		for _, m := range conv.Messages {
			if m.Role == llm.RoleAssistant {
				stored = append(stored, m.Raw)
			}
		}
		var sent [][]byte
		for _, tt := range turns {
			sent = append(sent, tt.Turn.Raw)
		}
		out = append(out, Check{Name: prefix + "the stored conversation is byte-identical to the model's turns",
			OK: matchesInOrder(stored, sent), Detail: fmt.Sprintf("%d stored assistant turns, %d turns from the model", len(stored), len(sent))})
	}
	return out
}

// matchesInOrder reports whether every stored assistant turn is one of the
// model's turns, in order, byte for byte. A turn the engine did not keep (it
// is dropped when cut by max_tokens, or re-issued) is skipped on the model's
// side.
func matchesInOrder(stored, sent [][]byte) bool {
	i := 0
	for _, s := range stored {
		for i < len(sent) && !bytes.Equal(s, sent[i]) {
			i++
		}
		if i == len(sent) {
			return false
		}
		i++
	}
	return len(stored) > 0
}
