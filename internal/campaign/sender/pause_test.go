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

// The real pacer is the sender's Pacer.
var _ sender.Pacer = (*pacer.Pacer)(nil)

func (f *fixture) paused(ch domain.Channel) float64 {
	f.t.Helper()
	return metric(f.t, f.reg, "sender_channel_paused_total", map[string]string{"channel": string(ch)})
}

// Acceptance #8, the sender's half: a 429 pauses the channel for the provider's
// Retry-After, before the message goes back to the queue.
func TestWork_ARateLimitPausesTheWholeChannelForRetryAfter(t *testing.T) {
	fp := &fakePacer{}
	var seenAtRequeue []pause
	f := newFixture(t)
	f.worker = f.build(func(f *fixture, o *sender.Options) {
		o.Pacer = fp
		o.Store = &hookStore{Store: f.store, before: func(_ context.Context, _ uuid.UUID, to domain.MessageState) {
			if to == domain.StateQueued {
				seenAtRequeue = fp.pausesSeen()
			}
		}}
	})
	f.sms.plan = newFakeProvider("x", step{kind: rateLimited, retryAfter: 2 * time.Second}).plan
	m := f.queued(1, domain.ChannelSMS)

	err := f.work(m, 1)

	var snooze *river.JobSnoozeError
	if !errors.As(err, &snooze) {
		t.Fatalf("Work = %v, want a snooze", err)
	}
	want := []pause{{channel: domain.ChannelSMS, d: 2 * time.Second}}
	if got := fp.pausesSeen(); len(got) != 1 || got[0] != want[0] {
		t.Errorf("pauses = %+v, want %+v", got, want)
	}
	if len(seenAtRequeue) != 1 {
		t.Errorf("pauses seen when the message was put back = %d, want 1: the pause comes first, so a failure after it still protects the provider", len(seenAtRequeue))
	}
	if f.paused(domain.ChannelSMS) != 1 {
		t.Error("sender_channel_paused_total{sms} was not counted")
	}
	if f.paused(domain.ChannelEmail) != 0 {
		t.Error("sender_channel_paused_total{email} counted an sms pause")
	}
}

// A provider that answers 429 without a usable Retry-After (the client reports
// 0 for "Retry-After: 0", and a default for a missing header) has still said
// "too many". The pause carries the same floor as the job's own snooze, so the
// other jobs of the channel back off too instead of hitting it again at once.
func TestWork_ARateLimitPausesTheChannelForAtLeastTheSnoozeFloor(t *testing.T) {
	const floor = 250 * time.Millisecond
	tests := []struct {
		name       string
		channel    domain.Channel
		retryAfter time.Duration
		want       time.Duration
	}{
		{"retry-after 0", domain.ChannelSMS, 0, floor},
		{"retry-after 0 on email", domain.ChannelEmail, 0, floor},
		{"a tiny retry-after", domain.ChannelSMS, 10 * time.Millisecond, floor},
		{"exactly the floor", domain.ChannelSMS, floor, floor},
		{"above the floor is left alone", domain.ChannelSMS, 3 * time.Second, 3 * time.Second},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fp := &fakePacer{}
			f := newFixture(t, withOptions(func(_ *fixture, o *sender.Options) { o.Pacer = fp }))
			f.provider(tc.channel).plan = newFakeProvider("x", step{kind: rateLimited, retryAfter: tc.retryAfter}).plan
			m := f.queued(1, tc.channel)

			_ = f.work(m, 1)

			want := pause{channel: tc.channel, d: tc.want}
			if got := fp.pausesSeen(); len(got) != 1 || got[0] != want {
				t.Errorf("pauses = %+v, want [%+v]", got, want)
			}
		})
	}
}

func TestWork_AFailedPauseDoesNotStopTheJobFromSnoozing(t *testing.T) {
	fp := &fakePacer{pauseErr: errors.New("throttle table unreachable")}
	f := newFixture(t, withOptions(func(_ *fixture, o *sender.Options) { o.Pacer = fp }))
	f.sms.plan = newFakeProvider("x", step{kind: rateLimited, retryAfter: time.Second}).plan
	m := f.queued(1, domain.ChannelSMS)

	err := f.work(m, 1)

	var snooze *river.JobSnoozeError
	if !errors.As(err, &snooze) {
		t.Fatalf("Work = %v, want a snooze: the 429 is handled even if the pause could not be recorded", err)
	}
	if got := f.get(m.ID); got.State != domain.StateQueued {
		t.Errorf("state = %s, want queued", got.State)
	}
	if f.paused(domain.ChannelSMS) != 0 {
		t.Error("a pause that failed was counted")
	}
	logged := false
	for _, rec := range f.logs.records(t) {
		if rec["level"] == "WARN" && rec["channel"] == "sms" && rec["error"] == "throttle table unreachable" {
			logged = true
		}
	}
	if !logged {
		t.Errorf("no warning about the failed pause in the log:\n%s", f.logs.String())
	}
}

func TestWork_ThePauseIsRecordedEvenIfTheJobsContextEndedMeanwhile(t *testing.T) {
	fp := &fakePacer{}
	f := newFixture(t, withOptions(func(_ *fixture, o *sender.Options) { o.Pacer = fp }))
	f.sms.plan = newFakeProvider("x", step{kind: rateLimited, retryAfter: time.Second}).plan
	ctx, cancel := context.WithCancel(t.Context())
	f.sms.onSend = func(context.Context, string) { cancel() }
	m := f.queued(1, domain.ChannelSMS)

	_ = f.worker.Work(ctx, jobFor(m, 1))

	got := fp.pausesSeen()
	if len(got) != 1 || got[0].ctxErr != nil {
		t.Errorf("pauses = %+v, want one made on a live context", got)
	}
}

func TestNoPacer_PauseIsANoOp(t *testing.T) {
	if err := (sender.NoPacer{}).Pause(t.Context(), domain.ChannelSMS, time.Minute); err != nil {
		t.Errorf("Pause = %v, want nil", err)
	}
}

// Acceptance #8, with the real pacer: after one message's 429, another job on
// the channel is held by the pacer and never reaches the provider.
func TestWork_AfterA429TheNextJobOnTheChannelSnoozesWithoutCallingTheProvider(t *testing.T) {
	f := newFixture(t)
	rp, err := pacer.New(pacer.Options{Pool: f.pool, Registerer: nil})
	if err != nil {
		t.Fatal(err)
	}
	f.worker = f.build(func(_ *fixture, o *sender.Options) { o.Pacer = rp })
	f.sms.plan = newFakeProvider("x", step{kind: rateLimited, retryAfter: 5 * time.Second}).plan
	first, second := f.queued(1, domain.ChannelSMS), f.queued(2, domain.ChannelSMS)
	otherChannel := f.queued(3, domain.ChannelEmail)

	_ = f.work(first, 1)
	err = f.work(second, 1)
	emailErr := f.work(otherChannel, 1)

	var snooze *river.JobSnoozeError
	if !errors.As(err, &snooze) || snooze.Duration < 4*time.Second {
		t.Fatalf("second Work = %v, want a snooze of about the pause (5 s)", err)
	}
	if n := f.sms.callCount(); n != 1 {
		t.Errorf("sms provider calls = %d, want 1: the second message must not reach a paused provider", n)
	}
	if f.jobs(domain.ChannelSMS, "snoozed_pacer") != 1 {
		t.Error("outcome snoozed_pacer was not counted for the second message")
	}
	if got := f.get(second.ID); got.State != domain.StateQueued || got.Attempts != 0 {
		t.Errorf("second message: state = %s, attempts = %d; want queued, 0", got.State, got.Attempts)
	}
	if emailErr != nil || f.email.callCount() != 1 {
		t.Errorf("email: Work = %v, calls = %d; a pause on sms must not hold email", emailErr, f.email.callCount())
	}
}
