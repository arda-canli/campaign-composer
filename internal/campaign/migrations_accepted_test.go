package campaign_test

import (
	"io/fs"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/arda-canli/campaign-composer/internal/campaign"
)

// acceptedIndexDef is how Postgres prints the index the reconciler's query
// depends on: partial, so it holds only the few messages still waiting for a
// report, and ordered by acceptance within a channel.
const acceptedIndexDef = `CREATE INDEX messages_accepted_by_channel ON public.messages USING btree (channel, accepted_at) WHERE (state = 'accepted'::text)`

func TestMigrations_AcceptedIndexIsPartialOnTheAcceptedState(t *testing.T) {
	pool := migrated(t)

	var def string
	err := pool.QueryRow(t.Context(), `SELECT coalesce(max(indexdef), '') FROM pg_indexes WHERE indexname = 'messages_accepted_by_channel'`).Scan(&def)
	if err != nil {
		t.Fatal(err)
	}
	if def != acceptedIndexDef {
		t.Errorf("index definition = %q, want %q", def, acceptedIndexDef)
	}
}

// The reconciler stamps a message each time it asks the provider about it and
// leaves it accepted, so that it asks about other messages next. Null means
// never asked, which is every message when it is created.
func TestMigrations_MessagesHaveANullableReconcileCheckedAt(t *testing.T) {
	pool := migrated(t)

	var dataType, nullable string
	err := pool.QueryRow(t.Context(), `SELECT coalesce(max(data_type), ''), coalesce(max(is_nullable), '')
		FROM information_schema.columns WHERE table_name = 'messages' AND column_name = 'reconcile_checked_at'`).Scan(&dataType, &nullable)
	if err != nil {
		t.Fatal(err)
	}
	if dataType != "timestamp with time zone" || nullable != "YES" {
		t.Errorf("messages.reconcile_checked_at is %q, nullable %q; want timestamp with time zone, YES", dataType, nullable)
	}
}

func TestMigrations_DownFromTheAcceptedIndexRemovesTheIndexAndTheColumn(t *testing.T) {
	pool := migrated(t)
	sub, err := fs.Sub(campaign.MigrationsFS, campaign.MigrationsDir)
	if err != nil {
		t.Fatal(err)
	}
	db := stdlib.OpenDBFromPool(pool)
	defer func() { _ = db.Close() }()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, sub, goose.WithDisableGlobalRegistry(true))
	if err != nil {
		t.Fatal(err)
	}

	const probe = `SELECT to_regclass('messages_accepted_by_channel') IS NOT NULL,
		EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = 'messages' AND column_name = 'reconcile_checked_at'),
		to_regclass('messages') IS NOT NULL, to_regclass('channel_throttle') IS NOT NULL`
	var index, column, messages, throttle bool
	if err := pool.QueryRow(t.Context(), probe).Scan(&index, &column, &messages, &throttle); err != nil || !index || !column {
		t.Fatalf("before going down: index = %v, column = %v (err %v); want both present", index, column, err)
	}

	if _, err := provider.DownTo(t.Context(), channelThrottleVersion); err != nil {
		t.Fatalf("DownTo: %v", err)
	}

	if err := pool.QueryRow(t.Context(), probe).Scan(&index, &column, &messages, &throttle); err != nil {
		t.Fatal(err)
	}
	if index || column || !messages || !throttle {
		t.Errorf("after going down: index = %v, column = %v, messages = %v, channel_throttle = %v; want false, false, true, true", index, column, messages, throttle)
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatalf("Up after Down: %v", err)
	}
}

// channelThrottleVersion is the migration just before the accepted index.
const channelThrottleVersion = 4
