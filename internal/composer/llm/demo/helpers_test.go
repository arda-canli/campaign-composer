package demo_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/demo"
	"github.com/arda-canli/campaign-composer/internal/composer/proposal"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

const (
	exampleBrief = "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."
	englishBrief = "Remind Ankara customers who added to cart in the last 14 days but didn't buy; only SMS"
)

// cities is the catalog's city list as the engine's context message prints it.
var cities = []string{"Ankara", "Antalya", "Bursa", "İstanbul", "İzmir", "Şanlıurfa"}

func ptr[T any](v T) *T { return &v }

// sleeper is the injected Sleep: it records the delays and never waits. Like
// a real sleeper it reports a cancelled context.
type sleeper struct{ calls []time.Duration }

func (s *sleeper) Sleep(ctx context.Context, d time.Duration) error {
	s.calls = append(s.calls, d)
	return ctx.Err()
}

func newDemo(s *sleeper) llm.LLM { return demo.New(demo.Options{Sleep: s.Sleep}) }

// contextText is the system message the engine puts after the brief
// (T9a-2, "Building the conversation").
func contextText(cities []string, period bool) string {
	list := ""
	for i, c := range cities {
		if i > 0 {
			list += ", "
		}
		list += c
	}
	if period {
		list += "."
	}
	return "Today is 2026-11-27.\nThe CRM holds 5,000 customers.\nCities with customers: " + list +
		"\nEvents recorded: cart_add, product_view, purchase.\nA rule may name at most 10 customers by id (customer condition)."
}

func text(s string) llm.Block { return llm.Block{Type: llm.BlockText, Text: s} }

func result(id, content string, isError bool) llm.Block {
	return llm.Block{Type: llm.BlockToolResult, ToolUseID: id, Content: content, IsError: isError}
}

// convo plays the engine's side of a compose run: it builds requests the way
// the engine does, calls the LLM, and appends what comes back.
type convo struct {
	t      *testing.T
	d      llm.LLM
	msgs   []llm.Message
	reqs   []llm.TurnRequest
	deltas [][]llm.Delta
	turns  []llm.Turn
}

func newConvo(t *testing.T, d llm.LLM, brief string) *convo {
	t.Helper()
	return newConvoWithContext(t, d, brief, contextText(cities, false))
}

func newConvoWithContext(t *testing.T, d llm.LLM, brief, ctxText string) *convo {
	t.Helper()
	return &convo{t: t, d: d, msgs: []llm.Message{
		{Role: llm.RoleUser, Blocks: []llm.Block{text("The marketer's brief:\n" + brief)}},
		{Role: llm.RoleSystem, Blocks: []llm.Block{text(ctxText)}},
	}}
}

// next asks the LLM for the next turn and appends its assistant message.
func (c *convo) next() llm.Turn {
	c.t.Helper()
	req := llm.TurnRequest{System: "frozen system prompt", Messages: append([]llm.Message(nil), c.msgs...), MaxTokens: 16000, Effort: "medium"}
	var deltas []llm.Delta
	turn, err := c.d.Turn(context.Background(), req, func(d llm.Delta) { deltas = append(deltas, d) })
	if err != nil {
		c.t.Fatalf("Turn: %v", err)
	}
	c.reqs = append(c.reqs, req)
	c.deltas = append(c.deltas, deltas)
	c.turns = append(c.turns, turn)
	c.msgs = append(c.msgs, llm.Message{Role: llm.RoleAssistant, Raw: turn.Raw})
	return turn
}

// reply appends a user message of tool results.
func (c *convo) reply(blocks ...llm.Block) {
	c.msgs = append(c.msgs, llm.Message{Role: llm.RoleUser, Blocks: blocks})
}

// say appends the marketer's chat message after a proposal: the owed result
// first, then the text, as the engine builds it.
func (c *convo) say(msg string, owed ...llm.Block) {
	c.reply(append(owed, text("The marketer says:\n"+msg))...)
}

// invariants checks everything the LLM was asked against the rules a real
// provider enforces: it proves the demo's raw turns replay cleanly.
func (c *convo) invariants() {
	c.t.Helper()
	if err := llm.CheckInvariants(c.reqs); err != nil {
		c.t.Errorf("CheckInvariants:\n%v", err)
	}
}

// call returns the single tool_use of a turn.
func call(t *testing.T, turn llm.Turn) llm.Block {
	t.Helper()
	if turn.StopReason != llm.StopToolUse || len(turn.Blocks) != 1 || turn.Blocks[0].Type != llm.BlockToolUse {
		t.Fatalf("want one tool_use block with stop_reason tool_use, got stop %q, blocks %+v", turn.StopReason, turn.Blocks)
	}
	return turn.Blocks[0]
}

// wantCall asserts the turn calls the named tool and returns the call.
func wantCall(t *testing.T, turn llm.Turn, name string) llm.Block {
	t.Helper()
	b := call(t, turn)
	if b.ToolName != name {
		t.Fatalf("tool = %q, want %q (input %s)", b.ToolName, name, b.Input)
	}
	return b
}

// ruleOf decodes the rule of a count/sample/propose input.
func ruleOf(t *testing.T, input json.RawMessage) segment.Rule {
	t.Helper()
	var in struct {
		Rule json.RawMessage `json:"rule"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		t.Fatalf("input %s: %v", input, err)
	}
	r, err := segment.DecodeRule(in.Rule)
	if err != nil {
		t.Fatalf("rule %s: %v", in.Rule, err)
	}
	return r
}

// proposalOf decodes a propose_campaign input strictly, as the validator does.
func proposalOf(t *testing.T, input json.RawMessage) proposal.Input {
	t.Helper()
	var in proposal.Input
	if err := json.Unmarshal(input, &in); err != nil {
		t.Fatalf("propose input %s: %v", input, err)
	}
	return in
}

// countJSON is what the engine's count_audience result looks like.
func countJSON(total, sms, email int) string {
	return fmt.Sprintf(`{"rule":{"conditions":[]},"description":"x","total":%d,"sms":%d,"email":%d,"max_first_name_len":{"sms":9,"email":9}}`, total, sms, email)
}

// countJSONWithLanguages is countJSON for an audience whose language split is
// known: langs is the raw "languages" array.
func countJSONWithLanguages(total, sms, email int, langs string) string {
	return fmt.Sprintf(`{"rule":{"conditions":[]},"description":"x","total":%d,"sms":%d,"email":%d,"max_first_name_len":{"sms":9,"email":9},"languages":%s}`, total, sms, email, langs)
}

const sampleJSON = `{"customers":[{"first_name":"Ayşe","last_initial":"K","district":"Kadıköy"}]}`

// proposeAfterBrief drives a conversation to its first proposal with a
// non-empty audience and returns it with the propose turn.
func proposeAfterBrief(t *testing.T, d llm.LLM, brief string) (*convo, llm.Turn) {
	t.Helper()
	c := newConvo(t, d, brief)
	count := wantCall(t, c.next(), "count_audience")
	c.reply(result(count.ToolUseID, countJSON(1284, 1100, 1200), false))
	sample := wantCall(t, c.next(), "sample_audience")
	c.reply(result(sample.ToolUseID, sampleJSON, false))
	turn := c.next()
	wantCall(t, turn, "propose_campaign")
	return c, turn
}

const issueJSON = `{"issues":[{"field":"sms_body","code":"too_long_worst_case","message":"sms_body is 171 characters for the longest first name in this audience (9 characters); the limit is 160"}]}`

// fakeCounter stands in for the CRM in proposal.Validate.
type fakeCounter struct {
	total, sms, email, names int
	languages                []crmclient.LanguageCount
}

func (f fakeCounter) Count(_ context.Context, r segment.Rule) (crmclient.Count, error) {
	return crmclient.Count{
		Rule: r, Total: f.total, SMS: f.sms, Email: f.email,
		MaxFirstNameLen: crmclient.ChannelInts{SMS: f.names, Email: f.names},
		Languages:       f.languages,
	}, nil
}
