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
		{"people", store.StatsPeopleSQL, true, false},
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

// seedAttemptsAndReports gives every message of the world the attempts it
// counted (the last one the success, one in 25 of them a replay, the earlier
// ones spread over the four failure causes) and every delivered message a
// delivery report, one in 33 of them with a stale second.
func (e env) seedAttemptsAndReports(t *testing.T) (attempts, reports int) {
	t.Helper()
	if _, err := e.pool.Exec(t.Context(), `
		INSERT INTO message_attempts (campaign_id, message_id, channel, attempt, outcome, http_status, started_at, duration_ms)
		SELECT m.campaign_id, m.id, m.channel, n,
		       CASE WHEN n = m.attempts THEN CASE WHEN abs(hashtext(m.id::text)) % 25 = 0 THEN 'replayed' ELSE 'accepted' END
		            ELSE (ARRAY['unavailable', 'rate_limited', 'timeout', 'network'])[1 + abs(hashtext(m.id::text || n)) % 4] END,
		       CASE WHEN n = m.attempts THEN 202 ELSE 503 END,
		       m.queued_at + n * interval '1 second', 20
		  FROM messages m, LATERAL generate_series(1, m.attempts) n
		 WHERE m.attempts >= 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(t.Context(), `
		INSERT INTO delivery_events (event_id, message_id, channel, status, provider_message_id, occurred_at, received_at, outcome)
		SELECT 'evt_' || m.id || '_applied', m.id, m.channel, 'delivered', 'p', m.finished_at, m.finished_at, 'applied'
		  FROM messages m WHERE m.state = 'delivered'
		UNION ALL
		SELECT 'evt_' || m.id || '_stale', m.id, m.channel, 'undelivered', 'p', m.finished_at, m.finished_at, 'stale'
		  FROM messages m WHERE m.state = 'delivered' AND abs(hashtext(m.id::text)) % 33 = 0`); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"message_attempts", "delivery_events"} {
		if _, err := e.pool.Exec(t.Context(), "VACUUM ANALYZE "+table); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM message_attempts), (SELECT count(*) FROM delivery_events)`).Scan(&attempts, &reports); err != nil {
		t.Fatal(err)
	}
	return attempts, reports
}

// Row 6 (T16): the two statements the attempt record added, at 100,000
// messages in the target campaign (about 105,000 attempts of its own, among
// about 210,000 in the table) and the delivery reports of 200,000 messages.
// The plans and timings are logged (run with -v) for the report. What is
// asserted is what makes the read scale with the campaign: the attempts
// statement walks the campaign's own index, and the whole read stays far below
// the interval at which the live screen polls it.
func TestCampaignStats_AttemptStatementsPlanAtOneHundredThousandMessages(t *testing.T) {
	e := newEnv(t)
	c := e.seedStatsWorld(t, 100_000, 4, 25_000)
	attempts, reports := e.seedAttemptsAndReports(t)
	var own int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM message_attempts WHERE campaign_id = $1`, c.ID).Scan(&own); err != nil {
		t.Fatal(err)
	}
	t.Logf("world: %d attempts in all, %d of the campaign's own; %d delivery reports", attempts, own, reports)

	// The reports statement reaches delivery_events through the campaign's
	// messages. For half of all messages the planner is right to hash-join the
	// two (it reads each once); what makes it scale with the campaign and not
	// with the table is that a small campaign in the same table is read through
	// the message_id index (checked below).
	for _, q := range []struct{ name, sql, index string }{
		{"attempts", store.StatsAttemptsSQL, "message_attempts_campaign"},
		{"reports", store.StatsReportsSQL, ""},
		{"latencies, with the timing columns", store.StatsLatencySQL, "messages_campaign_channel_state"},
	} {
		t.Run(q.name, func(t *testing.T) {
			plan := e.explainAnalyze(t, q.sql, c.ID)
			t.Logf("EXPLAIN ANALYZE of the %s statement:\n%s", q.name, plan)
			if q.index != "" && !strings.Contains(plan, q.index) {
				t.Errorf("the %s statement does not use %s:\n%s", q.name, q.index, plan)
			}
		})
	}

	started := time.Now()
	got, err := e.store.CampaignStats(t.Context(), c.ID)
	took := time.Since(started)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("CampaignStats of 100,000 messages with their attempts and reports took %s", took)
	sms := got.Channels[domain.ChannelSMS]
	if sms == nil || sms.RetriesByCause.Unavailable == 0 || sms.Reports.Applied == 0 {
		t.Fatalf("sms = %+v, want retries and reports counted", sms)
	}
	if took > 3*time.Second {
		t.Errorf("CampaignStats took %s, want well under 3s", took)
	}
}

// A small campaign among the same 200,000 messages and 185,000 reports: its
// delivery reports are found through the message_id index, so the read costs
// what the campaign costs and not what the table does.
func TestCampaignStats_ASmallCampaignReadsItsReportsThroughTheIndex(t *testing.T) {
	e := newEnv(t)
	e.seedStatsWorld(t, 100_000, 4, 25_000)
	small := e.createDraft(t, 10)
	if _, err := e.pool.Exec(t.Context(), `
		INSERT INTO messages (id, campaign_id, customer_id, channel, address, vars, state, attempts, queued_at, accepted_at, finished_at, updated_at)
		SELECT gen_random_uuid(), $1, gen_random_uuid(), 'sms', '+905550000000', '{}', 'delivered', 1, $2::timestamptz,
		       $2::timestamptz + interval '1 second', $2::timestamptz + interval '2 seconds', $2::timestamptz
		  FROM generate_series(1, 500)`, small.ID, epoch); err != nil {
		t.Fatal(err)
	}
	e.seedAttemptsAndReports(t)

	plan := e.explainAnalyze(t, store.StatsReportsSQL, small.ID)

	t.Logf("EXPLAIN ANALYZE of the reports statement for a campaign of 500 messages:\n%s", plan)
	if !strings.Contains(plan, "delivery_events_message_id") {
		t.Errorf("the reports of a small campaign are not read through the message_id index:\n%s", plan)
	}
}
