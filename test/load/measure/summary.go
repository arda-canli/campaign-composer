package measure

import (
	"math"
	"slices"
)

// Summary is the spread of one number across runs. With three runs only the
// extremes and the middle mean anything, so nothing fancier is offered.
type Summary struct {
	Min    float64 `json:"min"`
	Median float64 `json:"median"`
	Max    float64 `json:"max"`
}

// Summarize returns the min, median and max of vals. Empty input gives NaNs,
// because a zero would read as a measurement.
func Summarize(vals []float64) Summary {
	if len(vals) == 0 {
		return Summary{math.NaN(), math.NaN(), math.NaN()}
	}
	s := slices.Clone(vals)
	slices.Sort(s)
	med := s[len(s)/2]
	if len(s)%2 == 0 {
		med = (s[len(s)/2-1] + s[len(s)/2]) / 2
	}
	return Summary{Min: s[0], Median: med, Max: s[len(s)-1]}
}

// Percentile is the nearest-rank percentile (p in 0..100) of vals, NaN when
// vals is empty. Nearest rank always returns a value that was observed.
func Percentile(vals []float64, p float64) float64 {
	if len(vals) == 0 {
		return math.NaN()
	}
	s := slices.Clone(vals)
	slices.Sort(s)
	rank := int(math.Ceil(p / 100 * float64(len(s))))
	return s[min(max(rank, 1), len(s))-1]
}

// Trim drops n values from each end of counts: the first and last seconds of a
// send are the ramp, not the rate. When fewer than 2n+10 values would remain
// the series is returned whole, so a short run is not reduced to nothing.
func Trim(counts []int, n int) []int {
	if len(counts) < 2*n+10 {
		return counts
	}
	return counts[n : len(counts)-n]
}

// Floats converts counts for Summarize and Percentile.
func Floats(counts []int) []float64 {
	out := make([]float64, len(counts))
	for i, c := range counts {
		out[i] = float64(c)
	}
	return out
}
