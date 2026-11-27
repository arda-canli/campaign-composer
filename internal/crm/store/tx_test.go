package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arda-canli/campaign-composer/internal/crm/crmtest"
)

func TestRead_RunsInAReadOnlyTransaction(t *testing.T) {
	s := New(crmtest.NewPool(t))

	// Defence in depth for rules.md A1: even a compiler bug could not write.
	err := s.read(t.Context(), func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM customers`)
		return err
	})

	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "25006" {
		t.Fatalf("err = %v, want SQLSTATE 25006 (read_only_sql_transaction)", err)
	}
}

func TestRead_StopsAStatementThatRunsTooLong(t *testing.T) {
	s := New(crmtest.NewPool(t), WithStatementTimeout(50*time.Millisecond))

	err := s.read(t.Context(), func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SELECT pg_sleep(30)`)
		return err
	})

	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", err)
	}
}

func TestRead_SettingsAreAppliedPerTransactionNotPerConnection(t *testing.T) {
	// One connection only, so the later query is certain to reuse the one the
	// settings were applied on.
	cfg := crmtest.NewPool(t).Config()
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	s := New(pool, WithStatementTimeout(50*time.Millisecond))

	settings := func() (string, string, string) {
		t.Helper()
		var timeout, jit, workers string
		err := pool.QueryRow(t.Context(),
			`SELECT current_setting('statement_timeout'), current_setting('jit'), current_setting('max_parallel_workers_per_gather')`).
			Scan(&timeout, &jit, &workers)
		if err != nil {
			t.Fatal(err)
		}
		return timeout, jit, workers
	}
	wantTimeout, wantJIT, wantWorkers := settings()

	var inTx [3]string
	_ = s.read(t.Context(), func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx,
			`SELECT current_setting('statement_timeout'), current_setting('jit'), current_setting('max_parallel_workers_per_gather')`).
			Scan(&inTx[0], &inTx[1], &inTx[2])
	})
	if inTx != [3]string{"50ms", "off", "0"} {
		t.Errorf("inside the transaction: statement_timeout, jit, workers = %v, want 50ms, off, 0", inTx)
	}

	// A later user of the pool must not inherit them.
	if timeout, jit, workers := settings(); timeout != wantTimeout || jit != wantJIT || workers != wantWorkers {
		t.Errorf("settings leaked onto the pooled connection: %q %q %q, were %q %q %q",
			timeout, jit, workers, wantTimeout, wantJIT, wantWorkers)
	}
}

func TestRead_ADeadContextIsATimeout(t *testing.T) {
	s := New(crmtest.NewPool(t))
	ctx, cancel := context.WithDeadline(t.Context(), time.Unix(0, 1))
	defer cancel()

	err := s.read(ctx, func(context.Context, pgx.Tx) error { return nil })

	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", err)
	}
}

func TestRead_ACancelledContextIsNotATimeout(t *testing.T) {
	s := New(crmtest.NewPool(t))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err := s.read(ctx, func(context.Context, pgx.Tx) error { return nil })

	if errors.Is(err, ErrTimeout) || !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled and not ErrTimeout", err)
	}
}
