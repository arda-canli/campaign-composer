package measure

import (
	"testing"
	"time"
)

// series builds per-second counts: n seconds of rate each, in order.
func series(parts ...[2]int) []int {
	var out []int
	for _, p := range parts {
		for range p[1] {
			out = append(out, p[0])
		}
	}
	return out
}

func TestRecovery(t *testing.T) {
	first := base.Unix()
	// Seconds 0..100 at 90/s, killed at 100.5 s (inside second 100), nothing
	// in seconds 101..115, then 90/s again from second 116.
	steady := series([2]int{90, 101}, [2]int{0, 15}, [2]int{90, 60})
	tests := []struct {
		name         string
		counts       []int
		kill         time.Time
		from         time.Time
		hold         int
		wantDipped   bool
		wantFound    bool
		wantAfter    time.Duration
		wantBaseline float64
	}{
		{"a clean outage and a clean return", steady, ms(100_500), ms(10_000), 5, true, true, 15500 * time.Millisecond, 90},
		{"never dips: nothing to recover from", series([2]int{90, 200}), ms(100_500), ms(10_000), 5, false, false, 0, 90},
		{"does not recover before the series ends", series([2]int{90, 101}, [2]int{0, 30}), ms(100_500), ms(10_000), 5, true, false, 0, 90},
		{"a partial recovery at 85/s is above 80% of 90 (72)", series([2]int{90, 101}, [2]int{0, 10}, [2]int{85, 50}), ms(100_500), ms(10_000), 5, true, true, 10500 * time.Millisecond, 90},
		// Sustained means every second of the hold window: a window that is only
		// 78 on average (60, 60, 90, 90, 90) is not back yet.
		{"60/s is below 80% of 90 and keeps waiting", series([2]int{90, 101}, [2]int{0, 10}, [2]int{60, 20}, [2]int{90, 50}), ms(100_500), ms(10_000), 5, true, true, 30500 * time.Millisecond, 90},
		// A single good second inside the outage must not count as recovery.
		{"one spike inside the outage is not a recovery", series([2]int{90, 101}, [2]int{0, 5}, [2]int{90, 1}, [2]int{0, 5}, [2]int{90, 50}), ms(100_500), ms(10_000), 5, true, true, 11500 * time.Millisecond, 90},
		{"the ramp before 'from' is not the baseline", append(series([2]int{10, 5}, [2]int{30, 5}), series([2]int{90, 101}, [2]int{0, 15}, [2]int{90, 60})...), ms(110_500), ms(10_000), 5, true, true, 15500 * time.Millisecond, 90},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Recovery(tt.counts, first, tt.kill, tt.from, 0.8, tt.hold)
			if got.Baseline != tt.wantBaseline {
				t.Errorf("Baseline = %v, want %v", got.Baseline, tt.wantBaseline)
			}
			if got.Dipped != tt.wantDipped || got.Found != tt.wantFound {
				t.Fatalf("Dipped = %v, Found = %v; want %v, %v", got.Dipped, got.Found, tt.wantDipped, tt.wantFound)
			}
			if got.After != tt.wantAfter {
				t.Errorf("After = %v, want %v", got.After, tt.wantAfter)
			}
		})
	}
}

func TestRecovery_BaselineIsAMedianNotAMean(t *testing.T) {
	// One zero second before the kill must not drag the baseline down.
	counts := series([2]int{90, 50}, [2]int{0, 1}, [2]int{90, 50}, [2]int{0, 15}, [2]int{90, 60})
	got := Recovery(counts, base.Unix(), ms(100_500), ms(0), 0.8, 5)
	if got.Baseline != 90 {
		t.Errorf("Baseline = %v, want 90", got.Baseline)
	}
}

func TestRecovery_NoBaselineIsNotFound(t *testing.T) {
	// A kill before the baseline window starts has no pre-kill seconds.
	got := Recovery(series([2]int{90, 10}), base.Unix(), ms(2_000), ms(5_000), 0.8, 5)
	if got.Found || got.Dipped || got.Baseline != 0 {
		t.Errorf("Recovery with no baseline = %+v, want nothing found", got)
	}
}

func TestRecovery_OutageLength(t *testing.T) {
	counts := series([2]int{90, 101}, [2]int{0, 15}, [2]int{90, 60})
	got := Recovery(counts, base.Unix(), ms(100_500), ms(10_000), 0.8, 5)
	if got.Outage != 15*time.Second {
		t.Errorf("Outage = %v, want 15s (101..115 s)", got.Outage)
	}
}

func TestRecovery_BaselineOfAnOddNumberOfSeconds(t *testing.T) {
	// 11 whole seconds before the kill, one of them a dip: the median is the
	// middle value, not the smallest.
	counts := series([2]int{90, 5}, [2]int{0, 1}, [2]int{90, 5}, [2]int{0, 15}, [2]int{90, 60})
	got := Recovery(counts, base.Unix(), ms(11_500), ms(0), 0.8, 5)
	if got.Baseline != 90 {
		t.Errorf("Baseline = %v, want 90", got.Baseline)
	}
}
