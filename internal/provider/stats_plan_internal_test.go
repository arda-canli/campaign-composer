package provider

import (
	"strings"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/platform/postgres"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres/pgtest"
)

// This test lives in package provider (not provider_test) because it plans
// the exact SQL text the store runs, which is unexported.
func TestStatsByCampaignIsServedByTheRecipientIndexAtTwentyThousandRows(t *testing.T) {
	_, pool := pgtest.New(t)
	ctx := t.Context()
	if err := postgres.Migrate(ctx, pool, MigrationsFS, MigrationsDir); err != nil {
		t.Fatal(err)
	}
	// 20,000 messages: both channels, 20 campaigns (1,000 rows each, 5% of
	// the table), each recipient distinct.
	for _, stmt := range []string{
		`INSERT INTO provider_messages
		   (id, channel, idempotency_key, request_hash, recipient, payload, campaign_ref, status, response, accepted_at, updated_at, ack_lost, replay_count)
		 SELECT c || '_' || g, c, 'camp-' || (g % 20) || ':' || g, '\x00', 'r' || g, '{}', 'camp-' || (g % 20), 'accepted', '{}', now(), now(), g % 200 = 0, (g % 100 = 0)::int
		 FROM generate_series(1, 20000) g, LATERAL (SELECT CASE WHEN g % 2 = 0 THEN 'sms' ELSE 'email' END AS c) ch`,
		// What autovacuum would have done by the time anyone reads the stats.
		`VACUUM ANALYZE provider_messages`,
	} {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("%.40s...: %v", stmt, err)
		}
	}

	rows, err := pool.Query(ctx, "EXPLAIN "+statsSQLByCampaign, "sms", "camp-4")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	text := strings.Join(plan, "\n")

	if strings.Contains(text, "Seq Scan") {
		t.Errorf("the campaign stats scan the whole table:\n%s", text)
	}
	if !strings.Contains(text, "provider_messages_campaign_recipient") {
		t.Errorf("the campaign stats do not use provider_messages_campaign_recipient:\n%s", text)
	}
}
