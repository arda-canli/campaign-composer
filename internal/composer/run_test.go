package composer_test

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/composer"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/proposal"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

func ptr[T any](v T) *T { return &v }

// wantContext is the context message of a brief for the test catalog.
const wantContext = "Today is 2026-11-27.\n" +
	"The CRM holds 5,000 customers.\n" +
	"Cities with customers: Ankara, Antalya, Bursa, İstanbul, İzmir.\n" +
	"Events recorded: cart_add, purchase, product_view.\n" +
	"A rule may name at most 10 customers by id (customer condition)."

// Row 1.
func TestRun_HappyPathCaseBrief(t *testing.T) {
	t1 := llm.WithUsage(tools(countCall("toolu_1")), llm.Usage{InputTokens: 1000, OutputTokens: 100, CacheWriteTokens: 400})
	t2 := llm.WithUsage(tools(sampleCall("toolu_2", 3)), llm.Usage{InputTokens: 50, OutputTokens: 80, CacheReadTokens: 1400})
	t3 := llm.WithUsage(tools(proposeCall("toolu_3")), llm.Usage{InputTokens: 60, OutputTokens: 900, CacheReadTokens: 1500})
	script := llm.NewScript(llm.Reply(t1), llm.Reply(t2), llm.Reply(t3))
	e := newEnv(t, script)

	res := e.run(briefInput(exampleBrief))

	proposalOf(t, res)
	if res.End != composer.EndProposed || res.Failure != nil {
		t.Fatalf("End = %q, Failure = %+v; want a proposal", res.End, res.Failure)
	}
	if res.Turns != 3 || res.Repairs != 0 || res.Nudges != 0 {
		t.Errorf("Turns, Repairs, Nudges = %d, %d, %d; want 3, 0, 0", res.Turns, res.Repairs, res.Nudges)
	}
	if want := (llm.Usage{InputTokens: 1110, OutputTokens: 1080, CacheReadTokens: 2900, CacheWriteTokens: 400}); res.Usage != want {
		t.Errorf("Usage = %+v, want the sum %+v", res.Usage, want)
	}

	// The proposal is the backend's: the rule normalised, the count fresh.
	wantRule := segment.Rule{Conditions: []segment.Condition{
		{Type: "attribute", Field: "city", Op: "in", Values: []string{"İstanbul"}},
		{Type: "event", Event: "cart_add", Op: "occurred_within_days", Days: ptr(30), MinCount: ptr(1)},
		{Type: "event", Event: "purchase", Op: "not_occurred_within_days", Days: ptr(30)},
	}}
	if diff := cmp.Diff(wantRule, res.Proposal.Rule); diff != "" {
		t.Errorf("the proposal's rule is not normalised (-want +got):\n%s", diff)
	}
	if got := e.crm.Counts[len(e.crm.Counts)-1]; !cmp.Equal(got, wantRule) {
		t.Errorf("the fresh count was asked with %+v, want the normalised rule", got)
	}
	if res.Proposal.Count.Total != 1284 || res.Proposal.Count.SMS != 1100 || res.Proposal.Count.Email != 1200 || res.Proposal.Count.Both != 1050 {
		t.Errorf("Count = %+v, want the CRM's fresh count with its overlap", res.Proposal.Count)
	}

	// Events, in order; the drafts interleave with the stream of the last turn.
	keys := eventKeys(e.events)
	wantKeys := []string{
		"step count_audience start", "step count_audience done", "audience",
		"step sample_audience start", "step sample_audience done",
		"step propose_campaign start", "step propose_campaign done",
		"validation ok=true repair=0", "proposal", "done",
	}
	if diff := cmp.Diff(wantKeys, withoutDrafts(keys)); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
	firstDraft := slices.Index(keys, composer.EventDraft)
	if firstDraft < slices.Index(keys, "step sample_audience done") || firstDraft > slices.Index(keys, "step propose_campaign start") {
		t.Errorf("drafts must stream while the proposal is written, before it is executed; events: %v", keys)
	}
	final := map[string]string{}
	for _, ev := range eventsAs[composer.DraftEvent](t, e.events, composer.EventDraft) {
		final[ev.Field] = ev.Text
	}
	p := validProposal()
	wantDrafts := map[string]string{
		"name": p.Name, "audience_summary": p.AudienceSummary,
		"sms_body": p.SMSBody, "email_subject": p.EmailSubject, "email_body": p.EmailBody,
		// A proposal with no alternate still writes its (empty) alt_ strings.
		"alt_sms_body": "", "alt_email_subject": "", "alt_email_body": "",
	}
	if diff := cmp.Diff(wantDrafts, final); diff != "" {
		t.Errorf("the last draft text of each field must equal the copy (-want +got):\n%s", diff)
	}
	aud := eventAt[composer.AudienceEvent](t, e.events, composer.EventAudience, 0)
	if aud.Total != 1284 || aud.SMS != 1100 || aud.Email != 1200 || aud.Both != 1050 || aud.Description == "" {
		t.Errorf("audience event = %+v", aud)
	}
	prop := eventAt[composer.ProposalEvent](t, e.events, composer.EventProposal, 0)
	if prop.Count.Both != 1050 {
		t.Errorf("proposal event count = %+v, want the overlap the CRM counted", prop.Count)
	}
	// The UI is shown how many names have letters outside GSM-7, as the CRM
	// counted them, which is what the SMS's parts depend on.
	if diff := cmp.Diff(&crmclient.ChannelInts{SMS: 120, Email: 340}, prop.Count.NonGSMNames); diff != "" {
		t.Errorf("proposal event count.NonGSMNames (-want +got):\n%s", diff)
	}
	if prop.Count.Total != 1284 || prop.Name != p.Name || prop.SMSBody != p.SMSBody || prop.Description != res.Proposal.Description {
		t.Errorf("proposal event = %+v", prop)
	}

	// What to persist: the whole conversation of this run, in order.
	if diff := cmp.Diff([]llm.Role{"user", "system", "assistant", "user", "assistant", "user", "assistant"}, roles(res.Appended)); diff != "" {
		t.Fatalf("Appended roles (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]llm.Block{{Type: llm.BlockText, Text: "The marketer's brief:\n" + exampleBrief}}, res.Appended[0].Blocks); diff != "" {
		t.Errorf("the brief message (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]llm.Block{{Type: llm.BlockText, Text: wantContext}}, res.Appended[1].Blocks); diff != "" {
		t.Errorf("the context message (-want +got):\n%s", diff)
	}
	for i, turn := range []llm.Turn{t1, t2, t3} {
		if got := res.Appended[2+2*i].Raw; string(got) != string(turn.Raw) {
			t.Errorf("Appended[%d] is not the model's raw content, byte for byte:\n%s", 2+2*i, got)
		}
	}
	countRes := results(res.Appended[3])
	if len(countRes) != 1 || countRes[0].ToolUseID != "toolu_1" || countRes[0].IsError {
		t.Fatalf("results of the count turn = %+v", countRes)
	}
	body := decodeObject(t, countRes[0].Content)
	if body["total"] != 1284.0 || body["sms"] != 1100.0 || body["email"] != 1200.0 || body["description"] == "" {
		t.Errorf("count result = %s", countRes[0].Content)
	}
	// Claude sees the overlap too, so it can say "1,050 reachable on both"
	// without working it out from numbers that cannot give it.
	if body["both"] != 1050.0 {
		t.Errorf("count result has no overlap: %s", countRes[0].Content)
	}
	if diff := cmp.Diff(map[string]any{"sms": 9.0, "email": 9.0}, body["max_first_name_len"]); diff != "" {
		t.Errorf("max_first_name_len (-want +got):\n%s", diff)
	}
	if _, ok := body["rule"].(map[string]any); !ok {
		t.Errorf("count result has no rule: %s", countRes[0].Content)
	}
	assertCompact(t, countRes[0].Content)

	want := []composer.Owed{{ToolUseID: "toolu_3", ToolName: "propose_campaign", Fill: true}}
	if diff := cmp.Diff(want, res.Owed); diff != "" {
		t.Errorf("Owed (-want +got):\n%s", diff)
	}

	reqs := requests(t, script, 3)
	if len(reqs) != 3 {
		t.Fatalf("%d requests, want 3", len(reqs))
	}
	for i, r := range reqs {
		if r.MaxTokens != 16000 || r.Effort != "medium" {
			t.Errorf("request %d: MaxTokens = %d, Effort = %q; want 16000, medium", i, r.MaxTokens, r.Effort)
		}
	}
	if diff := cmp.Diff([]llm.Role{"user", "system"}, roles(reqs[0].Messages)); diff != "" {
		t.Errorf("the first request is the brief and its context (-want +got):\n%s", diff)
	}
}

// assertCompact checks that a tool result has no whitespace outside strings,
// which is what costs tokens for nothing.
func assertCompact(t *testing.T, s string) {
	t.Helper()
	var b bytes.Buffer
	if err := json.Compact(&b, []byte(s)); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, s)
	}
	if b.String() != s {
		t.Errorf("a tool result must be compact JSON:\n%s", s)
	}
}

// Row 2.
func TestRun_ParallelCallsRunInOrderAndAnswerInOneMessage(t *testing.T) {
	script := llm.NewScript(
		llm.Reply(tools(countCall("toolu_1"), sampleCall("toolu_2", 2))),
		llm.Reply(tools(proposeCall("toolu_3"))),
	)
	e := newEnv(t, script)

	res := e.run(briefInput(exampleBrief))

	if res.End != composer.EndProposed {
		t.Fatalf("End = %q (%+v)", res.End, res.Failure)
	}
	if diff := cmp.Diff([]string{"count", "sample", "count"}, e.crm.Order); diff != "" {
		t.Errorf("the CRM calls (-want +got); the two tools run in order, then the proposal's recount:\n%s", diff)
	}
	if diff := cmp.Diff([]llm.Role{"user", "system", "assistant", "user", "assistant"}, roles(res.Appended)); diff != "" {
		t.Fatalf("Appended roles (-want +got):\n%s", diff)
	}
	rs := results(res.Appended[3])
	if len(rs) != 2 || rs[0].ToolUseID != "toolu_1" || rs[1].ToolUseID != "toolu_2" {
		t.Fatalf("both results go in one user message, in order: %+v", rs)
	}
	if len(res.Appended[3].Blocks) != 2 {
		t.Errorf("the results message holds %d blocks, want only the two results", len(res.Appended[3].Blocks))
	}
	if got := customersOf(t, rs[1].Content); len(got) != 2 {
		t.Errorf("sample result = %s", rs[1].Content)
	}
}

// Row 3.
func TestRun_RepairsAnInvalidProposal(t *testing.T) {
	script := llm.NewScript(
		llm.Reply(tools(proposeCall("toolu_1", tooLongSMS))),
		llm.Reply(tools(proposeCall("toolu_2"))),
	)
	e := newEnv(t, script)

	res := e.run(briefInput(exampleBrief))

	if res.End != composer.EndProposed || res.Repairs != 1 || res.Turns != 2 {
		t.Fatalf("End = %q, Repairs = %d, Turns = %d; want proposed, 1, 2 (%+v)", res.End, res.Repairs, res.Turns, res.Failure)
	}
	reqs := requests(t, script, 2)
	last := reqs[1].Messages[len(reqs[1].Messages)-1]
	rs := results(last)
	if len(rs) != 1 || !rs[0].IsError || rs[0].ToolUseID != "toolu_1" {
		t.Fatalf("the repair request must end with the error result: %+v", last)
	}
	if diff := cmp.Diff([]string{"sms_body too_long"}, issueKeys(t, rs[0].Content)); diff != "" {
		t.Errorf("issues (-want +got):\n%s", diff)
	}
	const wantMsg = "sms_body is 171 characters for the longest first name in this audience (9 characters); the limit is 160"
	if !strings.Contains(rs[0].Content, wantMsg) {
		t.Errorf("the issue must tell Claude the number that matters:\n%s", rs[0].Content)
	}
	assertCompact(t, rs[0].Content)

	wantKeys := []string{
		"step propose_campaign start", "step propose_campaign error", "validation ok=false repair=1",
		"step propose_campaign start", "step propose_campaign done", "validation ok=true repair=1",
		"proposal", "done",
	}
	if diff := cmp.Diff(wantKeys, withoutDrafts(eventKeys(e.events))); diff != "" {
		t.Errorf("events (-want +got):\n%s", diff)
	}
	v := eventAt[composer.ValidationEvent](t, e.events, composer.EventValidation, 0)
	if len(v.Issues) != 1 || v.Issues[0].Field != "sms_body" {
		t.Errorf("validation event issues = %+v", v.Issues)
	}
	if diff := cmp.Diff([]llm.Role{"user", "system", "assistant", "user", "assistant"}, roles(res.Appended)); diff != "" {
		t.Errorf("Appended roles (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]composer.Owed{{ToolUseID: "toolu_2", ToolName: "propose_campaign", Fill: true}}, res.Owed); diff != "" {
		t.Errorf("Owed (-want +got):\n%s", diff)
	}
}

func TestRun_FailsAfterThreeInvalidProposals(t *testing.T) {
	script := llm.NewScript(
		llm.Reply(tools(proposeCall("toolu_1", tooLongSMS))),
		llm.Reply(tools(proposeCall("toolu_2", tooLongSMS))),
		llm.Reply(tools(proposeCall("toolu_3", tooLongSMS))),
	)
	e := newEnv(t, script)

	res := e.run(briefInput(exampleBrief))

	if res.End != composer.EndFailed || failure(res).Code != composer.CodeInvalidAfterRepairs {
		t.Fatalf("End = %q, Failure = %+v; want failed invalid_after_repairs", res.End, res.Failure)
	}
	if res.Repairs != 3 || res.Turns != 3 {
		t.Errorf("Repairs = %d, Turns = %d; want 3, 3", res.Repairs, res.Turns)
	}
	var keys []string
	for _, is := range failure(res).Issues {
		keys = append(keys, is.Field+" "+is.Code)
	}
	if diff := cmp.Diff([]string{"sms_body too_long"}, keys); diff != "" {
		t.Errorf("the failure carries the last issues (-want +got):\n%s", diff)
	}
	if failure(res).Message == "" || res.Proposal != nil {
		t.Errorf("Message = %q, Proposal = %v", failure(res).Message, res.Proposal)
	}
	if len(res.Appended) != 0 || len(res.Owed) != 0 {
		t.Errorf("a failed run changes nothing: Appended = %d messages, Owed = %+v", len(res.Appended), res.Owed)
	}
	errEv := eventAt[composer.ErrorEvent](t, e.events, composer.EventError, 0)
	if errEv.Code != composer.CodeInvalidAfterRepairs || errEv.Message != failure(res).Message {
		t.Errorf("error event = %+v", errEv)
	}
}

// Row 4.
func TestRun_InvalidJSONIsNotAppendedAndGetsItsOwnBudget(t *testing.T) {
	cut := call("toolu_1", "propose_campaign", `{"name":"Sepet","rule":{"conditions":[{"type":"att`)
	t.Run("a valid proposal after one cut-off input", func(t *testing.T) {
		script := llm.NewScript(llm.Reply(tools(cut)), llm.Reply(tools(proposeCall("toolu_2"))))
		e := newEnv(t, script)

		res := e.run(briefInput(exampleBrief))

		if res.End != composer.EndProposed || res.Repairs != 0 || res.Turns != 2 {
			t.Fatalf("End = %q, Repairs = %d, Turns = %d; want proposed, 0, 2 (%+v)", res.End, res.Repairs, res.Turns, res.Failure)
		}
		reqs := requests(t, script, 2)
		if diff := cmp.Diff(reqs[0], reqs[1]); diff != "" {
			t.Errorf("the re-issue must equal the request before it, nothing appended (-first +second):\n%s", diff)
		}
		if diff := cmp.Diff([]llm.Role{"user", "system", "assistant"}, roles(res.Appended)); diff != "" {
			t.Errorf("Appended roles (-want +got):\n%s", diff)
		}
		if string(res.Appended[2].Raw) == string(tools(cut).Raw) {
			t.Error("the cut-off turn was appended")
		}
	})

	t.Run("two in a row fail the run", func(t *testing.T) {
		script := llm.NewScript(llm.Reply(tools(cut)), llm.Reply(tools(call("toolu_2", "propose_campaign", `{"name":`))))
		e := newEnv(t, script)

		res := e.run(briefInput(exampleBrief))

		if res.End != composer.EndFailed || failure(res).Code != composer.CodeInvalidJSON || res.Turns != 2 {
			t.Fatalf("End = %q, Failure = %+v, Turns = %d; want failed invalid_json after 2 turns", res.End, res.Failure, res.Turns)
		}
		if len(res.Appended) != 0 {
			t.Errorf("Appended = %d messages, want none", len(res.Appended))
		}
	})

	t.Run("it does not use up the repair budget", func(t *testing.T) {
		script := llm.NewScript(
			llm.Reply(tools(proposeCall("toolu_1", tooLongSMS))),
			llm.Reply(tools(cut)),
			llm.Reply(tools(proposeCall("toolu_3"))),
		)
		e := newEnv(t, script)

		res := e.run(briefInput(exampleBrief))

		if res.End != composer.EndProposed || res.Repairs != 1 {
			t.Fatalf("End = %q, Repairs = %d (%+v)", res.End, res.Repairs, res.Failure)
		}
	})
}

// Row 5.
func TestRun_NudgesOnceWhenClaudeAnswersInText(t *testing.T) {
	const nudge = "The marketer sees none of your text. Call propose_campaign now with the proposal, or ask_marketer with one question if you cannot propose."
	text := llm.TextTurn("Here is my proposal in plain text.")

	t.Run("a proposal after the nudge", func(t *testing.T) {
		script := llm.NewScript(llm.Reply(text), llm.Reply(tools(proposeCall("toolu_1"))))
		e := newEnv(t, script)

		res := e.run(briefInput(exampleBrief))

		if res.End != composer.EndProposed || res.Nudges != 1 {
			t.Fatalf("End = %q, Nudges = %d (%+v)", res.End, res.Nudges, res.Failure)
		}
		if diff := cmp.Diff([]llm.Role{"user", "system", "assistant", "user", "assistant"}, roles(res.Appended)); diff != "" {
			t.Fatalf("Appended roles (-want +got):\n%s", diff)
		}
		if diff := cmp.Diff([]llm.Block{{Type: llm.BlockText, Text: nudge}}, res.Appended[3].Blocks); diff != "" {
			t.Errorf("the nudge (-want +got):\n%s", diff)
		}
		if string(res.Appended[2].Raw) != string(text.Raw) {
			t.Error("the text turn must be kept as the model returned it")
		}
	})

	t.Run("a second end_turn fails without a second nudge", func(t *testing.T) {
		script := llm.NewScript(llm.Reply(text), llm.Reply(text))
		e := newEnv(t, script)

		res := e.run(briefInput(exampleBrief))

		if res.End != composer.EndFailed || failure(res).Code != composer.CodeNoProposal || res.Turns != 2 {
			t.Fatalf("End = %q, Failure = %+v, Turns = %d", res.End, res.Failure, res.Turns)
		}
		if n := len(script.Requests()); n != 2 {
			t.Errorf("%d requests, want 2: no request after the failure", n)
		}
	})
}

// Row 6.
func TestRun_StopReasons(t *testing.T) {
	t.Run("max_tokens is re-issued with double the budget and not appended", func(t *testing.T) {
		cutOff := llm.WithStop(llm.TextTurn("thinking too long"), llm.StopMaxTokens, "")
		script := llm.NewScript(llm.Reply(cutOff), llm.Reply(tools(proposeCall("toolu_1"))))
		e := newEnv(t, script)

		res := e.run(briefInput(exampleBrief))

		if res.End != composer.EndProposed || res.Turns != 2 {
			t.Fatalf("End = %q, Turns = %d (%+v)", res.End, res.Turns, res.Failure)
		}
		reqs := requests(t, script, 2)
		if reqs[0].MaxTokens != 16000 || reqs[1].MaxTokens != 32000 {
			t.Errorf("MaxTokens = %d then %d, want 16000 then 32000", reqs[0].MaxTokens, reqs[1].MaxTokens)
		}
		if diff := cmp.Diff(reqs[0].Messages, reqs[1].Messages); diff != "" {
			t.Errorf("the cut-off turn must not be appended (-first +second):\n%s", diff)
		}
		if diff := cmp.Diff([]llm.Role{"user", "system", "assistant"}, roles(res.Appended)); diff != "" {
			t.Errorf("Appended roles (-want +got):\n%s", diff)
		}
	})

	t.Run("the doubled budget is capped", func(t *testing.T) {
		cutOff := llm.WithStop(llm.TextTurn("x"), llm.StopMaxTokens, "")
		script := llm.NewScript(llm.Reply(cutOff), llm.Reply(tools(proposeCall("toolu_1"))))
		e := newEnv(t, script, withBudgets(func(b *composer.Budgets) { b.MaxTokens = 20000 }))

		e.run(briefInput(exampleBrief))

		reqs := requests(t, script, 2)
		if reqs[0].MaxTokens != 20000 || reqs[1].MaxTokens != 32000 {
			t.Errorf("MaxTokens = %d then %d, want 20000 then the cap 32000", reqs[0].MaxTokens, reqs[1].MaxTokens)
		}
	})

	t.Run("a second max_tokens fails the run", func(t *testing.T) {
		cutOff := llm.WithStop(llm.ToolUseTurn(call("toolu_1", "propose_campaign", `{"name":"Sep`)), llm.StopMaxTokens, "")
		script := llm.NewScript(llm.Reply(cutOff), llm.Reply(cutOff))
		e := newEnv(t, script)

		res := e.run(briefInput(exampleBrief))

		if res.End != composer.EndFailed || failure(res).Code != composer.CodeOutputLimit || res.Turns != 2 {
			t.Fatalf("End = %q, Failure = %+v, Turns = %d", res.End, res.Failure, res.Turns)
		}
		if len(e.crm.Order) != 0 {
			t.Errorf("a cut-off turn must never run tools: %v", e.crm.Order)
		}
	})

	t.Run("a refusal fails the run and never runs tools, even with a tool_use block", func(t *testing.T) {
		refused := llm.WithStop(tools(countCall("toolu_1")), llm.StopRefusal, "category: policy")
		script := llm.NewScript(llm.Reply(refused))
		e := newEnv(t, script)

		res := e.run(briefInput(exampleBrief))

		if res.End != composer.EndFailed || failure(res).Code != composer.CodeDeclined {
			t.Fatalf("End = %q, Failure = %+v", res.End, res.Failure)
		}
		if !strings.Contains(failure(res).Message, "category: policy") {
			t.Errorf("Message = %q, want the stop details in it", failure(res).Message)
		}
		if len(e.crm.Order) != 0 {
			t.Errorf("a refusal must never run tools: %v", e.crm.Order)
		}
		for _, k := range eventKeys(e.events) {
			if strings.HasPrefix(k, "step") {
				t.Errorf("a refusal must show no step: %v", eventKeys(e.events))
			}
		}
	})

	for _, stop := range []llm.StopReason{llm.StopPauseTurn, "something_new"} {
		t.Run("stop reason "+string(stop), func(t *testing.T) {
			script := llm.NewScript(llm.Reply(llm.WithStop(llm.TextTurn("x"), stop, "")))
			e := newEnv(t, script)

			res := e.run(briefInput(exampleBrief))

			if res.End != composer.EndFailed || failure(res).Code != composer.CodeUnexpectedStop {
				t.Fatalf("End = %q, Failure = %+v", res.End, res.Failure)
			}
			if !strings.Contains(e.logs.String(), string(stop)) {
				t.Errorf("the raw stop reason must be logged:\n%s", e.logs.String())
			}
		})
	}

	t.Run("a tool_use stop reason without a tool_use block is unexpected", func(t *testing.T) {
		bad := llm.WithStop(llm.TextTurn("x"), llm.StopToolUse, "")
		e := newEnv(t, llm.NewScript(llm.Reply(bad)))

		res := e.run(briefInput(exampleBrief))

		if res.End != composer.EndFailed || failure(res).Code != composer.CodeUnexpectedStop {
			t.Fatalf("End = %q, Failure = %+v", res.End, res.Failure)
		}
	})

	t.Run("an end_turn that carries a tool_use block is unexpected", func(t *testing.T) {
		bad := llm.WithStop(tools(countCall("toolu_1")), llm.StopEndTurn, "")
		e := newEnv(t, llm.NewScript(llm.Reply(bad)))

		res := e.run(briefInput(exampleBrief))

		if res.End != composer.EndFailed || failure(res).Code != composer.CodeUnexpectedStop {
			t.Fatalf("End = %q, Failure = %+v", res.End, res.Failure)
		}
	})
}

// Row 7.
func TestRun_AskMarketerEndsTheRunAndTheAnswerComesAsUserText(t *testing.T) {
	const answer = "Sadece Avrupa yakası"
	script := llm.NewScript(
		llm.Reply(tools(countCall("toolu_1"), askCall("toolu_2", "Avrupa yakası mı, tüm İstanbul mu?"))),
		llm.Reply(tools(proposeCall("toolu_3"))),
	)
	e := newEnv(t, script)

	first := e.run(briefInput(exampleBrief))

	if first.End != composer.EndQuestion || first.Question != "Avrupa yakası mı, tüm İstanbul mu?" {
		t.Fatalf("End = %q, Question = %q (%+v)", first.End, first.Question, first.Failure)
	}
	if diff := cmp.Diff([]string{
		"step count_audience start", "step count_audience done", "audience",
		"step ask_marketer start", "step ask_marketer done", "question", "done",
	}, eventKeys(e.events)); diff != "" {
		t.Errorf("events of the question run (-want +got):\n%s", diff)
	}
	if q := eventAt[composer.QuestionEvent](t, e.events, composer.EventQuestion, 0); q.Text != first.Question {
		t.Errorf("question event = %+v", q)
	}
	if len(first.Owed) != 2 || first.Owed[0].ToolUseID != "toolu_1" || first.Owed[0].Fill || first.Owed[0].Content == "" ||
		first.Owed[1].ToolUseID != "toolu_2" || first.Owed[1].ToolName != "ask_marketer" || !first.Owed[1].Fill || first.Owed[1].Content != "" {
		t.Fatalf("Owed must hold the sibling's result and ask_marketer's to fill: %+v", first.Owed)
	}
	if diff := cmp.Diff([]llm.Role{"user", "system", "assistant"}, roles(first.Appended)); diff != "" {
		t.Errorf("Appended roles (-want +got):\n%s", diff)
	}

	// The marketer answers; the same engine continues the same conversation.
	second := e.run(follow(first, nil, composer.KindAnswer, answer))

	if second.End != composer.EndProposed {
		t.Fatalf("End = %q (%+v)", second.End, second.Failure)
	}
	reqs := requests(t, script, 2)
	msgs := reqs[1].Messages
	if len(msgs) != 4 {
		t.Fatalf("the answer run's request has %d messages, want the history (3) and one user message", len(msgs))
	}
	user := msgs[3]
	want := []llm.Block{
		{Type: llm.BlockToolResult, ToolUseID: "toolu_1", Content: first.Owed[0].Content},
		{Type: llm.BlockToolResult, ToolUseID: "toolu_2", Content: `{"status":"answered","note":"the marketer's answer is in their message below"}`},
		{Type: llm.BlockText, Text: "The marketer answers your question:\n" + answer},
	}
	if user.Role != llm.RoleUser {
		t.Errorf("role = %q", user.Role)
	}
	if diff := cmp.Diff(want, user.Blocks); diff != "" {
		t.Errorf("the answer message (-want +got):\n%s", diff)
	}
	for i, r := range reqs {
		for j, m := range r.Messages {
			for _, b := range results(m) {
				if strings.Contains(b.Content, "Avrupa") {
					t.Errorf("request %d, messages[%d]: the answer is inside a tool_result: %s", i, j, b.Content)
				}
			}
		}
	}
	if diff := cmp.Diff([]llm.Role{"user", "assistant"}, roles(second.Appended)); diff != "" {
		t.Errorf("Appended roles of the answer run (-want +got):\n%s", diff)
	}
}

// Row 8.
func TestRun_RefineKeepsThePrefixAndPutsTheDateAfterTheUserMessage(t *testing.T) {
	script := llm.NewScript(
		llm.Reply(tools(proposeCall("toolu_1"))),
		llm.Reply(tools(proposeCall("toolu_2", func(in *proposal.Input) { in.SMSBody = "Selam {{first_name}}, %30 indirim seni bekliyor." }))),
		llm.Reply(tools(proposeCall("toolu_3"))),
		llm.Reply(tools(proposeCall("toolu_4"))),
	)
	e := newEnv(t, script)

	r1 := e.run(briefInput(exampleBrief))
	if r1.End != composer.EndProposed {
		t.Fatalf("run 1: End = %q (%+v)", r1.End, r1.Failure)
	}
	history := slices.Clone(r1.Appended)

	// Run 2: the same day, with the owed result filled by the run layer and
	// two manual edits.
	owed := slices.Clone(r1.Owed)
	owed[0].Content = "saved as draft v3, 1,284 people"
	in2 := composer.RunInput{
		History: history, Owed: owed, Kind: composer.KindMessage, Text: "Daha kısa yap",
		Edits: []composer.Edit{
			{Field: "sms_body", Before: "Selam {{first_name}}", After: "Merhaba {{first_name}}"},
			{Field: "email_subject", Before: "Merhaba", After: `Selam "dostum"`},
		},
		Brief: exampleBrief, Today: day(2026, time.November, 27), LastToday: day(2026, time.November, 27), CustomerCount: 5000,
	}
	r2 := e.run(in2)
	if r2.End != composer.EndProposed {
		t.Fatalf("run 2: End = %q (%+v)", r2.End, r2.Failure)
	}
	reqs := requests(t, script, 2)
	user := reqs[1].Messages[len(reqs[1].Messages)-1]
	if user.Role != llm.RoleUser {
		t.Fatalf("the refine request must end with the user message, got %q", user.Role)
	}
	wantBlocks := []llm.Block{
		{Type: llm.BlockToolResult, ToolUseID: "toolu_1", Content: "saved as draft v3, 1,284 people"},
		{Type: llm.BlockText, Text: "The marketer edited the draft since your last proposal:\n" +
			`- sms_body: "Selam {{first_name}}" → "Merhaba {{first_name}}"` + "\n" +
			`- email_subject: "Merhaba" → "Selam \"dostum\""`},
		{Type: llm.BlockText, Text: "The marketer says:\nDaha kısa yap"},
	}
	if diff := cmp.Diff(wantBlocks, user.Blocks); diff != "" {
		t.Errorf("the refine message (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]llm.Role{"user", "assistant"}, roles(r2.Appended)); diff != "" {
		t.Errorf("Appended roles of a same-day refine (-want +got):\n%s", diff)
	}
	history = append(history, r2.Appended...)

	// Run 3: the next day. The date follows the user message as a system
	// message and is the last entry of the request.
	owed = slices.Clone(r2.Owed)
	owed[0].Content = "saved as draft v4, 1,284 people"
	in3 := composer.RunInput{
		History: history, Owed: owed, Kind: composer.KindMessage, Text: "Yarın için güncelle",
		Brief: exampleBrief, Today: day(2026, time.November, 28), LastToday: day(2026, time.November, 27), CustomerCount: 5000,
	}
	r3 := e.run(in3)
	if r3.End != composer.EndProposed {
		t.Fatalf("run 3: End = %q (%+v)", r3.End, r3.Failure)
	}
	if diff := cmp.Diff([]llm.Role{"user", "system", "assistant"}, roles(r3.Appended)); diff != "" {
		t.Fatalf("Appended roles of a next-day refine (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]llm.Block{{Type: llm.BlockText, Text: "Today is 2026-11-28."}}, r3.Appended[1].Blocks); diff != "" {
		t.Errorf("the date message (-want +got):\n%s", diff)
	}
	reqs = requests(t, script, 3)
	msgs := reqs[2].Messages
	if n := len(msgs); msgs[n-1].Role != llm.RoleSystem || msgs[n-2].Role != llm.RoleUser {
		t.Errorf("the date must be the last entry of the request, after the user message: %v", roles(msgs))
	}
	history = append(history, r3.Appended...)

	// Run 4: the same day as run 3. The date message of run 3 is replayed in
	// place and no second one is added.
	owed = slices.Clone(r3.Owed)
	owed[0].Content = "saved as draft v5, 1,284 people"
	r4 := e.run(composer.RunInput{
		History: history, Owed: owed, Kind: composer.KindMessage, Text: "Tamam, son hali",
		Brief: exampleBrief, Today: day(2026, time.November, 28), LastToday: day(2026, time.November, 28), CustomerCount: 5000,
	})
	if r4.End != composer.EndProposed {
		t.Fatalf("run 4: End = %q (%+v)", r4.End, r4.Failure)
	}
	reqs = requests(t, script, 4)
	msgs = reqs[3].Messages
	if got := roles(msgs); got[len(got)-1] != llm.RoleUser {
		t.Errorf("run 4's request must end with its user message: %v", got)
	}
	var system []string
	for _, m := range msgs {
		if m.Role == llm.RoleSystem {
			system = append(system, m.Blocks[0].Text)
		}
	}
	if len(system) != 2 || system[0] != wantContext || system[1] != "Today is 2026-11-28." {
		t.Errorf("run 4's request must hold the brief's context and run 3's date, once each, unchanged: %q", system)
	}
}

// A failed run is as if it never happened: the caller keeps the conversation
// and the owed results it had, and can ask again from them.
func TestRun_AFailedRefineLeavesTheConversationAsItWas(t *testing.T) {
	first := newEnv(t, llm.NewScript(llm.Reply(tools(proposeCall("toolu_1")))))
	r1 := first.run(briefInput(exampleBrief))
	owed := slices.Clone(r1.Owed)
	owed[0].Content = "saved as draft v1, 1,284 people"
	refine := composer.RunInput{
		History: r1.Appended, Owed: owed, Kind: composer.KindMessage, Text: "Daha kısa yap",
		Brief: exampleBrief, Today: day(2026, time.November, 27), LastToday: day(2026, time.November, 27), CustomerCount: 5000,
	}

	down := newEnv(t, llm.NewScript(llm.Fail(&llm.APIError{Kind: llm.ErrOverloaded, Status: 529})))
	failed := down.run(refine)

	if failed.End != composer.EndFailed || len(failed.Appended) != 0 {
		t.Fatalf("End = %q, Appended = %d messages; want failed and nothing to persist", failed.End, len(failed.Appended))
	}
	if diff := cmp.Diff(owed, failed.Owed); diff != "" {
		t.Errorf("Owed must stay what the caller passed in (-want +got):\n%s", diff)
	}

	// The same conversation and owed results are good for another try.
	retry := newEnv(t, llm.NewScript(llm.Reply(tools(proposeCall("toolu_2")))))
	again := retry.run(refine)

	if again.End != composer.EndProposed {
		t.Fatalf("the retry: End = %q (%+v)", again.End, again.Failure)
	}
}

func TestRun_AnAnswerCarriesTheEditsToo(t *testing.T) {
	script := llm.NewScript(llm.Reply(tools(askCall("toolu_1", "Hangi yaka?"))), llm.Reply(tools(proposeCall("toolu_2"))))
	e := newEnv(t, script)
	first := e.run(briefInput(exampleBrief))
	in := follow(first, nil, composer.KindAnswer, "Avrupa")
	in.Edits = []composer.Edit{{Field: "name", Before: "A", After: "B"}}

	res := e.run(in)

	if res.End != composer.EndProposed {
		t.Fatalf("End = %q (%+v)", res.End, res.Failure)
	}
	msgs := requests(t, script, 2)[1].Messages
	blocks := msgs[len(msgs)-1].Blocks
	if len(blocks) != 3 || blocks[1].Text != "The marketer edited the draft since your last proposal:\n- name: \"A\" → \"B\"" ||
		blocks[2].Text != "The marketer answers your question:\nAvrupa" {
		t.Errorf("blocks = %+v; want the result, the edits, then the answer", blocks)
	}
}
