package campaign_test

import (
	"io/fs"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/arda-canli/campaign-composer/internal/campaign"
)

// Migration 00009 (D-023): a scheduled campaign carries its send time and the
// id of the schedule its materialise jobs belong to.
func TestMigrations_ScheduleColumns(t *testing.T) {
	pool := migrated(t)
	id, schedule := uuid.New(), uuid.New()
	sendAt := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

	if _, err := pool.Exec(t.Context(), `
		INSERT INTO campaigns (id, name, brief, status, send_at, schedule_id, created_at, updated_at)
		VALUES ($1, 'n', 'b', 'scheduled', $2, $3, now(), now())`, id, sendAt, schedule); err != nil {
		t.Fatalf("insert a scheduled campaign: %v", err)
	}
	var gotAt *time.Time
	var gotID *uuid.UUID
	if err := pool.QueryRow(t.Context(), `SELECT send_at, schedule_id FROM campaigns WHERE id = $1`, id).Scan(&gotAt, &gotID); err != nil {
		t.Fatal(err)
	}
	if gotAt == nil || !gotAt.Equal(sendAt) || gotID == nil || *gotID != schedule {
		t.Errorf("send_at, schedule_id = %v, %v; want %v, %v", gotAt, gotID, sendAt, schedule)
	}

	// Both are null for every campaign that is not scheduled.
	other := uuid.New()
	if _, err := pool.Exec(t.Context(), insertCampaign, other, "draft"); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(t.Context(), `SELECT send_at, schedule_id FROM campaigns WHERE id = $1`, other).Scan(&gotAt, &gotID); err != nil {
		t.Fatal(err)
	}
	if gotAt != nil || gotID != nil {
		t.Errorf("a draft has send_at %v, schedule_id %v; want both null", gotAt, gotID)
	}
}

func TestMigrations_DownFromTheScheduleTurnsScheduledCampaignsBackIntoDrafts(t *testing.T) {
	pool := migrated(t)
	id := uuid.New()
	if _, err := pool.Exec(t.Context(), insertCampaign, id, "scheduled"); err != nil {
		t.Fatal(err)
	}
	db := stdlib.OpenDBFromPool(pool)
	defer func() { _ = db.Close() }()
	sub, err := fs.Sub(campaign.MigrationsFS, campaign.MigrationsDir)
	if err != nil {
		t.Fatal(err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, db, sub, goose.WithDisableGlobalRegistry(true))
	if err != nil {
		t.Fatal(err)
	}

	// The schedule's is no longer the newest migration (the languages' is),
	// so go down past both.
	results, err := provider.DownTo(t.Context(), 8)
	if err != nil {
		t.Fatalf("DownTo: %v", err)
	}
	if n := len(results); n != 2 || results[n-1].Source.Version != 9 {
		t.Errorf("DownTo(8) rolled back %d migrations, want 2 ending with 9 (the schedule's)", n)
	}
	var status string
	if err := pool.QueryRow(t.Context(), `SELECT status FROM campaigns WHERE id = $1`, id).Scan(&status); err != nil || status != "draft" {
		t.Errorf("status after Down = %q (err %v), want draft", status, err)
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatalf("Up after Down: %v", err)
	}
}
