//go:build load

package main

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/arda-canli/campaign-composer/internal/campaign/pacer"
	"github.com/arda-canli/campaign-composer/test/load/measure"
)

// check is one assertion of a run: what it claims, whether it held, and the
// numbers it was judged on.
type check struct {
	ID     string `json:"id"`
	Claim  string `json:"claim"`
	Pass   bool   `json:"pass"`
	Detail string `json:"detail"`
}

type checks struct{ list []check }

func (c *checks) add(id, claim string, pass bool, format string, args ...any) {
	c.list = append(c.list, check{ID: id, Claim: claim, Pass: pass, Detail: fmt.Sprintf(format, args...)})
}

func (c *checks) failed() []check {
	var out []check
	for _, k := range c.list {
		if !k.Pass {
			out = append(out, k)
		}
	}
	return out
}

type throughput struct {
	Seconds int     `json:"steady_seconds"`
	Mean    float64 `json:"mean_per_s"`
	Median  float64 `json:"median_per_s"`
	P5      float64 `json:"p5_per_s"`
	Min     float64 `json:"min_per_s"`
	Max     float64 `json:"max_per_s"`
}

type drain struct {
	FirstAcceptedS     float64 `json:"approve_to_first_accepted_s"`
	LastAcceptedS      float64 `json:"approve_to_last_accepted_s"`
	CompletedS         float64 `json:"approve_to_completed_s"`
	LastToCompletedS   float64 `json:"last_accepted_to_completed_s"`
	MeanOverDrainPerS  float64 `json:"accepted_per_s_over_the_drain"`
	MaterializedAfterS float64 `json:"approve_to_materialized_s"`
}

type attemptsSummary struct {
	Total      int            `json:"attempt_rows"`
	ByOutcome  map[string]int `json:"by_outcome"`
	PerMessage map[int]int    `json:"messages_by_attempt_count"`
	CallMSP50  float64        `json:"provider_call_ms_p50"`
	CallMSP95  float64        `json:"provider_call_ms_p95"`
	CallMSP99  float64        `json:"provider_call_ms_p99"`
}

type channelResult struct {
	Channel  string               `json:"channel"`
	Audience int                  `json:"audience"`
	States   map[string]int       `json:"states"`
	Reasons  map[string]int       `json:"reasons_failed_skipped_undelivered"`
	ProvCamp provStats            `json:"provider_campaign"`
	ProvChan provStats            `json:"provider_channel_wide"`
	WinChan  measure.WindowReport `json:"window_provider_channel_recomputed"`
	WinCamp  measure.WindowReport `json:"window_provider_campaign_recomputed"`
	WinAtt   measure.WindowReport `json:"window_attempts_started_at"`
	// The sender-side bound derived from the pacer's arithmetic (D-022), and the
	// same series counted against it.
	SenderBound int                     `json:"sender_bound_per_window"`
	WinBound    measure.WindowReport    `json:"window_attempts_against_the_bound"`
	Guard       guardResult             `json:"send_time_guard"`
	Calendar    int                     `json:"calendar_second_peak_provider"`
	Through     throughput              `json:"throughput_provider"`
	Drain       drain                   `json:"drain"`
	Attempts    attemptsSummary         `json:"attempts"`
	Reconcile   measure.ReconcileReport `json:"reconcile_app_vs_provider"`
	Paused      float64                 `json:"paused_seconds_sampled"`
	// Pauses, rebuilt from the 429 attempts: each one paused the channel for
	// the provider's Retry-After (1 s from this mock; the worker's floor is 250 ms),
	// counted from the moment the answer came back. Overlapping pauses are merged.
	RateLimitedAttempts    int            `json:"rate_limited_attempts"`
	PauseEvents            int            `json:"pauses_after_merging_overlaps"`
	PausedSecondsRebuilt   float64        `json:"paused_seconds_rebuilt_from_429s"`
	ThroughputWhileRunning float64        `json:"accepted_per_s_while_not_paused"`
	QueueMax               map[string]int `json:"queue_max"`
}

// guardResult is what the send-time guard (D-022) did in a run, and what the
// run shows about whether it was needed.
type guardResult struct {
	LateSlots      float64 `json:"pacer_late_slots_total"`
	PostCommitLate float64 `json:"sender_post_commit_late_total"`
	// CountersReset is true when the worker restarted during the run, so the
	// counters hold only what happened after it.
	CountersReset bool `json:"counters_reset_by_a_restart"`
	// MaxStartGapMS is the longest silence between two request starts of the
	// channel (the first and last 3 s of the send left out), the sender-side
	// sign of a stall; StallMS is the silence that counts as one.
	MaxStartGapMS float64 `json:"longest_silence_between_request_starts_ms"`
	StallMS       float64 `json:"stall_threshold_ms"`
	Verdict       string  `json:"verdict"`
}

// pgLog is what the Postgres server log said during the run.
type pgLog struct {
	CheckpointsTooFrequent int `json:"checkpoints_occurring_too_frequently_lines"`
	CheckpointsWAL         int `json:"checkpoint_starting_wal_lines"`
	CheckpointsTime        int `json:"checkpoint_starting_time_lines"`
}

type consentOutcome struct {
	Customers  int                              `json:"customers_withdrawn"`
	Head       int                              `json:"from_the_head_of_the_queue"`
	Random     int                              `json:"random_still_queued"`
	GraceMS    int64                            `json:"grace_g_ms"`
	PerChannel map[string]measure.ConsentReport `json:"per_channel"`
	MaxLagMS   map[string]float64               `json:"max_lag_after_withdrawal_ms"`
	// BeyondSingleWait counts the messages stamped later than 700 ms after the
	// withdrawal (the first design's grace), which the assertion's grace allows.
	BeyondSingleWait map[string]int `json:"stamped_more_than_700ms_after_the_withdrawal"`
	WindowS          float64        `json:"withdrawal_took_s"`
	Approval         map[string]int `json:"provider_rows_without_consent_at_approval"`
	Untouched        string         `json:"other_consents_untouched"`
}

type killOutcome struct {
	Service         string                            `json:"service"`
	Progress        float64                           `json:"progress_at_kill"`
	SendingAtKill   int                               `json:"messages_sending_at_kill"`
	RiverRunning    map[string]int                    `json:"river_running_at_kill"`
	OutageS         float64                           `json:"outage_s_until_start_issued"`
	StartupS        float64                           `json:"start_command_s"`
	Recovery        map[string]measure.RecoveryReport `json:"recovery_per_channel"`
	RecoverySeconds map[string]float64                `json:"recovery_s_per_channel"`
	RescueLagS      float64                           `json:"rescue_lag_s_last_stranded_message"`
	Stranded        int                               `json:"stranded_messages_resolved"`
	RescuedJobs     int                               `json:"river_jobs_rescued"`
	ReconcileEvents int                               `json:"reconcile_events"`
	FailedUnavail   int                               `json:"failed_provider_unavailable_or_network"`
	// A provider outage (the SMS or email service killed): what the breaker did.
	NotSent             float64            `json:"sender_not_sent_total,omitempty"`
	ChannelPaused       float64            `json:"sender_channel_paused_total,omitempty"`
	PausedSamples       int                `json:"samples_with_the_channel_paused,omitempty"`
	RiverAttemptMax     int                `json:"river_send_job_attempt_max_on_the_channel,omitempty"`
	OtherRateInOutage   float64            `json:"other_channel_rate_during_the_outage_per_s,omitempty"`
	OtherBaseline       float64            `json:"other_channel_pre_kill_median_per_s,omitempty"`
	RecoveryFromReturnS map[string]float64 `json:"recovery_s_from_the_service_return,omitempty"`
}

type viewerOutcome struct {
	Viewers       int            `json:"viewers"`
	GotFinal      int            `json:"got_completed"`
	Breaks        int            `json:"stream_breaks"`
	Reconnected   int            `json:"reconnected"`
	SnapshotAfter int            `json:"first_snapshot_after_restart_ok"`
	Refusals      map[string]int `json:"connection_errors"`
	LatencyP50MS  float64        `json:"snapshot_latency_ms_p50"`
	LatencyP95MS  float64        `json:"snapshot_latency_ms_p95"`
	// After the api is killed: when each viewer noticed its stream had ended,
	// when it reconnected, and the server time of its first snapshot after that,
	// all in seconds after the kill (min, median, max over the viewers).
	NoticedAfterKillS     measure.Summary `json:"stream_end_noticed_after_kill_s"`
	ReconnectedAfterKillS measure.Summary `json:"reconnected_after_kill_s"`
	FirstSnapshotAfterS   measure.Summary `json:"first_snapshot_server_time_after_kill_s"`
	RestartedAfterKillS   float64         `json:"api_start_command_returned_after_kill_s"`
}

type runResult struct {
	Scenario     string                        `json:"scenario"`
	Label        string                        `json:"label"`
	Run          int                           `json:"run"`
	CampaignID   string                        `json:"campaign_id"`
	Rule         string                        `json:"rule_cities"`
	Cap          int                           `json:"cap_asserted_per_channel_per_second"`
	Env          []string                      `json:"env"`
	StartedAt    time.Time                     `json:"approved_at_vm"`
	Pass         bool                          `json:"pass"`
	Checks       []check                       `json:"checks"`
	Channels     map[string]*channelResult     `json:"channels"`
	Consent      *consentOutcome               `json:"consent,omitempty"`
	Kill         *killOutcome                  `json:"kill,omitempty"`
	Viewers      *viewerOutcome                `json:"viewers,omitempty"`
	Metrics      map[string]map[string]float64 `json:"metric_deltas,omitempty"`
	MetricsReset map[string][]string           `json:"metric_series_reset_by_restart,omitempty"`
	Host         hostSummary                   `json:"host"`
	Postgres     map[string]float64            `json:"postgres"`
	PostgresLog  pgLog                         `json:"postgres_server_log"`
	RTT          rttReport                     `json:"pacer_reread_round_trip"`
	Notes        []string                      `json:"notes,omitempty"`
}

type hostSummary struct {
	Load1Start           float64            `json:"load1_start"`
	Load1End             float64            `json:"load1_end"`
	Load1Max             float64            `json:"load1_max"`
	DockerCPUMean        map[string]float64 `json:"container_cpu_percent_mean"`
	DockerCPUMax         map[string]float64 `json:"container_cpu_percent_max"`
	OtherProjectsCPUMean float64            `json:"other_projects_cpu_percent_mean"`
	OtherProjectsCPUMax  float64            `json:"other_projects_cpu_percent_max"`
	Samples              int                `json:"docker_stats_samples"`
}

// analysisOptions lets the negative controls point the analysis at the wrong
// campaign on the provider's side.
type analysisOptions struct {
	providerCampaign string
}

// analyze judges one finished campaign. It reads everything it needs from the
// stack again, so it can be repeated after a control has tampered with the
// provider.
func (h *harness) analyze(ctx context.Context, r *campaignRun, samples []sample, hosts []hostSample, opt analysisOptions) (*runResult, *checks, *campaignData, error) {
	sc := r.sc
	provID := r.id
	if opt.providerCampaign != "" {
		provID = opt.providerCampaign
	}
	res := &runResult{
		Scenario: sc.Name, Label: sc.Label, Run: r.index, CampaignID: r.id, Rule: strings.Join(sc.Cities, ", "), Cap: sc.Cap,
		Env: sc.Env, Channels: map[string]*channelResult{},
	}
	cs := &checks{}

	// The span the channel-wide series covers: from just before the approval
	// to just after the last thing the run did.
	probe, err := h.stack.query(ctx, "campaign", fmt.Sprintf(`SELECT (extract(epoch from approved_at)*1000000)::bigint FROM campaigns WHERE id = '%s'`, r.id))
	if err != nil || len(probe) != 1 {
		return nil, nil, nil, problem(err, "read approved_at (%d rows)", len(probe))
	}
	approved, err := micros(probe[0])
	if err != nil {
		return nil, nil, nil, err
	}
	d, err := h.collect(ctx, r.id, provID, approved.Add(-2*time.Second), h.vm(time.Now()).Add(time.Minute))
	if err != nil {
		return nil, nil, nil, err
	}
	res.StartedAt = d.ApprovedAt

	// ---- the campaign finished ------------------------------------------------
	cs.add("F4.completed", "the campaign reached `completed` (not failed, not stuck)", d.Status == "completed", "status %q", d.Status)

	// The pacer's second look at the clock, measured under the run's own load:
	// the sender-side bound allows for exactly this round trip.
	res.RTT = r.rttReport
	rtt := pacer.DefaultRereadRTT
	if res.RTT.Samples > 0 {
		rtt = res.RTT.P99()
	}
	headroom := headroomOf(sc.Env)
	bound := pacer.MaxStartsPerWindow(sc.Cap, headroom, pacer.DefaultLateTolerance, rtt)
	boundAtMax := pacer.MaxStartsPerWindow(sc.Cap, headroom, pacer.DefaultLateTolerance, max(res.RTT.Max(), rtt))
	wdelta, wreset := diffMetrics(r.before["worker"], r.after["worker"])

	var totalAccepted int64
	for _, ch := range channels {
		cr := &channelResult{Channel: ch, Audience: r.audience[ch], States: map[string]int{}, Reasons: map[string]int{}, QueueMax: map[string]int{}}
		res.Channels[ch] = cr
		for _, m := range d.Msgs[ch] {
			cr.States[m.State]++
			if m.State == "failed" || m.State == "skipped" || m.State == "undelivered" {
				cr.Reasons[m.State+"/"+m.Code]++
			}
		}
		if cr.ProvCamp, err = h.providerStats(ctx, ch, provID); err != nil {
			return nil, nil, nil, err
		}
		if cr.ProvChan, err = h.providerStats(ctx, ch, ""); err != nil {
			return nil, nil, nil, err
		}
		totalAccepted += cr.ProvCamp.Accepted

		// ---- F4: every message ends in one final state ------------------------
		total, inFlight := 0, cr.States["queued"]+cr.States["sending"]+cr.States["accepted"]
		for _, n := range cr.States {
			total += n
		}
		terminal := cr.States["delivered"] + cr.States["undelivered"] + cr.States["failed"] + cr.States["skipped"]
		cs.add("F4.terminal."+ch, ch+": every message is in a final state and the states add up to the audience",
			inFlight == 0 && terminal == r.audience[ch] && total == r.audience[ch],
			"audience %d, states %v, in flight %d", r.audience[ch], cr.States, inFlight)

		// ---- S1 --------------------------------------------------------------
		span := 3 * time.Second
		_ = span
		cr.WinChan = measure.SlidingWindow(d.ChannelAccepted[ch], time.Second, sc.Cap)
		var campTimes []time.Time
		for _, p := range d.Prov[ch] {
			campTimes = append(campTimes, p.AcceptedAt)
		}
		cr.WinCamp = measure.SlidingWindow(campTimes, time.Second, sc.Cap)
		cr.WinAtt = measure.SlidingWindow(d.ChannelAttempts[ch], time.Second, sc.Cap)

		cs.add("S1.provider.channel."+ch, ch+": the provider's own busiest-second count for the whole channel (all campaigns, since the stack started) is within the cap",
			cr.ProvChan.MaxInAnySecond <= int64(sc.Cap) && cr.ProvChan.Accepted > 0,
			"max_in_any_second %d (cap %d, margin %d), over %d stored messages", cr.ProvChan.MaxInAnySecond, sc.Cap, int64(sc.Cap)-cr.ProvChan.MaxInAnySecond, cr.ProvChan.Accepted)
		cs.add("S1.provider.recomputed."+ch, ch+": recomputed by the harness from the provider's accepted_at, no sliding 1 s window of this run holds more than the cap",
			cr.WinChan.Over == 0 && cr.WinChan.Max > 0,
			"%d of %d sliding windows over %d; busiest %d (margin %d)", cr.WinChan.Over, cr.WinChan.Windows, sc.Cap, cr.WinChan.Max, sc.Cap-cr.WinChan.Max)
		cs.add("S1.provider.campaign."+ch, ch+": the provider's own statistic for this campaign is within the cap, and the harness's recomputation agrees with it (the detector is the same one)",
			int64(cr.WinCamp.Max) == cr.ProvCamp.MaxInAnySecond && cr.WinCamp.Max > 0 && cr.ProvCamp.MaxInAnySecond <= int64(sc.Cap),
			"provider %d (cap %d), recomputed %d, on %d rows", cr.ProvCamp.MaxInAnySecond, sc.Cap, cr.WinCamp.Max, len(campTimes))
		cs.add("S1.attempts."+ch, ch+": at the sending side too (message_attempts.started_at, which counts requests including 429s, 5xx and replays), no sliding second holds more than the cap",
			cr.WinAtt.Over == 0 && cr.WinAtt.Max > 0,
			"%d of %d sliding windows over %d; busiest %d (margin %d)", cr.WinAtt.Over, cr.WinAtt.Windows, sc.Cap, cr.WinAtt.Max, sc.Cap-cr.WinAtt.Max)

		cr.SenderBound = bound
		cr.WinBound = measure.SlidingWindow(d.ChannelAttempts[ch], time.Second, bound)
		cs.add("S1.sender-bound."+ch, ch+": the busiest sliding second of request starts is within the bound the pacer's arithmetic gives (pacer.MaxStartsPerWindow: ceil((1 s + tolerance + rtt) / step) + 1), with the rtt measured under this run's load",
			cr.WinBound.Over == 0 && cr.WinBound.Max > 0,
			"busiest %d, bound %d (margin %d); %d of %d windows over the bound; rate %d at %.0f%% headroom, tolerance %s, rtt p99 %.2f ms over %d probe samples (with the worst sample, %.2f ms, the bound would be %d)",
			cr.WinBound.Max, bound, bound-cr.WinBound.Max, cr.WinBound.Over, cr.WinBound.Windows, sc.Cap, headroom*100, pacer.DefaultLateTolerance, rtt.Seconds()*1000, res.RTT.Samples, res.RTT.MaxMS, boundAtMax)

		// The bound with the worst re-read round trip the probe saw: the bound is
		// a function of the round trip of the request that happened to be slowest,
		// so the p99 above is the specified check and this is the honest one.
		cs.add("S1.sender-bound-worst."+ch, ch+": the same, with the worst re-read round trip the probe measured in the run instead of its p99",
			cr.WinAtt.Max <= boundAtMax && cr.WinAtt.Max > 0,
			"busiest %d, bound at the worst sample (%.2f ms) %d (margin %d)", cr.WinAtt.Max, res.RTT.MaxMS, boundAtMax, boundAtMax-cr.WinAtt.Max)

		// ---- the guard's counters -------------------------------------------------
		const stall = 100 * time.Millisecond
		g := guardResult{
			LateSlots:      wdelta[`pacer_late_slots_total{channel="`+ch+`"}`],
			PostCommitLate: wdelta[`sender_post_commit_late_total{channel="`+ch+`"}`],
			StallMS:        float64(stall.Milliseconds()),
		}
		for _, k := range wreset {
			if strings.HasPrefix(k, "pacer_late_slots_total") || strings.HasPrefix(k, "sender_post_commit_late_total") {
				g.CountersReset = true
			}
		}
		starts := d.ChannelAttempts[ch]
		if len(starts) > 0 {
			lo, hi := slicesMinMax(starts)
			var inner []time.Time
			for _, t := range starts {
				if t.After(lo.Add(3*time.Second)) && t.Before(hi.Add(-3*time.Second)) {
					inner = append(inner, t)
				}
			}
			gap, _ := measure.MaxGap(inner)
			g.MaxStartGapMS = float64(gap) / float64(time.Millisecond)
		}
		verdict := measure.GuardVerdictOf(time.Duration(g.MaxStartGapMS*float64(time.Millisecond)), stall, g.LateSlots+g.PostCommitLate)
		g.Verdict = string(verdict)
		cr.Guard = g
		if sc.Clean {
			cs.add("G.guard."+ch, ch+": if the sender stalled (a silence of 100 ms or more between request starts), the guard's counters moved; if nothing stalled, the run says it did not exercise the guard",
				verdict != measure.GuardUnexplained,
				"verdict %s: pacer_late_slots_total %.0f, sender_post_commit_late_total %.0f, longest silence between starts %.0f ms (stall = %.0f ms)%s",
				verdict, g.LateSlots, g.PostCommitLate, g.MaxStartGapMS, g.StallMS, map[bool]string{true: " (worker restarted: counters partial)", false: ""}[g.CountersReset])
		}

		// ---- S2 --------------------------------------------------------------
		cs.add("S2.duplicates."+ch, ch+": the provider reports no recipient messaged twice (and has rows to report on)",
			cr.ProvCamp.DuplicateRecipients == 0 && cr.ProvCamp.MaxPerRecipient == 1 && cr.ProvCamp.Accepted > 0,
			"accepted %d, duplicate_recipients %d, max_per_recipient %d", cr.ProvCamp.Accepted, cr.ProvCamp.DuplicateRecipients, cr.ProvCamp.MaxPerRecipient)

		app := make([]measure.AppMessage, 0, len(d.Msgs[ch]))
		for _, m := range d.Msgs[ch] {
			app = append(app, measure.AppMessage{Key: m.Address, State: m.State, Code: m.Code})
		}
		rows := make([]measure.ProviderRow, 0, len(d.Prov[ch]))
		for _, p := range d.Prov[ch] {
			rows = append(rows, measure.ProviderRow{Key: p.Recipient})
		}
		cr.Reconcile = measure.Reconcile(app, rows)
		cr.Reconcile.Orphans, cr.Reconcile.Phantoms, cr.Reconcile.Duplicates = cap20(cr.Reconcile.Orphans), cap20(cr.Reconcile.Phantoms), cap20(cr.Reconcile.Duplicates)
		edge := 0
		for _, n := range cr.Reconcile.RowButNotSent {
			edge += n
		}
		cs.add("S2.reconcile."+ch, ch+": every provider row is a message of this campaign, every message the app calls sent has a provider row, nobody has two",
			measure.Reconcile(app, rows).OK() && int64(len(rows)) == cr.ProvCamp.Accepted && int64(cr.Reconcile.Matched+edge) == cr.ProvCamp.Accepted,
			"provider rows %d (stats say %d); matched %d; provider-has-it-but-app-says-not-sent %d %v; orphans %d, phantoms %d, duplicates %d",
			len(rows), cr.ProvCamp.Accepted, cr.Reconcile.Matched, edge, cr.Reconcile.RowButNotSent,
			len(measure.Reconcile(app, rows).Orphans), len(measure.Reconcile(app, rows).Phantoms), len(measure.Reconcile(app, rows).Duplicates))
		if sc.Exact {
			sent := cr.States["accepted"] + cr.States["delivered"] + cr.States["undelivered"]
			cs.add("S2.exact."+ch, ch+": the provider's accepted count equals the app's accepted-or-beyond count exactly",
				int64(sent) == cr.ProvCamp.Accepted && sent > 0, "app %d, provider %d", sent, cr.ProvCamp.Accepted)
		}
		if sc.Clean {
			cs.add("R2.clean."+ch, ch+": the run was clean: the mock's limiter never answered 429, no random fault fired",
				cr.ProvChan.RateLimited.Limiter == 0 && cr.ProvChan.RateLimited.Random == 0 && cr.ProvChan.Faults.FiveXX == 0 && cr.ProvChan.Faults.AckLost == 0,
				"rate_limited %+v, faults %+v", cr.ProvChan.RateLimited, cr.ProvChan.Faults)
		}

		// ---- the series --------------------------------------------------------
		first, counts := measure.PerSecond(campTimes)
		_ = first
		steady := measure.Trim(counts, 3)
		cr.Calendar = 0
		for _, c := range counts {
			cr.Calendar = max(cr.Calendar, c)
		}
		if len(steady) > 0 {
			f := measure.Floats(steady)
			s := measure.Summarize(f)
			sum := 0.0
			for _, v := range f {
				sum += v
			}
			cr.Through = throughput{Seconds: len(steady), Mean: sum / float64(len(f)), Median: s.Median, P5: measure.Percentile(f, 5), Min: s.Min, Max: s.Max}
		}
		if len(campTimes) > 0 {
			sort.Slice(campTimes, func(i, j int) bool { return campTimes[i].Before(campTimes[j]) })
			firstAcc, lastAcc := campTimes[0], campTimes[len(campTimes)-1]
			cr.Drain = drain{
				FirstAcceptedS: firstAcc.Sub(d.ApprovedAt).Seconds(), LastAcceptedS: lastAcc.Sub(d.ApprovedAt).Seconds(),
				CompletedS: d.CompletedAt.Sub(d.ApprovedAt).Seconds(), LastToCompletedS: d.CompletedAt.Sub(lastAcc).Seconds(),
				MaterializedAfterS: d.MaterializedAt.Sub(d.ApprovedAt).Seconds(),
			}
			if dur := lastAcc.Sub(firstAcc).Seconds(); dur > 0 {
				cr.Drain.MeanOverDrainPerS = float64(len(campTimes)) / dur
			}
		}

		// ---- attempts ----------------------------------------------------------
		cr.Attempts = attemptsSummary{ByOutcome: map[string]int{}, PerMessage: map[int]int{}}
		var dur []float64
		for _, a := range d.Attempts[ch] {
			cr.Attempts.Total++
			cr.Attempts.ByOutcome[a.Outcome]++
			dur = append(dur, float64(a.DurMS))
		}
		for _, m := range d.Msgs[ch] {
			cr.Attempts.PerMessage[m.Attempts]++
		}
		if len(dur) > 0 {
			cr.Attempts.CallMSP50, cr.Attempts.CallMSP95, cr.Attempts.CallMSP99 = measure.Percentile(dur, 50), measure.Percentile(dur, 95), measure.Percentile(dur, 99)
		}
		cr.RateLimitedAttempts, cr.PauseEvents, cr.PausedSecondsRebuilt = pausesFrom(d.Attempts[ch])
		if span := cr.Drain.LastAcceptedS - cr.Drain.FirstAcceptedS - cr.PausedSecondsRebuilt; span > 0 {
			cr.ThroughputWhileRunning = float64(len(campTimes)) / span
		}
		// ---- queue and pauses from the samples -----------------------------------
		q := "send_" + ch
		for _, s := range samples {
			for _, st := range []string{"available", "running", "scheduled", "retryable"} {
				cr.QueueMax[st] = max(cr.QueueMax[st], s.River[q+"/"+st])
			}
			if s.Paused[ch] {
				cr.Paused += 1.5 // the sampling interval
			}
		}
	}

	// ---- S2: the channel-wide count is the sum of the campaigns' -----------------
	// Every campaign the stack has ever had, from its own database (not from this
	// process's memory, so a harness started against a used stack is not fooled).
	all, err := h.stack.query(ctx, "campaign", "SELECT id FROM campaigns ORDER BY created_at")
	if err != nil {
		return nil, nil, nil, err
	}
	for _, ch := range channels {
		var sum int64
		for _, id := range all {
			st, err := h.providerStats(ctx, ch, id)
			if err != nil {
				return nil, nil, nil, err
			}
			sum += st.Accepted
		}
		wide := res.Channels[ch].ProvChan.Accepted
		cs.add("S2.sum."+ch, ch+": the channel-wide stored count equals the sum over every campaign of the stack (a row without its campaign tag would be invisible to the duplicate count)",
			wide == sum, "channel-wide %d, sum over %d campaigns %d", wide, len(all), sum)
	}

	if err := h.checkConsent(ctx, r, d, res, cs); err != nil {
		return nil, nil, nil, err
	}
	res.PostgresLog = h.postgresLog(ctx, r.approveHost.Add(-5*time.Second))
	if err := h.checkKill(ctx, r, d, res, cs, samples); err != nil {
		return nil, nil, nil, err
	}
	checkViewers(r, res, cs)
	h.summariseHost(samples, hosts, res)
	res.Checks = cs.list
	res.Pass = len(cs.failed()) == 0
	return res, cs, d, nil
}

func cap20(s []string) []string {
	if len(s) > 20 {
		return s[:20]
	}
	return s
}

// pausesFrom rebuilds the channel's pauses from its 429 attempts. The worker
// pauses the channel for the Retry-After of every 429 it gets (at least 250 ms);
// this mock says one second at least, so each 429 is taken to pause the channel
// for one second from when its answer arrived.
func pausesFrom(attempts []attemptRow) (rateLimited, events int, seconds float64) {
	type span struct{ from, to time.Time }
	var spans []span
	for _, a := range attempts {
		if a.Outcome != "rate_limited" {
			continue
		}
		rateLimited++
		end := a.Started.Add(time.Duration(a.DurMS) * time.Millisecond)
		spans = append(spans, span{end, end.Add(time.Second)})
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].from.Before(spans[j].from) })
	var cur *span
	for i := range spans {
		s := spans[i]
		if cur == nil || s.from.After(cur.to) {
			if cur != nil {
				seconds += cur.to.Sub(cur.from).Seconds()
			}
			c := s
			cur = &c
			events++
			continue
		}
		if s.to.After(cur.to) {
			cur.to = s.to
		}
	}
	if cur != nil {
		seconds += cur.to.Sub(cur.from).Seconds()
	}
	return rateLimited, events, seconds
}

// headroomOf is the pacer's headroom of a run: the override in its environment,
// else the product's default.
func headroomOf(env []string) float64 {
	for _, e := range env {
		if v, ok := strings.CutPrefix(e, "PACER_HEADROOM="); ok {
			if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 {
				return f
			}
		}
	}
	return 0.10
}

func slicesMinMax(ts []time.Time) (lo, hi time.Time) {
	lo, hi = ts[0], ts[0]
	for _, t := range ts {
		if t.Before(lo) {
			lo = t
		}
		if t.After(hi) {
			hi = t
		}
	}
	return lo, hi
}

// postgresLog counts what the server's log said since the given time: whether
// checkpoints ran back to back is what stalled every commit in the first runs.
func (h *harness) postgresLog(ctx context.Context, since time.Time) pgLog {
	out, err := h.stack.compose(ctx, nil, "logs", "--no-color", "--since", since.UTC().Format(time.RFC3339), "postgres")
	if err != nil {
		h.log.Printf("postgres log: %v", err)
		return pgLog{}
	}
	text := string(out)
	return pgLog{
		CheckpointsTooFrequent: measure.CountLines(text, "checkpoints are occurring too frequently"),
		CheckpointsWAL:         measure.CountLines(text, "checkpoint starting: wal"),
		CheckpointsTime:        measure.CountLines(text, "checkpoint starting: time"),
	}
}
