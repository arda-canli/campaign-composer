package campaign_test

import (
	"io/fs"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/arda-canli/campaign-composer/internal/campaign"
)

// Migration 00010 (D-024): the language of the primary copy and an optional
// alternate copy. Older rows read back as unknown.
func TestMigrations_LanguageColumns(t *testing.T) {
	pool := migrated(t)
	old := uuid.New()
	if _, err := pool.Exec(t.Context(), insertCampaign, old, "draft"); err != nil {
		t.Fatal(err)
	}
	var lang *string
	var alt []byte
	if err := pool.QueryRow(t.Context(), `SELECT language, alt_copy FROM campaigns WHERE id = $1`, old).Scan(&lang, &alt); err != nil {
		t.Fatal(err)
	}
	if lang != nil || alt != nil {
		t.Errorf("a campaign without them reads language %v, alt_copy %q; want both null", lang, alt)
	}

	for _, ok := range []string{"tr", "en"} {
		if _, err := pool.Exec(t.Context(), `UPDATE campaigns SET language = $2 WHERE id = $1`, old, ok); err != nil {
			t.Errorf("language %q refused: %v", ok, err)
		}
	}
	if _, err := pool.Exec(t.Context(), `UPDATE campaigns SET language = 'de' WHERE id = $1`, old); err == nil {
		t.Error("language 'de' was accepted, want the CHECK to refuse it")
	}
}

func TestMigrations_DownFromTheLanguagesDropsBothColumns(t *testing.T) {
	pool := migrated(t)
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
	// Migration 11 (the scheduled audience) is on top of the languages'.
	if _, err := provider.Down(t.Context()); err != nil {
		t.Fatalf("Down of the scheduled audience: %v", err)
	}
	res, err := provider.Down(t.Context())
	if err != nil {
		t.Fatalf("Down: %v", err)
	}
	if res.Source.Version != 10 {
		t.Errorf("Down rolled back migration %d, want 10 (the languages')", res.Source.Version)
	}
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'campaigns' AND column_name IN ('language', 'alt_copy')`).Scan(&n); err != nil || n != 0 {
		t.Errorf("columns left after Down = %d (err %v), want 0", n, err)
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatalf("Up after Down: %v", err)
	}
}
