package clock_test

import (
	"sync"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/platform/clock"
)

func TestFakeNowReturnsStartTime(t *testing.T) {
	start := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	f := clock.NewFake(start)
	if got := f.Now(); !got.Equal(start) {
		t.Fatalf("Now() = %v, want %v", got, start)
	}
}

func TestFakeSetAndAdvance(t *testing.T) {
	start := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	f := clock.NewFake(start)

	f.Advance(90 * time.Second)
	if want := start.Add(90 * time.Second); !f.Now().Equal(want) {
		t.Fatalf("after Advance: Now() = %v, want %v", f.Now(), want)
	}

	later := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	f.Set(later)
	if !f.Now().Equal(later) {
		t.Fatalf("after Set: Now() = %v, want %v", f.Now(), later)
	}

	f.Advance(-time.Hour)
	if want := later.Add(-time.Hour); !f.Now().Equal(want) {
		t.Fatalf("after negative Advance: Now() = %v, want %v", f.Now(), want)
	}
}

func TestFakeIsSafeForConcurrentUse(t *testing.T) {
	start := time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)
	f := clock.NewFake(start)

	const goroutines, steps = 16, 100
	var wg sync.WaitGroup
	for range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range steps {
				f.Advance(time.Millisecond)
				_ = f.Now()
			}
		}()
	}
	wg.Wait()

	want := start.Add(goroutines * steps * time.Millisecond)
	if !f.Now().Equal(want) {
		t.Fatalf("Now() = %v, want %v", f.Now(), want)
	}
}

func TestRealNowIsCloseToWallClock(t *testing.T) {
	var c clock.Clock = clock.Real{}
	before := time.Now()
	got := c.Now()
	after := time.Now()
	if got.Before(before) || got.After(after) {
		t.Fatalf("Real.Now() = %v, want within [%v, %v]", got, before, after)
	}
}
