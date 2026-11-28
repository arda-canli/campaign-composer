package campaign_test

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/arda-canli/campaign-composer/internal/campaign"
)

// columnOf reads a column's type, nullability and default, or empty strings
// when the table or the column is missing.
func columnOf(t *testing.T, pool *pgxpool.Pool, table, column string) (dataType, nullable, def string) {
	t.Helper()
	err := pool.QueryRow(t.Context(), `SELECT coalesce(max(data_type), ''), coalesce(max(is_nullable), ''), coalesce(max(column_default), '')
		FROM information_schema.columns WHERE table_name = $1 AND column_name = $2`, table, column).Scan(&dataType, &nullable, &def)
	if err != nil {
		t.Fatal(err)
	}
	return dataType, nullable, def
}

// insertCampaignForComposer is insertCampaign with the status fixed, for the
// tests that run a list of statements with one id.
const insertCampaignForComposer = `INSERT INTO campaigns (id, name, brief, status, created_at, updated_at)
	VALUES ($1, 'n', 'b', 'draft', now(), now())`

func TestMigrations_CampaignsCarryTheComposeLease(t *testing.T) {
	pool := migrated(t)

	for _, tc := range []struct{ column, dataType, nullable, def string }{
		{"compose_run_id", "uuid", "YES", ""},
		{"compose_lease_until", "timestamp with time zone", "YES", ""},
		{"compose_runs", "integer", "NO", "0"},
	} {
		dataType, nullable, def := columnOf(t, pool, "campaigns", tc.column)
		if dataType != tc.dataType || nullable != tc.nullable || def != tc.def {
			t.Errorf("campaigns.%s is %q, nullable %q, default %q; want %q, %q, %q",
				tc.column, dataType, nullable, def, tc.dataType, tc.nullable, tc.def)
		}
	}
}

// A stored assistant turn is replayed byte for byte, preserved thinking and
// its signature included. jsonb re-serialises what it is given (key order,
// whitespace, number spelling), so the content must be bytes.
func TestMigrations_TurnContentIsBytesAndNotJSONB(t *testing.T) {
	pool := migrated(t)

	dataType, nullable, _ := columnOf(t, pool, "composer_turns", "content")
	if dataType != "bytea" || nullable != "NO" {
		t.Errorf("composer_turns.content is %q, nullable %q; want bytea, NO", dataType, nullable)
	}
}

func TestMigrations_ConversationDefaults(t *testing.T) {
	pool := migrated(t)
	id := uuid.New()
	if _, err := pool.Exec(t.Context(), insertCampaign, id, "draft"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO composer_conversations (campaign_id, fingerprint, last_day, created_at, updated_at)
		VALUES ($1, 'f', '2026-11-27', now(), now())`, id); err != nil {
		t.Fatal(err)
	}

	var owed string
	var proposal *string
	var runs int
	if err := pool.QueryRow(t.Context(), `SELECT c.owed::text, c.last_proposal::text, k.compose_runs
		FROM composer_conversations c JOIN campaigns k ON k.id = c.campaign_id WHERE c.campaign_id = $1`, id).Scan(&owed, &proposal, &runs); err != nil {
		t.Fatal(err)
	}
	if owed != "[]" || proposal != nil || runs != 0 {
		t.Errorf("owed = %s, last_proposal = %v, compose_runs = %d; want [], NULL, 0", owed, proposal, runs)
	}
}

func TestMigrations_ComposerTablesAreConstrained(t *testing.T) {
	pool := migrated(t)
	id := uuid.New()
	if _, err := pool.Exec(t.Context(), insertCampaign, id, "draft"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO composer_conversations (campaign_id, fingerprint, last_day, created_at, updated_at)
		VALUES ($1, 'f', '2026-11-27', now(), now())`, id); err != nil {
		t.Fatal(err)
	}
	const insertTurn = `INSERT INTO composer_turns (campaign_id, seq, role, content, created_at) VALUES ($1, $2, $3, '\x5b5d', now())`
	const insertRun = `INSERT INTO composer_runs (id, campaign_id, kind, end_state, turns, repairs,
			input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, started_at, finished_at, user_name)
		VALUES ($1, $2, $3, $4, 1, 0, 0, 0, 0, 0, now(), now(), 'Elif K.')`

	// The SQLSTATE says why a row was refused: a missing table refuses it too.
	tests := []struct {
		name     string
		sql      string
		args     []any
		wantCode string // "" means accepted
	}{
		{"user turn", insertTurn, []any{id, 0, "user"}, ""},
		{"assistant turn", insertTurn, []any{id, 1, "assistant"}, ""},
		{"system turn", insertTurn, []any{id, 2, "system"}, ""},
		{"unknown role", insertTurn, []any{id, 3, "tool"}, "23514"},
		{"duplicate seq", insertTurn, []any{id, 0, "user"}, "23505"},
		{"turn of an unknown conversation", insertTurn, []any{uuid.New(), 0, "user"}, "23503"},
		{"run that proposed", insertRun, []any{uuid.New(), id, "brief", "proposed"}, ""},
		{"run that asked", insertRun, []any{uuid.New(), id, "answer", "question"}, ""},
		{"run that failed", insertRun, []any{uuid.New(), id, "message", "failed"}, ""},
		{"run that was canceled", insertRun, []any{uuid.New(), id, "message", "canceled"}, ""},
		{"unknown kind", insertRun, []any{uuid.New(), id, "chat", "proposed"}, "23514"},
		{"unknown end state", insertRun, []any{uuid.New(), id, "brief", "composing"}, "23514"},
		{"run of an unknown campaign", insertRun, []any{uuid.New(), uuid.New(), "brief", "proposed"}, "23503"},
	}
	for _, tc := range tests {
		_, err := pool.Exec(t.Context(), tc.sql, tc.args...)
		var pgErr *pgconn.PgError
		switch {
		case tc.wantCode == "" && err != nil:
			t.Errorf("%s: rejected: %v", tc.name, err)
		case tc.wantCode != "" && (!errors.As(err, &pgErr) || pgErr.Code != tc.wantCode):
			t.Errorf("%s: err = %v, want SQLSTATE %s", tc.name, err, tc.wantCode)
		}
	}
}

func TestMigrations_DeletingACampaignDeletesItsConversationTurnsAndRuns(t *testing.T) {
	pool := migrated(t)
	id := uuid.New()
	for _, q := range []string{
		insertCampaignForComposer,
		`INSERT INTO composer_conversations (campaign_id, fingerprint, last_day, created_at, updated_at) VALUES ($1, 'f', '2026-11-27', now(), now())`,
		`INSERT INTO composer_turns (campaign_id, seq, role, content, created_at) VALUES ($1, 0, 'user', '\x5b5d', now())`,
		`INSERT INTO composer_runs (id, campaign_id, kind, end_state, turns, repairs, input_tokens, output_tokens,
			cache_read_tokens, cache_write_tokens, started_at, finished_at, user_name)
		 VALUES (gen_random_uuid(), $1, 'brief', 'proposed', 1, 0, 0, 0, 0, 0, now(), now(), 'Elif K.')`,
	} {
		if _, err := pool.Exec(t.Context(), q, id); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	if _, err := pool.Exec(t.Context(), "DELETE FROM campaigns WHERE id = $1", id); err != nil {
		t.Fatalf("delete: %v", err)
	}

	var conversations, turns, runs int
	if err := pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM composer_conversations), (SELECT count(*) FROM composer_turns),
		(SELECT count(*) FROM composer_runs)`).Scan(&conversations, &turns, &runs); err != nil {
		t.Fatal(err)
	}
	if conversations != 0 || turns != 0 || runs != 0 {
		t.Errorf("left behind: %d conversations, %d turns, %d runs; want none", conversations, turns, runs)
	}
}

// Deleting a conversation (a reset) takes its turns with it, so turns never
// outlive the conversation whose fingerprint says how to replay them.
func TestMigrations_DeletingAConversationDeletesItsTurns(t *testing.T) {
	pool := migrated(t)
	id := uuid.New()
	for _, q := range []string{
		insertCampaignForComposer,
		`INSERT INTO composer_conversations (campaign_id, fingerprint, last_day, created_at, updated_at) VALUES ($1, 'f', '2026-11-27', now(), now())`,
		`INSERT INTO composer_turns (campaign_id, seq, role, content, created_at) VALUES ($1, 0, 'user', '\x5b5d', now())`,
	} {
		if _, err := pool.Exec(t.Context(), q, id); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	if _, err := pool.Exec(t.Context(), "DELETE FROM composer_conversations WHERE campaign_id = $1", id); err != nil {
		t.Fatalf("delete: %v", err)
	}

	var turns int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM composer_turns").Scan(&turns); err != nil || turns != 0 {
		t.Errorf("turns left = %d (err %v), want 0", turns, err)
	}
}

func TestMigrations_DownFromTheComposerRemovesItsTablesAndColumns(t *testing.T) {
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

	const probe = `SELECT to_regclass('composer_conversations') IS NOT NULL, to_regclass('composer_turns') IS NOT NULL,
		to_regclass('composer_runs') IS NOT NULL,
		(SELECT count(*) FROM information_schema.columns WHERE table_name = 'campaigns' AND column_name LIKE 'compose\_%'),
		to_regclass('campaigns') IS NOT NULL, to_regclass('channel_throttle') IS NOT NULL`
	var conversations, turns, runs, campaigns, throttle bool
	var columns int
	if err := pool.QueryRow(t.Context(), probe).Scan(&conversations, &turns, &runs, &columns, &campaigns, &throttle); err != nil ||
		!conversations || !turns || !runs || columns != 3 {
		t.Fatalf("before going down: tables = %v %v %v, compose columns = %d (err %v); want all present", conversations, turns, runs, columns, err)
	}

	// The composer's is no longer the newest migration (the attempts', the
	// schedule's and the languages' are, and are tested on their own), so go down past all four.
	results, err := provider.DownTo(t.Context(), 6)
	if err != nil {
		t.Fatalf("DownTo: %v", err)
	}
	if n := len(results); n != 4 || results[n-1].Source.Version != 7 {
		t.Errorf("DownTo(6) rolled back %d migrations, want 4 ending with 7 (the composer's)", n)
	}

	if err := pool.QueryRow(t.Context(), probe).Scan(&conversations, &turns, &runs, &columns, &campaigns, &throttle); err != nil {
		t.Fatal(err)
	}
	if conversations || turns || runs || columns != 0 || !campaigns || !throttle {
		t.Errorf("after going down: tables = %v %v %v, compose columns = %d, campaigns = %v, channel_throttle = %v; want none, 0, true, true",
			conversations, turns, runs, columns, campaigns, throttle)
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatalf("Up after Down: %v", err)
	}
}
