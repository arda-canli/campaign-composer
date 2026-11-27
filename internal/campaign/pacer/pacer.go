// Package pacer holds each channel's send rate (S1) and its pause after a 429
// (S2) in Postgres, so that both hold for the whole system however many worker
// processes there are. A per-process token bucket could not: two workers
// would each allow the full rate.
//
// # How it works
//
// The state is one row per channel in channel_throttle: next_slot, the
// earliest moment the next message may go out, and paused_until. Wait takes a
// slot with one UPDATE that moves next_slot forward by one interval (GCRA, the
// generic cell rate algorithm). The slots of a channel are therefore exactly
// one interval apart, however many workers ask at once; the row lock orders
// them. A worker that is handed a slot in the future sleeps until it, and then
// sends.
//
// All times come from the database's clock (clock_timestamp), and a worker
// only ever sleeps a duration it was given: it never compares a timestamp with
// its own clock. A worker host whose clock is wrong therefore changes
// nothing.
//
// # Cap, target and headroom
//
// The cap is the requirement: no sliding second may hold more messages than
// RatePerSec (S1). The target is how the pacer guarantees it: slots are
// 1 s / (cap x (1 - Headroom)) apart, which is 90 per second for a cap of 100
// at the default headroom of 10%.
//
// The slots alone would respect the cap, but the provider sees send times, and
// a send happens at its slot plus a scheduling delay that differs from message
// to message: waiting for the row lock, the second look at the pause, the
// write that marks the message sending, a busy goroutine, a GC pause. With a
// target equal to the cap, one send that is late and another that is on time
// can land inside the same second and make 101. With slots 11.1 ms apart
// instead of 10 ms, the 1st and the 101st send of a window are 1111 ms apart
// by their slots, so two delays must differ by about 111 ms to squeeze them
// into one second. That is the slack the headroom buys, for 10% of the
// throughput and nothing else.
//
// Why 10% and not 5%: measured before the late-slot guard below, with the race
// detector, 100 jobs starting at once. Steady-state sends differ by about 3 ms,
// but the first sends of a burst are 25 to 45 ms late on a quiet machine and
// over 100 ms on a busy one (new database connections, and the burst's own
// queries queueing). With 5% (52 ms of slack) the busiest second held 97 to
// 100 messages on a quiet machine and 99 to 103 under load, so the cap was
// exceeded; with 10% it held 92 to 95 under the same load. Warm the connection
// pool (pgxpool MinConns) and size it for the workers, so a worker that has
// just woken for its slot does not queue for a connection; each such wait
// comes straight out of the headroom.
//
// # The late-slot guard
//
// The slots are exactly one interval apart, so the schedule alone never breaks
// the cap. What breaks it is lateness: the provider sees a send at its slot
// plus the delay that worker had, and a worker that wakes late (a busy pool,
// a starved CPU, a GC pause) fires into the second that later, on-time sends
// are already in. The headroom covers delays that differ by less than its
// slack (111 ms at the default); a pause longer than that is not covered by
// any fixed percentage.
//
// So after the sleep and the second look at the pause, Wait compares the
// database's clock with the slot it slept for. A send more than LateTolerance
// (30 ms) after its slot is not made: the slot is given up, which leaves a gap
// of one interval, and the worker takes a fresh one, at most three times in a
// call. A worker that is late on all four slots gets a short jittered snooze
// of 10 to 50 ms instead, because it is the machine that is busy, not the
// channel.
//
// With the guard, any two sends' delays differ by at most the tolerance, plus
// the time that is still unguarded: the write that marks the message sending
// and the HTTP call, which come after the last look at the clock. Both are
// short on a healthy system, and the headroom still covers them.
//
// What it did, measured end to end through River with the race detector, 600
// messages per channel at a cap of 100, and three more copies of the whole
// test suite using the CPU (load average 15 to 19): the busiest second held 92
// to 97 messages, against 94 to 106 without the guard (2 of 10 runs over the
// cap). What it costs is the slots it gives up: typically 2% to 9% of them, and
// up to 20% on the worst runs, so throughput fell to 64 to 90 per second where
// the target is 90. That is the trade the cap asks for: S1 is a hard limit and
// throughput is not. A larger tolerance gives up fewer slots but spends more
// of the headroom: at a load average of 27, a tolerance of 50 ms reached 106
// in one run and 30 ms peaked at 100.
//
// pacer_late_seconds records the lateness of every slot that is used or given
// up, including the ones within tolerance, and pacer_late_slots_total counts
// the slots given up: how often the guard fires, and how late the workers were
// when it did not.
//
// # What Wait does not do
//
// It does not decide whether a message is sent: the sender calls it after
// every check that can say no (consent, tries, rendering), so a message that
// will not be sent never takes a slot.
package pacer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"math/rand/v2"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
)

// DefaultHeadroom is the share of a cap the pacer leaves unused when it is not
// told otherwise. It is exported so that whatever reports the pacing (the api's
// /v1/app) says the same number the worker uses.
const DefaultHeadroom = 0.10

const (
	defaultRate = 100
	minRate     = 1
	maxRate     = 10000
	// maxHeadroom is exclusive: with half the rate given away the pacer is a
	// misconfiguration, not a safety margin.
	maxHeadroom    = 0.5
	defaultHorizon = 500 * time.Millisecond

	// defaultLateTolerance is about three slot intervals at the default rate.
	// It is well inside the headroom's slack (111 ms), which leaves room for
	// the delay that comes after the check. maxLateTolerance is exclusive: a tolerance of a
	// second would let a late send share its second with every on-time one.
	defaultLateTolerance = 30 * time.Millisecond
	maxLateTolerance     = time.Second
	// maxReacquire is how many fresh slots one Wait takes after the first
	// one, when each is late, before it gives up and snoozes.
	maxReacquire = 3
	// lateSnoozeFloor and lateSnoozeSpread bound the snooze of a worker that
	// was late on every slot: uniform in [10 ms, 50 ms), short because the
	// machine is busy, not the channel.
	lateSnoozeFloor  = 10 * time.Millisecond
	lateSnoozeSpread = 40 * time.Millisecond

	// The jitter that spreads snoozed jobs out is uniform below a bound of
	// 20% of the wait, kept between minJitterBound and maxJitterBound. The
	// floor spreads even a short wait; the cap stops a long pause from
	// adding seconds.
	jitterShare    = 5
	minJitterBound = 10 * time.Millisecond
	maxJitterBound = 100 * time.Millisecond
	// minSnooze keeps a snooze positive: Wait returning zero means "send now".
	minSnooze = time.Millisecond
)

// The reasons a request is held back, the values of the reason label on
// pacer_snoozes_total.
const (
	reasonHorizon = "horizon"
	reasonPaused  = "paused"
)

// acquireSQL reserves the next slot of channel $1, if one falls within the
// horizon ($3 microseconds) of now; $2 is the interval in microseconds. It
// returns the slot, or NULL when there is none, and the clock it decided by.
//
// The clock is read once, in clk, and the interval and horizon arrive as whole
// microseconds so that the arithmetic stays in Postgres's own resolution.
// The UPDATE re-checks its WHERE on the newest row version after waiting for
// a concurrent update, which is what makes concurrent requests queue on the
// row instead of taking the same slot.
//
// A request that queued for the row lock still carries the clock it read
// before waiting, so it sleeps a little longer than the slot needs. That is a
// late send: the late-slot guard in Wait gives the slot up if it is later
// than the tolerance, and the headroom absorbs what is within it (see the
// package doc).
//
// It does not return the row's state: the statement's snapshot predates any
// update it waited for, so that state would be stale exactly when it is
// needed (see stateSQL).
const acquireSQL = `
WITH clk AS (SELECT clock_timestamp() AS t),
cfg AS (SELECT $2::bigint * interval '1 microsecond' AS step,
               $3::bigint * interval '1 microsecond' AS horizon),
upd AS (
  UPDATE channel_throttle c
     SET next_slot = GREATEST(c.next_slot, c.paused_until, clk.t) + cfg.step
    FROM clk, cfg
   WHERE c.channel = $1
     AND GREATEST(c.next_slot, c.paused_until, clk.t) < clk.t + cfg.horizon
  RETURNING c.next_slot - cfg.step AS slot)
SELECT slot, clk.t FROM clk LEFT JOIN upd ON true`

// stateSQL reads channel $1 as of now, as a new statement, which sees every
// update committed so far. Both columns are raised to the clock: they start at
// -infinity, which would not scan into a time.Time, and a moment in the past
// is as good as "now" for the waits computed from them.
const stateSQL = `
WITH clk AS (SELECT clock_timestamp() AS t)
SELECT GREATEST(c.paused_until, clk.t), GREATEST(c.next_slot, clk.t), clk.t
  FROM channel_throttle c, clk
 WHERE c.channel = $1`

// pauseSQL extends the pause of channel $1 to $2 microseconds from now. A
// shorter pause never shortens a longer one.
const pauseSQL = `
UPDATE channel_throttle
   SET paused_until = GREATEST(paused_until, clock_timestamp() + $2::bigint * interval '1 microsecond')
 WHERE channel = $1`

// Options configures New.
type Options struct {
	// Pool is the campaign database.
	Pool *pgxpool.Pool
	// RatePerSec is the hard cap of each channel, in messages per second
	// (S1), from 1 to 10000. A channel that is not listed gets 100.
	RatePerSec map[domain.Channel]int
	// Headroom is the share of the cap the pacer does not use, so the cap
	// holds when sends are late (see the package doc). Zero means the default,
	// 0.10; otherwise it must be in (0, 0.5).
	Headroom float64
	// Horizon is how far ahead a slot may be reserved. A request that would
	// be placed beyond it is held back instead, which bounds how long a
	// worker can sit sleeping. Zero means the default, 500 ms.
	Horizon time.Duration
	// LateTolerance is how long after its slot a send may still go out. A
	// worker that wakes later than this gives its slot up and takes a fresh
	// one (see the package doc). Zero means the default, 30 ms; otherwise it
	// must be in (0, 1 s).
	LateTolerance time.Duration
	// Sleep waits for d or until ctx ends, returning ctx.Err() in that case.
	// Tests inject it; the default uses a timer.
	Sleep func(ctx context.Context, d time.Duration) error
	// Rand is the jitter's source, in [0, 1). The default is math/rand/v2.
	Rand func() float64
	// Log defaults to a logger that discards.
	Log *slog.Logger
	// Registerer receives the pacer's metrics; a private registry when nil.
	Registerer prometheus.Registerer
}

// channels are the channels the pacer serves, and the rows of channel_throttle.
var channels = []domain.Channel{domain.ChannelSMS, domain.ChannelEmail}

// Pacer paces sends per channel. It is safe for concurrent use.
type Pacer struct {
	pool *pgxpool.Pool
	// steps is each channel's slot interval. It is read-only after New.
	steps         map[domain.Channel]time.Duration
	horizon       time.Duration
	lateTolerance time.Duration
	sleep         func(ctx context.Context, d time.Duration) error
	// reread reads the channel once the sleep for slot is over: when its pause
	// ends, and the database's clock. A field so that a test can make the
	// clock say a worker is late without sleeping.
	reread func(ctx context.Context, ch domain.Channel, slot time.Time) (pausedUntil, now time.Time, err error)
	rand   func() float64
	log    *slog.Logger
	m      *metrics
}

// New validates o and returns the pacer.
func New(o Options) (*Pacer, error) {
	headroom := o.Headroom
	if headroom == 0 {
		headroom = DefaultHeadroom
	}
	horizon := o.Horizon
	if horizon == 0 {
		horizon = defaultHorizon
	}
	tolerance := o.LateTolerance
	if tolerance == 0 {
		tolerance = defaultLateTolerance
	}
	if err := validate(o, headroom, horizon, tolerance); err != nil {
		return nil, fmt.Errorf("pacer: invalid options: %w", err)
	}

	p := &Pacer{
		pool:          o.Pool,
		steps:         make(map[domain.Channel]time.Duration, len(channels)),
		horizon:       horizon,
		lateTolerance: tolerance,
		sleep:         o.Sleep,
		rand:          o.Rand,
		log:           o.Log,
	}
	p.reread = p.readAfterSleep
	for _, ch := range channels {
		rate, ok := o.RatePerSec[ch]
		if !ok {
			rate = defaultRate
		}
		p.steps[ch] = slotInterval(rate, headroom)
	}
	if p.sleep == nil {
		p.sleep = sleep
	}
	if p.rand == nil {
		p.rand = rand.Float64
	}
	if p.log == nil {
		p.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	reg := o.Registerer
	if reg == nil {
		reg = prometheus.NewRegistry()
	}
	m, err := newMetrics(reg)
	if err != nil {
		return nil, fmt.Errorf("pacer: %w", err)
	}
	p.m = m
	return p, nil
}

func validate(o Options, headroom float64, horizon, tolerance time.Duration) error {
	var errs []error
	if o.Pool == nil {
		errs = append(errs, errors.New("a pool is required"))
	}
	for ch, rate := range o.RatePerSec {
		switch {
		case !ch.Valid():
			errs = append(errs, fmt.Errorf("a rate was given for the unknown channel %q", ch))
		case rate < minRate || rate > maxRate:
			errs = append(errs, fmt.Errorf("the rate of %s is %d, want %d to %d per second", ch, rate, minRate, maxRate))
		}
	}
	// NaN fails both comparisons, so it is caught by the negated range check.
	if !(headroom > 0 && headroom < maxHeadroom) {
		errs = append(errs, fmt.Errorf("headroom is %v, want a value in (0, %v)", headroom, maxHeadroom))
	}
	if horizon < 0 {
		errs = append(errs, fmt.Errorf("horizon is %s, want a positive duration", horizon))
	}
	if tolerance < 0 || tolerance >= maxLateTolerance {
		errs = append(errs, fmt.Errorf("late tolerance is %s, want a duration in (0, %s)", tolerance, maxLateTolerance))
	}
	return errors.Join(errs...)
}

// slotInterval is the spacing of a channel's slots: one second divided by the
// target rate, rounded up to a whole microsecond (Postgres's resolution), so
// rounding can only make the rate lower, never higher. The tiny subtraction
// keeps a result that is a whole number of microseconds in exact arithmetic
// from being pushed up a step by floating-point error.
func slotInterval(rate int, headroom float64) time.Duration {
	target := float64(rate) * (1 - headroom)
	return time.Duration(math.Ceil(1e6/target-1e-6)) * time.Microsecond
}

// acquisition is what the acquire statement found.
type acquisition struct {
	// Granted says whether a slot was reserved. When false nothing changed.
	Granted bool
	// Slot is the reserved moment, on the database's clock; zero unless
	// Granted.
	Slot time.Time
	// PausedUntil and NextSlot are the channel's state before the request,
	// raised to DBNow when they were in the past (or never set).
	PausedUntil, NextSlot time.Time
	// DBNow is the database's clock when the request was decided.
	DBNow time.Time
}

func (p *Pacer) step(ch domain.Channel) (time.Duration, error) {
	step, ok := p.steps[ch]
	if !ok {
		return 0, fmt.Errorf("pacer: unknown channel %q", ch)
	}
	return step, nil
}

// acquire runs acquireSQL, and when it grants nothing reads the channel's
// state to say why.
//
// The state comes from a second statement on purpose. A request that was
// refused after waiting for another's UPDATE was decided on that update's
// result, but the first statement can only show the row as it was when it
// began, which would make the wait computed from it far too short. A new
// statement sees what has been committed since. A refusal reserves nothing,
// so reading afterwards cannot disagree with it in a way that matters: the
// booking only moves forward, and time too.
func (p *Pacer) acquire(ctx context.Context, ch domain.Channel) (acquisition, error) {
	step, err := p.step(ch)
	if err != nil {
		return acquisition{}, err
	}
	var (
		a    acquisition
		slot *time.Time
	)
	err = p.pool.QueryRow(ctx, acquireSQL, string(ch), step.Microseconds(), p.horizon.Microseconds()).Scan(&slot, &a.DBNow)
	if err != nil {
		return acquisition{}, fmt.Errorf("pacer: reserve a slot on %s: %w", ch, err)
	}
	if slot != nil {
		a.Granted, a.Slot = true, *slot
		return a, nil
	}
	a.PausedUntil, a.NextSlot, a.DBNow, err = p.readState(ctx, ch)
	if err != nil {
		return acquisition{}, err
	}
	return a, nil
}

// holdBack is how long a request that got no slot waits before asking again,
// and why: until the pause ends or the booking comes within the horizon,
// whichever is later, plus jitter.
func (p *Pacer) holdBack(a acquisition) (time.Duration, string) {
	until, reason := a.NextSlot.Add(-p.horizon), reasonHorizon
	if a.PausedUntil.After(until) {
		until, reason = a.PausedUntil, reasonPaused
	}
	return p.jittered(until.Sub(a.DBNow)), reason
}

// jittered adds jitter to a wait so that the jobs a pause or a full horizon
// held back do not all return in the same instant.
func (p *Pacer) jittered(wait time.Duration) time.Duration {
	wait = max(wait, 0)
	bound := min(maxJitterBound, max(minJitterBound, wait/jitterShare))
	return max(wait+time.Duration(p.rand()*float64(bound)), minSnooze)
}

// Wait returns once the caller may send on ch, or says how long to snooze
// first. A zero snooze with a nil error means send now; a positive snooze
// means do not send, and ask again after it. It implements sender.Pacer.
//
// In order: reserve a slot; if the horizon is full or the channel is paused,
// snooze; otherwise sleep until the slot; then look at the pause once more, so
// a slot reserved before a 429 never fires into a paused provider; then check
// that the slot is not too far in the past. A worker that is later than the
// tolerance gives the slot up and starts again with a fresh one, at most
// maxReacquire times, so that it does not send late into a second that is
// already full of on-time sends (see the package doc).
func (p *Pacer) Wait(ctx context.Context, ch domain.Channel) (time.Duration, error) {
	for attempt := 0; ; attempt++ {
		snooze, late, err := p.attempt(ctx, ch)
		if err != nil || !late {
			return snooze, err
		}
		if attempt == maxReacquire {
			return lateSnoozeFloor + time.Duration(p.rand()*float64(lateSnoozeSpread)), nil
		}
	}
}

// attempt takes one slot and sleeps for it. Its snooze and error are Wait's
// answer, unless late says the worker woke later than the tolerance after the
// slot, in which case the slot is lost and Wait may try again.
func (p *Pacer) attempt(ctx context.Context, ch domain.Channel) (snooze time.Duration, late bool, err error) {
	a, err := p.acquire(ctx, ch)
	if err != nil {
		return 0, false, err
	}
	if !a.Granted {
		snooze, reason := p.holdBack(a)
		p.m.snoozes.WithLabelValues(string(ch), reason).Inc()
		return snooze, false, nil
	}
	p.m.slots.WithLabelValues(string(ch)).Inc()

	// A duration, never a timestamp compared with this host's clock.
	wait := max(a.Slot.Sub(a.DBNow), 0)
	p.m.wait.WithLabelValues(string(ch)).Observe(wait.Seconds())
	if wait > 0 {
		// The slot is lost if this fails: it is spent, and the next request
		// takes the next one. A lost slot costs a gap of one interval, which
		// is harmless.
		if err := p.sleep(ctx, wait); err != nil {
			return 0, false, err
		}
	}

	until, now, err := p.reread(ctx, ch, a.Slot)
	if err != nil {
		return 0, false, err
	}
	// A pause decides before lateness: a paused channel is snoozed whatever
	// the clock says, and its slot is not a late one.
	if until.After(now) {
		p.m.snoozes.WithLabelValues(string(ch), reasonPaused).Inc()
		return p.jittered(until.Sub(now)), false, nil
	}
	// Both times are the database's, so a skewed worker clock cannot matter.
	// The database's clock and the timer can disagree by a fraction of a
	// millisecond, so an early reading counts as on time.
	lateness := max(now.Sub(a.Slot), 0)
	p.m.late.WithLabelValues(string(ch)).Observe(lateness.Seconds())
	if lateness <= p.lateTolerance {
		return 0, false, nil
	}
	p.m.lateSlots.WithLabelValues(string(ch)).Inc()
	return 0, true, nil
}

// readAfterSleep is the default of Pacer.reread.
func (p *Pacer) readAfterSleep(ctx context.Context, ch domain.Channel, _ time.Time) (pausedUntil, now time.Time, err error) {
	pausedUntil, _, now, err = p.readState(ctx, ch)
	return pausedUntil, now, err
}

// readState returns when ch's pause ends and when its next slot is, each
// raised to now, and the database's time.
func (p *Pacer) readState(ctx context.Context, ch domain.Channel) (pausedUntil, nextSlot, now time.Time, err error) {
	err = p.pool.QueryRow(ctx, stateSQL, string(ch)).Scan(&pausedUntil, &nextSlot, &now)
	if errors.Is(err, pgx.ErrNoRows) {
		return pausedUntil, nextSlot, now, fmt.Errorf("pacer: channel_throttle has no row for %q (is the campaign schema migrated?)", ch)
	}
	if err != nil {
		return pausedUntil, nextSlot, now, fmt.Errorf("pacer: read the state of %s: %w", ch, err)
	}
	return pausedUntil, nextSlot, now, nil
}

// Pause holds ch for d from now: every worker that asks for a slot, or that is
// already waiting for one, is told to snooze until the pause is over. A pause
// shorter than one already in force changes nothing, and so does a zero or
// negative d. It implements sender.Pacer.
//
// When the pause ends, slots resume from its end, so there is no burst.
func (p *Pacer) Pause(ctx context.Context, ch domain.Channel, d time.Duration) error {
	if _, err := p.step(ch); err != nil {
		return err
	}
	if d <= 0 {
		return nil
	}
	tag, err := p.pool.Exec(ctx, pauseSQL, string(ch), d.Microseconds())
	if err != nil {
		return fmt.Errorf("pacer: pause %s: %w", ch, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("pacer: channel_throttle has no row for %q (is the campaign schema migrated?)", ch)
	}
	p.log.InfoContext(ctx, "channel paused", slog.String("channel", string(ch)), slog.Duration("pause", d))
	return nil
}

// sleep waits for d, or until ctx ends.
func sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
