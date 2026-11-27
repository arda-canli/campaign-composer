package pacer_test

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/pacer"
)

const lateTolerance = 30 * time.Millisecond

// lateEnv is an env whose channels are booked an hour ahead, so that the
// slots Wait takes are exactly one interval apart and no real time that passes
// during the test can overtake next_slot. The injected sleeper returns at
// once, and nowAfterSleep fabricates the database clock that each read after a
// sleep reports (n counts the reads from 1), as an offset from the slot: that
// is how a test makes a worker late without sleeping.
func lateEnv(t *testing.T, lateBy func(n int) time.Duration, tweak ...func(*pacer.Options)) *env {
	t.Helper()
	e := newEnv(t, append([]func(*pacer.Options){withHorizon(2 * time.Hour)}, tweak...)...)
	e.aheadBy(sms, time.Hour)
	e.aheadBy(email, time.Hour)
	e.p.FabricateNowAfterSleep(func(n int, slot time.Time) time.Time { return slot.Add(lateBy(n)) })
	return e
}

func always(d time.Duration) func(int) time.Duration { return func(int) time.Duration { return d } }

// slotsTaken is how many intervals channel_throttle's next_slot has moved
// since it was last at before: the slots consumed, whether used or lost.
func (e *env) slotsTaken(ch domain.Channel, before time.Time) int64 {
	e.t.Helper()
	next, _, _ := e.state(ch)
	return int64(next.Sub(before) / e.p.Interval(ch))
}

// histogram returns the observation count and sum of one series.
func (e *env) histogram(name string, labels map[string]string) (count uint64, sum float64) {
	e.t.Helper()
	families, err := e.reg.Gather()
	if err != nil {
		e.t.Fatal(err)
	}
	for _, fam := range families {
		if fam.GetName() != name {
			continue
		}
	series:
		for _, m := range fam.GetMetric() {
			have := map[string]string{}
			for _, l := range m.GetLabel() {
				have[l.GetName()] = l.GetValue()
			}
			for k, v := range labels {
				if have[k] != v {
					continue series
				}
			}
			return m.GetHistogram().GetSampleCount(), m.GetHistogram().GetSampleSum()
		}
	}
	e.t.Fatalf("no histogram %s%v", name, labels)
	return 0, 0
}

var smsLabel = map[string]string{"channel": "sms"}

// Acceptance #1.
func TestWait_ASendWithinTheToleranceOfItsSlotGoesOutAndIsMeasured(t *testing.T) {
	tests := []struct {
		name    string
		lateBy  time.Duration
		wantSum float64 // seconds observed in pacer_late_seconds
	}{
		{name: "dead on its slot", lateBy: 0, wantSum: 0},
		{name: "a little late", lateBy: 10 * time.Millisecond, wantSum: 0.010},
		{name: "exactly the tolerance still goes out", lateBy: lateTolerance, wantSum: 0.030},
		// The clocks of the database and of the sleep can disagree by a
		// fraction of a millisecond; an early reading is zero lateness, not a
		// negative observation.
		{name: "early reads as zero lateness", lateBy: -2 * time.Millisecond, wantSum: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := lateEnv(t, always(tc.lateBy))
			before, _, _ := e.state(sms)

			_, snooze, err := e.p.Wait(t.Context(), sms)

			if err != nil || snooze != 0 {
				t.Fatalf("Wait = %s, %v; want 0, nil", snooze, err)
			}
			if got := e.slotsTaken(sms, before); got != 1 {
				t.Errorf("slots consumed = %d, want 1: an on-time send takes no second slot", got)
			}
			if got := e.metric("pacer_late_slots_total", smsLabel); got != 0 {
				t.Errorf("pacer_late_slots_total = %v, want 0", got)
			}
			count, sum := e.histogram("pacer_late_seconds", smsLabel)
			if count != 1 || math.Abs(sum-tc.wantSum) > 1e-9 {
				t.Errorf("pacer_late_seconds = %d observations summing to %v, want 1 summing to %v", count, sum, tc.wantSum)
			}
		})
	}
}

// Acceptance #2.
func TestWait_ALateWorkerGivesUpItsSlotAndTakesAFreshOne(t *testing.T) {
	e := lateEnv(t, func(n int) time.Duration {
		if n == 1 {
			return 80 * time.Millisecond
		}
		return 0
	})
	before, _, _ := e.state(sms)

	_, snooze, err := e.p.Wait(t.Context(), sms)

	if err != nil || snooze != 0 {
		t.Fatalf("Wait = %s, %v; want 0, nil: the second slot was on time", snooze, err)
	}
	if got := e.slotsTaken(sms, before); got != 2 {
		t.Errorf("slots consumed in channel_throttle = %d, want 2", got)
	}
	if got := len(e.sleeps.durations()); got != 2 {
		t.Errorf("slept %d times, want 2: once for each slot", got)
	}
	if got := e.metric("pacer_late_slots_total", smsLabel); got != 1 {
		t.Errorf("pacer_late_slots_total = %v, want 1", got)
	}
	if got := e.metric("pacer_slots_total", smsLabel); got != 2 {
		t.Errorf("pacer_slots_total = %v, want 2", got)
	}
	if got := e.metric("pacer_wait_seconds", smsLabel); got != 2 {
		t.Errorf("pacer_wait_seconds observations = %v, want 2: each sleep is observed", got)
	}
	count, sum := e.histogram("pacer_late_seconds", smsLabel)
	if count != 2 || math.Abs(sum-0.080) > 1e-9 {
		t.Errorf("pacer_late_seconds = %d observations summing to %v, want 2 summing to 0.08: the late slot is observed too", count, sum)
	}
}

func TestWait_JustOverTheToleranceIsLate(t *testing.T) {
	e := lateEnv(t, func(n int) time.Duration {
		if n == 1 {
			return lateTolerance + time.Microsecond
		}
		return 0
	})

	_, snooze, err := e.p.Wait(t.Context(), sms)

	if err != nil || snooze != 0 {
		t.Fatalf("Wait = %s, %v; want 0, nil", snooze, err)
	}
	if got := e.metric("pacer_late_slots_total", smsLabel); got != 1 {
		t.Errorf("pacer_late_slots_total = %v, want 1 for a send 1µs past the tolerance", got)
	}
}

func TestWait_ASlotThatNeededNoSleepIsJudgedToo(t *testing.T) {
	e := newEnv(t)
	e.p.FabricateNowAfterSleep(func(n int, slot time.Time) time.Time {
		if n == 1 {
			return slot.Add(80 * time.Millisecond)
		}
		return slot
	})

	_, snooze, err := e.p.Wait(t.Context(), sms)

	if err != nil || snooze != 0 {
		t.Fatalf("Wait = %s, %v; want 0, nil", snooze, err)
	}
	if got := e.metric("pacer_late_slots_total", smsLabel); got != 1 {
		t.Errorf("pacer_late_slots_total = %v, want 1: a worker is late behind a slot that was due at once, too", got)
	}
	if got := e.metric("pacer_slots_total", smsLabel); got != 2 {
		t.Errorf("pacer_slots_total = %v, want 2", got)
	}
}

// Acceptance #3.
func TestWait_AWorkerThatIsAlwaysLateSnoozesAfterFourSlots(t *testing.T) {
	tests := []struct {
		name string
		rand float64
		want time.Duration
	}{
		{name: "lowest jitter", rand: 0, want: 10 * time.Millisecond},
		{name: "middle jitter", rand: 0.5, want: 30 * time.Millisecond},
		{name: "highest jitter stays under 50ms", rand: math.Nextafter(1, 0), want: 50*time.Millisecond - time.Nanosecond},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := lateEnv(t, always(80*time.Millisecond), func(o *pacer.Options) { o.Rand = func() float64 { return tc.rand } })
			before, _, _ := e.state(sms)

			_, snooze, err := e.p.Wait(t.Context(), sms)

			if err != nil {
				t.Fatal(err)
			}
			// 40ms of jitter over a 10ms floor; allow a nanosecond of float rounding.
			if snooze < 10*time.Millisecond || snooze >= 50*time.Millisecond || (snooze-tc.want).Abs() > time.Microsecond {
				t.Errorf("snooze = %s, want %s, within [10ms, 50ms)", snooze, tc.want)
			}
			if got := e.slotsTaken(sms, before); got != 4 {
				t.Errorf("slots consumed = %d, want 4: the first and three more", got)
			}
			if got := len(e.sleeps.durations()); got != 4 {
				t.Errorf("slept %d times, want 4", got)
			}
			if got := e.metric("pacer_late_slots_total", smsLabel); got != 4 {
				t.Errorf("pacer_late_slots_total = %v, want 4", got)
			}
			if got := e.metric("pacer_slots_total", smsLabel); got != 4 {
				t.Errorf("pacer_slots_total = %v, want 4", got)
			}
			if count, _ := e.histogram("pacer_late_seconds", smsLabel); count != 4 {
				t.Errorf("pacer_late_seconds observations = %d, want 4", count)
			}
		})
	}
}

func TestWait_LatenessIsCountedPerChannel(t *testing.T) {
	// The fabricated reads count across both channels, so the second Wait
	// (n = 5 to 8) is late too.
	e := lateEnv(t, always(80*time.Millisecond))
	emailLabel := map[string]string{"channel": "email"}

	if _, _, err := e.p.Wait(t.Context(), sms); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.p.Wait(t.Context(), email); err != nil {
		t.Fatal(err)
	}

	for ch, labels := range map[domain.Channel]map[string]string{sms: smsLabel, email: emailLabel} {
		if got := e.metric("pacer_late_slots_total", labels); got != 4 {
			t.Errorf("%s pacer_late_slots_total = %v, want 4", ch, got)
		}
		if count, _ := e.histogram("pacer_late_seconds", labels); count != 4 {
			t.Errorf("%s pacer_late_seconds observations = %d, want 4", ch, count)
		}
	}
}

// Acceptance #4.
func TestWait_APausedChannelWinsOverLateness(t *testing.T) {
	// The slot is 200ms ahead, not an hour: the pause starts at the real
	// clock, so the fabricated clock must stay close to it for the pause to
	// still be in force at the fabricated "now".
	e := newEnv(t)
	e.aheadBy(sms, 200*time.Millisecond)
	e.p.FabricateNowAfterSleep(func(_ int, slot time.Time) time.Time { return slot.Add(80 * time.Millisecond) })
	e.sleeps.hook = func(ctx context.Context, _ time.Duration) error {
		return e.p.Pause(ctx, sms, 5*time.Second)
	}

	_, snooze, err := e.p.Wait(t.Context(), sms)

	if err != nil {
		t.Fatal(err)
	}
	if snooze < 4*time.Second || snooze > 5*time.Second+100*time.Millisecond {
		t.Errorf("snooze = %s, want about the 5s pause", snooze)
	}
	if got := len(e.sleeps.durations()); got != 1 {
		t.Errorf("slept %d times, want 1: a paused channel is not retried inside Wait", got)
	}
	if got := e.metric("pacer_slots_total", smsLabel); got != 1 {
		t.Errorf("pacer_slots_total = %v, want 1", got)
	}
	if got := e.metric("pacer_late_slots_total", smsLabel); got != 0 {
		t.Errorf("pacer_late_slots_total = %v, want 0: lateness is not evaluated for a paused channel", got)
	}
	if count, _ := e.histogram("pacer_late_seconds", smsLabel); count != 0 {
		t.Errorf("pacer_late_seconds observations = %d, want 0", count)
	}
	if got := e.metric("pacer_snoozes_total", map[string]string{"channel": "sms", "reason": "paused"}); got != 1 {
		t.Errorf("pacer_snoozes_total{paused} = %v, want 1", got)
	}
}

func TestWait_ACancelledContextWhileTakingAFreshSlotReturnsItsError(t *testing.T) {
	e := lateEnv(t, always(80*time.Millisecond))
	ctx, cancel := context.WithCancel(t.Context())
	e.sleeps.hook = func(ctx context.Context, _ time.Duration) error {
		if len(e.sleeps.durations()) == 2 {
			cancel()
		}
		return ctx.Err()
	}

	_, snooze, err := e.p.Wait(ctx, sms)

	if !errors.Is(err, context.Canceled) || snooze != 0 {
		t.Errorf("Wait = %s, %v; want 0 and context.Canceled", snooze, err)
	}
}

// Acceptance #5.
func TestNew_LateTolerance(t *testing.T) {
	e := newEnv(t)

	tests := []struct {
		name    string
		set     time.Duration
		want    time.Duration
		wantErr bool
	}{
		// Zero is the unset value of the struct, so it means the default, as
		// for Headroom and Horizon.
		{name: "unset means the default of 30ms", set: 0, want: 30 * time.Millisecond},
		{name: "one nanosecond", set: time.Nanosecond, want: time.Nanosecond},
		{name: "a chosen tolerance", set: 50 * time.Millisecond, want: 50 * time.Millisecond},
		{name: "just under one second", set: 999 * time.Millisecond, want: 999 * time.Millisecond},
		{name: "negative", set: -time.Millisecond, wantErr: true},
		{name: "exactly one second", set: time.Second, wantErr: true},
		{name: "above one second", set: 2 * time.Second, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, err := pacer.New(pacer.Options{Pool: e.pool, LateTolerance: tc.set, Registerer: prometheus.NewRegistry()})

			if tc.wantErr {
				if err == nil || !contains(err.Error(), "late tolerance") {
					t.Fatalf("New = %v, want an error mentioning the late tolerance", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if got := p.LateTolerance(); got != tc.want {
				t.Errorf("LateTolerance = %s, want %s", got, tc.want)
			}
		})
	}
}

// The tolerance in Options is what Wait applies, not the default.
func TestWait_UsesTheConfiguredTolerance(t *testing.T) {
	e := lateEnv(t, always(80*time.Millisecond), func(o *pacer.Options) { o.LateTolerance = 100 * time.Millisecond })

	_, snooze, err := e.p.Wait(t.Context(), sms)

	if err != nil || snooze != 0 {
		t.Fatalf("Wait = %s, %v; want 0, nil: 80ms is within a tolerance of 100ms", snooze, err)
	}
	if got := e.metric("pacer_late_slots_total", smsLabel); got != 0 {
		t.Errorf("pacer_late_slots_total = %v, want 0", got)
	}
}
