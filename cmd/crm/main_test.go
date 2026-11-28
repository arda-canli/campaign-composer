package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres/pgtest"
	"github.com/arda-canli/campaign-composer/internal/platform/service"
	"github.com/arda-canli/campaign-composer/internal/platform/service/servicetest"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

const apiToken = "crm-cmd-test-token-0123456789"

// start runs the crm on an ephemeral port against a fresh database.
func start(t *testing.T, args []string, stdout io.Writer) (*servicetest.Instance, *pgxpool.Pool, string) {
	t.Helper()
	url, pool := pgtest.New(t)
	inst := startOn(t, url, args, stdout, nil)
	return inst, pool, url
}

// startOn runs the crm against the database at url; extra overrides or adds
// environment variables.
func startOn(t *testing.T, url string, args []string, stdout io.Writer, extra map[string]string) *servicetest.Instance {
	t.Helper()
	vars := map[string]string{"DATABASE_URL": url, "HTTP_ADDR": "127.0.0.1:0", "CRM_API_TOKEN": apiToken}
	maps.Copy(vars, extra)
	env := envOf(vars)
	return servicetest.Start(t, []string{"http"}, func(ctx context.Context, on service.ListenFunc) error {
		return runWith(ctx, args, env, stdout, on)
	})
}

func TestRun_ServesOperationalEndpoints(t *testing.T) {
	// "serve" is the default subcommand, and also valid when spelled out.
	for _, args := range [][]string{nil, {"serve"}} {
		t.Run(strings.Join(append([]string{"args"}, args...), "="), func(t *testing.T) {
			t.Parallel()
			inst, _, _ := start(t, args, io.Discard)

			for _, path := range []string{"/healthz", "/readyz", "/metrics"} {
				if status, body := servicetest.Get(t, inst.URL("http")+path); status != 200 {
					t.Errorf("GET %s = %d: %s", path, status, body)
				}
			}
			if err := inst.Stop(); err != nil {
				t.Fatalf("shutdown: %v", err)
			}
		})
	}
}

func TestRun_MigratesTheCRMDatabase(t *testing.T) {
	_, pool, _ := start(t, nil, io.Discard)

	var owner string
	if err := pool.QueryRow(t.Context(), "SELECT service FROM schema_info").Scan(&owner); err != nil {
		t.Fatalf("schema_info: %v", err)
	}
	if owner != "crm" {
		t.Errorf("schema_info.service = %q, want crm", owner)
	}
}

func TestRun_StartingLine(t *testing.T) {
	logs := &servicetest.Buffer{}
	inst, _, url := start(t, nil, logs)
	if err := inst.Stop(); err != nil {
		t.Fatal(err)
	}

	var starting map[string]any
	for _, rec := range logs.Records(t) {
		if rec["msg"] == "starting" {
			starting = rec
		}
	}
	if starting == nil || starting["service"] != "crm" || starting["version"] == nil {
		t.Fatalf("starting line = %v\n%s", starting, logs)
	}
	if strings.Contains(logs.String(), url) || strings.Contains(logs.String(), "postgres://") {
		t.Errorf("the connection string reached the logs:\n%s", logs)
	}
}

// seedEnv is the minimum a seed run needs: the database, which it migrates itself.
func seedEnv(url string) func(string) string {
	return envOf(map[string]string{"DATABASE_URL": url})
}

var seedLine = regexp.MustCompile(`seeded (\d+) customers, (\d+) events, (\d+) consents`)
var exampleLine = regexp.MustCompile(`example rule .*: (\d+) customers, (\d+) SMS, (\d+) email`)

func countRows(t *testing.T, pool *pgxpool.Pool, table string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func TestSeed_LoadsTheDatabaseAndPrintsTheStats(t *testing.T) {
	url, pool := pgtest.New(t)
	var out bytes.Buffer

	args := []string{"seed", "--customers", "800", "--seed", "7", "--now", "2026-11-20"}
	if err := run(t.Context(), args, seedEnv(url), &out); err != nil {
		t.Fatalf("seed: %v\n%s", err, &out)
	}

	m := seedLine.FindStringSubmatch(out.String())
	if m == nil || m[1] != "800" || m[3] != "1600" {
		t.Fatalf("no stats line for 800 customers and 1600 consents in:\n%s", &out)
	}
	if got := countRows(t, pool, "customers"); got != 800 {
		t.Errorf("customers = %d, want 800", got)
	}
	if got := strconv.Itoa(countRows(t, pool, "customer_events")); got != m[2] {
		t.Errorf("events in the database = %s, stats say %s", got, m[2])
	}
	c := exampleLine.FindStringSubmatch(out.String())
	if c == nil {
		t.Fatalf("no case-rule line in:\n%s", &out)
	}
	if total, _ := strconv.Atoi(c[1]); total < 100 || total > 400 {
		t.Errorf("the example rule matches %d of 800, want a few hundred", total)
	}
	if strings.Contains(out.String(), url) || strings.Contains(out.String(), "postgres://") {
		t.Errorf("the connection string reached the output:\n%s", &out)
	}
}

func TestSeed_NowDefaultsToTheClock(t *testing.T) {
	url, pool := pgtest.New(t)
	today := time.Date(2026, time.March, 9, 17, 45, 0, 0, time.UTC)

	if err := seedCmd(t.Context(), []string{"--customers", "50"}, seedEnv(url), io.Discard, clock.NewFake(today)); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// The reference time is the clock's day, so the newest event is just before midnight of that day.
	var newest time.Time
	if err := pool.QueryRow(t.Context(), `SELECT max(occurred_at) FROM customer_events`).Scan(&newest); err != nil {
		t.Fatal(err)
	}
	midnight := today.Truncate(24 * time.Hour)
	if newest.After(midnight) || newest.Before(midnight.AddDate(0, 0, -5)) {
		t.Errorf("newest event %v, want in the days just before %v", newest, midnight)
	}
}

func TestSeed_SecondRunRefusesUnlessReset(t *testing.T) {
	url, pool := pgtest.New(t)
	base := []string{"seed", "--customers", "100", "--now", "2026-11-20"}
	if err := run(t.Context(), base, seedEnv(url), io.Discard); err != nil {
		t.Fatalf("first run: %v", err)
	}

	err := run(t.Context(), base, seedEnv(url), io.Discard)

	if err == nil || !strings.Contains(err.Error(), "--reset") {
		t.Fatalf("second run: err = %v, want a refusal that names --reset", err)
	}
	if got := countRows(t, pool, "customers"); got != 100 {
		t.Errorf("customers = %d after a refused run, want the original 100", got)
	}

	var out bytes.Buffer
	if err := run(t.Context(), []string{"seed", "--reset", "--customers", "150", "--now", "2026-11-20"}, seedEnv(url), &out); err != nil {
		t.Fatalf("run with --reset: %v", err)
	}
	if got := countRows(t, pool, "customers"); got != 150 {
		t.Errorf("customers = %d after --reset, want 150", got)
	}
}

// --if-empty is how compose seeds: the one-shot service runs on every
// `docker compose up`, and must be a no-op once the volume holds customers.

func TestSeed_IfEmptySeedsAnEmptyDatabase(t *testing.T) {
	url, pool := pgtest.New(t)
	var out bytes.Buffer

	args := []string{"seed", "--if-empty", "--customers", "120", "--now", "2026-11-20"}
	if err := run(t.Context(), args, seedEnv(url), &out); err != nil {
		t.Fatalf("seed --if-empty on an empty database: %v\n%s", err, &out)
	}

	if m := seedLine.FindStringSubmatch(out.String()); m == nil || m[1] != "120" {
		t.Errorf("no stats line for 120 customers in:\n%s", &out)
	}
	if got := countRows(t, pool, "customers"); got != 120 {
		t.Errorf("customers = %d, want 120", got)
	}
}

func TestSeed_IfEmptySkipsASeededDatabaseAndChangesNothing(t *testing.T) {
	url, pool := pgtest.New(t)
	first := []string{"seed", "--customers", "100", "--now", "2026-11-20"}
	if err := run(t.Context(), first, seedEnv(url), io.Discard); err != nil {
		t.Fatalf("first run: %v", err)
	}
	events, consents := countRows(t, pool, "customer_events"), countRows(t, pool, "consents")
	var out bytes.Buffer

	// A different size and seed: had the run not been skipped, it would show.
	again := []string{"seed", "--if-empty", "--customers", "150", "--seed", "9", "--now", "2026-11-20"}
	err := run(t.Context(), again, seedEnv(url), &out)

	if err != nil {
		t.Fatalf("seed --if-empty on a seeded database must succeed, got %v\n%s", err, &out)
	}
	if !strings.Contains(out.String(), "crm already seeded: 100 customers; skipping") {
		t.Errorf("no skip line naming the 100 existing customers in:\n%s", &out)
	}
	if seedLine.MatchString(out.String()) {
		t.Errorf("a skipped run printed the seeding stats:\n%s", &out)
	}
	if got := countRows(t, pool, "customers"); got != 100 {
		t.Errorf("customers = %d, want the original 100", got)
	}
	if got := countRows(t, pool, "customer_events"); got != events {
		t.Errorf("events = %d, want the original %d", got, events)
	}
	if got := countRows(t, pool, "consents"); got != consents {
		t.Errorf("consents = %d, want the original %d", got, consents)
	}
}

func TestSeed_IfEmptyOnlyOneOfTwoConcurrentRunsSeeds(t *testing.T) {
	url, pool := pgtest.New(t)
	args := []string{"seed", "--if-empty", "--customers", "200", "--now", "2026-11-20"}
	outs := [2]*bytes.Buffer{{}, {}}
	errs := make(chan error, len(outs))

	for _, out := range outs {
		go func() { errs <- run(t.Context(), args, seedEnv(url), out) }()
	}
	for range outs {
		if err := <-errs; err != nil {
			t.Errorf("a concurrent --if-empty run failed: %v", err)
		}
	}

	if got := countRows(t, pool, "customers"); got != 200 {
		t.Errorf("customers = %d, want 200 (seeded exactly once)", got)
	}
	seeded := 0
	for _, out := range outs {
		if seedLine.MatchString(out.String()) {
			seeded++
		}
	}
	if seeded != 1 {
		t.Errorf("%d runs report having seeded, want exactly 1", seeded)
	}
}

func TestSeed_IfEmptyCannotBeCombinedWithReset(t *testing.T) {
	url, pool := pgtest.New(t)
	if err := run(t.Context(), []string{"seed", "--customers", "50"}, seedEnv(url), io.Discard); err != nil {
		t.Fatal(err)
	}

	err := run(t.Context(), []string{"seed", "--if-empty", "--reset"}, seedEnv(url), io.Discard)

	if err == nil || !strings.Contains(err.Error(), "--if-empty") || !strings.Contains(err.Error(), "--reset") {
		t.Fatalf("err = %v, want a refusal that names both flags", err)
	}
	if got := countRows(t, pool, "customers"); got != 50 {
		t.Errorf("customers = %d, want the original 50: a refused run must not wipe anything", got)
	}
}

func TestSeed_RejectsBadArguments(t *testing.T) {
	url, _ := pgtest.New(t)

	tests := []struct {
		name string
		args []string
		want string
	}{
		{"unknown flag", []string{"seed", "--lots"}, "lots"},
		{"zero customers", []string{"seed", "--customers", "0"}, "customers"},
		{"negative customers", []string{"seed", "--customers", "-5"}, "customers"},
		{"too many customers", []string{"seed", "--customers", "20000000"}, "customers"},
		{"malformed date", []string{"seed", "--now", "yesterday"}, "--now"},
		{"stray argument", []string{"seed", "extra"}, "extra"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := run(t.Context(), tc.args, seedEnv(url), io.Discard)

			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want one mentioning %q", err, tc.want)
			}
		})
	}
}

func TestSeed_HelpPrintsTheFlags(t *testing.T) {
	var out bytes.Buffer

	if err := run(t.Context(), []string{"seed", "-h"}, envOf(nil), &out); err != nil {
		t.Fatalf("seed -h: %v", err)
	}

	for _, flagName := range []string{"-customers", "-seed", "-reset", "-now", "-if-empty"} {
		if !strings.Contains(out.String(), flagName) {
			t.Errorf("usage does not mention %s:\n%s", flagName, &out)
		}
	}
}

func TestSeed_NeedsADatabase(t *testing.T) {
	err := run(t.Context(), []string{"seed"}, envOf(nil), io.Discard)

	if err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatalf("err = %v, want it to name DATABASE_URL", err)
	}
}

func TestRun_InvalidConfigNamesEveryBadVariable(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want []string
	}{
		{"nothing set", map[string]string{}, []string{"DATABASE_URL", "CRM_API_TOKEN"}},
		{
			"everything wrong",
			map[string]string{"DATABASE_URL": "%%%", "HTTP_ADDR": "7070", "LOG_LEVEL": "loud", "LOG_FORMAT": "xml"},
			[]string{"DATABASE_URL", "HTTP_ADDR", "LOG_LEVEL", "LOG_FORMAT", "CRM_API_TOKEN"},
		},
		{"only the token missing", map[string]string{"DATABASE_URL": "postgres://u:p@localhost/db"}, []string{"CRM_API_TOKEN"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := run(t.Context(), nil, envOf(tc.env), io.Discard)

			if err == nil {
				t.Fatal("run accepted an invalid configuration")
			}
			for _, name := range tc.want {
				if !strings.Contains(err.Error(), name) {
					t.Errorf("error should name %s:\n%v", name, err)
				}
			}
		})
	}
}

func TestRun_UnknownCommand(t *testing.T) {
	err := run(t.Context(), []string{"explode"}, envOf(nil), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "explode") {
		t.Fatalf("err = %v, want it to name the unknown command", err)
	}
}

func TestHealthcheck(t *testing.T) {
	t.Run("healthy server", func(t *testing.T) {
		inst, _, _ := start(t, nil, io.Discard)
		env := map[string]string{"HTTP_ADDR": inst.Addr("http")}

		if err := run(t.Context(), []string{"healthcheck"}, envOf(env), io.Discard); err != nil {
			t.Fatalf("healthy server: %v", err)
		}
	})

	t.Run("closed port fails", func(t *testing.T) {
		ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := ln.Addr().String()
		_ = ln.Close()

		if err := run(t.Context(), []string{"healthcheck"}, envOf(map[string]string{"HTTP_ADDR": addr}), io.Discard); err == nil {
			t.Fatal("a closed port must fail the healthcheck")
		}
	})

	t.Run("bad address is reported", func(t *testing.T) {
		err := run(t.Context(), []string{"healthcheck"}, envOf(map[string]string{"HTTP_ADDR": "nope"}), io.Discard)
		if err == nil || !strings.Contains(err.Error(), "HTTP_ADDR") {
			t.Fatalf("err = %v, want it to name HTTP_ADDR", err)
		}
	})
}

// seeded returns a database that "crm seed" has filled with n customers.
func seeded(t *testing.T, n int) string {
	t.Helper()
	url, _ := pgtest.New(t)
	args := []string{"seed", "--customers", strconv.Itoa(n), "--now", time.Now().UTC().Format(time.DateOnly)}
	if err := run(t.Context(), args, seedEnv(url), io.Discard); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return url
}

func TestServe_AnAuthenticatedCountWorksEndToEnd(t *testing.T) {
	url := seeded(t, 400)
	inst := startOn(t, url, nil, io.Discard, nil)
	c, err := crmclient.New(crmclient.Options{BaseURL: inst.URL("http"), Token: config.Secret(apiToken)})
	if err != nil {
		t.Fatal(err)
	}
	days := 30
	// Lower case on purpose: the catalog, built from the seeded cities at
	// startup, is what turns it into "İstanbul".
	rule := segment.Rule{Conditions: []segment.Condition{
		{Type: segment.TypeAttribute, Field: "city", Op: segment.OpIn, Values: []string{"istanbul"}},
		{Type: segment.TypeEvent, Event: "cart_add", Op: segment.OpOccurredWithinDays, Days: &days},
	}}

	got, err := c.Count(t.Context(), rule)

	if err != nil {
		t.Fatalf("Count: %v", err)
	}
	if got.Rule.Conditions[0].Values[0] != "İstanbul" {
		t.Errorf("rule values = %v, want it normalised against the seeded cities", got.Rule.Conditions[0].Values)
	}
	if got.Total == 0 || got.SMS > got.Total || got.Email > got.Total {
		t.Errorf("count = %+v, want a plausible audience of the seeded customers", got)
	}
	schema, err := c.Schema(t.Context())
	if err != nil || schema.Customers != 400 {
		t.Errorf("Schema = %d customers, %v; want 400", schema.Customers, err)
	}
}

func TestServe_RequiresTheToken(t *testing.T) {
	inst, _, _ := start(t, nil, io.Discard)

	t.Run("no token", func(t *testing.T) {
		if status, body := servicetest.Get(t, inst.URL("http")+"/v1/audience/schema"); status != http.StatusUnauthorized {
			t.Errorf("status = %d, want 401: %s", status, body)
		}
	})
	t.Run("wrong token", func(t *testing.T) {
		c, err := crmclient.New(crmclient.Options{BaseURL: inst.URL("http"), Token: "not-the-token"})
		if err != nil {
			t.Fatal(err)
		}

		_, err = c.Schema(t.Context())

		var rej *crmclient.RequestError
		if !errors.As(err, &rej) || rej.Status != http.StatusUnauthorized {
			t.Errorf("err = %v, want a 401 request error", err)
		}
	})
}

func TestServe_AcceptsTheRotationToken(t *testing.T) {
	url, _ := pgtest.New(t)
	inst := startOn(t, url, nil, io.Discard, map[string]string{"CRM_API_TOKEN_NEXT": "next-token-0123456789"})

	for _, token := range []string{apiToken, "next-token-0123456789"} {
		c, err := crmclient.New(crmclient.Options{BaseURL: inst.URL("http"), Token: config.Secret(token)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Schema(t.Context()); err != nil {
			t.Errorf("token %q: %v", token[:4], err)
		}
	}
}

func TestServe_NeverLogsTheTokenOrCustomerData(t *testing.T) {
	logs := &servicetest.Buffer{}
	url := seeded(t, 50)
	inst := startOn(t, url, nil, logs, map[string]string{"CRM_API_TOKEN_NEXT": "next-token-0123456789"})
	c, err := crmclient.New(crmclient.Options{BaseURL: inst.URL("http"), Token: config.Secret(apiToken)})
	if err != nil {
		t.Fatal(err)
	}
	found, err := c.FindCustomers(t.Context(), "al", 5)
	if err != nil || len(found) == 0 {
		t.Fatalf("FindCustomers = %d customers, %v; the test needs customers to look up", len(found), err)
	}
	if err := inst.Stop(); err != nil {
		t.Fatal(err)
	}

	// The seed's addresses are all on example.com and its phones in +90555.
	for _, leak := range []string{apiToken, "next-token-0123456789", "@example.", "+90555", found[0].FirstName} {
		if strings.Contains(logs.String(), leak) {
			t.Errorf("%q reached the logs:\n%s", leak, logs)
		}
	}
}

func TestServe_SeedDoesNotNeedTheToken(t *testing.T) {
	url, _ := pgtest.New(t)

	// seedEnv has no CRM_API_TOKEN: only serving needs it.
	if err := run(t.Context(), []string{"seed", "--customers", "10"}, seedEnv(url), io.Discard); err != nil {
		t.Fatalf("seed: %v", err)
	}
}
