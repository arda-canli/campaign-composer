package domain

import (
	"time"

	"github.com/google/uuid"
)

// Message is one send: one recipient on one channel of one campaign.
type Message struct {
	// ID is MessageID(CampaignID, CustomerID, Channel), also the
	// Idempotency-Key.
	ID         uuid.UUID
	CampaignID uuid.UUID
	CustomerID uuid.UUID
	Channel    Channel
	// Address is the phone number or email address. It is PII: mask it in
	// every log line.
	Address string
	// Vars are the personalisation values, e.g. {"first_name": "Elif"}. Only
	// these and the address are stored; the worker renders the text from
	// them, so what is sent is what was validated.
	Vars     map[string]string
	Language string
	State    MessageState
	Attempts int

	ProviderMessageID string
	ErrorCode         string
	ErrorDetail       string

	QueuedAt   time.Time
	AcceptedAt *time.Time
	FinishedAt *time.Time
	UpdatedAt  time.Time
}

// MessagePatch is what a message transition may record along the way. A nil
// field leaves the stored value alone.
type MessagePatch struct {
	// IncrementAttempts adds one to the attempt count.
	IncrementAttempts bool
	ProviderMessageID *string
	ErrorCode         *string
	ErrorDetail       *string
	// AcceptedAt and FinishedAt default to the transition time when the
	// message becomes accepted or terminal and these are nil.
	AcceptedAt *time.Time
	FinishedAt *time.Time
	// Attempt is the provider call this transition settles. It is recorded in
	// the same statement as the transition, and also when the transition is
	// refused: the call happened either way.
	Attempt *Attempt
}

// Counts is the number of messages per channel and state, for the live
// dashboard. Every channel and state is present, zero when empty, so the
// JSON the UI receives has a stable shape.
type Counts map[Channel]map[MessageState]int

// AllMessageStates lists every message state in delivery order.
func AllMessageStates() []MessageState {
	return []MessageState{
		StateQueued, StateSending, StateAccepted,
		StateDelivered, StateUndelivered, StateFailed, StateSkipped,
	}
}

// NewCounts returns Counts with every channel and state set to zero.
func NewCounts() Counts {
	c := make(Counts, 2)
	for _, ch := range []Channel{ChannelSMS, ChannelEmail} {
		c[ch] = make(map[MessageState]int, 7)
		for _, s := range AllMessageStates() {
			c[ch][s] = 0
		}
	}
	return c
}
