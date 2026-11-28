package measure

import (
	"bufio"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// MaxGap is the longest silence between two consecutive events, and where it
// starts (the earlier event). It needs no ordering of ts and does not reorder
// it. Fewer than two distinct instants give a zero gap and a zero time. It is
// how a stall of the sender shows up: the pacer hands out a slot every 11 ms,
// so a silence of 100 ms or more is a stall that released a burst after it.
func MaxGap(ts []time.Time) (time.Duration, time.Time) {
	sorted := slices.Clone(ts)
	slices.SortFunc(sorted, func(a, b time.Time) int { return a.Compare(b) })
	var gap time.Duration
	var at time.Time
	for i := 1; i < len(sorted); i++ {
		if d := sorted[i].Sub(sorted[i-1]); d > gap {
			gap, at = d, sorted[i-1]
		}
	}
	return gap, at
}

// RatePerSecond is the number of events in [from, to) per second. An empty or
// reversed window is zero, not NaN, so it can be compared and charted.
func RatePerSecond(ts []time.Time, from, to time.Time) float64 {
	span := to.Sub(from).Seconds()
	if span <= 0 {
		return 0
	}
	n := 0
	for _, t := range ts {
		if !t.Before(from) && t.Before(to) {
			n++
		}
	}
	return float64(n) / span
}

// ParsePgbenchLog reads a pgbench per-transaction log (-l), whose lines are
//
//	client_id transaction_no time script_no time_epoch time_us [schedule_lag]
//
// and returns the transaction times (the third field, microseconds) in
// milliseconds. A malformed line is an error: a silent zero would pass for a
// fast round trip.
func ParsePgbenchLog(r io.Reader) ([]float64, error) {
	var out []float64
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 6 {
			return nil, fmt.Errorf("pgbench log line %d: %d fields, want at least 6: %q", n, len(f), line)
		}
		us, err := strconv.ParseFloat(f[2], 64)
		if err != nil || us < 0 || math.IsNaN(us) {
			return nil, fmt.Errorf("pgbench log line %d: transaction time %q is not a number of microseconds", n, f[2])
		}
		out = append(out, us/1000)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read the pgbench log: %w", err)
	}
	return out, nil
}

// CountLines is how many lines of text contain needle. An empty needle
// matches nothing.
func CountLines(text, needle string) int {
	if needle == "" {
		return 0
	}
	n := 0
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, needle) {
			n++
		}
	}
	return n
}

// GuardVerdict says what a run shows about the send-time guard (D-022).
type GuardVerdict string

const (
	// GuardNotExercised means no stall happened and no counter moved. The run
	// proves the bound held, but not that the guard can hold it.
	GuardNotExercised GuardVerdict = "not_exercised"
	// GuardActed means a counter moved (the guard gave up at least one slot or
	// send). With a stall in the run, that is the guard doing its work.
	GuardActed GuardVerdict = "acted"
	// GuardUnexplained means the sender went quiet for stall or longer and neither
	// counter moved, so either the guard missed what it is for, or the stall
	// was somewhere it does not see.
	GuardUnexplained GuardVerdict = "unexplained"
)

// GuardVerdictOf judges a run from the longest silence of the sender's
// request starts (maxGap), the silence that counts as a stall, and the sum of
// the guard's two counters (pacer_late_slots_total, sender_post_commit_late_total).
func GuardVerdictOf(maxGap, stall time.Duration, counter float64) GuardVerdict {
	switch {
	case counter > 0:
		return GuardActed
	case maxGap >= stall:
		return GuardUnexplained
	default:
		return GuardNotExercised
	}
}

// RecoveryAfter is how long after from the series is back: the start of the
// first run of hold consecutive whole seconds, beginning no earlier than the
// first whole second at or after from, that are all at or above frac of
// baseline. counts[i] is the rate in second first+i. It is the recovery
// measured from the service's return, where Recovery measures it from the
// kill. Found is false when there is no baseline or no such run.
func RecoveryAfter(counts []int, first int64, from time.Time, baseline, frac float64, hold int) (time.Duration, bool) {
	if baseline <= 0 || hold < 1 {
		return 0, false
	}
	threshold := frac * baseline
	start := int(math.Ceil(float64(from.UnixNano()-first*int64(time.Second)) / float64(time.Second)))
	start = max(start, 0)
	for i := start; i+hold <= len(counts); i++ {
		if sustained(counts, i, hold, threshold) {
			return time.Duration(first+int64(i))*time.Second - time.Duration(from.UnixNano()), true
		}
	}
	return 0, false
}
