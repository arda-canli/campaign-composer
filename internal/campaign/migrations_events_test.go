package campaign_test

import (
	"io/fs"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/arda-canli/campaign-composer/internal/campaign"
)

const insertEvent = `INSERT INTO delivery_events (event_id, message_id, channel, status, provider_message_id, occurred_at, received_at, outcome)
	VALUES ($1, $2, $3, $4, 'sms_1', now(), now(), $5)`

func TestMigrations_DeliveryEventColumnsAreConstrained(t *testing.T) {
	pool := migrated(t)

	tests := []struct {
		name, channel, status, outcome string
		wantErr                        bool
	}{
		{"applied delivery", "sms", "delivered", "applied", false},
		{"stale undelivered", "email", "undelivered", "stale", false},
		{"unknown channel", "push", "delivered", "applied", true},
		// accepted is the app's own state; a provider only ever reports a final one.
		{"non-final status", "sms", "accepted", "applied", true},
		// duplicate and ignored are answers, never stored rows.
		{"outcome duplicate", "sms", "delivered", "duplicate", true},
		{"outcome ignored", "sms", "delivered", "ignored", true},
	}
	for _, tc := range tests {
		_, err := pool.Exec(t.Context(), insertEvent, "evt_"+uuid.NewString(), uuid.New(), tc.channel, tc.status, tc.outcome)
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: err = %v, wantErr %v", tc.name, err, tc.wantErr)
		}
	}
}

func TestMigrations_DeliveryEventIDIsUnique(t *testing.T) {
	pool := migrated(t)
	if _, err := pool.Exec(t.Context(), insertEvent, "evt_1", uuid.New(), "sms", "delivered", "applied"); err != nil {
		t.Fatal(err)
	}

	if _, err := pool.Exec(t.Context(), insertEvent, "evt_1", uuid.New(), "sms", "delivered", "applied"); err == nil {
		t.Error("a second row with the same event_id was accepted")
	}
}

// An event about a message we do not have is never stored, so the table must
// not demand that its message exists.
func TestMigrations_DeliveryEventHasNoForeignKeyToMessages(t *testing.T) {
	pool := migrated(t)

	if _, err := pool.Exec(t.Context(), insertEvent, "evt_1", uuid.New(), "sms", "delivered", "applied"); err != nil {
		t.Fatalf("event for an unknown message rejected: %v", err)
	}
}

// campaignsVersion is the migration that created the campaign tables, the one
// just before delivery_events.
const campaignsVersion = 2

func TestMigrations_DownToTheCampaignsSchemaRemovesOnlyDeliveryEvents(t *testing.T) {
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

	if _, err := provider.DownTo(t.Context(), campaignsVersion); err != nil {
		t.Fatalf("DownTo: %v", err)
	}

	var events, messages bool
	if err := pool.QueryRow(t.Context(), `SELECT to_regclass('delivery_events') IS NOT NULL, to_regclass('messages') IS NOT NULL`).Scan(&events, &messages); err != nil {
		t.Fatal(err)
	}
	if events || !messages {
		t.Errorf("after going down: delivery_events present = %v, messages present = %v; want false and true", events, messages)
	}
	// Up again proves the Down left nothing behind that blocks re-creation.
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatalf("Up after Down: %v", err)
	}
}
