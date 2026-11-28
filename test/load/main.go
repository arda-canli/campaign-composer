//go:build load

// Command load is the end-to-end load proof of the Composer
// (T12a): it runs the real docker compose stack at scale and asserts, in code,
// that the 100 messages per second per channel cap holds (measured at the
// provider and at the sender), that nobody is messaged twice, that every message
// ends in one final state and that a consent withdrawal is honoured, clean, with
// injected faults and through crashes, with hundreds of live viewers beside it.
//
//	go run -tags load ./test/load <command> [flags]
//
// Commands: r2 r3 r5 r6 ctl-breach ctl-dup env. Each run writes its evidence
// under docs/load-testing/ and the command exits non-zero when an assertion
// fails (or, for a control, when a detector fails to trip).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"
)

// The audience of the main runs: the seven biggest cities of the seed. With the
// 100,000-customer seed (42) this is about 73,000 customers, 59,000 reachable
// by SMS and 51,700 by email: a little over 50,000 per channel.
var bigCities = []string{"İstanbul", "Ankara", "İzmir", "Bursa", "Antalya", "Adana", "Konya"}

// consentG is the grace the consent assertion allows between a withdrawal and
// the provider stamping a message: the longest a message can legitimately sit
// between its consent check and the call. It is two pacer horizons (a send that
// waits for its slot, goes stale and waits for a second one: 2 x 500 ms) plus
// the 20 ms consent batch window, two late tolerances (2 x 30 ms) and about 400 ms
// for a slow commit or a busy VM. The first design had one horizon (700 ms);
// section 5.7 of docs/load-testing.md says why that was too tight.
const consentG = 1500 * time.Millisecond

// consentSingleWaitG is that first, tighter grace. It is no longer an assertion;
// the report counts the messages that went beyond it.
const consentSingleWaitG = 700 * time.Millisecond

// A small audience for the warm-up and the controls (about 1,500 customers).
var smallCities = []string{"Muğla"}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "load:", err)
		os.Exit(1)
	}
}

type cli struct {
	dir      string
	out      string
	tool     string
	base     string
	cap      int
	runs     int
	targets  string
	reset    bool
	raw      bool
	small    bool
	cont     bool
	first    int
	headroom string
	viewers  int
	logger   *log.Logger
	// The scaling runs (T12b) use compose.scaling.yml and, for R4, more than one
	// worker replica.
	scaling  bool
	noWarm   bool
	replicas int
	r1       r1Flags
	r4       r4Flags
}

// newStack is the stack the command drives: the load proof's, or the scaling
// runs' with the sizing variables.
func (c *cli) newStack() *stack {
	if c.scaling {
		return newScalingStack(c.dir, c.logger)
	}
	return newStack(c.dir, c.logger)
}

func run() error {
	if len(os.Args) < 2 {
		return errors.New("usage: load <r1|r2|r3|r4|r5|r6|ctl-breach|ctl-dup|env> [flags]")
	}
	cmd := os.Args[1]
	c := &cli{logger: log.New(os.Stderr, "", log.Ltime)}
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.StringVar(&c.dir, "dir", ".", "repository root (where docker-compose.yml is)")
	fs.StringVar(&c.out, "out", "docs/load-testing", "where the evidence goes")
	fs.StringVar(&c.tool, "tool", "bin/loadtool", "linux build of test/load/tool, mounted into throwaway containers")
	fs.StringVar(&c.base, "url", "http://localhost:3000", "the published nginx address")
	fs.IntVar(&c.cap, "cap", 100, "the per-channel per-second cap the assertions enforce (S1)")
	fs.IntVar(&c.runs, "runs", 0, "campaigns to run on the stack (0 = the command's default)")
	fs.StringVar(&c.targets, "targets", "worker,api", "r5: services to kill, one campaign each")
	fs.BoolVar(&c.reset, "reset", true, "reset the stack (down -v, up) first")
	fs.BoolVar(&c.raw, "raw", false, "controls: report the failed assertions as an ordinary run would (exit 1) instead of expecting them")
	fs.BoolVar(&c.small, "small", false, "a small audience (about 1,200 per channel) instead of the full one: for trying the harness out, not evidence")
	fs.BoolVar(&c.cont, "continue", false, "keep running the remaining runs after one fails its assertions (the exit status is still non-zero)")
	fs.IntVar(&c.first, "first-run", 1, "number of the first run, for adding runs to a series already written")
	fs.StringVar(&c.headroom, "headroom", "", "r2: set PACER_HEADROOM (an experiment; the default 0.10 is what the demo runs)")
	fs.IntVar(&c.viewers, "viewers", 990, "r6: live viewers")
	fs.BoolVar(&c.noWarm, "skip-warmup", false, "skip the warm-up campaign (r4: a step that collapses would spend minutes on it)")
	fs.IntVar(&c.replicas, "replicas", 1, "r4: worker replicas (docker compose up --scale worker=N)")
	c.r1.register(fs)
	c.r4.register(fs)
	if err := fs.Parse(os.Args[2:]); err != nil {
		return fmt.Errorf("flags: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	abs, err := filepath.Abs(c.dir)
	if err != nil {
		return fmt.Errorf("resolve -dir: %w", err)
	}
	c.dir = abs
	if !filepath.IsAbs(c.out) {
		c.out = filepath.Join(c.dir, c.out)
	}
	if !filepath.IsAbs(c.tool) {
		c.tool = filepath.Join(c.dir, c.tool)
	}

	switch cmd {
	case "r2":
		return c.r2(ctx)
	case "r3":
		return c.r3(ctx)
	case "r5":
		return c.r5(ctx)
	case "r6":
		return c.r6(ctx)
	case "r1":
		c.scaling = true
		return c.runR1(ctx)
	case "r4":
		c.scaling = true
		return c.runR4(ctx)
	case "tables":
		return c.tables(os.Stdout)
	case "ctl-breach":
		return c.ctlBreach(ctx)
	case "ctl-dup":
		return c.ctlDup(ctx)
	case "attempt-cost":
		h, err := c.attach(ctx)
		if err != nil {
			return err
		}
		return h.writeAttemptCost(ctx, filepath.Join(c.out, "r2", "attempt-cost.json"))
	case "aggregate":
		return aggregateDir(c.out)
	case "env":
		h, err := c.attach(ctx)
		if err != nil {
			return err
		}
		return h.captureEnvironment(ctx, "attached", nil)
	default:
		return fmt.Errorf("unknown command %q", cmd)
	}
}

// attach connects to a stack that is already up.
func (c *cli) attach(ctx context.Context) (*harness, error) {
	h := &harness{stack: c.newStack(), log: c.logger, out: c.out, toolPath: c.tool, workerReplicas: max(c.replicas, 1)}
	a, err := newAPI(c.base)
	if err != nil {
		return nil, err
	}
	h.api = a
	if err := a.login(ctx, "zeynep", "demo-password"); err != nil {
		return nil, err
	}
	if err := h.measureOffset(ctx); err != nil {
		return nil, err
	}
	return h, nil
}

// fresh resets the stack with env, waits for the web port, signs in and writes
// the environment record. It then runs a small warm-up campaign, so the first
// measured run does not pay for cold connection pools and caches.
func (c *cli) fresh(ctx context.Context, name string, env []string) (*harness, error) {
	h := &harness{stack: c.newStack(), log: c.logger, out: c.out, toolPath: c.tool, workerReplicas: max(c.replicas, 1)}
	if c.reset {
		var scale []string
		if c.replicas > 1 {
			scale = []string{"--scale", fmt.Sprintf("worker=%d", c.replicas)}
		}
		if err := h.stack.resetWith(ctx, env, nil, scale); err != nil {
			return nil, err
		}
	}
	if c.scaling {
		if err := h.enablePGStatStatements(ctx); err != nil {
			return nil, err
		}
	}
	a, err := newAPI(c.base)
	if err != nil {
		return nil, err
	}
	h.api = a
	if err := waitLogin(ctx, a); err != nil {
		return nil, err
	}
	if err := h.measureOffset(ctx); err != nil {
		return nil, err
	}
	if err := h.captureEnvironment(ctx, name, env); err != nil {
		return nil, err
	}
	if c.noWarm {
		return h, nil
	}
	warm := &scenario{
		Name: "warmup-" + name, Label: "warm-up", Cities: smallCities, Cap: c.cap, G: time.Second,
		Deadline: func(d time.Duration) time.Duration { return d + 5*time.Minute },
	}
	r, err := h.runCampaign(ctx, warm, 1)
	if err != nil {
		return nil, fmt.Errorf("warm-up: %w", err)
	}
	_, _ = r.mon.finish()
	r.host.finish()
	h.log.Printf("warm-up campaign %s done", r.id)
	return h, nil
}

func waitLogin(ctx context.Context, a *api) error {
	deadline := time.Now().Add(3 * time.Minute)
	for {
		err := a.login(ctx, "zeynep", "demo-password")
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the stack did not answer: %w", err)
		}
		select {
		case <-time.After(2 * time.Second):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (c *cli) r2(ctx context.Context) error {
	runs := cmpOr(c.runs, 3)
	env := []string{"MOCK_FAULTS=off", "MOCK_RATE_LIMIT=10000", "MOCK_FAULT_SEED=1"}
	name, label := "r2", "R2 clean"
	if c.headroom != "" {
		// An experiment, not the product's setting: the pacer leaves this share of
		// the cap unused. It is recorded in the run's env and in its name.
		env = append(env, "PACER_HEADROOM="+c.headroom)
		name, label = "r2-headroom"+c.headroom, "R2 clean, headroom "+c.headroom
	}
	h, err := c.fresh(ctx, name, env)
	if err != nil {
		return err
	}
	sc := &scenario{
		Name: name, Label: label, Cities: c.audience(bigCities), Cap: c.cap, G: consentG, Env: env, Clean: true, Exact: true,
		Revoke:   &revokeSpec{At: 0.30, Pct: 0.01, HeadPer: 150},
		Deadline: func(d time.Duration) time.Duration { return d + 8*time.Minute },
	}
	serr := h.series(ctx, sc, runs, c)
	// What the attempt log (D-020) costs, while the last run's data is still there
	// (whether or not the series passed: the cost does not depend on S1).
	return errors.Join(serr, h.writeAttemptCost(ctx, filepath.Join(c.out, name, "attempt-cost.json")))
}

// series runs the scenario `runs` times on the stack, stopping at the first run
// whose assertions fail, and writes the cross-run aggregate.
func (h *harness) series(ctx context.Context, sc *scenario, runs int, c *cli) error {
	var rows []aggregateRow
	var failed []string
	for i := c.first; i < c.first+runs; i++ {
		res, err := h.oneRun(ctx, sc, i)
		if res != nil {
			rows = append(rows, aggregateRow{Scenario: sc.Name, Run: i, Pass: res.Pass, Numbers: headline(res)})
			if !res.Pass {
				for _, f := range failedChecks(res) {
					failed = append(failed, fmt.Sprintf("run %d: %s: %s", i, f.ID, f.Detail))
				}
			}
		}
		if err != nil {
			return errors.Join(err, writeAggregate(filepath.Join(c.out, sc.Name, "aggregate.json"), rows))
		}
		if res != nil && !res.Pass && !c.cont {
			break
		}
	}
	if err := writeAggregate(filepath.Join(c.out, sc.Name, "aggregate.json"), rows); err != nil {
		return err
	}
	if len(failed) > 0 {
		return fmt.Errorf("ASSERTIONS FAILED:\n  %s", strings.Join(failed, "\n  "))
	}
	h.log.Printf("%s: %d of %d runs, every assertion held", sc.Name, len(rows), runs)
	return nil
}

func failedChecks(res *runResult) []check {
	var out []check
	for _, k := range res.Checks {
		if !k.Pass {
			out = append(out, k)
		}
	}
	return out
}

func cmpOr(v, def int) int {
	if v > 0 {
		return v
	}
	return def
}

// oneRun is the whole life of one campaign: run it, collect, judge, write.
func (h *harness) oneRun(ctx context.Context, sc *scenario, index int) (*runResult, error) {
	r, err := h.runCampaign(ctx, sc, index)
	if err != nil {
		if r != nil {
			if _, e := r.mon.finish(); e != nil {
				h.log.Printf("monitor: %v", e)
			}
			r.host.finish()
		}
		return nil, err
	}
	samples, merr := r.mon.finish()
	if merr != nil {
		h.log.Printf("monitor: %v", merr)
	}
	hosts := r.host.finish()
	res, cs, d, err := h.analyze(ctx, r, samples, hosts, analysisOptions{})
	if err != nil {
		return nil, err
	}
	res.Metrics, res.MetricsReset = metricDeltas(r.before, r.after)
	if err := h.writeRun(r, res, d, samples, hosts); err != nil {
		return res, err
	}
	for _, k := range cs.list {
		status := "ok  "
		if !k.Pass {
			status = "FAIL"
		}
		h.log.Printf("  %s %-34s %s", status, k.ID, k.Detail)
	}
	h.log.Printf("%s run %d: %s", sc.Name, index, map[bool]string{true: "every assertion held", false: "ASSERTION FAILED"}[res.Pass])
	return res, nil
}

func metricDeltas(before, after map[string]metrics) (map[string]map[string]float64, map[string][]string) {
	out := map[string]map[string]float64{}
	resets := map[string][]string{}
	for svc, a := range after {
		delta, reset := diffMetrics(before[svc], a)
		keep := map[string]float64{}
		for k, v := range delta {
			if v != 0 && !strings.Contains(k, "_bucket{") && !strings.HasPrefix(k, "go_") {
				keep[k] = v
			}
		}
		out[svc] = keep
		if len(reset) > 0 {
			resets[svc] = reset
		}
	}
	return out, resets
}

// audience is the cities of a run: the full audience, or the small one under
// -small.
func (c *cli) audience(full []string) []string {
	if c.small {
		return smallCities
	}
	return full
}

// writeAttemptCost measures the cost of the attempt log on the newest finished
// campaign of the stack.
func (h *harness) writeAttemptCost(ctx context.Context, path string) error {
	rows, err := h.stack.query(ctx, "campaign", "SELECT id FROM campaigns WHERE status = 'completed' ORDER BY created_at DESC LIMIT 1")
	if err != nil || len(rows) != 1 {
		return problem(err, "find a finished campaign (%d rows)", len(rows))
	}
	cost, err := h.attemptCost(ctx, rows[0])
	if err != nil {
		return fmt.Errorf("attempt cost: %w", err)
	}
	return writeJSON(path, cost)
}
