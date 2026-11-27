package queue_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/arda-canli/campaign-composer/internal/campaign"
	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres/pgtest"
)

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// migrated returns a pool on a database with the campaign schema and River's
// tables, the way the app's startup leaves it.
func migrated(t *testing.T) *pgxpool.Pool {
	t.Helper()
	_, pool := pgtest.New(t)
	if err := postgres.Migrate(t.Context(), pool, campaign.MigrationsFS, campaign.MigrationsDir); err != nil {
		t.Fatalf("goose: %v", err)
	}
	if err := queue.Migrate(t.Context(), pool, discard()); err != nil {
		t.Fatalf("river: %v", err)
	}
	return pool
}

func workerOptions() queue.Options {
	return queue.Options{Role: queue.RoleWorker, SMSWorkers: 2, EmailWorkers: 2, Workers: queue.NewWorkers()}
}

// insertTx runs fn in a transaction that is committed or rolled back.
func insertTx(t *testing.T, pool *pgxpool.Pool, commit bool, fn func(ctx context.Context, tx pgx.Tx)) {
	t.Helper()
	tx, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	fn(t.Context(), tx)
	if !commit {
		return
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// startWorker starts a worker-role client and stops it when the test ends.
func startWorker(t *testing.T, pool *pgxpool.Pool, o queue.Options) *river.Client[pgx.Tx] {
	t.Helper()
	client, err := queue.NewClient(pool, o, discard())
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if err := client.Start(t.Context()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 10*time.Second)
		defer cancel()
		if err := client.StopAndCancel(ctx); err != nil {
			t.Errorf("stop: %v", err)
		}
	})
	return client
}
