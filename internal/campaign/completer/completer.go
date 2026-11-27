// Package completer ends campaigns: a periodic River job that marks a sending
// campaign completed once none of its messages can change any more.
//
// River runs periodic jobs only on the elected leader, so however many app
// instances there are, one of them does the sweep.
package completer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"
)

const (
	// DefaultInterval is how often the sweep runs when PeriodicJob is given no
	// interval. A campaign is marked completed at most this long after its
	// last message finishes, and an idle sweep is a single cheap statement.
	DefaultInterval = 2 * time.Second

	// minInterval is River's floor for a unique period. A shorter one makes
	// every insert fail, which for a periodic job means it silently never runs.
	minInterval = time.Second

	periodicJobID = "campaign.complete"
)

// CompleteArgs is the sweep job. It carries nothing: every run looks at all
// sending campaigns.
type CompleteArgs struct{}

// Kind implements river.JobArgs.
func (CompleteArgs) Kind() string { return periodicJobID }

// Completer is what the worker needs of the campaign store.
type Completer interface {
	CompleteFinishedCampaigns(ctx context.Context) ([]uuid.UUID, error)
}

// Worker runs the sweep. Register it with river.AddWorker.
type Worker struct {
	river.WorkerDefaults[CompleteArgs]
	store     Completer
	log       *slog.Logger
	completed prometheus.Counter
}

// NewWorker returns a Worker that sweeps through store. It registers
// campaigns_completed_total on reg (nil leaves it unexposed); a name already
// taken is an error. A nil log discards.
func NewWorker(store Completer, log *slog.Logger, reg prometheus.Registerer) (*Worker, error) {
	if store == nil {
		return nil, errors.New("completer: a store is required")
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	completed := prometheus.NewCounter(prometheus.CounterOpts{
		Name: "campaigns_completed_total",
		Help: "Campaigns marked completed because none of their messages can change any more.",
	})
	if reg != nil {
		if err := reg.Register(completed); err != nil {
			return nil, fmt.Errorf("completer: register metrics: %w", err)
		}
	}
	return &Worker{store: store, log: log, completed: completed}, nil
}

// Work completes every finished campaign. A failure cancels the job instead of
// failing it: the sweep is idempotent and the next tick is already coming, so
// River's own retries would only stack up behind the ticks.
func (w *Worker) Work(ctx context.Context, _ *river.Job[CompleteArgs]) error {
	ids, err := w.store.CompleteFinishedCampaigns(ctx)
	if err != nil {
		w.log.ErrorContext(ctx, "completing finished campaigns failed", slog.Any("error", err))
		return river.JobCancel(fmt.Errorf("complete finished campaigns: %w", err))
	}
	w.completed.Add(float64(len(ids)))
	for _, id := range ids {
		w.log.InfoContext(ctx, "campaign completed", slog.String("campaign_id", id.String()))
	}
	return nil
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
		// two leaders overlapping during a leader change cannot run two sweeps
		// at once.
		return CompleteArgs{}, &river.InsertOpts{UniqueOpts: river.UniqueOpts{ByPeriod: every}}
	}
	// RunOnStart: a freshly elected leader sweeps at once instead of waiting a
	// full interval, so a leader change never leaves a gap.
	return river.PeriodicInterval(every), construct, &river.PeriodicJobOpts{ID: periodicJobID, RunOnStart: true}
}

// PeriodicJob returns the job that enqueues the sweep every `every` (zero means
// DefaultInterval, and River's one-second floor applies). Put it in
// river.Config.PeriodicJobs of the worker client.
func PeriodicJob(every time.Duration) *river.PeriodicJob {
	return river.NewPeriodicJob(parts(every))
}
