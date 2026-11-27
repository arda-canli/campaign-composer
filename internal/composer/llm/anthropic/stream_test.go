package anthropic_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/anthropic"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/anthropic/anthropictest"
)

// play answers one request with reply and returns what the client made of it
// and every delta it delivered, in order.
func play(t *testing.T, reply anthropictest.Reply, mods ...func(*anthropic.Options)) (llm.Turn, []llm.Delta, error) {
	t.Helper()
	srv := anthropictest.Start(t)
	srv.Enqueue(reply)
	c := newClient(t, srv, mods...)
	var deltas []llm.Delta

	turn, err := c.Turn(deadline(t), baseRequest(), func(d llm.Delta) { deltas = append(deltas, d) })

	return turn, deltas, err
}

// chunkSizes are how many bytes the fake server writes at a time: all at once,
// one at a time, and a few odd sizes that land inside multi-byte characters,
// inside events and between events.
var chunkSizes = []int{0, 1, 3, 7, 64}

// sse is a fixture served in chunks of n bytes.
func sse(t *testing.T, name string, n int) anthropictest.Reply {
	t.Helper()
	return anthropictest.SSE(fixture(t, name)).Chunked(n)
}

func decodeBlocks(t *testing.T, raw json.RawMessage) []map[string]any {
	t.Helper()
	var blocks []map[string]any
	if err := json.Unmarshal(raw, &blocks); err != nil {
		t.Fatalf("Raw is not a JSON array of blocks: %v\n%s", err, raw)
	}
	return blocks
}

// Row 3: text deltas arrive in order, with the thinking block (empty text, a
// signature) kept in Raw, and the usage, the stop reason and the
// input_transformations of message_start reported.
func TestStream_TextThinkingUsageAndTransformations(t *testing.T) {
	const text = "Merhaba İstanbul'daki şehir <b> & \u2028bitti \"tamam\""
	wantRaw := `[{"type":"thinking","thinking":"","signature":"EqQBCkYIAxgCIkB+/Zz9=="},` +
		`{"type":"text","text":"Merhaba İstanbul'daki şehir \u003cb\u003e \u0026 \u2028bitti \"tamam\""}]`
	wantDeltas := []llm.Delta{
		{Kind: llm.DeltaText, Index: 1, Text: "Merhaba "},
		{Kind: llm.DeltaText, Index: 1, Text: "İstanbul"},
		{Kind: llm.DeltaText, Index: 1, Text: ""},
		{Kind: llm.DeltaText, Index: 1, Text: "'daki ş"},
		{Kind: llm.DeltaText, Index: 1, Text: "ehir <b> & \u2028bitti \"tamam\""},
	}

	for _, n := range chunkSizes {
		t.Run(fmt.Sprintf("chunk %d", n), func(t *testing.T) {
			turn, deltas, err := play(t, sse(t, "text_thinking.sse", n))
			if err != nil {
				t.Fatalf("Turn: %v", err)
			}

			if diff := cmp.Diff(wantDeltas, deltas); diff != "" {
				t.Errorf("deltas (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff([]llm.Block{{Type: llm.BlockText, Text: text}}, turn.Blocks); diff != "" {
				t.Errorf("Blocks (-want +got); thinking is opaque and lives only in Raw:\n%s", diff)
			}
			if string(turn.Raw) != wantRaw {
				t.Errorf("Raw:\n got %s\nwant %s", turn.Raw, wantRaw)
			}
			if turn.StopReason != llm.StopEndTurn {
				t.Errorf("StopReason = %q, want end_turn", turn.StopReason)
			}
			if diff := cmp.Diff(llm.Usage{InputTokens: 120, OutputTokens: 57, CacheReadTokens: 2500, CacheWriteTokens: 4000}, turn.Usage); diff != "" {
				t.Errorf("Usage (-want +got):\n%s", diff)
			}
			wantTransformations := []llm.Transformation{{Type: "thinking_dropped", Reason: "prefix_binding_mismatch", Path: "messages.2.content.0"}}
			if diff := cmp.Diff(wantTransformations, turn.InputTransformations); diff != "" {
				t.Errorf("InputTransformations (-want +got):\n%s", diff)
			}
		})
	}
}

// The two inputs of the parallel fixture, as the API streamed them: an empty
// first fragment, a split inside a \u escape and between the halves of a
// surrogate pair, and the second block's fragments interleaved with the
// first's, which stops last.
const (
	inputA = `{"rule":{"conditions":[{"type":"attribute","field":"city","op":"in","values":["\u0130stanbul \ud83d\ude00"]}]}}`
	inputB = `{"rule":{"conditions":[]},"limit":3}`
)

func toolStart(index int, id, name string) llm.Delta {
	return llm.Delta{Kind: llm.DeltaToolStart, Index: index, ToolUseID: id, ToolName: name}
}

func toolInput(index int, id, fragment string) llm.Delta {
	return llm.Delta{Kind: llm.DeltaToolInput, Index: index, ToolUseID: id, PartialJSON: fragment}
}

// Row 3: tool starts and input fragments exact, the concatenation equal to the
// bytes the API produced, two parallel tool_use blocks each keeping their own
// bytes, and the usage the final message_delta reports (cumulative, so it
// replaces what message_start said).
func TestStream_ParallelToolUseKeepsEachInputsExactBytes(t *testing.T) {
	wantDeltas := []llm.Delta{
		toolStart(1, "toolu_01A", "count_audience"),
		toolInput(1, "toolu_01A", ""),
		toolInput(1, "toolu_01A", `{"rule":{"cond`),
		toolStart(2, "toolu_01B", "sample_audience"),
		toolInput(2, "toolu_01B", `{"rule":`),
		toolInput(1, "toolu_01A", `itions":[{"type":"attribute","field":"city","op":"in","val`),
		toolInput(2, "toolu_01B", `{"conditions":[]},"li`),
		toolInput(1, "toolu_01A", `ues":["\u01`),
		toolInput(1, "toolu_01A", `30stanbul \ud83d`),
		toolInput(2, "toolu_01B", `mit":3}`),
		toolInput(1, "toolu_01A", `\ude00"]}]}}`),
	}
	wantRaw := `[{"type":"thinking","thinking":"","signature":"SIG-parallel-0"},` +
		`{"type":"tool_use","id":"toolu_01A","name":"count_audience","input":` + inputA + `},` +
		`{"type":"tool_use","id":"toolu_01B","name":"sample_audience","input":` + inputB + `,"caller":{"type":"direct"}}]`

	for _, n := range chunkSizes {
		t.Run(fmt.Sprintf("chunk %d", n), func(t *testing.T) {
			turn, deltas, err := play(t, sse(t, "tool_use_parallel.sse", n))
			if err != nil {
				t.Fatalf("Turn: %v", err)
			}

			if diff := cmp.Diff(wantDeltas, deltas); diff != "" {
				t.Errorf("deltas (-want +got):\n%s", diff)
			}
			joined := map[string]string{}
			for _, d := range deltas {
				if d.Kind == llm.DeltaToolInput {
					joined[d.ToolUseID] += d.PartialJSON
				}
			}
			if joined["toolu_01A"] != inputA || joined["toolu_01B"] != inputB {
				t.Errorf("the fragments do not add up to the inputs:\nA %s\nB %s", joined["toolu_01A"], joined["toolu_01B"])
			}

			wantBlocks := []llm.Block{
				{Type: llm.BlockToolUse, ToolUseID: "toolu_01A", ToolName: "count_audience", Input: json.RawMessage(inputA)},
				{Type: llm.BlockToolUse, ToolUseID: "toolu_01B", ToolName: "sample_audience", Input: json.RawMessage(inputB)},
			}
			if diff := cmp.Diff(wantBlocks, turn.Blocks); diff != "" {
				t.Errorf("Blocks (-want +got); each input is the exact bytes streamed, never a parse:\n%s", diff)
			}
			if string(turn.Raw) != wantRaw {
				t.Errorf("Raw:\n got %s\nwant %s", turn.Raw, wantRaw)
			}
			if turn.StopReason != llm.StopToolUse {
				t.Errorf("StopReason = %q, want tool_use", turn.StopReason)
			}
			if diff := cmp.Diff(llm.Usage{InputTokens: 31, OutputTokens: 88, CacheReadTokens: 5, CacheWriteTokens: 8}, turn.Usage); diff != "" {
				t.Errorf("Usage (-want +got); message_delta's totals are cumulative:\n%s", diff)
			}
			if len(turn.InputTransformations) != 0 {
				t.Errorf("InputTransformations = %v, want none", turn.InputTransformations)
			}
		})
	}
}

// A tool that takes no arguments streams an empty fragment, or none at all.
// Both mean {}, which is what the start event said the input was.
func TestStream_AnEmptyToolInputIsAnEmptyObject(t *testing.T) {
	turn, _, err := play(t, sse(t, "tool_use_empty_input.sse", 5))
	if err != nil {
		t.Fatalf("Turn: %v", err)
	}

	for i, b := range turn.Blocks {
		if string(b.Input) != "{}" {
			t.Errorf("block %d input = %q, want {}", i, b.Input)
		}
	}
	if len(turn.Blocks) != 2 {
		t.Fatalf("%d blocks, want 2", len(turn.Blocks))
	}
	want := `[{"type":"tool_use","id":"toolu_01E","name":"no_args","input":{}},{"type":"tool_use","id":"toolu_01F","name":"no_args_again","input":{}}]`
	if string(turn.Raw) != want {
		t.Errorf("Raw:\n got %s\nwant %s", turn.Raw, want)
	}
}

// Blocks this client does not build go back as they came: redacted thinking
// by its data, and a type that did not exist when this was written. Their
// deltas and unknown events are ignored, and the transformations of the final
// message_delta (sent only after a mid-stream fallback) are merged with those
// of message_start.
func TestStream_UnknownBlocksPassThroughAndEventsAreIgnored(t *testing.T) {
	wantRaw := `[{"type":"redacted_thinking","data":"EmwKAhgBEgx+/Zz9=="},` +
		`{"type":"mystery_block","payload":{"a":1,"b":"\u003cx\u003e \u0026 y"}},` +
		`{"type":"text","text":"done"}]`
	logs := &logSink{}

	turn, _, err := play(t, sse(t, "unknown_block.sse", 11), func(o *anthropic.Options) {
		o.Log = slog.New(slog.NewJSONHandler(logs, nil))
	})
	if err != nil {
		t.Fatalf("Turn: %v", err)
	}

	if string(turn.Raw) != wantRaw {
		t.Errorf("Raw:\n got %s\nwant %s", turn.Raw, wantRaw)
	}
	if diff := cmp.Diff([]llm.Block{{Type: llm.BlockText, Text: "done"}}, turn.Blocks); diff != "" {
		t.Errorf("Blocks (-want +got):\n%s", diff)
	}
	wantTransformations := []llm.Transformation{
		{Type: "thinking_dropped", Reason: "prefix_binding_mismatch", Path: "messages.2.content.0"},
		{Type: "future_kind", Reason: "y", Path: "x"},
	}
	if diff := cmp.Diff(wantTransformations, turn.InputTransformations); diff != "" {
		t.Errorf("InputTransformations (-want +got):\n%s", diff)
	}
	if n := strings.Count(logs.String(), "future_kind"); n != 1 {
		t.Errorf("an unknown transformation type was logged %d times, want once:\n%s", n, logs)
	}
}

func TestStream_AnUnknownTransformationTypeIsLoggedOncePerClient(t *testing.T) {
	logs := &logSink{}
	srv := anthropictest.Start(t)
	srv.Enqueue(sse(t, "unknown_block.sse", 0), sse(t, "unknown_block.sse", 0))
	c := newClient(t, srv, func(o *anthropic.Options) { o.Log = slog.New(slog.NewJSONHandler(logs, nil)) })

	for range 2 {
		if _, err := c.Turn(deadline(t), baseRequest(), nil); err != nil {
			t.Fatal(err)
		}
	}

	if n := strings.Count(logs.String(), `"future_kind"`); n != 1 {
		t.Errorf("logged %d times across two turns, want once (the dropped-thinking entry is the engine's to log):\n%s", n, logs)
	}
}

// The stream's turn must replay: what Raw holds goes back to the API through
// the request builder unchanged.
func TestStream_RawIsInTheFormTheRequestBuilderReplaysByteForByte(t *testing.T) {
	srv := anthropictest.Start(t)
	srv.Enqueue(sse(t, "text_thinking.sse", 0), sse(t, "tool_use_parallel.sse", 0), okStream())
	c := newClient(t, srv)
	var history []llm.Message

	for range 2 {
		req := baseRequest()
		req.Messages = append(req.Messages, history...)
		turn, err := c.Turn(deadline(t), req, nil)
		if err != nil {
			t.Fatal(err)
		}
		history = append(history, llm.Message{Role: llm.RoleAssistant, Raw: turn.Raw})
		if turn.StopReason == llm.StopToolUse {
			var results []llm.Block
			for _, b := range turn.Blocks {
				results = append(results, llm.Block{Type: llm.BlockToolResult, ToolUseID: b.ToolUseID, Content: "{}"})
			}
			history = append(history, llm.Message{Role: llm.RoleUser, Blocks: results})
		} else {
			history = append(history, userText("and now?"))
		}
	}
	req := baseRequest()
	req.Messages = append(req.Messages, history...)
	if _, err := c.Turn(deadline(t), req, nil); err != nil {
		t.Fatal(err)
	}

	last := srv.Requests()[2].Body
	for _, m := range history {
		if m.Role == llm.RoleAssistant && !bytes.Contains(last, m.Raw) {
			t.Errorf("an assistant turn was not replayed byte for byte\nraw:  %s\nbody: %s", m.Raw, last)
		}
	}
}
