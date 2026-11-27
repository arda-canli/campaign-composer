package provider

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
)

// Transition is one message the advancer moved to its final status.
type Transition struct {
	ID     string
	Status string
	// Lag is how long after its planned time the move happened.
	Lag time.Duration
}

// TransitionStore moves due messages to their planned status. The advancer
// defines what it needs of storage; PostgresStore is the implementation.
type TransitionStore interface {
	// Advance moves up to limit accepted messages of channel whose planned
	// time is at or before now, oldest first, to their planned status. It
	// also makes their callbacks pending. Concurrent callers never move the
	// same message: each one gets a different set.
	Advance(ctx context.Context, channel contract.Channel, now time.Time, limit int) ([]Transition, error)
}

// AdvancerOptions configures NewAdvancer.
type AdvancerOptions struct {
	// Channel is the one channel this process serves; the advancer leaves
	// the other channel's messages alone.
	Channel contract.Channel
	Store   TransitionStore
	// Clock supplies "now"; nil means the system clock. It is passed into
	// SQL as a parameter, so tests control time completely.
	Clock clock.Clock
	// Batch is the most messages one Tick moves (at least 1).
	Batch   int
	Metrics *LifecycleMetrics
	// Log receives failures and one debug line per busy tick; nil discards.
	Log *slog.Logger
}

// Advancer plays out the mock delivery lifecycle: when a message's planned
// time arrives it moves the message to its planned status and queues the
// callback. It is driven only by rows in the database, so it is also the
// recovery sweep: messages that fell due while the process was down are just
// overdue rows, and the first tick moves them. It is safe for concurrent use,
// and any number of replicas can run: they never move the same row.
type Advancer struct {
	channel contract.Channel
	store   TransitionStore
	clock   clock.Clock
	batch   int
	metrics *LifecycleMetrics
	log     *slog.Logger
}

// NewAdvancer validates o and returns an Advancer.
func NewAdvancer(o AdvancerOptions) (*Advancer, error) {
	switch {
	case !o.Channel.Valid():
		return nil, fmt.Errorf("provider: invalid channel %q", o.Channel)
	case o.Store == nil:
		return nil, errors.New("provider: an advancer needs a store")
	case o.Metrics == nil:
		return nil, errors.New("provider: an advancer needs metrics")
	case o.Batch < 1:
		return nil, fmt.Errorf("provider: advancer batch must be at least 1 (got %d)", o.Batch)
	}
	a := &Advancer{channel: o.Channel, store: o.Store, clock: o.Clock, batch: o.Batch, metrics: o.Metrics, log: o.Log}
	if a.clock == nil {
		a.clock = clock.Real{}
	}
	if a.log == nil {
		a.log = slog.New(slog.DiscardHandler)
	}
	return a, nil
}

// Tick moves one batch of due messages and returns how many it moved. A
// result equal to the batch size means more may be waiting.
func (a *Advancer) Tick(ctx context.Context) (advanced int, err error) {
	// Postgres keeps microseconds; truncating keeps Go and SQL in agreement
	// about which rows are due.
	now := a.clock.Now().UTC().Truncate(time.Microsecond)
	moved, err := a.store.Advance(ctx, a.channel, now, a.batch)
	if err != nil {
		return 0, fmt.Errorf("advance messages: %w", err)
	}
	for _, m := range moved {
		a.metrics.transition(m.Status, m.Lag)
	}
	if len(moved) > 0 {
		a.log.DebugContext(ctx, "messages advanced", slog.Int("count", len(moved)))
	}
	return len(moved), nil
}

// Run ticks every interval until ctx is done, and returns nil then. A tick
// that fills its batch is followed by another at once, so a backlog drains at
// full speed instead of one batch per interval. A failing tick (a database
// outage, say) does not stop the loop; it is logged when it starts failing
// and again when it recovers, not once per tick.
func (a *Advancer) Run(ctx context.Context, interval time.Duration) error {
	if interval <= 0 {
		return fmt.Errorf("provider: advancer interval must be positive (got %v)", interval)
	}
	return runLoop(ctx, interval, a.batch, a.log, "advance", a.Tick)
}
