package service

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/platform/health"
	"github.com/arda-canli/campaign-composer/internal/platform/logging"
	"github.com/arda-canli/campaign-composer/internal/platform/metrics"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres"
)

const (
	// migrateTimeout bounds waiting for another instance's migration lock
	// plus our own migrations, so a stuck peer fails startup instead of
	// hanging it.
	migrateTimeout = 2 * time.Minute
	// readinessTimeout bounds each readiness check, which keeps a probe from
	// outlasting the orchestrator's own probe timeout.
	readinessTimeout = 2 * time.Second
)

// Spec describes a service for Start.
type Spec struct {
	// Service is the "service" attribute on every log line.
	Service string
	Common
	// Migrations and MigrationsDir locate the service's embedded SQL.
	Migrations    fs.FS
	MigrationsDir string
	// Attrs are added to the "starting" log line, e.g. the role or mode.
	Attrs []slog.Attr
}

// Runtime is what every service has once it is up: a logger, a migrated
// database pool, and one metrics registry and readiness set shared by all of
// its HTTP servers.
type Runtime struct {
	Log      *slog.Logger
	Pool     *pgxpool.Pool
	Registry *prometheus.Registry
	Health   *health.Health
}

// Start builds the logger, logs the "starting" line, connects to Postgres
// (waiting for it to come up) and applies the service's migrations. Running
// migrations at startup is safe with several instances because Migrate
// serialises them. Call Close when done.
func Start(ctx context.Context, stdout io.Writer, s Spec) (*Runtime, error) {
	log := logging.New(stdout, logging.Options{Level: s.LogLevel, Format: s.LogFormat, Service: s.Service})
	LogStarting(ctx, log, s.Attrs...)

	// Clamped here as well as in LoadCommon, so a Spec built by hand cannot
	// ask for a negative or absurd pool.
	maxConns := int32(min(max(s.DBMaxConns, 0), maxDBMaxConns))
	// A minimum above the maximum is left for Connect to refuse: clamping it
	// would hide a configuration mistake.
	minConns := int32(min(max(s.DBMinConns, 0), maxDBMaxConns))
	pool, err := postgres.Connect(ctx, s.DatabaseURL.Value(), postgres.PoolOptions{MaxConns: maxConns, MinConns: minConns}, log)
	if err != nil {
		return nil, err
	}
	migrateCtx, cancel := context.WithTimeout(ctx, migrateTimeout)
	defer cancel()
	if err := postgres.Migrate(migrateCtx, pool, s.Migrations, s.MigrationsDir, postgres.WithLogger(log)); err != nil {
		pool.Close()
		return nil, fmt.Errorf("startup: %w", err)
	}

	hl := health.New(readinessTimeout)
	hl.Add("postgres", postgres.Ping(pool))
	return &Runtime{Log: log, Pool: pool, Registry: metrics.NewRegistry(), Health: hl}, nil
}

// Close releases the database pool.
func (r *Runtime) Close() { r.Pool.Close() }

// Server returns a server named name on addr, with the standard operational
// endpoints and middleware plus the routes added by routes (which may be
// nil). The name labels the server's HTTP metrics, so servers of one process
// stay distinguishable in the shared registry; it must therefore be unique per
// Runtime, or registering the second server's metrics panics.
func (r *Runtime) Server(name, addr string, routes func(mux *http.ServeMux)) Server {
	return Server{
		Name: name,
		Addr: addr,
		Handler: Handler(HandlerOptions{
			Name: name, Log: r.Log, Registry: r.Registry, Health: r.Health, Routes: routes,
		}),
	}
}
