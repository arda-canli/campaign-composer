package pacer

import "time"

// Slot is the handle Wait returns with a go-ahead. It lets the caller ask, at
// the last moment before the call it is pacing, whether the slot has gone stale
// (see the package doc, "The send-time guard").
//
// It carries what the pacer knew when it last looked: how late the worker
// already was against the database's clock, and what the pacer's own clock said
// at that moment. The caller adds the time that has passed since on the same
// local clock, so no query is needed and a skewed host clock cannot matter: only
// a difference of two readings of one clock is used.
//
// The zero Slot is the handle of a caller that is not paced; it is never late.
type Slot struct {
	// lateness is how long after its slot the worker was ready, on the
	// database's clock, at the second look.
	lateness time.Duration
	// rereadAt is the pacer's local clock at that look.
	rereadAt time.Time
	// tolerance is how late a send may be; zero disables the check.
	tolerance time.Duration
}

// NewSlot builds the handle of a slot whose second look found the worker
// lateness behind it, at local time rereadAt. The pacer builds its own; this is
// for the fakes of the code that consumes the handle.
func NewSlot(lateness time.Duration, rereadAt time.Time, tolerance time.Duration) Slot {
	return Slot{lateness: lateness, rereadAt: rereadAt, tolerance: tolerance}
}

// Late reports whether a send that starts at now (on the local clock the pacer
// was given) is later than the tolerance after its slot: the lateness measured
// at the second look plus the time since. It makes no query.
func (s Slot) Late(now time.Time) bool {
	if s.tolerance <= 0 {
		return false
	}
	return s.lateness+now.Sub(s.rereadAt) > s.tolerance
}

// DefaultRereadRTT is the round trip of the pacer's second look at the clock
// that MaxStartsPerWindow allows for: the database's reading is taken in the
// middle of the query, so the local reading that follows it is a little later
// than what it describes, and Late undercounts by that much. A local Postgres
// answers in about a millisecond; a loaded one in a few.
const DefaultRereadRTT = 3 * time.Millisecond

// MaxStartsPerWindow is the most sends of one channel that can start in any
// sliding second, whatever happens to the workers (the derived form of S1 on
// the sender's side):
//
//	ceil((1 s + tolerance + rtt) / step) + 1
//
// The slots are at least one step apart (step is SlotInterval). With the
// guard, a send starts no earlier than its slot and no later than the slot plus
// the tolerance plus the round trip of the second look, so the starts of the
// sends in a window come from slots that fit in 1 s + tolerance + rtt, and a
// span of that length holds at most that many slots, plus one for the slot at
// its start. At the defaults (a cap of 100, 10% headroom, 30 ms, 3 ms) it is 94.
//
// What it does not cover: delay between the start of the request and its
// arrival at the provider (the network and the provider's own queue), and the
// time the request itself waits to connect. That is the part the headroom
// absorbs, and the outage breaker bounds.
func MaxStartsPerWindow(rate int, headroom float64, tolerance, rtt time.Duration) int {
	step := SlotInterval(rate, headroom)
	span := time.Second + tolerance + rtt
	return int((span+step-1)/step) + 1
}
