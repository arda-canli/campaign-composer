// Package providertest starts a real provider service (the production
// handler chain over a real, migrated Postgres database) behind an
// httptest server, so tests of the API and of its clients exercise the code
// that ships rather than a stand-in.
package providertest

import (
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/platform/health"
	"github.com/arda-canli/campaign-composer/internal/platform/logging"
	"github.com/arda-canli/campaign-composer/internal/platform/metrics"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres/pgtest"
	"github.com/arda-canli/campaign-composer/internal/platform/service"
	"github.com/arda-canli/campaign-composer/internal/platform/service/servicetest"
	"github.com/arda-canli/campaign-composer/internal/provider"
)

// Options configures Start. Only Token is required.
type Options struct {
	// Channel defaults to sms.
	Channel contract.Channel
	// Mode is the value of the "mode" metric label; it defaults to "mock".
	Mode string
	// Token is the bearer token the server accepts; TokenNext is the
	// optional second one used during rotation.
	Token, TokenNext string
	// NewUUID overrides id generation.
	NewUUID func() (uuid.UUID, error)
	// Mock, when set, turns on the mock's realism (latency, rate limit,
	// faults, magic recipients, stats). Start fills in the channel, the fake
	// clock and the metrics when they are left empty, so a test only sets
	// what it is about: usually RateLimit, Faults and a no-op Sleep.
	Mock *provider.MockOptions
	// Planner, when set, gives every accepted message a planned fate.
	Planner *provider.Planner
}

// Server is a running provider service.
type Server struct {
	// URL is the base URL, e.g. http://127.0.0.1:12345.
	URL string
	// Token is the bearer token that is accepted.
	Token string
	// Pool is the service's database, for assertions on stored rows.
	Pool *pgxpool.Pool
	// Clock stamps accepted_at; tests advance it instead of sleeping.
	Clock *clock.Fake
	// Registry holds the service's metrics.
	Registry *prometheus.Registry
	// Logs captures the service's JSON log output, debug level included.
	Logs *servicetest.Buffer
}

// Start runs a provider on a fresh database (skipping or failing the test the
// way pgtest does when there is none) and stops it when the test ends.
func Start(t testing.TB, o Options) *Server {
	t.Helper()
	if o.Channel == "" {
		o.Channel = contract.ChannelSMS
	}
	if o.Mode == "" {
		o.Mode = "mock"
	}

	_, pool := pgtest.New(t)
	if err := postgres.Migrate(t.Context(), pool, provider.MigrationsFS, provider.MigrationsDir); err != nil {
		t.Fatalf("providertest: migrate: %v", err)
	}

	clk := clock.NewFake(time.Date(2026, 11, 26, 9, 30, 0, 0, time.UTC))
	logs := &servicetest.Buffer{}
	log := logging.New(logs, logging.Options{Level: slog.LevelDebug, Format: "json", Service: string(o.Channel) + "-service"})
	reg := metrics.NewRegistry()

	var mock *provider.Mock
	if o.Mock != nil {
		mo := *o.Mock
		mo.Channel = o.Channel
		if mo.Clock == nil {
			mo.Clock = clk
		}
		if mo.Metrics == nil {
			mo.Metrics = provider.NewMockMetrics(reg, o.Channel)
		}
		var err error
		if mock, err = provider.NewMock(mo); err != nil {
			t.Fatalf("providertest: %v", err)
		}
	}
	svc, err := provider.NewService(provider.ServiceOptions{
		Channel: o.Channel, Store: provider.NewPostgresStore(pool), Clock: clk, NewUUID: o.NewUUID,
		Planner: o.Planner, Mock: mock, Log: log,
	})
	if err != nil {
		t.Fatalf("providertest: %v", err)
	}
	api, err := provider.NewAPI(provider.APIOptions{
		Service: svc,
		Tokens:  []config.Secret{config.Secret(o.Token), config.Secret(o.TokenNext)},
		Metrics: provider.NewMetrics(reg, o.Channel, o.Mode),
		Log:     log,
	})
	if err != nil {
		t.Fatalf("providertest: %v", err)
	}

	hl := health.New(time.Second)
	hl.Add("postgres", postgres.Ping(pool))
	srv := httptest.NewServer(service.Handler(service.HandlerOptions{
		Name: "http", Log: log, Registry: reg, Health: hl, Routes: api.Routes,
	}))
	t.Cleanup(srv.Close)

	return &Server{URL: srv.URL, Token: o.Token, Pool: pool, Clock: clk, Registry: reg, Logs: logs}
}
