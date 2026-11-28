//go:build load

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/arda-canli/campaign-composer/test/load/measure"
)

// tables prints the markdown tables of docs/load-testing.md Part C from the
// evidence files, so the document's numbers are copied from data and not typed.
// It re-judges every R1 step against the current SLO rule, so a rule fixed after
// a run is applied to the run's own recorded numbers.
func (c *cli) tables(w io.Writer) error {
	r1s, _ := filepath.Glob(filepath.Join(c.out, "r1*", "summary.json"))
	sort.Strings(r1s)
	for _, path := range r1s {
		var sum struct {
			Pool   int             `json:"pool"`
			Phases []r1PhaseResult `json:"phases"`
		}
		b, err := os.ReadFile(path) //nolint:gosec // the harness's own output
		if err != nil {
			return err
		}
		if err := json.Unmarshal(b, &sum); err != nil {
			return fmt.Errorf("decode %s: %w", path, err)
		}
		fmt.Fprintf(w, "\n#### %s (messaging service pool %d)\n", filepath.Base(filepath.Dir(path)), sum.Pool)
		for _, ph := range sum.Phases {
			fmt.Fprintf(w, "\n**%s** (%d%% of requests repeat an earlier key)\n\n", ph.Phase, ph.ReplayPct)
			fmt.Fprintln(w, "| offered /s | served /s | errors | dropped | p50 ms | p95 ms | p99 ms | first-send p99 | replay p50 / p99 | Postgres CPU % | service CPU % | k6 CPU % | commits /s | WAL fsync /s (mean ms) | SLO |")
			fmt.Fprintln(w, "|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|")
			var stats []measure.StepStat
			for _, s := range ph.Steps {
				stats = append(stats, s.Stat)
			}
			first, why := measure.FirstBreak(stats, r1SLO)
			for i, s := range ph.Steps {
				verdict := "met"
				if b := r1SLO.Broken(s.Stat); len(b) > 0 {
					verdict = strings.Join(b, "; ")
				}
				fmt.Fprintf(w, "| %d | %.0f | %d | %d | %.1f | %.1f | %.1f | %.1f | %.1f / %.1f | %.0f | %.0f | %.0f | %.0f | %.0f (%.2f) | %s |\n",
					s.Rate, s.Stat.AchievedPerSecond(), s.Stat.Errors(), s.Stat.Dropped, s.Stat.P50, s.Stat.P95, s.Stat.P99, s.K6.First.P99, s.K6.Replay.P50, s.K6.Replay.P99,
					s.CPU["postgres"], s.CPU["sms-service"], s.CPU["load-k6"], s.CommitsPerS, s.WALFsyncsPerS, s.WALFsyncMeanMS, verdict)
				_ = i
			}
			if first < 0 {
				fmt.Fprintf(w, "\nNo step broke the SLO.\n")
			} else {
				fmt.Fprintf(w, "\nFirst break at %.0f/s: %s.\n", stats[first].Rate, strings.Join(why, "; "))
			}
		}
	}
	return c.r4Tables(w)
}

// r4Tables prints one table row per R4 run: what was configured, what was
// achieved against the target, and the numbers that say why.
func (c *cli) r4Tables(w io.Writer) error {
	paths, _ := filepath.Glob(filepath.Join(c.out, "r4", "*", "run*", "r4.json"))
	sort.Strings(paths)
	if len(paths) == 0 {
		return nil
	}
	fmt.Fprintln(w, "\n#### R4 runs")
	fmt.Fprintln(w, "\n| run | audience sms / email | cap | workers per queue x replicas | horizon | pool / max_conn | sync | target /s | sustained sms / email (/s) | share of target | provider busiest 1 s (cap) | sender busiest (bound) | late slots given up (share) | snoozes per message | acquire: calls, mean ms | transition+attempt mean ms | waiting on the pacer row (mean / max) | Postgres CPU % | all containers CPU % | commits per message | WAL fsync /s (mean ms) | assertions |")
	fmt.Fprintln(w, "|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|")
	for _, path := range paths {
		var ev r4Evidence
		b, err := os.ReadFile(path) //nolint:gosec // the harness's own output
		if err != nil {
			return err
		}
		if err := json.Unmarshal(b, &ev); err != nil {
			return fmt.Errorf("decode %s: %w", path, err)
		}
		var res runResult
		if sb, err := os.ReadFile(filepath.Join(filepath.Dir(path), "summary.json")); err == nil { //nolint:gosec // the harness's own output
			_ = json.Unmarshal(sb, &res)
		}
		sms, em := ev.Channels["sms"], ev.Channels["email"]
		acq := ev.Isolated["pacer.acquire@campaign"]
		tr := ev.Isolated["message.transition+attempt@campaign"]
		cfg := ev.Config
		verdict := "all held"
		if !res.Pass {
			verdict = "FAILED"
		}
		fmt.Fprintf(w, "| %s | %d / %d | %d | %d x %d | %s | %d / %d | %s | %.0f | %.0f / %.0f | %.0f%% / %.0f%% | %d / %d (%d) | %d / %d (%d) | %.1f%% / %.1f%% | %.2f | %d, %.1f | %.2f | %.1f / %.0f | %.0f | %.0f | %.1f | %.0f (%.2f) | %s |\n",
			filepath.Base(filepath.Dir(filepath.Dir(path))), res.Channels["sms"].Audience, res.Channels["email"].Audience, cfg.Cap, cfg.WorkersPerQueue, cfg.Replicas, cfg.Horizon,
			cfg.WorkerDBMaxConns, cfg.PGMaxConns, cfg.SyncCommit, cfg.TargetPerS, sms.SustainedPerS, em.SustainedPerS, sms.ShareOfTarget*100, em.ShareOfTarget*100,
			sms.ProviderMax, em.ProviderMax, cfg.Cap, sms.SenderMax, em.SenderMax, sms.SenderBound, sms.LateShare*100, em.LateShare*100, (sms.SnoozesPerMessage+em.SnoozesPerMessage)/2,
			acq.Calls, acq.MeanMS, tr.MeanMS, ev.Postgres.PacerLockMean, ev.Postgres.PacerLockMax, ev.Postgres.CPUMean, ev.VMCPU, ev.Postgres.CommitsPerMsg, ev.Postgres.WALFsyncsPerS, ev.Postgres.WALFsyncMeanMS, verdict)
	}
	return nil
}
