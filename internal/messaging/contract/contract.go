// Package contract defines the wire types of the app <-> messaging-service
// contract (D-007). The sms-service and email-service implement it, the
// worker's client calls it, and the app's callback intake will receive its
// CallbackEvent, so all three depend on this one package instead of each
// declaring its own copy of the JSON.
package contract

import "time"

// Header names. Retry-After and Idempotency-Key are standard; the replay
// marker follows Stripe's "Idempotent-Replayed".
const (
	HeaderIdempotencyKey = "Idempotency-Key"
	// HeaderReplayed is "true" on a response replayed from an earlier
	// request with the same Idempotency-Key.
	HeaderReplayed   = "Idempotent-Replayed"
	HeaderRetryAfter = "Retry-After"
)

// Channel is a messaging channel.
type Channel string

// The two channels, one service each.
const (
	ChannelSMS   Channel = "sms"
	ChannelEmail Channel = "email"
)

// Valid reports whether c is a known channel.
func (c Channel) Valid() bool { return c == ChannelSMS || c == ChannelEmail }

// Message statuses. T4a only produces StatusAccepted; the delivery lifecycle
// arrives with T4c.
const (
	StatusAccepted    = "accepted"
	StatusDelivered   = "delivered"
	StatusUndelivered = "undelivered"
)

// Error codes carried in problem documents (httpx.Problem.Code). The app
// reacts to these, so they are part of the contract.
const (
	CodeUnauthorized     = "unauthorized"
	CodeInvalidRequest   = "invalid_request"
	CodeKeyRequired      = "idempotency_key_required"
	CodeKeyInvalid       = "idempotency_key_invalid"
	CodeKeyReused        = "idempotency_key_reused"
	CodeInvalidRecipient = "invalid_recipient"
	CodeContentTooLong   = "content_too_long"
	CodeRateLimited      = "rate_limited"
	CodeUnavailable      = "unavailable"
	CodeNotFound         = "not_found"
)

// SendRequest is the body of POST /v1/messages. Which fields are allowed
// depends on the channel: sms takes Body; email takes Subject, Text and
// optionally HTML.
type SendRequest struct {
	// To is E.164 for sms (+ and 8 to 15 digits) and an RFC 5322 addr-spec
	// without a display name for email.
	To string `json:"to"`
	// Body is the SMS text, 1 to 1600 runes (Twilio's maximum).
	Body string `json:"body,omitempty"`
	// Subject is the email subject, 1 to 200 runes.
	Subject string `json:"subject,omitempty"`
	// Text is the plain-text email body, 1 to 100000 runes.
	Text string `json:"text,omitempty"`
	// HTML is the optional HTML email body, at most 500000 bytes.
	HTML string `json:"html,omitempty"`
	// Tags are free-form labels, such as campaign_id: at most 10, keys
	// matching ^[a-z0-9_]{1,40}$ and values of at most 200 runes.
	Tags map[string]string `json:"tags,omitempty"`
}

// SendResponse is the 202 answer to POST /v1/messages.
type SendResponse struct {
	// ID is "sms_<uuidv7>" or "email_<uuidv7>".
	ID             string    `json:"id"`
	Status         string    `json:"status"`
	IdempotencyKey string    `json:"idempotency_key"`
	AcceptedAt     time.Time `json:"accepted_at"`
}

// Message is the answer to GET /v1/messages/{id}.
type Message struct {
	ID             string `json:"id"`
	IdempotencyKey string `json:"idempotency_key"`
	Channel        string `json:"channel"`
	Status         string `json:"status"`
	// To is the recipient, masked: this endpoint is for debugging and must
	// not become a way to read addresses back out.
	To         string    `json:"to"`
	ErrorCode  string    `json:"error_code,omitempty"`
	AcceptedAt time.Time `json:"accepted_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// CallbackEvent is what a service posts to the app when a message reaches a
// final status. It is defined here now and used from T4c on.
type CallbackEvent struct {
	// EventID is deterministic per (message, status), so a resent callback
	// dedupes on the receiving side.
	EventID string `json:"event_id"`
	// MessageID is the Idempotency-Key the app sent, which is the app's own
	// message id.
	MessageID         string    `json:"message_id"`
	ProviderMessageID string    `json:"provider_message_id"`
	Channel           Channel   `json:"channel"`
	Status            string    `json:"status"` // StatusDelivered or StatusUndelivered
	ErrorCode         string    `json:"error_code,omitempty"`
	OccurredAt        time.Time `json:"occurred_at"`
}

// Stats is the answer to GET /v1/stats?campaign_id=, served by a service in
// mock mode only: what the provider counted of one campaign, so S2 ("the same
// message never reaches the same person twice") is measured at the recipient's
// side instead of inferred from the sender's. The semantics of each number are
// documented on internal/provider.Stats, which produces it; a test in that
// package keeps the two JSON shapes identical.
type Stats struct {
	// Accepted is the number of distinct messages accepted.
	Accepted int64       `json:"accepted"`
	Replays  ReplayStats `json:"replays"`
	// Rejected counts refused requests by problem code.
	Rejected    map[string]int64 `json:"rejected"`
	RateLimited RateLimitStats   `json:"rate_limited"`
	Faults      FaultStats       `json:"faults"`
	// DuplicateRecipients is how many (campaign, recipient) pairs were
	// accepted more than once. It must be 0.
	DuplicateRecipients int64 `json:"duplicate_recipients"`
	// MaxPerRecipient is the most distinct messages any one recipient got of
	// the campaign: 1 when nothing was duplicated, 0 with no messages.
	MaxPerRecipient int64 `json:"max_per_recipient"`
	// MaxInAnySecond is the most messages the service accepted within any
	// one second (a sliding window, not calendar seconds): the send rate as
	// the provider saw it, to be read against the cap (S1).
	MaxInAnySecond int64 `json:"max_in_any_second"`
}

// ReplayStats separates the two reasons a stored message is answered again.
type ReplayStats struct {
	Idempotent   int64 `json:"idempotent"`
	AfterAckLost int64 `json:"after_ack_lost"`
}

// RateLimitStats counts 429 answers by where they came from.
type RateLimitStats struct {
	Limiter int64 `json:"limiter"`
	Random  int64 `json:"random"`
}

// FaultStats counts the injected failures that answered 503.
type FaultStats struct {
	FiveXX  int64 `json:"5xx"`
	AckLost int64 `json:"ack_lost"`
}
