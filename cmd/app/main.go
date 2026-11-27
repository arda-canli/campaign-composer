// Command app is the campaign backend. APP_ROLE selects what it runs: the
// "api" role serves the HTTP API, the "worker" role runs the send workers, and
// "all" (the default) does both in one process. The roles scale independently
// because they are the same binary started with different settings.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"time"

	"github.com/riverqueue/river"

	"github.com/arda-canli/campaign-composer/internal/campaign"
	"github.com/arda-canli/campaign-composer/internal/campaign/completer"
	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
	"github.com/arda-canli/campaign-composer/internal/campaign/reconciler"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/platform/service"
)

const (
	defaultHTTPAddr   = ":8080"
	defaultWorkerAddr = ":8081"

	roleAPI    = "api"
	roleWorker = "worker"
	roleAll    = "all"

	// defaultSendWorkers is per channel queue: the default cap of 100 sends a
	// second times the 500 ms the pacer books ahead, plus the time of a send.
	// 50 measured below the target rate.
	defaultSendWorkers = 64
	// defaultRatePerSec is each channel's cap (S1).
	defaultRatePerSec  = 100
	defaultJobTimeout  = 45 * time.Second
	defaultRescueAfter = 60 * time.Second
	// minReconcileStuckAfter is the least a message may be left before the
	// reconciler asks about it.
	minReconcileStuckAfter = 10 * time.Second

	// queueMigrateTimeout bounds waiting for another instance's migration
	// lock plus River's own migrations, like the goose step in service.Start.
	queueMigrateTimeout = 2 * time.Minute
	// Shutdown gives running jobs queueDrainTimeout to finish, then cancels
	// them and waits queueCancelTimeout. Together they stay under the ten
	// seconds a container runtime allows by default before it kills the
	// process, so a cut-off job is rescued by River instead of being killed
	// mid-write.
	queueDrainTimeout  = 6 * time.Second
	queueCancelTimeout = 2 * time.Second
)

func main() { service.Main("app", run) }

type appConfig struct {
	service.Common
	apiConfig
	Role string
	// WorkerAddr is where the worker role serves its health and metrics
	// endpoints, so it can be probed like any other service.
	WorkerAddr string
	// SMSWorkers and EmailWorkers are the concurrency of the two send queues.
	SMSWorkers, EmailWorkers int
	// JobTimeout is how long one job may run; RescueAfter is how long River
	// waits before it takes a "running" job back from a worker that died.
	JobTimeout, RescueAfter time.Duration

	CRMURL            string
	CRMToken          config.Secret
	SMSServiceURL     string
	SMSServiceToken   config.Secret
	EmailServiceURL   string
	EmailServiceToken config.Secret
	CompleterInterval time.Duration
	// ReconcileInterval is how often the reconciler looks for messages whose
	// delivery report was lost; ReconcileStuckAfter is how long a message must
	// have been accepted before it counts as lost; ReconcileGiveUpAfter is how
	// long after which a message the provider cannot resolve is failed.
	ReconcileInterval, ReconcileStuckAfter, ReconcileGiveUpAfter time.Duration

	// SMSRatePerSec and EmailRatePerSec are the per-channel send caps (S1).
	SMSRatePerSec, EmailRatePerSec int
	// PacerHeadroom is the share of a cap the pacer leaves unused; PacerHorizon
	// is how far ahead it books a slot. Zero is each one's own default.
	PacerHeadroom float64
	PacerHorizon  time.Duration
}

func (c appConfig) runsAPI() bool    { return c.Role == roleAPI || c.Role == roleAll }
func (c appConfig) runsWorker() bool { return c.Role == roleWorker || c.Role == roleAll }

// logName is the "service" attribute of every log line: the role when only
// one runs, "app" for the combined process.
func (c appConfig) logName() string {
	if c.Role == roleAll {
		return "app"
	}
	return c.Role
}

func loadConfig(getenv func(string) string) (appConfig, error) {
	l := config.New(getenv)
	common, commonErr := service.LoadCommon(l, defaultHTTPAddr)
	c := appConfig{
		Common:     common,
		Role:       l.OneOf("APP_ROLE", roleAll, roleAPI, roleWorker, roleAll),
		WorkerAddr: l.String("WORKER_HTTP_ADDR", defaultWorkerAddr),

		SMSWorkers:   l.Int("SMS_WORKERS", defaultSendWorkers),
		EmailWorkers: l.Int("EMAIL_WORKERS", defaultSendWorkers),
		JobTimeout:   l.Duration("JOB_TIMEOUT", defaultJobTimeout),
		RescueAfter:  l.Duration("RESCUE_STUCK_AFTER", defaultRescueAfter),

		CompleterInterval:    l.Duration("COMPLETER_INTERVAL", completer.DefaultInterval),
		ReconcileInterval:    l.Duration("RECONCILE_INTERVAL", reconciler.DefaultInterval),
		ReconcileStuckAfter:  l.Duration("RECONCILE_STUCK_AFTER", reconciler.DefaultStuckAfter),
		ReconcileGiveUpAfter: l.Duration("RECONCILE_GIVE_UP_AFTER", reconciler.DefaultGiveUpAfter),

		SMSRatePerSec:   l.Int("SMS_RATE_PER_SEC", defaultRatePerSec),
		EmailRatePerSec: l.Int("EMAIL_RATE_PER_SEC", defaultRatePerSec),
		PacerHeadroom:   l.Float("PACER_HEADROOM", 0),
		PacerHorizon:    l.Duration("PACER_HORIZON", 0),
	}
	servicesErr := c.loadServices(l)
	var apiErr error
	if c.runsAPI() {
		apiErr = c.loadAPI(l)
	}
	var addrErr error
	if err := service.CheckAddr(c.WorkerAddr); err != nil {
		addrErr = fmt.Errorf("WORKER_HTTP_ADDR: %w", err)
	}
	return c, service.ConfigError(l.Err(), commonErr, addrErr, servicesErr, apiErr, c.checkQueue(), c.checkPacer(), c.checkReconciler())
}

// loadServices reads where the crm and the two messaging services are and the
// tokens to present to them. Every role needs all three: the worker exports
// the audience, re-checks consent and sends, and the api reads the crm's
// catalog, counts audiences, probes the three for /v1/system and asks the two
// messaging services for their numbers.
func (c *appConfig) loadServices(l *config.Loader) error {
	c.CRMURL, c.CRMToken = l.Required("CRM_URL"), l.Secret("CRM_API_TOKEN", true)
	c.SMSServiceURL, c.SMSServiceToken = l.Required("SMS_SERVICE_URL"), l.Secret("SMS_SERVICE_TOKEN", true)
	c.EmailServiceURL, c.EmailServiceToken = l.Required("EMAIL_SERVICE_URL"), l.Secret("EMAIL_SERVICE_TOKEN", true)

	var errs []error
	for _, u := range []struct{ name, value string }{
		{"CRM_URL", c.CRMURL}, {"SMS_SERVICE_URL", c.SMSServiceURL}, {"EMAIL_SERVICE_URL", c.EmailServiceURL},
	} {
		// An unset one was already reported as missing. The value is not echoed:
		// a URL can carry credentials.
		if u.value != "" {
			if err := checkHTTPURL(u.value); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", u.name, err))
			}
		}
	}
	// River refuses a periodic job whose unique period is under a second, and
	// a job it cannot insert never runs.
	if c.CompleterInterval < time.Second {
		errs = append(errs, fmt.Errorf("COMPLETER_INTERVAL: must be at least 1s (got %s)", c.CompleterInterval))
	}
	return errors.Join(errs...)
}

// checkHTTPURL reports whether s is an http(s) URL with a host.
func checkHTTPURL(s string) error {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("must be an http(s) URL with a host")
	}
	return nil
}

// checkQueue validates the queue settings in terms of the variables that set
// them, so a bad deployment is told which one to fix. queue.NewClient checks
// the same rules again as the backstop. Values that failed to parse already
// have an error of their own and stay at their defaults here.
func (c appConfig) checkQueue() error {
	var errs []error
	// River allows at most 10,000 workers per queue.
	for name, n := range map[string]int{"SMS_WORKERS": c.SMSWorkers, "EMAIL_WORKERS": c.EmailWorkers} {
		if n < 1 || n > 10_000 {
			errs = append(errs, fmt.Errorf("%s: must be between 1 and 10000 (got %d)", name, n))
		}
	}
	if c.JobTimeout <= 0 {
		errs = append(errs, fmt.Errorf("JOB_TIMEOUT: must be positive (got %s)", c.JobTimeout))
	}
	if c.RescueAfter < c.JobTimeout {
		errs = append(errs, fmt.Errorf("RESCUE_STUCK_AFTER: %s is shorter than JOB_TIMEOUT %s; a job still within its time limit would be rescued and run twice", c.RescueAfter, c.JobTimeout))
	}
	return errors.Join(errs...)
}

// checkPacer validates the pacer settings in terms of the variables that set
// them. pacer.New checks the same rules again as the backstop. A value that
// failed to parse has an error of its own and stays at its default here.
func (c appConfig) checkPacer() error {
	var errs []error
	for name, n := range map[string]int{"SMS_RATE_PER_SEC": c.SMSRatePerSec, "EMAIL_RATE_PER_SEC": c.EmailRatePerSec} {
		if n < 1 || n > 10_000 {
			errs = append(errs, fmt.Errorf("%s: must be between 1 and 10000 (got %d)", name, n))
		}
	}
	// Written as a negated range so that NaN, which compares false with
	// everything, is refused.
	if !(c.PacerHeadroom >= 0 && c.PacerHeadroom < 0.5) {
		errs = append(errs, fmt.Errorf("PACER_HEADROOM: must be from 0 up to but not including 0.5 (got %v)", c.PacerHeadroom))
	}
	if c.PacerHorizon < 0 {
		errs = append(errs, fmt.Errorf("PACER_HORIZON: must not be negative (got %s)", c.PacerHorizon))
	}
	return errors.Join(errs...)
}

// checkReconciler validates the reconciler settings in terms of the variables
// that set them. A value that failed to parse has an error of its own and
// stays at its default here.
func (c appConfig) checkReconciler() error {
	var errs []error
	// River refuses a periodic job whose unique period is under a second, and
	// a job it cannot insert never runs.
	if c.ReconcileInterval < time.Second {
		errs = append(errs, fmt.Errorf("RECONCILE_INTERVAL: must be at least 1s (got %s)", c.ReconcileInterval))
	}
	// Below this the reconciler would ask about messages whose callback is
	// merely on its way: the mock's own delivery delay is up to 3s.
	if c.ReconcileStuckAfter < minReconcileStuckAfter {
		errs = append(errs, fmt.Errorf("RECONCILE_STUCK_AFTER: must be at least %s (got %s)", minReconcileStuckAfter, c.ReconcileStuckAfter))
	}
	// Every message would be given up on before it was asked about.
	if c.ReconcileGiveUpAfter < c.ReconcileStuckAfter {
		errs = append(errs, fmt.Errorf("RECONCILE_GIVE_UP_AFTER: %s is shorter than RECONCILE_STUCK_AFTER %s; a message would be given up on before it is asked about", c.ReconcileGiveUpAfter, c.ReconcileStuckAfter))
	}
	return errors.Join(errs...)
}

// run is the testable entry point; see service.RunFunc.
func run(ctx context.Context, args []string, getenv func(string) string, stdout io.Writer) error {
	return runWith(ctx, args, getenv, stdout, nil)
}

// runWith is run plus a hook that reports each bound listen address, which
// lets tests start the app on ephemeral ports.
func runWith(ctx context.Context, args []string, getenv func(string) string, stdout io.Writer, onListen service.ListenFunc) error {
	return runOverriding(ctx, args, getenv, stdout, onListen, overrides{})
}

// runOverriding is runWith plus the parts of the api role a test replaces.
func runOverriding(ctx context.Context, args []string, getenv func(string) string, stdout io.Writer, onListen service.ListenFunc, ov overrides) error {
	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "serve":
		return serve(ctx, getenv, stdout, onListen, ov)
	case "healthcheck":
		return healthcheck(ctx, getenv)
	default:
		return fmt.Errorf("unknown command %q (want serve or healthcheck)", cmd)
	}
}

func serve(ctx context.Context, getenv func(string) string, stdout io.Writer, onListen service.ListenFunc, ov overrides) (err error) {
	cfg, err := loadConfig(getenv)
	if err != nil {
		return err
	}
	rt, err := service.Start(ctx, stdout, service.Spec{
		Service:       cfg.logName(),
		Common:        cfg.Common,
		Migrations:    campaign.MigrationsFS,
		MigrationsDir: campaign.MigrationsDir,
		Attrs:         []slog.Attr{slog.String("role", cfg.Role)},
	})
	if err != nil {
		return err
	}
	// Closed last, after the queue client below has stopped using the pool.
	defer rt.Close()

	// service.Start ran goose; River's own tables come next, under the same
	// lock so api and worker starting together cannot interleave.
	migrateCtx, cancel := context.WithTimeout(ctx, queueMigrateTimeout)
	err = queue.Migrate(migrateCtx, rt.Pool, rt.Log)
	cancel()
	if err != nil {
		return fmt.Errorf("startup: %w", err)
	}

	// Everything that enqueues jobs (the approval service, and the materialise
	// worker for its next pages and send jobs) goes through an insert-only
	// client: one that has workers refuses to insert a job whose kind it has
	// no worker for, and which kinds a process works depends on its role.
	insertClient, err := queue.NewClient(rt.Pool, cfg.insertOnlyOptions(), rt.Log)
	if err != nil {
		return fmt.Errorf("startup: %w", err)
	}
	if cfg.runsWorker() {
		// Not err: the deferred stop below reports into the named result, and a
		// new err in this block would shadow it.
		workers, consent, buildErr := cfg.buildWorkers(rt, insertClient)
		if buildErr != nil {
			return fmt.Errorf("startup: %w", buildErr)
		}
		// Registered before the queue's own stop below, so it runs after it:
		// the send jobs use the batcher until the last one has finished.
		defer func() {
			consent.Close()
			rt.Log.InfoContext(ctx, "consent batcher closed")
		}()

		queueClient, clientErr := queue.NewClient(rt.Pool, cfg.queueOptions(workers), rt.Log)
		if clientErr != nil {
			return fmt.Errorf("startup: %w", clientErr)
		}
		// River treats cancelling Start's context as a hard stop, so jobs run
		// on a context that outlives the shutdown signal; Shutdown below
		// drains them first and cancels only the stragglers.
		if startErr := queueClient.Start(context.WithoutCancel(ctx)); startErr != nil {
			return fmt.Errorf("startup: start queue client: %w", startErr)
		}
		rt.Log.InfoContext(ctx, "queue client started", slog.Int("sms_workers", cfg.SMSWorkers), slog.Int("email_workers", cfg.EmailWorkers))
		defer func() {
			if stopErr := queue.Shutdown(ctx, queueClient, queueDrainTimeout, queueCancelTimeout, rt.Log); stopErr != nil {
				err = errors.Join(err, stopErr)
				return
			}
			rt.Log.InfoContext(ctx, "queue client stopped")
		}()
		rt.Health.Add("queue", queue.ReadyCheck(queueClient))
	} else {
		rt.Log.InfoContext(ctx, "queue client ready (insert-only)")
	}

	var servers []service.Server
	if cfg.runsAPI() {
		role, buildErr := cfg.buildAPI(ctx, rt, insertClient, ov)
		if buildErr != nil {
			return fmt.Errorf("startup: %w", buildErr)
		}
		// Registered after the queue's stop and the pool's close above, so it
		// runs before both: the compose runs and the live hub use the pool.
		defer role.shutdown(ctx)
		servers = append(servers, rt.Server(roleAPI, cfg.HTTPAddr, role.mountRoutes))
	}
	if cfg.runsWorker() {
		servers = append(servers, rt.Server(roleWorker, cfg.WorkerAddr, nil))
	}
	return service.Serve(ctx, rt.Log, onListen, servers...)
}

// insertOnlyOptions are the options of the client that only enqueues jobs.
func (c appConfig) insertOnlyOptions() queue.Options {
	return queue.Options{Role: queue.RoleAPI, JobTimeout: c.JobTimeout, RescueAfter: c.RescueAfter}
}

// queueOptions maps the config to the queue client's. A process that runs the
// worker role, alone or together with the api, builds a working client: it can
// insert jobs as well as work them. Only the api-only process is insert-only.
func (c appConfig) queueOptions(workers *river.Workers) queue.Options {
	o := c.insertOnlyOptions()
	if c.runsWorker() {
		o.Role = queue.RoleWorker
		o.SMSWorkers, o.EmailWorkers = c.SMSWorkers, c.EmailWorkers
		o.Workers = workers
		// The leader enqueues the sweep that completes finished campaigns, and
		// the reconciler that recovers messages whose delivery report was lost.
		o.PeriodicJobs = []*river.PeriodicJob{
			completer.PeriodicJob(c.CompleterInterval),
			reconciler.PeriodicJob(c.ReconcileInterval),
		}
	}
	return o
}

// healthcheck backs the container's HEALTHCHECK: the distroless image has no
// curl, so the binary probes itself. A worker-only container serves nothing on
// HTTP_ADDR, so its probe goes to WORKER_HTTP_ADDR instead.
func healthcheck(ctx context.Context, getenv func(string) string) error {
	l := config.New(getenv)
	role := l.OneOf("APP_ROLE", roleAll, roleAPI, roleWorker, roleAll)
	if err := l.Err(); err != nil {
		return err
	}
	if role == roleWorker {
		return service.HealthcheckEnv(ctx, getenv, "WORKER_HTTP_ADDR", defaultWorkerAddr)
	}
	return service.HealthcheckEnv(ctx, getenv, "HTTP_ADDR", defaultHTTPAddr)
}
