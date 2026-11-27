package queue_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/campaign"
	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres/pgtest"
)

func TestMigrate_CreatesRiversTablesAndASecondRunIsANoOp(t *testing.T) {
	_, pool := pgtest.New(t)
	if err := postgres.Migrate(t.Context(), pool, campaign.MigrationsFS, campaign.MigrationsDir); err != nil {
		t.Fatal(err)
	}

	if err := queue.Migrate(t.Context(), pool, discard()); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}

	count := func(query string) int {
		var n int
		if err := pool.QueryRow(t.Context(), query).Scan(&n); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return n
	}
	if n := count("SELECT count(*) FROM pg_tables WHERE tablename IN ('river_job', 'river_leader', 'river_queue', 'river_migration')"); n != 4 {
		t.Fatalf("River tables present = %d of 4", n)
	}
	versions := count("SELECT count(*) FROM river_migration")

	if err := queue.Migrate(t.Context(), pool, discard()); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if got := count("SELECT count(*) FROM river_migration"); got != versions {
		t.Errorf("river_migration rows went from %d to %d on a second run", versions, got)
	}
}

// The app's startup is goose then River. Two processes starting together must
// both get through it.
func TestMigrate_ConcurrentStartupsBothSucceed(t *testing.T) {
	_, pool := pgtest.New(t)
	const startups = 4
	errs := make([]error, startups)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range startups {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := postgres.Migrate(t.Context(), pool, campaign.MigrationsFS, campaign.MigrationsDir); err != nil {
				errs[i] = err
				return
			}
			errs[i] = queue.Migrate(t.Context(), pool, discard())
		}()
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("startup %d: %v", i, err)
		}
	}
	var n int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM river_job").Scan(&n); err != nil {
		t.Errorf("river_job missing after concurrent startups: %v", err)
	}
}

// Migrate has to queue on the same lock goose uses; otherwise River's DDL
// could interleave with another process's goose run.
func TestMigrate_WaitsForTheMigrationLock(t *testing.T) {
	_, pool := pgtest.New(t)
	held, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- postgres.WithMigrationLock(t.Context(), pool, func(context.Context) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	err := queue.Migrate(ctx, pool, discard())

	if err == nil {
		t.Error("Migrate ran while the migration lock was held elsewhere")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := queue.Migrate(t.Context(), pool, discard()); err != nil {
		t.Errorf("Migrate after release: %v", err)
	}
}
