package pgtest

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// fakeTB records Skip and Fatal the way the real testing.T does: both stop
// the calling goroutine. Embedding the nil interface means any method the
// code under test is not supposed to call panics instead of silently passing.
type fakeTB struct {
	testing.TB
	mu      sync.Mutex
	skipped bool
	failed  bool
	msg     string
}

func (f *fakeTB) Helper() {}

func (f *fakeTB) Skip(args ...any) {
	f.mu.Lock()
	f.skipped, f.msg = true, fmt.Sprint(args...)
	f.mu.Unlock()
	runtime.Goexit()
}

func (f *fakeTB) Fatal(args ...any) {
	f.mu.Lock()
	f.failed, f.msg = true, fmt.Sprint(args...)
	f.mu.Unlock()
	runtime.Goexit()
}

// runNew calls newFrom on its own goroutine so Goexit from Skip or Fatal ends
// only that goroutine, as it would end a test.
func runNew(t *fakeTB, env map[string]string) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		newFrom(t, func(k string) string { return env[k] })
	}()
	<-done
}

func TestNew_SkipsWithoutDatabaseURL(t *testing.T) {
	fake := &fakeTB{}
	runNew(fake, map[string]string{})

	if !fake.skipped || fake.failed {
		t.Fatalf("skipped=%v failed=%v, want skipped only", fake.skipped, fake.failed)
	}
	if !strings.Contains(fake.msg, "TEST_DATABASE_URL") {
		t.Errorf("skip message %q should name the variable to set", fake.msg)
	}
}

func TestNew_FailsWithoutDatabaseURLWhenRequired(t *testing.T) {
	for _, v := range []string{"1", "true"} {
		t.Run("REQUIRE_DB="+v, func(t *testing.T) {
			fake := &fakeTB{}
			runNew(fake, map[string]string{"REQUIRE_DB": v})

			if !fake.failed || fake.skipped {
				t.Fatalf("skipped=%v failed=%v, want failed only", fake.skipped, fake.failed)
			}
			if !strings.Contains(fake.msg, "TEST_DATABASE_URL") {
				t.Errorf("fatal message %q should name the variable to set", fake.msg)
			}
		})
	}
}

func TestNew_IgnoresFalseRequireDB(t *testing.T) {
	fake := &fakeTB{}
	runNew(fake, map[string]string{"REQUIRE_DB": "0"})
	if !fake.skipped {
		t.Fatalf("REQUIRE_DB=0 must still skip, got failed=%v", fake.failed)
	}
}

func TestNew_IsolatedDatabasesAreDropped(t *testing.T) {
	// Skip the whole test up front: a subtest that skips does not skip its
	// parent, which would then fail on the empty results.
	admin := adminPool(t)
	var names [2]string

	// The group finishes only when both parallel subtests and their cleanups
	// have run, so afterwards the databases must be gone.
	t.Run("group", func(t *testing.T) {
		for i := range names {
			t.Run(fmt.Sprint(i), func(t *testing.T) {
				t.Parallel()
				url, pool := New(t)
				ctx := t.Context()

				if err := pool.QueryRow(ctx, "SELECT current_database()").Scan(&names[i]); err != nil {
					t.Fatalf("current_database: %v", err)
				}
				if !strings.HasPrefix(names[i], "t_") {
					t.Errorf("database name %q should start with t_", names[i])
				}
				if !strings.Contains(url, names[i]) {
					t.Errorf("url should point at %q", names[i])
				}

				// A table created here must not leak into the sibling.
				marker := fmt.Sprintf("only_in_%d", i)
				if _, err := pool.Exec(ctx, "CREATE TABLE "+marker+" (id int)"); err != nil {
					t.Fatalf("create table: %v", err)
				}
				other := fmt.Sprintf("only_in_%d", 1-i)
				var exists bool
				if err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", other).Scan(&exists); err != nil {
					t.Fatalf("to_regclass: %v", err)
				}
				if exists {
					t.Errorf("table %s from the sibling test is visible", other)
				}
			})
		}
	})

	if names[0] == "" || names[0] == names[1] {
		t.Fatalf("databases should be distinct and non-empty, got %q and %q", names[0], names[1])
	}

	for _, n := range names {
		var exists bool
		if err := admin.QueryRow(t.Context(), "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)", n).Scan(&exists); err != nil {
			t.Fatalf("pg_database: %v", err)
		}
		if exists {
			t.Errorf("database %q was not dropped on cleanup", n)
		}
	}
}

func TestNew_DropsDatabaseEvenWithOpenConnections(t *testing.T) {
	admin := adminPool(t) // skips the whole test when there is no database
	var name string
	var stray *pgx.Conn
	t.Run("inner", func(t *testing.T) {
		url, _ := New(t)
		// A connection outside the pool that stays open across the cleanup:
		// DROP DATABASE ... WITH (FORCE) must terminate it rather than fail.
		conn, err := pgx.Connect(t.Context(), url)
		if err != nil {
			t.Fatalf("connect: %v", err)
		}
		stray = conn
		if err := conn.QueryRow(t.Context(), "SELECT current_database()").Scan(&name); err != nil {
			t.Fatalf("current_database: %v", err)
		}
	})
	t.Cleanup(func() { _ = stray.Close(context.Background()) })

	var exists bool
	if err := admin.QueryRow(t.Context(), "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)", name).Scan(&exists); err != nil {
		t.Fatalf("pg_database: %v", err)
	}
	if exists {
		t.Errorf("database %q still exists", name)
	}
}

// adminPool connects to the server named by TEST_DATABASE_URL, skipping when
// the integration database is not configured.
func adminPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		if requireDB(os.Getenv) {
			t.Fatal("TEST_DATABASE_URL is required")
		}
		t.Skip("TEST_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatalf("admin pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}
