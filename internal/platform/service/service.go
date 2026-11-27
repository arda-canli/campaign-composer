// Package service holds the process scaffolding the three binaries share:
// common configuration, build info for the startup log line, the container
// healthcheck, and running several HTTP servers with one lifecycle.
//
// It exists so cmd/app, cmd/provider and cmd/crm differ only in what they
// serve, not in how they start, log and shut down.
package service

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"

	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/platform/logging"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres"
)

// Common holds the settings every binary reads.
type Common struct {
	// HTTPAddr is the listen address of the main HTTP server.
	HTTPAddr string
	// DatabaseURL is the Postgres connection string. It is a Secret because
	// it carries the password.
	DatabaseURL config.Secret
	LogLevel    slog.Level
	// LogFormat is "json" or "text".
	LogFormat string
	// DBMaxConns is the size of the database pool. Zero means the postgres
	// package's default; LoadCommon always fills it in.
	DBMaxConns int
	// DBMinConns is how many connections the pool keeps open. Zero means the
	// postgres package's default; it must not exceed DBMaxConns.
	DBMinConns int
}

// The database pool size is bounded: below 2 a worker process that holds one
// connection for River's own bookkeeping would have nothing left for jobs, and
// above 500 the process would not fit Postgres's usual max_connections anyway.
const (
	defaultDBMaxConns = 10
	minDBMaxConns     = 2
	maxDBMaxConns     = 500
)

// LoadCommon reads HTTP_ADDR, DATABASE_URL, DB_MAX_CONNS, DB_MIN_CONNS,
// LOG_LEVEL and LOG_FORMAT through l.
// Problems the loader detects are recorded on l; the ones it cannot express
// (a malformed address or URL, an unknown log level) are returned. Pass both
// to ConfigError after loading the binary's own settings, so one startup
// failure lists everything wrong.
func LoadCommon(l *config.Loader, defaultAddr string) (Common, error) {
	var errs []error
	c := Common{
		HTTPAddr:    l.String("HTTP_ADDR", defaultAddr),
		DatabaseURL: l.Secret("DATABASE_URL", true),
		LogFormat:   l.OneOf("LOG_FORMAT", "json", "json", "text"),
		// The app worker runs 64 + 64 send workers plus River's own
		// connections, so a service that does more than request/response work
		// raises this; the others keep the default.
		DBMaxConns: l.Int("DB_MAX_CONNS", defaultDBMaxConns),
		// Zero leaves the pool at the postgres package's default. A worker
		// that sleeps until its pacer slot raises it, so that waking up does
		// not mean queueing for a new connection.
		DBMinConns: l.Int("DB_MIN_CONNS", 0),
	}
	if c.DBMaxConns < minDBMaxConns || c.DBMaxConns > maxDBMaxConns {
		errs = append(errs, fmt.Errorf("DB_MAX_CONNS: must be from %d to %d, got %d", minDBMaxConns, maxDBMaxConns, c.DBMaxConns))
	}
	// Compared with the maximum in force, which is the default when
	// DB_MAX_CONNS is unset. A value that did not parse already has an error
	// of its own and reads as 0 here.
	if c.DBMinConns < 0 || c.DBMinConns > c.DBMaxConns {
		errs = append(errs, fmt.Errorf("DB_MIN_CONNS: must be from 0 to DB_MAX_CONNS (%d), got %d", c.DBMaxConns, c.DBMinConns))
	}
	if err := CheckAddr(c.HTTPAddr); err != nil {
		errs = append(errs, fmt.Errorf("HTTP_ADDR: %w", err))
	}
	// An empty URL was already reported as missing; only a present one is
	// checked here.
	if c.DatabaseURL != "" {
		if err := postgres.CheckURL(c.DatabaseURL.Value()); err != nil {
			errs = append(errs, fmt.Errorf("DATABASE_URL: %w", err))
		}
	}
	level, err := logging.ParseLevel(l.String("LOG_LEVEL", "info"))
	if err != nil {
		errs = append(errs, fmt.Errorf("LOG_LEVEL: %w", err))
	}
	c.LogLevel = level
	return c, errors.Join(errs...)
}

// CheckAddr validates a listen address of the form host:port, where host may
// be empty.
func CheckAddr(addr string) error {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("not a host:port address: %q", addr)
	}
	if n, err := strconv.Atoi(port); err != nil || n < 0 || n > 65535 {
		return fmt.Errorf("port must be a number from 0 to 65535: %q", addr)
	}
	return nil
}

// ConfigError joins the given problems into one error that lists each, or
// returns nil if there are none.
func ConfigError(errs ...error) error {
	joined := errors.Join(errs...)
	if joined == nil {
		return nil
	}
	return fmt.Errorf("invalid configuration:\n%w", joined)
}
