package postgres_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arda-canli/campaign-composer/internal/platform/postgres"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres/pgtest"
	"github.com/arda-canli/campaign-composer/internal/platform/retry"
)

const secret = "s3cr3t-pw"

// syncBuffer lets a logger be written from several goroutines while the test
// reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func newLogger(w io.Writer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// closedPort returns a loopback port nothing listens on.
func closedPort(t *testing.T) string {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	if err := ln.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return port
}

// fastBackoff keeps retry tests quick without faking time: the policy is real,
// only its delays are tiny.
var fastBackoff = retry.Policy{Base: 2 * time.Millisecond, Max: 10 * time.Millisecond, Multiplier: 2}

func TestConnect_SucceedsAndAppliesPoolSizes(t *testing.T) {
	url, _ := pgtest.New(t)

	pool, err := postgres.Connect(t.Context(), url, postgres.PoolOptions{MaxConns: 7, MinConns: 2, ConnectTimeout: 5 * time.Second}, newLogger(io.Discard))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(pool.Close)

	if err := pool.Ping(t.Context()); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	cfg := pool.Config()
	if cfg.MaxConns != 7 || cfg.MinConns != 2 {
		t.Errorf("MaxConns/MinConns = %d/%d, want 7/2", cfg.MaxConns, cfg.MinConns)
	}
}

func TestConnect_ZeroOptionsUseDefaults(t *testing.T) {
	url, _ := pgtest.New(t)

	pool, err := postgres.Connect(t.Context(), url, postgres.PoolOptions{}, newLogger(io.Discard))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if pool.Config().MaxConns < 1 {
		t.Errorf("MaxConns = %d, want a positive default", pool.Config().MaxConns)
	}
}

func TestConnect_UnreachableNamesHostNotPassword(t *testing.T) {
	dsn := fmt.Sprintf("postgres://app:%s@127.0.0.1:%s/appdb?sslmode=disable", secret, closedPort(t))
	logs := &syncBuffer{}
	var sleeps atomic.Int32

	pool, err := postgres.Connect(t.Context(), dsn, postgres.PoolOptions{
		ConnectTimeout: 300 * time.Millisecond,
		Backoff:        fastBackoff,
		Sleep: func(ctx context.Context, d time.Duration) error {
			sleeps.Add(1)
			return retry.Sleep(ctx, d)
		},
	}, newLogger(logs))

	if err == nil {
		pool.Close()
		t.Fatal("Connect succeeded against a closed port")
	}
	if pool != nil {
		t.Error("pool should be nil on failure")
	}
	for _, want := range []string{"127.0.0.1", "appdb"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q should name %q", err, want)
		}
	}
	if sleeps.Load() < 2 {
		t.Errorf("slept %d times, want the connection retried at least twice", sleeps.Load())
	}
	if strings.Contains(err.Error(), secret) || strings.Contains(logs.String(), secret) {
		t.Errorf("password leaked.\nerror: %v\nlogs: %s", err, logs.String())
	}
	if !strings.Contains(logs.String(), `"host":"127.0.0.1"`) {
		t.Errorf("retry log should carry the host, got %s", logs.String())
	}
}

func TestConnect_StopsWhenContextIsCancelled(t *testing.T) {
	dsn := fmt.Sprintf("postgres://app:%s@127.0.0.1:%s/appdb?sslmode=disable", secret, closedPort(t))
	ctx, cancel := context.WithCancel(t.Context())
	// Cancel from the first sleep: the loop is proven to be waiting between
	// attempts, and Connect must then return instead of retrying to the limit.
	sleep := func(ctx context.Context, d time.Duration) error {
		cancel()
		return retry.Sleep(ctx, d)
	}

	_, err := postgres.Connect(ctx, dsn, postgres.PoolOptions{ConnectTimeout: time.Minute, Backoff: fastBackoff, Sleep: sleep}, newLogger(io.Discard))

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want it to wrap context.Canceled", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("password leaked: %v", err)
	}
}

func TestConnect_RetriesUntilTheDatabaseAppears(t *testing.T) {
	realURL, _ := pgtest.New(t)
	backend, err := url.Parse(realURL)
	if err != nil {
		t.Fatal(err)
	}

	// Reserve a port, point Connect at it while nothing listens, and only
	// start forwarding to the real database after Connect has failed once:
	// the shape of "the database starts after us" in docker compose.
	port := closedPort(t)
	front := *backend
	front.Host = "127.0.0.1:" + port

	failedOnce := make(chan struct{})
	var once sync.Once
	sleep := func(ctx context.Context, d time.Duration) error {
		once.Do(func() { close(failedOnce) })
		return retry.Sleep(ctx, d)
	}

	type result struct {
		pool *pgxpool.Pool
		err  error
	}
	done := make(chan result, 1)
	go func() {
		pool, err := postgres.Connect(t.Context(), front.String(), postgres.PoolOptions{ConnectTimeout: 20 * time.Second, Backoff: fastBackoff, Sleep: sleep}, newLogger(io.Discard))
		done <- result{pool, err}
	}()

	select {
	case <-failedOnce:
	case <-t.Context().Done():
		t.Fatal("Connect never reported a failed attempt")
	}
	startProxy(t, "127.0.0.1:"+port, backend.Host)

	res := <-done
	if res.err != nil {
		t.Fatalf("Connect after the database appeared: %v", res.err)
	}
	t.Cleanup(res.pool.Close)
}

// startProxy forwards TCP connections on listenAddr to target until the test
// ends.
func startProxy(t *testing.T, listenAddr, target string) {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", listenAddr)
	if err != nil {
		t.Fatalf("proxy listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				up, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", target)
				if err != nil {
					return
				}
				defer up.Close()
				go func() { _, _ = io.Copy(up, c) }()
				_, _ = io.Copy(c, up)
			}()
		}
	}()
}

func TestConnect_RejectsBadInputWithoutLeakingThePassword(t *testing.T) {
	tests := []struct {
		name string
		dsn  string
		opts postgres.PoolOptions
	}{
		{"unparseable port", "postgres://app:" + secret + "@localhost:notaport/db", postgres.PoolOptions{}},
		{"not a url at all", "%%%" + secret, postgres.PoolOptions{}},
		{"min above max", "postgres://app:" + secret + "@localhost/db", postgres.PoolOptions{MaxConns: 2, MinConns: 3}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			logs := &syncBuffer{}
			_, err := postgres.Connect(t.Context(), tc.dsn, tc.opts, newLogger(logs))
			if err == nil {
				t.Fatal("Connect accepted bad input")
			}
			if strings.Contains(err.Error(), secret) || strings.Contains(logs.String(), secret) {
				t.Errorf("password leaked.\nerror: %v\nlogs: %s", err, logs.String())
			}
		})
	}
}

func TestCheckURL(t *testing.T) {
	if err := postgres.CheckURL("postgres://u:p@localhost:5432/db?sslmode=disable"); err != nil {
		t.Errorf("valid url rejected: %v", err)
	}
	err := postgres.CheckURL("postgres://app:" + secret + "@localhost:notaport/db")
	if !errors.Is(err, postgres.ErrInvalidURL) {
		t.Fatalf("err = %v, want ErrInvalidURL", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("password leaked: %v", err)
	}
}

func TestPing(t *testing.T) {
	_, pool := pgtest.New(t)
	check := postgres.Ping(pool)

	if err := check(t.Context()); err != nil {
		t.Fatalf("healthy pool: %v", err)
	}
	pool.Close()
	if err := check(t.Context()); err == nil {
		t.Error("a closed pool must fail the check")
	}
}

// migrations builds an in-memory migration directory.
func migrations(files map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for name, body := range files {
		fsys[name] = &fstest.MapFile{Data: []byte(body)}
	}
	return fsys
}

const (
	createItems = `-- +goose Up
CREATE TABLE items (id int PRIMARY KEY);
-- +goose Down
DROP TABLE items;
`
	seedItem = `-- +goose Up
INSERT INTO items (id) VALUES (1);
-- +goose Down
DELETE FROM items WHERE id = 1;
`
)

func count(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

func TestMigrate_AppliesOnceAndSecondCallIsANoOp(t *testing.T) {
	_, pool := pgtest.New(t)
	fsys := migrations(map[string]string{
		"sql/00001_items.sql": createItems,
		"sql/00002_seed.sql":  seedItem,
	})

	if err := postgres.Migrate(t.Context(), pool, fsys, "sql"); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	if n := count(t, pool, "SELECT count(*) FROM items"); n != 1 {
		t.Fatalf("items rows = %d, want 1", n)
	}

	if err := postgres.Migrate(t.Context(), pool, fsys, "sql"); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if n := count(t, pool, "SELECT count(*) FROM items"); n != 1 {
		t.Errorf("items rows after second Migrate = %d, want 1 (migrations must not re-run)", n)
	}
	if n := count(t, pool, "SELECT count(*) FROM goose_db_version WHERE version_id > 0"); n != 2 {
		t.Errorf("recorded versions = %d, want 2", n)
	}
}

func TestMigrate_AppliesMigrationsAddedLater(t *testing.T) {
	_, pool := pgtest.New(t)
	fsys := migrations(map[string]string{"sql/00001_items.sql": createItems})
	if err := postgres.Migrate(t.Context(), pool, fsys, "sql"); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}

	fsys["sql/00002_seed.sql"] = &fstest.MapFile{Data: []byte(seedItem)}
	if err := postgres.Migrate(t.Context(), pool, fsys, "sql"); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if n := count(t, pool, "SELECT count(*) FROM items"); n != 1 {
		t.Errorf("items rows = %d, want 1 (only the new migration should run)", n)
	}
}

func TestMigrate_ConcurrentCallersAllSucceedAndApplyOnce(t *testing.T) {
	_, pool := pgtest.New(t)
	// Warm up the history table first. goose has its own retry for creating it
	// concurrently, which would hide missing locking: the losers would sleep
	// through the winner's whole migration.
	if err := postgres.Migrate(t.Context(), pool, migrations(map[string]string{"sql/00001_items.sql": createItems}), "sql"); err != nil {
		t.Fatalf("warm-up Migrate: %v", err)
	}
	// pg_sleep keeps the first caller inside its migration long enough that
	// the others really do contend for the lock; without it, the duplicate
	// INSERT would make a second runner fail.
	fsys := migrations(map[string]string{
		"sql/00001_items.sql": createItems,
		"sql/00002_slow.sql": `-- +goose Up
SELECT pg_sleep(0.3);
INSERT INTO items (id) VALUES (1);
-- +goose Down
DELETE FROM items;
`,
	})

	const callers = 3
	var wg sync.WaitGroup
	errs := make([]error, callers)
	start := make(chan struct{})
	for i := range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = postgres.Migrate(t.Context(), pool, fsys, "sql")
		}()
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("caller %d: %v", i, err)
		}
	}
	if n := count(t, pool, "SELECT count(*) FROM items"); n != 1 {
		t.Errorf("items rows = %d, want 1 (the slow migration must run exactly once)", n)
	}
}

func TestMigrate_TableNameIsPerCall(t *testing.T) {
	_, pool := pgtest.New(t)
	a := migrations(map[string]string{"m/00001_a.sql": "-- +goose Up\nCREATE TABLE a (id int);\n"})
	b := migrations(map[string]string{"m/00001_b.sql": "-- +goose Up\nCREATE TABLE b (id int);\n"})

	if err := postgres.Migrate(t.Context(), pool, a, "m", postgres.WithTableName("goose_a")); err != nil {
		t.Fatalf("Migrate a: %v", err)
	}
	// Same version number, different set: only a separate history table lets
	// both apply.
	if err := postgres.Migrate(t.Context(), pool, b, "m", postgres.WithTableName("goose_b")); err != nil {
		t.Fatalf("Migrate b: %v", err)
	}
	for _, table := range []string{"a", "b", "goose_a", "goose_b"} {
		if n := count(t, pool, "SELECT count(*) FROM pg_tables WHERE tablename = $1", table); n != 1 {
			t.Errorf("table %s missing", table)
		}
	}
	if n := count(t, pool, "SELECT count(*) FROM pg_tables WHERE tablename = 'goose_db_version'"); n != 0 {
		t.Error("the default history table should not exist when a name was given")
	}
}

func TestMigrate_FailureNamesTheMigrationAndStops(t *testing.T) {
	_, pool := pgtest.New(t)
	fsys := migrations(map[string]string{
		"sql/00001_items.sql":  createItems,
		"sql/00002_broken.sql": "-- +goose Up\nINSERT INTO no_such_table VALUES (1);\n",
		"sql/00003_never.sql":  "-- +goose Up\nCREATE TABLE never (id int);\n",
	})

	err := postgres.Migrate(t.Context(), pool, fsys, "sql")

	if err == nil {
		t.Fatal("Migrate succeeded with a broken migration")
	}
	if !strings.Contains(err.Error(), "00002_broken.sql") {
		t.Errorf("error %q should name the failing file", err)
	}
	if n := count(t, pool, "SELECT count(*) FROM pg_tables WHERE tablename = 'never'"); n != 0 {
		t.Error("migrations after the failed one must not run")
	}
	if n := count(t, pool, "SELECT count(*) FROM pg_tables WHERE tablename = 'items'"); n != 1 {
		t.Error("migrations before the failed one stay applied")
	}
}

func TestMigrate_MissingDirectoryIsAnError(t *testing.T) {
	_, pool := pgtest.New(t)
	err := postgres.Migrate(t.Context(), pool, migrations(map[string]string{"sql/00001_items.sql": createItems}), "nope")
	if err == nil {
		t.Fatal("Migrate with an empty directory should fail rather than silently do nothing")
	}
}

func TestMigrate_LogsWhatItApplied(t *testing.T) {
	_, pool := pgtest.New(t)
	logs := &syncBuffer{}
	fsys := migrations(map[string]string{"sql/00001_items.sql": createItems})

	if err := postgres.Migrate(t.Context(), pool, fsys, "sql", postgres.WithLogger(newLogger(logs))); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if !strings.Contains(logs.String(), "00001_items.sql") {
		t.Errorf("log should name the applied migration, got %s", logs.String())
	}
}

func TestMigrate_WorksWithASingleConnectionPool(t *testing.T) {
	rawURL, _ := pgtest.New(t)
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("pool_max_conns", "1")
	u.RawQuery = q.Encode()
	// The migration lock must not use up the pool's only connection while the
	// migration itself needs one.
	pool, err := pgxpool.New(t.Context(), u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	if err := postgres.Migrate(t.Context(), pool, migrations(map[string]string{"sql/00001_items.sql": createItems}), "sql"); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if n := count(t, pool, "SELECT count(*) FROM pg_tables WHERE tablename = 'items'"); n != 1 {
		t.Error("items table missing")
	}
}
