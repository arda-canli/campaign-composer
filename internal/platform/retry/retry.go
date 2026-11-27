// Package retry provides a backoff policy and a small retry loop whose sleep
// and randomness can be injected, so retry behaviour is testable without
// waiting.
package retry

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"time"
)

// Jitter selects how randomness is applied to a computed delay. Spreading
// retries out stops many clients that failed together from retrying together.
type Jitter int

const (
	// NoJitter uses the exponential delay unchanged.
	NoJitter Jitter = iota
	// FullJitter picks uniformly from [0, delay).
	FullJitter
	// EqualJitter picks uniformly from [delay/2, delay): it keeps a minimum
	// wait while still spreading retries.
	EqualJitter
)

// Policy describes exponential backoff: Base * Multiplier^(attempt-1), capped
// at Max, then jittered.
type Policy struct {
	// Base is the delay before the second attempt.
	Base time.Duration
	// Max caps the delay before jitter. Zero or negative means no cap.
	Max time.Duration
	// Multiplier is the growth factor per attempt. Values below 1 (or NaN)
	// act as 1, because a shrinking backoff is never what a caller wants.
	Multiplier float64
	// Jitter selects the randomisation strategy.
	Jitter Jitter
	// Rand returns a value in [0, 1) and must be safe for concurrent use.
	// Nil falls back to math/rand/v2's goroutine-safe generator.
	Rand func() float64
}

// Delay returns how long to wait after the given failed attempt (1-based;
// lower values are treated as 1). The result is never negative and never
// overflows time.Duration.
func (p Policy) Delay(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	d := p.exponential(attempt)
	if d <= 0 {
		return 0
	}

	switch p.Jitter {
	case FullJitter:
		return time.Duration(float64(d) * p.random())
	case EqualJitter:
		half := float64(d) / 2
		return time.Duration(half + half*p.random())
	default:
		return d
	}
}

// exponential computes Base * Multiplier^(attempt-1) in floating point.
// Integer math would wrap silently for large attempts; math.Pow saturates at
// +Inf, which the ceiling comparison below turns into a clean cap.
func (p Policy) exponential(attempt int) time.Duration {
	if p.Base <= 0 {
		return 0
	}
	mult := p.Multiplier
	if mult < 1 || math.IsNaN(mult) {
		mult = 1
	}

	ceiling, capped := float64(math.MaxInt64), time.Duration(math.MaxInt64)
	if p.Max > 0 {
		ceiling, capped = float64(p.Max), p.Max
	}

	v := float64(p.Base) * math.Pow(mult, float64(attempt-1))
	if v >= ceiling || math.IsInf(v, 0) {
		return capped
	}
	return time.Duration(v)
}

// random returns a sample in [0, 1), clamping misbehaving custom generators so
// jitter can never push a delay out of its bounds.
func (p Policy) random() float64 {
	r := rand.Float64() //nolint:gosec // jitter only spreads load; it needs no cryptographic randomness
	if p.Rand != nil {
		r = p.Rand()
	}
	if !(r >= 0) { // also catches NaN
		return 0
	}
	if r >= 1 {
		return math.Nextafter(1, 0)
	}
	return r
}

// SleepFunc waits for d or until ctx is done, returning ctx.Err() in the
// latter case. Tests inject a fake instead of really waiting.
type SleepFunc func(ctx context.Context, d time.Duration) error

// Sleep is the timer-based SleepFunc. It returns ctx.Err() if ctx is already
// done or becomes done before d elapses.
func Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

type permanentError struct{ err error }

func (e *permanentError) Error() string { return e.err.Error() }
func (e *permanentError) Unwrap() error { return e.err }

type afterError struct {
	err   error
	delay time.Duration
}

func (e *afterError) Error() string { return e.err.Error() }
func (e *afterError) Unwrap() error { return e.err }

// Permanent marks err as not worth retrying: Do returns it immediately.
// errors.Is and errors.As still see err. Permanent(nil) is nil.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return &permanentError{err: err}
}

// After marks err as retryable after exactly d, overriding the policy delay.
// It carries server instructions such as Retry-After, which are authoritative
// even when longer than the policy's cap. errors.Is and errors.As still see
// err. After(nil, d) is nil.
func After(err error, d time.Duration) error {
	if err == nil {
		return nil
	}
	return &afterError{err: err, delay: d}
}

// Do calls fn until it returns nil, returns a Permanent error, maxAttempts
// calls have been made (at least one is always made), or ctx is done. fn
// receives the 1-based attempt number. Between attempts Do waits for the
// After delay if fn supplied one, otherwise for p.Delay. It returns the last
// error with any Permanent/After marker removed, or ctx.Err() if cancelled
// before or while waiting. A nil sleep uses Sleep.
func Do(ctx context.Context, p Policy, maxAttempts int, sleep SleepFunc, fn func(ctx context.Context, attempt int) error) error {
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	if sleep == nil {
		sleep = Sleep
	}

	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := fn(ctx, attempt)
		if err == nil {
			return nil
		}

		var perm *permanentError
		if errors.As(err, &perm) || attempt >= maxAttempts {
			return unmark(err)
		}

		d := p.Delay(attempt)
		var after *afterError
		if errors.As(err, &after) {
			d = max(after.delay, 0)
		}
		if serr := sleep(ctx, d); serr != nil {
			return serr
		}
	}
}

// unmark strips Permanent/After markers from the top of the chain so callers
// see their own error value rather than our bookkeeping type.
func unmark(err error) error {
	for {
		switch e := err.(type) { //nolint:errorlint // only the outermost markers are stripped, deliberately without errors.As
		case *permanentError:
			err = e.err
		case *afterError:
			err = e.err
		default:
			return err
		}
	}
}
