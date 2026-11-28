//go:build load

package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"github.com/arda-canli/campaign-composer/test/load/measure"
)

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	return os.WriteFile(path, append(b, '\n'), 0o600)
}

func writeCSV(path string, header []string, rows [][]string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	f, err := os.Create(path) //nolint:gosec // the harness's own output directory
	if err != nil {
		return fmt.Errorf("create %s: %w", path, err)
	}
	w := csv.NewWriter(f)
	if err := w.Write(header); err != nil {
		_ = f.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := w.WriteAll(rows); err != nil {
		_ = f.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	return f.Close()
}

func itoa(n int) string              { return strconv.Itoa(n) }
func ftoa(v float64) string          { return strconv.FormatFloat(v, 'f', 3, 64) }
func secs(t, from time.Time) float64 { return t.Sub(from).Seconds() }

// writeRun stores one run's evidence: the summary, the per-second series, the
// monitor's readings and the charts. Series are small (a reading a second or
// two for ten minutes); nothing per message is kept.
func (h *harness) writeRun(r *campaignRun, res *runResult, d *campaignData, samples []sample, hosts []hostSample) error {
	if err := writeJSON(r.dir+"/summary.json", res); err != nil {
		return err
	}
	zero := d.ApprovedAt

	// Per-second counts, from the second of the approval on.
	type col struct {
		name   string
		times  []time.Time
		series []int
	}
	cols := []*col{}
	for _, ch := range channels {
		var prov []time.Time
		for _, p := range d.Prov[ch] {
			prov = append(prov, p.AcceptedAt)
		}
		cols = append(cols, &col{name: ch + "_provider_accepted", times: prov}, &col{name: ch + "_attempts_started", times: d.ChannelAttempts[ch]})
	}
	// Seconds are labelled relative to the approval, over the longest series.
	span := 0
	for _, c := range cols {
		c.series = make([]int, 0)
		for _, t := range c.times {
			idx := int(t.Sub(zero).Seconds())
			if t.Before(zero) {
				idx = -1
			}
			if idx >= 0 {
				for len(c.series) <= idx {
					c.series = append(c.series, 0)
				}
				c.series[idx]++
			}
		}
		span = max(span, len(c.series))
	}
	header := []string{"second_since_approval"}
	for _, c := range cols {
		header = append(header, c.name)
	}
	rows := make([][]string, span)
	for i := range span {
		row := []string{itoa(i)}
		for _, c := range cols {
			v := 0
			if i < len(c.series) {
				v = c.series[i]
			}
			row = append(row, itoa(v))
		}
		rows[i] = row
	}
	if err := writeCSV(r.dir+"/per_second.csv", header, rows); err != nil {
		return err
	}

	// The monitor's readings.
	mh := []string{"second_since_approval", "sms_accepted_or_beyond", "email_accepted_or_beyond", "sms_queued", "email_queued", "sms_sending", "email_sending",
		"river_sms_available", "river_sms_running", "river_sms_scheduled", "river_email_available", "river_email_running", "river_email_scheduled",
		"sms_paused", "email_paused", "pg_connections", "pg_active", "reading_ms"}
	mrows := make([][]string, 0, len(samples))
	b2i := func(b bool) string {
		if b {
			return "1"
		}
		return "0"
	}
	for _, s := range samples {
		at := time.Unix(0, int64(s.VM*1e9)).UTC()
		mrows = append(mrows, []string{ftoa(secs(at, zero)), itoa(s.accepted("sms")), itoa(s.accepted("email")), itoa(s.States["sms/queued"]), itoa(s.States["email/queued"]),
			itoa(s.States["sms/sending"]), itoa(s.States["email/sending"]),
			itoa(s.River["send_sms/available"]), itoa(s.River["send_sms/running"]), itoa(s.River["send_sms/scheduled"]),
			itoa(s.River["send_email/available"]), itoa(s.River["send_email/running"]), itoa(s.River["send_email/scheduled"]),
			b2i(s.Paused["sms"]), b2i(s.Paused["email"]), itoa(s.Conns), itoa(s.Active), strconv.FormatInt(s.Elapsed.Milliseconds(), 10)})
	}
	if err := writeCSV(r.dir+"/monitor.csv", mh, mrows); err != nil {
		return err
	}
	if err := writeJSON(r.dir+"/host.json", hosts); err != nil {
		return err
	}

	if r.containerViewers != nil {
		if err := writeJSON(r.dir+"/viewers.json", map[string]any{"viewers": r.containerViewers, "established_after_s": r.establishedS, "nginx": r.nginxLog, "api_poll": r.apiPoll}); err != nil {
			return err
		}
	}

	// Charts.
	xs := make([]float64, span)
	for i := range xs {
		xs[i] = float64(i)
	}
	asF := func(c *col) []float64 {
		out := make([]float64, span)
		for i := range out {
			if i < len(c.series) {
				out[i] = float64(c.series[i])
			}
		}
		return out
	}
	marks := []measure.Mark{}
	for _, e := range r.events {
		marks = append(marks, measure.Mark{X: secs(e.At, zero), Label: e.Label})
	}
	capLines := []measure.Line{{Y: float64(r.sc.Cap), Label: fmt.Sprintf("cap %d/s (S1)", r.sc.Cap)}}
	thr := measure.Chart{
		Title:  fmt.Sprintf("%s run %d: messages the provider accepted per second", r.sc.Label, r.index),
		XLabel: "seconds since approval", YLabel: "messages per second",
		Series: []measure.Series{{Name: "SMS (provider accepted_at)", X: xs, Y: asF(cols[0])}, {Name: "email (provider accepted_at)", X: xs, Y: asF(cols[2])}},
		HLines: capLines, VMarks: marks,
	}
	if err := os.WriteFile(r.dir+"/throughput.svg", []byte(thr.SVG()), 0o600); err != nil {
		return fmt.Errorf("write throughput.svg: %w", err)
	}
	att := measure.Chart{
		Title:  fmt.Sprintf("%s run %d: send requests started per second (message_attempts, includes 429/5xx/replays)", r.sc.Label, r.index),
		XLabel: "seconds since approval", YLabel: "requests per second",
		Series: []measure.Series{{Name: "SMS (started_at)", X: xs, Y: asF(cols[1])}, {Name: "email (started_at)", X: xs, Y: asF(cols[3])}},
		HLines: capLines, VMarks: marks,
	}
	if err := os.WriteFile(r.dir+"/attempts.svg", []byte(att.SVG()), 0o600); err != nil {
		return fmt.Errorf("write attempts.svg: %w", err)
	}
	var mx, qs, qe, rs, re []float64
	for _, s := range samples {
		at := time.Unix(0, int64(s.VM*1e9)).UTC()
		mx = append(mx, secs(at, zero))
		qs = append(qs, float64(s.River["send_sms/available"]))
		qe = append(qe, float64(s.River["send_email/available"]))
		rs = append(rs, float64(s.River["send_sms/running"]))
		re = append(re, float64(s.River["send_email/running"]))
	}
	q := measure.Chart{
		Title:  fmt.Sprintf("%s run %d: send jobs waiting in the queue (River, state available)", r.sc.Label, r.index),
		XLabel: "seconds since approval", YLabel: "jobs",
		Series: []measure.Series{{Name: "SMS available", X: mx, Y: qs}, {Name: "email available", X: mx, Y: qe}, {Name: "SMS running", X: mx, Y: rs}, {Name: "email running", X: mx, Y: re}},
		VMarks: marks,
	}
	if err := os.WriteFile(r.dir+"/queue.svg", []byte(q.SVG()), 0o600); err != nil {
		return fmt.Errorf("write queue.svg: %w", err)
	}
	return nil
}

// aggregateRow is one run's headline numbers, for the cross-run tables.
type aggregateRow struct {
	Scenario string             `json:"scenario"`
	Run      int                `json:"run"`
	Pass     bool               `json:"pass"`
	Numbers  map[string]float64 `json:"numbers"`
}

func headline(res *runResult) map[string]float64 {
	n := map[string]float64{}
	for ch, cr := range res.Channels {
		n[ch+".audience"] = float64(cr.Audience)
		n[ch+".provider_max_in_any_second_channel"] = float64(cr.ProvChan.MaxInAnySecond)
		n[ch+".provider_max_in_any_second_campaign"] = float64(cr.ProvCamp.MaxInAnySecond)
		n[ch+".window_provider_max"] = float64(cr.WinChan.Max)
		n[ch+".window_provider_over"] = float64(cr.WinChan.Over)
		n[ch+".window_provider_windows"] = float64(cr.WinChan.Windows)
		n[ch+".window_attempts_max"] = float64(cr.WinAtt.Max)
		n[ch+".window_attempts_over"] = float64(cr.WinAtt.Over)
		n[ch+".window_attempts_windows"] = float64(cr.WinAtt.Windows)
		n[ch+".duplicates"] = float64(cr.ProvCamp.DuplicateRecipients)
		n[ch+".max_per_recipient"] = float64(cr.ProvCamp.MaxPerRecipient)
		n[ch+".accepted_at_provider"] = float64(cr.ProvCamp.Accepted)
		n[ch+".throughput_mean"] = cr.Through.Mean
		n[ch+".throughput_p5"] = cr.Through.P5
		n[ch+".throughput_median"] = cr.Through.Median
		n[ch+".drain_approve_to_last_accepted_s"] = cr.Drain.LastAcceptedS
		n[ch+".drain_approve_to_completed_s"] = cr.Drain.CompletedS
		n[ch+".sender_bound"] = float64(cr.SenderBound)
		n[ch+".sender_windows_over_bound"] = float64(cr.WinBound.Over)
		n[ch+".guard_pacer_late_slots"] = cr.Guard.LateSlots
		n[ch+".guard_post_commit_late"] = cr.Guard.PostCommitLate
		n[ch+".longest_silence_between_starts_ms"] = cr.Guard.MaxStartGapMS
		n[ch+".attempt_rows"] = float64(cr.Attempts.Total)
		n[ch+".call_ms_p95"] = cr.Attempts.CallMSP95
		n[ch+".queue_available_max"] = float64(cr.QueueMax["available"])
		n[ch+".paused_seconds"] = cr.Paused
		n[ch+".rate_limited_attempts"] = float64(cr.RateLimitedAttempts)
		n[ch+".pauses"] = float64(cr.PauseEvents)
		n[ch+".paused_seconds_rebuilt"] = cr.PausedSecondsRebuilt
		n[ch+".throughput_while_not_paused"] = cr.ThroughputWhileRunning
		for st, c := range cr.States {
			n[ch+".state."+st] = float64(c)
		}
	}
	if c := res.Consent; c != nil {
		n["consent.customers"] = float64(c.Customers)
		for ch, lag := range c.MaxLagMS {
			n["consent."+ch+".max_lag_ms"] = lag
			n["consent."+ch+".skipped_clean"] = float64(c.PerChannel[ch].Counts[measure.SkippedClean])
			n["consent."+ch+".beyond_700ms"] = float64(c.BeyondSingleWait[ch])
			n["consent."+ch+".violations"] = float64(c.PerChannel[ch].Counts[measure.Violation])
		}
	}
	n["rtt.p99_ms"] = res.RTT.P99MS
	n["rtt.max_ms"] = res.RTT.MaxMS
	n["postgres_log.checkpoints_too_frequent"] = float64(res.PostgresLog.CheckpointsTooFrequent)
	n["postgres_log.checkpoint_starting_wal"] = float64(res.PostgresLog.CheckpointsWAL)
	n["postgres_log.checkpoint_starting_time"] = float64(res.PostgresLog.CheckpointsTime)
	n["host.load1_max"] = res.Host.Load1Max
	n["host.other_projects_cpu_mean"] = res.Host.OtherProjectsCPUMean
	n["postgres.cpu_mean"] = res.Postgres["cpu_percent_mean"]
	n["postgres.connections_max"] = res.Postgres["connections_max"]
	n["api.cpu_max"] = res.Host.DockerCPUMax["api"]
	n["worker.cpu_mean"] = res.Host.DockerCPUMean["worker"]
	return n
}

// aggregate writes min/median/max across the runs of a scenario.
func writeAggregate(path string, rows []aggregateRow) error {
	byScenario := map[string][]aggregateRow{}
	for _, r := range rows {
		byScenario[r.Scenario] = append(byScenario[r.Scenario], r)
	}
	out := map[string]any{}
	for name, rs := range byScenario {
		keys := map[string]bool{}
		pass := 0
		for _, r := range rs {
			if r.Pass {
				pass++
			}
			for k := range r.Numbers {
				keys[k] = true
			}
		}
		stats := map[string]measure.Summary{}
		for k := range keys {
			var vals []float64
			for _, r := range rs {
				if v, ok := r.Numbers[k]; ok {
					vals = append(vals, v)
				}
			}
			stats[k] = measure.Summarize(vals)
		}
		ordered := make([]string, 0, len(stats))
		for k := range stats {
			ordered = append(ordered, k)
		}
		sort.Strings(ordered)
		out[name] = map[string]any{"runs": len(rs), "runs_passing": pass, "min_median_max": stats}
	}
	return writeJSON(path, out)
}

// aggregateDir rebuilds the cross-run aggregate of every scenario directory under
// dir from the runs' own summaries, so that runs added later (or by another
// invocation) are counted.
func aggregateDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read %s: %w", dir, err)
	}
	var rows []aggregateRow
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		runs, _ := filepath.Glob(filepath.Join(dir, e.Name(), "run*", "summary.json"))
		for _, path := range runs {
			b, err := os.ReadFile(path) //nolint:gosec // the harness's own output
			if err != nil {
				return fmt.Errorf("read %s: %w", path, err)
			}
			var res runResult
			if err := json.Unmarshal(b, &res); err != nil {
				return fmt.Errorf("decode %s: %w", path, err)
			}
			rows = append(rows, aggregateRow{Scenario: res.Scenario, Run: res.Run, Pass: res.Pass, Numbers: headline(&res)})
		}
	}
	return writeAggregate(filepath.Join(dir, "aggregate.json"), rows)
}
