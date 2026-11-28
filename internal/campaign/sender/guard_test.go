package sender_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/pacer"
	"github.com/arda-canli/campaign-composer/internal/campaign/sender"
)

// The send-time guard (D-022): the pacer's own lateness check ends before the
// mark-sending commit, so a stall in the commit would still put a send into a
// second that on-time sends already fill. The sender looks at the slot's
// handle once more right before the call.

// stallInMarkSending makes the write that marks a message sending take d on the
// fixture's clock, as a stalled commit would.
func stallInMarkSending(d time.Duration) func(f *fixture, o *sender.Options) {
	return func(f *fixture, o *sender.Options) {
		o.Store = &hookStore{Store: f.store, before: func(_ context.Context, _ uuid.UUID, to domain.MessageState) {
			if to == domain.StateSending {
				f.clock.Advance(d)
			}
		}}
	}
}

// guardFixture builds a worker whose pacer is fp, stamped with the fixture's
// clock, and whose mark-sending write takes stall.
func guardFixture(t *testing.T, fp *fakePacer, stall time.Duration) *fixture {
	t.Helper()
	f := newFixture(t)
	fp.clk = f.clock
	f.worker = f.build(func(f *fixture, o *sender.Options) {
		o.Pacer = fp
		stallInMarkSending(stall)(f, o)
	})
	return f
}

func (f *fixture) postCommitLate(ch domain.Channel) float64 {
	f.t.Helper()
	return metric(f.t, f.reg, "sender_post_commit_late_total", map[string]string{"channel": string(ch)})
}

// Acceptance #2 (T18): a commit that stalls 135 ms makes the first slot stale;
// the sender takes a second one and sends on it.
func TestWork_AStalledMarkSendingCommitTakesAFreshSlotBeforeTheSend(t *testing.T) {
	fp := &fakePacer{script: []waitAnswer{{}, {}}}
	f := guardFixture(t, fp, 135*time.Millisecond)
	m := f.queued(1, domain.ChannelSMS)

	if err := f.work(m, 1); err != nil {
		t.Fatalf("Work: %v", err)
	}

	if got := fp.calls(); got != 2 {
		t.Fatalf("Wait called %d times, want 2: the stale slot is replaced", got)
	}
	if got := f.sms.callCount(); got != 1 {
		t.Fatalf("Send called %d times, want 1", got)
	}
	att := f.attempts(m)
	if len(att) != 1 || att[0].Outcome != domain.AttemptAccepted {
		t.Fatalf("attempts = %+v, want one accepted", att)
	}
	if late := att[0].StartedAt.Sub(fp.stamps[1]); late > pacer.DefaultLateTolerance {
		t.Errorf("the send started %s after its slot, want at most the tolerance %s", late, pacer.DefaultLateTolerance)
	}
	if got := f.postCommitLate(domain.ChannelSMS); got != 1 {
		t.Errorf("sender_post_commit_late_total{sms} = %v, want 1", got)
	}
	if got := f.get(m.ID); got.State != domain.StateAccepted || got.Attempts != 1 {
		t.Errorf("message = %s with %d attempts, want accepted after 1: the guard adds no attempt of its own", got.State, got.Attempts)
	}
}

// Acceptance #2, variant: the fresh slot is refused (the pacer says snooze).
func TestWork_IfTheFreshSlotIsRefusedTheMessageGoesBackToTheQueueUnsent(t *testing.T) {
	fp := &fakePacer{script: []waitAnswer{{}, {snooze: 400 * time.Millisecond}}}
	f := guardFixture(t, fp, 135*time.Millisecond)
	m := f.queued(1, domain.ChannelSMS)

	err := f.work(m, 1)

	var snooze *river.JobSnoozeError
	if !errors.As(err, &snooze) || snooze.Duration != 400*time.Millisecond {
		t.Fatalf("Work = %v, want a snooze of the pacer's 400ms", err)
	}
	if got := f.sms.callCount(); got != 0 {
		t.Errorf("Send called %d times, want 0: nothing goes out on a stale slot", got)
	}
	got := f.get(m.ID)
	if got.State != domain.StateQueued {
		t.Errorf("state = %s, want queued", got.State)
	}
	if got.Attempts != 1 {
		t.Errorf("attempts = %d, want 1: the counter was incremented once by the mark-sending write and is not undone", got.Attempts)
	}
	if rows := f.attempts(m); len(rows) != 0 {
		t.Errorf("attempt rows = %+v, want none: nothing was sent", rows)
	}
	if n := f.postCommitLate(domain.ChannelSMS); n != 1 {
		t.Errorf("sender_post_commit_late_total{sms} = %v, want 1", n)
	}
}

func TestWork_IfTheFreshSlotCannotBeHadTheJobRetriesAndTheMessageIsRequeued(t *testing.T) {
	fp := &fakePacer{script: []waitAnswer{{}, {err: errors.New("pool exhausted")}}}
	f := guardFixture(t, fp, 135*time.Millisecond)
	m := f.queued(1, domain.ChannelSMS)

	err := f.work(m, 1)

	assertRetryable(t, err)
	if err == nil {
		t.Fatal("Work = nil, want an error River retries")
	}
	if got := f.sms.callCount(); got != 0 {
		t.Errorf("Send called %d times, want 0", got)
	}
	if got := f.get(m.ID).State; got != domain.StateQueued {
		t.Errorf("state = %s, want queued", got)
	}
}

// The boundary is the tolerance: a commit that takes exactly 30 ms is on time.
func TestWork_ACommitThatTakesNoMoreThanTheToleranceKeepsItsSlot(t *testing.T) {
	fp := &fakePacer{script: []waitAnswer{{}, {}}}
	f := guardFixture(t, fp, pacer.DefaultLateTolerance)
	m := f.queued(1, domain.ChannelSMS)

	if err := f.work(m, 1); err != nil {
		t.Fatalf("Work: %v", err)
	}

	if got := fp.calls(); got != 1 {
		t.Errorf("Wait called %d times, want 1: 30 ms is within the tolerance", got)
	}
	if got := f.postCommitLate(domain.ChannelSMS); got != 0 {
		t.Errorf("sender_post_commit_late_total{sms} = %v, want 0", got)
	}
}

// The lateness the pacer measured at its own look counts too: a slot that was
// already 20 ms late is stale after 11 ms more.
func TestWork_TheLatenessMeasuredByThePacerIsAddedToTheCommitTime(t *testing.T) {
	fp := &fakePacer{script: []waitAnswer{{lateness: 20 * time.Millisecond}, {}}}
	f := guardFixture(t, fp, 11*time.Millisecond)
	m := f.queued(1, domain.ChannelSMS)

	if err := f.work(m, 1); err != nil {
		t.Fatalf("Work: %v", err)
	}

	if got := fp.calls(); got != 2 {
		t.Errorf("Wait called %d times, want 2: 20 ms + 11 ms is over the tolerance", got)
	}
}

// Acceptance #7 (T18): the series exist before the first event, so rate() and
// alerts work.
func TestMetrics_TheGuardAndBreakerCountersExistAtZero(t *testing.T) {
	f := newFixture(t)
	for _, name := range []string{"sender_post_commit_late_total", "sender_not_sent_total", "sender_breaker_pauses_total"} {
		for _, ch := range []domain.Channel{domain.ChannelSMS, domain.ChannelEmail} {
			s := find(t, f.reg, name, map[string]string{"channel": string(ch)})
			if !s.found || s.value != 0 {
				t.Errorf("%s{%s}: found=%v value=%v, want a series at 0", name, ch, s.found, s.value)
			}
		}
	}
}
