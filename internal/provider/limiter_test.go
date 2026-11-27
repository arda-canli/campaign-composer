package provider_test

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/provider"
)

func TestBurstIsATenthOfTheLimitAtLeastOne(t *testing.T) {
	for perSecond, want := range map[int]int{1: 1, 9: 1, 10: 1, 19: 1, 20: 2, 120: 12, 100: 10, 100000: 10000} {
		if got := provider.Burst(perSecond); got != want {
			t.Errorf("Burst(%d) = %d, want %d", perSecond, got, want)
		}
	}
}

func TestNewRateLimiterBoundsTheLimit(t *testing.T) {
	clk := clock.NewFake(time.Unix(0, 0))
	for _, bad := range []int{-1, 0, 100001} {
		if _, err := provider.NewRateLimiter(clk, bad); err == nil {
			t.Errorf("NewRateLimiter(%d) succeeded", bad)
		}
	}
	for _, ok := range []int{1, 120, 100000} {
		if _, err := provider.NewRateLimiter(clk, ok); err != nil {
			t.Errorf("NewRateLimiter(%d): %v", ok, err)
		}
	}
}

// drain asks the limiter n times at the clock's current instant and returns
// how many were allowed and the waits of the ones that were not.
func drain(l *provider.RateLimiter, n int) (allowed int, waits []time.Duration) {
	for range n {
		if ok, wait := l.Allow(); ok {
			allowed++
		} else {
			waits = append(waits, wait)
		}
	}
	return allowed, waits
}

func TestRateLimiterBurstOfOneAdmitsOneThenRefusesWithTheExactWait(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 11, 26, 9, 30, 0, 0, time.UTC))
	l, err := provider.NewRateLimiter(clk, 10) // burst = max(1, 10/10) = 1
	if err != nil {
		t.Fatal(err)
	}

	allowed, waits := drain(l, 30)

	if allowed != 1 {
		t.Errorf("allowed %d of 30 at one instant, want exactly the burst of 1", allowed)
	}
	if len(waits) != 29 {
		t.Fatalf("refused %d, want 29", len(waits))
	}
	for i, w := range waits {
		if w != 100*time.Millisecond {
			t.Fatalf("refusal %d: wait = %v, want 100ms (one token at 10/s)", i, w)
		}
	}
}

func TestRateLimiterRefillsAtTheConfiguredRate(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 11, 26, 9, 30, 0, 0, time.UTC))
	l, _ := provider.NewRateLimiter(clk, 10)
	drain(l, 30) // empty the bucket

	// A request every 100 ms is exactly the rate: every one is admitted, so
	// a second of simulated time carries 10 messages through.
	var admitted int
	for range 10 {
		clk.Advance(100 * time.Millisecond)
		if ok, wait := l.Allow(); ok {
			admitted++
		} else {
			t.Fatalf("a request exactly one interval after the last was refused (wait %v)", wait)
		}
	}
	if admitted != 10 {
		t.Errorf("admitted %d in one second at 10/s, want 10", admitted)
	}

	// 99 ms is not enough, and the refusal says how long is left.
	clk.Advance(99 * time.Millisecond)
	if ok, wait := l.Allow(); ok || wait != time.Millisecond {
		t.Errorf("after 99 ms: allowed=%v wait=%v, want refused with 1ms left", ok, wait)
	}
}

func TestRateLimiterRefillIsCappedAtTheBurst(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 11, 26, 9, 30, 0, 0, time.UTC))
	l, _ := provider.NewRateLimiter(clk, 100) // burst 10

	if allowed, _ := drain(l, 30); allowed != 10 {
		t.Fatalf("first instant: allowed %d, want the burst of 10", allowed)
	}
	// A whole second would refill 100 tokens, but the bucket holds only 10:
	// an idle period must not bank an unbounded burst.
	clk.Advance(time.Second)
	if allowed, _ := drain(l, 30); allowed != 10 {
		t.Errorf("after 1 s: allowed %d, want 10 (capped at the burst, not the 100 earned)", allowed)
	}
}

func TestRateLimiterRecoversWhenTheClockMovesBackwards(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 11, 26, 9, 30, 0, 0, time.UTC))
	l, _ := provider.NewRateLimiter(clk, 10)
	l.Allow() // the bucket is now empty

	clk.Advance(-time.Hour)

	// A step back (an NTP correction, say) must not grant extra tokens: the
	// bucket is still empty. Nor may it lock the limiter until the clock
	// catches up with the old reading: one interval later there is a token.
	if ok, wait := l.Allow(); ok || wait != 100*time.Millisecond {
		t.Fatalf("after the clock went back: allowed=%v wait=%v, want refused with one interval (100ms) to wait", ok, wait)
	}
	clk.Advance(100 * time.Millisecond)
	if ok, wait := l.Allow(); !ok {
		t.Errorf("one interval after the step back: refused (wait %v), want admitted", wait)
	}
}

func TestRateLimiterNeverAdmitsMoreThanTheBurstUnderConcurrency(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 11, 26, 9, 30, 0, 0, time.UTC))
	l, _ := provider.NewRateLimiter(clk, 100) // burst 10

	var (
		wg      sync.WaitGroup
		allowed atomic.Int64
	)
	for range 400 {
		wg.Go(func() {
			if ok, _ := l.Allow(); ok {
				allowed.Add(1)
			}
		})
	}
	wg.Wait()

	if got := allowed.Load(); got != 10 {
		t.Errorf("%d of 400 simultaneous requests admitted, want exactly the burst of 10", got)
	}
}
