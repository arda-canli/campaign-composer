package provider

import (
	"context"
	"errors"
	"fmt"
)

// Stats is the answer of GET /v1/stats: what the mock did, so a load test can
// prove "never the same message twice" (S2) from the recipient's side instead
// of inferring it from the sender's.
//
// Two groups of numbers come from different places, and the difference
// matters when a campaign filter is given:
//
//   - From the stored messages, so they survive a restart and honour the
//     campaign filter: Accepted, Replays, Faults.AckLost, DuplicateRecipients
//     and MaxPerRecipient.
//   - From counters in the process, since it started, for events that leave no
//     message behind (a refused or failed request): Rejected, RateLimited and
//     Faults.FiveXX. They are decided before the request is validated or
//     stored, so they are not attributed to a campaign and the filter does
//     not apply to them.
type Stats struct {
	// Accepted is the number of distinct messages accepted.
	Accepted int64       `json:"accepted"`
	Replays  ReplayStats `json:"replays"`
	// Rejected counts refused requests by problem code, for example
	// invalid_recipient.
	Rejected    map[string]int64 `json:"rejected"`
	RateLimited RateLimitStats   `json:"rate_limited"`
	Faults      FaultStats       `json:"faults"`
	// DuplicateRecipients is how many (campaign, recipient) pairs were
	// accepted more than once: a duplicate at the person, S2 broken. It must
	// be 0.
	DuplicateRecipients int64 `json:"duplicate_recipients"`
	// MaxPerRecipient is the most distinct messages any one (campaign,
	// recipient) pair got; 1 when nothing was duplicated, 0 with no messages.
	MaxPerRecipient int64 `json:"max_per_recipient"`
	// MaxInAnySecond is the most messages accepted within any one second:
	// the largest count in a sliding window of 1 s over the acceptance
	// times, so a burst split across two calendar seconds is still seen as
	// one. It is the S1 evidence from the provider's side: a send rate the
	// sender's own pacer reports is a claim, this is what arrived.
	MaxInAnySecond int64 `json:"max_in_any_second"`
}

// ReplayStats separates the two reasons a stored message is answered again.
type ReplayStats struct {
	// Idempotent are replays for any reason other than the one below: a
	// caller that timed out, a worker that crashed, a plain retry.
	Idempotent int64 `json:"idempotent"`
	// AfterAckLost counts the messages whose lost acknowledgement was
	// followed by a replay: the retry that found what it thought was lost.
	// It is at most Faults.AckLost, and equal once every retry has landed.
	AfterAckLost int64 `json:"after_ack_lost"`
}

// RateLimitStats counts 429 answers by where they came from.
type RateLimitStats struct {
	Limiter int64 `json:"limiter"`
	Random  int64 `json:"random"`
}

// FaultStats counts the injected failures that answered 503.
type FaultStats struct {
	// FiveXX are 503s before anything was stored.
	FiveXX int64 `json:"5xx"`
	// AckLost are messages stored whose acknowledgement answered 503.
	AckLost int64 `json:"ack_lost"`
}

// MockEnabled reports whether this service runs the mock behaviour, which is
// what the stats endpoint needs.
func (s *Service) MockEnabled() bool { return s.mock != nil }

// Stats returns the counters, restricted to one campaign when campaign is not
// empty. It fails on a service without a mock.
func (s *Service) Stats(ctx context.Context, campaign string) (Stats, error) {
	if s.mock == nil {
		return Stats{}, errors.New("provider: stats are available in mock mode only")
	}
	st, err := s.store.Stats(ctx, s.channel, campaign)
	if err != nil {
		return Stats{}, fmt.Errorf("read stats: %w", err)
	}
	c := &s.mock.counts
	return Stats{
		Accepted: st.Messages,
		Replays: ReplayStats{
			// A recovered ack-loss used up one replay; the rest were plain.
			Idempotent:   st.Replays - st.AckLostRecovered,
			AfterAckLost: st.AckLostRecovered,
		},
		Rejected:            c.rejectedSnapshot(),
		RateLimited:         RateLimitStats{Limiter: c.limiter.Load(), Random: c.random.Load()},
		Faults:              FaultStats{FiveXX: c.fiveXX.Load(), AckLost: st.AckLost},
		DuplicateRecipients: st.DuplicateRecipients,
		MaxPerRecipient:     st.MaxPerRecipient,
		MaxInAnySecond:      st.MaxInAnySecond,
	}, nil
}
