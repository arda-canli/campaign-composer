package pacer_test

import (
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/campaign/pacer"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
)

var slotEpoch = time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

// Acceptance #1 (T18): the handle Wait returns. The pacer's own clock times
// it, so a test drives lateness with the injected clock and nothing sleeps.
func TestWait_TheSlotIsLateWhenTheClockHasMovedMoreThanTheToleranceSinceTheReread(t *testing.T) {
	tests := []struct {
		name     string
		lateBy   time.Duration // the lateness the re-read measured
		advance  time.Duration // how far the local clock has moved since
		wantLate bool
	}{
		{name: "right after the re-read", lateBy: 0, advance: 0, wantLate: false},
		{name: "exactly the tolerance later is still on time", lateBy: 0, advance: lateTolerance, wantLate: false},
		{name: "a millisecond past the tolerance is late", lateBy: 0, advance: lateTolerance + time.Millisecond, wantLate: true},
		{name: "the lateness measured at the re-read is carried over", lateBy: 20 * time.Millisecond, advance: 10 * time.Millisecond, wantLate: false},
		{name: "carried lateness plus elapsed time past the tolerance", lateBy: 20 * time.Millisecond, advance: 11 * time.Millisecond, wantLate: true},
		{name: "lateness inside the tolerance alone is not late", lateBy: lateTolerance, advance: 0, wantLate: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clk := clock.NewFake(slotEpoch)
			e := lateEnv(t, always(tc.lateBy), func(o *pacer.Options) { o.Clock = clk })

			slot, snooze, err := e.p.Wait(t.Context(), sms)
			if err != nil || snooze != 0 {
				t.Fatalf("Wait = %s, %v; want 0, nil", snooze, err)
			}
			clk.Advance(tc.advance)

			if got := slot.Late(clk.Now()); got != tc.wantLate {
				t.Errorf("Late after %s with %s measured = %v, want %v", tc.advance, tc.lateBy, got, tc.wantLate)
			}
		})
	}
}

// Late is arithmetic on the handle: it asks the database nothing, so it holds
// when the pool is gone.
func TestSlot_LateNeedsNoDatabase(t *testing.T) {
	slot := pacer.NewSlot(5*time.Millisecond, slotEpoch, lateTolerance)
	if slot.Late(slotEpoch.Add(25 * time.Millisecond)) {
		t.Error("Late at 5ms + 25ms = the tolerance, want not late")
	}
	if !slot.Late(slotEpoch.Add(26 * time.Millisecond)) {
		t.Error("Late at 5ms + 26ms, want late")
	}
}

func TestSlot_TheZeroSlotIsNeverLate(t *testing.T) {
	var slot pacer.Slot
	if slot.Late(slotEpoch.Add(time.Hour)) {
		t.Error("the zero Slot is the handle of a pacer that does not pace: it is never late")
	}
}

// Acceptance #3 (T18), the pinned numbers.
func TestMaxStartsPerWindow(t *testing.T) {
	tests := []struct {
		name      string
		rate      int
		headroom  float64
		tolerance time.Duration
		want      int
	}{
		// 1 s / 90 = 11.112 ms: (1000 + 30) / 11.112 = 92.69, so 93, plus 1.
		{name: "the defaults", rate: 100, headroom: pacer.DefaultHeadroom, tolerance: pacer.DefaultLateTolerance, want: 94},
		{name: "no delay at all", rate: 100, headroom: pacer.DefaultHeadroom, want: 91},
		// 12.5 ms lattice: 1030 / 12.5 = 82.4, so 83, plus 1.
		{name: "twenty percent headroom", rate: 100, headroom: 0.2, tolerance: pacer.DefaultLateTolerance, want: 84},
		// 1 s / 9 = 111.112 ms: 1030 / 111.112 = 9.27, so 10, plus 1.
		{name: "a slow channel", rate: 10, headroom: pacer.DefaultHeadroom, tolerance: pacer.DefaultLateTolerance, want: 11},
		// 5 ms more tolerance is 0.45 of a slot: 1035 / 11.112 = 93.1, so 94, plus 1.
		{name: "a larger tolerance costs a start", rate: 100, headroom: pacer.DefaultHeadroom, tolerance: 35 * time.Millisecond, want: 95},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := pacer.MaxStartsPerWindow(tc.rate, tc.headroom, tc.tolerance); got != tc.want {
				t.Errorf("MaxStartsPerWindow = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestMaxStartsPerWindow_AtTheDefaultsStaysUnderTheCap(t *testing.T) {
	got := pacer.MaxStartsPerWindow(100, pacer.DefaultHeadroom, pacer.DefaultLateTolerance)
	if got > 100 {
		t.Errorf("the bound at the defaults is %d: S1 would not hold by construction", got)
	}
}

// maxInAnyWindow is the most starts in any closed interval of one second.
func maxInAnyWindow(starts []time.Duration) int {
	slices.Sort(starts)
	best, lo := 0, 0
	for hi := range starts {
		for starts[hi]-starts[lo] > time.Second {
			lo++
		}
		best = max(best, hi-lo+1)
	}
	return best
}

// startsFrom builds the starts of one channel: slots on a lattice at least one
// interval apart (a gap models a slot that was given up or went unused), each
// started by a delay in [0, maxDelay] picked by delay.
func startsFrom(rng *rand.Rand, step, maxDelay time.Duration, n int, delay func() time.Duration) []time.Duration {
	starts := make([]time.Duration, 0, n)
	var slot time.Duration
	for range n {
		starts = append(starts, slot+delay())
		slot += step
		if rng.IntN(10) == 0 {
			slot += time.Duration(rng.Int64N(int64(maxDelay) * 4))
		}
	}
	return starts
}

func checkBound(t *testing.T, seed uint64, rate int, headroom float64) {
	t.Helper()
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	step := pacer.SlotInterval(rate, headroom)
	maxDelay := pacer.DefaultLateTolerance
	bound := pacer.MaxStartsPerWindow(rate, headroom, pacer.DefaultLateTolerance)

	delays := map[string]func() time.Duration{
		"uniform":     func() time.Duration { return time.Duration(rng.Int64N(int64(maxDelay) + 1)) },
		"extremes":    func() time.Duration { return maxDelay * time.Duration(rng.IntN(2)) },
		"a late wave": func() time.Duration { return maxDelay }, // all as late as allowed
		"punctual":    func() time.Duration { return 0 },
	}
	for name, delay := range delays {
		starts := startsFrom(rng, step, maxDelay, 4000, delay)
		if got := maxInAnyWindow(starts); got > bound {
			t.Fatalf("seed %d, %s delays: %d starts in one second, want at most %d", seed, name, got, bound)
		}
	}
}

// The adversary that makes the bound tight: the first k slots go out as late as
// allowed and the rest on time, so a window can begin with a late start of an
// early slot and end with an on-time start of a slot 1 s + tolerance
// later. Every k is tried; the worst is within one of the bound, which shows
// the formula is not slack by a whole interval or more.
func TestMaxStartsPerWindow_TheWorstPatternReachesTheBoundWithinOneAndNeverExceedsIt(t *testing.T) {
	step := pacer.SlotInterval(100, pacer.DefaultHeadroom)
	maxDelay := pacer.DefaultLateTolerance
	bound := pacer.MaxStartsPerWindow(100, pacer.DefaultHeadroom, pacer.DefaultLateTolerance)

	worst := 0
	for k := 0; k <= 200; k++ {
		starts := make([]time.Duration, 0, 300)
		for i := range 300 {
			start := time.Duration(i) * step
			if i < k {
				start += maxDelay
			}
			starts = append(starts, start)
		}
		worst = max(worst, maxInAnyWindow(starts))
	}
	if worst > bound || worst < bound-1 {
		t.Errorf("worst pattern puts %d starts in one second, want %d or %d (the bound)", worst, bound-1, bound)
	}
}

func TestMaxInAnyWindow_ACloseSecondHoldsBothEnds(t *testing.T) {
	if got := maxInAnyWindow([]time.Duration{0, time.Second, time.Second + 1}); got != 2 {
		t.Errorf("maxInAnyWindow of {0, 1s, 1s+1ns} = %d, want 2", got)
	}
}

func TestMaxStartsPerWindow_NoPerturbedLatticeExceedsIt(t *testing.T) {
	for seed := uint64(1); seed <= 200; seed++ {
		checkBound(t, seed, 100, pacer.DefaultHeadroom)
	}
	for _, c := range []struct {
		rate     int
		headroom float64
	}{{10, 0.1}, {250, 0.25}, {1000, 0.05}, {37, 0.45}} {
		for seed := uint64(1); seed <= 20; seed++ {
			checkBound(t, seed, c.rate, c.headroom)
		}
	}
}

func FuzzMaxStartsPerWindow(f *testing.F) {
	f.Add(uint64(1), 100, 0.10)
	f.Add(uint64(7), 10, 0.45)
	f.Add(uint64(42), 5000, 0.01)
	f.Fuzz(func(t *testing.T, seed uint64, rate int, headroom float64) {
		if rate < 1 || rate > 10000 || !(headroom > 0 && headroom < 0.5) {
			t.Skip()
		}
		checkBound(t, seed, rate, headroom)
	})
}

// F1 of the load proof (T12a-2): the time the re-read took is lateness the
// database's clock cannot see. The database reads its clock somewhere between
// the moment the pacer asks and the moment the answer is in, so the local
// reference must be the moment it asked: then the estimate can only err late.
func TestWait_TheTimeTheRereadTookCountsAsLateness(t *testing.T) {
	tests := []struct {
		name     string
		lateBy   time.Duration // what the database's clock says
		took     time.Duration // how long the re-read took on the local clock
		advance  time.Duration // local time since the answer
		wantLate bool
	}{
		{name: "a re-read of 50 ms makes an on-time slot late", lateBy: 0, took: 50 * time.Millisecond, wantLate: true},
		{name: "a re-read of exactly the tolerance is still on time", lateBy: 0, took: lateTolerance, wantLate: false},
		{name: "the re-read adds to the lateness the database saw", lateBy: 10 * time.Millisecond, took: 21 * time.Millisecond, wantLate: true},
		{name: "the re-read, the lateness and the time since all add up", lateBy: 10 * time.Millisecond, took: 10 * time.Millisecond, advance: 10 * time.Millisecond, wantLate: false},
		{name: "one more millisecond since and it is late", lateBy: 10 * time.Millisecond, took: 10 * time.Millisecond, advance: 11 * time.Millisecond, wantLate: true},
		{name: "a fast re-read costs nothing", lateBy: 0, took: 0, advance: 0, wantLate: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clk := clock.NewFake(slotEpoch)
			e := lateEnv(t, always(tc.lateBy), func(o *pacer.Options) { o.Clock = clk })
			e.p.AdvanceDuringReread(clk, tc.took)

			slot, snooze, err := e.p.Wait(t.Context(), sms)
			if err != nil || snooze != 0 {
				t.Fatalf("Wait = %s, %v; want 0, nil", snooze, err)
			}
			clk.Advance(tc.advance)

			if got := slot.Late(clk.Now()); got != tc.wantLate {
				t.Errorf("Late with %s measured, a re-read of %s and %s since = %v, want %v", tc.lateBy, tc.took, tc.advance, got, tc.wantLate)
			}
		})
	}
}
