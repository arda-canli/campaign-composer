// Package domain holds the campaign and message model: statuses, the two
// state machines and the deterministic message identity. It is pure (no I/O),
// so every rule here is tested as a table.
package domain

import (
	"slices"

	"github.com/google/uuid"
)

// Channel is a delivery channel.
type Channel string

// The two channels, one provider service each.
const (
	ChannelSMS   Channel = "sms"
	ChannelEmail Channel = "email"
)

// Valid reports whether c is a known channel.
func (c Channel) Valid() bool { return c == ChannelSMS || c == ChannelEmail }

// CampaignStatus is where a campaign is in its life.
type CampaignStatus string

// Campaign statuses. The normal path is draft, approving, sending, completed;
// a scheduled campaign waits between draft and approving for its send time
// and can go back to draft; approving can end in failed when the audience cannot be materialised, and
// in completed when there turns out to be nothing to send.
const (
	StatusDraft     CampaignStatus = "draft"
	StatusScheduled CampaignStatus = "scheduled"
	StatusApproving CampaignStatus = "approving"
	StatusSending   CampaignStatus = "sending"
	StatusCompleted CampaignStatus = "completed"
	StatusFailed    CampaignStatus = "failed"
)

// CanBecome reports whether a campaign may move from s to next. completed and
// failed have no outgoing edge: nothing leaves them.
func (s CampaignStatus) CanBecome(next CampaignStatus) bool {
	switch s {
	case StatusDraft:
		return next == StatusApproving || next == StatusScheduled
	case StatusScheduled:
		return next == StatusApproving || next == StatusDraft
	case StatusApproving:
		return next == StatusSending || next == StatusFailed || next == StatusCompleted
	case StatusSending:
		return next == StatusCompleted
	default:
		return false
	}
}

// MessageState is where one message is in its delivery.
type MessageState string

// Message states. The normal path is queued, sending, accepted, then a
// delivery report makes it delivered or undelivered. failed and skipped are
// the other ends: failed is a send that gave up, skipped is a send that was
// deliberately not made (the recipient's consent was revoked).
const (
	StateQueued      MessageState = "queued"
	StateSending     MessageState = "sending"
	StateAccepted    MessageState = "accepted"
	StateDelivered   MessageState = "delivered"
	StateUndelivered MessageState = "undelivered"
	StateFailed      MessageState = "failed"
	StateSkipped     MessageState = "skipped"
)

// Actor says who is moving a message. The two have different rights because
// the worker owns the send path while callbacks only report what happened.
// The zero value is deliberately not an actor, so a forgotten field cannot
// quietly gain rights.
type Actor int

// The two actors.
const (
	// ActorWorker is the send worker. It alone may move a message backwards
	// (sending to queued, for a retry or a channel pause).
	ActorWorker Actor = iota + 1
	// ActorCallback is a delivery report from a provider service. It may beat
	// the worker's own bookkeeping, so it can finish a message from any
	// non-terminal state.
	ActorCallback
)

// Valid reports whether a is one of the two actors.
func (a Actor) Valid() bool { return a == ActorWorker || a == ActorCallback }

type edge struct{ from, to MessageState }

// edgesOf is the message state machine for one actor, written out edge by
// edge so it can be read (and diffed against backend-plan section 3.2) at a
// glance. It builds the list on each call so there is no shared table for
// anything to modify.
func edgesOf(by Actor) []edge {
	switch by {
	case ActorWorker:
		return []edge{
			{StateQueued, StateSending},
			{StateSending, StateQueued},
			{StateSending, StateAccepted},
			{StateSending, StateFailed},
			{StateQueued, StateSkipped},
			// A retry after a crash finds its message in sending. If consent
			// was revoked meanwhile, the worker skips it from there.
			{StateSending, StateSkipped},
			{StateQueued, StateFailed},
			// Same-state no-ops let a retry record its attempt without moving.
			{StateQueued, StateQueued},
			{StateSending, StateSending},
			{StateAccepted, StateAccepted},
		}
	case ActorCallback:
		return []edge{
			{StateQueued, StateDelivered},
			{StateQueued, StateUndelivered},
			{StateSending, StateDelivered},
			{StateSending, StateUndelivered},
			{StateAccepted, StateDelivered},
			{StateAccepted, StateUndelivered},
		}
	default:
		return nil
	}
}

// CanTransition reports whether by may move a message from one state to
// another. Terminal states have no outgoing edges, so a finished message is
// immutable whoever asks.
func CanTransition(from, to MessageState, by Actor) bool {
	return slices.Contains(edgesOf(by), edge{from, to})
}

// AllowedFrom lists the states from which by may move a message to the given
// state. The store turns it into the WHERE clause of its guarded UPDATE, so
// the database enforces exactly the table CanTransition answers from.
func AllowedFrom(to MessageState, by Actor) []MessageState {
	var from []MessageState
	for _, e := range edgesOf(by) {
		if e.to == to {
			from = append(from, e.from)
		}
	}
	return from
}

// Terminal reports whether nothing can leave s.
func (s MessageState) Terminal() bool {
	switch s {
	case StateDelivered, StateUndelivered, StateFailed, StateSkipped:
		return true
	default:
		return false
	}
}

// Rank orders states along the delivery path: queued 0, sending 1,
// accepted 2, any terminal state 3. Every transition except the worker's
// retry edge raises it. An unknown state ranks -1.
func (s MessageState) Rank() int {
	switch s {
	case StateQueued:
		return 0
	case StateSending:
		return 1
	case StateAccepted:
		return 2
	case StateDelivered, StateUndelivered, StateFailed, StateSkipped:
		return 3
	default:
		return -1
	}
}

// Namespace is the UUIDv5 namespace of every message ID. It is
// uuid5(NAMESPACE_DNS, "campaign-composer.campaign-composer"), written out as a
// literal so nothing can change it by accident.
//
// Never change it: it keys every message, so a new value would give every
// recipient a new ID, and a campaign retried across a deploy would send twice
// (S2). It is read-only after init; a var only because uuid.UUID is an array.
var Namespace = uuid.MustParse("77a14681-7f75-541f-9f7b-0c6366d523f3")

// MessageID is the identity of the message that sends campaign to customer on
// ch: uuid5(Namespace, campaign|customer|channel). It is also the
// Idempotency-Key sent to the provider service, so the same send can be
// retried, replayed or re-materialised and still reaches the person once.
func MessageID(campaignID, customerID uuid.UUID, ch Channel) uuid.UUID {
	return uuid.NewSHA1(Namespace, []byte(campaignID.String()+"|"+customerID.String()+"|"+string(ch)))
}
