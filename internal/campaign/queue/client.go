// Package queue wires River, the job queue that lives in the campaign
// database, into the app. Rows and the jobs that act on them are written in
// one transaction, so a campaign cannot be approved without its work being
// queued, nor queued without being approved.
package queue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
)

// The two roles of the app process. A process that does both uses RoleWorker:
// a worker client can insert jobs too.
const (
	// RoleAPI builds an insert-only client: it enqueues jobs but never works
	// them.
	RoleAPI = "api"
	// RoleWorker builds a client that also works the send and default queues.
	RoleWorker = "worker"
)

const (
	defaultJobTimeout  = 45 * time.Second
	defaultRescueAfter = 60 * time.Second
	defaultRetention   = time.Minute
	// defaultQueueWorkers is the concurrency of the default queue, which runs
	// the materialise jobs: one page of a campaign's audience each, so a few
	// campaigns at once is plenty.
	defaultQueueWorkers = 10
)

// Options configures NewClient.
type Options struct {
	// Role is RoleAPI or RoleWorker.
	Role string
	// SMSWorkers and EmailWorkers are the concurrency of the two send queues.
	// Worker role only; each must be at least 1.
	SMSWorkers, EmailWorkers int
	// JobTimeout is how long one job may run before its context is cancelled.
	// Zero means 45 seconds.
	JobTimeout time.Duration
	// RescueAfter is how long a job may stay "running" before River assumes
	// its worker died and retries it. It must not be shorter than JobTimeout,
	// or a job still within its time limit would be handed out twice. Zero
	// means 60 seconds.
	RescueAfter time.Duration
	// Workers holds the job workers. Required for the worker role. The api
	// role may leave it nil; with it set, River refuses to insert a job whose
	// kind has no worker.
	Workers *river.Workers
	// PeriodicJobs are enqueued on a schedule by whichever instance is the
	// elected leader. Worker role only.
	PeriodicJobs []*river.PeriodicJob
	// CompletedJobRetention is how long River keeps a completed job before
	// deleting it. Zero means one minute: the jobs are bookkeeping, and the
	// completion sweep alone would leave about 43,000 of them a day under
	// River's one-day default. The messages table is the record that matters.
	CompletedJobRetention time.Duration
}

func (o Options) withDefaults() Options {
	if o.JobTimeout == 0 {
		o.JobTimeout = defaultJobTimeout
	}
	if o.RescueAfter == 0 {
		o.RescueAfter = defaultRescueAfter
	}
	if o.CompletedJobRetention == 0 {
		o.CompletedJobRetention = defaultRetention
	}
	return o
}

func (o Options) validate() error {
	var errs []error
	if o.Role != RoleAPI && o.Role != RoleWorker {
		errs = append(errs, fmt.Errorf("role must be %q or %q, got %q", RoleAPI, RoleWorker, o.Role))
	}
	if o.JobTimeout <= 0 {
		errs = append(errs, fmt.Errorf("JobTimeout must be positive, got %s", o.JobTimeout))
	}
	if o.RescueAfter < o.JobTimeout {
		errs = append(errs, fmt.Errorf("RescueAfter (%s) must not be shorter than JobTimeout (%s): a job still within its time limit would be rescued and run twice", o.RescueAfter, o.JobTimeout))
	}
	if o.CompletedJobRetention < 0 {
		// River reads -1 as "never delete", which would grow river_job without bound.
		errs = append(errs, fmt.Errorf("CompletedJobRetention must be positive, got %s", o.CompletedJobRetention))
	}
	if o.Role == RoleWorker {
		if o.SMSWorkers < 1 {
			errs = append(errs, fmt.Errorf("SMSWorkers must be at least 1, got %d", o.SMSWorkers))
		}
		if o.EmailWorkers < 1 {
			errs = append(errs, fmt.Errorf("EmailWorkers must be at least 1, got %d", o.EmailWorkers))
		}
		if o.Workers == nil {
			errs = append(errs, errors.New("a workers bundle is required for the worker role"))
		}
	}
	return errors.Join(errs...)
}

// NewClient builds the River client for a role. It does not start it.
//
// The api role gets an insert-only client: no queues, so it never fetches or
// works a job. The worker role works send_sms, send_email and the default
// queue with the configured concurrency.
func NewClient(pool *pgxpool.Pool, o Options, log *slog.Logger) (*river.Client[pgx.Tx], error) {
	o = o.withDefaults()
	if err := o.validate(); err != nil {
		return nil, fmt.Errorf("queue: invalid options: %w", err)
	}
	cfg := o.riverConfig(log)
	client, err := river.NewClient(riverpgxv5.New(pool), cfg)
	if err != nil {
		return nil, fmt.Errorf("queue: create river client: %w", err)
	}
	return client, nil
}

// riverConfig maps the options to River's config. It is separate from
// NewClient so a test can read the config back: a built client does not expose it.
func (o Options) riverConfig(log *slog.Logger) *river.Config {
	cfg := &river.Config{
		Logger:               log,
		JobTimeout:           o.JobTimeout,
		RescueStuckJobsAfter: o.RescueAfter,
		Workers:              o.Workers,

		CompletedJobRetentionPeriod: o.CompletedJobRetention,
	}
	if o.Role == RoleWorker {
		cfg.PeriodicJobs = o.PeriodicJobs
		cfg.Queues = map[string]river.QueueConfig{
			QueueSMS:     {MaxWorkers: o.SMSWorkers},
			QueueEmail:   {MaxWorkers: o.EmailWorkers},
			QueueDefault: {MaxWorkers: defaultQueueWorkers},
		}
	}
	return cfg
}

// noopArgs and noopWorker exist only because River refuses to start a client
// whose Workers bundle is empty. It is a kind nothing ever inserts; the real
// workers (materialise, send) register alongside it as they arrive.
type noopArgs struct{}

func (noopArgs) Kind() string { return "noop" }

type noopWorker struct{ river.WorkerDefaults[noopArgs] }

func (noopWorker) Work(context.Context, *river.Job[noopArgs]) error { return nil }

// NewWorkers returns the workers bundle the app registers its job workers in.
// It starts with a placeholder worker so a client can start before any real
// worker exists.
func NewWorkers() *river.Workers {
	w := river.NewWorkers()
	river.AddWorker(w, noopWorker{})
	return w
}
