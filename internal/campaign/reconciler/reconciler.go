// Package reconciler recovers messages whose delivery report never arrived.
//
// A message the provider accepted ends when its report arrives as a callback.
// If every try at delivering that callback fails (the provider's dispatcher
// gives up after its retries, or the api was down for longer than they
// cover), the message stays accepted for ever, and so does its campaign: the
// completion sweep waits for every message. The reconciler is a periodic
// River job that asks the provider about the messages that have been accepted
// for too long and applies the answer exactly as a callback would be.
//
// Two things keep that from going wrong. A message the provider cannot resolve
// is stamped, and left alone for a StuckAfter, so the oldest few never crowd
// out the newer ones. And a message that is still unresolved after GiveUpAfter
// is failed as undelivered with the code status_unknown, because otherwise one
// message the provider genuinely lost would hold its campaign in sending for
// ever.
//
// River runs periodic jobs only on the elected leader, so however many app
// instances there are, one of them reconciles.
package reconciler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/providerclient"
)

const (
	// DefaultInterval is how often the job runs when PeriodicJob is given no
	// interval. A lost callback is recovered at most this long after the
	// message has been stuck for StuckAfter, and a run that finds nothing is
	// one cheap index probe per channel.
	DefaultInterval = 30 * time.Second

	// DefaultStuckAfter is how long a message may stay accepted before it is
	// asked about. It is well past the mock provider's longest delivery delay
	// (3 s) plus the roughly two minutes its dispatcher keeps retrying a
	// callback, so a message that is merely slow is not asked about.
	DefaultStuckAfter = 2 * time.Minute

	// DefaultGiveUpAfter is how long a message may stay accepted, the provider
	// unable to say more, before it is failed as undelivered. A day is far
	// beyond any real delivery, and long enough that an outage of the provider
	// would have been noticed and fixed first.
	DefaultGiveUpAfter = 24 * time.Hour

	// defaultBatch bounds the messages looked at per channel per run, so that
	// an outage that stranded thousands is worked off steadily instead of in
	// one burst of requests.
	defaultBatch = 200
	// defaultParallel bounds the questions in flight during a run.
	defaultParallel = 4

	// minInterval is River's floor for a unique period. A shorter one makes
	// every insert fail, which for a periodic job means it silently never runs.
	minInterval = time.Second

	periodicJobID = "message.reconcile"

	// codeStatusUnknown is the error code of a message given up on: the
	// provider accepted it and then never said what became of it.
	codeStatusUnknown = "status_unknown"
	// The provider refuses our token with one of these, which is a
	// configuration problem for the whole channel, not a fact about a message.
	statusUnauthorized = 401
	statusForbidden    = 403
	statusNotFound     = 404
)

// ReconcileArgs is the reconcile job. It carries nothing: every run looks at
// every channel.
type ReconcileArgs struct{}

// Kind implements river.JobArgs.
func (ReconcileArgs) Kind() string { return periodicJobID }

// Store is the part of the campaign store the worker uses. *store.Store
// satisfies it.
type Store interface {
	StuckAccepted(ctx context.Context, ch domain.Channel, acceptedBefore time.Time, limit int) ([]store.StuckMessage, error)
	ApplyDeliveryEvent(ctx context.Context, ev store.DeliveryEvent) (store.ApplyResult, error)
	MarkReconcileChecked(ctx context.Context, ids []uuid.UUID, checkedAt time.Time) error
}

// Provider is one channel's messaging service. *providerclient.Client
// satisfies it.
type Provider interface {
	Get(ctx context.Context, id string) (contract.Message, error)
}

// Options configures NewWorker.
type Options struct {
	Store Store
	// Providers holds the messaging service of each channel; both are
	// required.
	Providers map[domain.Channel]Provider
	// Clock defaults to the system clock.
	Clock clock.Clock
	// StuckAfter is how long a message must have been accepted before the
	// provider is asked about it. Zero means DefaultStuckAfter.
	StuckAfter time.Duration
	// GiveUpAfter is how long after acceptance a message the provider still
	// cannot resolve (it says "accepted", or it has no such message) is failed
	// as undelivered. It must not be shorter than StuckAfter. Zero means
	// DefaultGiveUpAfter.
	GiveUpAfter time.Duration
	// Batch is the most messages looked at per channel per run. Zero means 200.
	Batch int
	// Parallel is the most questions in flight at once. Zero means 4.
	Parallel int
	// Log defaults to a logger that discards.
	Log *slog.Logger
	// Registerer receives the worker's metrics; a private registry when nil.
	Registerer prometheus.Registerer
}

func (o Options) withDefaults() Options {
	if o.Clock == nil {
		o.Clock = clock.Real{}
	}
	if o.StuckAfter == 0 {
		o.StuckAfter = DefaultStuckAfter
	}
	if o.GiveUpAfter == 0 {
		o.GiveUpAfter = DefaultGiveUpAfter
	}
	if o.Batch == 0 {
		o.Batch = defaultBatch
	}
	if o.Parallel == 0 {
		o.Parallel = defaultParallel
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
	for _, ch := range channels {
		if o.Providers[ch] == nil {
			errs = append(errs, fmt.Errorf("a provider for %s is required", ch))
		}
	}
	if o.StuckAfter < 0 {
		errs = append(errs, fmt.Errorf("the stuck-after time must not be negative (got %s)", o.StuckAfter))
	}
	if o.GiveUpAfter < 0 {
		errs = append(errs, fmt.Errorf("the give-up time must not be negative (got %s)", o.GiveUpAfter))
	} else if o.GiveUpAfter < o.StuckAfter {
		// Every message would be given up on before it was asked about.
		errs = append(errs, fmt.Errorf("the give-up time %s must not be shorter than the stuck-after time %s", o.GiveUpAfter, o.StuckAfter))
	}
	if o.Batch < 0 {
		errs = append(errs, fmt.Errorf("the batch size must not be negative (got %d)", o.Batch))
	}
	if o.Parallel < 0 {
		errs = append(errs, fmt.Errorf("the parallelism must not be negative (got %d)", o.Parallel))
	}
	return errors.Join(errs...)
}

// Worker runs the reconcile job. Register it with river.AddWorker.
type Worker struct {
	river.WorkerDefaults[ReconcileArgs]
	store       Store
	providers   map[domain.Channel]Provider
	clock       clock.Clock
	stuckAfter  time.Duration
	giveUpAfter time.Duration
	batch       int
	parallel    int
	log         *slog.Logger
	metrics     *metrics
}

// NewWorker returns a Worker for o. It registers its metrics on
// o.Registerer; a name already taken is an error.
func NewWorker(o Options) (*Worker, error) {
	o = o.withDefaults()
	if err := o.validate(); err != nil {
		return nil, fmt.Errorf("reconciler: %w", err)
	}
	m, err := newMetrics(o.Registerer)
	if err != nil {
		return nil, fmt.Errorf("reconciler: %w", err)
	}
	providers := make(map[domain.Channel]Provider, len(channels))
	for _, ch := range channels {
		providers[ch] = o.Providers[ch]
	}
	return &Worker{
		store: o.Store, providers: providers, clock: o.Clock, stuckAfter: o.StuckAfter, giveUpAfter: o.GiveUpAfter,
		batch: o.Batch, parallel: o.Parallel, log: o.Log, metrics: m,
	}, nil
}

// run holds the instants one run of the job works from. They are taken once,
// so every message of the run is judged against the same ones.
type run struct {
	now time.Time
	// cutoff is now less StuckAfter: a message must have been accepted before it
	// to be asked about, and asked about before it to be asked again.
	cutoff time.Time
	// giveUpBefore is now less GiveUpAfter: a message the provider cannot
	// resolve is failed if it was accepted before this.
	giveUpBefore time.Time
}

// Work reconciles each channel in turn, so that at most Parallel questions are
// in flight in the whole run.
//
// A failure cancels the job instead of failing it: the job is idempotent and
// the next tick is already coming, so River's own retries would only stack up
// behind the ticks. A provider that is down is not a failure; it ends that
// channel's part of the run and leaves the rest to the next one.
func (w *Worker) Work(ctx context.Context, _ *river.Job[ReconcileArgs]) error {
	now := w.clock.Now()
	r := run{now: now, cutoff: now.Add(-w.stuckAfter), giveUpBefore: now.Add(-w.giveUpAfter)}
	for _, ch := range channels {
		if err := w.reconcile(ctx, ch, r); err != nil {
			if ctx.Err() != nil {
				// Shutting down, or out of time: not a malfunction.
				w.log.WarnContext(ctx, "reconcile interrupted", slog.String("channel", string(ch)), slog.Any("error", err))
			} else {
				w.log.ErrorContext(ctx, "reconcile failed", slog.String("channel", string(ch)), slog.Any("error", err))
			}
			return river.JobCancel(fmt.Errorf("reconcile %s: %w", ch, err))
		}
	}
	return nil
}

// channelRun is what the questions of one channel's part of a run share.
type channelRun struct {
	run
	ch domain.Channel
	// stop is set once the rest of the channel should not be asked: the
	// provider is down or refuses our token, or a store call failed.
	stop atomic.Bool

	mu sync.Mutex
	// left are the messages that were asked about and are still accepted
	// because the provider could not resolve them.
	left []uuid.UUID
}

func (c *channelRun) leave(id uuid.UUID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.left = append(c.left, id)
}

// reconcile asks the provider of ch about its stuck messages. The only error
// it returns is one that stops the run: a store failure, or the context ending.
func (w *Worker) reconcile(ctx context.Context, ch domain.Channel, r run) error {
	stuck, err := w.store.StuckAccepted(ctx, ch, r.cutoff, w.batch)
	if err != nil {
		return err
	}
	w.metrics.stuck.WithLabelValues(string(ch)).Set(float64(len(stuck)))
	if len(stuck) == 0 {
		return nil
	}
	w.log.InfoContext(ctx, "asking the provider about stuck messages",
		slog.String("channel", string(ch)), slog.Int("count", len(stuck)), slog.Time("oldest_accepted_at", stuck[0].AcceptedAt))

	var (
		wg       sync.WaitGroup
		slots    = make(chan struct{}, w.parallel)
		cr       = &channelRun{run: r, ch: ch}
		errMu    sync.Mutex
		firstErr error
	)
	for _, m := range stuck {
		// A free slot is awaited before stop is read: a question that has just
		// failed frees its slot only after it has set stop.
		slots <- struct{}{}
		if cr.stop.Load() || ctx.Err() != nil {
			<-slots
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			if err := w.check(ctx, cr, m); err != nil {
				errMu.Lock()
				defer errMu.Unlock()
				cr.stop.Store(true)
				if firstErr == nil {
					firstErr = err
				}
			}
		}()
	}
	wg.Wait()

	if firstErr != nil {
		return firstErr
	}
	// A cancelled run may have skipped messages, and the questions that were
	// cut off say nothing about the provider.
	if err := ctx.Err(); err != nil {
		return err
	}
	// One statement for the whole channel. Without the stamp the messages the
	// provider keeps answering "accepted" to, being the oldest, would be the
	// batch of every run and the newer ones would never be reached.
	if len(cr.left) == 0 {
		return nil
	}
	return w.store.MarkReconcileChecked(ctx, cr.left, r.now)
}

// check asks about one message and applies the answer. Only a store failure is
// an error; whatever the provider does is a result.
func (w *Worker) check(ctx context.Context, cr *channelRun, m store.StuckMessage) error {
	msg, err := w.providers[cr.ch].Get(ctx, m.ProviderMessageID)
	if err != nil {
		if ctx.Err() == nil && isNotFound(err) {
			// The provider has no such message: as unresolved as one it still
			// reports accepted.
			return w.unresolved(ctx, cr, m, resultMissing)
		}
		w.providerFailed(ctx, cr, m, err)
		return nil
	}
	switch msg.Status {
	case contract.StatusDelivered, contract.StatusUndelivered:
		return w.apply(ctx, cr.ch, m, msg)
	case contract.StatusAccepted:
		return w.unresolved(ctx, cr, m, resultStillAccepted)
	default:
		w.count(cr.ch, resultUnknownStatus)
		cr.leave(m.ID)
		w.log.WarnContext(ctx, "the provider reported a status outside the contract",
			slog.String("channel", string(cr.ch)), slog.String("message_id", m.ID.String()),
			slog.String("provider_message_id", m.ProviderMessageID), slog.String("status", msg.Status))
	}
	return nil
}

// providerFailed classifies a failed question. The messages' own addresses are
// never part of a log line: the client masks them, and nothing here reads one.
func (w *Worker) providerFailed(ctx context.Context, cr *channelRun, m store.StuckMessage, err error) {
	var rejected *providerclient.RejectedError
	switch {
	case ctx.Err() != nil:
		// Cut off by shutdown or the job's time limit; not the provider's doing.
	case errors.As(err, &rejected) && (rejected.Status == statusUnauthorized || rejected.Status == statusForbidden):
		// Our token is wrong, which says nothing about this message and holds
		// for every other one: leave the channel, and say so once, not once per
		// message.
		w.count(cr.ch, resultUnauthorized)
		if cr.stop.CompareAndSwap(false, true) {
			w.log.ErrorContext(ctx, "the provider refused our token; leaving the channel until the next run",
				slog.String("channel", string(cr.ch)), slog.Int("http_status", rejected.Status))
		}
	case errors.As(err, &rejected):
		// Another refusal says nothing about whether the message exists, so it
		// is never grounds for giving up on it.
		w.count(cr.ch, resultMissing)
		cr.leave(m.ID)
		w.logMissing(ctx, cr.ch, m, rejected.Status)
	default:
		// Unreachable, failing or throttling. Every further question would meet
		// the same, so the channel is left until the next run. Nothing is given
		// up on: this could be an outage.
		w.count(cr.ch, resultUnavailable)
		if cr.stop.CompareAndSwap(false, true) {
			w.log.WarnContext(ctx, "the provider is unavailable; leaving the channel until the next run",
				slog.String("channel", string(cr.ch)), slog.Any("error", err))
		}
	}
}

// isNotFound reports whether the provider answered that it has no such message.
func isNotFound(err error) bool {
	var rejected *providerclient.RejectedError
	return errors.As(err, &rejected) && rejected.Status == statusNotFound
}

// unresolved handles a message the provider answered about without saying how
// it ended: still accepted (result still_accepted) or unknown (missing). It is
// left for a later run, unless it has been accepted for longer than
// GiveUpAfter, which no real delivery takes: then it is failed.
func (w *Worker) unresolved(ctx context.Context, cr *channelRun, m store.StuckMessage, result string) error {
	if m.AcceptedAt.Before(cr.giveUpBefore) {
		return w.giveUp(ctx, cr.ch, m, cr.now)
	}
	w.count(cr.ch, result)
	cr.leave(m.ID)
	if result == resultMissing {
		w.logMissing(ctx, cr.ch, m, statusNotFound)
	}
	return nil
}

func (w *Worker) logMissing(ctx context.Context, ch domain.Channel, m store.StuckMessage, status int) {
	w.log.WarnContext(ctx, "the provider has no status for a stuck message",
		slog.String("channel", string(ch)), slog.String("message_id", m.ID.String()),
		slog.String("provider_message_id", m.ProviderMessageID), slog.Int("http_status", status))
}

// giveUp fails m as undelivered with status_unknown, through the same guarded
// path as a callback. Its event id has a status of its own, "expired", so it
// can never collide with a report of the provider's.
func (w *Worker) giveUp(ctx context.Context, ch domain.Channel, m store.StuckMessage, now time.Time) error {
	res, err := w.applyEvent(ctx, store.DeliveryEvent{
		EventID:           eventID(m.ID, "expired"),
		ProviderMessageID: m.ProviderMessageID,
		MessageID:         m.ID,
		Channel:           ch,
		Status:            domain.StateUndelivered,
		ErrorCode:         codeStatusUnknown,
		OccurredAt:        now,
	})
	if err != nil {
		return err
	}
	if res != store.ResultApplied {
		w.count(ch, string(res))
		return nil
	}
	w.count(ch, resultExpired)
	w.log.WarnContext(ctx, "gave up on a message the provider never resolved; failed it as undelivered",
		slog.String("channel", string(ch)), slog.String("message_id", m.ID.String()),
		slog.String("campaign_id", m.CampaignID.String()), slog.String("provider_message_id", m.ProviderMessageID),
		slog.Time("accepted_at", m.AcceptedAt))
	return nil
}

// apply records the provider's final status of m as the callback it never
// delivered.
//
// The event id is derived from the message and the status, like the
// provider's own, but with a prefix of its own: a real callback that arrives
// later has a different id, finds the message finished and is stale, so the
// message still changes exactly once.
func (w *Worker) apply(ctx context.Context, ch domain.Channel, m store.StuckMessage, msg contract.Message) error {
	occurredAt := msg.UpdatedAt.UTC()
	if occurredAt.IsZero() {
		// The report says when the message finished; without that, now is the
		// best answer, and the alternative is a finish time in the year 1.
		occurredAt = w.clock.Now()
	}
	ev := store.DeliveryEvent{
		EventID:           eventID(m.ID, msg.Status),
		ProviderMessageID: m.ProviderMessageID,
		MessageID:         m.ID,
		Channel:           ch,
		Status:            domain.MessageState(msg.Status),
		OccurredAt:        occurredAt,
	}
	if msg.Status == contract.StatusUndelivered {
		ev.ErrorCode = msg.ErrorCode
	}
	res, err := w.applyEvent(ctx, ev)
	if err != nil {
		return err
	}
	w.count(ch, string(res))
	if res == store.ResultApplied {
		w.log.InfoContext(ctx, "reconciled a message whose delivery report was lost",
			slog.String("channel", string(ch)), slog.String("message_id", m.ID.String()),
			slog.String("campaign_id", m.CampaignID.String()), slog.String("status", msg.Status))
	}
	return nil
}

func (w *Worker) applyEvent(ctx context.Context, ev store.DeliveryEvent) (store.ApplyResult, error) {
	res, err := w.store.ApplyDeliveryEvent(ctx, ev)
	if err != nil {
		return "", fmt.Errorf("apply the status of message %s: %w", ev.MessageID, err)
	}
	return res, nil
}

func (w *Worker) count(ch domain.Channel, result string) {
	w.metrics.checked.WithLabelValues(string(ch), result).Inc()
}

func eventID(message uuid.UUID, status string) string {
	return "reconcile:" + message.String() + ":" + status
}

// interval returns every, or the default when it is not positive, and never
// less than minInterval.
func interval(every time.Duration) time.Duration {
	if every <= 0 {
		return DefaultInterval
	}
	return max(every, minInterval)
}

// parts are the three arguments of river.NewPeriodicJob, separate so tests can
// inspect them: a river.PeriodicJob has no exported fields.
func parts(every time.Duration) (river.PeriodicSchedule, river.PeriodicJobConstructor, *river.PeriodicJobOpts) {
	every = interval(every)
	construct := func() (river.JobArgs, *river.InsertOpts) {
		// Unique by period: a second insert in the same period is dropped, so
		// two leaders overlapping during a leader change cannot run two
		// reconciles at once.
		return ReconcileArgs{}, &river.InsertOpts{UniqueOpts: river.UniqueOpts{ByPeriod: every}}
	}
	// RunOnStart: a freshly elected leader reconciles at once instead of waiting
	// a full interval, so a leader change never leaves a gap.
	return river.PeriodicInterval(every), construct, &river.PeriodicJobOpts{ID: periodicJobID, RunOnStart: true}
}

// PeriodicJob returns the job that enqueues the reconcile every `every` (zero
// means DefaultInterval, and River's one-second floor applies). Put it in
// river.Config.PeriodicJobs of the worker client.
func PeriodicJob(every time.Duration) *river.PeriodicJob {
	return river.NewPeriodicJob(parts(every))
}
