package seed_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arda-canli/campaign-composer/internal/crm/crmtest"
	"github.com/arda-canli/campaign-composer/internal/crm/seed"
	"github.com/arda-canli/campaign-composer/internal/crm/store"
)

var now = time.Date(2026, time.November, 20, 0, 0, 0, 0, time.UTC)

func opts(customers int, seedValue int64) seed.Options {
	return seed.Options{Customers: customers, Seed: seedValue, Now: now}
}

func countRows(t *testing.T, pool *pgxpool.Pool, table string) int {
	t.Helper()
	var n int
	// table is one of the fixed names below, never test input.
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func TestLoad_FillsTheTablesAndMatchesTheCalibration(t *testing.T) {
	pool := crmtest.NewPool(t)

	stats, err := seed.Load(t.Context(), pool, opts(5000, 42))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if stats.Customers != 5000 || stats.Consents != 10000 || stats.Events < 50_000 {
		t.Errorf("stats = %+v", stats)
	}
	for table, want := range map[string]int{"customers": stats.Customers, "customer_events": stats.Events, "consents": stats.Consents} {
		if got := countRows(t, pool, table); got != want {
			t.Errorf("%s has %d rows, stats say %d", table, got, want)
		}
	}

	// The example brief must have an audience worth composing for, and the
	// consent split must leave both channels with a realistic share of it.
	got, err := store.New(pool).Count(t.Context(), seed.ExampleRule(), now)
	if err != nil {
		t.Fatalf("Count: %v", err)
	}
	if got.Total < 900 || got.Total > 1600 {
		t.Fatalf("the example rule matches %d of 5000, want 900..1600", got.Total)
	}
	sms, email := float64(got.SMS)/float64(got.Total), float64(got.Email)/float64(got.Total)
	if sms < 0.82 || sms > 0.88 || email < 0.72 || email > 0.78 {
		t.Errorf("consent split in the audience = %.3f SMS, %.3f email; want about 0.85 and 0.75", sms, email)
	}
	// Gülşahnur (9) is in the population and consented on both channels somewhere in the audience.
	if got.MaxFirstNameLen.SMS != 9 || got.MaxFirstNameLen.Email != 9 {
		t.Errorf("longest first names = %+v, want 9 on both channels", got.MaxFirstNameLen)
	}
	t.Logf("example rule: %d customers, %d SMS, %d email", got.Total, got.SMS, got.Email)
}

func TestLoad_RefusesToOverwriteWithoutReset(t *testing.T) {
	pool := crmtest.NewPool(t)
	if _, err := seed.Load(t.Context(), pool, opts(200, 1)); err != nil {
		t.Fatal(err)
	}
	before := countRows(t, pool, "customer_events")

	_, err := seed.Load(t.Context(), pool, opts(300, 2))

	if !errors.Is(err, seed.ErrAlreadySeeded) {
		t.Fatalf("err = %v, want ErrAlreadySeeded", err)
	}
	if !strings.Contains(err.Error(), "reset") {
		t.Errorf("the error should say how to proceed: %v", err)
	}
	if countRows(t, pool, "customers") != 200 || countRows(t, pool, "customer_events") != before {
		t.Error("a refused Load changed the data")
	}
}

func TestLoad_ResetReplacesTheData(t *testing.T) {
	pool := crmtest.NewPool(t)
	if _, err := seed.Load(t.Context(), pool, opts(200, 1)); err != nil {
		t.Fatal(err)
	}

	stats, err := seed.Load(t.Context(), pool, opts(300, 2), seed.WithReset())
	if err != nil {
		t.Fatalf("Load with reset: %v", err)
	}

	if got := countRows(t, pool, "customers"); got != 300 || stats.Customers != 300 {
		t.Errorf("customers = %d (stats %d), want 300", got, stats.Customers)
	}
	if got := countRows(t, pool, "customer_events"); got != stats.Events {
		t.Errorf("events = %d, stats say %d: old rows survived", got, stats.Events)
	}
	var minID int
	if err := pool.QueryRow(t.Context(), `SELECT min(id) FROM customer_events`).Scan(&minID); err != nil || minID != 1 {
		t.Errorf("first event id = %d, err %v; the reset should restart the identity", minID, err)
	}
}

func TestLoad_ResetOnAnEmptyDatabaseWorks(t *testing.T) {
	pool := crmtest.NewPool(t)

	if _, err := seed.Load(t.Context(), pool, opts(50, 1), seed.WithReset()); err != nil {
		t.Fatalf("Load: %v", err)
	}
}

func TestLoad_IsOneTransaction(t *testing.T) {
	pool := crmtest.NewPool(t)
	// Reject every purchase: the customers go in first, the events then fail.
	if _, err := pool.Exec(t.Context(), `ALTER TABLE customer_events ADD CONSTRAINT boom CHECK (type <> 'purchase') NOT VALID`); err != nil {
		t.Fatal(err)
	}

	_, err := seed.Load(t.Context(), pool, opts(500, 1))

	if err == nil {
		t.Fatal("Load succeeded although the database rejected the events")
	}
	for _, table := range []string{"customers", "customer_events", "consents"} {
		if n := countRows(t, pool, table); n != 0 {
			t.Errorf("%s has %d rows after a failed Load, want none", table, n)
		}
	}
}

func TestLoad_RejectsInvalidOptionsBeforeTouchingTheDatabase(t *testing.T) {
	pool := crmtest.NewPool(t)

	if _, err := seed.Load(t.Context(), pool, seed.Options{Customers: 10}); err == nil {
		t.Fatal("Load accepted options without Now")
	}
}

func TestLoad_ProducesWhatGenerateDescribes(t *testing.T) {
	pool := crmtest.NewPool(t)
	if _, err := seed.Load(t.Context(), pool, opts(100, 5)); err != nil {
		t.Fatal(err)
	}

	// Spot-check the first generated customer, field by field, against the table.
	var want seed.Customer
	for c := range seed.Generate(opts(100, 5)) {
		want = c
		break
	}
	var firstName, email, phone, city, district, language string
	var birth, created time.Time
	err := pool.QueryRow(t.Context(),
		`SELECT first_name, email, phone, city, COALESCE(district, ''), language, birth_date, created_at FROM customers WHERE id = $1`, want.ID).
		Scan(&firstName, &email, &phone, &city, &district, &language, &birth, &created)
	if err != nil {
		t.Fatalf("customer %v not found: %v", want.ID, err)
	}
	if firstName != want.FirstName || email != want.Email || phone != want.Phone || city != want.City ||
		district != want.District || language != want.Language || !birth.Equal(want.BirthDate) || !created.Equal(want.CreatedAt) {
		t.Errorf("row differs from the generated customer %+v", want)
	}

	var purchases int
	var sumKurus int64
	if err := pool.QueryRow(t.Context(), `SELECT count(*), COALESCE(sum((amount * 100)::bigint), 0) FROM customer_events WHERE customer_id = $1 AND type = 'purchase'`, want.ID).
		Scan(&purchases, &sumKurus); err != nil {
		t.Fatal(err)
	}
	var wantN int
	var wantSum int64
	for _, e := range want.Events {
		if e.Type == "purchase" {
			wantN++
			wantSum += e.AmountKurus
		}
	}
	if purchases != wantN || sumKurus != wantSum {
		t.Errorf("purchases = %d totalling %d kuruş, generated %d totalling %d", purchases, sumKurus, wantN, wantSum)
	}
}
