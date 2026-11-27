// Package apitest starts the real CRM API (the production handler chain over
// a real, migrated Postgres database) behind an httptest server, so tests of
// the API and of its clients exercise the code that ships rather than a
// stand-in.
package apitest

import (
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/crm/api"
	"github.com/arda-canli/campaign-composer/internal/crm/crmtest"
	"github.com/arda-canli/campaign-composer/internal/crm/store"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/platform/health"
	"github.com/arda-canli/campaign-composer/internal/platform/logging"
	"github.com/arda-canli/campaign-composer/internal/platform/metrics"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres"
	"github.com/arda-canli/campaign-composer/internal/platform/service"
	"github.com/arda-canli/campaign-composer/internal/platform/service/servicetest"
)

// DefaultToken is the bearer token Start accepts unless Options.Token says
// otherwise.
const DefaultToken = "crm-test-token-0123456789" //nolint:gosec // G101: a fixed token for throwaway test servers, not a credential

// Options configures Start. Everything is optional.
type Options struct {
	// Token is the bearer token the server accepts (DefaultToken when empty);
	// TokenNext is the optional second one used during rotation.
	Token, TokenNext string
	// Customers are inserted before the API starts, so its first catalog
	// already knows their cities.
	Customers []crmtest.Customer
}

// Server is a running CRM API.
type Server struct {
	// URL is the base URL, e.g. http://127.0.0.1:12345.
	URL string
	// Token is the bearer token that is accepted.
	Token string
	// Pool is the CRM's database, for adding customers and asserting on rows.
	Pool *pgxpool.Pool
	// Clock is the API's "now" (crmtest.Now); tests move it instead of sleeping.
	Clock *clock.Fake
	// Registry holds the service's metrics.
	Registry *prometheus.Registry
	// Logs captures the service's JSON log output, debug level included.
	Logs *servicetest.Buffer
	// API is the handler set, for RefreshCatalog.
	API *api.API
}

// Start runs the API on a fresh database (skipping or failing the test the way
// pgtest does when there is none) and stops it when the test ends.
func Start(t testing.TB, o Options) *Server {
	t.Helper()
	if o.Token == "" {
		o.Token = DefaultToken
	}

	pool := crmtest.NewPool(t)
	if len(o.Customers) > 0 {
		crmtest.AddMany(t, pool, o.Customers...)
	}

	clk := clock.NewFake(crmtest.Now())
	logs := &servicetest.Buffer{}
	log := logging.New(logs, logging.Options{Level: slog.LevelDebug, Format: "json", Service: "crm"})
	reg := metrics.NewRegistry()

	a, err := api.New(t.Context(), api.Options{
		Store:   store.New(pool),
		Tokens:  []config.Secret{config.Secret(o.Token), config.Secret(o.TokenNext)},
		Clock:   clk,
		Metrics: api.NewMetrics(reg),
		Log:     log,
	})
	if err != nil {
		t.Fatalf("apitest: %v", err)
	}

	hl := health.New(time.Second)
	hl.Add("postgres", postgres.Ping(pool))
	srv := httptest.NewServer(service.Handler(service.HandlerOptions{
		Name: "http", Log: log, Registry: reg, Health: hl, Routes: a.Routes,
	}))
	t.Cleanup(srv.Close)

	return &Server{URL: srv.URL, Token: o.Token, Pool: pool, Clock: clk, Registry: reg, Logs: logs, API: a}
}
