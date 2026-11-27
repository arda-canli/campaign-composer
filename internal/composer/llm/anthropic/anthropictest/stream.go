package anthropictest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"unicode/utf8"
)

// Usage is the token accounting a stream reports.
type Usage struct {
	Input, Output, CacheRead, CacheWrite int
}

// Stream writes the server-sent events of one streamed message, in the format
// the Messages API documents: message_start, then per content block a start,
// its deltas and a stop, then message_delta and message_stop. It exists for
// tests that need a stream built from values (the engine's whole run); the
// client's own tests read hand-written files instead.
type Stream struct {
	buf   bytes.Buffer
	index int
}

// NewStream starts a message. transformations is the raw JSON array of
// input_transformations the API reports in message_start, or "" to leave the
// field out.
func NewStream(u Usage, transformations string) *Stream {
	s := &Stream{}
	msg := map[string]any{
		"id": "msg_test", "type": "message", "role": "assistant", "model": "claude-test-1",
		"content": []any{}, "stop_reason": nil, "stop_sequence": nil,
		"usage": map[string]int{
			"input_tokens": u.Input, "cache_creation_input_tokens": u.CacheWrite,
			"cache_read_input_tokens": u.CacheRead, "output_tokens": 1,
		},
	}
	if transformations != "" {
		msg["input_transformations"] = json.RawMessage(transformations)
	}
	s.event("message_start", map[string]any{"type": "message_start", "message": msg})
	return s
}

// Ping adds a ping event.
func (s *Stream) Ping() *Stream {
	s.event("ping", map[string]any{"type": "ping"})
	return s
}

// Thinking adds a thinking block whose text is streamed in one piece (empty
// by default on current models) and whose signature arrives as a delta.
func (s *Stream) Thinking(thinking, signature string) *Stream {
	i := s.open(map[string]any{"type": "thinking", "thinking": "", "signature": ""})
	if thinking != "" {
		s.delta(i, map[string]any{"type": "thinking_delta", "thinking": thinking})
	}
	s.delta(i, map[string]any{"type": "signature_delta", "signature": signature})
	s.close(i)
	return s
}

// Text adds a text block whose text arrives in the given pieces.
func (s *Stream) Text(pieces ...string) *Stream {
	i := s.open(map[string]any{"type": "text", "text": ""})
	for _, p := range pieces {
		s.delta(i, map[string]any{"type": "text_delta", "text": p})
	}
	s.close(i)
	return s
}

// ToolUse adds a tool_use block whose input arrives in the given fragments,
// which the caller may split anywhere.
func (s *Stream) ToolUse(id, name string, fragments ...string) *Stream {
	i := s.open(map[string]any{"type": "tool_use", "id": id, "name": name, "input": map[string]any{}})
	for _, f := range fragments {
		s.delta(i, map[string]any{"type": "input_json_delta", "partial_json": f})
	}
	s.close(i)
	return s
}

// Bytes returns the events written so far, for a stream that ends early.
func (s *Stream) Bytes() []byte { return append([]byte(nil), s.buf.Bytes()...) }

// End finishes the message with stop_reason and the output token count and
// returns the whole stream.
func (s *Stream) End(stopReason string, output int) []byte {
	s.event("message_delta", map[string]any{
		"type":  "message_delta",
		"delta": map[string]any{"stop_reason": stopReason, "stop_sequence": nil, "stop_details": nil},
		"usage": map[string]int{"output_tokens": output},
	})
	s.event("message_stop", map[string]any{"type": "message_stop"})
	return s.Bytes()
}

func (s *Stream) open(block map[string]any) int {
	i := s.index
	s.index++
	s.event("content_block_start", map[string]any{"type": "content_block_start", "index": i, "content_block": block})
	return i
}

func (s *Stream) delta(i int, d map[string]any) {
	s.event("content_block_delta", map[string]any{"type": "content_block_delta", "index": i, "delta": d})
}

func (s *Stream) close(i int) {
	s.event("content_block_stop", map[string]any{"type": "content_block_stop", "index": i})
}

func (s *Stream) event(name string, data any) {
	// SetEscapeHTML is left at its default: the data line is read by a JSON
	// decoder, which does not care.
	b, err := json.Marshal(data)
	if err != nil {
		panic(fmt.Sprintf("anthropictest: encoding %s: %v", name, err)) // a test bug: the values are all encodable
	}
	fmt.Fprintf(&s.buf, "event: %s\ndata: %s\n\n", name, b)
}

// Fragments cuts s into pieces of about n bytes, without ever splitting a
// UTF-8 sequence: the pieces are strings inside JSON events, which cannot hold
// half a character. Everything else is fair game, an escape or a surrogate
// pair included.
func Fragments(s string, n int) []string {
	if n <= 0 {
		return []string{s}
	}
	var out []string
	start := 0
	for i := 0; i < len(s); {
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if i-start >= n {
			out = append(out, s[start:i])
			start = i
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}
