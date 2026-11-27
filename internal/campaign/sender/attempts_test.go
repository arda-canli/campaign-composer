package sender_test

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/riverqueue/river"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/sender"
	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/providerclient"
)

// Every call to the messaging service leaves a row (D-020), written with the
// message's state change. These tests drive the worker against a real database
// and read the rows back.

func (f *fixture) attempts(m domain.Message) []domain.Attempt {
	f.t.Helper()
	got, err := f.store.AttemptsFor(f.t.Context(), m.ID)
	if err != nil {
		f.t.Fatalf("AttemptsFor: %v", err)
	}
	return got
}

// callTakes makes every call of ch's provider take d on the worker's clock.
func (f *fixture) callTakes(p *fakeProvider, d time.Duration) {
	p.onSend = func(context.Context, string) { f.clock.Advance(d) }
}

func TestAttempts_AnAcceptanceIsRecordedWithItsStartAndDuration(t *testing.T) {
	f := newFixture(t)
	m := f.queued(1, domain.ChannelSMS)
	f.clock.Advance(5 * time.Second) // the call starts later than the message was queued
	start := f.clock.Now()
	f.callTakes(f.sms, 37*time.Millisecond)

	if err := f.work(m, 1); err != nil {
		t.Fatalf("Work: %v", err)
	}

	want := []domain.Attempt{{Number: 1, Outcome: domain.AttemptAccepted, HTTPStatus: 202, StartedAt: start, Duration: 37 * time.Millisecond}}
	if diff := cmp.Diff(want, f.attempts(m)); diff != "" {
		t.Errorf("attempts (-want +got):\n%s", diff)
	}
}

// The story of S2 in two rows: the acknowledgement is lost (503, though the
// provider has the message), and the retry with the same key is a replay.
func TestAttempts_ALostAckThenItsReplay(t *testing.T) {
	f := newFixture(t)
	f.sms.plan = newFakeProvider("x", step{kind: acceptThenUnavailable}).plan
	m := f.queued(1, domain.ChannelSMS)

	if err := f.work(m, 1); err == nil {
		t.Fatal("the first attempt returned nil although the answer was lost")
	}
	if err := f.work(m, 2); err != nil {
		t.Fatalf("second attempt: %v", err)
	}

	want := []domain.Attempt{
		{Number: 1, Outcome: domain.AttemptUnavailable, HTTPStatus: 503, StartedAt: epoch},
		{Number: 2, Outcome: domain.AttemptReplayed, HTTPStatus: 202, StartedAt: epoch},
	}
	if diff := cmp.Diff(want, f.attempts(m)); diff != "" {
		t.Errorf("attempts (-want +got):\n%s", diff)
	}
}

// River gives an attempt back when a job snoozes, so the job that comes back
// after a 429 has the same River attempt number. The record numbers the calls
// themselves: the 429 and the acceptance are two rows, not one overwritten.
func TestAttempts_ARateLimitedCallAndTheRetryAfterTheSnoozeAreTwoRows(t *testing.T) {
	f := newFixture(t)
	f.sms.plan = newFakeProvider("x", step{kind: rateLimited, retryAfter: 2 * time.Second}).plan
	m := f.queued(1, domain.ChannelSMS)

	var snooze *river.JobSnoozeError
	if err := f.work(m, 1); !errors.As(err, &snooze) {
		t.Fatalf("first Work = %v, want a snooze", err)
	}
	if err := f.work(m, 1); err != nil { // River's attempt number is unchanged by a snooze
		t.Fatalf("second Work: %v", err)
	}

	want := []domain.Attempt{
		{Number: 1, Outcome: domain.AttemptRateLimited, HTTPStatus: 429, StartedAt: epoch},
		{Number: 2, Outcome: domain.AttemptAccepted, HTTPStatus: 202, StartedAt: epoch},
	}
	if diff := cmp.Diff(want, f.attempts(m)); diff != "" {
		t.Errorf("attempts (-want +got):\n%s", diff)
	}
	if got := f.get(m.ID); got.Attempts != 2 {
		t.Errorf("messages.attempts = %d, want 2: one row per counted attempt", got.Attempts)
	}
}

func TestAttempts_ARejectionKeepsTheCodeTheMessageFailedWith(t *testing.T) {
	for _, tc := range []struct {
		name     string
		step     step
		wantCode string
	}{
		{"a contract code", step{kind: rejected, status: 422, code: contract.CodeInvalidRecipient, detail: "no"}, "invalid_recipient"},
		{"no code falls back to the status", step{kind: rejected, status: 403, detail: "no"}, "http_403"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.sms.plan = newFakeProvider("x", tc.step).plan
			m := f.queued(1, domain.ChannelSMS)

			var cancelled *river.JobCancelError
			if err := f.work(m, 1); !errors.As(err, &cancelled) {
				t.Fatalf("Work = %v, want a cancelled job", err)
			}

			want := []domain.Attempt{{Number: 1, Outcome: domain.AttemptRejected, HTTPStatus: tc.step.status, ErrorCode: tc.wantCode, StartedAt: epoch}}
			if diff := cmp.Diff(want, f.attempts(m)); diff != "" {
				t.Errorf("attempts (-want +got):\n%s", diff)
			}
			if got := f.get(m.ID); got.State != domain.StateFailed || got.ErrorCode != tc.wantCode {
				t.Errorf("message = %s / %q, want failed with the same code", got.State, got.ErrorCode)
			}
		})
	}
}

// Each way a call can go wrong without an answer is told apart, so the report
// can say "timeouts" and "refused connections" and not one lump.
func TestAttempts_EveryFailureOfTheCallIsClassified(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	tests := []struct {
		name string
		err  error
		want domain.Attempt
	}{
		{"a 503", &providerclient.UnavailableError{Status: 503},
			domain.Attempt{Outcome: domain.AttemptUnavailable, HTTPStatus: 503}},
		{"a 408", &providerclient.UnavailableError{Status: 408},
			domain.Attempt{Outcome: domain.AttemptUnavailable, HTTPStatus: 408}},
		{"an answer that could not be used", &providerclient.UnavailableError{Status: 200, Err: errors.New("unreadable response: no id")},
			domain.Attempt{Outcome: domain.AttemptUnavailable, HTTPStatus: 200, ErrorCode: "bad_response"}},
		{"the client's own timeout", &providerclient.UnavailableError{Err: &url.Error{Op: "Post", URL: "http://sms", Err: context.DeadlineExceeded}},
			domain.Attempt{Outcome: domain.AttemptTimeout}},
		{"a timeout while reading the answer", &providerclient.UnavailableError{Status: 200, Err: &net.DNSError{Err: "i/o timeout", IsTimeout: true}},
			domain.Attempt{Outcome: domain.AttemptTimeout, HTTPStatus: 200}},
		{"a refused connection", &providerclient.UnavailableError{Err: &url.Error{Op: "Post", URL: "http://sms", Err: refused}},
			domain.Attempt{Outcome: domain.AttemptNetwork}},
		{"a call cut short by the job's own cancellation", &providerclient.UnavailableError{Err: &url.Error{Op: "Post", URL: "http://sms", Err: context.Canceled}},
			domain.Attempt{Outcome: domain.AttemptNetwork, ErrorCode: "canceled"}},
		{"an error nobody expected", errors.New("boom"),
			domain.Attempt{Outcome: domain.AttemptNetwork, ErrorCode: "unexpected"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, withOptions(func(_ *fixture, o *sender.Options) {
				o.Senders[domain.ChannelSMS] = &errSender{err: tc.err}
			}))
			m := f.queued(1, domain.ChannelSMS)

			if err := f.work(m, 1); err == nil {
				t.Fatal("Work = nil, want an error River retries")
			}

			tc.want.Number, tc.want.StartedAt = 1, epoch
			if diff := cmp.Diff([]domain.Attempt{tc.want}, f.attempts(m)); diff != "" {
				t.Errorf("attempts (-want +got):\n%s", diff)
			}
			if got := f.get(m.ID); got.State != domain.StateQueued {
				t.Errorf("state = %s, want queued", got.State)
			}
		})
	}
}

// A cancelled job context (a shutdown) must not lose the record: the call was
// made, and the retry's replay will be read against it.
func TestAttempts_AShutdownDuringTheCallStillRecordsIt(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	f.sms.onSend = func(context.Context, string) { cancel() }
	f.sms.plan = func(int, string) step { return step{kind: unavailable} }
	m := f.queued(1, domain.ChannelSMS)

	if err := f.worker.Work(ctx, jobFor(m, 1)); !errors.Is(err, context.Canceled) {
		t.Fatalf("Work = %v, want the cancellation", err)
	}

	got := f.attempts(m)
	if len(got) != 1 || got[0].Outcome != domain.AttemptUnavailable {
		t.Errorf("attempts = %+v, want the 503 recorded", got)
	}
}

// On the last River attempt the message fails instead of waiting, and the
// attempt that ended it is part of the same write.
func TestAttempts_TheCallThatEndsTheMessageIsRecordedWithTheFailure(t *testing.T) {
	f := newFixture(t)
	f.sms.plan = func(int, string) step { return step{kind: unavailable} }
	m := f.queued(1, domain.ChannelSMS)

	if err := f.work(m, 6); err == nil {
		t.Fatal("Work = nil on the last attempt, want the error that makes River discard the job")
	}

	if got := f.get(m.ID); got.State != domain.StateFailed || got.ErrorCode != sender.CodeProviderUnavailable {
		t.Fatalf("message = %s / %q, want failed / provider_unavailable", got.State, got.ErrorCode)
	}
	want := []domain.Attempt{{Number: 1, Outcome: domain.AttemptUnavailable, HTTPStatus: 503, StartedAt: epoch}}
	if diff := cmp.Diff(want, f.attempts(m)); diff != "" {
		t.Errorf("attempts (-want +got):\n%s", diff)
	}
}

// A message that was left sending by a crash has used an attempt without a
// record of its answer; the next call is attempt 2 and the gap says so.
func TestAttempts_TheNumberFollowsTheMessageAttemptCounterAfterACrash(t *testing.T) {
	f := newFixture(t)
	m := f.queued(1, domain.ChannelEmail)
	f.setSendingWithAttempts(m.ID, 1)

	if err := f.work(m, 2); err != nil {
		t.Fatalf("Work: %v", err)
	}

	got := f.attempts(m)
	if len(got) != 1 || got[0].Number != 2 || got[0].Outcome != domain.AttemptAccepted {
		t.Errorf("attempts = %+v, want one accepted row numbered 2", got)
	}
}

// A delivery report that finishes the message during the call wins the state,
// and the acceptance is still on record: it did happen.
func TestAttempts_ADeliveryReportDuringTheCallDoesNotEraseTheAttempt(t *testing.T) {
	f := newFixture(t)
	m := f.queued(1, domain.ChannelSMS)
	f.sms.onSend = func(ctx context.Context, _ string) {
		if _, err := f.store.TransitionMessage(ctx, m.ID, domain.StateDelivered, domain.ActorCallback, domain.MessagePatch{}); err != nil {
			t.Error(err)
		}
	}

	if err := f.work(m, 1); err != nil {
		t.Fatalf("Work: %v", err)
	}

	if got := f.get(m.ID); got.State != domain.StateDelivered {
		t.Fatalf("state = %s, want delivered", got.State)
	}
	got := f.attempts(m)
	if len(got) != 1 || got[0].Outcome != domain.AttemptAccepted {
		t.Errorf("attempts = %+v, want the acceptance on record", got)
	}
}

// Nothing was sent on these paths, so nothing is recorded as an attempt.
func TestAttempts_PathsThatSendNothingWriteNoRow(t *testing.T) {
	tests := []struct {
		name  string
		setup func(f *fixture) domain.Message
		opts  []fixtureOpt
		jobAt int
	}{
		{"a message already past sending", func(f *fixture) domain.Message {
			return f.add(f.message(1, domain.ChannelSMS, domain.StateDelivered, map[string]string{"first_name": "Elif"}))
		}, nil, 1},
		{"consent revoked", func(f *fixture) domain.Message {
			m := f.queued(1, domain.ChannelSMS)
			f.crm.revoke(m.CustomerID)
			return m
		}, nil, 1},
		{"consent could not be checked", func(f *fixture) domain.Message {
			f.crm.setErr(errors.New("crm is down"))
			return f.queued(1, domain.ChannelSMS)
		}, nil, 1},
		{"the tries are used up", func(f *fixture) domain.Message {
			m := f.queued(1, domain.ChannelSMS)
			f.setAttempts(m.ID, 30)
			return f.get(m.ID)
		}, nil, 1},
		{"the text is too long once rendered", func(f *fixture) domain.Message {
			return f.add(f.message(1, domain.ChannelSMS, domain.StateQueued, map[string]string{"first_name": strings.Repeat("a", 200)}))
		}, nil, 1},
		{"the pacer holds the message back", func(f *fixture) domain.Message {
			f.worker = f.build(func(f *fixture, o *sender.Options) { o.Pacer = &fakePacer{snooze: time.Second} })
			return f.queued(1, domain.ChannelSMS)
		}, nil, 1},
		{"the pacer is unavailable", func(f *fixture) domain.Message {
			f.worker = f.build(func(f *fixture, o *sender.Options) { o.Pacer = &fakePacer{err: errors.New("pacer down")} })
			return f.queued(1, domain.ChannelSMS)
		}, nil, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, tc.opts...)
			m := tc.setup(f)

			_ = f.work(m, tc.jobAt)

			if got := f.attempts(m); len(got) != 0 {
				t.Errorf("attempts = %+v, want none: nothing was sent", got)
			}
			if n := f.sms.callCount(); n != 0 {
				t.Errorf("provider calls = %d, want 0", n)
			}
		})
	}
}

var _ = uuid.Nil
