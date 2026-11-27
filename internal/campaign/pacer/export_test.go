package pacer

import (
	"context"
	"time"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
)

// Acquisition is the result of the acquire step, whose fields tests read.
type Acquisition = acquisition

// Acquire runs the acquire statement alone: it reserves a slot when one is
// available, and never sleeps.
func (p *Pacer) Acquire(ctx context.Context, ch domain.Channel) (Acquisition, error) {
	return p.acquire(ctx, ch)
}

// HoldBack is the snooze Wait returns for an acquisition that was not granted.
func (p *Pacer) HoldBack(a Acquisition) time.Duration {
	d, _ := p.holdBack(a)
	return d
}

// Interval is the spacing between ch's slots.
func (p *Pacer) Interval(ch domain.Channel) time.Duration { return p.steps[ch] }

// Horizon is how far ahead a slot may be reserved.
func (p *Pacer) Horizon() time.Duration { return p.horizon }

// DefaultSleep is the sleeper used when Options.Sleep is nil.
var DefaultSleep = sleep
