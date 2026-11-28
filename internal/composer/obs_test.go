package composer_test

import (
	"bufio"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/composer"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
)

// logLines decodes the JSON log lines of an env.
func logLines(t *testing.T, e *env) []map[string]any {
	t.Helper()
	var out []map[string]any
	sc := bufio.NewScanner(strings.NewReader(e.logs.String()))
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("a log line is not JSON: %v\n%s", err, sc.Text())
		}
		out = append(out, m)
	}
	return out
}

func lines(all []map[string]any, msg string) []map[string]any {
	var out []map[string]any
	for _, m := range all {
		if m["msg"] == msg {
			out = append(out, m)
		}
	}
	return out
}

// Row 13: every env also checks, in its cleanup, that no brief, copy,
// customer name, masked contact or answer reached a log line. This test makes
// sure that check is not vacuous: the logs exist, they say what happened,
// and the run touched all of the private text above.
func TestLogs_OneLinePerTurnAndOnePerRunAndNothingPrivate(t *testing.T) {
	script := llm.NewScript(
		llm.Reply(llm.WithUsage(tools(countCall("toolu_1"), sampleCall("toolu_2", 2), call("toolu_3", "find_customer", `{"query":"Zeynep"}`)),
			llm.Usage{InputTokens: 10, OutputTokens: 20, CacheReadTokens: 30, CacheWriteTokens: 40})),
		llm.Reply(tools(proposeCall("toolu_4", tooLongSMS))),
		llm.Reply(tools(proposeCall("toolu_5"))),
	)
	e := newEnv(t, script)

	res := e.run(briefInput(exampleBrief))
	if res.End != composer.EndProposed {
		t.Fatalf("End = %q (%+v)", res.End, res.Failure)
	}

	all := logLines(t, e)
	turns := lines(all, "composer turn")
	if len(turns) != 3 {
		t.Fatalf("%d turn lines, want 3:\n%s", len(turns), e.logs.String())
	}
	first := turns[0]
	want := map[string]any{
		"turn": 1.0, "stop_reason": "tool_use", "prompt_version": "v2",
		"input_tokens": 10.0, "output_tokens": 20.0, "cache_read_tokens": 30.0, "cache_write_tokens": 40.0,
	}
	for k, v := range want {
		if first[k] != v {
			t.Errorf("turn line %s = %v, want %v:\n%v", k, first[k], v, first)
		}
	}
	if diff := cmp.Diff([]any{"count_audience", "sample_audience", "find_customer"}, first["tools"]); diff != "" {
		t.Errorf("the tools of the turn (-want +got):\n%s", diff)
	}
	if _, ok := first["ms"]; !ok {
		t.Errorf("turn line has no ms: %v", first)
	}

	ends := lines(all, "composer run ended")
	if len(ends) != 1 {
		t.Fatalf("%d run-end lines, want 1", len(ends))
	}
	end := ends[0]
	if end["end"] != "proposed" || end["turns"] != 3.0 || end["repairs"] != 1.0 || end["prompt_version"] != "v2" {
		t.Errorf("run-end line = %v", end)
	}

	// An unknown tool name is model text: it must not be logged as is.
	script2 := llm.NewScript(llm.Reply(tools(call("toolu_1", "Zeynep-send-everything", `{}`))), llm.Reply(tools(proposeCall("toolu_2"))))
	e2 := newEnv(t, script2)
	e2.run(briefInput(exampleBrief))
	if strings.Contains(e2.logs.String(), "Zeynep-send-everything") {
		t.Errorf("a tool name chosen by the model was logged:\n%s", e2.logs.String())
	}
}

func TestLogs_FailuresAreLoggedWithoutTheirContent(t *testing.T) {
	script := llm.NewScript(
		llm.Reply(tools(proposeCall("toolu_1", tooLongSMS))),
		llm.Reply(tools(proposeCall("toolu_2", tooLongSMS))),
		llm.Reply(tools(proposeCall("toolu_3", tooLongSMS))),
	)
	e := newEnv(t, script)

	e.run(briefInput(exampleBrief))

	ends := lines(logLines(t, e), "composer run ended")
	if len(ends) != 1 || ends[0]["end"] != "failed" || ends[0]["code"] != composer.CodeInvalidAfterRepairs {
		t.Fatalf("run-end lines = %v", ends)
	}
	if strings.Contains(e.logs.String(), "too_long_worst_case") && strings.Contains(e.logs.String(), "aaaaaaaa") {
		t.Errorf("issues carry Claude's text and must not be logged:\n%s", e.logs.String())
	}
}

func TestMetrics(t *testing.T) {
	cutOff := llm.WithStop(llm.TextTurn("x"), llm.StopMaxTokens, "")
	withDrop := llm.WithUsage(tools(countCall("toolu_1"), sampleCall("toolu_2", 1), call("toolu_3", "nope", `{}`)), llm.Usage{InputTokens: 5, OutputTokens: 7, CacheReadTokens: 11, CacheWriteTokens: 13})
	withDrop.InputTransformations = []llm.Transformation{
		{Type: "thinking_dropped", Reason: "prefix_binding_mismatch", Path: "messages[2]"},
		{Type: "something_else", Reason: "x"},
	}
	script := llm.NewScript(
		llm.Reply(cutOff),
		llm.Reply(withDrop),
		llm.Reply(tools(proposeCall("toolu_4", tooLongSMS))),
		llm.Reply(tools(proposeCall("toolu_5"))),
	)
	e := newEnv(t, script)

	res := e.run(briefInput(exampleBrief))
	if res.End != composer.EndProposed {
		t.Fatalf("End = %q (%+v)", res.End, res.Failure)
	}

	count := func(name string, labels map[string]string) float64 { return metric(t, e.reg, name, labels) }
	checks := []struct {
		name   string
		labels map[string]string
		want   float64
	}{
		{"composer_runs_total", map[string]string{"end": "proposed"}, 1},
		{"composer_runs_total", map[string]string{"end": "failed"}, 0},
		{"composer_turns", nil, 1}, // one observation: 4
		{"composer_repairs_total", nil, 1},
		{"composer_tool_calls_total", map[string]string{"tool": "count_audience", "result": "ok"}, 1},
		{"composer_tool_calls_total", map[string]string{"tool": "sample_audience", "result": "ok"}, 1},
		{"composer_tool_calls_total", map[string]string{"tool": "propose_campaign", "result": "error"}, 1},
		{"composer_tool_calls_total", map[string]string{"tool": "propose_campaign", "result": "ok"}, 1},
		{"composer_tool_calls_total", map[string]string{"tool": "unknown", "result": "error"}, 1},
		{"llm_requests_total", map[string]string{"stop_reason": "max_tokens"}, 1},
		{"llm_requests_total", map[string]string{"stop_reason": "tool_use"}, 3},
		{"llm_tokens_total", map[string]string{"kind": "input"}, 5},
		{"llm_tokens_total", map[string]string{"kind": "output"}, 7},
		{"llm_tokens_total", map[string]string{"kind": "cache_read"}, 11},
		{"llm_tokens_total", map[string]string{"kind": "cache_write"}, 13},
		{"composer_thinking_dropped_total", map[string]string{"reason": "prefix_binding_mismatch"}, 1},
	}
	for _, c := range checks {
		if got := count(c.name, c.labels); got != c.want {
			t.Errorf("%s%v = %v, want %v", c.name, c.labels, got, c.want)
		}
	}

	if want := []llm.Transformation{{Type: "thinking_dropped", Reason: "prefix_binding_mismatch", Path: "messages[2]"}}; !cmp.Equal(res.Dropped, want) {
		t.Errorf("Dropped = %+v, want only the thinking_dropped one", res.Dropped)
	}
	warns := 0
	for _, l := range logLines(t, e) {
		if msg, _ := l["msg"].(string); l["level"] == "WARN" && strings.Contains(msg, "thinking") {
			warns++
		}
	}
	if warns != 1 {
		t.Errorf("%d WARN lines about dropped thinking, want 1:\n%s", warns, e.logs.String())
	}
}

func TestMetrics_AFailedRunIsCounted(t *testing.T) {
	e := newEnv(t, llm.NewScript(llm.Reply(llm.WithStop(llm.TextTurn("x"), llm.StopRefusal, "policy"))))

	e.run(briefInput(exampleBrief))

	if got := metric(t, e.reg, "composer_runs_total", map[string]string{"end": "failed"}); got != 1 {
		t.Errorf("composer_runs_total{end=failed} = %v, want 1", got)
	}
	if got := metric(t, e.reg, "llm_requests_total", map[string]string{"stop_reason": "refusal"}); got != 1 {
		t.Errorf("llm_requests_total{stop_reason=refusal} = %v, want 1", got)
	}
}

func TestMetrics_UnknownStopReasonsDoNotCreateSeries(t *testing.T) {
	e := newEnv(t, llm.NewScript(llm.Reply(llm.WithStop(llm.TextTurn("x"), "a_reason_nobody_knows", ""))))

	e.run(briefInput(exampleBrief))

	if got := metric(t, e.reg, "llm_requests_total", map[string]string{"stop_reason": "a_reason_nobody_knows"}); got != 0 {
		t.Errorf("a provider-chosen string became a label value")
	}
	if got := metric(t, e.reg, "llm_requests_total", map[string]string{"stop_reason": "other"}); got != 1 {
		t.Errorf("llm_requests_total{stop_reason=other} = %v, want 1", got)
	}
}
