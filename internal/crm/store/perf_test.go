package store

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/arda-canli/campaign-composer/internal/crm/crmtest"
	"github.com/arda-canli/campaign-composer/internal/crm/seed"
)

// now is the reference day of the generated population.
var now = time.Date(2026, time.November, 20, 0, 0, 0, 0, time.UTC)

// TestPerf_CaseRuleCountAt100k is the opt-in performance check (CRM_PERF=1):
// the audience count for the example brief over 100,000 customers must answer in
// well under a second, because the composer calls it in a loop with a model
// waiting. It is not part of `make test`.
func TestPerf_CaseRuleCountAt100k(t *testing.T) {
	if os.Getenv("CRM_PERF") != "1" {
		t.Skip("set CRM_PERF=1 to run the 100k-customer performance test")
	}
	pool := crmtest.NewPool(t)
	start := time.Now()
	stats, err := seed.Load(t.Context(), pool, seed.Options{Customers: 100_000, Seed: 42, Now: now})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	t.Logf("loaded %+v in %v", stats, time.Since(start).Round(time.Millisecond))

	s := New(pool)
	count := func() time.Duration {
		t.Helper()
		begin := time.Now()
		if _, err := s.Count(t.Context(), seed.ExampleRule(), now); err != nil {
			t.Fatalf("Count: %v", err)
		}
		return time.Since(begin)
	}
	count() // warm the caches and the plan

	var runs []time.Duration
	for range 21 {
		runs = append(runs, count())
	}
	slices.Sort(runs)
	p50 := runs[len(runs)/2]
	t.Logf("Count(example rule) over 100k: min %v, p50 %v, p95 %v, max %v",
		runs[0].Round(time.Millisecond), p50.Round(time.Millisecond), runs[19].Round(time.Millisecond), runs[20].Round(time.Millisecond))
	if p50 > 300*time.Millisecond {
		t.Errorf("p50 = %v, want under 300ms", p50)
	}

	// The query Count runs, explained, for the record.
	q, a, err := countQuery(seed.ExampleRule(), now)
	if err != nil {
		t.Fatal(err)
	}
	// Run the way Count runs it (read-only transaction, JIT off), so the plan is the one in use.
	var plan []string
	err = s.read(t.Context(), func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "EXPLAIN (ANALYZE, BUFFERS) "+q, a...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				return err
			}
			plan = append(plan, line)
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("EXPLAIN (ANALYZE, BUFFERS):\n%s", strings.Join(plan, "\n"))
}
