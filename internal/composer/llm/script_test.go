package llm_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
)

// trickyInput is a tool input with everything a fragment boundary can split:
// escapes, a unicode escape, two-byte, three-byte and four-byte characters.
const trickyInput = `{"sms_body":"Selam \"{{first_name}}\" \\ \n ş ğ ş 😀 ✓","n":1}`

// as is a checked type assertion, for reaching into a decoded schema.
func as[T any](t *testing.T, v any) T {
	t.Helper()
	x, ok := v.(T)
	if !ok {
		t.Fatalf("%v (%T) is not a %T", v, v, x)
	}
	return x
}

func collect(s *llm.Script, req llm.TurnRequest) (llm.Turn, []llm.Delta, error) {
	var got []llm.Delta
	turn, err := s.Turn(context.Background(), req, func(d llm.Delta) { got = append(got, d) })
	return turn, got, err
}

func TestScriptReturnsStepsInOrder(t *testing.T) {
	boom := &llm.APIError{Kind: llm.ErrOverloaded, Status: 529, Message: "overloaded"}
	first := llm.TextTurn("hello")
	second := llm.ToolUseTurn(llm.Call{ID: "toolu_1", Name: "count_audience", Input: `{}`})
	s := llm.NewScript(llm.Reply(first), llm.Reply(second), llm.Fail(boom))

	got1, _, err := collect(s, llm.TurnRequest{})
	if err != nil {
		t.Fatalf("step 0: %v", err)
	}
	if diff := cmp.Diff(first, got1); diff != "" {
		t.Errorf("step 0 turn mismatch (-want +got):\n%s", diff)
	}
	got2, _, err := collect(s, llm.TurnRequest{})
	if err != nil {
		t.Fatalf("step 1: %v", err)
	}
	if diff := cmp.Diff(second, got2); diff != "" {
		t.Errorf("step 1 turn mismatch (-want +got):\n%s", diff)
	}
	_, deltas, err := collect(s, llm.TurnRequest{})
	if !errors.Is(err, boom) {
		t.Errorf("step 2 error = %v, want the scripted APIError", err)
	}
	if len(deltas) != 0 {
		t.Errorf("an error step streamed %d deltas, want none", len(deltas))
	}
}

func TestBuildersProduceRealisticRaw(t *testing.T) {
	text := llm.TextTurn("merhaba")
	tool := llm.ToolUseTurn(
		llm.Call{ID: "toolu_a", Name: "count_audience", Input: `{"rule":{}}`},
		llm.Call{ID: "toolu_b", Name: "sample_audience", Input: `{"limit":3}`},
	)

	if text.StopReason != llm.StopEndTurn || tool.StopReason != llm.StopToolUse {
		t.Errorf("stop reasons = %q, %q; want end_turn, tool_use", text.StopReason, tool.StopReason)
	}

	for name, turn := range map[string]llm.Turn{"text": text, "tool": tool} {
		var blocks []map[string]any
		if err := json.Unmarshal(turn.Raw, &blocks); err != nil {
			t.Fatalf("%s: Raw is not a JSON array of objects: %v (%s)", name, err, turn.Raw)
		}
		if len(blocks) < 2 {
			t.Fatalf("%s: Raw has %d blocks, want a thinking block and the content", name, len(blocks))
		}
		// The opaque block is what makes byte-for-byte replay testable.
		sig, _ := blocks[0]["signature"].(string)
		if blocks[0]["type"] != "thinking" || blocks[0]["thinking"] != "" || !strings.HasPrefix(sig, "sig-") {
			t.Errorf("%s: first block = %v, want an empty thinking block with a sig- signature", name, blocks[0])
		}
	}

	var blocks []map[string]any
	_ = json.Unmarshal(tool.Raw, &blocks)
	if len(blocks) != 3 || len(tool.Blocks) != 2 || blocks[1]["id"] != "toolu_a" || blocks[2]["name"] != "sample_audience" {
		t.Errorf("tool Raw blocks = %v, want thinking + two tool_use", blocks)
	}
	if len(tool.Blocks) != 2 || tool.Blocks[0].Type != llm.BlockToolUse || string(tool.Blocks[1].Input) != `{"limit":3}` {
		t.Errorf("tool Blocks = %+v, want the two tool_use blocks as given", tool.Blocks)
	}

	stopped := llm.WithStop(tool, llm.StopMaxTokens, "cut")
	if stopped.StopReason != llm.StopMaxTokens || stopped.StopDetails != "cut" {
		t.Errorf("WithStop = %q %q", stopped.StopReason, stopped.StopDetails)
	}
	used := llm.WithUsage(tool, llm.Usage{InputTokens: 11, OutputTokens: 5, CacheReadTokens: 3})
	if used.Usage.InputTokens != 11 || used.Usage.CacheReadTokens != 3 {
		t.Errorf("WithUsage = %+v", used.Usage)
	}
	if tool.StopReason != llm.StopToolUse || tool.Usage != (llm.Usage{}) {
		t.Errorf("the builders modified their argument: %+v", tool)
	}
}

func TestInvalidToolInputStillGivesValidRaw(t *testing.T) {
	// A turn cut off mid-input is exactly what the loop must not replay, but
	// Raw has to stay parseable so the invariant checker can read it.
	const cut = `{"name":"Fo`
	turn := llm.ToolUseTurn(llm.Call{ID: "toolu_1", Name: "propose_campaign", Input: cut})
	if !json.Valid(turn.Raw) {
		t.Errorf("Raw is not valid JSON: %s", turn.Raw)
	}
	if len(turn.Blocks) != 1 || string(turn.Blocks[0].Input) != cut {
		t.Errorf("Blocks = %+v, want one block whose Input is the bytes as given", turn.Blocks)
	}
}

func TestScriptDeltasConcatenateToInput(t *testing.T) {
	for _, chunk := range []int{0, 1, 2, 3, 5, 7, 11, 1000} {
		turn := llm.ToolUseTurn(
			llm.Call{ID: "toolu_1", Name: "count_audience", Input: `{"x":1}`},
			llm.Call{ID: "toolu_2", Name: "propose_campaign", Input: trickyInput},
		)
		s := llm.NewScript(llm.Step{Turn: turn, ChunkBytes: chunk})
		got, deltas, err := collect(s, llm.TurnRequest{})
		if err != nil {
			t.Fatalf("chunk %d: %v", chunk, err)
		}

		inputs := map[string]string{}
		var order []string
		for _, d := range deltas {
			switch d.Kind {
			case llm.DeltaToolStart:
				order = append(order, d.ToolUseID)
				if wantIdx := len(order); d.Index != wantIdx { // index 0 is the thinking block
					t.Errorf("chunk %d: tool start %s has Index %d, want %d", chunk, d.ToolUseID, d.Index, wantIdx)
				}
			case llm.DeltaToolInput:
				inputs[d.ToolUseID] += d.PartialJSON
			}
		}
		if diff := cmp.Diff([]string{"toolu_1", "toolu_2"}, order); diff != "" {
			t.Errorf("chunk %d: tool start order (-want +got):\n%s", chunk, diff)
		}
		for _, b := range got.Blocks {
			if inputs[b.ToolUseID] != string(b.Input) {
				t.Errorf("chunk %d: %s deltas = %q, Block.Input = %q: want byte-equal", chunk, b.ToolUseID, inputs[b.ToolUseID], b.Input)
			}
		}
		if inputs["toolu_2"] != trickyInput {
			t.Errorf("chunk %d: concatenated deltas = %q, want %q", chunk, inputs["toolu_2"], trickyInput)
		}
	}
}

func TestScriptDefaultChunkIsSevenBytesAndSplitsRunes(t *testing.T) {
	s := llm.NewScript(llm.Reply(llm.ToolUseTurn(llm.Call{ID: "toolu_1", Name: "propose_campaign", Input: trickyInput})))
	_, deltas, _ := collect(s, llm.TurnRequest{})
	var frags []string
	for _, d := range deltas {
		if d.Kind == llm.DeltaToolInput {
			frags = append(frags, d.PartialJSON)
		}
	}
	if len(frags) != (len(trickyInput)+6)/7 {
		t.Errorf("got %d fragments for %d bytes, want ceil(n/7) = %d", len(frags), len(trickyInput), (len(trickyInput)+6)/7)
	}
	split := false
	for _, f := range frags {
		if len(f) > 7 {
			t.Errorf("fragment %q is longer than the default 7 bytes", f)
		}
		if !utf8.ValidString(f) {
			split = true
		}
	}
	if !split {
		t.Errorf("no fragment splits a multi-byte character; the point of chunking by bytes is to exercise that: %q", frags)
	}
}

func TestScriptTextDeltasNeverSplitACharacter(t *testing.T) {
	// A real provider's text deltas are valid strings; only tool input is
	// byte-chunked.
	const text = "Merhaba ş ğ 😀 İstanbul"
	s := llm.NewScript(llm.Step{Turn: llm.TextTurn(text), ChunkBytes: 1})
	got, deltas, _ := collect(s, llm.TurnRequest{})
	var sb strings.Builder
	for _, d := range deltas {
		if d.Kind != llm.DeltaText {
			t.Fatalf("unexpected delta kind %v", d.Kind)
		}
		if !utf8.ValidString(d.Text) {
			t.Errorf("text delta %q splits a character", d.Text)
		}
		if d.Index != 1 {
			t.Errorf("text delta Index = %d, want 1 (after the thinking block)", d.Index)
		}
		sb.WriteString(d.Text)
	}
	if len(got.Blocks) != 1 || sb.String() != text || got.Blocks[0].Text != text {
		t.Errorf("deltas = %q, blocks = %+v; want %q", sb.String(), got.Blocks, text)
	}
	if len(deltas) < 2 {
		t.Errorf("text came as %d delta(s), want it chunked", len(deltas))
	}
}

func TestScriptRecordsDeepCopies(t *testing.T) {
	build := func() llm.TurnRequest {
		return llm.TurnRequest{
			System: "system v1",
			Tools: []llm.Tool{{
				Name: "count_audience", Strict: true,
				Schema: map[string]any{
					"type":     "object",
					"required": []string{"rule"},
					"default":  nil,
					"extras":   map[string][]string{"a": {"b"}},
					"properties": map[string]any{
						"rule": map[string]any{"anyOf": []any{map[string]any{"type": "object"}}},
					},
				},
			}},
			Messages: []llm.Message{
				{Role: llm.RoleUser, Blocks: []llm.Block{{Type: llm.BlockText, Text: "brief"}}},
				{Role: llm.RoleAssistant, Raw: json.RawMessage(`[{"type":"thinking","thinking":"","signature":"sig-1"}]`)},
				{Role: llm.RoleUser, Blocks: []llm.Block{{Type: llm.BlockToolUse, Input: json.RawMessage(`{"a":1}`)}}},
			},
			MaxTokens: 100, Effort: "medium",
		}
	}
	s := llm.NewScript(llm.Reply(llm.TextTurn("ok")))
	req := build()
	if _, _, err := collect(s, req); err != nil {
		t.Fatal(err)
	}

	// Mutate every kind of shared memory the caller still holds.
	req.System = "changed"
	req.Tools[0].Name = "changed"
	req.Tools[0].Schema["type"] = "changed"
	schema := req.Tools[0].Schema
	as[[]string](t, schema["required"])[0] = "changed"
	rule := as[map[string]any](t, as[map[string]any](t, schema["properties"])["rule"])
	as[map[string]any](t, as[[]any](t, rule["anyOf"])[0])["type"] = "changed"
	as[map[string][]string](t, schema["extras"])["a"][0] = "changed"
	req.Messages[0].Blocks[0].Text = "changed"
	req.Messages[1].Raw[2] = 'X'
	req.Messages[2].Blocks[0].Input[2] = 'X'
	req.Messages = append(req.Messages[:1], llm.Message{Role: llm.RoleUser})

	if diff := cmp.Diff([]llm.TurnRequest{build()}, s.Requests()); diff != "" {
		t.Fatalf("recorded request changed with the caller's slices (-want +got):\n%s", diff)
	}

	// What Requests returns is a copy too.
	recorded := s.Requests()
	if len(recorded) != 1 {
		t.Fatalf("recorded %d requests, want 1", len(recorded))
	}
	recorded[0].Messages[1].Raw[2] = 'X'
	recorded[0].Tools[0].Schema["type"] = "changed"
	if diff := cmp.Diff([]llm.TurnRequest{build()}, s.Requests()); diff != "" {
		t.Errorf("mutating Requests()'s result changed the record (-want +got):\n%s", diff)
	}
}

func TestScriptRecordsRequestsOfFailingAndExhaustedCalls(t *testing.T) {
	s := llm.NewScript(llm.Fail(errors.New("boom")))
	_, _, _ = collect(s, llm.TurnRequest{System: "a"})
	_, _, err := collect(s, llm.TurnRequest{System: "b"})

	if !errors.Is(err, llm.ErrScriptExhausted) {
		t.Errorf("error = %v, want ErrScriptExhausted", err)
	}
	// The step index is what a failing test needs to find the extra request.
	if err == nil || !strings.Contains(err.Error(), "step 1") {
		t.Errorf("error %q does not name the missing step 1", err)
	}
	reqs := s.Requests()
	if len(reqs) != 2 || reqs[0].System != "a" || reqs[1].System != "b" {
		t.Errorf("recorded %d requests %+v, want both, in order", len(reqs), reqs)
	}
}

func TestScriptBlockStepEndsWithContext(t *testing.T) {
	t.Run("cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		s := llm.NewScript(llm.Hang())

		done := make(chan error, 1)
		go func() {
			_, err := s.Turn(ctx, llm.TurnRequest{}, nil)
			done <- err
		}()
		select {
		case err := <-done:
			t.Fatalf("a blocking step returned %v before the context ended", err)
		default:
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want context.Canceled", err)
		}
	})

	t.Run("deadline", func(t *testing.T) {
		// An expired deadline keeps the test off the clock.
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		s := llm.NewScript(llm.Hang())
		_, err := s.Turn(ctx, llm.TurnRequest{}, nil)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("error = %v, want context.DeadlineExceeded", err)
		}
	})
}

func TestScriptStopsStreamingWhenContextEndsMidTurn(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := llm.NewScript(llm.Step{Turn: llm.TextTurn("a long reply that takes many deltas"), ChunkBytes: 2})

	n := 0
	_, err := s.Turn(ctx, llm.TurnRequest{}, func(llm.Delta) {
		n++
		cancel()
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	if n != 1 {
		t.Errorf("got %d deltas after the cancel, want the stream to stop at 1", n)
	}
}
