package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"

	sdk "github.com/anthropics/anthropic-sdk-go"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
)

// The content block types this client builds itself. Anything else goes back
// as the API sent it.
const (
	blockText             = "text"
	blockThinking         = "thinking"
	blockRedactedThinking = "redacted_thinking"
	blockToolUse          = "tool_use"
)

// builder assembles one streamed message into a [llm.Turn].
//
// It does not use the SDK's Accumulate, on purpose. Accumulate parses tool
// input tolerantly and silently rewrites input that is not JSON to "{}" so
// that the block marshals, which would make a turn cut off by max_tokens look
// replayable, and it fails on a block that starts out of order. Here the
// blocks are keyed by their index, deltas and stops of open blocks may
// interleave, and a tool input is exactly the bytes that were streamed.
type builder struct {
	onDelta func(llm.Delta)
	warn    *warnOnce
	log     *slog.Logger

	blocks map[int64]*block

	usage           llm.Usage
	stopReason      llm.StopReason
	stopDetails     string
	transformations []llm.Transformation

	started, stopped bool
}

// block is one content block under construction.
type block struct {
	kind string
	// start is the content_block_start's block as the API wrote it: unknown
	// block types are replayed from it, and a tool_use keeps its caller and
	// toolset name.
	start json.RawMessage

	text, thinking, signature []byte
	data                      string // redacted_thinking
	id, name                  string // tool_use
	input                     []byte
	caller, toolset           json.RawMessage
}

func newBuilder(onDelta func(llm.Delta), warn *warnOnce, log *slog.Logger) *builder {
	return &builder{onDelta: onDelta, warn: warn, log: log, blocks: make(map[int64]*block)}
}

func (b *builder) deliver(d llm.Delta) {
	if b.onDelta != nil {
		b.onDelta(d)
	}
}

// handle applies one event of the stream. The SDK has already dropped pings
// and turned an error event into an error; event types it does not know are
// ignored, so that a new one cannot break a turn.
func (b *builder) handle(ctx context.Context, ev sdk.BetaRawMessageStreamEventUnion) error {
	switch ev.Type {
	case "message_start":
		b.started = true
		u := ev.Message.Usage
		b.usage = llm.Usage{
			InputTokens: int(u.InputTokens), OutputTokens: int(u.OutputTokens),
			CacheReadTokens: int(u.CacheReadInputTokens), CacheWriteTokens: int(u.CacheCreationInputTokens),
		}
		b.addTransformations(ctx, ev.Message.InputTransformations)
	case "content_block_start":
		return b.start(ev)
	case "content_block_delta":
		return b.delta(ev)
	case "content_block_stop":
		// Nothing to finish: a block is complete when its bytes are in.
	case "message_delta":
		b.finish(ctx, ev)
	case "message_stop":
		b.stopped = true
	}
	return nil
}

func (b *builder) start(ev sdk.BetaRawMessageStreamEventUnion) error {
	if _, dup := b.blocks[ev.Index]; dup {
		return fmt.Errorf("content block %d started twice", ev.Index)
	}
	cb := ev.ContentBlock
	blk := &block{kind: cb.Type, start: json.RawMessage(cb.RawJSON())}
	switch cb.Type {
	case blockText:
		blk.text = []byte(cb.Text)
	case blockThinking:
		blk.thinking, blk.signature = []byte(cb.Thinking), []byte(cb.Signature)
	case blockRedactedThinking:
		blk.data = cb.Data
	case blockToolUse:
		blk.id, blk.name = cb.ID, cb.Name
		var extra struct {
			Caller      json.RawMessage `json:"caller"`
			ToolsetName json.RawMessage `json:"toolset_name"`
		}
		if err := json.Unmarshal(blk.start, &extra); err == nil {
			blk.caller, blk.toolset = present(extra.Caller), present(extra.ToolsetName)
		}
		b.deliver(llm.Delta{Kind: llm.DeltaToolStart, Index: int(ev.Index), ToolUseID: blk.id, ToolName: blk.name})
	}
	b.blocks[ev.Index] = blk
	return nil
}

// present drops an absent or null field.
func present(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return raw
}

func (b *builder) delta(ev sdk.BetaRawMessageStreamEventUnion) error {
	blk, ok := b.blocks[ev.Index]
	if !ok {
		return fmt.Errorf("a delta for content block %d, which never started", ev.Index)
	}
	d := ev.Delta
	switch {
	case d.Type == "text_delta" && blk.kind == blockText:
		blk.text = append(blk.text, d.Text...)
		b.deliver(llm.Delta{Kind: llm.DeltaText, Index: int(ev.Index), Text: d.Text})
	case d.Type == "input_json_delta" && blk.kind == blockToolUse:
		blk.input = append(blk.input, d.PartialJSON...)
		b.deliver(llm.Delta{Kind: llm.DeltaToolInput, Index: int(ev.Index), ToolUseID: blk.id, PartialJSON: d.PartialJSON})
	case d.Type == "thinking_delta" && blk.kind == blockThinking:
		blk.thinking = append(blk.thinking, d.Thinking...)
	case d.Type == "signature_delta" && blk.kind == blockThinking:
		blk.signature = append(blk.signature, d.Signature...)
	}
	// A delta of a kind this client does not use (citations, and whatever the
	// API adds) is not applied: the block is replayed as it started.
	return nil
}

// finish reads message_delta: the stop reason, the totals, and, only after a
// mid-stream fallback, more input_transformations.
func (b *builder) finish(ctx context.Context, ev sdk.BetaRawMessageStreamEventUnion) {
	b.stopReason = llm.StopReason(ev.Delta.StopReason)
	b.stopDetails = formatDetails(ev.Delta.StopDetails)

	// Every count in message_delta is a cumulative total for the message and
	// replaces what message_start said; one that is absent leaves it.
	u := ev.Usage
	b.usage.OutputTokens = int(u.OutputTokens)
	if u.JSON.InputTokens.Valid() {
		b.usage.InputTokens = int(u.InputTokens)
	}
	if u.JSON.CacheReadInputTokens.Valid() {
		b.usage.CacheReadTokens = int(u.CacheReadInputTokens)
	}
	if u.JSON.CacheCreationInputTokens.Valid() {
		b.usage.CacheWriteTokens = int(u.CacheCreationInputTokens)
	}
	b.addTransformations(ctx, ev.InputTransformations)
}

// formatDetails is "category: explanation", or whichever of the two exists.
func formatDetails(d sdk.BetaRefusalStopDetails) string {
	category, explanation := string(d.Category), d.Explanation
	switch {
	case category != "" && explanation != "":
		return category + ": " + explanation
	case category != "":
		return category
	}
	return explanation
}

// addTransformations records what the API changed in our request. The ones of
// message_start and of a fallback's message_delta are merged, without
// repeating an entry. A type this client does not know is kept and logged
// once: it may name a new way for the history to be wrong.
func (b *builder) addTransformations(ctx context.Context, in []sdk.BetaInputTransformationUnion) {
	for _, t := range in {
		tr := llm.Transformation{Type: t.Type, Reason: t.Reason, Path: t.Path}
		if slices.Contains(b.transformations, tr) {
			continue
		}
		b.transformations = append(b.transformations, tr)
		if t.Type != "thinking_dropped" && t.Type != "thinking_mismatch_allowed" {
			b.warn.once(ctx, b.log, "unknown input transformation type", t.Type)
		}
	}
}

// turn builds the finished turn from what was streamed.
func (b *builder) turn() (llm.Turn, error) {
	var parts []json.RawMessage
	var blocks []llm.Block
	for _, i := range slices.Sorted(maps.Keys(b.blocks)) {
		blk := b.blocks[i]
		raw, view, err := blk.encode()
		if err != nil {
			return llm.Turn{}, fmt.Errorf("content block %d: %w", i, err)
		}
		parts = append(parts, raw)
		if view != nil {
			blocks = append(blocks, *view)
		}
	}
	// encoding/json's defaults (compact, HTML escaping on) are what the
	// request builder's raw override reproduces, so that the bytes returned
	// here are the bytes that are sent back.
	if parts == nil {
		parts = []json.RawMessage{}
	}
	raw, err := json.Marshal(parts)
	if err != nil {
		return llm.Turn{}, fmt.Errorf("encoding the assistant content: %w", err)
	}
	return llm.Turn{
		Raw: raw, Blocks: blocks,
		StopReason: b.stopReason, StopDetails: b.stopDetails,
		Usage: b.usage, InputTransformations: b.transformations,
	}, nil
}

// encode is the block as it goes back to the API (its JSON in encoding/json's
// default form) and, for text and tool_use, the decoded view the loop reads.
func (blk *block) encode() (json.RawMessage, *llm.Block, error) {
	switch blk.kind {
	case blockText:
		raw, err := json.Marshal(struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}{blockText, string(blk.text)})
		return raw, &llm.Block{Type: llm.BlockText, Text: string(blk.text)}, err
	case blockThinking:
		// Kept even when its text is empty, which is the default on Opus 5.5:
		// the signature is what the next turn's binding check reads.
		raw, err := json.Marshal(struct {
			Type      string `json:"type"`
			Thinking  string `json:"thinking"`
			Signature string `json:"signature"`
		}{blockThinking, string(blk.thinking), string(blk.signature)})
		return raw, nil, err
	case blockRedactedThinking:
		raw, err := json.Marshal(struct {
			Type string `json:"type"`
			Data string `json:"data"`
		}{blockRedactedThinking, blk.data})
		return raw, nil, err
	case blockToolUse:
		return blk.encodeToolUse()
	}
	// A type this client does not know goes back exactly as it came.
	raw, err := json.Marshal(blk.start)
	return raw, nil, err
}

func (blk *block) encodeToolUse() (json.RawMessage, *llm.Block, error) {
	input := blk.input
	if len(bytes.TrimSpace(input)) == 0 {
		// A tool without arguments streams one empty fragment, or none: the
		// start event already said the input was {}.
		input = []byte("{}")
	}
	view := &llm.Block{Type: llm.BlockToolUse, ToolUseID: blk.id, ToolName: blk.name, Input: slices.Clone(input)}

	wire := json.RawMessage(input)
	if !json.Valid(input) {
		// A cut-off or malformed input, which eager streaming allows. Raw must
		// still parse, so the bytes ride as a string; the turn is not
		// replayable, and the loop never appends it.
		quoted, err := json.Marshal(string(input))
		if err != nil {
			return nil, nil, err
		}
		wire = quoted
	}
	raw, err := json.Marshal(struct {
		Type        string          `json:"type"`
		ID          string          `json:"id"`
		Name        string          `json:"name"`
		Input       json.RawMessage `json:"input"`
		Caller      json.RawMessage `json:"caller,omitempty"`
		ToolsetName json.RawMessage `json:"toolset_name,omitempty"`
	}{blockToolUse, blk.id, blk.name, wire, blk.caller, blk.toolset})
	return raw, view, err
}

// warnOnce logs a message once per value, for the life of a client: a new
// type the API reports on every turn is one line, not one per turn.
type warnOnce struct {
	mu   sync.Mutex
	seen map[string]bool
}

func (w *warnOnce) once(ctx context.Context, log *slog.Logger, msg, value string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.seen == nil {
		w.seen = make(map[string]bool)
	}
	key := msg + "\x00" + value
	if w.seen[key] {
		return
	}
	w.seen[key] = true
	log.WarnContext(ctx, msg, slog.String("type", value))
}
