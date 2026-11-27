package auth_test

import (
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/auth"
)

const clientA = "203.0.113.7:51000"

func TestThrottle_TheSixthFailureFromOneClientIsRefused(t *testing.T) {
	f := newFixture(t)

	for i := 1; i <= 5; i++ {
		if rec := f.login(username, "wrong", withRemote(clientA)); rec.Code != http.StatusUnauthorized {
			t.Fatalf("failure %d: status = %d, want 401", i, rec.Code)
		}
	}

	// Even the right password is not evaluated now: a lockout that still
	// answered correctly would be a free oracle for the guesses that follow.
	rec := f.login(username, password, withRemote(clientA))
	problemOf(t, rec, http.StatusTooManyRequests, "too_many_attempts")
	if got := rec.Header().Get("Retry-After"); got != "60" {
		t.Errorf("Retry-After = %q, want 60", got)
	}
	if hasSessionCookie(rec) {
		t.Error("a throttled login must not set the cookie")
	}
}

func TestThrottle_RetryAfterCountsDownAndTheClientIsAllowedAfterAMinute(t *testing.T) {
	f := newFixture(t)
	for range 5 {
		f.login(username, "wrong", withRemote(clientA))
	}

	f.clock.Advance(20 * time.Second)
	rec := f.login(username, password, withRemote(clientA))
	problemOf(t, rec, http.StatusTooManyRequests, "too_many_attempts")
	if got := rec.Header().Get("Retry-After"); got != "40" {
		t.Errorf("Retry-After after 20s = %q, want 40", got)
	}

	f.clock.Advance(40 * time.Second)
	if got := f.login(username, password, withRemote(clientA)).Code; got != http.StatusOK {
		t.Errorf("a minute after the failures: status = %d, want 200", got)
	}
}

func TestThrottle_OnlyFailuresCount(t *testing.T) {
	f := newFixture(t)

	for range 20 {
		if got := f.login(username, password, withRemote(clientA)).Code; got != http.StatusOK {
			t.Fatalf("success: status = %d, want 200", got)
		}
	}

	for i := 1; i <= 5; i++ {
		if got := f.login(username, "wrong", withRemote(clientA)).Code; got != http.StatusUnauthorized {
			t.Fatalf("failure %d after 20 successes: status = %d, want 401", i, got)
		}
	}
}

func TestThrottle_ASuccessInTheMiddleDoesNotResetTheFailures(t *testing.T) {
	f := newFixture(t)
	for range 4 {
		f.login(username, "wrong", withRemote(clientA))
	}

	if got := f.login(username, password, withRemote(clientA)).Code; got != http.StatusOK {
		t.Fatalf("success between failures: status = %d, want 200", got)
	}

	if got := f.login(username, "wrong", withRemote(clientA)).Code; got != http.StatusUnauthorized {
		t.Errorf("fifth failure: status = %d, want 401", got)
	}
	if got := f.login(username, "wrong", withRemote(clientA)).Code; got != http.StatusTooManyRequests {
		t.Errorf("sixth attempt: status = %d, want 429 (the success must not have cleared the count)", got)
	}
}

func TestThrottle_ClientsAreCountedSeparately(t *testing.T) {
	f := newFixture(t)
	for range 5 {
		f.login(username, "wrong", withRemote(clientA))
	}

	if got := f.login(username, "wrong", withRemote("203.0.113.8:51000")).Code; got != http.StatusUnauthorized {
		t.Errorf("another address: status = %d, want 401", got)
	}
	// Ports are ephemeral: the same host from a new connection is the same client.
	if got := f.login(username, "wrong", withRemote("203.0.113.7:51999")).Code; got != http.StatusTooManyRequests {
		t.Errorf("same host, new port: status = %d, want 429", got)
	}
	if got := f.login(username, "wrong", withRemote("[2001:db8::7]:51000")).Code; got != http.StatusUnauthorized {
		t.Errorf("an IPv6 client: status = %d, want 401", got)
	}
}

func TestThrottle_ForwardedForIsNotTrusted(t *testing.T) {
	f := newFixture(t)
	for i := range 5 {
		f.login(username, "wrong", withRemote(clientA), withHeader("X-Forwarded-For", "198.51.100."+strconv.Itoa(i)))
	}

	got := f.login(username, "wrong", withRemote(clientA), withHeader("X-Forwarded-For", "198.51.100.99")).Code

	if got != http.StatusTooManyRequests {
		t.Errorf("a fresh X-Forwarded-For: status = %d, want 429 (the header is client-controlled)", got)
	}
}

func TestThrottle_FailLimitIsConfigurable(t *testing.T) {
	f := newFixture(t, func(o *auth.Options) { o.FailLimit = 2 })

	codes := []int{
		f.login(username, "wrong", withRemote(clientA)).Code,
		f.login(username, "wrong", withRemote(clientA)).Code,
		f.login(username, "wrong", withRemote(clientA)).Code,
	}

	want := []int{http.StatusUnauthorized, http.StatusUnauthorized, http.StatusTooManyRequests}
	for i := range want {
		if codes[i] != want[i] {
			t.Errorf("attempt %d: status = %d, want %d", i+1, codes[i], want[i])
		}
	}
}

// A burst of parallel guesses must not get past the limit just because none of
// them had been counted yet when the others were checked.
func TestThrottle_ParallelGuessesStayWithinTheLimit(t *testing.T) {
	f := newFixture(t)
	const attempts = 50
	codes := make([]int, attempts)
	var wg sync.WaitGroup
	for i := range attempts {
		wg.Go(func() { codes[i] = f.login(username, "wrong", withRemote(clientA)).Code })
	}
	wg.Wait()

	counts := map[int]int{}
	for _, c := range codes {
		counts[c]++
	}
	if counts[http.StatusUnauthorized] != 5 || counts[http.StatusTooManyRequests] != attempts-5 {
		t.Errorf("%d parallel failures gave %v, want exactly 5 x 401 and %d x 429", attempts, counts, attempts-5)
	}
}

// A flood of distinct client addresses must not grow the throttle's memory
// without limit.
func TestThrottle_AFloodOfClientsStaysBounded(t *testing.T) {
	f := newFixture(t)
	for i := range auth.MaxTrackedClients + 2_000 {
		f.login(username, "wrong", withRemote("10."+strconv.Itoa(i>>16&255)+"."+strconv.Itoa(i>>8&255)+"."+strconv.Itoa(i&255)+":4000"))
	}

	if got := auth.TrackedClients(f.auth); got == 0 || got > auth.MaxTrackedClients {
		t.Errorf("tracked clients = %d, want between 1 and %d", got, auth.MaxTrackedClients)
	}
}

func TestThrottle_RetryAfterRoundsUpToWholeSeconds(t *testing.T) {
	f := newFixture(t)
	for range 5 {
		f.login(username, "wrong", withRemote(clientA))
	}

	f.clock.Advance(500 * time.Millisecond) // 59.5 s left
	rec := f.login(username, password, withRemote(clientA))

	problemOf(t, rec, http.StatusTooManyRequests, "too_many_attempts")
	if got := rec.Header().Get("Retry-After"); got != "60" {
		t.Errorf("Retry-After = %q, want 60 (a client told to retry early is refused again)", got)
	}
}
