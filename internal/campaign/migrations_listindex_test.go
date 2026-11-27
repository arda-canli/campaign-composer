package campaign_test

import (
	"io/fs"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/arda-canli/campaign-composer/internal/campaign"
)

// The campaign's message list pages by id within one campaign, so the index is
// (campaign_id, id): a keyset page is then a short walk of the index, in
// order, with no sort.
const messageListIndexDef = `CREATE INDEX messages_campaign_id_id ON public.messages USING btree (campaign_id, id)`

// The message detail reads that message's delivery reports. Their primary key
// is the event id, so without this index the detail would read the whole table.
const eventsByMessageIndexDef = `CREATE INDEX delivery_events_message_id ON public.delivery_events USING btree (message_id)`

// definitionOf is how Postgres prints the named index, or "" when it is absent.
func definitionOf(t *testing.T, pool *pgxpool.Pool, index string) string {
	t.Helper()
	var def string
	err := pool.QueryRow(t.Context(), `SELECT coalesce(max(indexdef), '') FROM pg_indexes WHERE indexname = $1`, index).Scan(&def)
	if err != nil {
		t.Fatal(err)
	}
	return def
}

func TestMigrations_MessageListIndexIsOnCampaignAndID(t *testing.T) {
	pool := migrated(t)

	if got := definitionOf(t, pool, "messages_campaign_id_id"); got != messageListIndexDef {
		t.Errorf("index definition = %q, want %q", got, messageListIndexDef)
	}
}

func TestMigrations_DeliveryEventsAreIndexedByMessage(t *testing.T) {
	pool := migrated(t)

	if got := definitionOf(t, pool, "delivery_events_message_id"); got != eventsByMessageIndexDef {
		t.Errorf("index definition = %q, want %q", got, eventsByMessageIndexDef)
	}
}

func TestMigrations_DownFromTheListIndexRemovesBothIndexesAndKeepsTheTables(t *testing.T) {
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

	if definitionOf(t, pool, "messages_campaign_id_id") == "" || definitionOf(t, pool, "delivery_events_message_id") == "" {
		t.Fatal("before going down: want both indexes present")
	}

	if _, err := provider.DownTo(t.Context(), acceptedIndexVersion); err != nil {
		t.Fatalf("DownTo: %v", err)
	}

	var messages, events bool
	err = pool.QueryRow(t.Context(), `SELECT to_regclass('messages') IS NOT NULL, to_regclass('delivery_events') IS NOT NULL`).Scan(&messages, &events)
	if err != nil {
		t.Fatal(err)
	}
	if definitionOf(t, pool, "messages_campaign_id_id") != "" || definitionOf(t, pool, "delivery_events_message_id") != "" || !messages || !events {
		t.Errorf("after going down: want both indexes gone and both tables kept (messages = %v, delivery_events = %v)", messages, events)
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatalf("Up after Down: %v", err)
	}
	if got := definitionOf(t, pool, "messages_campaign_id_id"); got != messageListIndexDef {
		t.Errorf("after going up again, index definition = %q, want %q", got, messageListIndexDef)
	}
}

// acceptedIndexVersion is the migration just before the list index.
const acceptedIndexVersion = 5
