package pacer

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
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

// LateTolerance is how late after its slot a send may go out.
func (p *Pacer) LateTolerance() time.Duration { return p.lateTolerance }

// FabricateNowAfterSleep makes the state read after each sleep report the
// database's clock as now(n, slot), where n counts the reads from 1 and slot is
// the slot just slept for. The pause is still read for real. It lets a test
// make a worker late without sleeping.
func (p *Pacer) FabricateNowAfterSleep(now func(n int, slot time.Time) time.Time) {
	realRead := p.reread
	var n atomic.Int64
	p.reread = func(ctx context.Context, ch domain.Channel, slot time.Time) (time.Time, time.Time, error) {
		pausedUntil, realNow, err := realRead(ctx, ch, slot)
		fake := now(int(n.Add(1)), slot)
		// The real read raises pausedUntil to the database's clock, as production
		// compares it with that same clock. Against a fabricated now that is
		// behind the real one (a slow machine, a slot in the past), the raised
		// value would look like a pause. Only a pause past the real clock is one.
		if !pausedUntil.After(realNow) {
			pausedUntil = fake
		}
		return pausedUntil, fake, err
	}
}

// HoldBackReason is the reason label Wait counts a refused acquisition under.
func (p *Pacer) HoldBackReason(a Acquisition) string {
	_, reason := p.holdBack(a)
	return reason
}

// AdvanceDuringReread makes every state read after a sleep take d on clk, as a
// slow query or a starved worker would: the clock moves between the moment the
// pacer asks and the moment the answer is in.
func (p *Pacer) AdvanceDuringReread(clk *clock.Fake, d time.Duration) {
	inner := p.reread
	p.reread = func(ctx context.Context, ch domain.Channel, slot time.Time) (time.Time, time.Time, error) {
		pausedUntil, now, err := inner(ctx, ch, slot)
		clk.Advance(d)
		return pausedUntil, now, err
	}
}
