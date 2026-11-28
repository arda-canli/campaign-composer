package composer_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/composer"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/proposal"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// resultsOfRequest returns the tool_results of the last message of request i.
func resultsOfRequest(t *testing.T, script *llm.Script, i int) []llm.Block {
	t.Helper()
	reqs := script.Requests()
	if i >= len(reqs) {
		t.Fatalf("only %d requests, want request %d", len(reqs), i)
	}
	msgs := reqs[i].Messages
	return results(msgs[len(msgs)-1])
}

// Row 9, the errors Claude can fix come back as is_error and the loop goes on.
func TestRun_ToolErrorsGoBackToClaudeAndTheLoopContinues(t *testing.T) {
	badRule := &crmclient.InvalidRuleError{Errors: []segment.FieldError{
		{Path: "conditions[0].values[0]", Code: "unknown_value", Message: `unknown city "Istanbull"`},
	}}
	tests := []struct {
		name     string
		crm      func(ctx context.Context, n int, r segment.Rule) (crmclient.Count, error)
		wantKeys []string
	}{
		{
			name: "invalid rule",
			crm: func(_ context.Context, n int, r segment.Rule) (crmclient.Count, error) {
				if n == 1 {
					return crmclient.Count{}, badRule
				}
				return standardCount(r), nil
			},
			wantKeys: []string{"rule.conditions[0].values[0] unknown_value"},
		},
		{
			name: "request error with field errors",
			crm: func(_ context.Context, n int, r segment.Rule) (crmclient.Count, error) {
				if n == 1 {
					return crmclient.Count{}, &crmclient.RequestError{Status: 422, Code: "invalid_request", Detail: "bad", Fields: []httpx.FieldError{
						{Field: "rule", Code: "required", Message: "rule is required"},
					}}
				}
				return standardCount(r), nil
			},
			wantKeys: []string{"rule required"},
		},
		{
			name: "request error without field errors",
			crm: func(_ context.Context, n int, r segment.Rule) (crmclient.Count, error) {
				if n == 1 {
					return crmclient.Count{}, &crmclient.RequestError{Status: 400, Code: "invalid_request", Detail: "malformed body"}
				}
				return standardCount(r), nil
			},
			wantKeys: []string{"request invalid_request"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			script := llm.NewScript(llm.Reply(tools(countCall("toolu_1"))), llm.Reply(tools(proposeCall("toolu_2"))))
			e := newEnv(t, script)
			e.crm.CountFn = tt.crm

			res := e.run(briefInput(exampleBrief))

			if res.End != composer.EndProposed {
				t.Fatalf("End = %q (%+v)", res.End, res.Failure)
			}
			rs := resultsOfRequest(t, script, 1)
			if len(rs) != 1 || !rs[0].IsError {
				t.Fatalf("results = %+v, want one error", rs)
			}
			if diff := cmp.Diff(tt.wantKeys, issueKeys(t, rs[0].Content)); diff != "" {
				t.Errorf("issues (-want +got):\n%s", diff)
			}
			assertCompact(t, rs[0].Content)
			if diff := cmp.Diff([]string{"step count_audience start", "step count_audience error"}, eventKeys(e.events)[:2]); diff != "" {
				t.Errorf("events (-want +got):\n%s", diff)
			}
			if got := eventsOf(e.events, composer.EventAudience); len(got) != 0 {
				t.Errorf("a failed count must not show an audience: %+v", got)
			}
		})
	}
}

func TestRun_CRMUnavailableFailsTheRunAtOnce(t *testing.T) {
	down := &crmclient.UnavailableError{Status: 503}

	t.Run("in a tool", func(t *testing.T) {
		script := llm.NewScript(llm.Reply(tools(countCall("toolu_1"))), llm.Reply(tools(proposeCall("toolu_2"))))
		e := newEnv(t, script)
		e.crm.CountFn = func(context.Context, int, segment.Rule) (crmclient.Count, error) { return crmclient.Count{}, down }

		res := e.run(briefInput(exampleBrief))

		if res.End != composer.EndFailed || failure(res).Code != composer.CodeCRMUnavailable {
			t.Fatalf("End = %q, Failure = %+v", res.End, res.Failure)
		}
		if n := len(script.Requests()); n != 1 {
			t.Errorf("%d requests, want 1: no turn after the failure", n)
		}
		if len(res.Appended) != 0 {
			t.Errorf("Appended = %d messages, want none", len(res.Appended))
		}
		if diff := cmp.Diff([]string{"step count_audience start", "step count_audience error", "error", "done"}, eventKeys(e.events)); diff != "" {
			t.Errorf("events (-want +got):\n%s", diff)
		}
	})

	t.Run("while validating a proposal, without costing a repair", func(t *testing.T) {
		script := llm.NewScript(llm.Reply(tools(proposeCall("toolu_1"))))
		e := newEnv(t, script)
		e.crm.CountFn = func(context.Context, int, segment.Rule) (crmclient.Count, error) { return crmclient.Count{}, down }

		res := e.run(briefInput(exampleBrief))

		if res.End != composer.EndFailed || failure(res).Code != composer.CodeCRMUnavailable || res.Repairs != 0 {
			t.Fatalf("End = %q, Failure = %+v, Repairs = %d", res.End, res.Failure, res.Repairs)
		}
	})
}

func TestRun_SampleLimitIsCheckedInGo(t *testing.T) {
	for _, limit := range []int{0, 6, 9, -1} {
		script := llm.NewScript(llm.Reply(tools(sampleCall("toolu_1", limit))), llm.Reply(tools(proposeCall("toolu_2"))))
		e := newEnv(t, script)

		res := e.run(briefInput(exampleBrief))

		if res.End != composer.EndProposed {
			t.Fatalf("limit %d: End = %q (%+v)", limit, res.End, res.Failure)
		}
		rs := resultsOfRequest(t, script, 1)
		if len(rs) != 1 || !rs[0].IsError {
			t.Fatalf("limit %d: results = %+v, want an error", limit, rs)
		}
		if diff := cmp.Diff([]string{"limit out_of_range"}, issueKeys(t, rs[0].Content)); diff != "" {
			t.Errorf("limit %d: issues (-want +got):\n%s", limit, diff)
		}
		if len(e.crm.Samples) != 0 {
			t.Errorf("limit %d: the CRM was asked for a sample", limit)
		}
	}
}

func TestRun_SamplesAreSeededByTheRunsFirstToolUseAndMasked(t *testing.T) {
	script := llm.NewScript(
		llm.Reply(tools(countCall("toolu_first"), sampleCall("toolu_2", 5))),
		llm.Reply(tools(sampleCall("toolu_3", 1))),
		llm.Reply(tools(proposeCall("toolu_4"))),
	)
	e := newEnv(t, script)

	res := e.run(briefInput(exampleBrief))

	if res.End != composer.EndProposed {
		t.Fatalf("End = %q (%+v)", res.End, res.Failure)
	}
	if len(e.crm.Samples) != 2 {
		t.Fatalf("%d sample calls, want 2", len(e.crm.Samples))
	}
	for i, c := range e.crm.Samples {
		if c.Seed != "toolu_first" {
			t.Errorf("sample %d: seed = %q, want the run's first tool_use ID", i, c.Seed)
		}
	}
	if e.crm.Samples[0].Limit != 5 || e.crm.Samples[1].Limit != 1 {
		t.Errorf("limits = %d, %d; want 5, 1", e.crm.Samples[0].Limit, e.crm.Samples[1].Limit)
	}

	body := resultsOfRequest(t, script, 1)[1].Content
	assertCompact(t, body)
	cs := customersOf(t, body)
	if len(cs) == 0 {
		t.Fatalf("no customers in %s", body)
	}
	first := cs[0]
	want := map[string]any{
		"first_name": "Zeynep", "last_initial": "K", "city": "İstanbul", "district": "Kadıköy",
		"sms_consent": true, "email_consent": true, "last_cart_add": "2026-11-20T10:00:00Z", "last_purchase": nil,
	}
	if diff := cmp.Diff(want, first); diff != "" {
		t.Errorf("a sampled customer (-want +got); no id, no contact data:\n%s", diff)
	}
}

func TestRun_FindCustomerReturnsIDsAndMaskedContact(t *testing.T) {
	script := llm.NewScript(
		llm.Reply(tools(call("toolu_1", "find_customer", `{"query":"Zeynep"}`))),
		llm.Reply(tools(proposeCall("toolu_2"))),
	)
	e := newEnv(t, script)

	res := e.run(briefInput(exampleBrief))

	if res.End != composer.EndProposed {
		t.Fatalf("End = %q (%+v)", res.End, res.Failure)
	}
	if diff := cmp.Diff([]findArgs{{Query: "Zeynep", Limit: 5}}, e.crm.Finds); diff != "" {
		t.Errorf("the CRM was asked (-want +got):\n%s", diff)
	}
	rs := resultsOfRequest(t, script, 1)
	assertCompact(t, rs[0].Content)
	cs := customersOf(t, rs[0].Content)
	if len(cs) == 0 {
		t.Fatalf("no customers in %s", rs[0].Content)
	}
	first := cs[0]
	want := map[string]any{
		"id": "11111111-1111-4111-8111-111111111111", "first_name": "Zeynep", "last_initial": "K",
		"city": "İstanbul", "district": "Kadıköy", "email": "z***@example.com", "phone": "+90*****1234",
		"sms_consent": true, "email_consent": true, "last_cart_add": "2026-11-20T10:00:00Z", "last_purchase": nil,
	}
	if diff := cmp.Diff(want, first); diff != "" {
		t.Errorf("a found customer (-want +got):\n%s", diff)
	}
	if got := eventKeys(e.events)[:2]; got[0] != "step find_customer start" || got[1] != "step find_customer done" {
		t.Errorf("events = %v", eventKeys(e.events))
	}
}

func TestRun_ToolInputsAreCheckedInGo(t *testing.T) {
	tests := []struct {
		name string
		call llm.Call
		want string // the field of the first issue, "" when the result is {"error":...}
	}{
		{"find: too short", call("toolu_1", "find_customer", `{"query":"a"}`), "query"},
		{"find: too long", call("toolu_1", "find_customer", `{"query":"`+strings.Repeat("ş", 101)+`"}`), "query"},
		{"find: not an object", call("toolu_1", "find_customer", `[]`), "input"},
		{"find: unknown field", call("toolu_1", "find_customer", `{"query":"Ayşe","limit":50}`), "input"},
		{"ask: empty", askCall("toolu_1", "  "), "question"},
		{"ask: too long", askCall("toolu_1", strings.Repeat("ç", 301)), "question"},
		{"count: unknown field", call("toolu_1", "count_audience", `{"rule":`+briefRuleJSON+`,"extra":1}`), "input"},
		{"count: no rule", call("toolu_1", "count_audience", `{}`), "rule"},
		{"count: not JSON", call("toolu_1", "count_audience", `{"rule":`), "input"},
		{"count: unknown rule field", call("toolu_1", "count_audience", `{"rule":{"conditions":[],"or":[]}}`), "rule"},
		{"sample: limit is not a number", call("toolu_1", "sample_audience", `{"rule":`+briefRuleJSON+`,"limit":"three"}`), "input"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			script := llm.NewScript(llm.Reply(tools(tt.call)), llm.Reply(tools(proposeCall("toolu_2"))))
			e := newEnv(t, script)

			res := e.run(briefInput(exampleBrief))

			if res.End != composer.EndProposed {
				t.Fatalf("End = %q (%+v); a bad input is Claude's to fix, the loop goes on", res.End, res.Failure)
			}
			rs := resultsOfRequest(t, script, 1)
			if len(rs) != 1 || !rs[0].IsError {
				t.Fatalf("results = %+v, want one error", rs)
			}
			keys := issueKeys(t, rs[0].Content)
			if len(keys) == 0 || !strings.HasPrefix(keys[0], tt.want+" ") {
				t.Errorf("issues = %v, want the first on %q\n%s", keys, tt.want, rs[0].Content)
			}
			if c, s, f := e.crm.calls(); c != 1 || s != 0 || f != 0 { // the one count is the proposal's
				t.Errorf("the CRM was called (count %d, sample %d, find %d) for an input that is invalid", c, s, f)
			}
		})
	}
}

func TestRun_UnknownToolAndTooManyCalls(t *testing.T) {
	t.Run("an unknown tool", func(t *testing.T) {
		script := llm.NewScript(
			llm.Reply(tools(call("toolu_1", "send_campaign", `{}`), countCall("toolu_2"))),
			llm.Reply(tools(proposeCall("toolu_3"))),
		)
		e := newEnv(t, script)

		res := e.run(briefInput(exampleBrief))

		if res.End != composer.EndProposed {
			t.Fatalf("End = %q (%+v)", res.End, res.Failure)
		}
		rs := resultsOfRequest(t, script, 1)
		if len(rs) != 2 || !rs[0].IsError || rs[0].Content != `{"error":"unknown tool"}` || rs[0].ToolUseID != "toolu_1" || rs[1].IsError {
			t.Errorf("results = %+v; the unknown tool gets an error, the next call still runs", rs)
		}
		if got := eventKeys(e.events)[0]; got != "step count_audience start" {
			t.Errorf("a call that is not run shows no step: %v", eventKeys(e.events))
		}
	})

	t.Run("six calls in one turn", func(t *testing.T) {
		var calls []llm.Call
		for _, id := range []string{"toolu_1", "toolu_2", "toolu_3", "toolu_4", "toolu_5", "toolu_6"} {
			calls = append(calls, countCall(id))
		}
		script := llm.NewScript(llm.Reply(tools(calls...)), llm.Reply(tools(proposeCall("toolu_7"))))
		e := newEnv(t, script)

		res := e.run(briefInput(exampleBrief))

		if res.End != composer.EndProposed {
			t.Fatalf("End = %q (%+v)", res.End, res.Failure)
		}
		rs := resultsOfRequest(t, script, 1)
		if len(rs) != 6 {
			t.Fatalf("%d results, want one per call", len(rs))
		}
		for i, r := range rs[:5] {
			if r.IsError {
				t.Errorf("result %d is an error: %s", i, r.Content)
			}
		}
		if !rs[5].IsError || rs[5].Content != `{"error":"too many tool calls in one turn"}` || rs[5].ToolUseID != "toolu_6" {
			t.Errorf("the sixth result = %+v", rs[5])
		}
		if c, _, _ := e.crm.calls(); c != 6 { // five counts and the proposal's
			t.Errorf("%d count calls, want 5 from the tools and 1 from the proposal", c)
		}
	})
}

func TestRun_TwoProposalsInOneTurn(t *testing.T) {
	other := func(in *proposal.Input) { in.Name = "Başka bir kampanya" }

	t.Run("an invalid first, then a valid one: neither is accepted", func(t *testing.T) {
		script := llm.NewScript(
			llm.Reply(tools(proposeCall("toolu_1", tooLongSMS), proposeCall("toolu_2"))),
			llm.Reply(tools(proposeCall("toolu_3"))),
		)
		e := newEnv(t, script)

		res := e.run(briefInput(exampleBrief))

		if res.End != composer.EndProposed || res.Repairs != 1 {
			t.Fatalf("End = %q, Repairs = %d (%+v)", res.End, res.Repairs, res.Failure)
		}
		rs := resultsOfRequest(t, script, 1)
		if len(rs) != 2 || !rs[0].IsError || !rs[1].IsError || rs[1].Content != `{"error":"call propose_campaign once per turn"}` {
			t.Fatalf("results = %+v", rs)
		}
		if diff := cmp.Diff([]string{"sms_body too_long"}, issueKeys(t, rs[0].Content)); diff != "" {
			t.Errorf("issues of the first (-want +got):\n%s", diff)
		}
	})

	t.Run("a valid first wins; the second is answered with an error and its copy never streams", func(t *testing.T) {
		script := llm.NewScript(llm.Reply(tools(proposeCall("toolu_1"), proposeCall("toolu_2", other))))
		e := newEnv(t, script)

		res := e.run(briefInput(exampleBrief))

		if res.End != composer.EndProposed || proposalOf(t, res).Name != validProposal().Name {
			t.Fatalf("End = %q (%+v)", res.End, res.Failure)
		}
		want := []composer.Owed{
			{ToolUseID: "toolu_1", ToolName: "propose_campaign", Fill: true},
			{ToolUseID: "toolu_2", ToolName: "propose_campaign", Content: `{"error":"call propose_campaign once per turn"}`, IsError: true},
		}
		if diff := cmp.Diff(want, res.Owed); diff != "" {
			t.Errorf("Owed (-want +got):\n%s", diff)
		}
		for _, ev := range eventsAs[composer.DraftEvent](t, e.events, composer.EventDraft) {
			if ev.Field == "name" && !strings.HasPrefix(validProposal().Name, ev.Text) {
				t.Errorf("a draft of the second proposal reached the UI: %+v", ev)
			}
		}
	})
}

// Row 12 (end of the table): a proposal and a question in one turn.
func TestRun_AProposalWinsOverAQuestionInTheSameTurn(t *testing.T) {
	const wantErr = `{"error":"propose_campaign was accepted this turn; ask before proposing when you need an answer first"}`
	for _, order := range []string{"propose first", "ask first"} {
		t.Run(order, func(t *testing.T) {
			p, a := proposeCall("toolu_1"), askCall("toolu_2", "Hangi yaka?")
			wantOwed := []composer.Owed{
				{ToolUseID: "toolu_1", ToolName: "propose_campaign", Fill: true},
				{ToolUseID: "toolu_2", ToolName: "ask_marketer", Content: wantErr, IsError: true},
			}
			turn := tools(p, a)
			if order == "ask first" {
				p, a = proposeCall("toolu_2"), askCall("toolu_1", "Hangi yaka?")
				turn = tools(a, p)
				wantOwed = []composer.Owed{
					{ToolUseID: "toolu_1", ToolName: "ask_marketer", Content: wantErr, IsError: true},
					{ToolUseID: "toolu_2", ToolName: "propose_campaign", Fill: true},
				}
			}
			script := llm.NewScript(llm.Reply(turn))
			e := newEnv(t, script)

			res := e.run(briefInput(exampleBrief))

			if res.End != composer.EndProposed || res.Question != "" {
				t.Fatalf("End = %q, Question = %q; the proposal wins", res.End, res.Question)
			}
			if diff := cmp.Diff(wantOwed, res.Owed); diff != "" {
				t.Errorf("Owed (-want +got):\n%s", diff)
			}
			if got := eventsOf(e.events, composer.EventQuestion); len(got) != 0 {
				t.Errorf("the question must not be shown: %+v", got)
			}
		})
	}
}

func TestRun_AnInvalidProposalDoesNotBlockAQuestionInTheSameTurn(t *testing.T) {
	script := llm.NewScript(llm.Reply(tools(proposeCall("toolu_1", tooLongSMS), askCall("toolu_2", "Hangi yaka?"))))
	e := newEnv(t, script)

	res := e.run(briefInput(exampleBrief))

	if res.End != composer.EndQuestion || res.Question != "Hangi yaka?" {
		t.Fatalf("End = %q, Question = %q (%+v)", res.End, res.Question, res.Failure)
	}
	if len(res.Owed) != 2 || !res.Owed[0].IsError || res.Owed[0].Fill || res.Owed[1].ToolName != "ask_marketer" || !res.Owed[1].Fill {
		t.Fatalf("Owed = %+v", res.Owed)
	}
	if diff := cmp.Diff([]string{"sms_body too_long"}, issueKeys(t, res.Owed[0].Content)); diff != "" {
		t.Errorf("the issues stay with Claude (-want +got):\n%s", diff)
	}
}

func TestRun_OnlyOneQuestionPerTurn(t *testing.T) {
	script := llm.NewScript(llm.Reply(tools(askCall("toolu_1", "Bir?"), askCall("toolu_2", "İki?"))))
	e := newEnv(t, script)

	res := e.run(briefInput(exampleBrief))

	if res.End != composer.EndQuestion || res.Question != "Bir?" {
		t.Fatalf("End = %q, Question = %q", res.End, res.Question)
	}
	if len(res.Owed) != 2 || !res.Owed[0].Fill || !res.Owed[1].IsError || res.Owed[1].Content != `{"error":"call ask_marketer once per turn"}` {
		t.Errorf("Owed = %+v", res.Owed)
	}
}

func TestRun_AToolThatTimesOutIsAnErrorForClaude(t *testing.T) {
	hang := func(ctx context.Context, n int, r segment.Rule) (crmclient.Count, error) {
		if n > 1 {
			return standardCount(r), nil
		}
		<-ctx.Done()
		return crmclient.Count{}, ctx.Err()
	}
	// The real client wraps the context's error in its own type; a timeout of
	// ours must not be mistaken for a CRM that is down.
	hangWrapped := func(ctx context.Context, n int, r segment.Rule) (crmclient.Count, error) {
		c, err := hang(ctx, n, r)
		if err != nil {
			err = &crmclient.UnavailableError{Err: err}
		}
		return c, err
	}
	for name, fn := range map[string]func(context.Context, int, segment.Rule) (crmclient.Count, error){"plain": hang, "wrapped": hangWrapped} {
		t.Run(name, func(t *testing.T) {
			script := llm.NewScript(llm.Reply(tools(countCall("toolu_1"))), llm.Reply(tools(proposeCall("toolu_2"))))
			e := newEnv(t, script, withBudgets(func(b *composer.Budgets) { b.ToolTimeout = 50 * time.Millisecond }))
			e.crm.CountFn = fn

			res := e.run(briefInput(exampleBrief))

			if res.End != composer.EndProposed {
				t.Fatalf("End = %q (%+v)", res.End, res.Failure)
			}
			rs := resultsOfRequest(t, script, 1)
			if len(rs) != 1 || !rs[0].IsError || !strings.Contains(rs[0].Content, "timed out") {
				t.Errorf("results = %+v, want a timeout error", rs)
			}
		})
	}
}

func TestRun_AProposalThatTimesOutWhileCountingIsAnErrorToo(t *testing.T) {
	script := llm.NewScript(llm.Reply(tools(proposeCall("toolu_1"))), llm.Reply(tools(proposeCall("toolu_2"))))
	e := newEnv(t, script, withBudgets(func(b *composer.Budgets) { b.ToolTimeout = 50 * time.Millisecond }))
	e.crm.CountFn = func(ctx context.Context, n int, r segment.Rule) (crmclient.Count, error) {
		if n > 1 {
			return standardCount(r), nil
		}
		<-ctx.Done()
		return crmclient.Count{}, &crmclient.UnavailableError{Err: ctx.Err()}
	}

	res := e.run(briefInput(exampleBrief))

	if res.End != composer.EndProposed || res.Repairs != 0 {
		t.Fatalf("End = %q, Repairs = %d (%+v)", res.End, res.Repairs, res.Failure)
	}
	if rs := resultsOfRequest(t, script, 1); len(rs) != 1 || !rs[0].IsError || !strings.Contains(rs[0].Content, "timed out") {
		t.Errorf("results = %+v", rs)
	}
}

func TestRun_StepSummariesAreOursAndTimed(t *testing.T) {
	script := llm.NewScript(
		llm.Reply(tools(
			countCall("toolu_1"), sampleCall("toolu_2", 2),
			call("toolu_3", "find_customer", `{"query":"Zeynep K"}`), askCall("toolu_4", "Hangi yaka?"),
		)),
	)
	e := newEnv(t, script)
	e.crm.CountFn = func(_ context.Context, _ int, r segment.Rule) (crmclient.Count, error) {
		e.clk.Advance(42 * time.Millisecond)
		return standardCount(r), nil
	}

	e.run(briefInput(exampleBrief))

	const describe = "city is İstanbul and added to cart in the last 30 days and no purchase in the last 30 days"
	want := []composer.StepEvent{
		{Turn: 1, Seq: 1, Tool: "count_audience", Phase: composer.PhaseStart, MS: 0, Summary: describe},
		{Turn: 1, Seq: 1, Tool: "count_audience", Phase: composer.PhaseDone, MS: 42, Summary: describe},
		{Turn: 1, Seq: 2, Tool: "sample_audience", Phase: composer.PhaseStart, Summary: describe},
		{Turn: 1, Seq: 2, Tool: "sample_audience", Phase: composer.PhaseDone, Summary: describe},
		{Turn: 1, Seq: 3, Tool: "find_customer", Phase: composer.PhaseStart, Summary: "Look up a customer"},
		{Turn: 1, Seq: 3, Tool: "find_customer", Phase: composer.PhaseDone, Summary: "Look up a customer"},
		{Turn: 1, Seq: 4, Tool: "ask_marketer", Phase: composer.PhaseStart, Summary: "Ask the marketer"},
		{Turn: 1, Seq: 4, Tool: "ask_marketer", Phase: composer.PhaseDone, Summary: "Ask the marketer"},
	}
	got := eventsAs[composer.StepEvent](t, e.events, composer.EventStep)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("steps (-want +got):\n%s", diff)
	}

	// The propose step.
	script = llm.NewScript(llm.Reply(tools(proposeCall("toolu_1"))))
	e = newEnv(t, script)
	e.run(briefInput(exampleBrief))
	if s := eventAt[composer.StepEvent](t, e.events, composer.EventStep, 0); s.Tool != "propose_campaign" || s.Summary != "Propose campaign" || s.Turn != 1 {
		t.Errorf("propose step = %+v", s)
	}
}

// T14 row 2: the routing slip keys its rows on seq, because turn and tool name
// collide when a turn calls one tool twice.
func TestRun_StepSeqNumbersTheCallsOfARunSoParallelCallsOfOneToolDiffer(t *testing.T) {
	script := llm.NewScript(
		llm.Reply(tools(countCall("toolu_1"), countCall("toolu_2"), sampleCall("toolu_3", 2))),
		llm.Reply(tools(proposeCall("toolu_4", tooLongSMS))),
		llm.Reply(tools(proposeCall("toolu_5"))),
	)
	e := newEnv(t, script)

	res := e.run(briefInput(exampleBrief))

	if res.End != composer.EndProposed {
		t.Fatalf("End = %q (%+v)", res.End, res.Failure)
	}
	type row struct {
		Turn, Seq int
		Tool      string
		Phase     string
	}
	var got []row
	for _, s := range eventsAs[composer.StepEvent](t, e.events, composer.EventStep) {
		got = append(got, row{s.Turn, s.Seq, s.Tool, s.Phase})
	}
	want := []row{
		// Two calls of one tool in one turn: different seqs, each shared by its start and its end.
		{1, 1, "count_audience", composer.PhaseStart}, {1, 1, "count_audience", composer.PhaseDone},
		{1, 2, "count_audience", composer.PhaseStart}, {1, 2, "count_audience", composer.PhaseDone},
		{1, 3, "sample_audience", composer.PhaseStart}, {1, 3, "sample_audience", composer.PhaseDone},
		// Monotonic across turns; a call that fails ends with an error event under the same seq.
		{2, 4, "propose_campaign", composer.PhaseStart}, {2, 4, "propose_campaign", composer.PhaseError},
		{3, 5, "propose_campaign", composer.PhaseStart}, {3, 5, "propose_campaign", composer.PhaseDone},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("steps (-want +got):\n%s", diff)
	}

	// The wire carries it.
	raw, err := json.Marshal(eventAt[composer.StepEvent](t, e.events, composer.EventStep, 0))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"seq":1`) {
		t.Errorf("step event JSON = %s, want a seq", raw)
	}
}

// Seq belongs to a run: the next run of the conversation starts again at 1.
func TestRun_StepSeqStartsAgainAtOneInTheNextRun(t *testing.T) {
	script := llm.NewScript(
		llm.Reply(tools(countCall("toolu_1"), askCall("toolu_2", "Hangi yaka?"))),
		llm.Reply(tools(countCall("toolu_3"))),
		llm.Reply(tools(proposeCall("toolu_4"))),
	)
	e := newEnv(t, script)
	first := e.run(briefInput(exampleBrief))
	if first.End != composer.EndQuestion {
		t.Fatalf("End = %q (%+v), want question", first.End, first.Failure)
	}

	second := e.run(follow(first, nil, composer.KindAnswer, "Avrupa yakası"))

	if second.End != composer.EndProposed {
		t.Fatalf("End = %q (%+v)", second.End, second.Failure)
	}
	steps := eventsAs[composer.StepEvent](t, e.events, composer.EventStep)
	if len(steps) == 0 || steps[0].Seq != 1 {
		t.Errorf("the first step of the second run = %+v, want seq 1", steps)
	}
}
