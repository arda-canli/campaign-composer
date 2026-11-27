package sender

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/pacer"
	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/content"
	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/retry"
	"github.com/arda-canli/campaign-composer/internal/providerclient"
)

// Store is the part of the campaign store the worker uses. *store.Store
// satisfies it.
type Store interface {
	GetMessage(ctx context.Context, id uuid.UUID) (domain.Message, error)
	GetCampaign(ctx context.Context, id uuid.UUID) (domain.Campaign, error)
	TransitionMessage(ctx context.Context, id uuid.UUID, to domain.MessageState, by domain.Actor, p domain.MessagePatch) (bool, error)
}

// Sender is one channel's messaging service. *providerclient.Client satisfies
// it.
type Sender interface {
	Send(ctx context.Context, idempotencyKey string, req contract.SendRequest) (providerclient.Result, error)
}

// Pacer is where the channel's rate limit (S1) and pause plug in. Wait either
// returns once the message may be sent, with the handle of the slot it was
// given, or says how long the job should snooze first. The handle tells, right
// before the call, whether the slot has gone stale in the meantime (the
// send-time guard, D-022). Pause holds the whole channel for d, which is what a
// 429 or an outage asks for. NoPacer is the no-limit implementation.
type Pacer interface {
	Wait(ctx context.Context, ch domain.Channel) (slot pacer.Slot, snooze time.Duration, err error)
	Pause(ctx context.Context, ch domain.Channel, d time.Duration) error
}

// NoPacer never holds a message back.
type NoPacer struct{}

// Wait implements Pacer.
func (NoPacer) Wait(context.Context, domain.Channel) (pacer.Slot, time.Duration, error) {
	return pacer.Slot{}, 0, nil
}

// Pause implements Pacer.
func (NoPacer) Pause(context.Context, domain.Channel, time.Duration) error { return nil }

const (
	defaultMaxTries = 30
	// maxDetailBytes bounds the provider's explanation kept on a failed
	// message.
	maxDetailBytes = 512
	// bookkeepingTimeout bounds the writes that record what the provider
	// answered. They run on a context that outlives the job's, see
	// run.settle.
	bookkeepingTimeout = 5 * time.Second
	// minSnooze is the least a 429 snoozes a job: a provider that says
	// "Retry-After: 0" must not be hammered.
	minSnooze = 250 * time.Millisecond
)

// Message failure codes the worker records in messages.error_code. Provider
// rejections record the provider's own code instead.
const (
	CodeConsentRevoked      = "consent_revoked"
	CodeConsentUnavailable  = "consent_unavailable"
	CodePacerUnavailable    = "pacer_unavailable"
	CodeTooManyTries        = "too_many_tries"
	CodeTooLongAfterRender  = "too_long_after_render"
	CodeInvalidTemplate     = "invalid_template"
	CodeProviderUnavailable = "provider_unavailable"
)

// Options configures NewWorker.
type Options struct {
	Store Store
	// Senders holds the messaging service of each channel; both are required.
	Senders map[domain.Channel]Sender
	// Consent re-checks consent right before every send (A2).
	Consent *ConsentBatcher
	// Pacer is NoPacer when nil.
	Pacer Pacer
	// Clock defaults to the system clock.
	Clock clock.Clock
	// Retry is the backoff between failed attempts. A policy without a Base
	// takes the default: 1 s, doubling, capped at 60 s, with full jitter. Only
	// its Rand is kept, so a test can inject randomness either way.
	Retry retry.Policy
	// MaxTries bounds the provider calls made for one message across all of
	// its jobs, 30 by default. River's attempts count failures only, and a
	// snooze (a 429) is not one, so without this a provider that answers 429
	// for ever would keep the message alive for ever.
	MaxTries int
	// Log defaults to a logger that discards.
	Log *slog.Logger
	// Registerer receives the worker's metrics; a private registry when nil.
	Registerer prometheus.Registerer
}

func (o Options) withDefaults() Options {
	if o.Pacer == nil {
		o.Pacer = NoPacer{}
	}
	if o.Clock == nil {
		o.Clock = clock.Real{}
	}
	if o.Retry.Base <= 0 {
		o.Retry = retry.Policy{Base: time.Second, Multiplier: 2, Max: time.Minute, Jitter: retry.FullJitter, Rand: o.Retry.Rand}
	}
	if o.MaxTries <= 0 {
		o.MaxTries = defaultMaxTries
	}
	if o.Log == nil {
		o.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if o.Registerer == nil {
		o.Registerer = prometheus.NewRegistry()
	}
	return o
}

func (o Options) validate() error {
	var errs []error
	if o.Store == nil {
		errs = append(errs, errors.New("a store is required"))
	}
	if o.Consent == nil {
		errs = append(errs, errors.New("a consent batcher is required"))
	}
	for _, ch := range []domain.Channel{domain.ChannelSMS, domain.ChannelEmail} {
		if o.Senders[ch] == nil {
			errs = append(errs, fmt.Errorf("a sender for %s is required", ch))
		}
	}
	return errors.Join(errs...)
}

// Worker sends one message per job. It implements river.Worker for
// queue.SendArgs and serves both channels' queues.
//
// A job is safe to run any number of times, concurrently or after a crash:
// the message's state says whether it still needs sending, and the provider
// service answers a repeated Idempotency-Key with its first answer. So the
// worst a retry can do is replay an acceptance (S2).
type Worker struct {
	river.WorkerDefaults[queue.SendArgs]

	store     Store
	senders   map[domain.Channel]Sender
	consent   *ConsentBatcher
	pacer     Pacer
	breakers  map[domain.Channel]*breaker
	clock     clock.Clock
	retry     retry.Policy
	maxTries  int
	log       *slog.Logger
	m         *senderMetrics
	templates *templateCache
	limits    content.Limits
}

var _ river.Worker[queue.SendArgs] = (*Worker)(nil)

// NewWorker validates o and returns the worker.
func NewWorker(o Options) (*Worker, error) {
	o = o.withDefaults()
	if err := o.validate(); err != nil {
		return nil, fmt.Errorf("sender: invalid options: %w", err)
	}
	m, err := newSenderMetrics(o.Registerer)
	if err != nil {
		return nil, fmt.Errorf("sender: %w", err)
	}
	vars := content.DefaultVars()
	w := &Worker{
		store:    o.Store,
		senders:  o.Senders,
		consent:  o.Consent,
		pacer:    o.Pacer,
		breakers: map[domain.Channel]*breaker{domain.ChannelSMS: {}, domain.ChannelEmail: {}},
		clock:    o.Clock,
		retry:    o.Retry,
		maxTries: o.MaxTries,
		log:      o.Log,
		m:        m,
		limits:   content.DefaultLimits(),
	}
	w.templates = newTemplateCache(templateCacheSize, func(ctx context.Context, id uuid.UUID) (templateSet, error) {
		c, err := o.Store.GetCampaign(ctx, id)
		if err != nil {
			return templateSet{}, fmt.Errorf("load campaign %s: %w", id, err)
		}
		return parseTemplates(c.SMSBody, c.EmailSubject, c.EmailBody, vars)
	})
	return w, nil
}

// NextRetry implements river.Worker: after a failed attempt the job runs
// again once the retry policy's delay for that attempt has passed, measured
// on the injected clock. River's own default (attempt^4 seconds) would wait
// far too long for a provider hiccup.
func (w *Worker) NextRetry(job *river.Job[queue.SendArgs]) time.Time {
	return w.clock.Now().Add(w.retry.Delay(job.Attempt))
}

// Work implements river.Worker. The flow, in order:
//
//  1. Load the message. One that is already past sending is done (S2).
//  2. Re-check consent (A2); a message whose recipient revoked it is skipped.
//  3. Refuse a message that has used up its tries.
//  4. Render the text from the stored variables and check the limits (C1).
//  5. Ask the outage breaker; while the service is down only one request
//     probes it (D-022).
//  6. Ask the pacer for a slot.
//  7. Mark the message sending, counting the attempt.
//  8. Check that the slot is still fresh after that write, and take another
//     if it is not (the send-time guard, D-022).
//  9. Call the service with the message id as the Idempotency-Key, and record
//     the answer.
//
// Everything that decides not to send comes before the pacer, so a message
// that will not be sent never uses up the channel's rate.
//
// The worker does not override River's Timeout(job): the client's 45 s covers
// the longest a job can take, the pacer's horizon (500 ms) plus the consent
// wait (3 s) plus the provider call (10 s), with room to spare.
func (w *Worker) Work(ctx context.Context, job *river.Job[queue.SendArgs]) error {
	msg, err := w.store.GetMessage(ctx, job.Args.MessageID)
	if errors.Is(err, store.ErrNotFound) {
		// The job's channel is not read back from a row, so keep the metric's
		// label set closed.
		channel := "unknown"
		if job.Args.Channel.Valid() {
			channel = string(job.Args.Channel)
		}
		w.log.ErrorContext(ctx, "send job for a message that does not exist",
			slog.String("message_id", job.Args.MessageID.String()),
			slog.String("channel", channel),
			slog.Int("job_attempt", job.Attempt),
			slog.String("outcome", outcomeNotFound))
		w.m.jobs.WithLabelValues(channel, outcomeNotFound).Inc()
		return river.JobCancel(fmt.Errorf("send message %s: %w", job.Args.MessageID, err))
	}
	if err != nil {
		return fmt.Errorf("load message: %w", err)
	}
	return w.newRun(job, msg).execute(ctx)
}
