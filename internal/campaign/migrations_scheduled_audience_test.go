package campaign_test

import (
	"io/fs"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/arda-canli/campaign-composer/internal/campaign"
)

// Migration 00011: the audience counted at scheduling, kept beside the fresh
// count. Null for every campaign until one is scheduled.
func TestMigrations_ScheduledAudienceColumn(t *testing.T) {
	pool := migrated(t)
	id := uuid.New()
	if _, err := pool.Exec(t.Context(), insertCampaign, id, "draft"); err != nil {
		t.Fatal(err)
	}
	var sa []byte
	if err := pool.QueryRow(t.Context(), `SELECT scheduled_audience FROM campaigns WHERE id = $1`, id).Scan(&sa); err != nil || sa != nil {
		t.Errorf("scheduled_audience = %q (err %v), want null", sa, err)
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
	res, err := provider.Down(t.Context())
	if err != nil {
		t.Fatalf("Down: %v", err)
	}
	if res.Source.Version != 11 {
		t.Errorf("Down rolled back migration %d, want 11", res.Source.Version)
	}
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'campaigns' AND column_name = 'scheduled_audience'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("columns left after Down = %d (err %v), want 0", n, err)
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatalf("Up after Down: %v", err)
	}
}
