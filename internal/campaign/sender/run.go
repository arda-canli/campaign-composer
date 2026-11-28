package sender

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"time"
	"unicode/utf8"

	"github.com/riverqueue/river"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/pacer"
	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/logging"
	"github.com/arda-canli/campaign-composer/internal/platform/retry"
	"github.com/arda-canli/campaign-composer/internal/providerclient"
)

// run is one execution of one send job: the message as loaded, and what has
// been learned about it since.
type run struct {
	w   *Worker
	job *river.Job[queue.SendArgs]
	msg domain.Message
	// attempts is the message's attempt count as the database now has it.
	attempts int
	// markedSending is true once this run has moved the message to sending.
	markedSending bool
	// ticket is the breaker's admission of this run; see breaker.go.
	ticket ticket
	log    *slog.Logger
}

func (w *Worker) newRun(job *river.Job[queue.SendArgs], msg domain.Message) *run {
	return &run{
		w: w, job: job, msg: msg, attempts: msg.Attempts,
		// Every line a run logs carries the same identifiers, and the address
		// only ever masked.
		log: w.log.With(
			slog.String("campaign_id", msg.CampaignID.String()),
			slog.String("message_id", msg.ID.String()),
			slog.String("channel", string(msg.Channel)),
			slog.String("to", maskAddress(msg.Channel, msg.Address)),
		),
	}
}

func maskAddress(ch domain.Channel, addr string) string {
	if ch == domain.ChannelSMS {
		return logging.MaskPhone(addr)
	}
	return logging.MaskEmail(addr)
}

// lastAttempt reports whether River will discard the job if this run fails.
func (r *run) lastAttempt() bool { return r.job.Attempt >= r.job.MaxAttempts }

// finish counts the outcome and logs one line for it.
func (r *run) finish(ctx context.Context, level slog.Level, outcome, msg string, attrs ...any) {
	r.w.m.jobs.WithLabelValues(string(r.msg.Channel), outcome).Inc()
	attrs = append([]any{
		slog.String("outcome", outcome),
		slog.Int("attempt", r.attempts),
		slog.Int("job_attempt", r.job.Attempt),
	}, attrs...)
	r.log.Log(ctx, level, msg, attrs...)
}

func (r *run) execute(ctx context.Context) error {
	m := r.msg

	// 1. Dedupe. Only a message still waiting to be sent, or one a crashed
	// attempt left in sending, needs this job. In particular a message that is
	// sending is not skipped here: the Idempotency-Key makes sending it again
	// safe, and skipping it would stall it until a rescue.
	if m.State != domain.StateQueued && m.State != domain.StateSending {
		r.finish(ctx, slog.LevelDebug, outcomeAlreadyDone, "message is already past sending", slog.String("state", string(m.State)))
		return nil
	}

	// 2. Consent. A failed check is not "no": the job retries instead of
	// sending without an answer (fail closed).
	consented, err := r.w.consent.Consented(ctx, m.Channel, m.CustomerID)
	if err != nil {
		return r.retryOrGiveUp(ctx, CodeConsentUnavailable, fmt.Errorf("consent check: %w", err), nil)
	}
	if !consented {
		return r.skip(ctx)
	}

	// 3. Tries. Every provider call counts, so a provider that keeps
	// answering 429 cannot keep one message alive for ever.
	if m.Attempts >= r.w.maxTries {
		return r.failFinally(ctx, outcomeFailedFinal, CodeTooManyTries,
			fmt.Sprintf("gave up after %d tries", m.Attempts), nil)
	}

	// 4. Render. Defence in depth for C1: approval already checked the worst
	// case, but what is sent is the text rendered for this recipient, so that
	// is what is checked.
	req, ok, err := r.render(ctx)
	if !ok {
		return err
	}

	// 5. The outage breaker (D-022). While the service is known to be down,
	// one request at a time probes it and the rest wait, before they take a
	// slot: a slot taken for a request that is then held back is a slot wasted.
	brk := r.w.breakers[m.Channel]
	tk, admitted := brk.admit()
	if !admitted {
		snooze := r.snoozeFor(breakerBasePause)
		r.finish(ctx, slog.LevelDebug, outcomeSnoozedBreaker, "the service is down; another request is probing it", slog.Duration("snooze", snooze))
		return river.JobSnooze(snooze)
	}
	r.ticket = tk
	// Whatever becomes of the run, the probe goes back, or a probe that never
	// reached the service would keep the channel closed.
	defer func() { brk.release(r.ticket) }()

	// 6. Pacing. It comes after every check that can decide not to send, so
	// a message that will not be sent never takes a slot of the channel's rate.
	slot, snooze, err := r.w.pacer.Wait(ctx, m.Channel)
	if err != nil {
		return r.retryOrGiveUp(ctx, CodePacerUnavailable, fmt.Errorf("pacer: %w", err), nil)
	}
	if snooze > 0 {
		r.finish(ctx, slog.LevelDebug, outcomeSnoozedPacer, "held back by the pacer", slog.Duration("snooze", snooze))
		return river.JobSnooze(snooze)
	}

	// 7. Mark sending, counting the attempt before the call so a crash during
	// it still shows that one was made.
	changed, err := r.w.store.TransitionMessage(ctx, m.ID, domain.StateSending, domain.ActorWorker,
		domain.MessagePatch{IncrementAttempts: true})
	if err != nil {
		return fmt.Errorf("mark message sending: %w", err)
	}
	if !changed {
		// The worker may move queued and sending messages only, so a refusal
		// means a delivery report finished the message since it was read.
		cur, err := r.w.store.GetMessage(ctx, m.ID)
		if err != nil {
			return fmt.Errorf("re-read message: %w", err)
		}
		if cur.State == domain.StateQueued || cur.State == domain.StateSending {
			return fmt.Errorf("message %s refused the move to sending while %s", m.ID, cur.State)
		}
		r.attempts = cur.Attempts
		r.finish(ctx, slog.LevelDebug, outcomeAlreadyDone, "message finished while the job was starting", slog.String("state", string(cur.State)))
		return nil
	}
	r.attempts++
	r.markedSending = true

	// 8. Send-time guard (D-022). The pacer judged the slot before the write
	// above; a stall in that commit is not covered by its check, and the first
	// byte of the request is what the provider counts. So the slot is judged
	// again right before the call, on the local clock, with no query.
	if stop, err := r.guardSlot(ctx, slot); stop {
		return err
	}

	// 9. Send. The call is timed on the worker's clock: started_at is the
	// moment before the request goes out, and the attempt row says how long the
	// provider took to answer.
	start := r.w.clock.Now()
	res, sendErr := r.w.senders[m.Channel].Send(ctx, m.ID.String(), req)
	took := r.w.clock.Now().Sub(start)
	return r.settle(ctx, res, sendErr, start, took)
}

// guardSlot takes a fresh slot when the one the send holds has gone stale
// (more than the pacer's tolerance after its moment), because the commit that
// marks the message sending took too long. stop says the job is over, with err
// as its answer: the message is back in the queue and the job snoozes, or the
// pacer failed and the job retries. When stop is false the send goes on, on
// whichever slot is current.
//
// The fresh slot comes from the same Wait, so it is bounded by the pacer's own
// re-acquire limit and is itself checked for lateness at its second look,
// counted from the moment that look began. What is left between the check here
// and the first byte of the request does no I/O (pacer.MaxStartsPerWindow).
func (r *run) guardSlot(ctx context.Context, slot pacer.Slot) (stop bool, err error) {
	if !slot.Late(r.w.clock.Now()) {
		return false, nil
	}
	ch := string(r.msg.Channel)
	r.w.m.postCommitLate.WithLabelValues(ch).Inc()

	_, snooze, werr := r.w.pacer.Wait(ctx, r.msg.Channel)
	if werr != nil {
		return true, r.retryOrGiveUp(ctx, CodePacerUnavailable, fmt.Errorf("pacer: %w", werr), nil)
	}
	if snooze > 0 {
		r.requeue(ctx, nil)
		r.finish(ctx, slog.LevelDebug, outcomeSnoozedLate, "the slot went stale and no fresh one is due yet", slog.Duration("snooze", snooze))
		return true, river.JobSnooze(snooze)
	}
	return false, nil
}

// requeue puts a message this run marked sending back in the queue, with att
// when a call is to be recorded with the move. It runs on a context that
// outlives the job's, like the rest of the bookkeeping after a call. A failed
// write is logged and left: the message stays sending, which the next run of
// the job handles the same way.
func (r *run) requeue(ctx context.Context, att *domain.Attempt) {
	bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), bookkeepingTimeout)
	defer cancel()
	_, err := r.w.store.TransitionMessage(bctx, r.msg.ID, domain.StateQueued, domain.ActorWorker, domain.MessagePatch{Attempt: att})
	if err != nil {
		r.log.WarnContext(ctx, "could not put the message back in the queue", slog.String("error", err.Error()))
	}
}

// render builds the request for the message. When ok is false the message
// cannot be sent and the job is over: err is what the job returns (nil, or a
// cancel), after the message has been failed.
func (r *run) render(ctx context.Context) (req contract.SendRequest, ok bool, err error) {
	m := r.msg
	all, err := r.w.templates.get(ctx, m.CampaignID)
	if errors.Is(err, errInvalidTemplate) {
		return req, false, r.failFinally(ctx, outcomeFailedFinal, CodeInvalidTemplate, truncate(err.Error(), maxDetailBytes), river.JobCancel)
	}
	if err != nil {
		return req, false, fmt.Errorf("load templates: %w", err)
	}

	set := all.forMessage(m.Language, m.Channel)
	req = contract.SendRequest{To: m.Address, Tags: map[string]string{"campaign_id": m.CampaignID.String()}}
	var over string
	switch m.Channel {
	case domain.ChannelSMS:
		req.Body = set.sms.Render(m.Vars)
		if n := utf8.RuneCountInString(req.Body); n > r.w.limits.SMSBody {
			over = fmt.Sprintf("sms body is %d characters, over the limit of %d", n, r.w.limits.SMSBody)
		}
	default:
		req.Subject = set.subject.Render(m.Vars)
		req.Text = set.body.Render(m.Vars)
		if n := utf8.RuneCountInString(req.Subject); n > r.w.limits.EmailSubject {
			over = fmt.Sprintf("email subject is %d characters, over the limit of %d", n, r.w.limits.EmailSubject)
		} else if n := utf8.RuneCountInString(req.Text); n > r.w.limits.EmailBody {
			over = fmt.Sprintf("email body is %d characters, over the limit of %d", n, r.w.limits.EmailBody)
		}
	}
	if over != "" {
		return req, false, r.failFinally(ctx, outcomeTooLong, CodeTooLongAfterRender, over, river.JobCancel)
	}
	return req, true, nil
}

// settle records what the provider answered and says what the job does next.
//
// The job's context may be over by now (shutdown, or the job timeout) while
// the answer is known, so the bookkeeping runs on a context that is not
// cancelled with it. Dropping a 202 on the floor would not double-send (the
// retry is a replay), but it would leave the message sending for no reason.
//
// Every outcome here also records the attempt (D-020), in the same statement
// as the message's state change, so the record and the state cannot disagree.
func (r *run) settle(ctx context.Context, res providerclient.Result, sendErr error, start time.Time, took time.Duration) error {
	bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), bookkeepingTimeout)
	defer cancel()
	ch := string(r.msg.Channel)
	observe := func(result string) { r.w.m.provider.WithLabelValues(ch, result).Observe(took.Seconds()) }
	att := r.attemptOf(res, sendErr, start, took)

	var (
		limited  *providerclient.RateLimitedError
		rejected *providerclient.RejectedError
		notSent  *providerclient.NotSentError
	)
	switch {
	case sendErr == nil:
		// The service answered: the outage, if there was one, is over.
		r.w.breakers[r.msg.Channel].succeeded()
		return r.accepted(bctx, res, observe, att)

	case errors.As(sendErr, &notSent):
		observe("not_sent")
		return r.notSent(bctx, att)

	case errors.As(sendErr, &limited):
		observe("rate_limited")
		return r.rateLimited(bctx, limited.RetryAfter, att)

	case errors.As(sendErr, &rejected):
		observe("rejected")
		return r.rejected(bctx, rejected, att)

	default:
		// A 5xx, a timeout, a network error, or anything else we did not
		// expect: the outcome is unknown, so the retry reuses the key.
		observe("unavailable")
		return r.retryOrGiveUp(ctx, CodeProviderUnavailable, fmt.Errorf("send to provider: %w", sendErr), att)
	}
}

// attemptOf builds the record of the call that has just returned. The number is
// the message's own attempt counter and not River's: a job that snoozes after a
// 429 gets its attempt back, so River's number would repeat and the second call
// would collide with the first in the table.
//
// The counter is incremented when the message is marked sending, before the
// call, so a slot that goes stale in that write (the send-time guard) and is
// not replaced leaves one counted attempt with no row: nothing was sent, so
// there is nothing to record. The next call is numbered after it, which leaves
// a gap in the rows, like a crash between the count and the answer does.
func (r *run) attemptOf(res providerclient.Result, sendErr error, start time.Time, took time.Duration) *domain.Attempt {
	a := &domain.Attempt{Number: r.attempts, StartedAt: start, Duration: took}
	var (
		limited     *providerclient.RateLimitedError
		rejected    *providerclient.RejectedError
		unavailable *providerclient.UnavailableError
		notSent     *providerclient.NotSentError
	)
	switch {
	case sendErr == nil:
		a.Outcome, a.HTTPStatus = domain.AttemptAccepted, res.HTTPStatus
		if res.Replayed {
			a.Outcome = domain.AttemptReplayed
		}
	case errors.As(sendErr, &limited):
		a.Outcome, a.HTTPStatus = domain.AttemptRateLimited, 429
	case errors.As(sendErr, &rejected):
		a.Outcome, a.HTTPStatus, a.ErrorCode = domain.AttemptRejected, rejected.Status, rejectionCode(rejected)
	case errors.As(sendErr, &notSent):
		// The call was tried and the message was not sent: no connection, so
		// not a byte left. The log says so, instead of "unknown outcome".
		a.Outcome, a.ErrorCode = domain.AttemptNetwork, domain.AttemptCodeNotSent
	case errors.As(sendErr, &unavailable):
		a.Outcome, a.HTTPStatus, a.ErrorCode = unavailableOutcome(unavailable)
	default:
		// Nothing the client is documented to return. The outcome of the call
		// is unknown, which is what the network outcome says, and the code says
		// that we do not know why.
		a.Outcome, a.ErrorCode = domain.AttemptNetwork, domain.AttemptCodeUnexpected
	}
	return a
}

// rejectionCode is the code a rejected message fails with: the provider's own,
// or the status when the answer came without one.
func rejectionCode(rej *providerclient.RejectedError) string {
	if rej.Code != "" {
		return rej.Code
	}
	return fmt.Sprintf("http_%d", rej.Status)
}

// unavailableOutcome tells the ways a call without a usable answer went wrong
// apart: it ran out of time, it was cut short by our own cancellation, an
// answer came but could not be used, a 5xx, or nothing came at all.
func unavailableOutcome(u *providerclient.UnavailableError) (domain.AttemptOutcome, int, string) {
	var netErr net.Error
	switch {
	case errors.Is(u.Err, context.DeadlineExceeded) || (errors.As(u.Err, &netErr) && netErr.Timeout()):
		return domain.AttemptTimeout, u.Status, ""
	case errors.Is(u.Err, context.Canceled):
		return domain.AttemptNetwork, u.Status, domain.AttemptCodeCanceled
	case u.Status != 0 && u.Err != nil:
		return domain.AttemptUnavailable, u.Status, domain.AttemptCodeBadResponse
	case u.Status != 0:
		return domain.AttemptUnavailable, u.Status, ""
	}
	return domain.AttemptNetwork, 0, ""
}

func (r *run) accepted(ctx context.Context, res providerclient.Result, observe func(string), att *domain.Attempt) error {
	patch := domain.MessagePatch{ProviderMessageID: &res.ID, Attempt: att}
	if !res.AcceptedAt.IsZero() {
		at := res.AcceptedAt.UTC()
		patch.AcceptedAt = &at
	}
	// changed=false is fine: a delivery report got there first, and terminal
	// states are final.
	changed, err := r.w.store.TransitionMessage(ctx, r.msg.ID, domain.StateAccepted, domain.ActorWorker, patch)
	if err != nil {
		// The provider has the message. Return the error so the job retries:
		// the retry sends with the same key, gets a replay, and records it.
		return fmt.Errorf("record acceptance: %w", err)
	}
	outcome := outcomeAccepted
	if res.Replayed {
		outcome = outcomeReplayed
	}
	observe(outcome)
	r.finish(ctx, slog.LevelDebug, outcome, "message accepted by the service",
		slog.String("provider_message_id", res.ID), slog.Bool("recorded", changed))
	return nil
}

// rateLimited holds the whole channel for the provider's Retry-After, puts the
// message back in the queue and snoozes the job. A snooze does not use up a
// River attempt; MaxTries bounds the loop.
//
// The pause has the same floor as the snooze. A provider that answers 429 with
// "Retry-After: 0", or with no header (the client then reports a default), has
// still said "too many", so the other jobs of the channel must back off too
// rather than keep hitting it while only this one waits.
//
// The pause comes first, and a failure to record it is logged rather than
// fatal: this message is handled either way, and the other jobs of the channel
// would then find out the hard way, with a 429 of their own.
func (r *run) rateLimited(ctx context.Context, retryAfter time.Duration, att *domain.Attempt) error {
	ch := string(r.msg.Channel)
	if err := r.w.pacer.Pause(ctx, r.msg.Channel, max(retryAfter, minSnooze)); err != nil {
		r.log.WarnContext(ctx, "could not pause the channel after a rate limit", slog.String("error", err.Error()))
	} else {
		r.w.m.paused.WithLabelValues(ch).Inc()
	}
	// A failed write leaves the message sending, which the retry handles the
	// same way, so it is logged rather than turned into a second failure.
	if _, err := r.w.store.TransitionMessage(ctx, r.msg.ID, domain.StateQueued, domain.ActorWorker, domain.MessagePatch{Attempt: att}); err != nil {
		r.log.WarnContext(ctx, "could not put a rate-limited message back in the queue", slog.String("error", err.Error()))
	}
	snooze := r.snoozeFor(retryAfter)
	r.finish(ctx, slog.LevelInfo, outcomeRateLimited, "the service rate limited the message",
		slog.Duration("retry_after", retryAfter), slog.Duration("snooze", snooze))
	return river.JobSnooze(snooze)
}

// notSent handles a call that never reached the service: it pauses the whole
// channel for the breaker's next step, puts the message back in the queue with
// the record of the call, and snoozes the job until the pause is over. It
// returns a snooze and not an error, so River does not count an attempt: an
// outage of any length leaves the message's retries intact. The attempt of the
// message itself is counted (it was tried, and the row says it was not sent).
//
// Like rateLimited, the pause comes first and a failure to record it is only
// logged: this message is handled either way, and the other requests would
// then find out the hard way, by failing to connect themselves.
func (r *run) notSent(ctx context.Context, att *domain.Attempt) error {
	ch := string(r.msg.Channel)
	r.w.m.notSent.WithLabelValues(ch).Inc()
	pause := r.w.breakers[r.msg.Channel].failed(r.ticket)
	if err := r.w.pacer.Pause(ctx, r.msg.Channel, pause); err != nil {
		r.log.WarnContext(ctx, "could not pause the channel after a failed connect", slog.String("error", err.Error()))
	} else {
		r.w.m.breakerPauses.WithLabelValues(ch).Inc()
	}
	r.requeue(ctx, att)
	snooze := r.snoozeFor(pause)
	r.finish(ctx, slog.LevelWarn, outcomeNotSent, "the service could not be reached; the channel is paused",
		slog.Duration("pause", pause), slog.Duration("snooze", snooze))
	return river.JobSnooze(snooze)
}

// snoozeFor is how long a job waits after a 429: Retry-After, at least
// minSnooze, plus jitter of up to half of that so a channel's jobs do not all
// come back in the same instant. The jitter draws from the retry policy's
// injectable randomness.
func (r *run) snoozeFor(retryAfter time.Duration) time.Duration {
	base := max(retryAfter, minSnooze)
	jitter := retry.Policy{Base: base / 2, Multiplier: 1, Jitter: retry.FullJitter, Rand: r.w.retry.Rand}.Delay(1)
	return base + jitter
}

// rejected fails the message for good: the service said the request itself is
// wrong, so no retry can help.
func (r *run) rejected(ctx context.Context, rej *providerclient.RejectedError, att *domain.Attempt) error {
	code := rejectionCode(rej)
	if err := r.transitionFailed(ctx, code, truncate(rej.Detail, maxDetailBytes), att); err != nil {
		return err
	}
	r.finish(ctx, slog.LevelInfo, outcomeRejected, "the service rejected the message",
		slog.Int("status", rej.Status), slog.String("error_code", code))
	// The error carries neither the provider's detail nor the address: River
	// logs and stores it, and providers sometimes echo the number back.
	return river.JobCancel(fmt.Errorf("provider rejected the message: HTTP %d %s", rej.Status, code))
}

// retryOrGiveUp handles an outcome that is unknown or a dependency that is
// down: the message goes back to the queue and the job errors, so River
// retries it at NextRetry. On the last attempt the message fails with code
// instead, and the error still goes up so River discards the job (our
// dead-letter queue). att is the provider call that ended this way, written
// with the message's state change either way; it is nil when nothing was sent
// (consent or the pacer could not answer), which leaves no attempt row.
//
// While the process is shutting down nothing is failed: River runs the job
// again without using an attempt, so the message can still be sent. A job that
// merely timed out is not shutdown; it fails.
//
// River only treats a job as stopped by a shutdown (interrupted, attempt given
// back) if its context was cancelled for it and the error returned wraps
// context.Canceled. A real 503 or a crm error that happened to arrive at that
// instant does not, so the cancellation is added to the error here; without
// it, River would count the attempt and, on the last one, discard a job whose
// message this function has just put back in the queue, leaving it with
// nothing to send it.
//
// Known edge: if an earlier attempt's answer was lost, the provider may have
// accepted the message, and consent may be revoked before the retry. The retry
// then skips (or, on the last attempt, fails) a message that was in fact sent
// while consent was valid. Nobody is messaged twice and the send itself was
// legitimate; only the reported state can be off, and a late delivery report
// is ignored because terminal states are final. The reconciler (T8) closes
// this gap.
func (r *run) retryOrGiveUp(ctx context.Context, code string, err error, att *domain.Attempt) error {
	bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), bookkeepingTimeout)
	defer cancel()

	shuttingDown := errors.Is(ctx.Err(), context.Canceled)
	if shuttingDown && !errors.Is(err, context.Canceled) {
		err = fmt.Errorf("%w (%w)", err, ctx.Err())
	}
	if r.lastAttempt() && !shuttingDown {
		if werr := r.transitionFailed(bctx, code, truncate(err.Error(), maxDetailBytes), att); werr != nil {
			r.log.ErrorContext(ctx, "could not record the final failure", slog.String("error", werr.Error()))
		}
		r.finish(ctx, slog.LevelWarn, outcomeFailedFinal, "giving up on the message after the last attempt",
			slog.String("error_code", code), slog.String("error", err.Error()))
		return err
	}
	if r.markedSending {
		// Show the message waiting rather than in flight. A failed write is
		// harmless: the retry finds it sending and carries on.
		_, werr := r.w.store.TransitionMessage(bctx, r.msg.ID, domain.StateQueued, domain.ActorWorker, domain.MessagePatch{Attempt: att})
		if werr != nil {
			r.log.WarnContext(ctx, "could not put the message back in the queue", slog.String("error", werr.Error()))
		}
	}
	r.finish(ctx, slog.LevelWarn, outcomeUnavailable, "will retry the message", slog.String("error", err.Error()))
	return err
}

// skip ends a message whose recipient no longer consents.
func (r *run) skip(ctx context.Context) error {
	_, err := r.w.store.TransitionMessage(ctx, r.msg.ID, domain.StateSkipped, domain.ActorWorker,
		domain.MessagePatch{ErrorCode: strPtr(CodeConsentRevoked)})
	if err != nil {
		return fmt.Errorf("skip message: %w", err)
	}
	r.finish(ctx, slog.LevelInfo, outcomeSkippedConsent, "consent was revoked; the message is skipped")
	return nil
}

// failFinally fails the message and ends the job. wrap is nil to complete the
// job normally, or river.JobCancel to cancel it, which keeps the job visible
// as a failure in River's own counts.
func (r *run) failFinally(ctx context.Context, outcome, code, detail string, wrap func(error) error) error {
	if err := r.transitionFailed(ctx, code, detail, nil); err != nil {
		return err
	}
	r.finish(ctx, slog.LevelWarn, outcome, "the message failed", slog.String("error_code", code), slog.String("detail", detail))
	if wrap != nil {
		return wrap(fmt.Errorf("message failed: %s", code))
	}
	return nil
}

// transitionFailed moves the message to failed from queued or sending, the
// two states a running job can find it in. att is the provider call that ended
// it, nil when the message failed before anything was sent.
func (r *run) transitionFailed(ctx context.Context, code, detail string, att *domain.Attempt) error {
	_, err := r.w.store.TransitionMessage(ctx, r.msg.ID, domain.StateFailed, domain.ActorWorker,
		domain.MessagePatch{ErrorCode: &code, ErrorDetail: &detail, Attempt: att})
	if err != nil {
		return fmt.Errorf("fail message (%s): %w", code, err)
	}
	return nil
}

func strPtr(s string) *string { return &s }

// truncate cuts s to at most n bytes without splitting a character.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
