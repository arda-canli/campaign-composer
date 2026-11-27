package anthropic_test

import (
	"encoding/json"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
)

// Row 4: a turn cut off by max_tokens in the middle of a tool input. The
// bytes come back exactly as streamed, which is not JSON; Raw stays parseable
// but carries them as a string, so it is not a replayable turn (the engine
// drops such a turn and asks again with more room, design §4).
func TestStop_MaxTokensCuttingAToolInputKeepsTheBytesAndIsNotReplayable(t *testing.T) {
	const cut = `{"name":"Sepet hatırlatma","audience_summary":"Son 30 g`

	for _, n := range chunkSizes {
		turn, _, err := play(t, sse(t, "max_tokens_cut.sse", n))
		if err != nil {
			t.Fatalf("chunk %d: Turn: %v", n, err)
		}

		if turn.StopReason != llm.StopMaxTokens {
			t.Errorf("StopReason = %q, want max_tokens", turn.StopReason)
		}
		want := []llm.Block{{Type: llm.BlockToolUse, ToolUseID: "toolu_01P", ToolName: "propose_campaign", Input: json.RawMessage(cut)}}
		if diff := cmp.Diff(want, turn.Blocks); diff != "" {
			t.Errorf("Blocks (-want +got); the cut input is returned as it is, never repaired or replaced by {}:\n%s", diff)
		}
		if json.Valid(turn.Blocks[0].Input) {
			t.Error("the cut input is valid JSON; the test fixture is wrong")
		}

		blocks := decodeBlocks(t, turn.Raw)
		if len(blocks) != 2 {
			t.Fatalf("Raw holds %d blocks, want the thinking block and the tool_use", len(blocks))
		}
		if got, ok := blocks[1]["input"].(string); !ok || got != cut {
			t.Errorf("Raw's input = %#v, want the bytes as a JSON string (Raw must parse but must not look replayable)", blocks[1]["input"])
		}
		if blocks[0]["signature"] != "SIG-cut-0" {
			t.Errorf("the thinking block lost its signature: %v", blocks[0])
		}
		if turn.Usage.OutputTokens != 16000 || turn.Usage.CacheReadTokens != 7000 || turn.Usage.InputTokens != 900 {
			t.Errorf("Usage = %+v", turn.Usage)
		}
	}
}

// A refusal can cut a tool_use off as well, and says why: the category and
// the explanation, "category: explanation".
func TestStop_RefusalCarriesItsCategoryAndExplanation(t *testing.T) {
	turn, _, err := play(t, sse(t, "refusal.sse", 9))
	if err != nil {
		t.Fatalf("Turn: %v", err)
	}

	if turn.StopReason != llm.StopRefusal {
		t.Errorf("StopReason = %q, want refusal", turn.StopReason)
	}
	if want := "cyber: The request looked like phishing."; turn.StopDetails != want {
		t.Errorf("StopDetails = %q, want %q", turn.StopDetails, want)
	}
	if len(turn.Blocks) != 1 || string(turn.Blocks[0].Input) != `{"name":"Sepet` {
		t.Errorf("Blocks = %+v, want the half-written tool_use with its bytes", turn.Blocks)
	}
}

func TestStop_RefusalWithoutACategoryOrExplanationHasNoDetails(t *testing.T) {
	turn, _, err := play(t, sse(t, "refusal_no_category.sse", 0))
	if err != nil {
		t.Fatalf("Turn: %v", err)
	}

	if turn.StopReason != llm.StopRefusal || turn.StopDetails != "" {
		t.Errorf("StopReason %q, StopDetails %q; want a refusal with nothing to say", turn.StopReason, turn.StopDetails)
	}
	if string(turn.Raw) != "[]" {
		t.Errorf("Raw = %s, want [] for a turn with no content", turn.Raw)
	}
}

func TestStop_PauseTurnAndUnknownReasonsAreReportedAsReceived(t *testing.T) {
	tests := []struct {
		fixture string
		want    llm.StopReason
	}{
		{"stop_pause_turn.sse", llm.StopPauseTurn},
		{"stop_unknown.sse", "future_reason_v9"},
		{"text_thinking.sse", llm.StopEndTurn},
		{"tool_use_parallel.sse", llm.StopToolUse},
	}
	for _, tc := range tests {
		t.Run(tc.fixture, func(t *testing.T) {
			turn, _, err := play(t, sse(t, tc.fixture, 0))
			if err != nil {
				t.Fatalf("Turn: %v", err)
			}

			if turn.StopReason != tc.want {
				t.Errorf("StopReason = %q, want %q", turn.StopReason, tc.want)
			}
		})
	}
}
