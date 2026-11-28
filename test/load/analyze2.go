//go:build load

package main

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/arda-canli/campaign-composer/test/load/measure"
)

// checkConsent judges A2 (R2/R3/R5 all carry it). The CRM keeps only the
// current consent, so the test is built: a subset is withdrawn in the middle of
// the send and its messages are judged against the CRM's own record of when.
func (h *harness) checkConsent(ctx context.Context, r *campaignRun, d *campaignData, res *runResult, cs *checks) error {
	rev := r.revoked
	granted := map[string]map[string]bool{"sms": {}, "email": {}}
	// Every phone and email with its consent as the CRM has it now. Everyone
	// but the withdrawn subset is as they were at approval: nobody else was
	// touched (checked below).
	for _, ch := range channels {
		col := "phone"
		if ch == "email" {
			col = "email"
		}
		rows, err := h.stack.copyCSV(ctx, "crm", fmt.Sprintf(`SELECT c.%s, s.granted FROM customers c JOIN consents s ON s.customer_id = c.id AND s.channel = '%s'`, col, ch))
		if err != nil {
			return err
		}
		for _, row := range rows {
			granted[ch][row[0]] = row[1] == "t"
		}
	}

	withdrawn := map[string]map[string]bool{"sms": {}, "email": {}} // channel -> recipient
	var out *consentOutcome
	if rev != nil {
		g := r.sc.G
		out = &consentOutcome{
			Customers: rev.Customers, Head: rev.Head, Random: rev.Random, GraceMS: g.Milliseconds(),
			PerChannel: map[string]measure.ConsentReport{}, MaxLagMS: map[string]float64{}, BeyondSingleWait: map[string]int{},
			WindowS: rev.EndedVM.Sub(rev.StartedVM).Seconds(), Approval: map[string]int{},
		}
		isK := map[string]bool{}
		for _, id := range rev.IDs {
			isK[id] = true
		}
		for _, ch := range channels {
			byRecipient := map[string][]time.Time{}
			for _, p := range d.Prov[ch] {
				byRecipient[p.Recipient] = append(byRecipient[p.Recipient], p.AcceptedAt)
			}
			var subjects []measure.Subject
			for _, m := range d.Msgs[ch] {
				if !isK[m.Customer] {
					continue
				}
				withdrawn[ch][m.Address] = true
				tRev, ok := rev.TRev[m.Customer+"|"+ch]
				if !ok {
					return fmt.Errorf("no withdrawal time for customer %s on %s", m.Customer, ch)
				}
				subjects = append(subjects, measure.Subject{Key: m.Customer, TRev: tRev, State: m.State, Code: m.Code, Sent: byRecipient[m.Address]})
			}
			rep := measure.CheckConsent(subjects, g)
			rep.Offenders = cap20(rep.Offenders)
			out.BeyondSingleWait[ch] = measure.CheckConsent(subjects, consentSingleWaitG).Counts[measure.Violation]
			out.PerChannel[ch] = rep
			out.MaxLagMS[ch] = float64(rep.MaxLag) / float64(time.Millisecond)
			cs.add("A2.withdrawn."+ch, ch+": every customer whose consent was withdrawn mid-send was either skipped with no provider row, or stamped by the provider no later than the withdrawal plus G",
				rep.OK() && rep.Counts[measure.SkippedClean] > 0,
				"%d withdrawn on this channel: %v; max lag after the withdrawal %.0f ms (G = %d ms); %d went beyond the single-wait grace of %d ms", rep.Total, rep.Counts, out.MaxLagMS[ch], g.Milliseconds(), out.BeyondSingleWait[ch], consentSingleWaitG.Milliseconds())
		}
		cs.add("A2.withdrawn.all", "all withdrawals were accepted by the CRM and read back as withdrawn", rev.Failed == 0 && rev.AllWithdrawn, "%d patched, %d failed, read back withdrawn: %v", rev.Patched, rev.Failed, rev.AllWithdrawn)

		// Nobody but the subset was touched, or "as at approval" would be wrong.
		quoted := make([]string, 0, len(h.withdrawn))
		for id := range h.withdrawn {
			quoted = append(quoted, "'"+id+"'")
		}
		rows, err := h.stack.query(ctx, "crm", fmt.Sprintf(`SELECT count(*) FROM consents WHERE updated_at >= to_timestamp(%d / 1000000.0) AND customer_id NOT IN (%s)`,
			d.ApprovedAt.Add(-time.Minute).UnixMicro(), strings.Join(quoted, ",")))
		if err != nil || len(rows) != 1 {
			return problem(err, "count untouched consents (%d rows)", len(rows))
		}
		out.Untouched = rows[0] + " other consent rows changed since the approval"
		cs.add("A2.untouched", "no consent outside the withdrawn subset changed during the run", rows[0] == "0", "%s", out.Untouched)
	}

	// The approve-time filter: every provider row, for every campaign recipient,
	// belongs to someone who consented to that channel (the withdrawn subset did,
	// until the withdrawal).
	for _, ch := range channels {
		var recipients []string
		for _, p := range d.Prov[ch] {
			recipients = append(recipients, p.Recipient)
		}
		bad := measure.Unconsented(recipients, func(k string) bool { return granted[ch][k] || withdrawn[ch][k] })
		if out != nil {
			out.Approval[ch] = len(bad)
		}
		cs.add("A2.approval."+ch, ch+": every provider row was for a recipient who consented to the channel at approval (joined to the CRM's consent flag; the withdrawn subset had it until the withdrawal)",
			len(bad) == 0 && len(recipients) > 0, "%d rows checked, %d without consent %v", len(recipients), len(bad), cap20(bad))
	}
	res.Consent = out
	return nil
}

// checkKill judges the chaos runs.
func (h *harness) checkKill(ctx context.Context, r *campaignRun, d *campaignData, res *runResult, cs *checks, samples []sample) error {
	k := r.killed
	if k == nil {
		return nil
	}
	out := &killOutcome{
		Service: k.Service, Progress: k.Progress, SendingAtKill: k.SendingAtKill, RiverRunning: k.RiverRunning,
		OutageS: k.OutageSeconds, StartupS: k.StartupSeconds,
		Recovery: map[string]measure.RecoveryReport{}, RecoverySeconds: map[string]float64{},
	}
	running := 0
	for _, n := range k.RiverRunning {
		running += n
	}
	cs.add("R5.vacuous", "the kill hit a system at work (messages sending or River jobs running when it fell)", k.SendingAtKill > 0 || running > 0,
		"messages in sending %d, River running jobs %v", k.SendingAtKill, k.RiverRunning)

	// Recovery: throughput back to 80% of this run's own pre-kill median.
	affected := map[string][]string{"worker": {"sms", "email"}, "sms-service": {"sms"}, "email-service": {"email"}, "api": nil}[k.Service]
	for _, ch := range channels {
		var times []time.Time
		for _, p := range d.Prov[ch] {
			times = append(times, p.AcceptedAt)
		}
		if len(times) == 0 {
			continue
		}
		sort.Slice(times, func(i, j int) bool { return times[i].Before(times[j]) })
		first, counts := measure.PerSecond(times)
		rec := measure.Recovery(counts, first, k.KillIssuedVM, times[0].Add(10*time.Second), 0.8, 5)
		out.Recovery[ch] = rec
		out.RecoverySeconds[ch] = rec.After.Seconds()
	}
	for _, ch := range affected {
		rec := out.Recovery[ch]
		cs.add("R5.recovered."+ch, ch+": throughput came back to at least 80% of the run's own pre-kill median, sustained for 5 s",
			rec.Dipped && rec.Found,
			"baseline %.1f/s; dipped %v; back after %.1f s (outage %.0f s)", rec.Baseline, rec.Dipped, rec.After.Seconds(), rec.Outage.Seconds())
	}

	// What the kill stranded, and when it was picked up again.
	if len(k.SendingIDs) > 0 {
		stranded := map[string]bool{}
		for _, id := range k.SendingIDs {
			stranded[id] = true
		}
		var lag time.Duration
		resolved := map[string]bool{}
		for _, ch := range channels {
			byMsg := map[string]time.Time{}
			for _, a := range d.Attempts[ch] {
				if stranded[a.MessageID] && a.Started.After(k.KillIssuedVM) {
					if t, ok := byMsg[a.MessageID]; !ok || a.Started.Before(t) {
						byMsg[a.MessageID] = a.Started
					}
				}
			}
			for id, t := range byMsg {
				resolved[id] = true
				lag = max(lag, t.Sub(k.KillIssuedVM))
			}
		}
		out.Stranded, out.RescueLagS = len(resolved), lag.Seconds()
	}
	rows, err := h.stack.query(ctx, "campaign", `SELECT count(*) FROM river_job WHERE kind = 'message.send' AND errors::text LIKE '%Stuck job rescued%'`)
	if err == nil && len(rows) == 1 {
		out.RescuedJobs, _ = strconv.Atoi(rows[0])
	}
	rows, err = h.stack.query(ctx, "campaign", fmt.Sprintf(`SELECT count(*) FROM delivery_events e JOIN messages m ON m.id = e.message_id WHERE m.campaign_id = '%s' AND e.event_id LIKE 'reconcile:%%'`, r.id))
	if err == nil && len(rows) == 1 {
		out.ReconcileEvents, _ = strconv.Atoi(rows[0])
	}

	failedUnavail, failedAny, unknown := 0, 0, 0
	for _, ch := range channels {
		for _, m := range d.Msgs[ch] {
			if m.State == "failed" {
				failedAny++
				switch m.Code {
				case "provider_unavailable", "pacer_unavailable", "consent_unavailable":
					failedUnavail++
				}
			}
			if m.Code == "status_unknown" {
				unknown++
			}
		}
	}
	out.FailedUnavail = failedUnavail
	cs.add("R5.no-unavailable-failures", "no message failed because a service was down (provider_unavailable, pacer_unavailable, consent_unavailable): the retry budget outlived the outage",
		failedUnavail == 0, "%d failed for an unavailable dependency, %d failed in all", failedUnavail, failedAny)
	cs.add("R5.no-failures", "no message ended failed at all", failedAny == 0, "%d failed", failedAny)
	cs.add("R5.status-unknown", "the reconciler gave up on no message (status_unknown = 0)", unknown == 0, "%d status_unknown", unknown)
	if k.Service == "sms-service" || k.Service == "email-service" {
		h.checkProviderOutage(ctx, r, d, cs, out, samples, affected)
	}
	res.Kill = out
	return nil
}

// checkProviderOutage judges what D-022's outage breaker has to do when a
// provider service is killed for 10 s: the sender notices (not-sent calls), the
// channel pauses, no River attempt is burnt (a job never goes past its second
// attempt), the other channel keeps its rate, and the killed one is back soon
// after the service is.
func (h *harness) checkProviderOutage(ctx context.Context, r *campaignRun, d *campaignData, cs *checks, out *killOutcome, samples []sample, affected []string) {
	k := r.killed
	delta, _ := diffMetrics(r.before["worker"], r.after["worker"])
	out.RecoveryFromReturnS = map[string]float64{}
	for _, ch := range affected {
		out.NotSent = delta[`sender_not_sent_total{channel="`+ch+`"}`]
		out.ChannelPaused = delta[`sender_channel_paused_total{channel="`+ch+`"}`]
		// The breaker's pause goes through pacer.Pause and is not counted in
		// sender_channel_paused_total (that one counts 429 pauses only), so the
		// pause is read from the database's own flag, sampled every 1.5 s.
		pausedSamples := 0
		for _, s := range samples {
			at := time.Unix(0, int64(s.VM*1e9)).UTC()
			if s.Paused[ch] && !at.Before(k.KillIssuedVM) && at.Before(k.RestartedVM.Add(15*time.Second)) {
				pausedSamples++
			}
		}
		out.PausedSamples = pausedSamples
		out.BreakerPauses = delta[`sender_breaker_pauses_total{channel="`+ch+`"}`]
		cs.add("R5.breaker."+ch, ch+": the sender saw the outage as not-sent calls (sender_not_sent_total), the breaker paused the channel (sender_breaker_pauses_total) and the database's flag showed it (channel_throttle.paused_until in the future in the samples taken from the kill to 15 s after the restart)",
			out.NotSent > 0 && out.BreakerPauses > 0 && pausedSamples > 0,
			"sender_not_sent_total %.0f; sender_breaker_pauses_total %.0f; %d samples with the channel paused; sender_channel_paused_total %.0f (429 pauses only)", out.NotSent, out.BreakerPauses, pausedSamples, out.ChannelPaused)

		queue := "send_" + ch
		seen := 0
		for _, s := range samples {
			seen = max(seen, s.AttemptMax[queue])
		}
		if rows, err := h.stack.query(ctx, "campaign", fmt.Sprintf(`SELECT coalesce(max(attempt), 0) FROM river_job WHERE kind = 'message.send' AND queue = '%s'`, queue)); err == nil && len(rows) == 1 {
			if n, perr := strconv.Atoi(rows[0]); perr == nil {
				seen = max(seen, n)
			}
		}
		out.RiverAttemptMax = seen
		cs.add("R5.river-attempts."+ch, ch+": no send job went above its second River attempt during the outage (a not-sent call snoozes, and a snooze does not use an attempt)",
			seen > 0 && seen <= 2, "highest attempt seen on queue %s: %d (sampled every 1.5 s, plus a final read)", queue, seen)

		// Back at 80% of the pre-kill median, counted from the service's return.
		var times []time.Time
		for _, p := range d.Prov[ch] {
			times = append(times, p.AcceptedAt)
		}
		sort.Slice(times, func(i, j int) bool { return times[i].Before(times[j]) })
		first, counts := measure.PerSecond(times)
		after, found := measure.RecoveryAfter(counts, first, k.RestartedVM, out.Recovery[ch].Baseline, 0.8, 5)
		out.RecoveryFromReturnS[ch] = after.Seconds()
		cs.add("R5.recovered-from-return."+ch, ch+": throughput was back at 80% of the pre-kill median, sustained for 5 s, counted from the moment the service was started again",
			found, "%.1f s after the service was started again (baseline %.1f/s)", after.Seconds(), out.Recovery[ch].Baseline)
	}

	// The other channel must not feel it.
	for _, ch := range channels {
		if slices.Contains(affected, ch) {
			continue
		}
		var times []time.Time
		for _, p := range d.Prov[ch] {
			times = append(times, p.AcceptedAt)
		}
		rate := measure.RatePerSecond(times, k.KillIssuedVM, k.RestartedVM)
		base := out.Recovery[ch].Baseline
		out.OtherRateInOutage, out.OtherBaseline = rate, base
		cs.add("R5.fairness."+ch, ch+": the other channel kept at least 80% of its pre-kill median rate while the service was down",
			base > 0 && rate >= 0.8*base, "%.1f/s during the outage window (%.1f s), against a pre-kill median of %.1f/s", rate, k.RestartedVM.Sub(k.KillIssuedVM).Seconds(), base)
	}
}

func checkViewers(r *campaignRun, res *runResult, cs *checks) {
	checkContainerViewers(r, res, cs)
	if len(r.viewers) == 0 {
		return
	}
	v := &viewerOutcome{Viewers: len(r.viewers), Refusals: map[string]int{}}
	var lat, noticed, reconnected, firstSnap []float64
	allBreaksResolved := true
	for _, vr := range r.viewers {
		if vr.GotFinal && vr.FinalStatus == "completed" {
			v.GotFinal++
		}
		v.Breaks += len(vr.Breaks)
		for k, n := range vr.Refusals {
			v.Refusals[k] += n
		}
		lat = append(lat, vr.LatenciesMS...)
		for _, b := range vr.Breaks {
			if b.ReconnectedAt.IsZero() || b.FirstSnapshotAt.IsZero() {
				allBreaksResolved = false
				continue
			}
			v.Reconnected++
			if r.killed != nil {
				k := r.killed.KillIssuedVM
				noticed = append(noticed, b.At.Sub(k).Seconds())
				reconnected = append(reconnected, b.ReconnectedAt.Sub(k).Seconds())
				firstSnap = append(firstSnap, b.FirstSnapshotAt.Sub(k).Seconds())
				if b.FirstSnapshotAt.After(k) {
					v.SnapshotAfter++
				}
			}
		}
	}
	if len(lat) > 0 {
		v.LatencyP50MS, v.LatencyP95MS = measure.Percentile(lat, 50), measure.Percentile(lat, 95)
	}
	if r.killed != nil {
		v.NoticedAfterKillS, v.ReconnectedAfterKillS, v.FirstSnapshotAfterS = measure.Summarize(noticed), measure.Summarize(reconnected), measure.Summarize(firstSnap)
		v.RestartedAfterKillS = r.killed.RestartedVM.Sub(r.killed.KillIssuedVM).Seconds()
	}
	res.Viewers = v
	cs.add("F5.viewers.final", "every live viewer received the final `completed` snapshot", v.GotFinal == v.Viewers, "%d of %d", v.GotFinal, v.Viewers)
	if r.killed != nil {
		cs.add("F5.viewers.reconnected", "every viewer whose stream broke reconnected and got a snapshot read after the kill",
			allBreaksResolved && v.Breaks >= v.Viewers && v.SnapshotAfter == v.Breaks,
			"%d breaks over %d viewers, %d reconnected, %d with a first snapshot after the kill; connection errors %v", v.Breaks, v.Viewers, v.Reconnected, v.SnapshotAfter, v.Refusals)
	}
}

func (h *harness) summariseHost(samples []sample, hosts []hostSample, res *runResult) {
	hs := hostSummary{DockerCPUMean: map[string]float64{}, DockerCPUMax: map[string]float64{}, Samples: len(hosts)}
	n := 0.0
	for i, s := range hosts {
		if i == 0 {
			hs.Load1Start = s.Load1
		}
		hs.Load1End, hs.Load1Max = s.Load1, max(hs.Load1Max, s.Load1)
		for name, cpu := range s.CPU {
			hs.DockerCPUMean[name] += cpu
			hs.DockerCPUMax[name] = max(hs.DockerCPUMax[name], cpu)
		}
		hs.OtherProjectsCPUMean += s.OtherCPU
		hs.OtherProjectsCPUMax = max(hs.OtherProjectsCPUMax, s.OtherCPU)
		n++
	}
	if n > 0 {
		for k := range hs.DockerCPUMean {
			hs.DockerCPUMean[k] /= n
		}
		hs.OtherProjectsCPUMean /= n
	}
	res.Host = hs
	pg := map[string]float64{}
	var conns, active float64
	for _, s := range samples {
		pg["connections_max"] = max(pg["connections_max"], float64(s.Conns))
		pg["active_max"] = max(pg["active_max"], float64(s.Active))
		conns += float64(s.Conns)
		active += float64(s.Active)
		pg["sampler_query_ms_max"] = max(pg["sampler_query_ms_max"], float64(s.Elapsed.Milliseconds()))
	}
	if len(samples) > 0 {
		pg["connections_mean"], pg["active_mean"] = conns/float64(len(samples)), active/float64(len(samples))
	}
	pg["cpu_percent_mean"], pg["cpu_percent_max"] = hs.DockerCPUMean["postgres"], hs.DockerCPUMax["postgres"]
	res.Postgres = pg
}

// checkContainerViewers judges R6: every one of the viewers held open from the
// container got the final snapshot, and nothing answered them with a 5xx.
func checkContainerViewers(r *campaignRun, res *runResult, cs *checks) {
	v := r.containerViewers
	if v == nil {
		return
	}
	res.Notes = append(res.Notes, fmt.Sprintf("container viewers: peak established %d of %d, established after %.1f s; snapshot latency server-at to receipt p50 %.0f ms, p95 %.0f ms, p99 %.0f ms, max %.0f ms over %d snapshots",
		v.PeakEstablished, v.Viewers, r.establishedS, v.Latency.P50, v.Latency.P95, v.Latency.P99, v.Latency.Max, v.Latency.N))
	cs.add("F5.viewers.container.final", "every one of the container viewers received the final `completed` snapshot", v.GotFinal == v.Viewers && v.FinalStatus["completed"] == v.Viewers,
		"%d of %d (final statuses %v)", v.GotFinal, v.Viewers, v.FinalStatus)
	fiveXX := 0
	for k, n := range v.Refusals {
		if len(k) == 8 && k[:6] == "http_5" {
			fiveXX += n
		}
	}
	cs.add("F5.viewers.container.no5xx", "no viewer was answered with a 5xx by nginx or the api", fiveXX == 0 && r.nginxLog.ByClass["5xx"] == 0,
		"refusals seen by viewers %v; nginx access log 5xx %d, error-log lines %d (worker_connections %d); %d of %d viewers had a refused attempt",
		v.Refusals, r.nginxLog.ByClass["5xx"], r.nginxLog.Errors, r.nginxLog.WorkerConnects, v.ViewersRefused, v.Viewers)
	cs.add("F5.viewers.container.established", "all the viewers were subscribed at the same time", v.PeakEstablished >= int64(v.Viewers), "peak %d of %d", v.PeakEstablished, v.Viewers)
}
