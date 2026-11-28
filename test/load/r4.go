//go:build load

package main

import (
	"context"
	"flag"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/arda-canli/campaign-composer/internal/campaign/pacer"
	"github.com/arda-canli/campaign-composer/test/load/measure"
)

// R4 (T12b): the whole send path above the spec's 100/s. One run is one
// configuration (a cap, a number of worker replicas, a durability setting) on a
// fresh stack, and what it measured is written as an evidence file beside the
// ordinary run summary.
type r4Flags struct {
	name         string
	horizon      time.Duration
	workers      int
	conns        int
	sync         string
	jobTime      time.Duration
	providerPool int
	cities       string
	label        string
	deadline     time.Duration
	workerImage  string
	apiImage     string
}

func (f *r4Flags) register(fs *flag.FlagSet) {
	fs.StringVar(&f.name, "r4-name", "", "r4: output directory under -out/r4 (default derived from the configuration)")
	fs.DurationVar(&f.horizon, "r4-horizon", 500*time.Millisecond, "r4: PACER_HORIZON")
	fs.IntVar(&f.workers, "r4-workers", 0, "r4: SMS_WORKERS and EMAIL_WORKERS per replica (0 = derived from the cap by measure.Size)")
	fs.IntVar(&f.conns, "r4-db-conns", 0, "r4: the worker's DB_MAX_CONNS per replica (0 = derived)")
	fs.StringVar(&f.sync, "r4-sync", "on", "r4: Postgres synchronous_commit; \"off\" is the non-durable variant")
	fs.DurationVar(&f.jobTime, "r4-job-time", 50*time.Millisecond, "r4: the job time the sizing formula assumes (the send itself, with no mock latency)")
	fs.IntVar(&f.providerPool, "r4-provider-pool", 10, "r4: the messaging services' DB_MAX_CONNS")
	fs.StringVar(&f.cities, "r4-cities", "big", "r4: the audience: \"big\" (the seven biggest cities, about 59,000 by SMS and 51,700 by email), \"small\" (Muğla, about 1,200), or a comma-separated list of cities")
	fs.DurationVar(&f.deadline, "r4-deadline", 8*time.Minute, "r4: how long past the expected drain a campaign may take before the run gives up (a step that collapses never finishes)")
	fs.StringVar(&f.workerImage, "r4-worker-image", "", "r4: another build of the worker (a prototype under test); empty is the product's image")
	fs.StringVar(&f.apiImage, "r4-api-image", "", "r4: another build of the api (it applies the delivery callbacks); empty is the product's image")
	fs.StringVar(&f.label, "r4-label", "", "r4: free text recorded in the run's label (for example the prototype under test)")
}

// r4Config is what the run was configured with, and the formula that gave it.
type r4Config struct {
	Cap              int     `json:"cap_per_channel_per_s"`
	TargetPerS       float64 `json:"pacer_target_per_s"`
	Replicas         int     `json:"worker_replicas"`
	WorkersPerQueue  int     `json:"workers_per_queue_per_replica"`
	WorkersTotal     int     `json:"workers_per_queue_total"`
	Horizon          string  `json:"pacer_horizon"`
	JobTimeAssumed   string  `json:"job_time_assumed_in_the_formula"`
	WorkerDBMaxConns int     `json:"worker_db_max_conns_per_replica"`
	WorkerDBMinConns int     `json:"worker_db_min_conns_per_replica"`
	PGMaxConns       int     `json:"postgres_max_connections"`
	ProviderPool     int     `json:"messaging_service_db_max_conns"`
	SyncCommit       string  `json:"postgres_synchronous_commit"`
	Formula          string  `json:"formula"`
}

type r4Channel struct {
	Target        float64 `json:"pacer_target_per_s"`
	SustainedPerS float64 `json:"accepted_per_s_10th_to_90th_percentile"`
	MeanPerS      float64 `json:"accepted_per_s_over_the_drain"`
	ShareOfTarget float64 `json:"sustained_share_of_target"`
	ProviderMax   int64   `json:"provider_busiest_1s_window"`
	SenderMax     int     `json:"sender_busiest_1s_window"`
	SenderBound   int     `json:"sender_bound"`
	Cap           int     `json:"cap"`
	WithinCap     bool    `json:"provider_within_cap"`
	WithinBound   bool    `json:"sender_within_bound"`
	CallP50MS     float64 `json:"provider_call_ms_p50"`
	CallP99MS     float64 `json:"provider_call_ms_p99"`
	// The send workers: how many of the configured ones were ever busy.
	WorkersConfigured int     `json:"workers_configured_total"`
	RunningMax        int     `json:"river_running_max"`
	RunningMeanInSend float64 `json:"river_running_mean_while_sending"`
	AvailableMax      int     `json:"river_available_max"`
	// The pacer's own counters (summed over the replicas).
	SlotsGranted      float64 `json:"pacer_slots_total"`
	LateSlotsGivenUp  float64 `json:"pacer_late_slots_total"`
	LateShare         float64 `json:"late_slots_share_of_slots"`
	PostCommitLate    float64 `json:"sender_post_commit_late_total"`
	SnoozesHorizon    float64 `json:"pacer_snoozes_horizon_total"`
	SnoozesPerMessage float64 `json:"pacer_snoozes_per_message"`
	WaitP50S          float64 `json:"pacer_wait_seconds_p50_upper_bound"`
	WaitP99S          float64 `json:"pacer_wait_seconds_p99_upper_bound"`
	LateP50S          float64 `json:"pacer_late_seconds_p50_upper_bound"`
	LateP99S          float64 `json:"pacer_late_seconds_p99_upper_bound"`
	SenderRetries     float64 `json:"attempt_rows_not_accepted"`
}

type r4Postgres struct {
	CPUMean        float64     `json:"cpu_percent_mean_while_sending"`
	CPUMax         float64     `json:"cpu_percent_max"`
	MemMaxMiB      float64     `json:"mem_mib_max"`
	ActiveMean     float64     `json:"active_backends_mean"`
	ActiveMax      float64     `json:"active_backends_max"`
	ConnsMax       float64     `json:"connections_max"`
	IdleInTxMax    float64     `json:"idle_in_transaction_max"`
	PacerMean      float64     `json:"backends_on_channel_throttle_mean"`
	PacerMax       float64     `json:"backends_on_channel_throttle_max"`
	PacerLockMean  float64     `json:"backends_on_channel_throttle_waiting_for_a_lock_mean"`
	PacerLockMax   float64     `json:"backends_on_channel_throttle_waiting_for_a_lock_max"`
	UngrantedMax   float64     `json:"ungranted_locks_max"`
	CommitsPerS    float64     `json:"commits_per_s_both_databases"`
	CommitsPerMsg  float64     `json:"commits_per_message_both_databases"`
	WALMBPerS      float64     `json:"wal_mb_per_s"`
	WALFsyncsPerS  float64     `json:"wal_fsyncs_per_s"`
	WALFsyncMeanMS float64     `json:"wal_fsync_mean_ms"`
	Waits          []waitShare `json:"wait_profile_mean_active_backends"`
}

type r4Evidence struct {
	Config   r4Config                      `json:"config"`
	WindowS  float64                       `json:"sending_window_s"`
	Channels map[string]*r4Channel         `json:"channels"`
	Postgres r4Postgres                    `json:"postgres"`
	CPU      map[string]float64            `json:"container_cpu_percent_mean_while_sending"`
	CPUMax   map[string]float64            `json:"container_cpu_percent_max"`
	VMCPU    float64                       `json:"our_containers_cpu_percent_sum_mean"`
	OtherCPU float64                       `json:"other_projects_cpu_percent_mean"`
	MemMax   map[string]float64            `json:"container_mem_mib_max"`
	PGSS     []pgssRow                     `json:"pg_stat_statements_top"`
	Isolated map[string]pgssRow            `json:"pg_stat_statements_isolated"`
	API      map[string]float64            `json:"api_callback_counters,omitempty"`
	Notes    []string                      `json:"notes,omitempty"`
	Metrics  map[string]map[string]float64 `json:"-"`
}

func (c *cli) runR4(ctx context.Context) error {
	f := c.r4
	if f.sync != "on" && f.sync != "off" {
		return fmt.Errorf("-r4-sync must be on or off, got %q", f.sync)
	}
	replicas := max(c.replicas, 1)
	c.replicas = replicas
	sz := measure.Size(c.cap, f.horizon, f.jobTime, replicas, f.providerPool)
	if f.workers > 0 {
		sz = measure.SizePools(f.workers, replicas, f.providerPool)
	}
	if f.conns > 0 {
		sz.DBMaxConns, sz.DBMinConns = f.conns, min(64, f.conns)
	}
	cities := bigCities
	switch f.cities {
	case "big":
	case "small":
		cities = smallCities
	default:
		cities = strings.Split(f.cities, ",")
	}
	name := f.name
	if name == "" {
		name = fmt.Sprintf("cap%d-x%d-sync%s", c.cap, replicas, f.sync)
	}
	env := []string{
		"MOCK_FAULTS=off", "MOCK_RATE_LIMIT=100000", "MOCK_FAULT_SEED=1",
		"SMS_RATE_PER_SEC=" + itoa(c.cap), "EMAIL_RATE_PER_SEC=" + itoa(c.cap),
		"SMS_WORKERS=" + itoa(sz.WorkersPerQueue), "EMAIL_WORKERS=" + itoa(sz.WorkersPerQueue),
		"PACER_HORIZON=" + f.horizon.String(),
		"WORKER_DB_MAX_CONNS=" + itoa(sz.DBMaxConns), "WORKER_DB_MIN_CONNS=" + itoa(sz.DBMinConns),
		"PG_MAX_CONNECTIONS=" + itoa(sz.PGMaxConns), "PG_SYNC_COMMIT=" + f.sync,
		"PROVIDER_DB_MAX_CONNS=" + itoa(f.providerPool),
	}
	if f.workerImage != "" {
		env = append(env, "WORKER_IMAGE="+f.workerImage)
	}
	if f.apiImage != "" {
		env = append(env, "API_IMAGE="+f.apiImage)
	}
	cfg := r4Config{
		Cap: c.cap, TargetPerS: 1 / pacer.SlotInterval(c.cap, pacer.DefaultHeadroom).Seconds(), Replicas: replicas,
		WorkersPerQueue: sz.WorkersPerQueue, WorkersTotal: sz.WorkersPerQueue * replicas, Horizon: f.horizon.String(), JobTimeAssumed: f.jobTime.String(),
		WorkerDBMaxConns: sz.DBMaxConns, WorkerDBMinConns: sz.DBMinConns, PGMaxConns: sz.PGMaxConns, ProviderPool: f.providerPool, SyncCommit: f.sync,
		Formula: "workers per queue (total) = ceil(cap x (horizon + job time) x 1.3); pool per replica = min(300, ceil(2.5 x workers per queue per replica)); " +
			"max_connections = ceil((replicas x pool + 40 api + 2 x messaging pool + 10 crm + 40 harness) / 50) x 50, at least 300",
	}
	c.out = filepath.Join(c.out, "r4")
	h, err := c.fresh(ctx, name, env)
	if err != nil {
		return err
	}
	sc := &scenario{
		Name: name, Label: strings.TrimSpace(fmt.Sprintf("R4 cap %d/s x%d replica(s), synchronous_commit=%s %s", c.cap, replicas, f.sync, f.label)),
		Cities: cities, Cap: c.cap, G: consentG, Env: env, Clean: true, Exact: true,
		FastHost: true, MonitorEvery: time.Second, NoProbe: true,
		Deadline: func(d time.Duration) time.Duration { return d + f.deadline },
	}
	runs := cmpOr(c.runs, 1)
	var failed []string
	for i := c.first; i < c.first+runs; i++ {
		res, ev, err := h.r4Run(ctx, sc, i, cfg)
		if err != nil {
			return err
		}
		if !res.Pass {
			for _, k := range failedChecks(res) {
				failed = append(failed, fmt.Sprintf("run %d: %s: %s", i, k.ID, k.Detail))
			}
		}
		h.log.Printf("%s run %d: %s", name, i, r4Line(ev))
		if !res.Pass && !c.cont {
			break
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("ASSERTIONS FAILED:\n  %s", strings.Join(failed, "\n  "))
	}
	return nil
}

func r4Line(ev *r4Evidence) string {
	var parts []string
	for _, ch := range channels {
		c := ev.Channels[ch]
		parts = append(parts, fmt.Sprintf("%s %.0f/s of target %.0f (%.0f%%), provider max %d (cap %d), sender max %d (bound %d)",
			ch, c.SustainedPerS, c.Target, c.ShareOfTarget*100, c.ProviderMax, c.Cap, c.SenderMax, c.SenderBound))
	}
	return strings.Join(parts, "; ")
}

// r4Run is oneRun that keeps the series the evidence is made of.
func (h *harness) r4Run(ctx context.Context, sc *scenario, index int, cfg r4Config) (*runResult, *r4Evidence, error) {
	if err := h.pgssReset(ctx); err != nil {
		return nil, nil, err
	}
	pg, err := startPGSampler(ctx, h.stack, time.Second)
	if err != nil {
		return nil, nil, err
	}
	r, err := h.runCampaign(ctx, sc, index)
	pgSamples, pgErr := pg.finish()
	if pgErr != nil {
		h.log.Printf("pg sampler: %v", pgErr)
	}
	if err != nil {
		if r != nil {
			_, _ = r.mon.finish()
			hosts := r.host.finish()
			// A step that never finishes is a finding, not a missing file: keep what
			// the stack shows, then report the failure.
			if perr := h.r4Partial(ctx, r, pgSamples, hosts, err); perr != nil {
				h.log.Printf("partial evidence: %v", perr)
			}
		}
		return nil, nil, err
	}
	samples, merr := r.mon.finish()
	if merr != nil {
		h.log.Printf("monitor: %v", merr)
	}
	hosts := r.host.finish()
	res, cs, d, err := h.analyze(ctx, r, samples, hosts, analysisOptions{})
	if err != nil {
		return nil, nil, err
	}
	res.Metrics, res.MetricsReset = metricDeltas(r.before, r.after)
	if err := h.writeRun(r, res, d, samples, hosts); err != nil {
		return res, nil, err
	}
	for _, k := range cs.list {
		status := "ok  "
		if !k.Pass {
			status = "FAIL"
		}
		h.log.Printf("  %s %-34s %s", status, k.ID, k.Detail)
	}
	ev, err := h.r4Evidence(ctx, r, res, d, samples, hosts, pgSamples, cfg)
	if err != nil {
		return res, nil, err
	}
	if err := writeJSON(r.dir+"/r4.json", ev); err != nil {
		return res, ev, err
	}
	return res, ev, nil
}

var bucketKey = regexp.MustCompile(`^(\w+)_bucket\{(.*)\}$`)

// histogram collects the buckets of one histogram of one channel from the
// metric deltas (the buckets are in the raw before/after maps, not in the
// trimmed ones the summary keeps).
func histogram(delta metrics, name, channel string) []measure.Bucket {
	var out []measure.Bucket
	for k, v := range delta {
		m := bucketKey.FindStringSubmatch(k)
		if m == nil || m[1] != name || !strings.Contains(m[2], `channel="`+channel+`"`) {
			continue
		}
		i := strings.Index(m[2], `le="`)
		if i < 0 {
			continue
		}
		le := strings.TrimSuffix(m[2][i+4:], `"`)
		le = strings.SplitN(le, `"`, 2)[0]
		bound := math.Inf(1)
		if le != "+Inf" {
			var err error
			if bound, err = strconv.ParseFloat(le, 64); err != nil {
				continue
			}
		}
		out = append(out, measure.Bucket{Le: bound, Count: v})
	}
	return out
}

func (h *harness) r4Evidence(ctx context.Context, r *campaignRun, res *runResult, d *campaignData, samples []sample, hosts []hostSample, pgs []pgSample, cfg r4Config) (*r4Evidence, error) {
	ev := &r4Evidence{Config: cfg, Channels: map[string]*r4Channel{}, CPU: map[string]float64{}, CPUMax: map[string]float64{}, MemMax: map[string]float64{}}

	// The sending window: from the first message the provider took to the last
	// one, on either channel.
	var firstS, lastS = math.Inf(1), 0.0
	for _, ch := range channels {
		cr := res.Channels[ch]
		firstS = math.Min(firstS, cr.Drain.FirstAcceptedS)
		lastS = math.Max(lastS, cr.Drain.LastAcceptedS)
	}
	from, to := d.ApprovedAt.Add(time.Duration(firstS*float64(time.Second))), d.ApprovedAt.Add(time.Duration(lastS*float64(time.Second)))
	ev.WindowS = to.Sub(from).Seconds()

	wdelta, _ := diffMetrics(r.before["worker"], r.after["worker"])
	for _, ch := range channels {
		cr := res.Channels[ch]
		c := &r4Channel{
			Cap: res.Cap, Target: cfg.TargetPerS, SustainedPerS: cr.Through.Sustained, MeanPerS: cr.Drain.MeanOverDrainPerS,
			ProviderMax: cr.ProvChan.MaxInAnySecond, SenderMax: cr.WinBound.Max, SenderBound: cr.SenderBound,
			CallP50MS: cr.Attempts.CallMSP50, CallP99MS: cr.Attempts.CallMSP99, WorkersConfigured: cfg.WorkersTotal,
			AvailableMax: cr.QueueMax["available"],
		}
		if c.Target > 0 {
			c.ShareOfTarget = c.SustainedPerS / c.Target
		}
		c.WithinCap = c.ProviderMax <= int64(c.Cap) && cr.WinAtt.Over == 0
		c.WithinBound = cr.WinBound.Over == 0
		var runSum float64
		var runN int
		for _, s := range samples {
			at := time.Unix(0, int64(s.VM*1e9)).UTC()
			run := s.River["send_"+ch+"/running"]
			c.RunningMax = max(c.RunningMax, run)
			if !at.Before(from) && !at.After(to) {
				runSum += float64(run)
				runN++
			}
		}
		if runN > 0 {
			c.RunningMeanInSend = runSum / float64(runN)
		}
		c.SlotsGranted = wdelta[`pacer_slots_total{channel="`+ch+`"}`]
		c.LateSlotsGivenUp = wdelta[`pacer_late_slots_total{channel="`+ch+`"}`]
		if c.SlotsGranted > 0 {
			c.LateShare = c.LateSlotsGivenUp / c.SlotsGranted
		}
		c.PostCommitLate = wdelta[`sender_post_commit_late_total{channel="`+ch+`"}`]
		c.SnoozesHorizon = wdelta[`pacer_snoozes_total{channel="`+ch+`",reason="horizon"}`]
		c.SnoozesPerMessage = c.SnoozesHorizon / float64(max(cr.Audience, 1))
		w, l := histogram(wdelta, "pacer_wait_seconds", ch), histogram(wdelta, "pacer_late_seconds", ch)
		c.WaitP50S, c.WaitP99S = finite(measure.BucketQuantile(w, 0.5)), finite(measure.BucketQuantile(w, 0.99))
		c.LateP50S, c.LateP99S = finite(measure.BucketQuantile(l, 0.5)), finite(measure.BucketQuantile(l, 0.99))
		for outcome, n := range cr.Attempts.ByOutcome {
			if outcome != "accepted" {
				c.SenderRetries += float64(n)
			}
		}
		ev.Channels[ch] = c
	}

	// The machine in the window (host stream: the host's clock; the VM's is the
	// host's plus the measured offset).
	var inWin []hostSample
	for _, hs := range hosts {
		if t := hs.At.Add(h.offset); !t.Before(from) && !t.After(to) {
			inWin = append(inWin, hs)
		}
	}
	for _, hs := range inWin {
		sum := 0.0
		for name, cpu := range hs.CPU {
			ev.CPU[name] += cpu / float64(len(inWin))
			ev.CPUMax[name] = math.Max(ev.CPUMax[name], cpu)
			sum += cpu
		}
		for name, m := range hs.MemMiB {
			ev.MemMax[name] = math.Max(ev.MemMax[name], m)
		}
		ev.VMCPU += sum / float64(len(inWin))
		ev.OtherCPU += hs.OtherCPU / float64(len(inWin))
	}
	if len(inWin) < 3 {
		ev.Notes = append(ev.Notes, fmt.Sprintf("only %d docker stats readings fall inside the %.1f s sending window: the CPU numbers are rough", len(inWin), ev.WindowS))
	}

	p := &ev.Postgres
	p.CPUMean, p.CPUMax, p.MemMaxMiB = ev.CPU["postgres"], ev.CPUMax["postgres"], ev.MemMax["postgres"]
	pick := func(f func(pgSample) float64) []measure.Point { return pgPoints(pgs, f) }
	p.ActiveMean, _ = measure.MeanBetween(pick(func(s pgSample) float64 { return float64(s.Active) }), from, to)
	p.ActiveMax = measure.MaxBetween(pick(func(s pgSample) float64 { return float64(s.Active) }), from, to)
	p.ConnsMax = measure.MaxBetween(pick(func(s pgSample) float64 { return float64(s.Conns) }), from, to)
	p.IdleInTxMax = measure.MaxBetween(pick(func(s pgSample) float64 { return float64(s.IdleInTx) }), from, to)
	p.PacerMean, _ = measure.MeanBetween(pick(func(s pgSample) float64 { return float64(s.Pacer) }), from, to)
	p.PacerMax = measure.MaxBetween(pick(func(s pgSample) float64 { return float64(s.Pacer) }), from, to)
	p.PacerLockMean, _ = measure.MeanBetween(pick(func(s pgSample) float64 { return float64(s.PacerLock) }), from, to)
	p.PacerLockMax = measure.MaxBetween(pick(func(s pgSample) float64 { return float64(s.PacerLock) }), from, to)
	p.UngrantedMax = measure.MaxBetween(pick(func(s pgSample) float64 { return float64(s.Ungranted) }), from, to)
	commits := pick(func(s pgSample) float64 { return s.Commits["campaign"] + s.Commits["messaging"] })
	dt := to.Sub(from).Seconds()
	if dt > 0 {
		p.CommitsPerS = measure.DeltaBetween(commits, from, to) / dt
		p.WALMBPerS = measure.DeltaBetween(pick(func(s pgSample) float64 { return s.WALBytes }), from, to) / dt / (1 << 20)
		fs := measure.DeltaBetween(pick(func(s pgSample) float64 { return s.WALFsyncs }), from, to)
		p.WALFsyncsPerS = fs / dt
		if fs > 0 {
			p.WALFsyncMeanMS = measure.DeltaBetween(pick(func(s pgSample) float64 { return s.WALFsyncMS }), from, to) / fs
		}
	}
	sent := 0.0
	for _, ch := range channels {
		sent += float64(res.Channels[ch].ProvCamp.Accepted)
	}
	if sent > 0 && dt > 0 {
		p.CommitsPerMsg = measure.DeltaBetween(commits, from, to) / sent
	}
	p.Waits = pgWaitProfile(pgs, from, to, 0.05)

	var err error
	if ev.PGSS, err = h.pgssTop(ctx, 25); err != nil {
		return nil, err
	}
	ev.Isolated = map[string]pgssRow{}
	for _, row := range ev.PGSS {
		if row.Kind == "other" || row.Kind == "river" {
			continue
		}
		key := row.Kind + "@" + row.Database
		if prev, ok := ev.Isolated[key]; !ok || row.TotalMS > prev.TotalMS {
			ev.Isolated[key] = row
		}
	}
	ev.API = map[string]float64{}
	for k, v := range res.Metrics["api"] {
		if strings.HasPrefix(k, "callbacks_total") || strings.HasPrefix(k, "callback_") {
			ev.API[k] = v
		}
	}
	return ev, nil
}

// r4Partial writes what a step that did not finish left behind: where the
// messages stand, what Postgres was waiting for, the slowest statements and the
// pacer's counters. The run has no summary (its assertions need a finished
// campaign), and this file is its evidence.
func (h *harness) r4Partial(ctx context.Context, r *campaignRun, pgs []pgSample, hosts []hostSample, cause error) error {
	out := map[string]any{"campaign_id": r.id, "why_there_is_no_summary": cause.Error(), "scenario": r.sc.Label, "audience": r.audience}
	states := map[string]map[string]int{}
	rows, err := h.stack.query(ctx, "campaign", fmt.Sprintf(`SELECT channel||'|'||state||'|'||count(*) FROM messages WHERE campaign_id = '%s' GROUP BY channel, state`, r.id))
	if err != nil {
		return err
	}
	for _, row := range rows {
		f := strings.Split(row, "|")
		if len(f) == 3 {
			n, _ := strconv.Atoi(f[2])
			if states[f[0]] == nil {
				states[f[0]] = map[string]int{}
			}
			states[f[0]][f[1]] = n
		}
	}
	out["message_states"] = states
	outcomes, err := h.stack.query(ctx, "campaign", fmt.Sprintf(`SELECT outcome||'|'||coalesce(error_code,'')||'|'||count(*) FROM message_attempts WHERE campaign_id = '%s' GROUP BY outcome, error_code`, r.id))
	if err == nil {
		out["attempt_outcomes"] = outcomes
	}
	after := h.scrape(ctx)
	delta, _ := diffMetrics(r.before["worker"], after["worker"])
	keep := map[string]float64{}
	for k, v := range delta {
		if !strings.Contains(k, "_bucket{") && v != 0 && (strings.HasPrefix(k, "pacer_") || strings.HasPrefix(k, "sender_")) {
			keep[k] = v
		}
	}
	out["worker_metric_deltas"] = keep
	if len(pgs) > 1 {
		from, to := pgs[0].at(), pgs[len(pgs)-1].at()
		out["pg_wait_profile_mean_active_backends"] = pgWaitProfile(pgs, from, to, 0.05)
		out["pg_window_s"] = to.Sub(from).Seconds()
		pick := func(f func(pgSample) float64) []measure.Point { return pgPoints(pgs, f) }
		dt := to.Sub(from).Seconds()
		fs := measure.DeltaBetween(pick(func(s pgSample) float64 { return s.WALFsyncs }), from, to)
		out["wal_fsyncs_per_s"] = fs / dt
		if fs > 0 {
			out["wal_fsync_mean_ms"] = measure.DeltaBetween(pick(func(s pgSample) float64 { return s.WALFsyncMS }), from, to) / fs
		}
		out["wal_mb_per_s"] = measure.DeltaBetween(pick(func(s pgSample) float64 { return s.WALBytes }), from, to) / dt / (1 << 20)
		out["commits_per_s_both_databases"] = measure.DeltaBetween(pick(func(s pgSample) float64 { return s.Commits["campaign"] + s.Commits["messaging"] }), from, to) / dt
	}
	if top, err := h.pgssTop(ctx, 15); err == nil {
		out["pg_stat_statements_top"] = top
	}
	cpu := map[string]float64{}
	for _, hs := range hosts {
		for name, v := range hs.CPU {
			cpu[name] += v / float64(max(len(hosts), 1))
		}
	}
	out["container_cpu_percent_mean_over_the_run"] = cpu
	return writeJSON(r.dir+"/partial.json", out)
}

// finite maps what JSON cannot carry: +Inf (the quantile fell past the last
// bucket, 2.5 s for the pacer's histograms) becomes 1e9, and NaN (no samples) -1.
func finite(v float64) float64 {
	switch {
	case math.IsNaN(v):
		return -1
	case math.IsInf(v, 1):
		return 1e9
	}
	return v
}
