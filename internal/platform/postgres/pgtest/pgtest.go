// Package pgtest gives integration tests their own throwaway Postgres
// database, created on the server named by TEST_DATABASE_URL.
//
// A database per test (rather than a schema or a transaction) lets code that
// opens several connections, runs migrations or uses advisory locks behave
// exactly as it does in production, while tests still run in parallel without
// seeing each other's data.
package pgtest

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	envURL     = "TEST_DATABASE_URL"
	envRequire = "REQUIRE_DB"

	// adminTimeout bounds CREATE and DROP DATABASE. Dropping with FORCE has to
	// terminate sessions, which can take a moment on a loaded CI host.
	adminTimeout = 30 * time.Second
	// maxConns keeps many parallel tests from exhausting the server's
	// max_connections.
	maxConns = 8
)

// New creates a fresh database named t_<random> on the server named by
// TEST_DATABASE_URL and returns its connection URL and a pool connected to it.
// Both the pool and the database are removed when the test ends.
//
// Without TEST_DATABASE_URL the test is skipped, so `go test ./...` works on a
// machine with no database. If REQUIRE_DB is true (as `make test` sets it) the
// test fails instead, because a silently skipped integration suite would make
// a green run meaningless.
func New(t testing.TB) (string, *pgxpool.Pool) {
	t.Helper()
	return newFrom(t, os.Getenv)
}

func newFrom(t testing.TB, getenv func(string) string) (string, *pgxpool.Pool) {
	t.Helper()

	adminURL := getenv(envURL)
	if adminURL == "" {
		if requireDB(getenv) {
			t.Fatal(envURL + " is not set but " + envRequire + " demands a database; run `make test`")
		}
		t.Skip(envURL + " is not set; skipping the integration test (run `make test` to include it)")
	}

	name := "t_" + strings.ToLower(rand.Text())
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), adminTimeout)
	defer cancel()

	if err := admin(ctx, adminURL, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatalf("pgtest: create database: %v", err)
	}
	// Registered before the pool's Close so it runs after it (cleanups are
	// last-in first-out): the pool is gone before the database is dropped.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
		defer cancel()
		// FORCE terminates connections a test leaked, so one forgotten Close
		// cannot leave the database behind.
		if err := admin(ctx, adminURL, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Errorf("pgtest: drop database %s: %v", name, err)
		}
	})

	testURL, err := withDatabase(adminURL, name)
	if err != nil {
		t.Fatalf("pgtest: %v", err)
	}
	cfg, err := pgxpool.ParseConfig(testURL)
	if err != nil {
		t.Fatalf("pgtest: parse url: %v", err)
	}
	cfg.MaxConns = maxConns
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("pgtest: open pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return testURL, pool
}

// requireDB reports whether REQUIRE_DB asks for a missing database to be an
// error. Unparseable values count as false: they must not break a laptop run.
func requireDB(getenv func(string) string) bool {
	v, err := strconv.ParseBool(getenv(envRequire))
	return err == nil && v
}

// admin runs one statement on a short-lived connection to the maintenance
// database. CREATE and DROP DATABASE cannot run inside a transaction, so a
// plain connection (not a pool) keeps them simple.
func admin(ctx context.Context, adminURL, stmt string) error {
	conn, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	if _, err := conn.Exec(ctx, stmt); err != nil {
		return err
	}
	return nil
}

// withDatabase returns rawURL pointing at database name.
func withDatabase(rawURL, name string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		// url.Error would echo the URL, password included.
		return "", fmt.Errorf("%s is not a valid URL", envURL)
	}
	u.Path = "/" + name
	return u.String(), nil
}
