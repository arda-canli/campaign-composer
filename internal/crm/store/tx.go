package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	pgerrForeignKeyViolation = "23503"
	pgerrQueryCanceled       = "57014"
)

// read runs fn in a read-only transaction with the statement timeout applied.
// fn must use the context it is given: it carries the deadline.
func (s *Store) read(ctx context.Context, fn func(context.Context, pgx.Tx) error) error {
	return s.run(ctx, pgx.ReadOnly, fn)
}

// write runs fn in a read-write transaction with the statement timeout applied.
func (s *Store) write(ctx context.Context, fn func(context.Context, pgx.Tx) error) error {
	return s.run(ctx, pgx.ReadWrite, fn)
}

// run is the one place a query reaches the database. The limit is set with
// set_config(..., is_local => true): it ends with the transaction, so it can
// never leak onto the pooled connection and into another caller's query.
func (s *Store) run(ctx context.Context, mode pgx.TxAccessMode, fn func(context.Context, pgx.Tx) error) error {
	ctx, cancel := context.WithTimeout(ctx, s.timeout+timeoutGrace)
	defer cancel()

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: mode})
	if err != nil {
		return classify(err)
	}
	defer func() {
		// The caller's context may be what failed, so the rollback gets its own.
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
		defer cancel()
		_ = tx.Rollback(rbCtx) // a no-op after a successful commit
	}()

	// Two planner settings are changed for the transaction, both because our
	// queries are short. jit is off: the JIT compiler is triggered by the
	// planner's cost estimate, which the correlated subqueries inflate, and then
	// spends more time compiling than the query takes to run. Parallel workers
	// are off: starting them costs more than they save on a query of this size,
	// and they take turns from a small server-wide pool that concurrent
	// requests would then fight over.
	if _, err := tx.Exec(ctx, `SELECT set_config('statement_timeout', $1, true),
			set_config('jit', 'off', true),
			set_config('max_parallel_workers_per_gather', '0', true)`,
		strconv.FormatInt(s.timeout.Milliseconds(), 10)); err != nil {
		return classify(err)
	}
	if err := fn(ctx, tx); err != nil {
		return classify(err)
	}
	return classify(tx.Commit(ctx))
}

// classify turns both ways a query can run out of time (the server's
// statement timeout and the client's context deadline) into ErrTimeout.
// A cancelled context stays a cancellation: the caller gave up, nothing was slow.
func classify(err error) error {
	if err == nil {
		return nil
	}
	var pgErr *pgconn.PgError
	if errors.Is(err, context.DeadlineExceeded) ||
		(errors.As(err, &pgErr) && pgErr.Code == pgerrQueryCanceled && strings.Contains(pgErr.Message, "statement timeout")) {
		return fmt.Errorf("%w: %w", ErrTimeout, err)
	}
	return err
}
