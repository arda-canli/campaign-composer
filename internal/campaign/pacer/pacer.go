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
// Why 10% and not 5%: measured with the race detector, 100 jobs starting at
// once. Steady-state sends differ by about 3 ms, but the first sends of a
// burst are 25 to 45 ms late on a quiet machine and over 100 ms on a busy one
// (new database connections, and the burst's own queries queueing). With 5%
// (52 ms of slack) the busiest second held 97 to 100 messages on a quiet
// machine and 99 to 103 under load, so the cap was exceeded; with 10% it held
// 92 to 95 under the same load. Warm the connection pool (pgxpool MinConns)
// and size it for the workers, so a worker that has just woken for its slot
// does not queue for a connection; each such wait comes straight out of the
// headroom.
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

const (
	defaultRate     = 100
	minRate         = 1
	maxRate         = 10000
	defaultHeadroom = 0.10
	// maxHeadroom is exclusive: with half the rate given away the pacer is a
	// misconfiguration, not a safety margin.
	maxHeadroom    = 0.5
	defaultHorizon = 500 * time.Millisecond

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
// late send, one of the delays the headroom absorbs (see the package doc).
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
	steps   map[domain.Channel]time.Duration
	horizon time.Duration
	sleep   func(ctx context.Context, d time.Duration) error
	rand    func() float64
	log     *slog.Logger
	m       *metrics
}

// New validates o and returns the pacer.
func New(o Options) (*Pacer, error) {
	headroom := o.Headroom
	if headroom == 0 {
		headroom = defaultHeadroom
	}
	horizon := o.Horizon
	if horizon == 0 {
		horizon = defaultHorizon
	}
	if err := validate(o, headroom, horizon); err != nil {
		return nil, fmt.Errorf("pacer: invalid options: %w", err)
	}

	p := &Pacer{
		pool:    o.Pool,
		steps:   make(map[domain.Channel]time.Duration, len(channels)),
		horizon: horizon,
		sleep:   o.Sleep,
		rand:    o.Rand,
		log:     o.Log,
	}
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

func validate(o Options, headroom float64, horizon time.Duration) error {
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
// a slot reserved before a 429 never fires into a paused provider.
func (p *Pacer) Wait(ctx context.Context, ch domain.Channel) (time.Duration, error) {
	a, err := p.acquire(ctx, ch)
	if err != nil {
		return 0, err
	}
	if !a.Granted {
		snooze, reason := p.holdBack(a)
		p.m.snoozes.WithLabelValues(string(ch), reason).Inc()
		return snooze, nil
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
			return 0, err
		}
	}

	until, _, now, err := p.readState(ctx, ch)
	if err != nil {
		return 0, err
	}
	if until.After(now) {
		p.m.snoozes.WithLabelValues(string(ch), reasonPaused).Inc()
		return p.jittered(until.Sub(now)), nil
	}
	return 0, nil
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
