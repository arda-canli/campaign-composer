package composer_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/composer"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/anthropic"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/anthropic/anthropictest"
	"github.com/arda-canli/campaign-composer/internal/composer/proposal"
)

// recordingLLM keeps what the engine asks of an LLM, so that the invariants
// the real API enforces can be checked over a run that went through the
// production client and a fake server.
type recordingLLM struct {
	inner llm.LLM
	mu    sync.Mutex
	reqs  []llm.TurnRequest
}

func (r *recordingLLM) Turn(ctx context.Context, req llm.TurnRequest, onDelta func(llm.Delta)) (llm.Turn, error) {
	r.mu.Lock()
	r.reqs = append(r.reqs, req)
	r.mu.Unlock()
	return r.inner.Turn(ctx, req, onDelta)
}

func (r *recordingLLM) requests() []llm.TurnRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]llm.TurnRequest(nil), r.reqs...)
}

// toolTurn is a streamed turn of tool calls, thinking block first, the way
// Opus answers: the inputs arrive in small fragments, split wherever they
// fall, over a connection that delivers them in odd pieces.
func toolTurn(sig string, usage anthropictest.Usage, calls ...llm.Call) anthropictest.Reply {
	s := anthropictest.NewStream(usage, "[]").Thinking("", sig)
	for _, c := range calls {
		s.ToolUse(c.ID, c.Name, anthropictest.Fragments(c.Input, 9)...)
	}
	return anthropictest.SSE(s.End("tool_use", 100)).Chunked(11)
}

// Row 6: the engine drives a whole compose run (count, sample, propose) and a
// refine on top of it through the production client, against a fake server
// that answers with streams. The proposal is validated, its copy streams, and
// every request keeps the invariants the real API enforces: a frozen system
// prompt and tools, append-only history, every earlier assistant turn
// replayed byte for byte, system messages in their place.
func TestEngine_RunsAWholeConversationThroughTheAnthropicClient(t *testing.T) {
	srv := anthropictest.Start(t)
	srv.Enqueue(
		toolTurn("SIG-1", anthropictest.Usage{Input: 3000, CacheWrite: 5200}, countCall("toolu_1")),
		toolTurn("SIG-2", anthropictest.Usage{Input: 400, CacheRead: 5200, CacheWrite: 600}, sampleCall("toolu_2", 3)),
		toolTurn("SIG-3", anthropictest.Usage{Input: 500, CacheRead: 5800, CacheWrite: 900}, proposeCall("toolu_3")),
		toolTurn("SIG-4", anthropictest.Usage{Input: 120, CacheRead: 6700, CacheWrite: 300}, proposeCall("toolu_4", func(in *proposal.Input) {
			in.SMSBody = "Selam {{first_name}}, %30 indirim seni bekliyor."
		})),
	)
	client, err := anthropic.New(anthropic.Options{APIKey: "sk-ant-fake-key-for-the-engine-test", Model: "claude-test-1", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	rec := &recordingLLM{inner: client}
	e := newEnv(t, llm.NewScript(), func(o *composer.Options) { o.LLM = rec })

	r1 := e.run(briefInput(exampleBrief))

	p := proposalOf(t, r1)
	if r1.End != composer.EndProposed || p.Name != validProposal().Name || p.Count.Total != 1284 {
		t.Fatalf("run 1: End = %q (%+v), proposal %+v", r1.End, r1.Failure, p)
	}
	if !jsonEqual(p.Channels, []string{"sms", "email"}) || p.SMSBody != validProposal().SMSBody {
		t.Errorf("the proposal was not the validated one: %+v", p.Input)
	}
	// The copy printed as it was written: draft events, ending on the whole
	// value, before the proposal.
	var lastSMS string
	drafts := 0
	for _, ev := range e.events {
		if d, ok := ev.Data.(composer.DraftEvent); ok {
			drafts++
			if d.Field == "sms_body" {
				lastSMS = d.Text
			}
		}
	}
	if drafts < 3 || lastSMS != validProposal().SMSBody {
		t.Errorf("%d draft events, the last sms_body %q; want the copy streamed, ending whole", drafts, lastSMS)
	}
	if want := (llm.Usage{InputTokens: 3900, OutputTokens: 300, CacheReadTokens: 11000, CacheWriteTokens: 6700}); r1.Usage != want {
		t.Errorf("Usage = %+v, want %+v, summed over the three turns (cache reads and writes included)", r1.Usage, want)
	}
	if len(r1.Dropped) != 0 {
		t.Errorf("the run reported dropped thinking: %v", r1.Dropped)
	}

	// The refine, on the conversation as the run layer would store and replay it.
	owed := append([]composer.Owed(nil), r1.Owed...)
	owed[0].Content = "saved as draft v1, 1,284 people"
	r2 := e.run(composer.RunInput{
		History: r1.Appended, Owed: owed, Kind: composer.KindMessage, Text: "Daha kısa yap",
		Brief: exampleBrief, Today: day(2026, time.November, 27), LastToday: day(2026, time.November, 27), CustomerCount: 5000,
	})
	if r2.End != composer.EndProposed {
		t.Fatalf("run 2: End = %q (%+v)", r2.End, r2.Failure)
	}

	if err := llm.CheckInvariants(rec.requests()); err != nil {
		t.Errorf("the requests break the provider's invariants:\n%v", err)
	}

	bodies := srv.Requests()
	if len(bodies) != 4 {
		t.Fatalf("the server got %d requests, want 4", len(bodies))
	}
	history := append(append([]llm.Message(nil), r1.Appended...), r2.Appended...)
	for i, b := range bodies {
		for _, m := range history {
			// Only the turns that came before this request, and every one of them.
			if m.Role == llm.RoleAssistant && wasBefore(m, i, history) && !bytes.Contains(b.Body, m.Raw) {
				t.Errorf("request %d does not carry an earlier assistant turn byte for byte:\n%s", i, m.Raw)
			}
		}
	}

	wantTools := goldenTools(t)
	var first wireRequest
	for i, b := range bodies {
		var w wireRequest
		if err := json.Unmarshal(b.Body, &w); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = w
			continue
		}
		if !bytes.Equal(w.System, first.System) || !bytes.Equal(w.Tools, first.Tools) {
			t.Errorf("request %d changed the system prompt or the tools; the cached prefix and every thinking signature would be lost", i)
		}
	}
	var tools []wireTool
	if err := json.Unmarshal(first.Tools, &tools); err != nil {
		t.Fatal(err)
	}
	checkTools(t, tools, wantTools)
	if !strings.Contains(string(first.System), `"cache_control":{"ttl":"1h","type":"ephemeral"}`) {
		t.Errorf("the system block has no 1h breakpoint: %s", first.System)
	}
}

// wasBefore reports whether assistant message m of history was already part
// of the conversation when request i was made: the first run made three
// requests and added its assistant turns in order.
func wasBefore(m llm.Message, request int, history []llm.Message) bool {
	n := 0
	for _, h := range history {
		if h.Role != llm.RoleAssistant {
			continue
		}
		if bytes.Equal(h.Raw, m.Raw) {
			return n < request
		}
		n++
	}
	return false
}

type wireRequest struct {
	System json.RawMessage `json:"system"`
	Tools  json.RawMessage `json:"tools"`
}

type wireTool struct {
	Name                string          `json:"name"`
	Description         string          `json:"description"`
	Strict              bool            `json:"strict"`
	EagerInputStreaming bool            `json:"eager_input_streaming"`
	InputSchema         json.RawMessage `json:"input_schema"`
}

type goldenTool struct {
	Name                string
	Description         string
	Strict              bool
	EagerInputStreaming bool
	Schema              json.RawMessage
}

func goldenTools(t *testing.T) []goldenTool {
	t.Helper()
	raw, err := os.ReadFile("testdata/tools.golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var out []goldenTool
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// checkTools compares the tools the client sent with the reviewed golden
// file: the same five, in the same order, with the schema byte for byte
// (modulo the SDK's compaction and HTML escaping, which a Marshal of the raw
// value reproduces), so that propose_campaign's property order reaches the
// provider.
func checkTools(t *testing.T, got []wireTool, want []goldenTool) {
	t.Helper()
	if len(got) != len(want) || len(want) != 5 {
		t.Fatalf("%d tools sent, the golden file has %d (want 5)", len(got), len(want))
	}
	for i, w := range want {
		g := got[i]
		if g.Name != w.Name || g.Description != w.Description || g.Strict != w.Strict || g.EagerInputStreaming != w.EagerInputStreaming {
			t.Errorf("tool %d: sent %q strict=%v eager=%v, golden %q strict=%v eager=%v", i, g.Name, g.Strict, g.EagerInputStreaming, w.Name, w.Strict, w.EagerInputStreaming)
		}
		escaped, err := json.Marshal(w.Schema)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(g.InputSchema, escaped) {
			t.Errorf("tool %s: the schema sent differs from the golden file:\n%s", w.Name, cmp.Diff(string(escaped), string(g.InputSchema)))
		}
		if w.Name == "propose_campaign" && !g.EagerInputStreaming {
			t.Error("propose_campaign is not sent with eager_input_streaming: its copy would not stream")
		}
	}
}
