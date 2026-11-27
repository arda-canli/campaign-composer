package composer

import (
	"errors"

	"github.com/arda-canli/campaign-composer/internal/composer/llm"
)

// The messages are for the marketer: short, in plain words, and without
// internals (no provider text, no tool names, no counts of retries).
const (
	msgTimeout       = "This is taking too long, so it was stopped. Try again, or shorten the brief."
	msgTokenBudget   = "This request needed more AI capacity than one campaign may use. Try a shorter, simpler brief."
	msgTurnBudget    = "Claude could not finish within its step limit. Try again with a clearer brief."
	msgNoProposal    = "Claude did not come back with a proposal. Try rephrasing the brief."
	msgOutputLimit   = "Claude's answer was cut off twice. Try a shorter brief."
	msgDeclined      = "Claude declined this request."
	msgUnexpected    = "Claude stopped unexpectedly. Try again."
	msgInvalidJSON   = "Claude's proposal could not be read. Try again."
	msgInvalidRepair = "Claude could not produce a valid proposal after trying again. You can write the copy yourself or ask again."
	msgCRM           = "The customer database is not reachable right now. Try again in a moment."
	msgLLM           = "The AI service is not reachable right now. Try again in a moment."
	msgLLMOverloaded = "The AI service is overloaded right now. Try again in a minute."
	msgLLMRate       = "The AI service is rate limited right now. Try again in a minute."
	msgLLMOther      = "The AI service returned an error. Try again."
	msgLLMAuth       = "The AI service rejected our credentials. Ask an administrator to check the API key."
	msgLLMRequest    = "The AI service rejected the request. This is a bug on our side; please report it."
	msgTooLong       = "The text is longer than 1000 characters. Shorten it."
	msgInternal      = "Something went wrong on our side. Try again."
)

// llmFailure maps a model-call error to a run failure. The provider's own
// message is deliberately not part of it: it is for logs and can quote the
// request.
func llmFailure(err error) *Failure {
	var api *llm.APIError
	if !errors.As(err, &api) {
		return &Failure{Code: CodeInternal, Message: msgInternal}
	}
	switch api.Kind {
	case llm.ErrUnavailable:
		return &Failure{Code: CodeLLMUnavailable, Message: msgLLM}
	case llm.ErrOverloaded:
		return &Failure{Code: CodeLLMUnavailable, Message: msgLLMOverloaded}
	case llm.ErrRateLimited:
		return &Failure{Code: CodeLLMUnavailable, Message: msgLLMRate}
	case llm.ErrAuth:
		return &Failure{Code: CodeLLMAuth, Message: msgLLMAuth}
	case llm.ErrInvalidRequest:
		return &Failure{Code: CodeLLMInvalidRequest, Message: msgLLMRequest}
	case llm.ErrOther:
		return &Failure{Code: CodeLLMUnavailable, Message: msgLLMOther}
	}
	return &Failure{Code: CodeLLMUnavailable, Message: msgLLMOther}
}
