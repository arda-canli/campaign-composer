package measure

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestMaxGap(t *testing.T) {
	tests := []struct {
		name    string
		ts      []time.Time
		wantGap time.Duration
		wantAt  time.Time
	}{
		{"no events", nil, 0, time.Time{}},
		{"one event has no gap", []time.Time{ms(5)}, 0, time.Time{}},
		{"even spacing", every(10, 11, 0), 11 * time.Millisecond, ms(0)},
		// Unsorted input must give the same answer: the caller's order is not a time order.
		{"a stall in the middle, input shuffled", []time.Time{ms(300), ms(0), ms(11), ms(22), ms(33), ms(180), ms(190)}, 147 * time.Millisecond, ms(33)},
		{"two equal gaps report the first", []time.Time{ms(0), ms(50), ms(100)}, 50 * time.Millisecond, ms(0)},
		{"identical timestamps are a zero gap", []time.Time{ms(7), ms(7), ms(7)}, 0, time.Time{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := append([]time.Time(nil), tt.ts...)
			gap, at := MaxGap(tt.ts)
			if gap != tt.wantGap || !at.Equal(tt.wantAt) {
				t.Errorf("MaxGap = %v at %v, want %v at %v", gap, at, tt.wantGap, tt.wantAt)
			}
			for i := range before {
				if !before[i].Equal(tt.ts[i]) {
					t.Fatalf("MaxGap reordered the caller's slice")
				}
			}
		})
	}
}

func TestRatePerSecond(t *testing.T) {
	ts := every(200, 10, 0) // 100/s for two seconds: 0..1990 ms
	tests := []struct {
		name     string
		from, to time.Time
		want     float64
	}{
		{"one full second", ms(0), ms(1000), 100},
		{"half a second", ms(500), ms(1000), 100},
		{"the end is exclusive", ms(0), ms(10), 100},
		{"a window with nothing in it", ms(5000), ms(6000), 0},
		{"an empty window is zero, not NaN", ms(1000), ms(1000), 0},
		{"a reversed window is zero", ms(1000), ms(0), 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// A NaN compares false with everything, so it is checked on its own.
			if got := RatePerSecond(ts, tt.from, tt.to); math.IsNaN(got) || math.Abs(got-tt.want) > 1e-9 {
				t.Errorf("RatePerSecond = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParsePgbenchLog(t *testing.T) {
	// client_id transaction_no time script_no time_epoch time_us [schedule_lag]
	log := "0 0 412 0 1800000000 100 31\n0 1 388 0 1800000000 90100 12\n\n0 2 5120 0 1800000001 200 0\n"
	got, err := ParsePgbenchLog(strings.NewReader(log))
	if err != nil {
		t.Fatal(err)
	}
	want := []float64{0.412, 0.388, 5.12}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if math.Abs(got[i]-want[i]) > 1e-9 {
			t.Errorf("latency[%d] = %v ms, want %v", i, got[i], want[i])
		}
	}
	if _, err := ParsePgbenchLog(strings.NewReader("0 0 notanumber 0 1 2\n")); err == nil {
		t.Error("a line whose latency is not a number must be an error, not a silent zero")
	}
	for _, short := range []string{"0 0\n", "0 0 412 0\n", "0 0 412 0 1800000000\n"} {
		if _, err := ParsePgbenchLog(strings.NewReader(short)); err == nil {
			t.Errorf("the short line %q must be an error", short)
		}
	}
	if _, err := ParsePgbenchLog(strings.NewReader("0 0 -5 0 1 2\n")); err == nil {
		t.Error("a negative transaction time must be an error")
	}
	if got, err := ParsePgbenchLog(strings.NewReader("")); err != nil || len(got) != 0 {
		t.Errorf("an empty log is no samples and no error, got %v, %v", got, err)
	}
}

func TestCountLines(t *testing.T) {
	text := "LOG: checkpoint starting: wal\nHINT: checkpoints are occurring too frequently (24 seconds apart)\nLOG: other\nHINT: checkpoints are occurring too frequently (9 seconds apart)\n"
	if got := CountLines(text, "checkpoints are occurring too frequently"); got != 2 {
		t.Errorf("CountLines = %d, want 2", got)
	}
	if got := CountLines(text, "no such thing"); got != 0 {
		t.Errorf("CountLines of an absent phrase = %d, want 0", got)
	}
	// Two matches on one line are one line.
	if got := CountLines("aa aa\nb\n", "aa"); got != 1 {
		t.Errorf("CountLines counted matches, not lines: %d", got)
	}
	if got := CountLines("anything", ""); got != 0 {
		t.Errorf("an empty needle matches nothing, got %d", got)
	}
}

func TestGuardVerdictOf(t *testing.T) {
	const stall = 100 * time.Millisecond
	tests := []struct {
		name    string
		gap     time.Duration
		counter float64
		want    GuardVerdict
	}{
		{"no stall, no counter: the run does not exercise the guard", 60 * time.Millisecond, 0, GuardNotExercised},
		{"no stall but a counter: the guard acted on something smaller", 60 * time.Millisecond, 3, GuardActed},
		{"a single count is enough", 60 * time.Millisecond, 1, GuardActed},
		{"a stall and the counters moved: the guard did the work", 135 * time.Millisecond, 4, GuardActed},
		{"a stall and no counter: nothing explains it", 135 * time.Millisecond, 0, GuardUnexplained},
		{"a gap exactly at the threshold is a stall", stall, 0, GuardUnexplained},
		{"just under the threshold is not", stall - time.Microsecond, 0, GuardNotExercised},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := GuardVerdictOf(tt.gap, stall, tt.counter); got != tt.want {
				t.Errorf("GuardVerdictOf(%v, %v, %v) = %v, want %v", tt.gap, stall, tt.counter, got, tt.want)
			}
		})
	}
}

func TestRecoveryAfter(t *testing.T) {
	first := base.Unix()
	// Second 0.. : 90/s until 99, nothing 100..119 (the outage), back at 120.
	back := series
	tests := []struct {
		name      string
		counts    []int
		from      time.Time
		baseline  float64
		wantFound bool
		wantAfter time.Duration
	}{
		{"back immediately at the return", back([2]int{0, 20}, [2]int{90, 40}), ms(20_000), 90, true, 0},
		{"back after six seconds of ramp", back([2]int{0, 20}, [2]int{0, 6}, [2]int{90, 40}), ms(20_000), 90, true, 6 * time.Second},
		{"a return inside a second counts from the next whole second", back([2]int{0, 20}, [2]int{90, 40}), ms(19_500), 90, true, 500 * time.Millisecond},
		{"a single good second is not enough", back([2]int{0, 20}, [2]int{90, 1}, [2]int{0, 4}, [2]int{90, 40}), ms(20_000), 90, true, 5 * time.Second},
		{"72/s is the 80% line of 90 and counts", back([2]int{0, 20}, [2]int{72, 40}), ms(20_000), 90, true, 0},
		{"71/s does not", back([2]int{0, 20}, [2]int{71, 40}), ms(20_000), 90, false, 0},
		{"a return before the series starts counts from the first second", back([2]int{90, 40}), ms(-5_000), 90, true, 5 * time.Second},
		{"a second that began before the return is not counted", back([2]int{0, 19}, [2]int{90, 40}), ms(19_500), 90, true, 500 * time.Millisecond},
		{"a window that ends exactly with the series counts", back([2]int{0, 20}, [2]int{90, 5}), ms(20_000), 90, true, 0},
		{"a window one second short of the hold does not", back([2]int{0, 20}, [2]int{90, 4}), ms(20_000), 90, false, 0},
		{"never back before the series ends", back([2]int{0, 20}, [2]int{0, 30}), ms(20_000), 90, false, 0},
		{"no baseline means nothing to compare", back([2]int{0, 20}, [2]int{90, 40}), ms(20_000), 0, false, 0},
		{"a return after the series is not found", back([2]int{90, 10}), ms(30_000), 90, false, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			after, found := RecoveryAfter(tt.counts, first, tt.from, tt.baseline, 0.8, 5)
			if found != tt.wantFound || after != tt.wantAfter {
				t.Errorf("RecoveryAfter = %v, %v; want %v, %v", after, found, tt.wantAfter, tt.wantFound)
			}
		})
	}
}
