package campaign_test

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/arda-canli/campaign-composer/internal/campaign"
)

// Migration 00008 (D-020, T16): one row per provider attempt, and the two
// columns that keep the compose screen's records across a reload.

func TestMigrations_AttemptsTableHasTheDecidedColumns(t *testing.T) {
	pool := migrated(t)

	for _, tc := range []struct{ column, dataType, nullable string }{
		{"campaign_id", "uuid", "NO"},
		{"message_id", "uuid", "NO"},
		{"channel", "text", "NO"},
		{"attempt", "integer", "NO"},
		{"outcome", "text", "NO"},
		{"http_status", "integer", "YES"},
		{"error_code", "text", "YES"},
		{"started_at", "timestamp with time zone", "NO"},
		{"duration_ms", "integer", "NO"},
	} {
		dataType, nullable, _ := columnOf(t, pool, "message_attempts", tc.column)
		if dataType != tc.dataType || nullable != tc.nullable {
			t.Errorf("message_attempts.%s is %q, nullable %q; want %q, %q", tc.column, dataType, nullable, tc.dataType, tc.nullable)
		}
	}
}

func TestMigrations_AttemptsAreKeyedByMessageAndAttemptAndIndexedByCampaign(t *testing.T) {
	pool := migrated(t)

	var pk, campaignIndex string
	if err := pool.QueryRow(t.Context(), `
		SELECT coalesce((SELECT string_agg(a.attname, ',' ORDER BY k.ord)
		                   FROM pg_index i
		                   JOIN LATERAL unnest(i.indkey) WITH ORDINALITY AS k(attnum, ord) ON true
		                   JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = k.attnum
		                  WHERE i.indrelid = to_regclass('message_attempts') AND i.indisprimary), ''),
		       coalesce((SELECT string_agg(a.attname, ',' ORDER BY k.ord)
		                   FROM pg_index i
		                   JOIN pg_class c ON c.oid = i.indexrelid AND c.relname = 'message_attempts_campaign'
		                   JOIN LATERAL unnest(i.indkey) WITH ORDINALITY AS k(attnum, ord) ON true
		                   JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = k.attnum), '')`).Scan(&pk, &campaignIndex); err != nil {
		t.Fatal(err)
	}
	if pk != "message_id,attempt" {
		t.Errorf("primary key = %q, want message_id,attempt", pk)
	}
	if campaignIndex != "campaign_id,channel,outcome" {
		t.Errorf("message_attempts_campaign = %q, want campaign_id,channel,outcome", campaignIndex)
	}
}

func TestMigrations_AttemptsAreConstrained(t *testing.T) {
	pool := migrated(t)
	campaignID, messageID := uuid.New(), uuid.New()
	if _, err := pool.Exec(t.Context(), insertCampaign, campaignID, "sending"); err != nil {
		t.Fatal(err)
	}
	const insertAttempt = `INSERT INTO message_attempts (campaign_id, message_id, channel, attempt, outcome, http_status, error_code, started_at, duration_ms)
		VALUES ($1, $2, $3, $4, $5, $6, $7, now(), 12)`

	tests := []struct {
		name     string
		args     []any
		wantCode string // "" means accepted
	}{
		{"accepted", []any{campaignID, messageID, "sms", 1, "accepted", 202, nil}, ""},
		{"replayed", []any{campaignID, messageID, "sms", 2, "replayed", 202, nil}, ""},
		{"rate limited", []any{campaignID, messageID, "sms", 3, "rate_limited", 429, nil}, ""},
		{"unavailable", []any{campaignID, messageID, "sms", 4, "unavailable", 503, nil}, ""},
		{"timeout has no status", []any{campaignID, messageID, "sms", 5, "timeout", nil, nil}, ""},
		{"rejected keeps the provider's code", []any{campaignID, messageID, "email", 6, "rejected", 400, "invalid_recipient"}, ""},
		{"network has no status", []any{campaignID, messageID, "email", 7, "network", nil, nil}, ""},
		{"an outcome outside the set", []any{campaignID, messageID, "sms", 8, "delivered", 202, nil}, "23514"},
		{"a channel outside the set", []any{campaignID, messageID, "push", 9, "accepted", 202, nil}, "23514"},
		{"the same attempt of a message twice", []any{campaignID, messageID, "sms", 1, "accepted", 202, nil}, "23505"},
		{"the same attempt number of another message", []any{campaignID, uuid.New(), "sms", 1, "accepted", 202, nil}, ""},
		{"an unknown campaign", []any{uuid.New(), uuid.New(), "sms", 1, "accepted", 202, nil}, "23503"},
	}
	for _, tc := range tests {
		_, err := pool.Exec(t.Context(), insertAttempt, tc.args...)
		var pgErr *pgconn.PgError
		switch {
		case tc.wantCode == "" && err != nil:
			t.Errorf("%s: rejected: %v", tc.name, err)
		case tc.wantCode != "" && (!errors.As(err, &pgErr) || pgErr.Code != tc.wantCode):
			t.Errorf("%s: err = %v, want SQLSTATE %s", tc.name, err, tc.wantCode)
		}
	}
}

func TestMigrations_DeletingACampaignDeletesItsAttempts(t *testing.T) {
	pool := migrated(t)
	campaignID := uuid.New()
	if _, err := pool.Exec(t.Context(), insertCampaign, campaignID, "sending"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO message_attempts (campaign_id, message_id, channel, attempt, outcome, started_at, duration_ms)
		VALUES ($1, $2, 'sms', 1, 'accepted', now(), 3)`, campaignID, uuid.New()); err != nil {
		t.Fatal(err)
	}

	if _, err := pool.Exec(t.Context(), "DELETE FROM campaigns WHERE id = $1", campaignID); err != nil {
		t.Fatalf("delete: %v", err)
	}

	var n int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM message_attempts").Scan(&n); err != nil || n != 0 {
		t.Errorf("attempts left = %d (err %v), want 0", n, err)
	}
}

// The compose screen's two records: what Claude last proposed, which a
// question must not overwrite, and the question still waiting for an answer.
func TestMigrations_ConversationsCarryTheLastProposedAndThePendingQuestion(t *testing.T) {
	pool := migrated(t)

	for _, tc := range []struct{ column, dataType string }{
		{"last_proposed", "jsonb"},
		{"pending_question", "text"},
	} {
		dataType, nullable, def := columnOf(t, pool, "composer_conversations", tc.column)
		if dataType != tc.dataType || nullable != "YES" || def != "" {
			t.Errorf("composer_conversations.%s is %q, nullable %q, default %q; want %q, YES and no default (a row from before has neither)",
				tc.column, dataType, nullable, def, tc.dataType)
		}
	}
}

func TestMigrations_DownFromTheAttemptsRemovesTheTableAndTheColumns(t *testing.T) {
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

	const probe = `SELECT to_regclass('message_attempts') IS NOT NULL,
		(SELECT count(*) FROM information_schema.columns
		  WHERE table_name = 'composer_conversations' AND column_name IN ('last_proposed', 'pending_question')),
		to_regclass('composer_conversations') IS NOT NULL, to_regclass('messages') IS NOT NULL`
	var attempts, conversations, messages bool
	var columns int
	if err := pool.QueryRow(t.Context(), probe).Scan(&attempts, &columns, &conversations, &messages); err != nil || !attempts || columns != 2 {
		t.Fatalf("before going down: attempts table = %v, new columns = %d (err %v); want present, 2", attempts, columns, err)
	}

	// The attempts' is no longer the newest migration (the schedule's and the
	// languages' are, and are tested on their own), so go down past all three.
	results, err := provider.DownTo(t.Context(), 7)
	if err != nil {
		t.Fatalf("DownTo: %v", err)
	}
	if n := len(results); n != 4 || results[n-1].Source.Version != 8 {
		t.Errorf("DownTo(7) rolled back %d migrations, want 4 ending with 8 (the attempts')", n)
	}

	if err := pool.QueryRow(t.Context(), probe).Scan(&attempts, &columns, &conversations, &messages); err != nil {
		t.Fatal(err)
	}
	if attempts || columns != 0 || !conversations || !messages {
		t.Errorf("after going down: attempts table = %v, new columns = %d, conversations = %v, messages = %v; want gone, 0, true, true",
			attempts, columns, conversations, messages)
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatalf("Up after Down: %v", err)
	}
}
