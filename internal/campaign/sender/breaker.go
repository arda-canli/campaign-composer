package sender

import (
	"sync"
	"time"
)

// The outage breaker (D-022).
//
// A service that is down does not necessarily refuse connections: on the
// shared network its requests hang, and every one of them is delivered
// together when it returns, on top of the paced stream (D2 in
// docs/load-testing.md). The client now gives up on a connect after 300 ms and
// says "not sent" (providerclient.NotSentError). The breaker is what the worker
// does with that.
//
// On a not-sent result the whole channel is paused through the pacer, so every
// process of the system stops (the pause is in the database and merges with
// GREATEST, which keeps replicas from compounding it), the message goes back in
// the queue, and the job snoozes. A snooze does not use up a River attempt, so
// an outage of any length costs the messages no retries; MaxTries still bounds
// them, and each probe that fails counts as one try of the message that made it.
//
// The pause escalates: 1 s, doubling to 10 s, for as long as the probes keep
// failing, and the first success resets it. While the breaker is open, one
// request at a time per process (and channel) may try the service, the
// half-open probe. The rest snooze without taking a slot of the pacer, so a
// thousand queued jobs do not each test an outage.
//
// The state is per process on purpose. It is cheap, it cannot be stale after a
// restart, and what must be shared across replicas, the pause, already is. The
// cost is one probe per process instead of one per system after a pause, which
// is as many requests as there are replicas.
const (
	breakerBasePause = time.Second
	breakerMaxPause  = 10 * time.Second
)

// breaker is one channel's state. The zero value is a closed breaker.
type breaker struct {
	mu sync.Mutex
	// fails is the number of not-sent results in a row; zero when closed.
	fails int
	// generation counts escalations. A request remembers the one it started
	// under (its ticket): a failure of an earlier generation belongs to the
	// outage that has already been counted.
	generation int
	// probing is true while a request is trying the service on behalf of the
	// channel.
	probing bool
}

// ticket is what a request holds between admit and the end of its run.
type ticket struct {
	generation int
	// probe is true when the request holds the half-open probe.
	probe bool
}

// admit says whether a request may go on to the service. A closed breaker
// admits everyone; an open one admits a single probe at a time.
func (b *breaker) admit() (ticket, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.fails == 0 {
		return ticket{generation: b.generation}, true
	}
	if b.probing {
		return ticket{}, false
	}
	b.probing = true
	return ticket{generation: b.generation, probe: true}, true
}

// release gives the probe back, whatever became of the request that held it:
// it sent, it was held by the pacer, it was cancelled. Without this, a probe
// that never reached the service would keep the channel closed for good.
func (b *breaker) release(t ticket) {
	if !t.probe {
		return
	}
	b.mu.Lock()
	b.probing = false
	b.mu.Unlock()
}

// failed records a not-sent result of the request holding t and returns how
// long to pause the channel.
//
// The first failure of a generation escalates; the others are the same outage
// seen by requests that were already on their way when it began, say 64
// connects hanging at once, and get the pause already in force. Without that, a
// one-second outage would climb straight to the maximum.
func (b *breaker) failed(t ticket) time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	if t.generation == b.generation {
		b.fails++
		b.generation++
	}
	return pauseFor(b.fails)
}

// succeeded closes the breaker.
func (b *breaker) succeeded() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.fails = 0
}

// pauseFor is the pause after n consecutive failures: 1 s, doubling, at most
// 10 s. n below 1 is a failure that arrived after a success closed the breaker,
// which gets the first step.
func pauseFor(n int) time.Duration {
	d := breakerBasePause
	for i := 1; i < n && d < breakerMaxPause; i++ {
		d *= 2
	}
	return min(d, breakerMaxPause)
}
