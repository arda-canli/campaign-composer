package provider

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/arda-canli/campaign-composer/internal/platform/clock"
)

// Bounds of the mock's own rate limit, in requests per second.
const (
	minRateLimit = 1
	maxRateLimit = 100000
)

// Burst is how many requests the limiter lets through at one instant: a tenth
// of a second's worth, at least one. Real providers allow short bursts, and
// the app's pacer (S1) spreads sends evenly, so a small burst is enough to
// absorb jitter without letting a whole second's quota through at once.
func Burst(perSecond int) int { return max(1, perSecond/10) }

// RateLimiter enforces the mock provider's own limit: perSecond requests per
// second with a burst of Burst(perSecond). It is a token bucket written in
// its virtual-scheduling form (GCRA): instead of a token count and a refill
// timestamp it keeps one number, the time at which the bucket would be empty
// again. The two forms admit exactly the same requests, and this one needs
// only integer arithmetic, so tests can assert exact waits and a long
// idle period can neither overflow nor accumulate rounding error.
//
// One process serves one channel, so one limiter is the per-channel limit.
// It is safe for concurrent use.
type RateLimiter struct {
	clock clock.Clock
	// interval is the time one token takes to refill; window is how much
	// "debt" the bucket tolerates, i.e. interval times the burst.
	interval, window int64 // nanoseconds

	mu sync.Mutex
	// emptyAt is when the bucket will be empty again, in Unix nanoseconds.
	// A bucket that is full has emptyAt at or before now.
	emptyAt int64
}

// NewRateLimiter returns a limiter that starts full. perSecond must be within
// 1 to 100000.
func NewRateLimiter(clk clock.Clock, perSecond int) (*RateLimiter, error) {
	if clk == nil {
		return nil, errors.New("provider: a rate limiter needs a clock")
	}
	if perSecond < minRateLimit || perSecond > maxRateLimit {
		return nil, fmt.Errorf("provider: rate limit must be between %d and %d per second (got %d)", minRateLimit, maxRateLimit, perSecond)
	}
	interval := int64(time.Second) / int64(perSecond)
	return &RateLimiter{clock: clk, interval: interval, window: interval * int64(Burst(perSecond))}, nil
}

// Allow takes one token if there is one. When there is none it takes nothing
// and returns how long until the next token is available.
func (l *RateLimiter) Allow() (ok bool, wait time.Duration) {
	now := l.clock.Now().UnixNano()
	l.mu.Lock()
	defer l.mu.Unlock()

	// A bucket cannot be emptier than its burst. This only matters when the
	// clock stepped back: without it the limiter would refuse everything
	// until the clock caught up with the old reading.
	l.emptyAt = min(l.emptyAt, now+l.window)

	next := max(l.emptyAt, now) + l.interval
	if over := next - now - l.window; over > 0 {
		return false, time.Duration(over)
	}
	l.emptyAt = next
	return true, 0
}
