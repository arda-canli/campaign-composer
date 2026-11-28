package campaign_test

import (
	"io/fs"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arda-canli/campaign-composer/internal/campaign"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres/pgtest"
)

func TestMigrations_Apply(t *testing.T) {
	_, pool := pgtest.New(t)

	if err := postgres.Migrate(t.Context(), pool, campaign.MigrationsFS, campaign.MigrationsDir); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	var owner string
	if err := pool.QueryRow(t.Context(), "SELECT service FROM schema_info").Scan(&owner); err != nil {
		t.Fatalf("schema_info: %v", err)
	}
	if owner != "campaign" {
		t.Errorf("schema_info.service = %q, want %q", owner, "campaign")
	}
}

func migrated(t *testing.T) *pgxpool.Pool {
	t.Helper()
	_, pool := pgtest.New(t)
	if err := postgres.Migrate(t.Context(), pool, campaign.MigrationsFS, campaign.MigrationsDir); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return pool
}

func TestMigrations_SecondRunIsANoOp(t *testing.T) {
	pool := migrated(t)

	if err := postgres.Migrate(t.Context(), pool, campaign.MigrationsFS, campaign.MigrationsDir); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	var versions int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM goose_db_version WHERE version_id > 0").Scan(&versions); err != nil {
		t.Fatal(err)
	}
	files, err := fs.Glob(campaign.MigrationsFS, campaign.MigrationsDir+"/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	if versions != len(files) {
		t.Errorf("recorded versions = %d, want %d (one per migration file)", versions, len(files))
	}
}

const insertCampaign = `INSERT INTO campaigns (id, name, brief, status, created_at, updated_at)
	VALUES ($1, 'n', 'b', $2, now(), now())`

func TestMigrations_CampaignStatusIsConstrained(t *testing.T) {
	pool := migrated(t)

	for _, status := range []string{"draft", "approving", "sending", "completed", "failed", "scheduled"} {
		if _, err := pool.Exec(t.Context(), insertCampaign, uuid.New(), status); err != nil {
			t.Errorf("status %q rejected: %v", status, err)
		}
	}
	if _, err := pool.Exec(t.Context(), insertCampaign, uuid.New(), "paused"); err == nil {
		t.Error("status 'paused' was accepted")
	}
}

func TestMigrations_MessageColumnsAreConstrained(t *testing.T) {
	pool := migrated(t)
	campaignID := uuid.New()
	if _, err := pool.Exec(t.Context(), insertCampaign, campaignID, "draft"); err != nil {
		t.Fatal(err)
	}
	const insertMessage = `INSERT INTO messages (id, campaign_id, customer_id, channel, address, vars, state, queued_at, updated_at)
		VALUES ($1, $2, $3, $4, 'a', '{}', $5, now(), now())`

	tests := []struct {
		name, channel, state string
		campaign             uuid.UUID
		wantErr              bool
	}{
		{"valid sms", "sms", "queued", campaignID, false},
		{"valid email", "email", "delivered", campaignID, false},
		{"unknown channel", "push", "queued", campaignID, true},
		{"unknown state", "sms", "lost", campaignID, true},
		{"unknown campaign", "sms", "queued", uuid.New(), true},
	}
	for _, tc := range tests {
		_, err := pool.Exec(t.Context(), insertMessage, uuid.New(), tc.campaign, uuid.New(), tc.channel, tc.state)
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: err = %v, wantErr %v", tc.name, err, tc.wantErr)
		}
	}
}

func TestMigrations_DeletingACampaignDeletesItsMessages(t *testing.T) {
	pool := migrated(t)
	campaignID := uuid.New()
	if _, err := pool.Exec(t.Context(), insertCampaign, campaignID, "draft"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO messages (id, campaign_id, customer_id, channel, address, vars, state, queued_at, updated_at)
		VALUES ($1, $2, $3, 'sms', 'a', '{}', 'queued', now(), now())`, uuid.New(), campaignID, uuid.New()); err != nil {
		t.Fatal(err)
	}

	if _, err := pool.Exec(t.Context(), "DELETE FROM campaigns WHERE id = $1", campaignID); err != nil {
		t.Fatalf("delete: %v", err)
	}

	var n int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM messages").Scan(&n); err != nil || n != 0 {
		t.Errorf("messages left = %d (err %v), want 0", n, err)
	}
}

func TestMigrations_CampaignDefaults(t *testing.T) {
	pool := migrated(t)
	id := uuid.New()
	if _, err := pool.Exec(t.Context(), insertCampaign, id, "draft"); err != nil {
		t.Fatal(err)
	}

	var cursor string
	var version int
	if err := pool.QueryRow(t.Context(), "SELECT materialize_cursor::text, version FROM campaigns WHERE id = $1", id).Scan(&cursor, &version); err != nil {
		t.Fatal(err)
	}
	if cursor != "{}" || version != 1 {
		t.Errorf("cursor = %s, version = %d; want {} and 1", cursor, version)
	}
}
