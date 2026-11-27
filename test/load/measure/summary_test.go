package measure

import (
	"math"
	"testing"
)

func TestSummarize(t *testing.T) {
	tests := []struct {
		name             string
		in               []float64
		wantMin, wantMed float64
		wantMax          float64
	}{
		{"odd count", []float64{5, 1, 3}, 1, 3, 5},
		{"even count takes the mean of the middle two", []float64{4, 1, 2, 3}, 1, 2.5, 4},
		{"single value", []float64{7}, 7, 7, 7},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Summarize(tt.in)
			if got.Min != tt.wantMin || got.Median != tt.wantMed || got.Max != tt.wantMax {
				t.Errorf("Summarize(%v) = %+v, want min %v median %v max %v", tt.in, got, tt.wantMin, tt.wantMed, tt.wantMax)
			}
		})
	}
}

func TestSummarize_EmptyIsNaNNotZero(t *testing.T) {
	got := Summarize(nil)
	if !math.IsNaN(got.Min) || !math.IsNaN(got.Median) || !math.IsNaN(got.Max) {
		t.Errorf("Summarize(nil) = %+v, want NaNs: a zero would read as a measurement", got)
	}
}

func TestSummarize_DoesNotChangeItsInput(t *testing.T) {
	in := []float64{3, 1, 2}
	Summarize(in)
	if in[0] != 3 || in[1] != 1 || in[2] != 2 {
		t.Errorf("the input was sorted in place: %v", in)
	}
}

func TestPercentile(t *testing.T) {
	// 1..100: nearest-rank percentiles are the values themselves.
	vals := make([]float64, 100)
	for i := range vals {
		vals[i] = float64(100 - i) // reversed on purpose
	}
	tests := []struct {
		p    float64
		want float64
	}{
		{5, 5}, {50, 50}, {95, 95}, {99, 99}, {100, 100}, {0, 1},
	}
	for _, tt := range tests {
		if got := Percentile(vals, tt.p); got != tt.want {
			t.Errorf("Percentile(1..100, %v) = %v, want %v", tt.p, got, tt.want)
		}
	}
	if got := Percentile([]float64{42}, 5); got != 42 {
		t.Errorf("Percentile of one value = %v, want 42", got)
	}
	if got := Percentile(nil, 50); !math.IsNaN(got) {
		t.Errorf("Percentile(nil) = %v, want NaN", got)
	}
}

func TestTrim(t *testing.T) {
	counts := make([]int, 30)
	for i := range counts {
		counts[i] = i
	}
	got := Trim(counts, 3)
	if len(got) != 24 || got[0] != 3 || got[len(got)-1] != 26 {
		t.Errorf("Trim(0..29, 3) = %v, want 3..26", got)
	}
	short := []int{1, 2, 3, 4, 5}
	if got := Trim(short, 3); len(got) != 5 {
		t.Errorf("Trim of a short series = %v, want it returned whole", got)
	}
	if got := Floats([]int{1, 2}); len(got) != 2 || got[1] != 2 {
		t.Errorf("Floats = %v", got)
	}
}

func TestPercentile_RoundsTheRankUp(t *testing.T) {
	// Nearest rank: the 95th percentile of ten values is the tenth (rank
	// ceil(9.5) = 10), never the ninth.
	vals := []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	if got := Percentile(vals, 95); got != 10 {
		t.Errorf("Percentile(1..10, 95) = %v, want 10", got)
	}
	if got := Percentile(vals, 5); got != 1 {
		t.Errorf("Percentile(1..10, 5) = %v, want 1", got)
	}
}

func TestTrim_ASeriesJustLongEnoughToTrimIsKeptWhole(t *testing.T) {
	// With n = 3 a series needs 2n+10 = 16 seconds before its ends are cut.
	for _, length := range []int{12, 15} {
		if got := Trim(make([]int, length), 3); len(got) != length {
			t.Errorf("Trim of %d seconds = %d, want it returned whole", length, len(got))
		}
	}
	if got := Trim(make([]int, 16), 3); len(got) != 10 {
		t.Errorf("Trim of 16 seconds = %d, want 10", len(got))
	}
}
