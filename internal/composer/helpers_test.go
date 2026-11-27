package composer_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/composer"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/proposal"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

const caseBrief = "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."

// caseRuleJSON is the example brief's rule, the way a strict tool schema makes
// Claude write it: every property of a variant present.
const caseRuleJSON = `{"conditions":[` +
	`{"type":"attribute","field":"city","op":"in","values":["İstanbul"]},` +
	`{"type":"event","event":"cart_add","op":"occurred_within_days","days":30,"min_count":1},` +
	`{"type":"event","event":"purchase","op":"not_occurred_within_days","days":30,"min_count":1}]}`

var cities = []string{"Ankara", "Antalya", "Bursa", "İstanbul", "İzmir"}

func catalog() segment.Catalog { return segment.DefaultCatalog(cities) }

// day is a date in the marketer's time zone.
func day(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 9, 30, 0, 0, time.FixedZone("Europe/Istanbul", 3*3600))
}

// forbiddenInLogs holds text that must never reach a log line: the brief, the
// copy and customers' names. Every test's logs are checked against it.
var forbiddenInLogs = []string{
	"sepetine ürün ekleyip",          // the brief
	"Sepet hatırlatma",               // the campaign name
	"sepetin seni bekliyor",          // the SMS copy
	"bıraktığın ürünlerde",           // the email body
	"Zeynep", "Gülşahnur", "Kadıköy", // customers
	"z***@example.com", "+90*****1234", // masked contact data
	"Sadece Avrupa yakası", // an answer
}

// syncBuffer is a log sink that is safe to read while a run writes.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// fakeCRM stands in for the CRM service. Each function receives the number of
// the call (1-based) so a test can fail only the first one.
type fakeCRM struct {
	mu sync.Mutex

	CountFn  func(ctx context.Context, n int, r segment.Rule) (crmclient.Count, error)
	SampleFn func(ctx context.Context, n int, r segment.Rule, limit int, seed string) ([]crmclient.Customer, error)
	FindFn   func(ctx context.Context, n int, query string, limit int) ([]crmclient.Customer, error)

	Counts  []segment.Rule
	Samples []sampleArgs
	Finds   []findArgs
	// Order is the sequence of calls across the three methods.
	Order []string
}

type sampleArgs struct {
	Rule  segment.Rule
	Limit int
	Seed  string
}

type findArgs struct {
	Query string
	Limit int
}

func (f *fakeCRM) Count(ctx context.Context, r segment.Rule) (crmclient.Count, error) {
	f.mu.Lock()
	f.Counts = append(f.Counts, r)
	f.Order = append(f.Order, "count")
	n := len(f.Counts)
	fn := f.CountFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, n, r)
	}
	return standardCount(r), nil
}

func (f *fakeCRM) Sample(ctx context.Context, r segment.Rule, limit int, seed string) ([]crmclient.Customer, error) {
	f.mu.Lock()
	f.Samples = append(f.Samples, sampleArgs{r, limit, seed})
	f.Order = append(f.Order, "sample")
	n := len(f.Samples)
	fn := f.SampleFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, n, r, limit, seed)
	}
	return standardCustomers(), nil
}

func (f *fakeCRM) FindCustomers(ctx context.Context, query string, limit int) ([]crmclient.Customer, error) {
	f.mu.Lock()
	f.Finds = append(f.Finds, findArgs{query, limit})
	f.Order = append(f.Order, "find")
	n := len(f.Finds)
	fn := f.FindFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, n, query, limit)
	}
	return standardCustomers()[:1], nil
}

func (f *fakeCRM) calls() (counts, samples, finds int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.Counts), len(f.Samples), len(f.Finds)
}

func standardCount(r segment.Rule) crmclient.Count {
	return crmclient.Count{
		Rule:            r,
		Description:     segment.Describe(r, catalog()),
		Total:           1284,
		SMS:             1100,
		Email:           1200,
		MaxFirstNameLen: crmclient.ChannelInts{SMS: 9, Email: 9},
	}
}

// standardCustomers are masked the way the CRM masks them: a stray raw
// address in a tool result would be a bug of the engine, not of the fake.
func standardCustomers() []crmclient.Customer {
	cart := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	return []crmclient.Customer{
		{
			ID: uuid.MustParse("11111111-1111-4111-8111-111111111111"), FirstName: "Zeynep", LastInitial: "K",
			City: "İstanbul", District: "Kadıköy", Email: "z***@example.com", Phone: "+90*****1234",
			SMSConsent: true, EmailConsent: true, LastCartAdd: &cart,
		},
		{
			ID: uuid.MustParse("22222222-2222-4222-8222-222222222222"), FirstName: "Gülşahnur", LastInitial: "A",
			City: "İstanbul", District: "Kadıköy", Email: "g***@example.com", Phone: "+90*****5678",
			EmailConsent: true,
		},
	}
}

// env is one engine under test with everything it talks to.
type env struct {
	t      *testing.T
	eng    *composer.Engine
	script *llm.Script
	crm    *fakeCRM
	clk    *clock.Fake
	logs   *syncBuffer
	reg    *prometheus.Registry
	events []composer.Event
}

// newEnv builds an engine over a scripted LLM. Every env checks, when its
// test ends, that nothing private reached the logs.
func newEnv(t *testing.T, script *llm.Script, mods ...func(*composer.Options)) *env {
	t.Helper()
	e := &env{
		t:      t,
		script: script,
		crm:    &fakeCRM{},
		clk:    clock.NewFake(time.Date(2026, 11, 27, 6, 30, 0, 0, time.UTC)),
		logs:   &syncBuffer{},
		reg:    prometheus.NewRegistry(),
	}
	o := composer.Options{
		LLM:        script,
		CRM:        e.crm,
		Catalog:    catalog(),
		Model:      "claude-test-1",
		Clock:      e.clk,
		Log:        slog.New(slog.NewJSONHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Registerer: e.reg,
	}
	for _, m := range mods {
		m(&o)
	}
	eng, err := composer.NewEngine(o)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	e.eng = eng
	t.Cleanup(func() {
		logs := e.logs.String()
		for _, s := range forbiddenInLogs {
			if strings.Contains(logs, s) {
				t.Errorf("the logs carry private text %q:\n%s", s, logs)
			}
		}
	})
	return e
}

// run drives Engine.Run and checks, for every run of every test, what no
// test may forget: the requests keep the provider's invariants and the system
// message placement, and the events follow the protocol.
func (e *env) run(in composer.RunInput) composer.Result {
	e.t.Helper()
	return e.runCtx(context.Background(), in)
}

func (e *env) runCtx(ctx context.Context, in composer.RunInput) composer.Result {
	e.t.Helper()
	e.events = nil
	res := e.eng.Run(ctx, in, func(ev composer.Event) { e.events = append(e.events, ev) })
	e.checkRequests()
	e.checkEvents(res)
	return res
}

func (e *env) checkRequests() {
	e.t.Helper()
	reqs := e.script.Requests()
	if err := llm.CheckInvariants(reqs); err != nil {
		e.t.Errorf("the requests break the provider's invariants:\n%v", err)
	}
	if err := checkPlacement(reqs); err != nil {
		e.t.Errorf("a system message is misplaced:\n%v", err)
	}
	for i, r := range reqs {
		if r.System != e.eng.System() {
			e.t.Errorf("request %d: System differs from Engine.System()", i)
		}
		if !jsonEqual(r.Tools, e.eng.Tools()) {
			e.t.Errorf("request %d: Tools differ from Engine.Tools()", i)
		}
	}
}

// checkEvents is the protocol of the stream: exactly one done, last, naming
// the end; an error event right before it if and only if the run failed.
func (e *env) checkEvents(res composer.Result) {
	e.t.Helper()
	n := len(e.events)
	if n == 0 {
		e.t.Errorf("a run emitted no events, not even done")
		return
	}
	last := e.events[n-1]
	if last.Type != composer.EventDone || last.Data != (composer.DoneEvent{End: res.End}) {
		e.t.Errorf("the last event is %s %+v, want done with end %q", last.Type, last.Data, res.End)
	}
	errs := 0
	for i, ev := range e.events {
		switch ev.Type {
		case composer.EventDone:
			if i != n-1 {
				e.t.Errorf("done is event %d of %d; it must be the last", i, n)
			}
		case composer.EventError:
			errs++
			if i != n-2 {
				e.t.Errorf("error is event %d of %d; it must come right before done", i, n)
			}
		}
		if _, err := json.Marshal(ev.Data); err != nil {
			e.t.Errorf("event %d (%s) cannot be encoded: %v", i, ev.Type, err)
		}
	}
	if want := res.End == composer.EndFailed; (errs == 1) != want || errs > 1 {
		e.t.Errorf("%d error events for a run that ended %q", errs, res.End)
	}
}

// eventKeys flattens events to short strings, so tables do not depend on
// anything but the order: "step count_audience start", "audience", "draft".
func eventKeys(events []composer.Event) []string {
	out := make([]string, 0, len(events))
	for _, ev := range events {
		switch d := ev.Data.(type) {
		case composer.StepEvent:
			out = append(out, fmt.Sprintf("step %s %s", d.Tool, d.Phase))
		case composer.ValidationEvent:
			out = append(out, fmt.Sprintf("validation ok=%t repair=%d", d.OK, d.Repair))
		default:
			out = append(out, ev.Type)
		}
	}
	return out
}

// withoutDrafts drops the draft events, which interleave with the model
// stream in a number that depends on chunking.
func withoutDrafts(keys []string) []string {
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		if k != composer.EventDraft {
			out = append(out, k)
		}
	}
	return out
}

func eventsOf(events []composer.Event, typ string) []any {
	var out []any
	for _, ev := range events {
		if ev.Type == typ {
			out = append(out, ev.Data)
		}
	}
	return out
}

// checkPlacement enforces the provider's rule for mid-conversation system
// messages, which llm.CheckInvariants does not know: a system message must
// follow a user message and be the last entry or be followed by an assistant
// turn. It also keeps results out of system messages.
func checkPlacement(reqs []llm.TurnRequest) error {
	var errs []string
	for i, r := range reqs {
		n := len(r.Messages)
		for j, m := range r.Messages {
			if m.Role != llm.RoleSystem {
				continue
			}
			if j == 0 || r.Messages[j-1].Role != llm.RoleUser {
				errs = append(errs, fmt.Sprintf("request %d: messages[%d] is a system message that does not follow a user message", i, j))
			}
			if j != n-1 && r.Messages[j+1].Role != llm.RoleAssistant {
				errs = append(errs, fmt.Sprintf("request %d: messages[%d] is a system message followed by a %s message, not the end or an assistant turn", i, j, r.Messages[j+1].Role))
			}
			for _, b := range m.Blocks {
				if b.Type != llm.BlockText {
					errs = append(errs, fmt.Sprintf("request %d: messages[%d] is a system message holding a %s block", i, j, b.Type))
				}
			}
		}
	}
	if len(errs) == 0 {
		return nil
	}
	return fmt.Errorf("%s", strings.Join(errs, "\n"))
}

func jsonEqual(a, b any) bool {
	x, errA := json.Marshal(a)
	y, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(x, y)
}

// briefInput is a first run of a conversation.
func briefInput(text string) composer.RunInput {
	return composer.RunInput{
		Kind: composer.KindBrief, Text: text, Brief: text,
		Today: day(2026, time.November, 27), CustomerCount: 5000,
	}
}

// follow builds the next run of a conversation from the previous one's result.
func follow(prev composer.Result, history []llm.Message, kind composer.InputKind, text string) composer.RunInput {
	return composer.RunInput{
		History: append(history, prev.Appended...), Owed: prev.Owed, Kind: kind, Text: text,
		Brief:     caseBrief,
		Today:     day(2026, time.November, 27),
		LastToday: day(2026, time.November, 27), CustomerCount: 5000,
	}
}

// validProposal is the example brief's proposal the way Claude would send it: a
// lower-case city that the validator normalises, Turkish copy with the one
// allowed variable. Marshalled in the schema's order.
func validProposal() proposal.Input {
	return proposal.Input{
		Name: "Sepet hatırlatma %30",
		Rule: mustRule(caseRuleJSON),
		AudienceSummary: "Son 30 günde sepete ürün ekleyip alışveriş yapmayan İstanbul'daki müşteriler; " +
			"SMS ve e-posta, yalnızca izin verenler.",
		Channels:     []string{"sms", "email"},
		Language:     "tr",
		SMSBody:      "Selam {{first_name}}, sepetin seni bekliyor! %30 indirim, kaçırma.",
		EmailSubject: "{{first_name}}, sepetindeki ürünler seni bekliyor",
		EmailBody:    "Merhaba {{first_name}},\n\nSepetinde bıraktığın ürünlerde bugün %30 indirim var.",
	}
}

func mustRule(s string) segment.Rule {
	r, err := segment.DecodeRule([]byte(s))
	if err != nil {
		panic(err)
	}
	return r
}

func proposeJSON(mods ...func(*proposal.Input)) string {
	in := validProposal()
	for _, m := range mods {
		m(&in)
	}
	b, err := json.Marshal(in)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// tooLongSMS is 171 characters for the longest first name (9 characters).
func tooLongSMS(in *proposal.Input) {
	in.SMSBody = "{{first_name}} " + strings.Repeat("a", 161)
}

func countCall(id string) llm.Call {
	return llm.Call{ID: id, Name: "count_audience", Input: `{"rule":` + caseRuleJSON + `}`}
}

func sampleCall(id string, limit int) llm.Call {
	return llm.Call{ID: id, Name: "sample_audience", Input: fmt.Sprintf(`{"rule":%s,"limit":%d}`, caseRuleJSON, limit)}
}

func proposeCall(id string, mods ...func(*proposal.Input)) llm.Call {
	return llm.Call{ID: id, Name: "propose_campaign", Input: proposeJSON(mods...)}
}

func askCall(id, question string) llm.Call {
	b, _ := json.Marshal(map[string]string{"question": question})
	return llm.Call{ID: id, Name: "ask_marketer", Input: string(b)}
}

func call(id, name, input string) llm.Call { return llm.Call{ID: id, Name: name, Input: input} }

func tools(calls ...llm.Call) llm.Turn { return llm.ToolUseTurn(calls...) }

// results returns the tool_result blocks of a message.
func results(m llm.Message) []llm.Block {
	var out []llm.Block
	for _, b := range m.Blocks {
		if b.Type == llm.BlockToolResult {
			out = append(out, b)
		}
	}
	return out
}

func roles(msgs []llm.Message) []llm.Role {
	out := make([]llm.Role, len(msgs))
	for i, m := range msgs {
		out[i] = m.Role
	}
	return out
}

// decodeObject decodes a tool result's JSON text.
func decodeObject(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("a tool result is not a JSON object: %v\n%s", err, s)
	}
	return m
}

// issueKeys flattens issues in a tool result to "field code".
func issueKeys(t *testing.T, s string) []string {
	t.Helper()
	var body struct {
		Issues []proposal.Issue `json:"issues"`
	}
	if err := json.Unmarshal([]byte(s), &body); err != nil {
		t.Fatalf("not an issues result: %v\n%s", err, s)
	}
	out := make([]string, len(body.Issues))
	for i, is := range body.Issues {
		out[i] = is.Field + " " + is.Code
	}
	return out
}

// metric reads a counter's value, or a histogram's observation count; a
// sample that does not exist reads as 0.
func metric(t *testing.T, reg *prometheus.Registry, name string, want map[string]string) float64 {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, fam := range families {
		if fam.GetName() != name {
			continue
		}
	samples:
		for _, m := range fam.GetMetric() {
			have := map[string]string{}
			for _, l := range m.GetLabel() {
				have[l.GetName()] = l.GetValue()
			}
			for k, v := range want {
				if have[k] != v {
					continue samples
				}
			}
			switch {
			case m.GetCounter() != nil:
				return m.GetCounter().GetValue()
			case m.GetHistogram() != nil:
				return float64(m.GetHistogram().GetSampleCount())
			}
		}
	}
	return 0
}

// withBudgets changes the budgets of an env's engine.
func withBudgets(f func(*composer.Budgets)) func(*composer.Options) {
	return func(o *composer.Options) { f(&o.Budgets) }
}

// failure returns res.Failure, or an empty Failure when there is none, so a
// test that expected one reports a failed assertion and not a nil dereference.
func failure(res composer.Result) *composer.Failure {
	if res.Failure == nil {
		return &composer.Failure{}
	}
	return res.Failure
}

// proposalOf returns the proposal of a result that must have one.
func proposalOf(t *testing.T, res composer.Result) *proposal.Proposal {
	t.Helper()
	if res.Proposal == nil {
		t.Fatalf("End = %q, Failure = %+v; want a proposal", res.End, res.Failure)
	}
	return res.Proposal
}

// eventAt returns the data of the nth event of a type.
func eventAt[T any](t *testing.T, events []composer.Event, typ string, n int) T {
	t.Helper()
	seen := 0
	for _, ev := range events {
		if ev.Type != typ {
			continue
		}
		if seen == n {
			v, ok := ev.Data.(T)
			if !ok {
				t.Fatalf("event %s has data %T, want %T", typ, ev.Data, v)
			}
			return v
		}
		seen++
	}
	t.Errorf("no %s event number %d among %v", typ, n, eventKeys(events))
	var zero T
	return zero
}

// requests returns what the script received, and stops the test unless there
// are at least n requests, so a test can index them.
func requests(t *testing.T, script *llm.Script, n int) []llm.TurnRequest {
	t.Helper()
	reqs := script.Requests()
	if len(reqs) < n {
		t.Fatalf("%d requests, want at least %d", len(reqs), n)
	}
	return reqs
}

// proposeTool returns the fifth tool of a list, the propose_campaign tool.
func proposeTool(t *testing.T, list []llm.Tool) llm.Tool {
	t.Helper()
	if len(list) != 5 {
		t.Fatalf("%d tools, want 5", len(list))
	}
	return list[4]
}

// eventsAs returns the data of every event of a type.
func eventsAs[T any](t *testing.T, events []composer.Event, typ string) []T {
	t.Helper()
	var out []T
	for _, ev := range events {
		if ev.Type != typ {
			continue
		}
		v, ok := ev.Data.(T)
		if !ok {
			t.Fatalf("event %s has data %T, want %T", typ, ev.Data, v)
		}
		out = append(out, v)
	}
	return out
}

// customersOf decodes the customers of a sample or find result.
func customersOf(t *testing.T, content string) []map[string]any {
	t.Helper()
	var body struct {
		Customers []map[string]any `json:"customers"`
	}
	if err := json.Unmarshal([]byte(content), &body); err != nil {
		t.Fatalf("not a customers result: %v\n%s", err, content)
	}
	return body.Customers
}
