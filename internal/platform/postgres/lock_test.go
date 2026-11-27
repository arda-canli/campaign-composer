package postgres_test

import (
	"context"
	"errors"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arda-canli/campaign-composer/internal/platform/postgres"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres/pgtest"
)

func TestWithMigrationLock_RunsFnAndReturnsItsError(t *testing.T) {
	_, pool := pgtest.New(t)
	boom := errors.New("boom")

	var ran bool
	if err := postgres.WithMigrationLock(t.Context(), pool, func(ctx context.Context) error {
		ran = true
		return nil
	}); err != nil || !ran {
		t.Fatalf("WithMigrationLock = %v (ran=%v), want nil and fn run", err, ran)
	}

	err := postgres.WithMigrationLock(t.Context(), pool, func(context.Context) error { return boom })
	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want it to wrap the fn error", err)
	}
}

func TestWithMigrationLock_CallersNeverOverlap(t *testing.T) {
	_, pool := pgtest.New(t)

	const callers = 6
	var inside, maxInside atomic.Int32
	errs := make(chan error, callers)
	for range callers {
		go func() {
			errs <- postgres.WithMigrationLock(t.Context(), pool, func(ctx context.Context) error {
				n := inside.Add(1)
				defer inside.Add(-1)
				for {
					old := maxInside.Load()
					if n <= old || maxInside.CompareAndSwap(old, n) {
						break
					}
				}
				// A round trip keeps the holder inside long enough for the
				// others to arrive and contend, without sleeping.
				_, err := pool.Exec(ctx, "SELECT 1")
				return err
			})
		}()
	}
	for range callers {
		if err := <-errs; err != nil {
			t.Errorf("caller: %v", err)
		}
	}

	if m := maxInside.Load(); m != 1 {
		t.Errorf("up to %d callers were inside the lock at once, want 1", m)
	}
}

// Migrate and WithMigrationLock must queue on the same lock: that is what
// lets a River migration run strictly after (and never during) a goose one.
func TestWithMigrationLock_SharesTheLockWithMigrate(t *testing.T) {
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
	err := postgres.Migrate(ctx, pool, migrations(map[string]string{"sql/00001_items.sql": createItems}), "sql")
	if err == nil {
		t.Error("Migrate ran while another caller held the migration lock")
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatalf("holder: %v", err)
	}
	if err := postgres.Migrate(t.Context(), pool, migrations(map[string]string{"sql/00001_items.sql": createItems}), "sql"); err != nil {
		t.Errorf("Migrate after release: %v", err)
	}
}

func TestWithMigrationLock_WaitStopsWhenContextIsDone(t *testing.T) {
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

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	var ran bool
	err := postgres.WithMigrationLock(ctx, pool, func(context.Context) error { ran = true; return nil })

	if err == nil || ran {
		t.Errorf("err = %v, ran = %v; a waiter whose context expired must fail without running fn", err, ran)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("holder: %v", err)
	}
}

func TestWithMigrationLock_ReleasesAfterFnFailsOrPanics(t *testing.T) {
	_, pool := pgtest.New(t)

	_ = postgres.WithMigrationLock(t.Context(), pool, func(context.Context) error { return errors.New("fail") })
	func() {
		defer func() { _ = recover() }()
		_ = postgres.WithMigrationLock(t.Context(), pool, func(context.Context) error { panic("kaboom") })
	}()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := postgres.WithMigrationLock(ctx, pool, func(context.Context) error { return nil }); err != nil {
		t.Fatalf("lock was not released: %v", err)
	}
}

func TestWithMigrationLock_WorksOnASingleConnectionPool(t *testing.T) {
	// fn gets its connection from the pool while the lock connection is
	// parked: the lock must not use up the pool's only connection.
	_, pool := singleConnPool(t)

	err := postgres.WithMigrationLock(t.Context(), pool, func(ctx context.Context) error {
		_, err := pool.Exec(ctx, "SELECT 1")
		return err
	})
	if err != nil {
		t.Fatalf("WithMigrationLock: %v", err)
	}
}

// singleConnPool opens a pool limited to one connection on a fresh database.
func singleConnPool(t *testing.T) (string, *pgxpool.Pool) {
	t.Helper()
	rawURL, _ := pgtest.New(t)
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("pool_max_conns", "1")
	u.RawQuery = q.Encode()
	pool, err := pgxpool.New(t.Context(), u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return rawURL, pool
}
