package retry_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/platform/retry"
)

func fixedRand(v float64) func() float64 { return func() float64 { return v } }

func TestDelayExponentialGrowthAndCap(t *testing.T) {
	p := retry.Policy{Base: 100 * time.Millisecond, Max: 10 * time.Second, Multiplier: 2}

	tests := []struct {
		attempt int
		want    time.Duration
	}{
		{1, 100 * time.Millisecond},
		{2, 200 * time.Millisecond},
		{3, 400 * time.Millisecond},
		{4, 800 * time.Millisecond},
		{7, 6400 * time.Millisecond},
		{8, 10 * time.Second}, // 12.8s capped
		{9, 10 * time.Second},
		{200, 10 * time.Second},
	}
	for _, tc := range tests {
		if got := p.Delay(tc.attempt); got != tc.want {
			t.Errorf("Delay(%d) = %v, want %v", tc.attempt, got, tc.want)
		}
	}
}

func TestDelayAttemptBelowOneIsTreatedAsFirst(t *testing.T) {
	p := retry.Policy{Base: time.Second, Max: time.Minute, Multiplier: 2}
	for _, attempt := range []int{0, -1, -100} {
		if got := p.Delay(attempt); got != time.Second {
			t.Errorf("Delay(%d) = %v, want 1s", attempt, got)
		}
	}
}

func TestDelayNeverOverflowsOrGoesNegative(t *testing.T) {
	policies := map[string]retry.Policy{
		"capped":      {Base: time.Second, Max: time.Hour, Multiplier: 10},
		"uncapped":    {Base: time.Second, Multiplier: 10},
		"huge base":   {Base: math.MaxInt64, Multiplier: 2},
		"huge mult":   {Base: time.Second, Max: time.Hour, Multiplier: 1e300},
		"inf mult":    {Base: time.Second, Max: time.Hour, Multiplier: math.Inf(1)},
		"negative":    {Base: -time.Second, Max: time.Hour, Multiplier: 2},
		"zero":        {},
		"full jitter": {Base: time.Second, Multiplier: 10, Jitter: retry.FullJitter},
		"equal":       {Base: time.Second, Multiplier: 10, Jitter: retry.EqualJitter},
	}
	for name, p := range policies {
		for _, attempt := range []int{1, 2, 50, 200, math.MaxInt32} {
			d := p.Delay(attempt)
			if d < 0 {
				t.Errorf("%s: Delay(%d) = %v, want >= 0", name, attempt, d)
			}
			if p.Max > 0 && d > p.Max {
				t.Errorf("%s: Delay(%d) = %v exceeds Max %v", name, attempt, d, p.Max)
			}
		}
	}

	capped := retry.Policy{Base: time.Second, Max: time.Hour, Multiplier: 10}
	if got := capped.Delay(200); got != time.Hour {
		t.Errorf("capped Delay(200) = %v, want 1h", got)
	}
	uncapped := retry.Policy{Base: time.Second, Multiplier: 10}
	if got := uncapped.Delay(200); got != time.Duration(math.MaxInt64) {
		t.Errorf("uncapped Delay(200) = %v, want max duration", got)
	}
}

func TestDelayMultiplierBelowOneDoesNotShrink(t *testing.T) {
	p := retry.Policy{Base: time.Second, Max: time.Minute, Multiplier: 0.5}
	if got := p.Delay(5); got != time.Second {
		t.Errorf("Delay(5) = %v, want 1s (multiplier below 1 acts as 1)", got)
	}
}

func TestDelayJitterBounds(t *testing.T) {
	base := retry.Policy{Base: time.Second, Max: time.Minute, Multiplier: 2}
	// Attempt 3 gives an exponential delay of 4s.
	const attempt = 3
	const full = 4 * time.Second

	tests := []struct {
		name   string
		jitter retry.Jitter
		rand   float64
		want   time.Duration
	}{
		{"none ignores rand", retry.NoJitter, 0.9, full},
		{"full at 0", retry.FullJitter, 0, 0},
		{"full at half", retry.FullJitter, 0.5, full / 2},
		{"full at quarter", retry.FullJitter, 0.25, full / 4},
		{"equal at 0", retry.EqualJitter, 0, full / 2},
		{"equal at half", retry.EqualJitter, 0.5, full * 3 / 4},
	}
	for _, tc := range tests {
		p := base
		p.Jitter = tc.jitter
		p.Rand = fixedRand(tc.rand)
		if got := p.Delay(attempt); got != tc.want {
			t.Errorf("%s: Delay(%d) = %v, want %v", tc.name, attempt, got, tc.want)
		}
	}
}

func TestDelayJitterStaysWithinBoundsForOutOfRangeRand(t *testing.T) {
	for _, j := range []retry.Jitter{retry.FullJitter, retry.EqualJitter} {
		for _, r := range []float64{-5, 1, 7, math.NaN()} {
			p := retry.Policy{Base: time.Second, Max: time.Minute, Multiplier: 2, Jitter: j, Rand: fixedRand(r)}
			d := p.Delay(3)
			if d < 0 || d > 4*time.Second {
				t.Errorf("jitter=%d rand=%v: Delay = %v, want within [0, 4s]", j, r, d)
			}
		}
	}
}

func TestDelayDefaultRandomnessStaysWithinBounds(t *testing.T) {
	full := retry.Policy{Base: time.Second, Max: time.Minute, Multiplier: 2, Jitter: retry.FullJitter}
	equal := full
	equal.Jitter = retry.EqualJitter
	for range 200 {
		if d := full.Delay(3); d < 0 || d > 4*time.Second {
			t.Fatalf("full jitter Delay = %v, want within [0, 4s]", d)
		}
		if d := equal.Delay(3); d < 2*time.Second || d > 4*time.Second {
			t.Fatalf("equal jitter Delay = %v, want within [2s, 4s]", d)
		}
	}
}

// recorder captures the sleeps requested by Do without really sleeping.
type recorder struct{ delays []time.Duration }

func (r *recorder) sleep(ctx context.Context, d time.Duration) error {
	r.delays = append(r.delays, d)
	return ctx.Err()
}

var errBoom = errors.New("boom")

var testPolicy = retry.Policy{Base: 10 * time.Millisecond, Max: time.Second, Multiplier: 2}

func TestDoStopsOnFirstSuccess(t *testing.T) {
	rec := &recorder{}
	calls := 0
	err := retry.Do(context.Background(), testPolicy, 5, rec.sleep, func(context.Context, int) error {
		calls++
		return nil
	})
	if err != nil {
		t.Fatalf("Do = %v, want nil", err)
	}
	if calls != 1 || len(rec.delays) != 0 {
		t.Errorf("calls = %d, sleeps = %v; want 1 call and no sleeps", calls, rec.delays)
	}
}

func TestDoRetriesUntilSuccessAndPassesAttemptNumbers(t *testing.T) {
	rec := &recorder{}
	var attempts []int
	err := retry.Do(context.Background(), testPolicy, 5, rec.sleep, func(_ context.Context, attempt int) error {
		attempts = append(attempts, attempt)
		if attempt < 3 {
			return errBoom
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Do = %v, want nil", err)
	}
	if diff := cmp.Diff([]int{1, 2, 3}, attempts); diff != "" {
		t.Errorf("attempt numbers (-want +got):\n%s", diff)
	}
	wantDelays := []time.Duration{10 * time.Millisecond, 20 * time.Millisecond}
	if diff := cmp.Diff(wantDelays, rec.delays); diff != "" {
		t.Errorf("sleep delays (-want +got):\n%s", diff)
	}
}

func TestDoStopsAtMaxAttemptsWithoutTrailingSleep(t *testing.T) {
	rec := &recorder{}
	calls := 0
	err := retry.Do(context.Background(), testPolicy, 3, rec.sleep, func(context.Context, int) error {
		calls++
		return errBoom
	})
	if !errors.Is(err, errBoom) {
		t.Fatalf("Do = %v, want errBoom", err)
	}
	if calls != 3 {
		t.Errorf("calls = %d, want 3", calls)
	}
	if len(rec.delays) != 2 {
		t.Errorf("sleeps = %v, want 2 (none after the last attempt)", rec.delays)
	}
}

func TestDoTreatsMaxAttemptsBelowOneAsOneAttempt(t *testing.T) {
	rec := &recorder{}
	calls := 0
	err := retry.Do(context.Background(), testPolicy, 0, rec.sleep, func(context.Context, int) error {
		calls++
		return errBoom
	})
	if !errors.Is(err, errBoom) || calls != 1 {
		t.Errorf("err = %v, calls = %d; want errBoom after exactly one call", err, calls)
	}
}

func TestDoStopsOnPermanentAndUnwraps(t *testing.T) {
	rec := &recorder{}
	calls := 0
	err := retry.Do(context.Background(), testPolicy, 5, rec.sleep, func(context.Context, int) error {
		calls++
		return retry.Permanent(errBoom)
	})
	if err != errBoom { //nolint:errorlint // the point is that the wrapper is stripped, so identity must hold
		t.Fatalf("Do = %#v, want the bare errBoom (Permanent stripped)", err)
	}
	if calls != 1 || len(rec.delays) != 0 {
		t.Errorf("calls = %d, sleeps = %v; want 1 call and no sleeps", calls, rec.delays)
	}
}

func TestPermanentAndAfterKeepErrorsIsAndAs(t *testing.T) {
	var target *customErr
	for name, err := range map[string]error{
		"permanent": retry.Permanent(&customErr{code: 7}),
		"after":     retry.After(&customErr{code: 7}, time.Second),
	} {
		if !errors.As(err, &target) || target.code != 7 {
			t.Errorf("%s: errors.As did not find the wrapped error", name)
		}
		if err.Error() != "custom 7" {
			t.Errorf("%s: Error() = %q, want the wrapped message", name, err.Error())
		}
	}
	if !errors.Is(retry.Permanent(errBoom), errBoom) || !errors.Is(retry.After(errBoom, 0), errBoom) {
		t.Error("errors.Is must see through Permanent and After")
	}
}

func TestPermanentAndAfterOfNilAreNil(t *testing.T) {
	if retry.Permanent(nil) != nil || retry.After(nil, time.Second) != nil {
		t.Error("wrapping nil must stay nil so a success is never turned into a failure")
	}
}

type customErr struct{ code int }

func (e *customErr) Error() string { return fmt.Sprintf("custom %d", e.code) }

func TestDoUsesAfterDelayExactly(t *testing.T) {
	rec := &recorder{}
	err := retry.Do(context.Background(), testPolicy, 3, rec.sleep, func(_ context.Context, attempt int) error {
		if attempt == 1 {
			// Longer than the policy cap on purpose: Retry-After is authoritative.
			return retry.After(errBoom, 7*time.Second)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Do = %v, want nil", err)
	}
	if diff := cmp.Diff([]time.Duration{7 * time.Second}, rec.delays); diff != "" {
		t.Errorf("sleep delays (-want +got):\n%s", diff)
	}
}

func TestDoClampsNegativeAfterToZero(t *testing.T) {
	rec := &recorder{}
	_ = retry.Do(context.Background(), testPolicy, 2, rec.sleep, func(_ context.Context, attempt int) error {
		if attempt == 1 {
			return retry.After(errBoom, -time.Second)
		}
		return nil
	})
	if diff := cmp.Diff([]time.Duration{0}, rec.delays); diff != "" {
		t.Errorf("sleep delays (-want +got):\n%s", diff)
	}
}

func TestDoReturnsLastErrorUnwrappedFromAfter(t *testing.T) {
	err := retry.Do(context.Background(), testPolicy, 1, (&recorder{}).sleep, func(context.Context, int) error {
		return retry.After(errBoom, time.Second)
	})
	if err != errBoom { //nolint:errorlint // identity proves the After wrapper was stripped
		t.Fatalf("Do = %#v, want the bare errBoom", err)
	}
}

func TestDoReturnsContextErrorWhenCancelledDuringSleep(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	calls := 0
	sleep := func(ctx context.Context, _ time.Duration) error {
		cancel() // the caller gives up while we are backing off
		return ctx.Err()
	}
	err := retry.Do(ctx, testPolicy, 5, sleep, func(context.Context, int) error {
		calls++
		return errBoom
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Do = %v, want context.Canceled", err)
	}
	if calls != 1 {
		t.Errorf("calls = %d, want 1", calls)
	}
}

func TestDoDoesNotCallFnWhenContextAlreadyDone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls := 0
	err := retry.Do(ctx, testPolicy, 3, (&recorder{}).sleep, func(context.Context, int) error {
		calls++
		return nil
	})
	if !errors.Is(err, context.Canceled) || calls != 0 {
		t.Errorf("err = %v, calls = %d; want context.Canceled and no calls", err, calls)
	}
}

func TestDoUsesPolicyJitterForSleeps(t *testing.T) {
	p := testPolicy
	p.Jitter = retry.FullJitter
	p.Rand = fixedRand(0.5)
	rec := &recorder{}
	_ = retry.Do(context.Background(), p, 3, rec.sleep, func(context.Context, int) error { return errBoom })
	want := []time.Duration{5 * time.Millisecond, 10 * time.Millisecond}
	if diff := cmp.Diff(want, rec.delays); diff != "" {
		t.Errorf("sleep delays (-want +got):\n%s", diff)
	}
}

func TestSleepReturnsContextErrorWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := retry.Sleep(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("Sleep = %v, want context.Canceled", err)
	}
}

func TestSleepReturnsDeadlineErrorWhenContextExpires(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if err := retry.Sleep(ctx, time.Hour); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Sleep = %v, want context.DeadlineExceeded", err)
	}
}

func TestSleepCompletesAfterDuration(t *testing.T) {
	if err := retry.Sleep(context.Background(), time.Millisecond); err != nil {
		t.Fatalf("Sleep = %v, want nil", err)
	}
	if err := retry.Sleep(context.Background(), 0); err != nil {
		t.Fatalf("Sleep(0) = %v, want nil", err)
	}
}
