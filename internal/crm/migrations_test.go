package crm_test

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arda-canli/campaign-composer/internal/crm"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres/pgtest"
)

func TestMigrations_Apply(t *testing.T) {
	_, pool := pgtest.New(t)

	if err := postgres.Migrate(t.Context(), pool, crm.MigrationsFS, crm.MigrationsDir); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	var owner string
	if err := pool.QueryRow(t.Context(), "SELECT service FROM schema_info").Scan(&owner); err != nil {
		t.Fatalf("schema_info: %v", err)
	}
	if owner != "crm" {
		t.Errorf("schema_info.service = %q, want %q", owner, "crm")
	}
}

// migrated returns a pool on a fresh, migrated crm database.
func migrated(t *testing.T) *pgxpool.Pool {
	t.Helper()
	_, pool := pgtest.New(t)
	if err := postgres.Migrate(t.Context(), pool, crm.MigrationsFS, crm.MigrationsDir); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return pool
}

func TestSchema_Constraints(t *testing.T) {
	pool := migrated(t)
	ctx := t.Context()

	const customer = `INSERT INTO customers (id, first_name, last_name, email, phone, city, district, language, birth_date, created_at)
		VALUES ($1, 'Ayşe', 'Kaya', $2, $3, 'İstanbul', NULL, $4, '1990-05-17', '2026-01-01T00:00:00Z')`
	id := "00000000-0000-4000-8000-000000000001"
	if _, err := pool.Exec(ctx, customer, id, "ayse.kaya1@example.com", "+905550000001", "tr"); err != nil {
		t.Fatalf("valid customer: %v", err)
	}

	tests := []struct {
		name string
		sql  string
		args []any
	}{
		{"duplicate email", customer, []any{"00000000-0000-4000-8000-000000000002", "ayse.kaya1@example.com", "+905550000002", "tr"}},
		{"duplicate phone", customer, []any{"00000000-0000-4000-8000-000000000003", "other@example.com", "+905550000001", "tr"}},
		{"unknown language", customer, []any{"00000000-0000-4000-8000-000000000004", "x@example.com", "+905550000004", "de"}},
		{"unknown event type", `INSERT INTO customer_events (customer_id, type, occurred_at) VALUES ($1, 'refund', now())`, []any{id}},
		{"purchase without amount", `INSERT INTO customer_events (customer_id, type, occurred_at) VALUES ($1, 'purchase', now())`, []any{id}},
		{"cart_add with amount", `INSERT INTO customer_events (customer_id, type, occurred_at, amount) VALUES ($1, 'cart_add', now(), 5)`, []any{id}},
		{"event for unknown customer", `INSERT INTO customer_events (customer_id, type, occurred_at) VALUES ('00000000-0000-4000-8000-0000000000ff', 'cart_add', now())`, nil},
		{"unknown consent channel", `INSERT INTO consents VALUES ($1, 'push', true, 'iys', now())`, []any{id}},
		{"unknown consent source", `INSERT INTO consents VALUES ($1, 'sms', true, 'telepathy', now())`, []any{id}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := pool.Exec(ctx, tc.sql, tc.args...); err == nil {
				t.Fatal("the schema accepted a row it must reject")
			}
		})
	}

	valid := []string{
		`INSERT INTO customer_events (customer_id, type, occurred_at) VALUES ('` + id + `', 'cart_add', now())`,
		`INSERT INTO customer_events (customer_id, type, occurred_at, amount) VALUES ('` + id + `', 'purchase', now(), 199.90)`,
		`INSERT INTO consents VALUES ('` + id + `', 'sms', true, 'iys', now())`,
	}
	for _, q := range valid {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Errorf("%s: %v", q, err)
		}
	}

	// Deleting a customer removes their events and consents with them.
	if _, err := pool.Exec(ctx, `DELETE FROM customers WHERE id = $1`, id); err != nil {
		t.Fatalf("delete customer: %v", err)
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM customer_events) + (SELECT count(*) FROM consents)`).Scan(&left); err != nil || left != 0 {
		t.Errorf("rows left after cascade = %d, err %v", left, err)
	}
}
