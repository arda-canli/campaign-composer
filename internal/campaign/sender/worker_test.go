package sender_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/riverqueue/river"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/sender"
	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/retry"
	"github.com/arda-canli/campaign-composer/internal/providerclient"
)

// Acceptance #1.
func TestWork_HappyPath(t *testing.T) {
	tests := []struct {
		name     string
		channel  domain.Channel
		vars     map[string]string
		wantReq  contract.SendRequest
		wantMask string
		rawAddr  string
	}{
		{
			name: "sms", channel: domain.ChannelSMS, vars: map[string]string{"first_name": "Elif"},
			wantReq: contract.SendRequest{
				To: rawPhone, Body: "Selam Elif, sepetindeki ürünler seni bekliyor: %30 indirim!",
				Tags: map[string]string{"campaign_id": "01900000-0000-7000-8000-000000000001"},
			},
			wantMask: "+90555*****67", rawAddr: rawPhone,
		},
		{
			name: "email", channel: domain.ChannelEmail, vars: map[string]string{"first_name": "Elif"},
			wantReq: contract.SendRequest{
				To: rawEmail, Subject: "Elif, sepetinde %30 indirim seni bekliyor", Text: "Merhaba Elif,\n\nSepetindeki ürünlere %30 indirim.",
				Tags: map[string]string{"campaign_id": "01900000-0000-7000-8000-000000000001"},
			},
			wantMask: "e***@example.com", rawAddr: rawEmail,
		},
		{
			name: "sms with no first name falls back", channel: domain.ChannelSMS, vars: map[string]string{"first_name": ""},
			wantReq: contract.SendRequest{
				To: rawPhone, Body: "Selam Merhaba, sepetindeki ürünler seni bekliyor: %30 indirim!",
				Tags: map[string]string{"campaign_id": "01900000-0000-7000-8000-000000000001"},
			},
			wantMask: "+90555*****67", rawAddr: rawPhone,
		},
		{
			name: "email with no vars at all falls back", channel: domain.ChannelEmail, vars: nil,
			wantReq: contract.SendRequest{
				To: rawEmail, Subject: "Merhaba, sepetinde %30 indirim seni bekliyor", Text: "Merhaba Merhaba,\n\nSepetindeki ürünlere %30 indirim.",
				Tags: map[string]string{"campaign_id": "01900000-0000-7000-8000-000000000001"},
			},
			wantMask: "e***@example.com", rawAddr: rawEmail,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			m := f.add(f.message(1, tc.channel, domain.StateQueued, tc.vars))

			err := f.work(m, 1)

			if err != nil {
				t.Fatalf("Work: %v", err)
			}
			calls := f.provider(tc.channel).callLog()
			if len(calls) != 1 {
				t.Fatalf("provider calls = %d, want 1", len(calls))
			}
			if calls[0].key != m.ID.String() {
				t.Errorf("Idempotency-Key = %s, want the message id %s", calls[0].key, m.ID)
			}
			if diff := cmp.Diff(tc.wantReq, calls[0].req); diff != "" {
				t.Errorf("request (-want +got):\n%s", diff)
			}
			other := f.provider(domain.ChannelSMS)
			if tc.channel == domain.ChannelSMS {
				other = f.provider(domain.ChannelEmail)
			}
			if other.callCount() != 0 {
				t.Error("the other channel's service was called")
			}

			got := f.get(m.ID)
			if got.State != domain.StateAccepted || got.Attempts != 1 {
				t.Errorf("state = %s, attempts = %d; want accepted, 1", got.State, got.Attempts)
			}
			if got.ProviderMessageID != string(tc.channel)+"_1" {
				t.Errorf("provider message id = %q", got.ProviderMessageID)
			}
			if got.AcceptedAt == nil || !got.AcceptedAt.Equal(epoch.Add(time.Second)) {
				t.Errorf("accepted_at = %v, want the provider's %v", got.AcceptedAt, epoch.Add(time.Second))
			}
			if got.ErrorCode != "" {
				t.Errorf("error_code = %q, want none", got.ErrorCode)
			}
			if n := f.jobs(tc.channel, "accepted"); n != 1 {
				t.Errorf("sender_jobs_total{accepted} = %v, want 1", n)
			}

			lines := f.logs.withOutcome(t, "accepted")
			if len(lines) != 1 {
				t.Fatalf("log lines for the outcome = %d, want 1:\n%s", len(lines), f.logs)
			}
			rec := lines[0]
			if rec["campaign_id"] != f.campaign.ID.String() || rec["message_id"] != m.ID.String() || rec["channel"] != string(tc.channel) {
				t.Errorf("log line lacks ids: %v", rec)
			}
			if rec["attempt"] != float64(1) || rec["job_attempt"] != float64(1) {
				t.Errorf("attempt = %v, job_attempt = %v; want 1 and 1", rec["attempt"], rec["job_attempt"])
			}
			if rec["to"] != tc.wantMask {
				t.Errorf("logged address = %v, want the masked %s", rec["to"], tc.wantMask)
			}
			if strings.Contains(f.logs.String(), tc.rawAddr) {
				t.Errorf("a raw address reached the logs:\n%s", f.logs)
			}
		})
	}
}

// Acceptance #2.
func TestWork_AMessageAlreadyPastSendingIsNotSentAgain(t *testing.T) {
	for _, state := range []domain.MessageState{
		domain.StateAccepted, domain.StateDelivered, domain.StateUndelivered, domain.StateFailed, domain.StateSkipped,
	} {
		t.Run(string(state), func(t *testing.T) {
			f := newFixture(t)
			m := f.add(f.message(1, domain.ChannelSMS, state, map[string]string{"first_name": "Elif"}))

			err := f.work(m, 1)

			if err != nil {
				t.Fatalf("Work = %v, want nil", err)
			}
			if f.sms.callCount() != 0 {
				t.Error("the provider was called for a message already past sending")
			}
			if f.crm.callCount() != 0 {
				t.Error("consent was checked for a message already past sending")
			}
			if got := f.get(m.ID); got.State != state || got.Attempts != 0 {
				t.Errorf("message changed to %s with %d attempts", got.State, got.Attempts)
			}
			if f.jobs(domain.ChannelSMS, "already_done") != 1 {
				t.Error("outcome already_done was not counted")
			}
		})
	}
}

// Acceptance #3.
func TestWork_ConsentRevokedSkipsTheMessageWithoutSending(t *testing.T) {
	tests := []struct {
		name         string
		prepare      func(f *fixture, m domain.Message)
		wantAttempts int
	}{
		{"from queued", func(*fixture, domain.Message) {}, 0},
		{"from sending, after a crashed attempt", func(f *fixture, m domain.Message) { f.setSendingWithAttempts(m.ID, 1) }, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			m := f.queued(1, domain.ChannelEmail)
			tc.prepare(f, m)
			f.crm.revoke(m.CustomerID)

			err := f.work(m, 1)

			if err != nil {
				t.Fatalf("Work = %v, want nil", err)
			}
			if f.email.callCount() != 0 {
				t.Error("an email was sent to a customer who revoked consent")
			}
			got := f.get(m.ID)
			if got.State != domain.StateSkipped || got.ErrorCode != "consent_revoked" {
				t.Errorf("state = %s, error_code = %q; want skipped, consent_revoked", got.State, got.ErrorCode)
			}
			if got.Attempts != tc.wantAttempts {
				t.Errorf("attempts = %d, want %d: a skipped message must not use an attempt", got.Attempts, tc.wantAttempts)
			}
			if got.FinishedAt == nil {
				t.Error("finished_at not set")
			}
			if f.jobs(domain.ChannelEmail, "skipped_consent") != 1 {
				t.Error("outcome skipped_consent was not counted")
			}
		})
	}
}

func TestWork_AsksTheConsentCheckAboutTheRightCustomerAndChannel(t *testing.T) {
	f := newFixture(t)
	m := f.queued(7, domain.ChannelEmail)

	if err := f.work(m, 1); err != nil {
		t.Fatal(err)
	}

	if len(f.crm.calls) != 1 || f.crm.calls[0].channel != "email" || len(f.crm.calls[0].ids) != 1 || f.crm.calls[0].ids[0] != customerID(7) {
		t.Errorf("consent calls = %+v, want one for email and customer 7", f.crm.calls)
	}
}

// Acceptance #4.
func TestWork_WhenCRMIsDownTheJobFailsClosedAndRetries(t *testing.T) {
	f := newFixture(t)
	m := f.queued(1, domain.ChannelSMS)
	boom := errors.New("crm unreachable")
	f.crm.setErr(boom)

	err := f.work(m, 1)

	if !errors.Is(err, boom) {
		t.Fatalf("Work = %v, want the consent error, so River retries", err)
	}
	assertRetryable(t, err)
	if f.sms.callCount() != 0 {
		t.Error("a message was sent without a consent answer")
	}
	if got := f.get(m.ID); got.State != domain.StateQueued || got.Attempts != 0 {
		t.Errorf("state = %s, attempts = %d; want the message untouched", got.State, got.Attempts)
	}
	if f.jobs(domain.ChannelSMS, "unavailable") != 1 {
		t.Error("outcome unavailable was not counted")
	}
}

func TestWork_WhenCRMStaysDownOnTheLastAttemptTheMessageFailsInsteadOfWaitingForever(t *testing.T) {
	f := newFixture(t)
	m := f.queued(1, domain.ChannelSMS)
	f.crm.setErr(errors.New("crm unreachable"))

	err := f.work(m, 6)

	if err == nil {
		t.Fatal("Work = nil; River must see the error to discard the job")
	}
	got := f.get(m.ID)
	if got.State != domain.StateFailed || got.ErrorCode != "consent_unavailable" {
		t.Errorf("state = %s, error_code = %q; want failed, consent_unavailable", got.State, got.ErrorCode)
	}
	if f.sms.callCount() != 0 {
		t.Error("a message was sent without a consent answer")
	}
	if f.jobs(domain.ChannelSMS, "failed_final") != 1 {
		t.Error("outcome failed_final was not counted")
	}
}

// Acceptance #5: the ack for an accepted message is lost.
func TestWork_ALostAckIsRetriedWithTheSameKeyAndAcceptedOnce(t *testing.T) {
	f := newFixture(t)
	f.sms.plan = newFakeProvider("x", step{kind: acceptThenUnavailable}).plan
	m := f.queued(1, domain.ChannelSMS)

	err1 := f.work(m, 1)

	if err1 == nil {
		t.Fatal("first attempt returned nil although the answer was lost")
	}
	assertRetryable(t, err1)
	if got := f.get(m.ID); got.State != domain.StateQueued || got.Attempts != 1 {
		t.Errorf("after the lost ack: state = %s, attempts = %d; want queued, 1", got.State, got.Attempts)
	}

	err2 := f.work(m, 2)

	if err2 != nil {
		t.Fatalf("second attempt: %v", err2)
	}
	got := f.get(m.ID)
	if got.State != domain.StateAccepted || got.Attempts != 2 {
		t.Errorf("state = %s, attempts = %d; want accepted, 2", got.State, got.Attempts)
	}
	calls := f.sms.callLog()
	if len(calls) != 2 || calls[0].key != calls[1].key || calls[0].key != m.ID.String() {
		t.Errorf("calls = %+v, want two with the message id as key", calls)
	}
	if n := f.sms.acceptancesOf(m.ID.String()); n != 1 {
		t.Errorf("the provider accepted the key %d times, want exactly 1", n)
	}
	if got.ProviderMessageID != "sms_1" {
		t.Errorf("provider message id = %q, want the replayed sms_1", got.ProviderMessageID)
	}
	if f.jobs(domain.ChannelSMS, "replayed") != 1 || f.jobs(domain.ChannelSMS, "unavailable") != 1 {
		t.Errorf("outcomes: replayed = %v, unavailable = %v; want 1 and 1", f.jobs(domain.ChannelSMS, "replayed"), f.jobs(domain.ChannelSMS, "unavailable"))
	}
}

// Acceptance #6.
func TestWork_AMessageLeftInSendingByACrashIsSentWithTheSameKey(t *testing.T) {
	f := newFixture(t)
	m := f.queued(1, domain.ChannelEmail)
	f.setSendingWithAttempts(m.ID, 1)

	err := f.work(m, 2)

	if err != nil {
		t.Fatalf("Work: %v", err)
	}
	calls := f.email.callLog()
	if len(calls) != 1 || calls[0].key != m.ID.String() {
		t.Fatalf("calls = %+v, want one with the message id as key", calls)
	}
	if got := f.get(m.ID); got.State != domain.StateAccepted || got.Attempts != 2 {
		t.Errorf("state = %s, attempts = %d; want accepted, 2", got.State, got.Attempts)
	}
}

// Acceptance #7.
func TestWork_RateLimitedPutsTheMessageBackAndSnoozes(t *testing.T) {
	const floor = 250 * time.Millisecond
	tests := []struct {
		name       string
		retryAfter time.Duration
		wantBase   time.Duration
	}{
		{"retry-after 2s", 2 * time.Second, 2 * time.Second},
		{"retry-after 0 still waits the floor", 0, floor},
		{"a tiny retry-after is raised to the floor", 10 * time.Millisecond, floor},
		{"the longest the client reports", time.Minute, time.Minute},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.sms.plan = newFakeProvider("x", step{kind: rateLimited, retryAfter: tc.retryAfter}).plan
			m := f.queued(1, domain.ChannelSMS)

			err := f.work(m, 1)

			var snooze *river.JobSnoozeError
			if !errors.As(err, &snooze) {
				t.Fatalf("Work = %v, want a snooze", err)
			}
			// Jitter is half a draw of up to half the base, and spreads the herd
			// that a pause would otherwise release together.
			if snooze.Duration < tc.wantBase || snooze.Duration >= tc.wantBase+tc.wantBase/2 {
				t.Errorf("snooze = %s, want [%s, %s)", snooze.Duration, tc.wantBase, tc.wantBase+tc.wantBase/2)
			}
			got := f.get(m.ID)
			if got.State != domain.StateQueued || got.Attempts != 1 {
				t.Errorf("state = %s, attempts = %d; want queued, 1 (the call counts towards MaxTries)", got.State, got.Attempts)
			}
			if f.jobs(domain.ChannelSMS, "rate_limited") != 1 {
				t.Error("outcome rate_limited was not counted")
			}
		})
	}
}

func TestWork_RateLimitJitterUsesTheInjectedRandomness(t *testing.T) {
	for _, tc := range []struct {
		name string
		draw float64
		want time.Duration
	}{
		{"no jitter", 0, 4 * time.Second},
		{"the middle", 0.5, 5 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, withOptions(func(_ *fixture, o *sender.Options) {
				o.Retry.Rand = func() float64 { return tc.draw }
			}))
			f.sms.plan = newFakeProvider("x", step{kind: rateLimited, retryAfter: 4 * time.Second}).plan
			m := f.queued(1, domain.ChannelSMS)

			err := f.work(m, 1)

			var snooze *river.JobSnoozeError
			if !errors.As(err, &snooze) || snooze.Duration != tc.want {
				t.Errorf("Work = %v, want a snooze of %s", err, tc.want)
			}
		})
	}
}

func TestWork_ManyRateLimitedAttemptsEndInFailureAtMaxTries(t *testing.T) {
	// A snooze does not use up a River attempt, so only MaxTries bounds a
	// provider that answers 429 for ever.
	f := newFixture(t, withOptions(func(_ *fixture, o *sender.Options) { o.MaxTries = 3 }))
	f.sms.plan = func(int, string) step { return step{kind: rateLimited, retryAfter: time.Second} }
	m := f.queued(1, domain.ChannelSMS)

	for i := 1; i <= 3; i++ {
		var snooze *river.JobSnoozeError
		if err := f.work(m, 1); !errors.As(err, &snooze) {
			t.Fatalf("call %d: Work = %v, want a snooze", i, err)
		}
	}
	err := f.work(m, 1)

	if err != nil {
		t.Fatalf("Work = %v, want nil once the message has failed", err)
	}
	if got := f.get(m.ID); got.State != domain.StateFailed || got.ErrorCode != "too_many_tries" {
		t.Errorf("state = %s, error_code = %q; want failed, too_many_tries", got.State, got.ErrorCode)
	}
	if n := f.sms.callCount(); n != 3 {
		t.Errorf("provider calls = %d, want 3 (none after the limit)", n)
	}
}

// Acceptance #8.
func TestWork_ARejectedMessageFailsAndTheJobIsCancelled(t *testing.T) {
	longDetail := "The number " + rawPhone + " is not a valid phone number. " + strings.Repeat("x", 600)
	tests := []struct {
		name       string
		step       step
		wantCode   string
		wantDetail int
	}{
		{"a contract code", step{kind: rejected, status: 422, code: contract.CodeInvalidRecipient, detail: longDetail}, "invalid_recipient", 512},
		{"no code falls back to the status", step{kind: rejected, status: 403, detail: "nope"}, "http_403", 4},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.sms.plan = newFakeProvider("x", tc.step).plan
			m := f.queued(1, domain.ChannelSMS)

			err := f.work(m, 1)

			var cancelled *river.JobCancelError
			if !errors.As(err, &cancelled) {
				t.Fatalf("Work = %v, want a cancelled job", err)
			}
			got := f.get(m.ID)
			if got.State != domain.StateFailed || got.ErrorCode != tc.wantCode {
				t.Errorf("state = %s, error_code = %q; want failed, %q", got.State, got.ErrorCode, tc.wantCode)
			}
			if len(got.ErrorDetail) != tc.wantDetail {
				t.Errorf("error_detail is %d bytes, want %d", len(got.ErrorDetail), tc.wantDetail)
			}
			if !utf8.ValidString(got.ErrorDetail) {
				t.Error("error_detail was cut in the middle of a character")
			}
			// Nothing about the address or the provider's text may reach the logs
			// or the error River stores and logs.
			if strings.Contains(f.logs.String(), rawPhone) || strings.Contains(err.Error(), rawPhone) {
				t.Errorf("a raw address leaked:\nlogs: %s\nerr: %v", f.logs, err)
			}
			if f.jobs(domain.ChannelSMS, "rejected") != 1 {
				t.Error("outcome rejected was not counted")
			}

			// The same job coming back (a rescue, a manual retry) finds a finished message.
			if err := f.work(m, 2); err != nil {
				t.Errorf("second Work = %v, want nil", err)
			}
			if n := f.sms.callCount(); n != 1 {
				t.Errorf("provider calls = %d, want 1: a rejected message must never be sent again", n)
			}
		})
	}
}

func TestWork_ADetailCutMidCharacterStaysValidUTF8(t *testing.T) {
	// 511 ASCII bytes then a two-byte letter: a cut at 512 bytes would split it.
	detail := strings.Repeat("a", 511) + "ş"
	f := newFixture(t)
	f.sms.plan = newFakeProvider("x", step{kind: rejected, status: 422, code: "bad", detail: detail}).plan
	m := f.queued(1, domain.ChannelSMS)

	_ = f.work(m, 1)

	got := f.get(m.ID)
	if !utf8.ValidString(got.ErrorDetail) || len(got.ErrorDetail) > 512 {
		t.Errorf("error_detail = %d bytes, valid = %v", len(got.ErrorDetail), utf8.ValidString(got.ErrorDetail))
	}
}

// Acceptance #9.
func TestWork_AServerErrorRequeuesAndRetriesWithTheRetryPolicy(t *testing.T) {
	for attempt := 1; attempt <= 5; attempt++ {
		t.Run("attempt "+string(rune('0'+attempt)), func(t *testing.T) {
			f := newFixture(t)
			f.sms.plan = newFakeProvider("x", step{kind: unavailable}).plan
			m := f.queued(1, domain.ChannelSMS)

			err := f.work(m, attempt)

			if err == nil {
				t.Fatal("Work = nil, want the provider error so River retries")
			}
			assertRetryable(t, err)
			var unavail *providerclient.UnavailableError
			if !errors.As(err, &unavail) {
				t.Errorf("err = %v, want it to carry the provider's UnavailableError", err)
			}
			got := f.get(m.ID)
			if got.State != domain.StateQueued || got.Attempts != 1 {
				t.Errorf("state = %s, attempts = %d; want queued, 1", got.State, got.Attempts)
			}
			if f.jobs(domain.ChannelSMS, "unavailable") != 1 {
				t.Error("outcome unavailable was not counted")
			}
		})
	}
}

func TestWork_AnyOtherErrorFromTheProviderCountsAsUnavailable(t *testing.T) {
	for name, cause := range map[string]error{
		"a typed timeout":   &providerclient.UnavailableError{Err: context.DeadlineExceeded},
		"a bare deadline":   context.DeadlineExceeded,
		"something unknown": errors.New("something unexpected"),
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.worker = f.build(func(_ *fixture, o *sender.Options) { o.Senders[domain.ChannelSMS] = &errSender{err: cause} })
			m := f.queued(1, domain.ChannelSMS)

			err := f.work(m, 1)

			if !errors.Is(err, cause) {
				t.Fatalf("Work = %v, want it to wrap %v", err, cause)
			}
			assertRetryable(t, err)
			if got := f.get(m.ID); got.State != domain.StateQueued {
				t.Errorf("state = %s, want queued", got.State)
			}
			if f.jobs(domain.ChannelSMS, "unavailable") != 1 {
				t.Error("outcome unavailable was not counted")
			}
		})
	}
}

func TestWork_TheLastFailedAttemptFailsTheMessageAndLetsRiverDiscardTheJob(t *testing.T) {
	f := newFixture(t)
	f.sms.plan = newFakeProvider("x", step{kind: unavailable}).plan
	m := f.queued(1, domain.ChannelSMS)

	err := f.work(m, 6)

	if err == nil {
		t.Fatal("Work = nil; River must see the error to discard the job")
	}
	assertRetryable(t, err) // not a cancel or snooze: River discards it at max attempts
	got := f.get(m.ID)
	if got.State != domain.StateFailed || got.ErrorCode != "provider_unavailable" {
		t.Errorf("state = %s, error_code = %q; want failed, provider_unavailable", got.State, got.ErrorCode)
	}
	if f.jobs(domain.ChannelSMS, "failed_final") != 1 {
		t.Error("outcome failed_final was not counted")
	}
}

// River treats a job as stopped by a shutdown, and gives the attempt back, only
// if the job context was cancelled for it AND the error the worker returns
// wraps context.Canceled (isSoftStopCancelError). Anything else is an
// ordinary failure, and on the last attempt River discards the job: the
// message would be left queued with no job to send it. So when the process is
// shutting down, whatever the provider or crm answered at that instant, the
// returned error must carry the cancellation too.
func TestWork_ShuttingDownReturnsAnErrorRiverTreatsAsInterruptedNotFailed(t *testing.T) {
	for _, attempt := range []int{1, 6} {
		t.Run("provider answers 503 as the context is cancelled, attempt "+string(rune('0'+attempt)), func(t *testing.T) {
			f := newFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			// A real 503 that carries no cancellation of its own.
			f.sms.onSend = func(context.Context, string) { cancel() }
			f.sms.plan = func(int, string) step { return step{kind: unavailable} }
			m := f.queued(1, domain.ChannelSMS)

			err := f.worker.Work(ctx, jobFor(m, attempt))

			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Work = %v, want an error that wraps context.Canceled so River interrupts the job", err)
			}
			var unavail *providerclient.UnavailableError
			if !errors.As(err, &unavail) {
				t.Errorf("Work = %v, want the provider's own error kept in the chain", err)
			}
			if got := f.get(m.ID); got.State != domain.StateQueued {
				t.Errorf("state = %s, want queued: the message can still be sent", got.State)
			}
		})

		t.Run("crm answers an error as the context is cancelled, attempt "+string(rune('0'+attempt)), func(t *testing.T) {
			f := newFixture(t)
			ctx := &flipCtx{Context: t.Context()}
			f.crm.setErr(errors.New("crm answered 503"))
			f.crm.onCall = func() { ctx.cancelled.Store(true) }
			m := f.queued(1, domain.ChannelSMS)

			err := f.worker.Work(ctx, jobFor(m, attempt))

			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Work = %v, want an error that wraps context.Canceled so River interrupts the job", err)
			}
			if f.sms.callCount() != 0 {
				t.Error("a message was sent without a consent answer")
			}
			if got := f.get(m.ID); got.State != domain.StateQueued {
				t.Errorf("state = %s, want queued", got.State)
			}
		})
	}
}

func TestWork_NextRetryIsThePolicyDelayFromTheInjectedClock(t *testing.T) {
	f := newFixture(t)
	policy := testPolicy()
	want := map[int]time.Duration{ // Rand is 0.5: half the exponential value, capped at 60s first
		1: 500 * time.Millisecond, 2: time.Second, 3: 2 * time.Second, 4: 4 * time.Second, 5: 8 * time.Second, 6: 16 * time.Second,
		7: 30 * time.Second, 12: 30 * time.Second, 30: 30 * time.Second,
	}
	for attempt, wantDelay := range want {
		job := jobFor(domain.Message{ID: uuid.New(), Channel: domain.ChannelSMS}, attempt)

		got := f.worker.NextRetry(job)

		if delay := got.Sub(epoch); delay != wantDelay || delay != policy.Delay(attempt) {
			t.Errorf("attempt %d: delay = %s, want %s", attempt, delay, wantDelay)
		}
		if got.Sub(epoch) > time.Minute {
			t.Errorf("attempt %d: delay %s is over the 60s cap", attempt, got.Sub(epoch))
		}
	}
	f.clock.Advance(time.Hour)
	if got := f.worker.NextRetry(jobFor(domain.Message{Channel: domain.ChannelSMS}, 1)); !got.Equal(epoch.Add(time.Hour + 500*time.Millisecond)) {
		t.Errorf("NextRetry = %v, want it measured from the injected clock", got)
	}
}

func TestNewWorker_DefaultsTheRetryPolicy(t *testing.T) {
	f := newFixture(t)
	w := f.build(func(_ *fixture, o *sender.Options) { o.Retry = retry.Policy{Rand: half} })

	got := w.NextRetry(jobFor(domain.Message{Channel: domain.ChannelSMS}, 3))

	// Base 1s, x2, cap 60s, full jitter: attempt 3 is 4s before jitter, 2s at a draw of 0.5.
	if want := epoch.Add(2 * time.Second); !got.Equal(want) {
		t.Errorf("NextRetry = %v, want %v", got, want)
	}
}

// Acceptance #10.
func TestWork_AMessageThatHitMaxTriesFailsWithoutACall(t *testing.T) {
	f := newFixture(t)
	m := f.queued(1, domain.ChannelSMS)
	f.setAttempts(m.ID, 30)

	err := f.work(m, 1)

	if err != nil {
		t.Fatalf("Work = %v, want nil", err)
	}
	if f.sms.callCount() != 0 {
		t.Error("the provider was called for a message past MaxTries")
	}
	got := f.get(m.ID)
	if got.State != domain.StateFailed || got.ErrorCode != "too_many_tries" || got.Attempts != 30 {
		t.Errorf("state = %s, error_code = %q, attempts = %d; want failed, too_many_tries, 30", got.State, got.ErrorCode, got.Attempts)
	}
	if f.jobs(domain.ChannelSMS, "failed_final") != 1 {
		t.Error("outcome failed_final was not counted")
	}
}

func TestWork_OneTryBelowMaxTriesStillSends(t *testing.T) {
	f := newFixture(t)
	m := f.queued(1, domain.ChannelSMS)
	f.setAttempts(m.ID, 29)

	if err := f.work(m, 1); err != nil {
		t.Fatal(err)
	}

	if got := f.get(m.ID); got.State != domain.StateAccepted || got.Attempts != 30 {
		t.Errorf("state = %s, attempts = %d; want accepted, 30", got.State, got.Attempts)
	}
}

func TestWork_ConsentIsCheckedBeforeMaxTriesSoARevokedMessageIsSkippedNotFailed(t *testing.T) {
	f := newFixture(t)
	m := f.queued(1, domain.ChannelSMS)
	f.setAttempts(m.ID, 30)
	f.crm.revoke(m.CustomerID)

	if err := f.work(m, 1); err != nil {
		t.Fatal(err)
	}

	if got := f.get(m.ID); got.State != domain.StateSkipped {
		t.Errorf("state = %s, want skipped", got.State)
	}
}

// Acceptance #11.
func TestWork_ADeliveryReportThatArrivesDuringTheSendIsNotOverwritten(t *testing.T) {
	f := newFixture(t)
	m := f.queued(1, domain.ChannelSMS)
	f.sms.onSend = func(ctx context.Context, _ string) {
		// The callback for this very message lands before the worker has
		// recorded the 202.
		if _, err := f.store.TransitionMessage(ctx, m.ID, domain.StateDelivered, domain.ActorCallback, domain.MessagePatch{}); err != nil {
			t.Error(err)
		}
	}

	err := f.work(m, 1)

	if err != nil {
		t.Fatalf("Work = %v, want nil", err)
	}
	if got := f.get(m.ID); got.State != domain.StateDelivered {
		t.Errorf("state = %s, want delivered: terminal states are immutable", got.State)
	}
	if f.jobs(domain.ChannelSMS, "accepted") != 1 {
		t.Error("the send itself was an acceptance and should be counted")
	}
}

func TestWork_ADeliveryReportBetweenTheCheckAndTheMoveToSendingEndsTheJob(t *testing.T) {
	f := newFixture(t)
	m := f.queued(1, domain.ChannelSMS)
	hs := &hookStore{Store: f.store}
	hs.before = func(ctx context.Context, id uuid.UUID, to domain.MessageState) {
		if to == domain.StateSending {
			if _, err := f.store.TransitionMessage(ctx, id, domain.StateDelivered, domain.ActorCallback, domain.MessagePatch{}); err != nil {
				t.Error(err)
			}
		}
	}
	f.worker = f.build(func(_ *fixture, o *sender.Options) { o.Store = hs })

	err := f.work(m, 1)

	if err != nil {
		t.Fatalf("Work = %v, want nil", err)
	}
	if f.sms.callCount() != 0 {
		t.Error("the provider was called for a message that had already finished")
	}
	if got := f.get(m.ID); got.State != domain.StateDelivered {
		t.Errorf("state = %s, want delivered", got.State)
	}
}

func TestWork_TheAcceptanceIsRecordedEvenIfTheJobsContextEndedMeanwhile(t *testing.T) {
	// A shutdown or a job timeout can cancel the context while the provider
	// has already said yes. The message must still become accepted: the retry
	// would be harmless (same key) but the report would lag for no reason.
	f := newFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	m := f.queued(1, domain.ChannelEmail)
	f.email.onSend = func(context.Context, string) { cancel() }

	err := f.worker.Work(ctx, jobFor(m, 1))

	if err != nil {
		t.Fatalf("Work = %v, want nil", err)
	}
	if got := f.get(m.ID); got.State != domain.StateAccepted {
		t.Errorf("state = %s, want accepted", got.State)
	}
}

// Acceptance #12.
func TestWork_ARenderedTextOverTheLimitFailsWithoutACall(t *testing.T) {
	long := strings.Repeat("Ş", 200)
	tests := []struct {
		name    string
		channel domain.Channel
	}{
		{"sms body over 160", domain.ChannelSMS},
		{"email subject over 80", domain.ChannelEmail},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			m := f.add(f.message(1, tc.channel, domain.StateQueued, map[string]string{"first_name": long}))

			err := f.work(m, 1)

			var cancelled *river.JobCancelError
			if !errors.As(err, &cancelled) {
				t.Fatalf("Work = %v, want a cancelled job: this is a defect upstream, not a retry", err)
			}
			if f.provider(tc.channel).callCount() != 0 {
				t.Error("an over-long message was sent")
			}
			got := f.get(m.ID)
			if got.State != domain.StateFailed || got.ErrorCode != "too_long_after_render" {
				t.Errorf("state = %s, error_code = %q; want failed, too_long_after_render", got.State, got.ErrorCode)
			}
			if got.Attempts != 0 {
				t.Errorf("attempts = %d: a message that was never sent must not use one", got.Attempts)
			}
			if f.jobs(tc.channel, "too_long") != 1 {
				t.Error("outcome too_long was not counted")
			}
			if strings.Contains(f.logs.String(), long) {
				t.Error("the over-long text reached the logs")
			}
		})
	}
}

func TestWork_TheLimitsAreInclusive(t *testing.T) {
	// "Selam , sepetindeki ..." is the template; build a name that makes the SMS exactly 160.
	tpl := "A{{first_name}}"
	f := newFixture(t, withCampaignText(tpl, "S{{first_name}}", "B"))
	exact160 := strings.Repeat("ç", 159)
	exact80 := strings.Repeat("ç", 79)

	sms := f.add(f.message(1, domain.ChannelSMS, domain.StateQueued, map[string]string{"first_name": exact160}))
	email := f.add(f.message(2, domain.ChannelEmail, domain.StateQueued, map[string]string{"first_name": exact80}))

	if err := f.work(sms, 1); err != nil {
		t.Fatalf("160 characters: %v", err)
	}
	if err := f.work(email, 1); err != nil {
		t.Fatalf("80 characters: %v", err)
	}
	if f.get(sms.ID).State != domain.StateAccepted || f.get(email.ID).State != domain.StateAccepted {
		t.Error("a message exactly at the limit must be sent")
	}
}

func TestWork_ACampaignWhoseTemplateDoesNotParseFailsItsMessages(t *testing.T) {
	f := newFixture(t, withCampaignText("Selam {{nickname}}", subjectTemplate, bodyTemplate))
	m := f.queued(1, domain.ChannelSMS)

	err := f.work(m, 1)

	var cancelled *river.JobCancelError
	if !errors.As(err, &cancelled) {
		t.Fatalf("Work = %v, want a cancelled job", err)
	}
	got := f.get(m.ID)
	if got.State != domain.StateFailed || got.ErrorCode != "invalid_template" {
		t.Errorf("state = %s, error_code = %q; want failed, invalid_template", got.State, got.ErrorCode)
	}
	if f.sms.callCount() != 0 {
		t.Error("a message was sent from a template that does not parse")
	}
}

func TestWork_AMissingMessageCancelsTheJob(t *testing.T) {
	f := newFixture(t)
	ghost := f.message(1, domain.ChannelSMS, domain.StateQueued, nil) // never inserted

	err := f.work(ghost, 1)

	var cancelled *river.JobCancelError
	if !errors.As(err, &cancelled) {
		t.Fatalf("Work = %v, want a cancelled job", err)
	}
	errs := 0
	for _, rec := range f.logs.records(t) {
		if rec["level"] == "ERROR" {
			errs++
		}
	}
	if errs != 1 {
		t.Errorf("error log lines = %d, want 1", errs)
	}
	if f.jobs(domain.ChannelSMS, "not_found") != 1 {
		t.Error("outcome not_found was not counted")
	}
}

func TestWork_AStoreErrorReturnsForARetry(t *testing.T) {
	f := newFixture(t)
	m := f.queued(1, domain.ChannelSMS)
	boom := errors.New("database is down")
	f.worker = f.build(func(_ *fixture, o *sender.Options) { o.Store = &failingStore{Store: f.store, err: boom} })

	err := f.work(m, 1)

	if !errors.Is(err, boom) {
		t.Fatalf("Work = %v, want the store error", err)
	}
	assertRetryable(t, err)
}

// The pacer seam.
func TestWork_ThePacerRunsAfterTheConsentCheckAndAHeldMessageSnoozes(t *testing.T) {
	pacer := &fakePacer{snooze: 3 * time.Second}
	f := newFixture(t, withOptions(func(_ *fixture, o *sender.Options) { o.Pacer = pacer }))
	m := f.queued(1, domain.ChannelSMS)

	err := f.work(m, 1)

	var snooze *river.JobSnoozeError
	if !errors.As(err, &snooze) || snooze.Duration != 3*time.Second {
		t.Fatalf("Work = %v, want a snooze of 3s", err)
	}
	if f.sms.callCount() != 0 {
		t.Error("a message the pacer held was sent")
	}
	if got := f.get(m.ID); got.State != domain.StateQueued || got.Attempts != 0 {
		t.Errorf("state = %s, attempts = %d; want queued, 0: waiting for a slot is not an attempt", got.State, got.Attempts)
	}
	if f.jobs(domain.ChannelSMS, "snoozed_pacer") != 1 {
		t.Error("outcome snoozed_pacer was not counted")
	}
}

func TestWork_ASkippedOrFinishedMessageNeverTakesAPacerSlot(t *testing.T) {
	pacer := &fakePacer{}
	f := newFixture(t, withOptions(func(_ *fixture, o *sender.Options) { o.Pacer = pacer }))
	revoked := f.queued(1, domain.ChannelSMS)
	f.crm.revoke(revoked.CustomerID)
	done := f.add(f.message(2, domain.ChannelSMS, domain.StateDelivered, nil))
	tooLong := f.add(f.message(3, domain.ChannelSMS, domain.StateQueued, map[string]string{"first_name": strings.Repeat("x", 300)}))
	exhausted := f.queued(4, domain.ChannelSMS)
	f.setAttempts(exhausted.ID, 30)

	for _, m := range []domain.Message{revoked, done, tooLong, exhausted} {
		_ = f.work(m, 1)
	}

	if n := pacer.calls(); n != 0 {
		t.Errorf("the pacer was asked %d times; messages that will not be sent must not consume rate", n)
	}
}

func TestWork_ThePacerSeesTheMessagesChannel(t *testing.T) {
	pacer := &fakePacer{}
	f := newFixture(t, withOptions(func(_ *fixture, o *sender.Options) { o.Pacer = pacer }))
	sms, email := f.queued(1, domain.ChannelSMS), f.queued(2, domain.ChannelEmail)

	_ = f.work(sms, 1)
	_ = f.work(email, 1)

	if len(pacer.channel) != 2 || pacer.channel[0] != domain.ChannelSMS || pacer.channel[1] != domain.ChannelEmail {
		t.Errorf("pacer channels = %v", pacer.channel)
	}
}

func TestWork_APacerErrorIsRetried(t *testing.T) {
	boom := errors.New("pacer table unreachable")
	f := newFixture(t, withOptions(func(_ *fixture, o *sender.Options) { o.Pacer = &fakePacer{err: boom} }))
	m := f.queued(1, domain.ChannelSMS)

	err := f.work(m, 1)

	if !errors.Is(err, boom) {
		t.Fatalf("Work = %v, want the pacer error", err)
	}
	assertRetryable(t, err)
	if f.sms.callCount() != 0 {
		t.Error("a message was sent although the pacer failed")
	}
}

func TestNoPacer_NeverHoldsAMessage(t *testing.T) {
	_, snooze, err := sender.NoPacer{}.Wait(t.Context(), domain.ChannelSMS)

	if snooze != 0 || err != nil {
		t.Errorf("Wait = %s, %v; want 0, nil", snooze, err)
	}
}

func TestWork_ManyJobsOfOneCampaignLoadItsTemplatesOnce(t *testing.T) {
	f := newFixture(t)
	cs := &countingStore{Store: f.store}
	f.worker = f.build(func(_ *fixture, o *sender.Options) { o.Store = cs })
	const n = 40
	msgs := make([]domain.Message, n)
	for i := range msgs {
		msgs[i] = f.queued(i+1, domain.ChannelSMS)
	}

	errs := make(chan error, n)
	for _, m := range msgs {
		go func() { errs <- f.work(m, 1) }()
	}
	for range n {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}

	if got := cs.campaignReads(); got != 1 {
		t.Errorf("GetCampaign calls = %d, want 1: parsed templates are cached per campaign", got)
	}
	if got := f.sms.callCount(); got != n {
		t.Errorf("provider calls = %d, want %d", got, n)
	}
}

func TestNewWorker_RejectsAnIncompleteSetup(t *testing.T) {
	f := newFixture(t)
	tests := map[string]func(o *sender.Options){
		"no store":         func(o *sender.Options) { o.Store = nil },
		"no consent":       func(o *sender.Options) { o.Consent = nil },
		"no sms sender":    func(o *sender.Options) { delete(o.Senders, domain.ChannelSMS) },
		"no email sender":  func(o *sender.Options) { delete(o.Senders, domain.ChannelEmail) },
		"a nil sms sender": func(o *sender.Options) { o.Senders[domain.ChannelSMS] = nil },
		"no senders":       func(o *sender.Options) { o.Senders = nil },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			o := f.options()
			mutate(&o)

			w, err := sender.NewWorker(o)

			if err == nil || w != nil {
				t.Errorf("NewWorker = %v, %v; want an error", w, err)
			}
		})
	}
}

func TestNewWorker_AcceptsTheMinimumAndDefaultsTheRest(t *testing.T) {
	f := newFixture(t)
	o := f.options()
	o.Pacer, o.Clock, o.Log, o.Registerer, o.MaxTries, o.Retry = nil, nil, nil, nil, 0, retry.Policy{}

	if _, err := sender.NewWorker(o); err != nil {
		t.Errorf("a complete setup was refused: %v", err)
	}
}

func TestNewWorker_RefusesToRegisterItsMetricsTwice(t *testing.T) {
	f := newFixture(t)
	taken := f.reg // the fixture's own worker is already registered on it
	o := f.options()
	o.Registerer = taken

	if _, err := sender.NewWorker(o); err == nil {
		t.Error("a second worker on the same registry was accepted")
	}
}
