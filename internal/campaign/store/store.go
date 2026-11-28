// Package store persists campaigns and messages in the campaign database.
//
// Its job is to make the state machines in package domain unbreakable: every
// status or state change is a guarded UPDATE that names the states it may
// start from, so a stale caller, a duplicate callback or a late worker
// response can never move a row backwards or out of a final state.
package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arda-canli/campaign-composer/internal/platform/clock"
)

// Errors callers react to. Each is wrapped with detail, so test with errors.Is.
var (
	// ErrNotFound means no row has the requested id.
	ErrNotFound = errors.New("not found")
	// ErrConflict means the row exists but is not in the state the caller
	// expected: a stale draft version, a campaign that already moved on, or a
	// lost race with a concurrent caller.
	ErrConflict = errors.New("conflict")
	// ErrInvalidTransition means the requested campaign status change is not
	// an edge of the state machine. It is a programming error, reported
	// before anything reaches the database.
	ErrInvalidTransition = errors.New("invalid transition")
	// ErrScheduled means the campaign is scheduled, so it cannot be edited,
	// composed or approved until the marketer unschedules it. It is a
	// conflict, but one that reloading does not fix, so an API names it.
	ErrScheduled = fmt.Errorf("the campaign is scheduled: %w", ErrConflict)
	// ErrBriefLocked means the brief cannot change any more: Claude has
	// drafted from it. It is a conflict, so an API answers it with a 409.
	ErrBriefLocked = fmt.Errorf("the brief is locked once Claude has drafted from it: %w", ErrConflict)
)

// rollbackTimeout bounds the rollback of an abandoned transaction, which must
// still happen when the caller's context is already cancelled.
const rollbackTimeout = 5 * time.Second

// Store is the campaign database.
type Store struct {
	pool  *pgxpool.Pool
	clock clock.Clock
}

// New returns a Store on pool. Every write stamps updated_at from clk, so
// tests control time.
func New(pool *pgxpool.Pool, clk clock.Clock) *Store {
	return &Store{pool: pool, clock: clk}
}

// InTx runs fn in a transaction: committed if fn returns nil, rolled back if
// it returns an error or panics (the panic continues after the rollback). It
// is the one transaction helper, so callers that insert River jobs in the same
// transaction as their rows share one commit.
func (s *Store) InTx(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	// After a successful Commit this is a harmless ErrTxClosed; on an error
	// or a panic it is what undoes fn's work.
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
		defer cancel()
		_ = tx.Rollback(ctx)
	}()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

// nullable maps "" to SQL NULL.
func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// orEmpty maps a nullable text column back to "".
func orEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// utc moves a timestamp to UTC: pgx returns local-zone times, and the rest of
// the system works in UTC.
func utc(t time.Time) time.Time { return t.UTC() }

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
