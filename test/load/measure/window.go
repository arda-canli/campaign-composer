// Package measure holds the pure arithmetic of the load harness (test/load):
// sliding windows, consent verdicts, recovery detection, summaries and SVG
// charts. It has no I/O and no build tag, so `make test` runs its tests: a
// harness whose detectors are wrong would pass every run, and the detectors
// are the evidence.
package measure

import (
	"slices"
	"time"
)

// WindowReport is the busiest sliding window of a list of timestamps.
type WindowReport struct {
	Max     int       `json:"max"`     // the most events in any window
	At      time.Time `json:"at"`      // where the busiest window starts
	Windows int       `json:"windows"` // how many windows were examined (one per event)
	Over    int       `json:"over"`    // how many of them held more than the cap
}

// SlidingWindow counts, for every event, how many events fall in the window
// that starts at it and lasts span: [t, t+span). The busiest window always
// starts at an event, so examining one window per event is exhaustive.
//
// The window is half-open at the microsecond resolution Postgres keeps, which
// is exactly what the provider's own statistic counts ("from this row up to
// 999999 microseconds later"), so this number and the provider's must agree on
// the same rows. Calendar-second buckets would split a burst across two
// seconds and report half of it, which is the mistake this exists to catch.
func SlidingWindow(ts []time.Time, span time.Duration, limit int) WindowReport {
	sorted := slices.Clone(ts) // never reorder the caller's data
	slices.SortFunc(sorted, func(a, b time.Time) int { return a.Compare(b) })

	var r WindowReport
	first := 0 // the first event at or after this window's start (ties included)
	end := 0   // the first event at or after this window's end
	for i, start := range sorted {
		// Events with the same timestamp all lie in the window that starts at
		// it, so a window is counted from the first of such a run, not from i.
		if i > 0 && !start.Equal(sorted[i-1]) {
			first = i
		}
		end = max(end, first)
		horizon := start.Add(span)
		for end < len(sorted) && sorted[end].Before(horizon) {
			end++
		}
		n := end - first
		r.Windows++
		if n > r.Max {
			r.Max, r.At = n, start
		}
		if n > limit {
			r.Over++
		}
	}
	return r
}

// PerSecond counts events per calendar second, from the second of the first
// event to the second of the last, empty seconds included so that an index is a
// true time. first is that first second as Unix time.
func PerSecond(ts []time.Time) (first int64, counts []int) {
	if len(ts) == 0 {
		return 0, nil
	}
	lo, hi := ts[0].Unix(), ts[0].Unix()
	for _, t := range ts {
		lo, hi = min(lo, t.Unix()), max(hi, t.Unix())
	}
	counts = make([]int, hi-lo+1)
	for _, t := range ts {
		counts[t.Unix()-lo]++
	}
	return lo, counts
}
