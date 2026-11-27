package measure

import (
	"math/rand/v2"
	"testing"
	"time"
)

// base is an arbitrary whole second; every test works in offsets from it.
var base = time.Unix(1_800_000_000, 0).UTC()

func ms(n int64) time.Time { return base.Add(time.Duration(n) * time.Millisecond) }
func us(n int64) time.Time { return base.Add(time.Duration(n) * time.Microsecond) }

// every returns n timestamps step ms apart, the first at start ms.
func every(n int, step, start int64) []time.Time {
	out := make([]time.Time, n)
	for i := range out {
		out[i] = ms(start + int64(i)*step)
	}
	return out
}

func TestSlidingWindow(t *testing.T) {
	tests := []struct {
		name     string
		ts       []time.Time
		cap      int
		wantMax  int
		wantOver int
		wantN    int
	}{
		{"no events", nil, 100, 0, 0, 0},
		{"exactly the cap, evenly spread", every(100, 10, 0), 100, 100, 0, 100},
		// The 101st event is at +1000 ms, exactly one second after the first:
		// the window is half-open, so it is not in the first window.
		{"one over the cap but a full second apart", every(101, 10, 0), 100, 100, 0, 101},
		{"101 events inside one second", every(101, 9, 0), 100, 101, 1, 101},
		// 60 events at 900..959 ms and 60 at 1000..1059 ms: a calendar-second count
		// sees 60 and 60. Windows starting at 900..919 ms hold 120..101 events.
		{"a burst across a calendar-second boundary", append(every(60, 1, 900), every(60, 1, 1000)...), 100, 120, 20, 120},
		{"two events exactly one second apart", []time.Time{ms(0), ms(1000)}, 100, 1, 0, 2},
		{"two events 999.999 ms apart", []time.Time{us(0), us(999_999)}, 100, 2, 0, 2},
		{"identical timestamps all count", every(150, 0, 5), 100, 150, 150, 150},
		{"unsorted input", []time.Time{ms(30), ms(0), ms(20), ms(10)}, 3, 4, 1, 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SlidingWindow(tt.ts, time.Second, tt.cap)
			if got.Max != tt.wantMax || got.Over != tt.wantOver || got.Windows != tt.wantN {
				t.Errorf("SlidingWindow = {Max:%d Over:%d Windows:%d}, want {Max:%d Over:%d Windows:%d}",
					got.Max, got.Over, got.Windows, tt.wantMax, tt.wantOver, tt.wantN)
			}
		})
	}
}

func TestSlidingWindow_WhereTheWorstWindowStarts(t *testing.T) {
	ts := append(every(10, 100, 0), every(30, 10, 5_000)...)
	got := SlidingWindow(ts, time.Second, 100)
	if got.Max != 30 || !got.At.Equal(ms(5_000)) {
		t.Errorf("worst window = %d at %v, want 30 at %v", got.Max, got.At, ms(5_000))
	}
}

func TestSlidingWindow_DoesNotChangeItsInput(t *testing.T) {
	ts := []time.Time{ms(30), ms(0), ms(20)}
	SlidingWindow(ts, time.Second, 100)
	if !ts[0].Equal(ms(30)) || !ts[1].Equal(ms(0)) || !ts[2].Equal(ms(20)) {
		t.Errorf("the input was reordered: %v", ts)
	}
}

// A brute-force count over every pair of window start and event must agree
// with the two-pointer implementation, on data with many ties and gaps.
func TestSlidingWindow_AgreesWithBruteForce(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 11))
	for round := 0; round < 200; round++ {
		n := 1 + rng.IntN(300)
		ts := make([]time.Time, n)
		for i := range ts {
			ts[i] = us(rng.Int64N(5_000_000)) // five seconds, microsecond resolution
		}
		limit := 1 + rng.IntN(120)
		want := bruteForce(ts, time.Second, limit)
		got := SlidingWindow(ts, time.Second, limit)
		if got.Max != want.Max || got.Over != want.Over || got.Windows != want.Windows {
			t.Fatalf("round %d (n=%d cap=%d): got {Max:%d Over:%d Windows:%d}, brute force {Max:%d Over:%d Windows:%d}",
				round, n, limit, got.Max, got.Over, got.Windows, want.Max, want.Over, want.Windows)
		}
	}
}

func bruteForce(ts []time.Time, span time.Duration, limit int) WindowReport {
	var r WindowReport
	for _, start := range ts {
		n := 0
		for _, u := range ts {
			if !u.Before(start) && u.Before(start.Add(span)) {
				n++
			}
		}
		r.Windows++
		if n > r.Max {
			r.Max = n
		}
		if n > limit {
			r.Over++
		}
	}
	return r
}

func TestPerSecond(t *testing.T) {
	ts := []time.Time{ms(100), ms(900), ms(1000), ms(1999), ms(4000)}
	first, counts := PerSecond(ts)
	if first != base.Unix() {
		t.Errorf("first second = %d, want %d", first, base.Unix())
	}
	want := []int{2, 2, 0, 0, 1} // the empty seconds in between are present
	if len(counts) != len(want) {
		t.Fatalf("counts = %v, want %v", counts, want)
	}
	for i := range want {
		if counts[i] != want[i] {
			t.Fatalf("counts = %v, want %v", counts, want)
		}
	}
}

func TestPerSecond_Empty(t *testing.T) {
	first, counts := PerSecond(nil)
	if first != 0 || len(counts) != 0 {
		t.Errorf("PerSecond(nil) = %d, %v; want 0, empty", first, counts)
	}
}
