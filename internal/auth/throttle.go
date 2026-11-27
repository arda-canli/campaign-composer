package auth

import (
	"container/list"
	"sync"
	"time"
)

// maxTrackedClients bounds the throttle's memory: a flood of requests from
// distinct addresses evicts the least recently active clients instead of
// growing the table. The demo has one user; 10 000 clients is generous and
// costs well under a megabyte.
const maxTrackedClients = 10_000

// client is one address's recent login attempts.
type client struct {
	ip string
	// attempts are the attempts still inside the window, oldest first. At
	// most limit: an attempt that is refused is not stored.
	attempts []time.Time
	// touched is the last time the client was seen, which orders the eviction.
	touched time.Time
}

// throttle limits how many login attempts each client may make per window. It
// counts attempts when they start and gives one back when it succeeds, so the
// limit is exact under concurrency: counting failures after the password was
// compared would let a burst of parallel guesses all pass the check first.
//
// Its size is bounded two ways: a client whose window has passed is dropped,
// and past max clients the least recently seen is dropped. Both are O(1) per
// call, with no scan of the table.
type throttle struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	max    int
	// clients indexes byAge, which runs from the least to the most recently
	// seen client.
	clients map[string]*list.Element
	byAge   *list.List
}

func newThrottle(limit int, window time.Duration, maxClients int) *throttle {
	return &throttle{limit: limit, window: window, max: maxClients, clients: map[string]*list.Element{}, byAge: list.New()}
}

// reserve counts an attempt by ip at now and reports whether it may go ahead.
// When it may not, retryAfter is how long until the client's oldest attempt
// leaves the window.
func (t *throttle) reserve(ip string, now time.Time) (retryAfter time.Duration, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.evictExpired(now)
	el, found := t.clients[ip]
	if !found {
		for len(t.clients) >= t.max {
			t.remove(t.byAge.Front())
		}
		el = t.byAge.PushBack(&client{ip: ip})
		t.clients[ip] = el
	}
	c := entry(el)
	c.touched = now
	// A refused attempt counts as being seen too, so a client that keeps
	// hammering is the last to be evicted rather than the first.
	t.byAge.MoveToBack(el)

	c.attempts = recent(c.attempts, now, t.window)
	if len(c.attempts) >= t.limit {
		return c.attempts[0].Add(t.window).Sub(now), false
	}
	c.attempts = append(c.attempts, now)
	return 0, true
}

// release gives back the attempt that reserve counted at the time at, for a
// login that succeeded: only failures count against the client.
func (t *throttle) release(ip string, at time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()

	el, found := t.clients[ip]
	if !found {
		return
	}
	c := entry(el)
	for i := len(c.attempts) - 1; i >= 0; i-- {
		if c.attempts[i].Equal(at) {
			c.attempts = append(c.attempts[:i], c.attempts[i+1:]...)
			break
		}
	}
	if len(c.attempts) == 0 {
		t.remove(el)
	}
}

// size is the number of clients being tracked.
func (t *throttle) size() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.clients)
}

// evictExpired drops, from the least recently seen end, the clients that have
// not been seen for a whole window: every attempt they hold is out of it.
func (t *throttle) evictExpired(now time.Time) {
	for el := t.byAge.Front(); el != nil; el = t.byAge.Front() {
		if now.Sub(entry(el).touched) < t.window {
			return
		}
		t.remove(el)
	}
}

func (t *throttle) remove(el *list.Element) {
	delete(t.clients, entry(el).ip)
	t.byAge.Remove(el)
}

// entry is the one place that reads a list element back as a client.
func entry(el *list.Element) *client {
	c, ok := el.Value.(*client)
	if !ok {
		panic("auth: the throttle's list holds something other than a client")
	}
	return c
}

// recent drops the attempts that are a whole window old or older (oldest
// first), in place so the slice does not keep growing.
func recent(attempts []time.Time, now time.Time, window time.Duration) []time.Time {
	keep := 0
	for keep < len(attempts) && now.Sub(attempts[keep]) >= window {
		keep++
	}
	return append(attempts[:0], attempts[keep:]...)
}
