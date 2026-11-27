package composer

import (
	"time"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/proposal"
)

// InputKind says what starts a run.
type InputKind int

// The three inputs of a run (design §1).
const (
	// KindBrief starts a conversation.
	KindBrief InputKind = iota + 1
	// KindMessage refines the draft.
	KindMessage
	// KindAnswer answers the question the last run ended with.
	KindAnswer
)

// Edit is one manual change the marketer made to the draft since the last
// proposal, so Claude refines what is on the screen and not what it wrote.
type Edit struct{ Field, Before, After string }

// Owed is a tool_result owed to the last assistant message of the history:
// every tool_use must be answered before the conversation can go on.
type Owed struct {
	ToolUseID, ToolName string
	// Content is the result as JSON text. Empty with Fill set means "the
	// caller fills it".
	Content string
	IsError bool
	// Fill marks the result of the call that ended the run. For
	// propose_campaign the run layer fills it ("saved as draft v3, 1,284
	// people") because only it knows what was saved; for ask_marketer the
	// engine fills it from the marketer's answer.
	Fill bool
}

// RunInput is everything one run needs. The engine holds no conversation
// state: the caller persists Result.Appended and hands it back as History.
type RunInput struct {
	// History is the conversation so far, replayed verbatim; empty for a brief.
	History []llm.Message
	// Owed are the results owed to History's last assistant message, in order.
	Owed []Owed
	Kind InputKind
	// Text is the brief, the message or the answer: at most 1000 characters.
	Text string
	// Edits are the manual edits since the last proposal.
	Edits []Edit
	// Brief is the original brief, used for the proposal's warnings. For a
	// brief it defaults to Text.
	Brief string
	// Today is the run's date in the marketer's time zone.
	Today time.Time
	// LastToday is the date of the conversation's last run; zero for a brief.
	LastToday time.Time
	// CustomerCount is the size of the CRM, for the context of a brief.
	CustomerCount int
}

// End is how a run ended.
type End string

// The four ends of a run (design §1).
const (
	EndProposed End = "proposed"
	EndQuestion End = "question"
	EndFailed   End = "failed"
	EndCanceled End = "canceled"
)

// Failure codes, in [Failure.Code] and in the error event.
const (
	CodeTimeout             = "timeout"
	CodeTokenBudget         = "token_budget"
	CodeTurnBudget          = "turn_budget"
	CodeNoProposal          = "no_proposal"
	CodeOutputLimit         = "output_limit"
	CodeDeclined            = "declined"
	CodeUnexpectedStop      = "unexpected_stop"
	CodeInvalidJSON         = "invalid_json"
	CodeInvalidAfterRepairs = "invalid_after_repairs"
	CodeCRMUnavailable      = "crm_unavailable"
	CodeLLMUnavailable      = "llm_unavailable"
	CodeLLMAuth             = "llm_auth"
	CodeLLMInvalidRequest   = "llm_invalid_request"
	// CodeInputTooLong is a brief, message or answer over 1000 characters.
	CodeInputTooLong = "input_too_long"
	// CodeInvalidInput and CodeOwedUnfilled are programming errors of the
	// caller, reported before any model call.
	CodeInvalidInput = "invalid_input"
	CodeOwedUnfilled = "owed_unfilled"
	// CodeInternal is anything the engine did not expect.
	CodeInternal = "internal"
)

// Failure is why a run failed. Message is for the marketer: short, with no
// internals. Issues are the last validation issues, for invalid_after_repairs.
type Failure struct {
	Code    string
	Message string
	Issues  []proposal.Issue
}

// Result is what a run produced. A failed or canceled run changes nothing:
// Appended is empty and Owed is what the caller passed in, so a retry starts
// from the conversation as it was and the history is always replayable.
type Result struct {
	End      End
	Proposal *proposal.Proposal
	Question string
	Failure  *Failure
	// Appended is, in order, everything this run added to the conversation.
	// The caller persists all of it and never edits History.
	Appended []llm.Message
	// Owed are the results owed after this run, for the next run.
	Owed []Owed
	// Turns counts model calls, re-issues included. Repairs counts invalid
	// proposals and Nudges counts end_turns without a call, whether or not
	// the budget let the run go on.
	Turns, Repairs, Nudges int
	// Usage is summed over every model call of the run.
	Usage llm.Usage
	// Dropped are the thinking_dropped input transformations the provider
	// reported, each a bug in how a history was kept.
	Dropped []llm.Transformation
}
