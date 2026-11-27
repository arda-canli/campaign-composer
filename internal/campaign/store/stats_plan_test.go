package store_test

import (
	"strings"
	"testing"
	"time"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

// seedStatsWorld fills the messages table the way a few finished campaigns
// would: the target campaign has target messages (60% SMS, 40% email, 90%
// delivered, the rest in every other state, attempts 1 to 3, acceptances spread
// at 90 a second), and each of the others rest messages of the same mix.
func (e env) seedStatsWorld(t *testing.T, target, others, rest int) domain.Campaign {
	t.Helper()
	var campaign domain.Campaign
	for c := 1; c <= others+1; c++ {
		camp := e.createDraft(t, c)
		n := rest
		if c == 1 {
			campaign, n = camp, target
		}
		// A mix of every state, from a deterministic modulus so a plan can be
		// reproduced. Acceptances are 90 a second from the campaign's own start.
		_, err := e.pool.Exec(t.Context(), `
			INSERT INTO messages (id, campaign_id, customer_id, channel, address, vars, state, attempts, error_code,
				queued_at, accepted_at, finished_at, updated_at)
			SELECT gen_random_uuid(), $1, gen_random_uuid(), CASE WHEN g % 10 < 6 THEN 'sms' ELSE 'email' END,
			       '+905550000000', '{}', s.state,
			       CASE WHEN s.state IN ('queued', 'skipped') THEN 0 WHEN g % 50 = 0 THEN 3 WHEN g % 12 = 0 THEN 2 ELSE 1 END,
			       CASE s.state WHEN 'skipped' THEN 'consent_revoked'
			                    WHEN 'failed' THEN (ARRAY['too_many_tries', 'invalid_recipient'])[1 + g % 2]
			                    WHEN 'undelivered' THEN (ARRAY['30003', '30005', 'bounced'])[1 + g % 3] END,
			       $2::timestamptz,
			       CASE WHEN s.state IN ('accepted', 'delivered', 'undelivered') THEN $2::timestamptz + (g / 90.0) * interval '1 second' + (g % 7) * interval '1 millisecond' END,
			       CASE WHEN s.state IN ('delivered', 'undelivered', 'failed', 'skipped') THEN $2::timestamptz + (g / 90.0) * interval '1 second' + (g % 700) * interval '1 millisecond' END,
			       $2::timestamptz
			  FROM generate_series(1, $3) g,
			       LATERAL (SELECT CASE
			           WHEN g % 100 < 90 THEN 'delivered' WHEN g % 100 < 93 THEN 'undelivered' WHEN g % 100 < 95 THEN 'failed'
			           WHEN g % 100 < 98 THEN 'skipped' WHEN g % 100 < 99 THEN 'accepted' ELSE 'queued' END AS state) s`,
			camp.ID, epoch, n)
		if err != nil {
			t.Fatalf("seed campaign %d: %v", c, err)
		}
	}
	if _, err := e.pool.Exec(t.Context(), "VACUUM ANALYZE messages"); err != nil {
		t.Fatal(err)
	}
	return campaign
}

// explainAnalyze returns the plan of sql as it runs, with its own timing.
func (e env) explainAnalyze(t *testing.T, sql string, args ...any) string {
	t.Helper()
	rows, err := e.pool.Query(t.Context(), "EXPLAIN (ANALYZE, BUFFERS, SUMMARY ON) "+sql, args...)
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
	return strings.Join(plan, "\n")
}

// Row 9: the stats of a campaign of 100,000 messages. The plans and timings are
// logged (run with -v) for the report. Two things are asserted because they are
// what makes the read scale with the campaign and not with the table: the
// statements that need only some of the columns walk the campaign's own index
// range (the groups statement is allowed a parallel scan: at half the table a
// scan is the right plan, and the planner switches to the index when the
// campaign is a smaller share), and the whole read stays far below the interval
// at which the live screen polls it.
func TestCampaignStats_PlansAtOneHundredThousandMessages(t *testing.T) {
	e := newEnv(t)
	c := e.seedStatsWorld(t, 100_000, 4, 25_000)

	for _, q := range []struct {
		name, sql  string
		usesIndex  bool
		extraParam bool
	}{
		{"groups", store.StatsGroupsSQL, false, false},
		{"latencies", store.StatsLatencySQL, true, false},
		{"series", store.StatsSeriesSQL, true, true},
		{"peak", store.StatsPeakSQL, true, false},
	} {
		t.Run(q.name, func(t *testing.T) {
			args := []any{c.ID}
			if q.extraParam {
				args = append(args, 2.0, 2.0)
			}
			plan := e.explainAnalyze(t, q.sql, args...)
			t.Logf("EXPLAIN ANALYZE of the %s statement, a campaign of 100,000 messages among 200,000:\n%s", q.name, plan)

			if q.usesIndex && !strings.Contains(plan, "messages_campaign_channel_state") {
				t.Errorf("the %s statement does not use the campaign index:\n%s", q.name, plan)
			}
		})
	}

	started := time.Now()
	got, err := e.store.CampaignStats(t.Context(), c.ID)
	took := time.Since(started)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("CampaignStats of 100,000 messages took %s", took)
	sms, email := got.Channels[domain.ChannelSMS], got.Channels[domain.ChannelEmail]
	if sms == nil || email == nil || sms.Total+email.Total != 100_000 {
		t.Fatalf("channels = %+v, want 100,000 messages in all", got.Channels)
	}
	// A generous bound, for a loaded machine running the race detector: the
	// measured time is a fraction of it, and the point is that it does not grow
	// into seconds.
	if took > 3*time.Second {
		t.Errorf("CampaignStats of 100,000 messages took %s, want well under 3s", took)
	}
}
