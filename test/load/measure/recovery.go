package measure

import (
	"math"
	"slices"
	"time"
)

// RecoveryReport says how a per-second throughput series came back after a
// kill.
type RecoveryReport struct {
	// Baseline is the median per-second rate before the kill.
	Baseline float64 `json:"baseline_per_s"`
	// Dipped is whether the rate fell below the threshold after the kill at
	// all; a kill nobody noticed has nothing to recover from.
	Dipped bool `json:"dipped"`
	// Found is whether it came back before the series ended.
	Found bool `json:"found"`
	// After is the time from the kill to the start of the first sustained
	// window back at the threshold.
	After time.Duration `json:"after_kill_ns"`
	// Outage is how long the rate stayed below the threshold, from the first
	// second under it to the start of the recovered window.
	Outage time.Duration `json:"outage_ns"`
}

// Recovery finds when throughput is back. counts[i] is the rate in second
// first+i. The baseline is the median over the whole seconds from baselineFrom
// to the one holding the kill (that second is partial, so it is left out), and
// the threshold is frac of it. Recovery is the first second, after the rate has
// dipped below the threshold, that starts hold consecutive seconds that are all
// at or above it: every second, not their average, so one good second inside an
// outage is not a recovery.
func Recovery(counts []int, first int64, kill, baselineFrom time.Time, frac float64, hold int) RecoveryReport {
	var r RecoveryReport
	killSec := int(kill.Unix() - first)
	from := int(math.Ceil(float64(baselineFrom.UnixNano()-first*int64(time.Second)) / float64(time.Second)))
	from, killSec = max(from, 0), min(killSec, len(counts))
	if from >= killSec {
		return r
	}
	pre := make([]float64, 0, killSec-from)
	for _, n := range counts[from:killSec] {
		pre = append(pre, float64(n))
	}
	slices.Sort(pre)
	r.Baseline = pre[len(pre)/2]
	if len(pre)%2 == 0 {
		r.Baseline = (pre[len(pre)/2-1] + pre[len(pre)/2]) / 2
	}
	threshold := frac * r.Baseline
	low := func(i int) bool { return float64(counts[i]) < threshold }

	// The first whole second after the kill.
	start := killSec
	if kill.Nanosecond() != 0 || kill.Unix() != first+int64(killSec) {
		start = killSec + 1
	}
	dip := -1
	for i := start; i < len(counts); i++ {
		if low(i) {
			dip = i
			break
		}
	}
	if dip < 0 {
		return r
	}
	r.Dipped = true
	for i := dip; i+hold <= len(counts); i++ {
		if sustained(counts, i, hold, threshold) {
			r.Found = true
			r.After = time.Duration(first+int64(i))*time.Second - time.Duration(kill.UnixNano())
			r.Outage = time.Duration(i-dip) * time.Second
			return r
		}
	}
	return r
}

func sustained(counts []int, i, hold int, threshold float64) bool {
	for _, n := range counts[i : i+hold] {
		if float64(n) < threshold {
			return false
		}
	}
	return true
}
