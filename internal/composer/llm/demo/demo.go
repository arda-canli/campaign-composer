// Package demo is a scripted stand-in for Claude. It is what the app uses
// when no ANTHROPIC_API_KEY is configured (D-010), so that a reviewer who runs
// `docker compose up` still sees a whole compose run: tool calls, copy that
// streams in, a proposal that passes validation, and refinements.
//
// It is not a model and does not pretend to be one. It reads the brief with a
// few documented heuristics (a city from the catalog, "last N days", cart and
// purchase keywords, a percentage, the language, the channels), plays the same
// tool sequence Claude would (count, sample, propose) and fills fixed Turkish
// and English templates. The UI shows a "Mock LLM" banner whenever it is in
// use, and the proposal's audience_summary says so too.
//
// It is deterministic: the same request always gives the same turn and the
// same deltas. It keeps no state of its own; every turn rebuilds its position
// from the conversation it is handed, so a re-issued request is answered
// exactly as before.
package demo

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
)

const (
	defaultChunkDelay = 25 * time.Millisecond
	// chunkBytes is about the size of a real tool-input fragment, small
	// enough that the copy visibly types itself onto the screen.
	chunkBytes = 12
)

// Options configures the demo LLM.
type Options struct {
	// Sleep waits for d, or until ctx ends, whichever comes first. The
	// default really waits; tests inject one that does not.
	Sleep func(ctx context.Context, d time.Duration) error
	// ChunkDelay is the pause between two streamed chunks, 25ms by default.
	ChunkDelay time.Duration
	// Seed makes tool_use IDs distinct between demo instances. It changes
	// nothing else: the content is the same for every seed.
	Seed uint64
}

type demoLLM struct {
	sleep func(ctx context.Context, d time.Duration) error
	delay time.Duration
	seed  uint64
}

// New returns the demo LLM.
func New(o Options) llm.LLM {
	d := &demoLLM{sleep: o.Sleep, delay: o.ChunkDelay, seed: o.Seed}
	if d.sleep == nil {
		d.sleep = sleepCtx
	}
	if d.delay <= 0 {
		d.delay = defaultChunkDelay
	}
	return d
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Turn implements llm.LLM.
func (d *demoLLM) Turn(ctx context.Context, req llm.TurnRequest, onDelta func(llm.Delta)) (llm.Turn, error) {
	if err := ctx.Err(); err != nil {
		return llm.Turn{}, err
	}
	conv, err := read(req.Messages)
	if err != nil {
		return llm.Turn{}, &llm.APIError{Kind: llm.ErrInvalidRequest, Message: "demo: " + err.Error()}
	}
	turn, err := d.build(conv.next(), conv.assistants+1)
	if err != nil {
		return llm.Turn{}, err
	}
	turn.Usage = usage(req, turn)

	if err := d.stream(ctx, turn, onDelta); err != nil {
		return llm.Turn{}, err
	}
	return turn, nil
}

// build turns a step into a finished turn. Raw has no thinking block: the
// demo has none to replay.
func (d *demoLLM) build(s step, n int) (llm.Turn, error) {
	if s.tool == "" {
		return llm.Turn{
			Raw:        json.RawMessage(`[{"type":"text","text":` + quote(s.text) + `}]`),
			Blocks:     []llm.Block{{Type: llm.BlockText, Text: s.text}},
			StopReason: llm.StopEndTurn,
		}, nil
	}
	input, err := encode(s.input)
	if err != nil {
		return llm.Turn{}, fmt.Errorf("demo: encode %s input: %w", s.tool, err)
	}
	id := fmt.Sprintf("toolu_demo_%x_%d", d.seed, n)
	return llm.Turn{
		Raw:        json.RawMessage(`[{"type":"tool_use","id":` + quote(id) + `,"name":` + quote(s.tool) + `,"input":` + string(input) + `}]`),
		Blocks:     []llm.Block{{Type: llm.BlockToolUse, ToolUseID: id, ToolName: s.tool, Input: input}},
		StopReason: llm.StopToolUse,
	}, nil
}

// stream replays the turn as deltas, pausing between chunks so the UI
// animates. Nobody watching means nobody to wait for. The context is checked
// before every delta, as a real stream would abort mid-way.
func (d *demoLLM) stream(ctx context.Context, t llm.Turn, onDelta func(llm.Delta)) error {
	if onDelta == nil {
		return nil
	}
	emit := func(delta llm.Delta) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		onDelta(delta)
		return nil
	}
	pieces := func(s string, mk func(string) llm.Delta) error {
		for i, piece := range splitAtRunes(s, chunkBytes) {
			if i > 0 {
				if err := d.sleep(ctx, d.delay); err != nil {
					return err
				}
			}
			if err := emit(mk(piece)); err != nil {
				return err
			}
		}
		return nil
	}

	for i, b := range t.Blocks {
		switch b.Type {
		case llm.BlockText:
			if err := pieces(b.Text, func(p string) llm.Delta { return llm.Delta{Kind: llm.DeltaText, Index: i, Text: p} }); err != nil {
				return err
			}
		case llm.BlockToolUse:
			if err := emit(llm.Delta{Kind: llm.DeltaToolStart, Index: i, ToolUseID: b.ToolUseID, ToolName: b.ToolName}); err != nil {
				return err
			}
			err := pieces(string(b.Input), func(p string) llm.Delta {
				return llm.Delta{Kind: llm.DeltaToolInput, Index: i, ToolUseID: b.ToolUseID, PartialJSON: p}
			})
			if err != nil {
				return err
			}
		case llm.BlockToolResult:
			// Results are user content and never part of an assistant turn.
		}
	}
	return nil
}

// splitAtRunes cuts s into pieces of at least n bytes (except the last),
// never inside a character: a real provider's fragments are valid strings.
func splitAtRunes(s string, n int) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); {
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if i-start >= n {
			out, start = append(out, s[start:i]), i
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

// usage estimates tokens at four bytes each. Real numbers are not the
// point; plausible ones that grow with the conversation are, so the engine's
// token budget and the metrics have something realistic to work with.
func usage(req llm.TurnRequest, out llm.Turn) llm.Usage {
	n := len(req.System)
	if b, err := json.Marshal(req.Tools); err == nil {
		n += len(b)
	}
	for _, m := range req.Messages {
		n += len(m.Raw)
		for _, b := range m.Blocks {
			n += len(b.Text) + len(b.Content) + len(b.Input) + len(b.ToolName)
		}
	}
	return llm.Usage{InputTokens: tokens(n), OutputTokens: tokens(len(out.Raw))}
}

func tokens(n int) int { return max(1, (n+3)/4) }

// encode marshals v without HTML escaping, so the copy reads as written on
// the wire and in the logs.
func encode(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// quote encodes a string as JSON. Marshalling a string cannot fail.
func quote(s string) string {
	b, _ := encode(s)
	return string(b)
}
