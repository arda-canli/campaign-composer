// Package llm is the provider-neutral seam between the composer's tool loop
// and a language model. The loop talks only to [LLM]; the Anthropic
// implementation, the demo mock and the scripted mock used by tests all sit
// behind it, so the loop is tested without a key or a network (AI2).
//
// The types model what the Messages API enforces rather than what is
// convenient: an assistant turn is kept as the raw content the provider
// returned and replayed byte for byte, because a thinking block's signature
// binds everything before it and rebuilding the turn from our own types would
// break the binding.
package llm

import (
	"context"
	"encoding/json"
	"fmt"
)

// Role is who wrote a [Message].
type Role string

// The roles of a conversation. System messages are the append-only way to add
// context to a conversation whose top-level system prompt must stay frozen.
const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleSystem    Role = "system"
)

// Message is one entry of the conversation. Assistant messages carry Raw, the
// content-block array exactly as the provider returned it (thinking blocks and
// signatures included), replayed byte for byte and never rebuilt. User and
// system messages carry Blocks we built.
type Message struct {
	Role   Role
	Raw    json.RawMessage // assistant only
	Blocks []Block         // user and system only
}

// BlockType is the kind of a [Block].
type BlockType string

// The block types we build or read. Thinking blocks never appear as a Block:
// they exist only inside a Raw array, opaque to us.
const (
	BlockText       BlockType = "text"
	BlockToolUse    BlockType = "tool_use"
	BlockToolResult BlockType = "tool_result"
)

// Block is one content block we build (user and system messages) or a decoded
// view of one the model returned.
type Block struct {
	Type      BlockType
	Text      string          // text
	ToolUseID string          // tool_use, tool_result
	ToolName  string          // tool_use
	Input     json.RawMessage // tool_use: the exact bytes received, which may not be valid JSON
	Content   string          // tool_result: JSON text
	IsError   bool            // tool_result
}

// Tool is a tool offered to the model.
type Tool struct {
	Name, Description string
	Schema            map[string]any // a JSON Schema object
	Strict            bool
	// EagerInputStreaming streams the tool's input as it is generated. The
	// provider then no longer validates it, so the bytes may be incomplete or
	// invalid and must be checked by us.
	EagerInputStreaming bool
}

// TurnRequest is everything one model turn needs. System and Tools must stay
// byte-identical across the turns of a conversation (see [CheckInvariants]).
type TurnRequest struct {
	System    string
	Tools     []Tool
	Messages  []Message
	MaxTokens int    // includes thinking
	Effort    string // "low", "medium", "high" and so on, passed through
}

// DeltaKind says which field of a [Delta] is meaningful.
type DeltaKind int

// The kinds of streamed delta.
const (
	// DeltaText carries Text: the next piece of a text block.
	DeltaText DeltaKind = iota + 1
	// DeltaToolStart announces a tool_use block (ToolUseID, ToolName).
	DeltaToolStart
	// DeltaToolInput carries PartialJSON: the next fragment of the tool's
	// input. Fragments may split an escape or a multi-byte character.
	DeltaToolInput
)

// Delta is one streamed piece of a turn.
type Delta struct {
	Kind        DeltaKind
	Index       int    // content block index
	ToolUseID   string // ToolStart, ToolInput
	ToolName    string // ToolStart
	Text        string // Text
	PartialJSON string // ToolInput
}

// StopReason is why a turn ended. Providers add values over time, so any
// other string is kept as received.
type StopReason string

// The stop reasons the loop handles explicitly.
const (
	StopEndTurn   StopReason = "end_turn"
	StopToolUse   StopReason = "tool_use"
	StopMaxTokens StopReason = "max_tokens"
	StopRefusal   StopReason = "refusal"
	StopPauseTurn StopReason = "pause_turn"
)

// Usage is the token accounting of one turn.
type Usage struct {
	InputTokens, OutputTokens, CacheReadTokens, CacheWriteTokens int
}

// Transformation records a change the provider made to our request, for
// example dropping a thinking block whose binding no longer matched. Each one
// signals a bug in how we keep history.
type Transformation struct{ Type, Reason, Path string }

// Turn is a finished model turn.
type Turn struct {
	// Raw is the assistant content as returned, for replay.
	Raw json.RawMessage
	// Blocks is a decoded view: text and tool_use blocks. A tool_use Input is
	// the concatenation of the streamed fragments, byte for byte.
	Blocks               []Block
	StopReason           StopReason
	StopDetails          string
	Usage                Usage
	InputTransformations []Transformation
}

// LLM runs one model turn. onDelta receives text and tool-input fragments as
// they arrive and may be nil.
type LLM interface {
	Turn(ctx context.Context, req TurnRequest, onDelta func(Delta)) (Turn, error)
}

// ErrorKind classifies a provider failure so the loop can map it to a run
// failure without knowing the provider.
type ErrorKind int

// The kinds of provider failure.
const (
	// ErrUnavailable is a network failure, a timeout or a 5xx.
	ErrUnavailable ErrorKind = iota + 1
	// ErrOverloaded is the provider shedding load.
	ErrOverloaded
	// ErrRateLimited is a 429 that outlived the client's own retries.
	ErrRateLimited
	// ErrAuth is a missing or rejected credential.
	ErrAuth
	// ErrInvalidRequest is a 4xx caused by our request; retrying cannot help.
	ErrInvalidRequest
	// ErrOther is anything else.
	ErrOther
)

func (k ErrorKind) String() string {
	switch k {
	case ErrUnavailable:
		return "unavailable"
	case ErrOverloaded:
		return "overloaded"
	case ErrRateLimited:
		return "rate_limited"
	case ErrAuth:
		return "auth"
	case ErrInvalidRequest:
		return "invalid_request"
	case ErrOther:
		return "other"
	}
	return fmt.Sprintf("ErrorKind(%d)", int(k))
}

// APIError is a classified provider failure.
type APIError struct {
	Kind    ErrorKind
	Status  int // HTTP status, 0 when there was no response
	Message string
}

// Error implements error.
func (e *APIError) Error() string {
	if e.Status != 0 {
		return fmt.Sprintf("llm: %s (HTTP %d): %s", e.Kind, e.Status, e.Message)
	}
	return fmt.Sprintf("llm: %s: %s", e.Kind, e.Message)
}
