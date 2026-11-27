package anthropic_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"testing"

	sdk "github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/packages/ssestream"
	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/llm/anthropic/anthropictest"
)

// recordCommand makes the cassettes. It spends the user's key, so nothing
// runs it automatically.
const recordCommand = "ANTHROPIC_API_KEY=... go run -tags live ./internal/composer/llm/anthropic/cmd/record"

// Row 6 of the task's real-output part: a cassette is a real streaming
// response, recorded once and scrubbed, and replaying it proves the decoder on
// real bytes, which hand-written fixtures cannot. Until one is committed this
// skips and says how to make it.
func TestCassette_RealStreamsDecodeAndAgreeWithTheSDK(t *testing.T) {
	files, err := filepath.Glob("testdata/cassette-*.sse")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Skipf("no cassette has been recorded yet; record one with: %s", recordCommand)
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			checkAgainstTheSDK(t, fixture(t, filepath.Base(f)))
		})
	}
}

// The check itself is exercised on streams that exist today, so that a
// cassette's first replay is not also the first run of the comparison.
func TestCassette_TheComparisonHoldsOnTheHandWrittenStreams(t *testing.T) {
	for _, name := range []string{"text_thinking.sse", "tool_use_parallel.sse", "tool_use_empty_input.sse"} {
		t.Run(name, func(t *testing.T) { checkAgainstTheSDK(t, fixture(t, name)) })
	}
}

// checkAgainstTheSDK plays a recorded stream through this client over a
// connection that delivers it in odd pieces, and through the SDK's own
// accumulator, and demands that what they read agrees: the stop reason, the
// usage, the text, the thinking signatures, and each tool input, which here is
// compared as JSON (the accumulator parses; this client keeps the bytes).
func checkAgainstTheSDK(t *testing.T, data []byte) {
	t.Helper()
	turn, deltas, err := play(t, anthropictest.SSE(data).Chunked(17))
	if err != nil {
		t.Fatalf("Turn: %v", err)
	}

	var acc sdk.BetaMessage
	stream := ssestream.NewStream[sdk.BetaRawMessageStreamEventUnion](ssestream.NewDecoder(&http.Response{
		Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(bytes.NewReader(data)),
	}), nil)
	for stream.Next() {
		if err := acc.Accumulate(stream.Current()); err != nil {
			t.Fatalf("the SDK could not read the stream: %v", err)
		}
	}
	if err := stream.Err(); err != nil {
		t.Fatalf("the SDK's decoder: %v", err)
	}

	if string(acc.StopReason) != string(turn.StopReason) {
		t.Errorf("stop reason: SDK %q, client %q", acc.StopReason, turn.StopReason)
	}
	wantUsage := llm.Usage{
		InputTokens: int(acc.Usage.InputTokens), OutputTokens: int(acc.Usage.OutputTokens),
		CacheReadTokens: int(acc.Usage.CacheReadInputTokens), CacheWriteTokens: int(acc.Usage.CacheCreationInputTokens),
	}
	if diff := cmp.Diff(wantUsage, turn.Usage); diff != "" {
		t.Errorf("usage (-SDK +client):\n%s", diff)
	}

	var raw []map[string]any
	if err := json.Unmarshal(turn.Raw, &raw); err != nil {
		t.Fatalf("Raw is not a JSON array: %v\n%s", err, turn.Raw)
	}
	if len(raw) != len(acc.Content) {
		t.Fatalf("Raw holds %d blocks, the SDK read %d", len(raw), len(acc.Content))
	}
	joined := map[string]string{}
	for _, d := range deltas {
		if d.Kind == llm.DeltaToolInput {
			joined[d.ToolUseID] += d.PartialJSON
		}
	}
	var viewed int
	for i, c := range acc.Content {
		if raw[i]["type"] != c.Type {
			t.Errorf("block %d: Raw says %v, the SDK %q", i, raw[i]["type"], c.Type)
		}
		switch c.Type {
		case "thinking":
			if raw[i]["signature"] != c.Signature || c.Signature == "" {
				t.Errorf("block %d: the thinking signature differs or is missing", i)
			}
		case "text":
			if turn.Blocks[viewed].Text != c.Text {
				t.Errorf("block %d: text differs:\nclient %q\nSDK    %q", i, turn.Blocks[viewed].Text, c.Text)
			}
			viewed++
		case "tool_use":
			b := turn.Blocks[viewed]
			viewed++
			if b.ToolUseID != c.ID || b.ToolName != c.Name {
				t.Errorf("block %d: tool %s/%s, the SDK read %s/%s", i, b.ToolUseID, b.ToolName, c.ID, c.Name)
			}
			if !jsonEqual(t, b.Input, c.Input) {
				t.Errorf("block %d: the input differs as JSON:\nclient %s\nSDK    %s", i, b.Input, c.Input)
			}
			if joined[c.ID] != "" && joined[c.ID] != string(b.Input) {
				t.Errorf("block %d: the fragments add up to %q, not the input %q", i, joined[c.ID], b.Input)
			}
		}
	}
	if viewed != len(turn.Blocks) {
		t.Errorf("Blocks holds %d text and tool_use blocks, the SDK read %d", len(turn.Blocks), viewed)
	}
}

func jsonEqual(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Errorf("not JSON: %v\n%s", err, a)
		return false
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Errorf("not JSON: %v\n%s", err, b)
		return false
	}
	return cmp.Equal(x, y)
}
