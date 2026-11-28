package measure

import (
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

var defaultSLO = SLO{P99MS: 250, MaxErrorRate: 0.001, MinAchieved: 0.95}

func step(rate float64, started, ok, replayed int64, p99 float64) StepStat {
	return StepStat{Rate: rate, Seconds: 10, Started: started, OK: ok, Replayed: replayed, P50: p99 / 4, P95: p99 / 2, P99: p99}
}

func TestStepStatDerived(t *testing.T) {
	s := StepStat{Rate: 100, Seconds: 10, Started: 1000, OK: 900, Replayed: 50, Limited: 20, Unavailable: 20, Other: 5, Failed: 5}
	if got := s.Served(); got != 950 {
		t.Errorf("Served = %d, want 950 (first sends and replays both count)", got)
	}
	if got := s.Errors(); got != 50 {
		t.Errorf("Errors = %d, want 50 (429, 5xx, other and no-answer)", got)
	}
	if got := s.ErrorRate(); math.Abs(got-0.05) > 1e-12 {
		t.Errorf("ErrorRate = %v, want 0.05", got)
	}
	if got := s.AchievedPerSecond(); math.Abs(got-95) > 1e-12 {
		t.Errorf("AchievedPerSecond = %v, want 95", got)
	}
	// A step that started nothing is not a clean step: the rate is 1, not NaN
	// and not 0, so it can never pass an error-rate check by being empty.
	if got := (StepStat{Seconds: 10}).ErrorRate(); got != 1 {
		t.Errorf("ErrorRate of a step that started nothing = %v, want 1", got)
	}
	if got := (StepStat{}).AchievedPerSecond(); got != 0 || math.IsNaN(got) {
		t.Errorf("AchievedPerSecond of a zero-length step = %v, want 0", got)
	}
}

func TestSLOBroken(t *testing.T) {
	tests := []struct {
		name string
		s    StepStat
		want []string // substrings, one per reason, in order
	}{
		{"healthy", step(100, 1000, 1000, 0, 5), nil},
		{"p99 over the limit", step(100, 1000, 1000, 0, 300), []string{"p99"}},
		{"p99 exactly at the limit is within it", step(100, 1000, 1000, 0, 250), nil},
		{"errors over the limit", StepStat{Rate: 100, Seconds: 10, Started: 1000, OK: 997, Limited: 3, P99: 5}, []string{"error rate"}},
		{"errors exactly at the limit are within it", StepStat{Rate: 100, Seconds: 10, Started: 1000, OK: 999, Unavailable: 1, P99: 5}, nil},
		{"served below 95% of the offered rate", step(100, 1000, 900, 0, 5), []string{"achieved"}},
		{"served exactly 95% is within it", step(100, 1000, 950, 0, 5), nil},
		{"two misses give two reasons", StepStat{Rate: 100, Seconds: 10, Started: 1000, OK: 800, Failed: 200, P99: 900}, []string{"p99", "error rate", "achieved"}},
		{"a dropped arrival means the generator was the limit", StepStat{Rate: 100, Seconds: 10, Started: 990, OK: 990, Dropped: 10, P99: 5}, []string{"generator"}},
		// 38 dropped of 60,000 arrivals is 0.06%: within the same 0.1% the errors are allowed, so a
		// handful of arrivals that found no free virtual user does not break a step that served
		// everything it started.
		{"a few dropped arrivals are within the error allowance", StepStat{Rate: 2000, Seconds: 30, Started: 60001, OK: 60001, Dropped: 38, P99: 145}, nil},
		// 2 of 2,000 arrivals is exactly the allowance: the share is of every arrival, the dropped included.
		{"dropped arrivals exactly at the allowance", StepStat{Rate: 100, Seconds: 20, Started: 1998, OK: 1998, Dropped: 2, P99: 5}, nil},
		{"dropped arrivals over the allowance", StepStat{Rate: 2000, Seconds: 30, Started: 59900, OK: 59900, Dropped: 100, P99: 145}, []string{"generator"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := defaultSLO.Broken(tt.s)
			if len(got) != len(tt.want) {
				t.Fatalf("Broken = %q, want reasons containing %q", got, tt.want)
			}
			for i := range got {
				if !strings.Contains(got[i], tt.want[i]) {
					t.Errorf("reason %d = %q, want it to mention %q", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestFirstBreak(t *testing.T) {
	steps := []StepStat{step(100, 1000, 1000, 0, 5), step(200, 2000, 2000, 0, 40), step(400, 4000, 3000, 0, 900), step(800, 8000, 100, 0, 3000)}
	idx, why := FirstBreak(steps, defaultSLO)
	if idx != 2 {
		t.Fatalf("FirstBreak = step %d, want 2 (the first one that misses, not the worst)", idx)
	}
	if len(why) == 0 {
		t.Error("a break must say why")
	}
	if idx, why := FirstBreak(steps[:2], defaultSLO); idx != -1 || why != nil {
		t.Errorf("a ramp that never breaks gives -1 and no reasons, got %d %v", idx, why)
	}
	if idx, _ := FirstBreak(nil, defaultSLO); idx != -1 {
		t.Errorf("no steps is no break, got %d", idx)
	}
}

func TestSize(t *testing.T) {
	tests := []struct {
		name     string
		cap      int
		horizon  time.Duration
		job      time.Duration
		replicas int
		provPool int
		want     Sizing
	}{
		// 100/s x (0.5 s + 0.05 s) x 1.3 = 71.5 -> 72 workers; the pool is 2.5 per
		// worker of one queue (both queues, with a quarter spare), 180.
		{"the load proof's rate", 100, 500 * time.Millisecond, 50 * time.Millisecond, 1, 10,
			Sizing{WorkersPerQueue: 72, DBMaxConns: 180, DBMinConns: 64, PGMaxConns: 300}},
		// 1,000/s x 0.3 s x 1.3 = 390 workers; the pool is capped at 300.
		{"ten times the rate with a shorter horizon", 1000, 250 * time.Millisecond, 50 * time.Millisecond, 1, 10,
			Sizing{WorkersPerQueue: 390, DBMaxConns: 300, DBMinConns: 64, PGMaxConns: 450}},
		// The same total workers, split across two replicas; each has its own pool.
		{"two replicas share the workers", 1000, 250 * time.Millisecond, 50 * time.Millisecond, 2, 10,
			Sizing{WorkersPerQueue: 195, DBMaxConns: 300, DBMinConns: 64, PGMaxConns: 750}},
		// Never fewer than 32 per queue per replica: a tiny rate still needs room for snoozes.
		{"a small rate keeps a floor", 10, 100 * time.Millisecond, 10 * time.Millisecond, 1, 10,
			Sizing{WorkersPerQueue: 32, DBMaxConns: 80, DBMinConns: 64, PGMaxConns: 300}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Size(tt.cap, tt.horizon, tt.job, tt.replicas, tt.provPool)
			if got != tt.want {
				t.Errorf("Size = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestSeriesHelpers(t *testing.T) {
	ps := []Point{{ms(0), 0}, {ms(1000), 100}, {ms(2000), 300}}
	t.Run("ValueAt interpolates between readings", func(t *testing.T) {
		for at, want := range map[int64]float64{0: 0, 500: 50, 1000: 100, 1500: 200, 2000: 300} {
			if got := ValueAt(ps, ms(at)); math.Abs(got-want) > 1e-9 {
				t.Errorf("ValueAt(%d ms) = %v, want %v", at, got, want)
			}
		}
	})
	t.Run("ValueAt clamps outside the series", func(t *testing.T) {
		if got := ValueAt(ps, ms(-5000)); got != 0 {
			t.Errorf("before the first reading = %v, want the first value 0", got)
		}
		if got := ValueAt(ps, ms(9000)); got != 300 {
			t.Errorf("after the last reading = %v, want the last value 300", got)
		}
		if got := ValueAt(nil, ms(0)); !math.IsNaN(got) {
			t.Errorf("ValueAt of nothing = %v, want NaN, not a measurement", got)
		}
	})
	t.Run("DeltaBetween", func(t *testing.T) {
		if got := DeltaBetween(ps, ms(500), ms(1500)); math.Abs(got-150) > 1e-9 {
			t.Errorf("DeltaBetween = %v, want 150", got)
		}
		if got := DeltaBetween(ps, ms(1500), ms(500)); got != 0 {
			t.Errorf("a reversed window = %v, want 0", got)
		}
	})
	t.Run("MeanBetween and MaxBetween use the readings inside the window", func(t *testing.T) {
		vals := []Point{{ms(0), 10}, {ms(1000), 20}, {ms(2000), 60}, {ms(3000), 1000}}
		mean, n := MeanBetween(vals, ms(500), ms(2500))
		if n != 2 || math.Abs(mean-40) > 1e-9 {
			t.Errorf("MeanBetween = %v over %d, want 40 over 2", mean, n)
		}
		if got := MaxBetween(vals, ms(500), ms(2500)); got != 60 {
			t.Errorf("MaxBetween = %v, want 60", got)
		}
		if mean, n := MeanBetween(vals, ms(4000), ms(5000)); n != 0 || !math.IsNaN(mean) {
			t.Errorf("an empty window = %v over %d, want NaN over 0", mean, n)
		}
		if got := MaxBetween(vals, ms(4000), ms(5000)); !math.IsNaN(got) {
			t.Errorf("MaxBetween of an empty window = %v, want NaN", got)
		}
		// Both edges are inside the window.
		if mean, n := MeanBetween(vals, ms(1000), ms(2000)); n != 2 || mean != 40 {
			t.Errorf("edges: %v over %d, want 40 over 2", mean, n)
		}
	})
}

func TestSustainedRate(t *testing.T) {
	// 100 events 10 ms apart is 100/s everywhere, whatever the percentiles.
	even := every(100, 10, 0)
	if got := SustainedRate(even, 10, 90); math.Abs(got-100) > 1e-9 {
		t.Errorf("even 100/s = %v", got)
	}
	// A slow start and a slow tail are left out: 20 events over the first
	// second, 60 events 1 ms apart (1000/s), then 20 events over a second.
	var ts []time.Time
	ts = append(ts, every(20, 50, 0)...)
	ts = append(ts, every(60, 1, 1000)...)
	ts = append(ts, every(20, 50, 1060)...)
	if got := SustainedRate(ts, 20, 80); got < 900 || got > 1100 {
		t.Errorf("the plateau = %v, want about 1000/s", got)
	}
	// Order does not matter and the caller's slice is left alone.
	rev := []time.Time{even[3], even[0], even[2], even[1]}
	before := append([]time.Time(nil), rev...)
	if got := SustainedRate(rev, 0, 100); math.Abs(got-100) > 1e-9 {
		t.Errorf("unsorted input = %v/s, want 100/s (the order of the slice is not the order of time)", got)
	}
	if !reflect.DeepEqual(rev, before) {
		t.Error("SustainedRate reordered the caller's slice")
	}
	for name, in := range map[string][]time.Time{"nothing": nil, "one event": {ms(1)}, "identical instants": {ms(5), ms(5), ms(5)}} {
		if got := SustainedRate(in, 10, 90); got != 0 || math.IsNaN(got) {
			t.Errorf("%s: %v, want 0", name, got)
		}
	}
}

func TestMeanWaits(t *testing.T) {
	got := MeanWaits([]map[string]int{
		{"Lock:tuple": 8, "IO:WalSync": 2},
		{"Lock:tuple": 4},
		{},
		{"IO:WalSync": 6, "CPU": 2},
	})
	want := map[string]float64{"Lock:tuple": 3, "IO:WalSync": 2, "CPU": 0.5}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("MeanWaits = %v, want %v (a sample without a wait counts as zero in it)", got, want)
	}
	if got := MeanWaits(nil); len(got) != 0 {
		t.Errorf("MeanWaits of nothing = %v, want empty", got)
	}
}

func TestBucketQuantile(t *testing.T) {
	// Cumulative counts, as Prometheus exposes them.
	b := []Bucket{{0.001, 50}, {0.005, 80}, {0.01, 95}, {0.03, 99}, {0.1, 100}, {math.Inf(1), 100}}
	tests := map[float64]float64{0.5: 0.001, 0.8: 0.005, 0.9: 0.01, 0.99: 0.03, 1: 0.1}
	for q, want := range tests {
		if got := BucketQuantile(b, q); got != want {
			t.Errorf("q%v = %v, want %v", q, got, want)
		}
	}
	// Unsorted input is sorted by its bound; the caller's slice is left alone.
	shuffled := []Bucket{b[3], b[0], b[5], b[1], b[4], b[2]}
	if got := BucketQuantile(shuffled, 0.9); got != 0.01 {
		t.Errorf("shuffled buckets: %v, want 0.01", got)
	}
	if shuffled[0] != b[3] {
		t.Error("BucketQuantile reordered the caller's slice")
	}
	// The quantile falls past the last finite bound: +Inf says so, a finite
	// number would understate it.
	over := []Bucket{{0.1, 90}, {math.Inf(1), 100}}
	if got := BucketQuantile(over, 0.99); !math.IsInf(got, 1) {
		t.Errorf("past the last finite bucket = %v, want +Inf", got)
	}
	if got := BucketQuantile(nil, 0.5); !math.IsNaN(got) {
		t.Errorf("no buckets = %v, want NaN", got)
	}
	if got := BucketQuantile([]Bucket{{1, 0}, {math.Inf(1), 0}}, 0.5); !math.IsNaN(got) {
		t.Errorf("an empty histogram = %v, want NaN", got)
	}
}

const k6Out = `
         /\      Grafana   /‾‾/
  execution: local
@@R1-SUMMARY@@
{
 "steps": {
  "100": {"rate": 100, "started": 1001, "ok": 900, "replayed": 100, "replay_missed": 0, "http429": 0, "http5xx": 1, "other": 0, "failed": 0, "dropped": 0,
          "first_ms": {"count": 900, "p50": 1.5, "p95": 3, "p99": 4},
          "replay_ms": {"count": 100, "p50": 2.5, "p95": 5, "p99": 8},
          "all_ms": {"count": 1001, "p50": 1.6, "p95": 3.1, "p99": 5},
          "first_start_ms": 1000, "last_start_ms": 11000},
  "300": {"rate": 300, "started": 3001, "ok": 3000, "replayed": 0, "replay_missed": 0, "http429": 0, "http5xx": 0, "other": 0, "failed": 0, "dropped": 2,
          "first_ms": {"count": 3000, "p99": 9}, "replay_ms": {}, "all_ms": {"count": 3000, "p50": 2, "p95": 4, "p99": 9},
          "first_start_ms": 14000, "last_start_ms": 24000}
 },
 "seconds": 10,
 "offsets": [0, 1070]
}
@@END@@
running (1m00.0s), 000/103 VUs
`

func TestParseK6Summary(t *testing.T) {
	sum, err := ParseK6Summary([]byte(k6Out))
	if err != nil {
		t.Fatal(err)
	}
	if sum.Seconds != 10 || len(sum.Steps) != 2 {
		t.Fatalf("summary = %+v", sum)
	}
	stats, err := sum.Stats([]int{100, 300})
	if err != nil {
		t.Fatal(err)
	}
	want := []StepStat{
		{Rate: 100, Seconds: 10, Started: 1001, OK: 900, Replayed: 100, Unavailable: 1, P50: 1.6, P95: 3.1, P99: 5},
		{Rate: 300, Seconds: 10, Started: 3001, OK: 3000, Dropped: 2, P50: 2, P95: 4, P99: 9},
	}
	if !reflect.DeepEqual(stats, want) {
		t.Errorf("Stats =\n %+v\nwant\n %+v", stats, want)
	}
	if got := sum.Steps["100"].Replay.P99; got != 8 {
		t.Errorf("the replay latency is kept apart from the first send's: p99 %v, want 8", got)
	}

	// The order is the one asked for, not the map's.
	rev, err := sum.Stats([]int{300, 100})
	if err != nil || rev[0].Rate != 300 || rev[1].Rate != 100 {
		t.Errorf("Stats must follow the order of rates: %+v, %v", rev, err)
	}
	// A step the summary does not have is an error, not a row of zeros.
	if _, err := sum.Stats([]int{100, 999}); err == nil {
		t.Error("a missing step must be an error")
	}
}

func TestParseK6SummaryRefusesWhatItCannotRead(t *testing.T) {
	for name, in := range map[string]string{
		"no markers":        `{"steps": {}}`,
		"no end marker":     "@@R1-SUMMARY@@\n{\"steps\": {}}\n",
		"not json":          "@@R1-SUMMARY@@\nnope\n@@END@@",
		"no steps at all":   "@@R1-SUMMARY@@\n{\"steps\": {}, \"seconds\": 10}\n@@END@@",
		"no length of step": "@@R1-SUMMARY@@\n{\"steps\": {\"100\": {\"rate\": 100}}}\n@@END@@",
	} {
		if _, err := ParseK6Summary([]byte(in)); err == nil {
			t.Errorf("%s: want an error, a summary of nothing would read as a clean run", name)
		}
	}
}

func TestClassifyStatement(t *testing.T) {
	tests := []struct{ name, query, want string }{
		{"the pacer's slot reservation", "WITH clk AS (SELECT clock_timestamp() AS t), cfg AS (SELECT $2::bigint * interval '1 microsecond' AS step), upd AS ( UPDATE channel_throttle c SET next_slot = GREATEST(c.next_slot, c.paused_until, clk.t) + cfg.step FROM clk, cfg WHERE c.channel = $1 RETURNING c.next_slot - cfg.step AS slot) SELECT slot, clk.t FROM clk LEFT JOIN upd ON true", "pacer.acquire"},
		{"the pacer's second look", "WITH clk AS (SELECT clock_timestamp() AS t) SELECT GREATEST(c.paused_until, clk.t), GREATEST(c.next_slot, clk.t), clk.t FROM channel_throttle c, clk WHERE c.channel = $1", "pacer.state"},
		{"the pause after a 429", "UPDATE channel_throttle SET paused_until = GREATEST(paused_until, clock_timestamp() + $2::bigint * interval '1 microsecond') WHERE channel = $1", "pacer.pause"},
		{"a state change with its attempt row", "WITH target AS (SELECT campaign_id, channel FROM messages WHERE id = $1), att AS ( INSERT INTO message_attempts (campaign_id, message_id) SELECT campaign_id, $1 FROM target ON CONFLICT (message_id, attempt) DO NOTHING RETURNING 1), upd AS ( UPDATE messages SET state = $2::text WHERE id = $1 RETURNING 1) SELECT 1", "message.transition+attempt"},
		{"the provider's insert", "INSERT INTO provider_messages (id, channel) VALUES ($1, $2) ON CONFLICT (channel, idempotency_key) DO NOTHING RETURNING id", "provider.insert"},
		{"the provider's key lookup", "SELECT EXISTS (SELECT 1 FROM provider_messages WHERE channel = $1 AND idempotency_key = $2)", "provider.haskey"},
		{"the provider's read of the stored row", "SELECT id, channel FROM provider_messages WHERE channel = $1 AND idempotency_key = $2", "provider.read"},
		{"the provider's replay count", "UPDATE provider_messages SET replay_count = replay_count + 1 WHERE id = $1", "provider.replay"},
		{"a River statement", "UPDATE river_job SET state = 'running' WHERE id = ANY($1)", "river"},
		{"anything else", "SELECT 1", "other"},
		{"empty", "", "other"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ClassifyStatement(tt.query); got != tt.want {
				t.Errorf("ClassifyStatement = %q, want %q", got, tt.want)
			}
		})
	}
}
