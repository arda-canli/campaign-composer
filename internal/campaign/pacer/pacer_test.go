package pacer_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/pacer"
)

// maxInWindow is the most slots that start inside any half-open window
// [s, s+w) opened at one of the (sorted) slots.
func maxInWindow(slots []time.Time, w time.Duration) int {
	most, lo := 0, 0
	for hi := range slots {
		for slots[hi].Sub(slots[lo]) >= w {
			lo++
		}
		most = max(most, hi-lo+1)
	}
	return most
}

func sortTimes(ts []time.Time) { slices.SortFunc(ts, func(a, b time.Time) int { return a.Compare(b) }) }

// Acceptance #1.
func TestAcquire_AFreshChannelGrantsTheFirstSlotNow(t *testing.T) {
	e := newEnv(t)

	a := e.acquire(sms)

	if !a.Slot.Equal(a.DBNow) {
		t.Errorf("first slot = %s, db_now = %s; want the first slot to be db_now itself", a.Slot, a.DBNow)
	}
}

func TestAcquire_SlotsAreExactlyOneIntervalApart(t *testing.T) {
	// The channel is already booked an hour ahead, so no real time that passes
	// during the test can overtake next_slot and widen a gap.
	e := newEnv(t, withHorizon(2*time.Hour))
	e.aheadBy(sms, time.Hour)
	next, _, _ := e.state(sms)

	slots := make([]time.Time, 50)
	for i := range slots {
		slots[i] = e.acquire(sms).Slot
	}

	if !slots[0].Equal(next) {
		t.Errorf("first slot = %s, want the booked next_slot %s", slots[0], next)
	}
	if got := e.p.Interval(sms); got != interval90 {
		t.Fatalf("Interval = %s, want %s", got, interval90)
	}
	for i := 1; i < len(slots); i++ {
		if gap := slots[i].Sub(slots[i-1]); gap != interval90 {
			t.Errorf("gap %d = %s, want exactly %s", i, gap, interval90)
		}
	}
}

// Acceptance #2.
func TestAcquire_SlotsAreGlobalUnderConcurrency(t *testing.T) {
	const (
		workers   = 20
		each      = 25
		horizon   = 2 * time.Second
		perSecond = 90 // the target: 100 per second less 10% headroom
	)
	e := newEnv(t, withHorizon(horizon))

	var (
		mu      sync.Mutex
		granted []time.Time
		denied  []pacer.Acquisition
		wg      sync.WaitGroup
	)
	for range workers {
		wg.Go(func() {
			for range each {
				a, err := e.p.Acquire(t.Context(), sms)
				if err != nil {
					t.Errorf("Acquire: %v", err)
					return
				}
				mu.Lock()
				if a.Granted {
					granted = append(granted, a.Slot)
				} else {
					denied = append(denied, a)
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()

	if len(granted) == 0 || len(denied) == 0 {
		t.Fatalf("granted %d, denied %d: the test needs both to prove anything (horizon %s)", len(granted), len(denied), horizon)
	}
	sortTimes(granted)
	for i := 1; i < len(granted); i++ {
		if gap := granted[i].Sub(granted[i-1]); gap < interval90 {
			t.Fatalf("slots %d and %d are %s apart, less than the interval %s (a duplicate would be 0)", i-1, i, gap, interval90)
		}
	}
	if most := maxInWindow(granted, time.Second); most > perSecond {
		t.Errorf("a one-second window holds %d slots, want at most %d", most, perSecond)
	}
	for _, a := range denied {
		// Not granted means the channel was booked a horizon ahead of the
		// moment the request was decided. The state is read again afterwards,
		// so db_now may be a little later than that moment; a second is far
		// more than that takes and still proves the booking was real.
		if a.NextSlot.Add(-horizon).Add(time.Second).Before(a.DBNow) {
			t.Errorf("denied with next_slot %s and db_now %s: not a horizon ahead", a.NextSlot, a.DBNow)
		}
		if d := e.p.HoldBack(a); d <= 0 {
			t.Errorf("snooze of a denied request = %s, want positive", d)
		}
	}
}

// A request whose UPDATE had to wait for another request's is decided on what
// that one left behind. It must also report that state: reading the row as it
// was when the statement began would show a booking from before, and a snooze
// computed from it would be far too short, so the job would come straight
// back, be refused again, and cost two River writes each time.
func TestAcquire_ARequestThatWaitedForAnotherUpdateReportsTheStateItLeft(t *testing.T) {
	e := newEnv(t)
	tx, err := e.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	// Another worker that is in the middle of booking the channel far ahead.
	if _, err := tx.Exec(t.Context(), `UPDATE channel_throttle SET next_slot = clock_timestamp() + interval '10 seconds' WHERE channel = 'sms'`); err != nil {
		t.Fatal(err)
	}
	type result struct {
		a   pacer.Acquisition
		err error
	}
	done := make(chan result, 1)
	go func() {
		a, err := e.p.Acquire(t.Context(), sms)
		done <- result{a, err}
	}()
	e.waitUntilABackendWaitsOnALock()

	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	r := <-done

	if r.err != nil {
		t.Fatal(r.err)
	}
	if r.a.Granted {
		t.Fatalf("granted a slot on a channel booked 10 s ahead: %+v", r.a)
	}
	if wait := r.a.NextSlot.Add(-e.p.Horizon()).Sub(r.a.DBNow); wait < 9*time.Second {
		t.Errorf("the wait implied by the reported state is %s, want about 9.5 s: it shows the booking from before", wait)
	}
	if snooze := e.p.HoldBack(r.a); snooze < 9*time.Second {
		t.Errorf("snooze = %s, want about 9.5 s", snooze)
	}
}

// Acceptance #3.
func TestWait_NotGrantedWhenTheHorizonIsFull(t *testing.T) {
	const horizon = 500 * time.Millisecond
	e := newEnv(t, func(o *pacer.Options) { o.Rand = func() float64 { return 0.5 } })
	e.aheadBy(sms, horizon+2*time.Second)
	next, _, before := e.state(sms)

	_, snooze, err := e.p.Wait(t.Context(), sms)
	_, _, after := e.state(sms)

	if err != nil {
		t.Fatal(err)
	}
	// db_now was read by Wait somewhere between the two reads here, so the
	// wait is bracketed. The jitter adds at most 100 ms to a wait this long.
	waitMax, waitMin := next.Add(-horizon).Sub(before), next.Add(-horizon).Sub(after)
	if snooze < waitMin || snooze > waitMax+100*time.Millisecond {
		t.Errorf("snooze = %s, want within [%s, %s]", snooze, waitMin, waitMax+100*time.Millisecond)
	}
	if got := e.sleeps.durations(); len(got) != 0 {
		t.Errorf("slept %v; a request that was not granted must not sleep", got)
	}
	if got := e.metric("pacer_snoozes_total", map[string]string{"channel": "sms", "reason": "horizon"}); got != 1 {
		t.Errorf("pacer_snoozes_total{horizon} = %v, want 1", got)
	}
	if got := e.metric("pacer_slots_total", map[string]string{"channel": "sms"}); got != 0 {
		t.Errorf("pacer_slots_total = %v, want 0: nothing was reserved", got)
	}
	// The refusal reserved nothing, so the channel is as booked as before.
	if nextAfter, _, _ := e.state(sms); !nextAfter.Equal(next) {
		t.Errorf("next_slot moved from %s to %s although no slot was granted", next, nextAfter)
	}
}

func TestWait_AChannelBookedJustUnderTheHorizonStillGrants(t *testing.T) {
	e := newEnv(t)
	e.aheadBy(sms, 300*time.Millisecond)

	_, snooze, err := e.p.Wait(t.Context(), sms)

	if err != nil || snooze != 0 {
		t.Fatalf("Wait = %s, %v; want 0, nil", snooze, err)
	}
	got := e.sleeps.durations()
	if len(got) != 1 || got[0] <= 0 || got[0] > 300*time.Millisecond {
		t.Errorf("slept %v, want one sleep of at most 300ms until the booked slot", got)
	}
}

func TestHoldBack_IsTheWaitPlusBoundedJitter(t *testing.T) {
	t0 := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	const horizon = 500 * time.Millisecond
	tests := []struct {
		name         string
		nextSlotIn   time.Duration
		pausedUntil  time.Duration // from t0; 0 = never paused
		draw         float64
		want         time.Duration
		wantAtLeast  time.Duration // set instead of want for an open range
		wantBelow    time.Duration
		wantReasonOf string
	}{
		{name: "no jitter draw adds nothing", nextSlotIn: 700 * time.Millisecond, draw: 0, want: 200 * time.Millisecond},
		{name: "jitter is up to 20% of a short wait", nextSlotIn: 700 * time.Millisecond, draw: 0.5, want: 220 * time.Millisecond},
		{name: "the largest draw stays under the bound", nextSlotIn: 700 * time.Millisecond, draw: 0.999999, wantAtLeast: 239 * time.Millisecond, wantBelow: 240*time.Millisecond + 1},
		{name: "a tiny wait still gets the 10 ms floor of the bound", nextSlotIn: 510 * time.Millisecond, draw: 0.5, want: 15 * time.Millisecond},
		{name: "jitter is capped at 100 ms", nextSlotIn: 5 * time.Second, draw: 0.5, want: 4*time.Second + 500*time.Millisecond + 50*time.Millisecond},
		{name: "a pause longer than the horizon wins", nextSlotIn: 700 * time.Millisecond, pausedUntil: 3 * time.Second, draw: 0.5, want: 3*time.Second + 50*time.Millisecond},
		{name: "a booking longer than the pause wins", nextSlotIn: 5 * time.Second, pausedUntil: time.Second, draw: 0.5, want: 4*time.Second + 500*time.Millisecond + 50*time.Millisecond},
		{name: "a wait of zero is never a snooze of zero", nextSlotIn: horizon, draw: 0, wantAtLeast: time.Millisecond, wantBelow: 2 * time.Millisecond},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, func(o *pacer.Options) { o.Rand = func() float64 { return tc.draw } })
			a := pacer.Acquisition{DBNow: t0, NextSlot: t0.Add(tc.nextSlotIn), PausedUntil: t0}
			if tc.pausedUntil != 0 {
				a.PausedUntil = t0.Add(tc.pausedUntil)
			}

			got := e.p.HoldBack(a)

			if tc.wantBelow != 0 {
				if got < tc.wantAtLeast || got >= tc.wantBelow {
					t.Errorf("HoldBack = %s, want within [%s, %s)", got, tc.wantAtLeast, tc.wantBelow)
				}
				return
			}
			if got != tc.want {
				t.Errorf("HoldBack = %s, want %s", got, tc.want)
			}
		})
	}
}

// Acceptance #4.
func TestPause_HoldsTheChannelAndALaterShorterPauseDoesNotShortenIt(t *testing.T) {
	e := newEnv(t)
	if err := e.p.Pause(t.Context(), sms, time.Second); err != nil {
		t.Fatal(err)
	}
	until := e.pausedUntil(sms)

	_, snooze, err := e.p.Wait(t.Context(), sms)
	remaining := until.Sub(e.dbNow())

	if err != nil {
		t.Fatal(err)
	}
	if snooze <= 0 || snooze < remaining {
		t.Errorf("snooze = %s, want at least the remaining pause %s", snooze, remaining)
	}
	if snooze > time.Second+100*time.Millisecond {
		t.Errorf("snooze = %s, want at most the pause plus its jitter (1.1s)", snooze)
	}
	if got := e.sleeps.durations(); len(got) != 0 {
		t.Errorf("slept %v while the channel was paused", got)
	}
	if got := e.metric("pacer_snoozes_total", map[string]string{"channel": "sms", "reason": "paused"}); got != 1 {
		t.Errorf("pacer_snoozes_total{paused} = %v, want 1", got)
	}

	if err := e.p.Pause(t.Context(), sms, 200*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if got := e.pausedUntil(sms); !got.Equal(until) {
		t.Errorf("paused_until = %s after a shorter pause, want it unchanged at %s", got, until)
	}
	if err := e.p.Pause(t.Context(), sms, 3*time.Second); err != nil {
		t.Fatal(err)
	}
	if got := e.pausedUntil(sms); !got.After(until) {
		t.Errorf("paused_until = %s after a longer pause, want later than %s", got, until)
	}
}

func TestPause_SlotsAfterItStartAtItsEndAndAreSpacedNotBursty(t *testing.T) {
	// A pause shorter than the horizon still lets slots be reserved: they are
	// placed after it. The long horizon keeps the test from racing the clock.
	e := newEnv(t, withHorizon(30*time.Second))
	if err := e.p.Pause(t.Context(), sms, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	until := e.pausedUntil(sms)

	var slots []time.Time
	for range 5 {
		slots = append(slots, e.acquire(sms).Slot)
	}

	if !slots[0].Equal(until) {
		t.Errorf("first slot after the pause = %s, want paused_until %s", slots[0], until)
	}
	for i := 1; i < len(slots); i++ {
		if gap := slots[i].Sub(slots[i-1]); gap != interval90 {
			t.Errorf("gap %d = %s, want exactly %s: a pause must not release a burst", i, gap, interval90)
		}
	}
}

func TestPause_ARejectedDurationAndAnUnknownChannel(t *testing.T) {
	e := newEnv(t)

	for _, d := range []time.Duration{0, -time.Second} {
		if err := e.p.Pause(t.Context(), sms, d); err != nil {
			t.Errorf("Pause(%s) = %v, want a no-op", d, err)
		}
	}
	if got := e.pausedUntil(sms); !got.Equal(time.Unix(0, 0)) {
		t.Errorf("paused_until = %s after no-op pauses, want it untouched", got)
	}
	if err := e.p.Pause(t.Context(), domain.Channel("push"), time.Second); err == nil {
		t.Error("Pause on an unknown channel succeeded")
	}
}

// Acceptance #5.
func TestWait_AChannelPausedWhileTheWorkerSleepsIsNotSentTo(t *testing.T) {
	e := newEnv(t)
	e.aheadBy(sms, 200*time.Millisecond)
	// What the 429 of another worker does while this one waits for its slot.
	e.sleeps.hook = func(ctx context.Context, _ time.Duration) error {
		return e.p.Pause(ctx, sms, 5*time.Second)
	}

	_, snooze, err := e.p.Wait(t.Context(), sms)
	remaining := e.pausedUntil(sms).Sub(e.dbNow())

	if err != nil {
		t.Fatal(err)
	}
	if got := e.sleeps.durations(); len(got) != 1 {
		t.Fatalf("slept %v, want exactly one sleep: the slot was granted", got)
	}
	if snooze <= 0 || snooze < remaining || snooze > 5*time.Second+100*time.Millisecond {
		t.Errorf("snooze = %s, want within [%s, 5.1s]: the caller must not send", snooze, remaining)
	}
	if got := e.metric("pacer_snoozes_total", map[string]string{"channel": "sms", "reason": "paused"}); got != 1 {
		t.Errorf("pacer_snoozes_total{paused} = %v, want 1 for the re-read", got)
	}
}

func TestWait_AGrantedSlotInAnUnpausedChannelSendsAfterItsSleep(t *testing.T) {
	e := newEnv(t)
	e.aheadBy(sms, 200*time.Millisecond)

	_, snooze, err := e.p.Wait(t.Context(), sms)

	if err != nil || snooze != 0 {
		t.Fatalf("Wait = %s, %v; want 0, nil", snooze, err)
	}
	got := e.sleeps.durations()
	if len(got) != 1 || got[0] <= 0 || got[0] > 200*time.Millisecond {
		t.Errorf("slept %v, want one sleep of at most 200ms", got)
	}
	if n := e.metric("pacer_slots_total", map[string]string{"channel": "sms"}); n != 1 {
		t.Errorf("pacer_slots_total = %v, want 1", n)
	}
	if n := e.metric("pacer_wait_seconds", map[string]string{"channel": "sms"}); n != 1 {
		t.Errorf("pacer_wait_seconds observations = %v, want 1", n)
	}
}

func TestWait_ASlotThatIsAlreadyDueDoesNotSleep(t *testing.T) {
	e := newEnv(t)

	_, snooze, err := e.p.Wait(t.Context(), sms)

	if err != nil || snooze != 0 {
		t.Fatalf("Wait = %s, %v; want 0, nil", snooze, err)
	}
	if got := e.sleeps.durations(); len(got) != 0 {
		t.Errorf("slept %v for a slot that was due at once", got)
	}
}

// Acceptance #6.
func TestChannels_PausingOneDoesNotHoldTheOther(t *testing.T) {
	e := newEnv(t)
	if err := e.p.Pause(t.Context(), sms, 5*time.Second); err != nil {
		t.Fatal(err)
	}

	_, emailSnooze, emailErr := e.p.Wait(t.Context(), email)
	_, smsSnooze, smsErr := e.p.Wait(t.Context(), sms)

	if emailErr != nil || emailSnooze != 0 {
		t.Errorf("email Wait = %s, %v; want 0, nil while sms is paused", emailSnooze, emailErr)
	}
	if smsErr != nil || smsSnooze <= 0 {
		t.Errorf("sms Wait = %s, %v; want a snooze", smsSnooze, smsErr)
	}
}

func TestChannels_SlotsAreBookedPerChannel(t *testing.T) {
	e := newEnv(t, withHorizon(time.Minute))
	e.aheadBy(sms, 30*time.Second)

	a := e.acquire(email)

	if !a.Slot.Equal(a.DBNow) {
		t.Errorf("email slot = %s, want db_now %s: sms bookings must not delay email", a.Slot, a.DBNow)
	}
}

// Acceptance #7.
func TestWait_ACancelledContextDuringTheSleepReturnsItsError(t *testing.T) {
	e := newEnv(t)
	e.aheadBy(sms, 200*time.Millisecond)
	ctx, cancel := context.WithCancel(t.Context())
	e.sleeps.hook = func(ctx context.Context, _ time.Duration) error {
		cancel()
		return ctx.Err()
	}

	_, snooze, err := e.p.Wait(ctx, sms)

	if !errors.Is(err, context.Canceled) || snooze != 0 {
		t.Errorf("Wait = %s, %v; want 0 and context.Canceled", snooze, err)
	}
}

func TestWait_ACancelledContextFailsTheDatabaseCallWithItsError(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, snooze, err := e.p.Wait(ctx, sms)

	if !errors.Is(err, context.Canceled) || snooze != 0 {
		t.Errorf("Wait = %s, %v; want 0 and context.Canceled", snooze, err)
	}
}

func TestDefaultSleep(t *testing.T) {
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()

	if err := pacer.DefaultSleep(cancelled, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("sleep on a cancelled context = %v, want context.Canceled, at once", err)
	}
	if err := pacer.DefaultSleep(t.Context(), 0); err != nil {
		t.Errorf("sleep of zero = %v, want nil", err)
	}
	if err := pacer.DefaultSleep(t.Context(), -time.Second); err != nil {
		t.Errorf("sleep of a negative duration = %v, want nil", err)
	}
}

func TestWait_AnUnknownChannelIsAnError(t *testing.T) {
	e := newEnv(t)

	if _, _, err := e.p.Wait(t.Context(), domain.Channel("push")); err == nil {
		t.Error("Wait on an unknown channel succeeded")
	}
}

func TestWait_ADatabaseFailureIsAnError(t *testing.T) {
	e := newEnv(t)
	e.pool.Close()

	_, snooze, err := e.p.Wait(t.Context(), sms)

	if err == nil || snooze != 0 {
		t.Errorf("Wait = %s, %v; want an error, so the caller does not send without a slot", snooze, err)
	}
}

func TestWait_AMissingThrottleRowIsAnError(t *testing.T) {
	e := newEnv(t)
	if _, err := e.pool.Exec(t.Context(), `DELETE FROM channel_throttle WHERE channel = 'sms'`); err != nil {
		t.Fatal(err)
	}

	if _, _, err := e.p.Wait(t.Context(), sms); err == nil {
		t.Error("Wait without a throttle row succeeded")
	}
	if err := e.p.Pause(t.Context(), sms, time.Second); err == nil {
		t.Error("Pause without a throttle row succeeded")
	}
}

// Acceptance #10.
func TestNew_DefaultsAndBounds(t *testing.T) {
	e := newEnv(t)

	tests := []struct {
		name          string
		tweak         func(*pacer.Options)
		wantSMSStep   time.Duration
		wantEmailStep time.Duration
		wantHorizon   time.Duration
		wantErrWords  string
	}{
		{name: "defaults: cap 100, headroom 10%, horizon 500ms", tweak: func(*pacer.Options) {}, wantSMSStep: 11112 * time.Microsecond, wantEmailStep: 11112 * time.Microsecond, wantHorizon: 500 * time.Millisecond},
		{name: "the earlier default of 5% can still be chosen", tweak: func(o *pacer.Options) { o.Headroom = 0.05 },
			wantSMSStep: 10527 * time.Microsecond, wantEmailStep: 10527 * time.Microsecond, wantHorizon: 500 * time.Millisecond},
		{name: "a rate per channel", tweak: func(o *pacer.Options) { o.RatePerSec = map[domain.Channel]int{email: 50} },
			wantSMSStep: 11112 * time.Microsecond, wantEmailStep: 22223 * time.Microsecond, wantHorizon: 500 * time.Millisecond},
		{name: "headroom and horizon", tweak: func(o *pacer.Options) { o.Headroom = 0.2; o.Horizon = time.Second },
			wantSMSStep: 12500 * time.Microsecond, wantEmailStep: 12500 * time.Microsecond, wantHorizon: time.Second},
		{name: "the highest rate", tweak: func(o *pacer.Options) { o.RatePerSec = map[domain.Channel]int{sms: 10000} },
			wantSMSStep: 112 * time.Microsecond, wantEmailStep: 11112 * time.Microsecond, wantHorizon: 500 * time.Millisecond},
		{name: "the lowest rate", tweak: func(o *pacer.Options) { o.RatePerSec = map[domain.Channel]int{sms: 1} },
			wantSMSStep: 1111112 * time.Microsecond, wantEmailStep: 11112 * time.Microsecond, wantHorizon: 500 * time.Millisecond},
		{name: "rate zero", tweak: func(o *pacer.Options) { o.RatePerSec = map[domain.Channel]int{sms: 0} }, wantErrWords: "rate"},
		{name: "rate negative", tweak: func(o *pacer.Options) { o.RatePerSec = map[domain.Channel]int{sms: -5} }, wantErrWords: "rate"},
		{name: "rate above the maximum", tweak: func(o *pacer.Options) { o.RatePerSec = map[domain.Channel]int{email: 10001} }, wantErrWords: "rate"},
		{name: "a rate for an unknown channel", tweak: func(o *pacer.Options) { o.RatePerSec = map[domain.Channel]int{"push": 10} }, wantErrWords: "push"},
		{name: "headroom negative", tweak: func(o *pacer.Options) { o.Headroom = -0.01 }, wantErrWords: "headroom"},
		{name: "headroom of one half", tweak: func(o *pacer.Options) { o.Headroom = 0.5 }, wantErrWords: "headroom"},
		{name: "headroom NaN", tweak: func(o *pacer.Options) { o.Headroom = nan() }, wantErrWords: "headroom"},
		{name: "horizon negative", tweak: func(o *pacer.Options) { o.Horizon = -time.Millisecond }, wantErrWords: "horizon"},
		{name: "no pool", tweak: func(o *pacer.Options) { o.Pool = nil }, wantErrWords: "pool"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			o := pacer.Options{Pool: e.pool, Registerer: prometheusRegistry()}
			tc.tweak(&o)

			p, err := pacer.New(o)

			if tc.wantErrWords != "" {
				if err == nil || !contains(err.Error(), tc.wantErrWords) {
					t.Fatalf("New = %v, want an error mentioning %q", err, tc.wantErrWords)
				}
				return
			}
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if got := p.Interval(sms); got != tc.wantSMSStep {
				t.Errorf("sms interval = %s, want %s", got, tc.wantSMSStep)
			}
			if got := p.Interval(email); got != tc.wantEmailStep {
				t.Errorf("email interval = %s, want %s", got, tc.wantEmailStep)
			}
			if got := p.Horizon(); got != tc.wantHorizon {
				t.Errorf("horizon = %s, want %s", got, tc.wantHorizon)
			}
		})
	}
}

func TestNew_ReportsEveryProblemAtOnce(t *testing.T) {
	e := newEnv(t)

	_, err := pacer.New(pacer.Options{Pool: e.pool, Headroom: 0.9, Horizon: -1, RatePerSec: map[domain.Channel]int{sms: 0}, Registerer: prometheusRegistry()})

	if err == nil {
		t.Fatal("New succeeded")
	}
	for _, want := range []string{"headroom", "horizon", "rate"} {
		if !contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestNew_RefusesToRegisterItsMetricsTwice(t *testing.T) {
	e := newEnv(t)

	_, err := pacer.New(pacer.Options{Pool: e.pool, Registerer: e.reg})

	if err == nil {
		t.Error("a second pacer on the same registry was accepted")
	}
}

func TestMetrics_AreRegisteredFromTheStart(t *testing.T) {
	e := newEnv(t)

	families, err := e.reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, f := range families {
		seen[f.GetName()] = len(f.GetMetric())
	}
	// A series that exists at zero lets rate() and alerts work before the
	// first event; both channels and both reasons are known in advance.
	for name, want := range map[string]int{
		"pacer_slots_total": 2, "pacer_snoozes_total": 4, "pacer_wait_seconds": 2,
		"pacer_late_slots_total": 2, "pacer_late_seconds": 2,
	} {
		if seen[name] != want {
			t.Errorf("%s has %d series, want %d", name, seen[name], want)
		}
	}
}

func TestPause_IsLoggedForTheOperator(t *testing.T) {
	var buf logBuffer
	e := newEnv(t, func(o *pacer.Options) { o.Log = newLogger(&buf) })

	if err := e.p.Pause(t.Context(), sms, 1500*time.Millisecond); err != nil {
		t.Fatal(err)
	}

	if out := buf.String(); !contains(out, `"channel":"sms"`) || !contains(out, "pause") {
		t.Errorf("log = %q, want a line about the sms pause", out)
	}
}

// Acceptance #7 (T18): only a real pause is "paused". The state read that
// follows a refusal raises both columns to the clock, so a channel that is not
// paused reports PausedUntil == DBNow; that must not be mistaken for a pause
// when the booking has meanwhile come back inside the horizon.
func TestHoldBack_OnlyARealPauseIsCountedAsPaused(t *testing.T) {
	t0 := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name        string
		nextSlotIn  time.Duration
		pausedUntil time.Duration // from t0; 0 = not paused (raised to now)
		want        string
	}{
		{name: "booked beyond the horizon, never paused", nextSlotIn: 700 * time.Millisecond, want: "horizon"},
		{name: "the horizon freed up before the re-read: nothing is paused", nextSlotIn: 0, want: "horizon"},
		{name: "booked exactly at the horizon", nextSlotIn: 500 * time.Millisecond, want: "horizon"},
		{name: "a pause past the horizon", nextSlotIn: 700 * time.Millisecond, pausedUntil: 3 * time.Second, want: "paused"},
		{name: "a booking longer than the pause", nextSlotIn: 5 * time.Second, pausedUntil: time.Second, want: "horizon"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			a := pacer.Acquisition{DBNow: t0, NextSlot: t0.Add(tc.nextSlotIn), PausedUntil: t0}
			if tc.pausedUntil != 0 {
				a.PausedUntil = t0.Add(tc.pausedUntil)
			}
			if got := e.p.HoldBackReason(a); got != tc.want {
				t.Errorf("reason = %q, want %q", got, tc.want)
			}
		})
	}
}
