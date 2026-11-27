// Package postgres opens pgx connection pools and applies embedded goose
// migrations, with the retry and safety behaviour every service needs at
// startup.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arda-canli/campaign-composer/internal/platform/health"
	"github.com/arda-canli/campaign-composer/internal/platform/retry"
)

const (
	defaultMaxConns       = 10
	defaultConnectTimeout = 30 * time.Second
)

// ErrInvalidURL means a connection string could not be parsed. It carries no
// detail on purpose: pgx and net/url echo parts of the input, and the input
// holds the password.
var ErrInvalidURL = errors.New("not a valid PostgreSQL connection string")

// PoolOptions tunes Connect. The zero value is usable.
type PoolOptions struct {
	// MaxConns caps open connections. Zero means 10.
	MaxConns int32
	// MinConns is how many connections the pool keeps open. It must not
	// exceed MaxConns.
	MinConns int32
	// ConnectTimeout bounds the wait for the first successful connection,
	// across all retries. Zero means 30 seconds.
	ConnectTimeout time.Duration
	// Backoff spaces the connection attempts. The zero value means
	// 250 ms doubling to 5 s with equal jitter.
	Backoff retry.Policy
	// Sleep waits between attempts; nil uses a real timer. Tests inject it.
	Sleep retry.SleepFunc
}

func (o PoolOptions) withDefaults() PoolOptions {
	if o.MaxConns == 0 {
		o.MaxConns = defaultMaxConns
	}
	if o.ConnectTimeout == 0 {
		o.ConnectTimeout = defaultConnectTimeout
	}
	if o.Backoff.Base == 0 {
		o.Backoff = retry.Policy{Base: 250 * time.Millisecond, Max: 5 * time.Second, Multiplier: 2, Jitter: retry.EqualJitter}
	}
	return o
}

// CheckURL reports whether raw parses as a connection string. The error never
// contains any part of raw, so it is safe to log and to show to users.
func CheckURL(raw string) error {
	_, err := parseConfig(raw)
	return err
}

func parseConfig(raw string) (*pgxpool.Config, error) {
	cfg, err := pgxpool.ParseConfig(raw)
	if err != nil {
		return nil, ErrInvalidURL
	}
	return cfg, nil
}

// Connect opens a pool and waits until the database answers. In a container
// stack the database is often still starting when a service is, so the first
// connection is retried with backoff until o.ConnectTimeout. After that the
// pool reconnects on its own.
//
// Errors and logs name the host and database but never the password.
func Connect(ctx context.Context, rawURL string, o PoolOptions, log *slog.Logger) (*pgxpool.Pool, error) {
	o = o.withDefaults()
	if o.MaxConns < 1 || o.MinConns < 0 || o.MinConns > o.MaxConns {
		return nil, fmt.Errorf("postgres: invalid pool size: MinConns %d, MaxConns %d", o.MinConns, o.MaxConns)
	}
	cfg, err := parseConfig(rawURL)
	if err != nil {
		return nil, fmt.Errorf("postgres: %w", err)
	}
	cfg.MaxConns, cfg.MinConns = o.MaxConns, o.MinConns
	host, database := cfg.ConnConfig.Host, cfg.ConnConfig.Database
	target := slog.Group("db", slog.String("host", host), slog.String("database", database))

	// NewWithConfig does not dial, so the pool can be built once and Ping
	// retried: each Ping makes the pool attempt a fresh connection.
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("postgres: open pool for host %q database %q: %w", host, database, err)
	}

	connectCtx, cancel := context.WithTimeout(ctx, o.ConnectTimeout)
	defer cancel()

	var lastErr error
	err = retry.Do(connectCtx, o.Backoff, math.MaxInt, o.Sleep, func(ctx context.Context, attempt int) error {
		if err := pool.Ping(ctx); err != nil {
			lastErr = err
			log.WarnContext(ctx, "postgres not ready, will retry", target, slog.Int("attempt", attempt), slog.String("error", err.Error()))
			return err
		}
		return nil
	})
	if err != nil {
		pool.Close()
		cause := lastErr
		if ctxErr := ctx.Err(); ctxErr != nil {
			cause = ctxErr // the caller gave up; say so rather than "timed out"
		}
		if cause == nil {
			cause = err
		}
		return nil, fmt.Errorf("postgres: connect to host %q database %q within %s: %w", host, database, o.ConnectTimeout, cause)
	}
	log.InfoContext(ctx, "postgres connected", target, slog.Int("max_conns", int(o.MaxConns)))
	return pool, nil
}

// Ping returns a readiness check that round-trips to the database.
func Ping(pool *pgxpool.Pool) health.Check {
	return func(ctx context.Context) error { return pool.Ping(ctx) }
}
