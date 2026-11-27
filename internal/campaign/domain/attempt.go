package domain

import "time"

// AttemptOutcome says how one call to the messaging service ended. The set is
// closed (it is a CHECK in the database) and every value has a label in the API.
type AttemptOutcome string

// The outcomes of an attempt.
const (
	// AttemptAccepted: the service accepted the message.
	AttemptAccepted AttemptOutcome = "accepted"
	// AttemptReplayed: the service had already accepted this Idempotency-Key
	// and answered from its stored response. It is how a lost acknowledgement
	// shows up, and it is a success.
	AttemptReplayed AttemptOutcome = "replayed"
	// AttemptRateLimited: 429. The channel pauses and the message waits.
	AttemptRateLimited AttemptOutcome = "rate_limited"
	// AttemptUnavailable: a 5xx, or a response that could not be used. The
	// message may or may not have been accepted, so the retry reuses the key.
	AttemptUnavailable AttemptOutcome = "unavailable"
	// AttemptTimeout: no answer in time.
	AttemptTimeout AttemptOutcome = "timeout"
	// AttemptRejected: a 4xx other than 429. No retry can help.
	AttemptRejected AttemptOutcome = "rejected"
	// AttemptNetwork: the call failed before a response arrived.
	AttemptNetwork AttemptOutcome = "network"
)

// AllAttemptOutcomes lists every outcome, successes first.
func AllAttemptOutcomes() []AttemptOutcome {
	return []AttemptOutcome{
		AttemptAccepted, AttemptReplayed, AttemptRateLimited,
		AttemptUnavailable, AttemptTimeout, AttemptRejected, AttemptNetwork,
	}
}

// Valid reports whether o is one of the outcomes.
func (o AttemptOutcome) Valid() bool {
	for _, known := range AllAttemptOutcomes() {
		if o == known {
			return true
		}
	}
	return false
}

// Codes of an attempt that ended without a usable answer, where the provider
// has no code of its own to give (Attempt.ErrorCode).
const (
	// AttemptCodeBadResponse: an answer arrived but could not be used.
	AttemptCodeBadResponse = "bad_response"
	// AttemptCodeCanceled: our own cancellation cut the call short.
	AttemptCodeCanceled = "canceled"
	// AttemptCodeUnexpected: an error nobody expected.
	AttemptCodeUnexpected = "unexpected"
	// AttemptCodeNotSent: the service could not be reached, so nothing was
	// written to it. The call was tried, and the message was not sent.
	AttemptCodeNotSent = "not_sent"
)

// Attempt is one call to the messaging service for one message: what was
// asked, when, how long it took and how it ended.
type Attempt struct {
	// Number is the message's attempt counter when the call was made: 1 for
	// the first call, 2 for the second, whatever the River job did in between.
	Number  int
	Outcome AttemptOutcome
	// HTTPStatus is the response's status, 0 when no response arrived.
	HTTPStatus int
	// ErrorCode is the provider's problem code, or ours; "" when there is none.
	ErrorCode string
	// StartedAt is when the call began, on the worker's clock.
	StartedAt time.Time
	Duration  time.Duration
}
