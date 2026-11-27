package provider

import (
	"crypto/sha256"
	"encoding/binary"
	"time"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
)

// Error codes of an undelivered mock message. They mimic what the real
// providers report so the app's handling of a failure is exercised with
// realistic values: Twilio's 30003 (unreachable handset) and 30005 (unknown
// destination) for SMS, and Resend's "bounced" for email.
const (
	CodeUnreachableHandset = "30003"
	CodeUnknownDestination = "30005"
	CodeEmailBounced       = "bounced"
)

// The digest is cut into 8-byte slices, one per decision, so the decisions
// stay independent of each other.
const (
	sliceStatus = iota
	sliceDelay
	sliceCode
	sliceBytes = 8
)

// Plan is the fate of one mock message: how long it stays "accepted" and how
// it ends.
type Plan struct {
	// Status is contract.StatusDelivered or contract.StatusUndelivered.
	Status string
	// ErrorCode is set only for an undelivered message.
	ErrorCode string
	// Delay is the time between acceptance and the final status.
	Delay time.Duration
}

// Planner decides mock outcomes. It has no state: the plan is a pure function
// of (Seed, channel, idempotency key), so the same message meets the same fate
// on every run and in every process, whatever the concurrency or ordering.
// Load tests rely on this to reproduce a run exactly.
type Planner struct {
	// Seed selects one of many reproducible "worlds".
	Seed uint64
	// MinDelay and MaxDelay bound Plan.Delay, both inclusive. A MaxDelay
	// below MinDelay is treated as equal to it.
	MinDelay, MaxDelay time.Duration
	// UndeliveredRate is the share of messages that end undelivered, 0 to 1.
	UndeliveredRate float64
	// Magic turns on the magic recipients (see magic.go): the ones that
	// always end undelivered, whatever the rate says.
	Magic bool
}

// Plan returns the fate of the message with the given idempotency key. The
// recipient matters only for the magic recipients (when Magic is on); every
// other recipient gets the plan its key alone decides.
func (p Planner) Plan(channel contract.Channel, idempotencyKey, to string) Plan {
	// SHA-256 rather than a cheaper hash: sequential keys ("...:cust-000123")
	// must still spread evenly, and the cost is negligible next to a database
	// write. One digest supplies independent values for each decision.
	h := sha256.New()
	var seed [sliceBytes]byte
	binary.BigEndian.PutUint64(seed[:], p.Seed)
	h.Write(seed[:])
	h.Write([]byte(channel))
	// A separator keeps ("ab", "c") and ("a", "bc") apart.
	h.Write([]byte{0})
	h.Write([]byte(idempotencyKey))
	digest := h.Sum(nil)

	plan := Plan{Status: contract.StatusDelivered, Delay: p.delay(unit(digest, sliceDelay))}
	if unit(digest, sliceStatus) < p.UndeliveredRate {
		plan.Status = contract.StatusUndelivered
		plan.ErrorCode = undeliveredCode(channel, unit(digest, sliceCode))
	}
	// A magic recipient fails whatever the random fate was. Its delay stays
	// the seeded one, so the failure arrives as late as any other outcome.
	if p.Magic && magicOf(channel, to) == magicUndeliverable {
		plan.Status = contract.StatusUndelivered
		plan.ErrorCode = CodeUnreachableHandset
		if channel == contract.ChannelEmail {
			plan.ErrorCode = CodeEmailBounced
		}
	}
	return plan
}

func (p Planner) delay(u float64) time.Duration {
	if p.MaxDelay <= p.MinDelay {
		return p.MinDelay
	}
	return p.MinDelay + time.Duration(u*float64(p.MaxDelay-p.MinDelay))
}

func undeliveredCode(channel contract.Channel, u float64) string {
	if channel == contract.ChannelEmail {
		return CodeEmailBounced
	}
	if u < 0.5 {
		return CodeUnreachableHandset
	}
	return CodeUnknownDestination
}

// unit maps the n-th 8-byte slice of digest to a float in [0, 1). It keeps
// the top 53 bits, which is all a float64 can hold exactly.
func unit(digest []byte, n int) float64 {
	v := binary.BigEndian.Uint64(digest[n*sliceBytes:])
	return float64(v>>11) / (1 << 53)
}
