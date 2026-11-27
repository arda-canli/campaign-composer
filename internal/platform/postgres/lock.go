package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// lock takes the migration advisory lock on a dedicated connection and returns
// it; the caller holds the lock until it closes the connection.
//
// The connection is hijacked from the pool, so it does not count against the
// pool's MaxConns while it sits idle holding the lock. That is what lets
// Migrate work on a pool of one.
func lock(ctx context.Context, pool *pgxpool.Pool) (*pgx.Conn, error) {
	acquired, err := pool.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("postgres: acquire migration lock connection: %w", err)
	}
	conn := acquired.Hijack()
	// pg_advisory_lock blocks until the holder is done; ctx bounds the wait.
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", migrateLockID); err != nil {
		_ = conn.Close(context.WithoutCancel(ctx))
		return nil, fmt.Errorf("postgres: take migration lock: %w", err)
	}
	return conn, nil
}

// WithMigrationLock runs fn while holding the migration advisory lock, the
// same one Migrate takes, so fn is serialised against every other process
// migrating this database. Callers queue on it: whoever comes second finds
// the work done and has nothing left to do.
//
// It exists for schema steps that goose cannot run, such as River's own
// migrator, which must not interleave with goose or with another process's
// copy of itself. fn runs on ctx and may use the pool freely: the lock
// connection is not counted against it.
//
// The lock is session-scoped, so Postgres releases it if this process dies
// inside fn. It is released on return, on error and on panic. If ctx ends
// while waiting for the lock, fn does not run.
func WithMigrationLock(ctx context.Context, pool *pgxpool.Pool, fn func(ctx context.Context) error) error {
	lockConn, err := lock(ctx, pool)
	if err != nil {
		return err
	}
	// Closing the session is what releases the advisory lock; it is also the
	// only release that is certain to happen when ctx was cancelled.
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), unlockTimeout)
		defer cancel()
		_ = lockConn.Close(closeCtx)
	}()
	return fn(ctx)
}
