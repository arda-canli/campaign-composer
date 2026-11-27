package auth

import (
	"strconv"
	"testing"
	"time"
)

var t0 = time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)

const minute = time.Minute

func TestThrottle_AttemptsInFlightCountAgainstTheLimit(t *testing.T) {
	th := newThrottle(3, minute, 100)

	// Nothing has failed yet; the three attempts have only started. A check
	// that counted failures after the fact would let all of them through.
	for i := range 3 {
		if _, ok := th.reserve("a", t0); !ok {
			t.Fatalf("attempt %d refused, want allowed", i+1)
		}
	}

	if _, ok := th.reserve("a", t0); ok {
		t.Error("the fourth attempt was allowed, want refused")
	}
}

func TestThrottle_RetryAfterIsTheTimeUntilTheOldestAttemptLeavesTheWindow(t *testing.T) {
	th := newThrottle(2, minute, 100)
	th.reserve("a", t0)
	th.reserve("a", t0.Add(10*time.Second))

	retry, ok := th.reserve("a", t0.Add(20*time.Second))

	if ok || retry != 40*time.Second {
		t.Errorf("reserve = %v, %v; want 40s, refused", retry, ok)
	}
	if _, ok := th.reserve("a", t0.Add(minute)); !ok {
		t.Error("when the oldest attempt is exactly a window old it must no longer count")
	}
}

func TestThrottle_ReleaseGivesTheSlotBackAndLeavesNothingBehind(t *testing.T) {
	th := newThrottle(1, minute, 100)
	th.reserve("a", t0)

	th.release("a", t0)

	if got := th.size(); got != 0 {
		t.Errorf("size = %d after releasing the only attempt, want 0", got)
	}
	if _, ok := th.reserve("a", t0); !ok {
		t.Error("the released slot was not given back")
	}
}

func TestThrottle_ReleaseOfAnUnknownAttemptChangesNothing(t *testing.T) {
	th := newThrottle(1, minute, 100)
	th.reserve("a", t0)

	th.release("a", t0.Add(time.Second)) // a different attempt
	th.release("b", t0)                  // a different client

	if _, ok := th.reserve("a", t0); ok {
		t.Error("an unrelated release freed the slot")
	}
}

func TestThrottle_ClientsAreIndependent(t *testing.T) {
	th := newThrottle(1, minute, 100)
	th.reserve("a", t0)

	if _, ok := th.reserve("b", t0); !ok {
		t.Error("client b was refused because of client a")
	}
}

func TestThrottle_ExpiredClientsAreEvictedByTheNextCall(t *testing.T) {
	th := newThrottle(5, minute, 1000)
	for i := range 100 {
		th.reserve("old-"+strconv.Itoa(i), t0)
	}
	if got := th.size(); got != 100 {
		t.Fatalf("size = %d, want 100", got)
	}

	th.reserve("new", t0.Add(minute))

	if got := th.size(); got != 1 {
		t.Errorf("size = %d, want 1: clients whose window has passed must be dropped, not kept forever", got)
	}
}

func TestThrottle_NeverTracksMoreThanTheCap(t *testing.T) {
	th := newThrottle(1, minute, 3)

	for i := range 10 {
		th.reserve(strconv.Itoa(i), t0.Add(time.Duration(i)*time.Second))
	}

	if got := th.size(); got != 3 {
		t.Fatalf("size = %d, want 3", got)
	}
	// The newest clients are the ones kept, so a client that is hammering
	// right now cannot be pushed out by older ones.
	if _, ok := th.reserve("9", t0.Add(10*time.Second)); ok {
		t.Error("the most recent client lost its count")
	}
	if _, ok := th.reserve("0", t0.Add(10*time.Second)); !ok {
		t.Error("the oldest client was kept past the cap")
	}
}

func TestThrottle_ARefusedAttemptIsNotStored(t *testing.T) {
	th := newThrottle(2, minute, 100)

	for range 1000 {
		th.reserve("a", t0)
	}

	el := th.clients["a"]
	if el == nil {
		t.Fatal("client a is not tracked")
	}
	if got := len(entry(el).attempts); got != 2 {
		t.Errorf("stored attempts = %d, want exactly the 2 allowed ones", got)
	}
}
