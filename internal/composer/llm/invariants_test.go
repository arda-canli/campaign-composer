package llm_test

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
)

// convo is a valid conversation in parts, so a test can break one part and
// get the break in every request that carries it, the way a loop bug would.
type convo struct {
	system string
	tools  []llm.Tool
	brief  llm.Message
	a1, u1 llm.Message // the assistant calls two tools; the user answers both
	a2, u2 llm.Message // the assistant calls one tool; the user answers it and adds text
}

func userText(text string) llm.Message {
	return llm.Message{Role: llm.RoleUser, Blocks: []llm.Block{{Type: llm.BlockText, Text: text}}}
}

func resultBlock(id string) llm.Block {
	return llm.Block{Type: llm.BlockToolResult, ToolUseID: id, Content: `{"ok":true}`}
}

func userBlocks(blocks ...llm.Block) llm.Message {
	return llm.Message{Role: llm.RoleUser, Blocks: blocks}
}

func assistant(turn llm.Turn) llm.Message {
	return llm.Message{Role: llm.RoleAssistant, Raw: turn.Raw}
}

func newConvo() convo {
	return convo{
		system: "system prompt v1",
		tools: []llm.Tool{
			{Name: "count_audience", Description: "counts", Schema: map[string]any{"type": "object"}, Strict: true},
			{Name: "propose_campaign", Description: "proposes", Schema: map[string]any{"type": "object"}, Strict: true, EagerInputStreaming: true},
		},
		brief: userText("brief"),
		a1: assistant(llm.ToolUseTurn(
			llm.Call{ID: "toolu_1", Name: "count_audience", Input: `{}`},
			llm.Call{ID: "toolu_2", Name: "sample_audience", Input: `{}`},
		)),
		u1: userBlocks(resultBlock("toolu_1"), resultBlock("toolu_2")),
		a2: assistant(llm.ToolUseTurn(llm.Call{ID: "toolu_3", Name: "propose_campaign", Input: `{}`})),
		u2: userBlocks(resultBlock("toolu_3"), llm.Block{Type: llm.BlockText, Text: "call propose_campaign"}),
	}
}

func cloneMessages(msgs []llm.Message) []llm.Message {
	out := make([]llm.Message, len(msgs))
	for i, m := range msgs {
		out[i] = llm.Message{Role: m.Role, Raw: slices.Clone(m.Raw), Blocks: slices.Clone(m.Blocks)}
	}
	return out
}

// requests is a three-request tool loop followed by an identical re-issue of
// the third request (what happens after max_tokens or invalid input).
func (c convo) requests() []llm.TurnRequest {
	req := func(msgs ...llm.Message) llm.TurnRequest {
		return llm.TurnRequest{
			System: c.system, Tools: slices.Clone(c.tools),
			Messages: cloneMessages(msgs), MaxTokens: 1000, Effort: "medium",
		}
	}
	return []llm.TurnRequest{
		req(c.brief),
		req(c.brief, c.a1, c.u1),
		req(c.brief, c.a1, c.u1, c.a2, c.u2),
		req(c.brief, c.a1, c.u1, c.a2, c.u2),
	}
}

// violations splits the checker's error into one entry per named violation.
func violations(err error) []string {
	if err == nil {
		return nil
	}
	return strings.Split(err.Error(), "\n")
}

// wantViolation fails unless the checker names exactly one violation, and it
// contains every fragment. Exactly one proves the check blames the real
// cause and does not cascade.
func wantViolation(t *testing.T, err error, fragments ...string) {
	t.Helper()
	wantViolations(t, err, 1, fragments...)
}

// wantViolations is wantViolation for a break that legitimately has n causes.
func wantViolations(t *testing.T, err error, n int, fragments ...string) {
	t.Helper()
	got := violations(err)
	if len(got) != n {
		t.Fatalf("got %d violations, want exactly %d:\n%v", len(got), n, err)
	}
	for _, f := range fragments {
		if !strings.Contains(err.Error(), f) {
			t.Errorf("violations do not mention %q:\n%v", f, err)
		}
	}
}

func TestCheckInvariantsAcceptsAValidLoop(t *testing.T) {
	if err := llm.CheckInvariants(newConvo().requests()); err != nil {
		t.Errorf("a valid 3-request loop with a re-issue was rejected:\n%v", err)
	}
}

func TestCheckInvariantsAcceptsTrivialSequences(t *testing.T) {
	if err := llm.CheckInvariants(nil); err != nil {
		t.Errorf("no requests: %v", err)
	}
	if err := llm.CheckInvariants(newConvo().requests()[:1]); err != nil {
		t.Errorf("one request: %v", err)
	}
}

func TestCheckInvariantsRejectsChangedSystem(t *testing.T) {
	reqs := newConvo().requests()
	reqs[2].System += " "
	wantViolation(t, llm.CheckInvariants(reqs), "request 2", "system")
}

func TestCheckInvariantsRejectsChangedTools(t *testing.T) {
	t.Run("description", func(t *testing.T) {
		reqs := newConvo().requests()
		reqs[1].Tools[1].Description = "proposes!"
		wantViolation(t, llm.CheckInvariants(reqs), "request 1", "tools")
	})
	t.Run("removed", func(t *testing.T) {
		reqs := newConvo().requests()
		reqs[3].Tools = reqs[3].Tools[:1]
		wantViolation(t, llm.CheckInvariants(reqs), "request 3", "tools")
	})
	t.Run("schema", func(t *testing.T) {
		reqs := newConvo().requests()
		reqs[2].Tools[0].Schema = map[string]any{"type": "object", "extra": true}
		wantViolation(t, llm.CheckInvariants(reqs), "request 2", "tools")
	})
}

func TestCheckInvariantsRejectsAnEditedEarlierMessage(t *testing.T) {
	reqs := newConvo().requests()
	reqs[3].Messages[0] = userText("a different brief")
	wantViolation(t, llm.CheckInvariants(reqs), "request 3", "messages[0]", "edited")
}

func TestCheckInvariantsRejectsARawChangedByOneByte(t *testing.T) {
	reqs := newConvo().requests()
	raw := slices.Clone(reqs[3].Messages[1].Raw)
	i := bytes.Index(raw, []byte("sig-"))
	if i < 0 {
		t.Fatalf("no signature in %s", raw)
	}
	raw[i+2] = 'b' // "sib-…": same length, still valid JSON
	reqs[3].Messages[1].Raw = raw
	wantViolation(t, llm.CheckInvariants(reqs), "request 3", "messages[1]", "raw", "byte")
}

func TestCheckInvariantsRejectsAShorterRequest(t *testing.T) {
	reqs := newConvo().requests()
	reqs[3].Messages = reqs[3].Messages[:3]
	wantViolation(t, llm.CheckInvariants(reqs), "request 3", "fewer")
}

func TestCheckInvariantsRejectsToolResultProblems(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*convo)
		want   []string
		count  int // violations expected; 0 means 1
	}{
		{
			name:   "missing result",
			mutate: func(c *convo) { c.u1 = userBlocks(resultBlock("toolu_1")) },
			want:   []string{"messages[2]", "missing tool_result", "toolu_2"},
		},
		{
			name:   "no user message with results at all",
			mutate: func(c *convo) { c.u1 = userText("here you go") },
			want:   []string{"messages[2]", "missing tool_result", "toolu_1", "toolu_2"},
			count:  2, // one per tool_use
		},
		{
			name:   "results out of order",
			mutate: func(c *convo) { c.u1 = userBlocks(resultBlock("toolu_2"), resultBlock("toolu_1")) },
			want:   []string{"messages[2]", "out of order"},
		},
		{
			name: "text before the results",
			mutate: func(c *convo) {
				c.u1 = userBlocks(llm.Block{Type: llm.BlockText, Text: "note"}, resultBlock("toolu_1"), resultBlock("toolu_2"))
			},
			want: []string{"messages[2]", "before", "results"},
		},
		{
			name: "text between the results",
			mutate: func(c *convo) {
				c.u1 = userBlocks(resultBlock("toolu_1"), llm.Block{Type: llm.BlockText, Text: "note"}, resultBlock("toolu_2"))
			},
			want: []string{"messages[2]", "before", "results"},
		},
		{
			name: "duplicate result",
			mutate: func(c *convo) {
				c.u1 = userBlocks(resultBlock("toolu_1"), resultBlock("toolu_2"), resultBlock("toolu_2"))
			},
			want: []string{"messages[2]", "duplicate", "toolu_2"},
		},
		{
			name:   "a result for an unknown ID next to the right ones",
			mutate: func(c *convo) { c.u2 = userBlocks(resultBlock("toolu_3"), resultBlock("toolu_ghost")) },
			want:   []string{"messages[4]", "toolu_ghost", "matches no tool_use"},
		},
		{
			name:   "a result for an earlier turn's ID",
			mutate: func(c *convo) { c.u2 = userBlocks(resultBlock("toolu_3"), resultBlock("toolu_1")) },
			want:   []string{"messages[4]", "toolu_1", "matches no tool_use"},
		},
		{
			name: "a system message between the tool_use and its results",
			mutate: func(c *convo) {
				c.u1 = llm.Message{Role: llm.RoleSystem, Blocks: []llm.Block{{Type: llm.BlockText, Text: "Today is 2026-11-27"}}}
			},
			// The tool_use has no user message after it (rule 3), and the
			// system message that stands there follows an assistant turn
			// (rule 5): two rules, two true statements.
			want:  []string{"messages[1]", "user message", "messages[2]", "follow a user message"},
			count: 2,
		},
		{
			name: "assistant raw that is not content blocks",
			mutate: func(c *convo) {
				c.a1 = llm.Message{Role: llm.RoleAssistant, Raw: json.RawMessage(`{"not":"an array"}`)}
			},
			want: []string{"messages[1]", "not a JSON array"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := newConvo()
			tc.mutate(&c)
			wantViolations(t, llm.CheckInvariants(c.requests()), max(tc.count, 1), tc.want...)
		})
	}
}

func TestCheckInvariantsNamesAWrongIDAsMissingAndUnknown(t *testing.T) {
	c := newConvo()
	c.u2 = userBlocks(resultBlock("toolu_wrong"))
	got := violations(llm.CheckInvariants(c.requests()))
	if len(got) != 2 {
		t.Fatalf("got %d violations, want 2 (the missing result and the unknown one): %v", len(got), got)
	}
	joined := strings.Join(got, "\n")
	for _, f := range []string{"missing tool_result", "toolu_3", "toolu_wrong", "matches no tool_use"} {
		if !strings.Contains(joined, f) {
			t.Errorf("violations do not mention %q:\n%s", f, joined)
		}
	}
}

func TestCheckInvariantsRejectsADanglingToolUse(t *testing.T) {
	c := newConvo()
	reqs := c.requests()
	reqs[3].Messages = reqs[3].Messages[:4] // ends with the assistant's tool_use
	reqs = reqs[:4]
	// The request before it must be a prefix of it, so cut that one too.
	reqs[2].Messages = reqs[2].Messages[:3]
	err := llm.CheckInvariants(reqs)
	if err == nil || !strings.Contains(err.Error(), "messages[3]") || !strings.Contains(err.Error(), "no following") {
		t.Errorf("a trailing tool_use without results was not named: %v", err)
	}
}

func TestCheckInvariantsNamesEveryViolation(t *testing.T) {
	c := newConvo()
	c.u1 = userBlocks(resultBlock("toolu_1"))
	reqs := c.requests()
	reqs[1].System = "other"
	reqs[2].Tools = nil

	got := violations(llm.CheckInvariants(reqs))
	joined := strings.Join(got, "\n")
	for _, f := range []string{"request 1", "system", "request 2", "tools", "missing tool_result"} {
		if !strings.Contains(joined, f) {
			t.Errorf("violations do not mention %q:\n%s", f, joined)
		}
	}
}

// systemMessage is a role=system message of one text block.
func systemMessage(text string) llm.Message {
	return llm.Message{Role: llm.RoleSystem, Blocks: []llm.Block{{Type: llm.BlockText, Text: text}}}
}

// placement checks one request made of msgs. A request of its own keeps the
// other rules out of the way, so a test names exactly the violation of the
// placement rule.
func placement(msgs ...llm.Message) error {
	return llm.CheckInvariants([]llm.TurnRequest{{System: "system prompt v1", Messages: msgs, MaxTokens: 1000, Effort: "medium"}})
}

func TestCheckInvariantsAcceptsSystemMessagesAfterAUserMessage(t *testing.T) {
	c := newConvo()
	tests := []struct {
		name string
		msgs []llm.Message
	}{
		{"after the brief, followed by the assistant", []llm.Message{c.brief, systemMessage("Today is 2026-11-27."), c.a2, c.u2}},
		{"the last entry", []llm.Message{c.brief, systemMessage("Today is 2026-11-27.")}},
		{"after the user message of a later run, as the last entry", []llm.Message{c.brief, c.a2, c.u2, systemMessage("Today is 2026-11-28.")}},
		{"two runs' dates, each after its own user message", []llm.Message{
			c.brief, systemMessage("context"), c.a2, c.u2, systemMessage("Today is 2026-11-28."), c.a2, c.u2,
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// The assistant turns repeat across the cases, so the tool_use
			// IDs they carry are answered only where c.u2 follows them.
			if err := placement(tc.msgs...); err != nil {
				t.Errorf("a well placed system message was rejected:\n%v", err)
			}
		})
	}
}

func TestCheckInvariantsRejectsMisplacedSystemMessages(t *testing.T) {
	c := newConvo()
	tests := []struct {
		name string
		msgs []llm.Message
		want []string
	}{
		{
			name: "the first message",
			msgs: []llm.Message{systemMessage("context"), c.brief},
			want: []string{"request 0", "messages[0]", "system", "follow a user message"},
		},
		{
			name: "after an assistant turn",
			msgs: []llm.Message{c.brief, assistant(llm.TextTurn("hi")), systemMessage("Today is 2026-11-28.")},
			want: []string{"request 0", "messages[2]", "system", "follow a user message"},
		},
		{
			name: "followed by a user message",
			msgs: []llm.Message{c.brief, systemMessage("context"), userText("more")},
			want: []string{"request 0", "messages[1]", "system", "followed by a user message"},
		},
		{
			name: "after another system message",
			msgs: []llm.Message{c.brief, systemMessage("one"), systemMessage("two")},
			want: []string{"request 0", "messages[2]", "system", "follow a user message"},
		},
		{
			name: "holding a tool_result",
			msgs: []llm.Message{c.brief, c.a2, {Role: llm.RoleSystem, Blocks: []llm.Block{resultBlock("toolu_3")}}},
			want: []string{"request 0", "messages[2]", "system", "tool_result"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := placement(tc.msgs...)
			if err == nil {
				t.Fatal("a misplaced system message was accepted")
			}
			for _, f := range tc.want {
				if !strings.Contains(err.Error(), f) {
					t.Errorf("the violations do not mention %q:\n%v", f, err)
				}
			}
		})
	}
}

func TestCheckInvariantsNamesAMisplacedSystemMessageOnce(t *testing.T) {
	c := newConvo()
	// Both requests carry the misplaced message; the second one only repeats
	// it. It breaks two rules (it leads, and a user message follows it).
	reqs := []llm.TurnRequest{
		{System: "s", Messages: []llm.Message{systemMessage("context"), c.brief}},
		{System: "s", Messages: []llm.Message{systemMessage("context"), c.brief, assistant(llm.TextTurn("hi")), userText("again")}},
	}
	got := violations(llm.CheckInvariants(reqs))
	if len(got) != 2 {
		t.Fatalf("got %d violations, want 2 (one per rule broken): %v", len(got), got)
	}
	for _, g := range got {
		if !strings.HasPrefix(g, "request 0:") {
			t.Errorf("violation %q is not named under the request that first shows it", g)
		}
	}
}
