package queue_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
)

// A campaign of 100,000 messages is 100,000 jobs, and the status screen counts
// them on every poll. The plan and the time are logged for the report (run with
// -v); the assertion is that the counts are right at that size.
func TestDepths_AtOneHundredThousandJobs(t *testing.T) {
	pool := migrated(t)
	// 60% SMS (in blocks of 100, so the channel does not line up with the state);
	// 80% available, 5% running, 5% retryable, 10% completed (history).
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO river_job (kind, queue, state, args, metadata, max_attempts, priority, attempt, scheduled_at, attempted_at, attempted_by, finalized_at)
		SELECT 'message.send', CASE WHEN (g / 100) % 10 < 6 THEN 'send_sms' ELSE 'send_email' END,
		       s.state::river_job_state, '{}', '{}', 6, 1, CASE WHEN s.state IN ('running', 'completed') THEN 1 ELSE 0 END,
		       now(), CASE WHEN s.state IN ('running', 'completed') THEN now() END, CASE WHEN s.state IN ('running', 'completed') THEN ARRAY['w'] END,
		       CASE WHEN s.state = 'completed' THEN now() END
		  FROM generate_series(1, 100000) g,
		       LATERAL (SELECT CASE WHEN g % 100 < 80 THEN 'available' WHEN g % 100 < 85 THEN 'running' WHEN g % 100 < 90 THEN 'retryable' ELSE 'completed' END AS state) s`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), "VACUUM ANALYZE river_job"); err != nil {
		t.Fatal(err)
	}

	rows, err := pool.Query(t.Context(), "EXPLAIN (ANALYZE, BUFFERS, SUMMARY ON) "+queue.DepthSQL, []string{"send_sms", "send_email", "default"})
	if err != nil {
		t.Fatal(err)
	}
	var plan []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, line)
	}
	rows.Close()
	t.Logf("EXPLAIN ANALYZE of the queue depth, 100,000 jobs:\n%s", strings.Join(plan, "\n"))

	got, err := queue.NewDepthReader(pool).Depths(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []queue.Depth{
		{Name: "send_sms", Available: 48000, Running: 3000, Retryable: 3000},
		{Name: "send_email", Available: 32000, Running: 2000, Retryable: 2000},
		{Name: "default"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Depths (-want +got):\n%s", diff)
	}
}
