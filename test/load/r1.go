//go:build load

package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/arda-canli/campaign-composer/test/load/measure"
)

// k6Image is pinned by version; the digest it resolved to is in the run's
// environment record.
const k6Image = "grafana/k6:0.58.0"

// R1 (T12b): the messaging service on its own. See docs/load-testing.md Part C.
type r1Flags struct {
	steps    string
	stepSecs int
	gapSecs  int
	pool     int
	name     string
	phases   string
	maxVUs   int
}

func (f *r1Flags) register(fs *flag.FlagSet) {
	fs.StringVar(&f.steps, "r1-steps", "100,200,400,700,1000,1500,2000,3000", "r1: offered rates of the ramp, requests per second")
	fs.IntVar(&f.stepSecs, "r1-step-seconds", 30, "r1: how long each step lasts")
	fs.IntVar(&f.gapSecs, "r1-gap-seconds", 3, "r1: idle time between steps")
	fs.IntVar(&f.pool, "r1-pool", 10, "r1: the messaging service's database pool (DB_MAX_CONNS)")
	fs.StringVar(&f.name, "r1-name", "r1", "r1: output directory under -out")
	fs.StringVar(&f.phases, "r1-phases", "unique,replay10,replay50", "r1: phases to run, in order; the replay phases repeat keys of the unique one")
	fs.IntVar(&f.maxVUs, "r1-max-vus", 1200, "r1: the most virtual users one step may use (the VM has 3.8 GB)")
}

// The stated service levels of R1: where a step stops being sustained.
var r1SLO = measure.SLO{P99MS: 250, MaxErrorRate: 0.001, MinAchieved: 0.95}

type r1Phase struct {
	Name      string
	ReplayPct int
	// Campaign is the tag every message of the phase carries, so the provider's
	// own counters can be read for the phase alone.
	Campaign string
}

var r1Phases = map[string]r1Phase{
	"unique":   {"unique", 0, "00000000-0000-4000-8000-0000000000a1"},
	"replay10": {"replay10", 10, "00000000-0000-4000-8000-0000000000a2"},
	"replay50": {"replay50", 50, "00000000-0000-4000-8000-0000000000a3"},
}

// r1StepResult is one step with what the system under it was doing.
type r1StepResult struct {
	Phase string           `json:"phase"`
	Rate  int              `json:"offered_per_s"`
	Stat  measure.StepStat `json:"stat"`
	K6    measure.K6Step   `json:"k6"`
	// What the machine did during the step (the generator's first and last
	// request start the window).
	WindowS         float64            `json:"window_s"`
	CPU             map[string]float64 `json:"container_cpu_percent_mean"`
	CPUMax          map[string]float64 `json:"container_cpu_percent_max"`
	PostgresMemMiB  float64            `json:"postgres_mem_mib_max"`
	CommitsPerS     float64            `json:"messaging_commits_per_s"`
	CommitsPerReq   float64            `json:"messaging_commits_per_request"`
	WALMBPerS       float64            `json:"wal_mb_per_s"`
	WALFsyncsPerS   float64            `json:"wal_fsyncs_per_s"`
	WALFsyncMeanMS  float64            `json:"wal_fsync_mean_ms"`
	ActiveMean      float64            `json:"pg_active_backends_mean"`
	ConnsMax        float64            `json:"pg_connections_max"`
	Waits           []waitShare        `json:"pg_wait_profile_messaging"`
	Broken          []string           `json:"slo_broken,omitempty"`
	SustainedPassed bool               `json:"slo_met"`
}

type r1PhaseResult struct {
	Phase      string         `json:"phase"`
	ReplayPct  int            `json:"replay_percent"`
	Rates      []int          `json:"rates"`
	Steps      []r1StepResult `json:"steps"`
	FirstBreak int            `json:"first_breaking_step_index"`
	Saturation string         `json:"saturation"`
	LastGood   int            `json:"highest_sustained_rate"`
	Provider   provStats      `json:"provider_stats_for_the_phase"`
	Checks     []check        `json:"checks"`
	PGSS       []pgssRow      `json:"pg_stat_statements_top"`
}

func parseRates(s string) ([]int, error) {
	var out []int
	for _, f := range strings.Split(s, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(f))
		if err != nil || n < 1 {
			return nil, fmt.Errorf("a rate must be a positive integer, got %q", f)
		}
		out = append(out, n)
	}
	return out, nil
}

func (h *harness) enablePGStatStatements(ctx context.Context) error {
	if _, err := h.stack.query(ctx, "postgres", "CREATE EXTENSION IF NOT EXISTS pg_stat_statements"); err != nil {
		return fmt.Errorf("enable pg_stat_statements: %w", err)
	}
	return nil
}

func (c *cli) runR1(ctx context.Context) error {
	f := c.r1
	rates, err := parseRates(f.steps)
	if err != nil {
		return err
	}
	var phases []r1Phase
	for _, name := range strings.Split(f.phases, ",") {
		p, ok := r1Phases[strings.TrimSpace(name)]
		if !ok {
			return fmt.Errorf("unknown phase %q (want unique, replay10, replay50)", name)
		}
		phases = append(phases, p)
	}
	env := []string{
		// The service alone, on a clean path: no latency, no random fault, a
		// limiter far above the ramp, and no delivery status moving (the delay is
		// longer than the run), so only the accept path is measured.
		"MOCK_FAULTS=off", "MOCK_RATE_LIMIT=100000", "MOCK_FAULT_SEED=1", "MOCK_DELAY_MIN=24h", "MOCK_DELAY_MAX=24h",
		fmt.Sprintf("PROVIDER_DB_MAX_CONNS=%d", f.pool),
	}
	h := &harness{stack: c.newStack(), log: c.logger, out: filepath.Join(c.out, f.name), toolPath: c.tool, workerReplicas: 1}
	if c.reset {
		if err := h.stack.resetWith(ctx, env, []string{"sms-service"}, nil); err != nil {
			return err
		}
	}
	if err := h.enablePGStatStatements(ctx); err != nil {
		return err
	}
	if err := h.measureOffset(ctx); err != nil {
		return err
	}
	if err := h.captureEnvironment(ctx, "r1", env); err != nil {
		return err
	}

	stream, err := startStatsStream(ctx)
	if err != nil {
		return err
	}
	pg, err := startPGSampler(ctx, h.stack, time.Second)
	if err != nil {
		stream.finish()
		return err
	}

	var results []*r1PhaseResult
	var runErr error
	pools := map[string][]int{} // phase -> keys it stored per step (the replay phases draw from "unique")
	for _, ph := range phases {
		res, perr := h.r1Phase(ctx, c, ph, rates, pools)
		if res != nil {
			results = append(results, res)
		}
		if perr != nil {
			runErr = fmt.Errorf("phase %s: %w", ph.Name, perr)
			break
		}
	}
	hosts := stream.finish()
	samples, pgErr := pg.finish()
	if pgErr != nil {
		h.log.Printf("pg sampler: %v", pgErr)
	}
	for _, res := range results {
		h.r1Attach(res, hosts, samples)
		if err := h.r1Write(res); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("write: %w", err))
		}
	}
	if err := writeJSON(filepath.Join(h.out, "summary.json"), map[string]any{
		"slo": r1SLO, "pool": f.pool, "step_seconds": f.stepSecs, "phases": results, "generator": k6Image,
	}); err != nil {
		return err
	}
	var failed []string
	for _, res := range results {
		for _, k := range res.Checks {
			if !k.Pass {
				failed = append(failed, res.Phase+": "+k.ID+": "+k.Detail)
			}
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("R1 ASSERTIONS FAILED:\n  %s", strings.Join(failed, "\n  "))
	}
	return runErr
}

// r1Phase runs one k6 ramp and keeps its raw answer.
func (h *harness) r1Phase(ctx context.Context, c *cli, ph r1Phase, rates []int, pools map[string][]int) (*r1PhaseResult, error) {
	f := c.r1
	if err := h.pgssReset(ctx); err != nil {
		return nil, err
	}
	args := []string{"run", "--rm", "--name", "campaign-composer-load-k6", "--network", "campaign-composer_backend", "--ulimit", "nofile=65536:65536",
		"-v", filepath.Join(c.dir, "test/load/k6") + ":/scripts:ro",
		"-e", "BASE=http://sms-service:8090", "-e", "TOKEN=" + smsToken,
		"-e", "STEPS=" + joinInts(rates), "-e", "STEP_SECONDS=" + itoa(f.stepSecs), "-e", "GAP_SECONDS=" + itoa(f.gapSecs),
		"-e", "REPLAY_PCT=" + itoa(ph.ReplayPct), "-e", "PHASE=" + ph.Name, "-e", "CAMPAIGN_ID=" + ph.Campaign,
		"-e", "MAX_VUS=" + itoa(f.maxVUs),
	}
	if ph.ReplayPct > 0 {
		prev, ok := pools["unique"]
		if !ok {
			return nil, fmt.Errorf("phase %s repeats keys of the unique phase, which has not run on this stack", ph.Name)
		}
		args = append(args, "-e", "POOL_CAMPAIGN="+r1Phases["unique"].Campaign, "-e", "POOL_STEPS="+joinInts(rates), "-e", "POOL_COUNTS="+joinInts(prev), "-e", "NEW_BASE=3000000")
	}
	args = append(args, k6Image, "run", "/scripts/r1.js")
	before, err := h.providerStats(ctx, "sms", "")
	if err != nil {
		return nil, err
	}
	h.log.Printf("r1 %s: k6 ramp %v, %d s each, %d%% repeats", ph.Name, rates, f.stepSecs, ph.ReplayPct)
	began := time.Now()
	cmd := exec.CommandContext(ctx, "docker", args...) //nolint:gosec // fixed binary; harness-built arguments
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("k6: %w: %s", err, tail(errOut.String(), 1500))
	}
	sum, err := measure.ParseK6Summary(out.Bytes())
	if err != nil {
		return nil, fmt.Errorf("%w; k6 said: %s", err, tail(errOut.String(), 800))
	}
	stats, err := sum.Stats(rates)
	if err != nil {
		return nil, err
	}
	h.log.Printf("r1 %s: ramp done in %s", ph.Name, time.Since(began).Round(time.Second))

	res := &r1PhaseResult{Phase: ph.Name, ReplayPct: ph.ReplayPct, Rates: rates}
	counts := make([]int, len(rates))
	for i, r := range rates {
		k := sum.Steps[strconv.Itoa(r)]
		counts[i] = int(k.Started)
		res.Steps = append(res.Steps, r1StepResult{Phase: ph.Name, Rate: r, Stat: stats[i], K6: k})
	}
	if ph.Name == "unique" {
		pools["unique"] = counts
	}
	idx, why := measure.FirstBreak(stats, r1SLO)
	res.FirstBreak = idx
	res.LastGood = 0
	for i := range res.Steps {
		res.Steps[i].Broken = r1SLO.Broken(stats[i])
		res.Steps[i].SustainedPassed = len(res.Steps[i].Broken) == 0
		if i < idx || idx < 0 {
			res.LastGood = rates[i]
		}
	}
	switch {
	case idx < 0:
		res.Saturation = fmt.Sprintf("no step broke the SLO (p99 <= %.0f ms, errors <= %.1f%%, served >= %.0f%% of offered); the ramp ended at %d/s before saturation", r1SLO.P99MS, r1SLO.MaxErrorRate*100, r1SLO.MinAchieved*100, rates[len(rates)-1])
	default:
		res.Saturation = fmt.Sprintf("first break at %d/s: %s; the highest sustained step was %d/s", rates[idx], strings.Join(why, "; "), res.LastGood)
	}

	// What the provider itself counted for this phase. A repeat carries the
	// earlier phase's campaign tag (it must be the same request), so its replay
	// is counted on that campaign: the replays of the phase are read as the
	// growth of the channel-wide count.
	if res.Provider, err = h.providerStats(ctx, "sms", ph.Campaign); err != nil {
		return res, err
	}
	chanWide, err := h.providerStats(ctx, "sms", "")
	if err != nil {
		return res, err
	}
	providerReplays := chanWide.Replays.Idempotent - before.Replays.Idempotent
	var ok, replayed, missed, started, errs int64
	for _, s := range res.Steps {
		ok += s.K6.OK
		replayed += s.K6.Replayed
		missed += s.K6.ReplayMissed
		started += s.K6.Started
		errs += s.Stat.Errors()
	}
	add := func(id, claim string, pass bool, format string, a ...any) {
		res.Checks = append(res.Checks, check{ID: id, Claim: claim, Pass: pass, Detail: fmt.Sprintf(format, a...)})
	}
	add("R1.stored", "the provider stored exactly the first sends the generator saw acknowledged (a message the provider answered 5xx or not at all would show here as a difference, not be lost)",
		res.Provider.Accepted >= ok && res.Provider.Accepted <= ok+errs,
		"provider stored %d; generator saw %d first-send 202s and %d answers that were not a success", res.Provider.Accepted, ok, errs)
	add("R1.no-duplicates", "no recipient was stored twice: a repeated key is answered from the stored message",
		res.Provider.DuplicateRecipients == 0 && res.Provider.MaxPerRecipient <= 1 && res.Provider.Accepted > 0,
		"duplicate_recipients %d, max_per_recipient %d over %d stored", res.Provider.DuplicateRecipients, res.Provider.MaxPerRecipient, res.Provider.Accepted)
	if ph.ReplayPct > 0 {
		// Repeats that found their key must be answered as replays, and the
		// provider's own count of replays must agree with the generator's.
		add("R1.replays", "every repeat of a stored key was answered as a replay, and the provider counted the same number",
			providerReplays == replayed && replayed > 0,
			"generator saw %d replay answers, the provider counted %d more replays than before the phase; %d repeats found no key (stored as new: the earlier phase's key was missing)", replayed, providerReplays, missed)
	}
	add("R1.clean", "the mock's own limiter and random faults stayed out of the way, so every error is the service's",
		chanWide.RateLimited.Limiter == 0 && chanWide.RateLimited.Random == 0 && chanWide.Faults.FiveXX == 0 && chanWide.Faults.AckLost == 0,
		"rate_limited %+v, faults %+v (since the stack started)", chanWide.RateLimited, chanWide.Faults)
	if res.PGSS, err = h.pgssTop(ctx, 12); err != nil {
		return res, err
	}
	return res, nil
}

func joinInts(v []int) string {
	s := make([]string, len(v))
	for i, n := range v {
		s[i] = strconv.Itoa(n)
	}
	return strings.Join(s, ",")
}

// r1Attach sets each step against what the machine did in its window. The
// generator's timestamps are the VM's clock; the stats stream's are the host's.
func (h *harness) r1Attach(res *r1PhaseResult, hosts []hostSample, samples []pgSample) {
	commits := pgPoints(samples, func(s pgSample) float64 { return s.Commits["messaging"] })
	walBytes := pgPoints(samples, func(s pgSample) float64 { return s.WALBytes })
	fsyncs := pgPoints(samples, func(s pgSample) float64 { return s.WALFsyncs })
	fsyncMS := pgPoints(samples, func(s pgSample) float64 { return s.WALFsyncMS })
	active := pgPoints(samples, func(s pgSample) float64 { return float64(s.Active) })
	conns := pgPoints(samples, func(s pgSample) float64 { return float64(s.Conns) })
	for i := range res.Steps {
		st := &res.Steps[i]
		// Leave the first and last second out: the window is when requests
		// started, and the answers trail it.
		from := time.UnixMilli(int64(st.K6.FirstStartMS)).UTC().Add(time.Second)
		to := time.UnixMilli(int64(st.K6.LastStartMS)).UTC()
		st.WindowS = to.Sub(from).Seconds()
		if st.WindowS <= 1 {
			continue
		}
		st.CPU, st.CPUMax = map[string]float64{}, map[string]float64{}
		var inWindow []hostSample
		for _, hs := range hosts {
			if t := hs.At.Add(h.offset); !t.Before(from) && !t.After(to) {
				inWindow = append(inWindow, hs)
			}
		}
		for _, hs := range inWindow {
			for name, cpu := range hs.CPU {
				st.CPU[name] += cpu / float64(len(inWindow))
				st.CPUMax[name] = max(st.CPUMax[name], cpu)
			}
			st.PostgresMemMiB = max(st.PostgresMemMiB, hs.MemMiB["postgres"])
		}
		dt := to.Sub(from).Seconds()
		st.CommitsPerS = measure.DeltaBetween(commits, from, to) / dt
		if st.Stat.AchievedPerSecond() > 0 {
			st.CommitsPerReq = st.CommitsPerS / st.Stat.AchievedPerSecond()
		}
		st.WALMBPerS = measure.DeltaBetween(walBytes, from, to) / dt / (1 << 20)
		st.WALFsyncsPerS = measure.DeltaBetween(fsyncs, from, to) / dt
		if df := measure.DeltaBetween(fsyncs, from, to); df > 0 {
			st.WALFsyncMeanMS = measure.DeltaBetween(fsyncMS, from, to) / df
		}
		st.ActiveMean, _ = measure.MeanBetween(active, from, to)
		st.ConnsMax = measure.MaxBetween(conns, from, to)
		st.Waits = pgWaitProfile(samples, from, to, 0.05)
	}
}

// r1Write stores a phase's evidence: the steps as JSON and CSV, the raw
// statements, and the charts.
func (h *harness) r1Write(res *r1PhaseResult) error {
	dir := filepath.Join(h.out, res.Phase)
	if err := writeJSON(filepath.Join(dir, "steps.json"), res); err != nil {
		return err
	}
	header := []string{"offered_per_s", "started", "served", "replayed", "http429", "http5xx", "other", "failed", "dropped", "achieved_per_s",
		"p50_ms", "p95_ms", "p99_ms", "first_p99_ms", "replay_p50_ms", "replay_p99_ms", "postgres_cpu_pct", "sms_service_cpu_pct", "generator_cpu_pct",
		"commits_per_s", "commits_per_request", "wal_fsyncs_per_s", "wal_fsync_mean_ms", "wal_mb_per_s", "pg_active_mean", "slo_met"}
	var rows [][]string
	for _, s := range res.Steps {
		rows = append(rows, []string{itoa(s.Rate), itoa(int(s.Stat.Started)), itoa(int(s.Stat.Served())), itoa(int(s.Stat.Replayed)), itoa(int(s.Stat.Limited)),
			itoa(int(s.Stat.Unavailable)), itoa(int(s.Stat.Other)), itoa(int(s.Stat.Failed)), itoa(int(s.Stat.Dropped)), ftoa(s.Stat.AchievedPerSecond()),
			ftoa(s.Stat.P50), ftoa(s.Stat.P95), ftoa(s.Stat.P99), ftoa(s.K6.First.P99), ftoa(s.K6.Replay.P50), ftoa(s.K6.Replay.P99),
			ftoa(s.CPU["postgres"]), ftoa(s.CPU["sms-service"]), ftoa(s.CPU["load-k6"]),
			ftoa(s.CommitsPerS), ftoa(s.CommitsPerReq), ftoa(s.WALFsyncsPerS), ftoa(s.WALFsyncMeanMS), ftoa(s.WALMBPerS), ftoa(s.ActiveMean), strconv.FormatBool(s.SustainedPassed)})
	}
	if err := writeCSV(filepath.Join(dir, "steps.csv"), header, rows); err != nil {
		return err
	}
	var q [][]string
	for _, r := range res.PGSS {
		q = append(q, []string{r.Database, r.Kind, strconv.FormatInt(r.Calls, 10), ftoa(r.TotalMS), ftoa(r.MeanMS), ftoa(r.StddevMS), strconv.FormatInt(r.Rows, 10), strconv.FormatInt(r.WALBytes, 10), r.Query})
	}
	if err := writeCSV(filepath.Join(dir, "pg_stat_statements.csv"), []string{"database", "kind", "calls", "total_exec_ms", "mean_exec_ms", "stddev_exec_ms", "rows", "wal_bytes", "query"}, q); err != nil {
		return err
	}

	// Charts. Latencies are clipped at four times the SLO so the steps before
	// the break stay readable; a clipped point is a point above the line.
	clip := 4 * r1SLO.P99MS
	var xs, p50, p95, p99, ach, off, pgc, svc, gen []float64
	for _, s := range res.Steps {
		xs = append(xs, float64(s.Rate))
		p50, p95, p99 = append(p50, math.Min(s.Stat.P50, clip)), append(p95, math.Min(s.Stat.P95, clip)), append(p99, math.Min(s.Stat.P99, clip))
		ach, off = append(ach, s.Stat.AchievedPerSecond()), append(off, float64(s.Rate))
		pgc, svc, gen = append(pgc, s.CPU["postgres"]), append(svc, s.CPU["sms-service"]), append(gen, s.CPU["load-k6"])
	}
	charts := map[string]measure.Chart{
		"latency.svg": {Title: fmt.Sprintf("R1 %s: latency of every answered request by offered rate (clipped at %.0f ms)", res.Phase, clip), XLabel: "offered requests per second", YLabel: "milliseconds",
			Series: []measure.Series{{Name: "p50", X: xs, Y: p50}, {Name: "p95", X: xs, Y: p95}, {Name: "p99", X: xs, Y: p99}},
			HLines: []measure.Line{{Y: r1SLO.P99MS, Label: fmt.Sprintf("SLO p99 %.0f ms", r1SLO.P99MS)}}},
		"throughput.svg": {Title: fmt.Sprintf("R1 %s: served per second against offered", res.Phase), XLabel: "offered requests per second", YLabel: "served per second",
			Series: []measure.Series{{Name: "served (2xx)", X: xs, Y: ach}, {Name: "offered", X: xs, Y: off}}},
		"cpu.svg": {Title: fmt.Sprintf("R1 %s: CPU by offered rate (docker stats, percent of one core; the VM has 4)", res.Phase), XLabel: "offered requests per second", YLabel: "percent of one core",
			Series: []measure.Series{{Name: "Postgres", X: xs, Y: pgc}, {Name: "sms-service", X: xs, Y: svc}, {Name: "generator (k6)", X: xs, Y: gen}}},
	}
	for name, ch := range charts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(ch.SVG()), 0o600); err != nil {
			return fmt.Errorf("write %s: %w", name, err)
		}
	}
	return nil
}
