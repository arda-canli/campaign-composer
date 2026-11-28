//go:build load

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/arda-canli/campaign-composer/test/load/measure"
	"github.com/arda-canli/campaign-composer/test/load/viewer"
)

// ---- R3: faults -----------------------------------------------------------------

func (c *cli) r3(ctx context.Context) error {
	runs := cmpOr(c.runs, 2)
	// 3% 503, 1% lost acknowledgement, 0.2% random 429. The latency is constant,
	// so every accepted_at carries the same shift and the provider's busiest-second
	// count stays a true measure of arrivals (a random jitter would independently
	// shift each stamp). The SMS service's own limit is set under the pacer's
	// target (90/s), so real 429s and channel pauses happen.
	env := []string{"MOCK_FAULTS=on", "MOCK_LATENCY_MIN=50ms", "MOCK_LATENCY_MAX=50ms", "MOCK_FAULT_SEED=1",
		"MOCK_FAULT_5XX_RATE=0.03", "MOCK_FAULT_ACK_LOST_RATE=0.01", "MOCK_FAULT_429_RATE=0.002",
		"MOCK_RATE_LIMIT=10000", "SMS_MOCK_RATE_LIMIT=85"}
	h, err := c.fresh(ctx, "r3", env)
	if err != nil {
		return err
	}
	sc := &scenario{
		Name: "r3", Label: "R3 faults", Cities: c.audience([]string{"İstanbul", "Ankara"}), Cap: c.cap, G: consentG + 50*time.Millisecond, Env: env,
		Revoke:   &revokeSpec{At: 0.30, Pct: 0.01, HeadPer: 150},
		Deadline: func(d time.Duration) time.Duration { return 2*d + 12*time.Minute },
	}
	return h.series(ctx, sc, runs, c)
}

// ---- R5: chaos --------------------------------------------------------------------

func (c *cli) r5(ctx context.Context) error {
	env := []string{"MOCK_FAULTS=off", "MOCK_RATE_LIMIT=10000", "MOCK_FAULT_SEED=1"}
	var failures []string
	var rows []aggregateRow
	for _, target := range strings.Split(c.targets, ",") {
		target = strings.TrimSpace(target)
		// Each kill gets a stack of its own (reset, seed, warm-up), so the provider's
		// lifetime counters and the consent record start clean.
		h, err := c.fresh(ctx, "r5-"+target, env)
		if err != nil {
			return err
		}
		sc := &scenario{
			Name: "r5-" + target, Label: "R5 chaos: kill " + target, Cities: c.audience(bigCities), Cap: c.cap, G: consentG, Env: env,
			Clean: false, Exact: false, NoFailures: true,
			Revoke: &revokeSpec{At: 0.15, Pct: 0.01, HeadPer: 100},
			Kill:   &killSpec{Service: target, At: 0.30, Outage: 10 * time.Second},
			// D = the drain, plus the 60 s rescue, the 2 min reconciliation and slack.
			Deadline: func(d time.Duration) time.Duration { return d + 60*time.Second + 2*time.Minute + 6*time.Minute },
		}
		if target == "api" {
			sc.Viewers = 20
		}
		res, err := h.oneRun(ctx, sc, 1)
		if res != nil {
			rows = append(rows, aggregateRow{Scenario: sc.Name, Run: 1, Pass: res.Pass, Numbers: headline(res)})
			for _, f := range failedChecks(res) {
				failures = append(failures, fmt.Sprintf("%s: %s: %s", sc.Name, f.ID, f.Detail))
			}
		}
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", sc.Name, err))
		}
	}
	if err := writeAggregate(filepath.Join(c.out, "r5", "aggregate.json"), rows); err != nil {
		return err
	}
	if len(failures) > 0 {
		return fmt.Errorf("ASSERTIONS FAILED:\n  %s", strings.Join(failures, "\n  "))
	}
	return nil
}

// ---- R6: many viewers ---------------------------------------------------------------

// viewersReport is the JSON the container-side tool prints.
type viewersReport struct {
	Viewers         int            `json:"viewers"`
	GotFinal        int            `json:"got_final"`
	FinalStatus     map[string]int `json:"final_status"`
	NeverFinal      int            `json:"never_final"`
	PeakEstablished int64          `json:"peak_established"`
	Connects        int            `json:"connect_attempts"`
	Refusals        map[string]int `json:"refusals"`
	ViewersRefused  int            `json:"viewers_refused_at_least_once"`
	Snapshots       int            `json:"snapshots_received"`
	Latency         struct {
		N   int     `json:"n"`
		P50 float64 `json:"p50_ms"`
		P95 float64 `json:"p95_ms"`
		P99 float64 `json:"p99_ms"`
		Max float64 `json:"max_ms"`
	} `json:"snapshot_latency_server_at_to_receipt"`
	Breaks      int     `json:"stream_breaks"`
	RampSeconds float64 `json:"ramp_seconds"`
	RunSeconds  float64 `json:"run_seconds"`
}

// startContainerViewers launches the viewers in a container on the public
// network and waits until the api reports them all subscribed (or 90 s).
func (h *harness) startContainerViewers(ctx context.Context, r *campaignRun, n int) (func() (*viewersReport, error), error) {
	ck, err := h.api.cookie()
	if err != nil {
		return nil, err
	}
	type outcome struct {
		rep *viewersReport
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		out, err := h.tool(ctx, nil, "public", "viewers", "-base", "http://web", "-campaign", r.id, "-cookie", ck, "-n", fmt.Sprint(n), "-ramp", "100", "-timeout", "50m")
		if err != nil {
			done <- outcome{nil, err}
			return
		}
		var rep viewersReport
		if err := json.Unmarshal(out, &rep); err != nil {
			done <- outcome{nil, fmt.Errorf("decode the viewers report: %w: %.300s", err, out)}
			return
		}
		done <- outcome{&rep, nil}
	}()

	began := time.Now()
	deadline := began.Add(90 * time.Second)
	for time.Now().Before(deadline) {
		b, err := h.stack.httpGet(ctx, "http://api:8080/metrics", "")
		if err == nil {
			if m := parseMetrics(b); m["live_subscribers"] >= float64(n) {
				r.establishedS = time.Since(began).Seconds()
				h.log.Printf("R6: %d viewers subscribed after %s", n, time.Since(began).Round(time.Millisecond))
				break
			}
		}
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return func() (*viewersReport, error) {
		o := <-done
		return o.rep, o.err
	}, nil
}

// pollAPI records the api's own view of the viewers every few seconds.
func (h *harness) pollAPI(ctx context.Context, r *campaignRun) {
	for {
		if b, err := h.stack.httpGet(ctx, "http://api:8080/metrics", ""); err == nil {
			m := parseMetrics(b)
			r.apiPoll = append(r.apiPoll, apiPoint{
				AtS:         time.Since(r.approveHost).Seconds(),
				Subscribers: m["live_subscribers"], Goroutines: m["go_goroutines"],
				RSSMiB: m["process_resident_memory_bytes"] / (1 << 20), CPUSeconds: m["process_cpu_seconds_total"],
			})
		}
		select {
		case <-time.After(5 * time.Second):
		case <-ctx.Done():
			return
		}
	}
}

type nginxSummary struct {
	Lines          int            `json:"access_log_lines"`
	ByClass        map[string]int `json:"by_status_class"`
	Errors         int            `json:"error_log_lines"`
	ErrorExamples  []string       `json:"error_examples,omitempty"`
	WorkerConnects int            `json:"worker_connections_errors"`
}

var accessStatus = regexp.MustCompile(`" (\d{3}) `)

// nginxLog reads what the web container logged since the given time.
func (h *harness) nginxLog(ctx context.Context, since time.Time) nginxSummary {
	s := nginxSummary{ByClass: map[string]int{}}
	out, err := h.stack.compose(ctx, nil, "logs", "--no-color", "--since", since.UTC().Format(time.RFC3339), "web")
	if err != nil {
		return s
	}
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	sc.Buffer(make([]byte, 0, 1<<20), 1<<24)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.Contains(line, "[error]") || strings.Contains(line, "[crit]") || strings.Contains(line, "[alert]"):
			s.Errors++
			if strings.Contains(line, "worker_connections") {
				s.WorkerConnects++
			}
			if len(s.ErrorExamples) < 5 {
				s.ErrorExamples = append(s.ErrorExamples, strings.TrimSpace(line))
			}
		default:
			if m := accessStatus.FindStringSubmatch(line); m != nil {
				s.Lines++
				s.ByClass[m[1][:1]+"xx"]++
			}
		}
	}
	return s
}

type composeResult struct {
	Runs          int      `json:"concurrent_compose_runs"`
	OK            int      `json:"completed"`
	Shed503       int      `json:"answered_503_then_retried"`
	OtherErrors   []string `json:"other_errors,omitempty"`
	RunMSP50      float64  `json:"run_ms_p50"`
	RunMSP95      float64  `json:"run_ms_p95"`
	RunMSMax      float64  `json:"run_ms_max"`
	WallMSP95     float64  `json:"first_request_to_done_ms_p95_including_retries"`
	RetryAfterSec int      `json:"retry_after_seconds_seen"`
}

// composeBurst starts n compose runs at the same instant, on n campaigns, and
// follows each to its end event. A run the api turns away (it serves at most 8 at
// once, and says 503 with Retry-After) is retried as the browser would be, and
// counted.
func (h *harness) composeBurst(ctx context.Context, n int) (*composeResult, error) {
	res := &composeResult{Runs: n}
	ids := make([]string, n)
	for i := range n {
		var c campaignView
		if status, body, err := h.api.call(ctx, http.MethodPost, "/v1/campaigns", map[string]string{"brief": caseBrief}, &c); err != nil || status != http.StatusCreated {
			return nil, problem(err, "create a draft for a compose run: %d %s", status, body)
		}
		ids[i] = c.ID
		h.campaigns = append(h.campaigns, c.ID)
	}
	var mu sync.Mutex
	var runMS, wallMS []float64
	var wg sync.WaitGroup
	start := make(chan struct{})
	for _, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			first := time.Now()
			for attempt := 0; attempt < 60; attempt++ {
				began := time.Now()
				status, retryAfter, err := h.composeOnce(ctx, id)
				mu.Lock()
				switch {
				case err == nil && status == http.StatusOK:
					res.OK++
					runMS = append(runMS, float64(time.Since(began).Milliseconds()))
					wallMS = append(wallMS, float64(time.Since(first).Milliseconds()))
					mu.Unlock()
					return
				case status == http.StatusServiceUnavailable:
					res.Shed503++
					res.RetryAfterSec = max(res.RetryAfterSec, retryAfter)
					mu.Unlock()
					select {
					case <-time.After(time.Duration(max(retryAfter, 1)) * time.Second):
					case <-ctx.Done():
						return
					}
				default:
					res.OtherErrors = append(res.OtherErrors, fmt.Sprintf("%s: status %d: %v", id, status, err))
					mu.Unlock()
					return
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	if len(runMS) > 0 {
		res.RunMSP50, res.RunMSP95, res.RunMSMax = measure.Percentile(runMS, 50), measure.Percentile(runMS, 95), measure.Summarize(runMS).Max
		res.WallMSP95 = measure.Percentile(wallMS, 95)
	}
	return res, nil
}

const caseBrief = "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."

// composeOnce runs one compose request to its `done` or `error` event.
func (h *harness) composeOnce(ctx context.Context, id string) (status, retryAfter int, err error) {
	body, merr := json.Marshal(map[string]string{"brief": caseBrief})
	if merr != nil {
		return 0, 0, merr
	}
	req, rerr := http.NewRequestWithContext(ctx, http.MethodPost, h.api.base+"/v1/campaigns/"+id+"/compose", strings.NewReader(string(body)))
	if rerr != nil {
		return 0, 0, rerr
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", h.api.origin)
	resp, derr := h.api.hc.Do(req)
	if derr != nil {
		return 0, 0, derr
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		retryAfter, _ = strconv.Atoi(resp.Header.Get("Retry-After"))
		return resp.StatusCode, retryAfter, nil
	}
	ended := false
	perr := viewer.Parse(resp.Body, func(f viewer.Frame) bool {
		if f.Event == "done" || f.Event == "error" {
			ended = f.Event == "done"
			return false
		}
		return true
	})
	if perr != nil {
		return resp.StatusCode, 0, perr
	}
	if !ended {
		return resp.StatusCode, 0, errors.New("the run ended without a done event")
	}
	return resp.StatusCode, 0, nil
}

func (c *cli) r6(ctx context.Context) error {
	env := []string{"MOCK_FAULTS=off", "MOCK_RATE_LIMIT=10000", "MOCK_FAULT_SEED=1"}
	h, err := c.fresh(ctx, "r6", env)
	if err != nil {
		return err
	}
	// Twenty compose runs at once on the demo LLM, before the send.
	began := time.Now()
	comp, err := h.composeBurst(ctx, 20)
	if err != nil {
		return err
	}
	h.log.Printf("R6: compose burst: %+v", *comp)
	if err := writeJSON(filepath.Join(c.out, "r6", "compose.json"), comp); err != nil {
		return err
	}

	// 990 container viewers plus the harness's own = 991, under the hub's 1,000.
	sc := &scenario{
		Name: "r6", Label: "R6 viewers", Cities: c.audience(bigCities), Cap: c.cap, G: consentG, Env: env, Clean: true, Exact: true,
		Revoke: &revokeSpec{At: 0.30, Pct: 0.01, HeadPer: 150}, Viewers: 1, ContainerViewers: c.viewers,
		Deadline: func(d time.Duration) time.Duration { return d + 10*time.Minute },
	}
	res, err := h.oneRun(ctx, sc, 1)
	if res != nil {
		res.Notes = append(res.Notes, fmt.Sprintf("compose burst: %+v", *comp))
	}
	if err != nil {
		return err
	}
	_ = began
	if !res.Pass {
		var fs []string
		for _, f := range failedChecks(res) {
			fs = append(fs, f.ID+": "+f.Detail)
		}
		return fmt.Errorf("ASSERTIONS FAILED:\n  %s", strings.Join(fs, "\n  "))
	}
	return nil
}

// ---- negative controls -----------------------------------------------------------------

// controlResult says whether a detector tripped when it had to.
type controlResult struct {
	Name     string   `json:"name"`
	What     string   `json:"what_was_done"`
	Expected []string `json:"checks_that_must_fail"`
	Failed   []string `json:"checks_that_failed"`
	Tripped  bool     `json:"detector_tripped"`
	Detail   []check  `json:"failed_check_details"`
}

func judgeControl(name, what string, cs *checks, expected []string, forbidden []string) controlResult {
	cr := controlResult{Name: name, What: what, Expected: expected}
	failedSet := map[string]bool{}
	for _, f := range cs.failed() {
		cr.Failed = append(cr.Failed, f.ID)
		cr.Detail = append(cr.Detail, f)
		failedSet[f.ID] = true
	}
	cr.Tripped = true
	for _, e := range expected {
		if !failedSet[e] {
			cr.Tripped = false
		}
	}
	for _, f := range forbidden {
		if failedSet[f] {
			cr.Tripped = false
		}
	}
	return cr
}

func (c *cli) ctlBreach(ctx context.Context) error {
	// The sender is deliberately misconfigured to 130 messages a second (a target
	// of about 117) while the harness keeps asserting 100.
	env := []string{"MOCK_FAULTS=off", "MOCK_RATE_LIMIT=10000", "MOCK_FAULT_SEED=1", "SMS_RATE_PER_SEC=130"}
	h, err := c.fresh(ctx, "ctl-breach", env)
	if err != nil {
		return err
	}
	sc := &scenario{
		Name: "ctl-breach", Label: "Control: deliberate breach", Cities: smallCities, Cap: c.cap, G: time.Second, Env: env, Clean: true, Exact: true,
		Deadline: func(d time.Duration) time.Duration { return d + 5*time.Minute },
	}
	r, samples, hosts, err := h.runAndStop(ctx, sc, 1)
	if err != nil {
		return err
	}
	res, cs, d, err := h.analyze(ctx, r, samples, hosts, analysisOptions{})
	if err != nil {
		return err
	}
	res.Metrics, res.MetricsReset = metricDeltas(r.before, r.after)
	if err := h.writeRun(r, res, d, samples, hosts); err != nil {
		return err
	}
	cr := judgeControl("breach", "SMS_RATE_PER_SEC=130 on the worker while the harness asserts a cap of 100",
		cs, []string{"S1.provider.channel.sms", "S1.provider.recomputed.sms", "S1.attempts.sms", "S1.sender-bound.sms", "S1.sender-bound-worst.sms"},
		// The email channel is untouched: its S1 checks must still pass, or the
		// detector is just failing everything.
		[]string{"S1.provider.channel.email", "S1.provider.recomputed.email", "S1.attempts.email", "S1.sender-bound.email", "S1.sender-bound-worst.email", "S2.duplicates.sms", "F4.terminal.sms"})
	if c.raw {
		// What an operator sees when the cap is breached: the plain failure.
		var fs []string
		for _, f := range failedChecks(res) {
			fs = append(fs, f.ID+": "+f.Detail)
		}
		if len(fs) > 0 {
			return fmt.Errorf("ASSERTIONS FAILED:\n  %s", strings.Join(fs, "\n  "))
		}
		return nil
	}
	h.log.Printf("control breach: SMS busiest second at the provider %d, recomputed %d, at the sender %d (cap %d)",
		res.Channels["sms"].ProvChan.MaxInAnySecond, res.Channels["sms"].WinChan.Max, res.Channels["sms"].WinAtt.Max, c.cap)
	return h.finishControls(c, []controlResult{cr}, res.Pass)
}

func (c *cli) ctlDup(ctx context.Context) error {
	env := []string{"MOCK_FAULTS=off", "MOCK_RATE_LIMIT=10000", "MOCK_FAULT_SEED=1"}
	h, err := c.fresh(ctx, "ctl-dup", env)
	if err != nil {
		return err
	}
	sc := &scenario{
		Name: "ctl-dup", Label: "Control: injected duplicates", Cities: smallCities, Cap: c.cap, G: consentG, Env: env, Clean: true, Exact: true,
		Revoke:   &revokeSpec{At: 0.30, Pct: 0.02, HeadPer: 30},
		Deadline: func(d time.Duration) time.Duration { return d + 5*time.Minute },
	}
	r, samples, hosts, err := h.runAndStop(ctx, sc, 1)
	if err != nil {
		return err
	}
	res, _, d, err := h.analyze(ctx, r, samples, hosts, analysisOptions{})
	if err != nil {
		return err
	}
	res.Metrics, res.MetricsReset = metricDeltas(r.before, r.after)
	if err := h.writeRun(r, res, d, samples, hosts); err != nil {
		return err
	}
	if !res.Pass {
		return fmt.Errorf("the baseline run of the duplicate control must pass before it is tampered with: %v", failedChecks(res))
	}
	h.log.Printf("control baseline: every assertion held on the untouched campaign (so the trips below are caused by the injections)")

	var controls []controlResult
	post := func(to string, tags map[string]string, key string) error {
		body, _ := json.Marshal(map[string]any{"to": to, "body": "injected by the load harness (negative control)", "tags": tags})
		status, out, err := h.stack.httpPostJSON(ctx, "http://sms-service:8090/v1/messages", smsToken, map[string]string{"Idempotency-Key": key}, string(body))
		if err != nil || status != http.StatusAccepted {
			return problem(err, "inject %s: status %d: %s", key, status, out)
		}
		return nil
	}

	// 1. A row nobody tagged: invisible to the per-campaign duplicate count, which
	// is exactly why the channel-wide count must equal the sum of the campaigns'.
	if err := post("+905009999999", nil, "manual-untagged-1"); err != nil {
		return err
	}
	_, cs2, _, err := h.analyze(ctx, r, samples, hosts, analysisOptions{})
	if err != nil {
		return err
	}
	controls = append(controls, judgeControl("untagged", "a message posted to the SMS service without the campaign tag",
		// The per-campaign duplicate counter cannot see it, which is why the sum check exists.
		cs2, []string{"S2.sum.sms"}, []string{"S2.sum.email", "S2.duplicates.sms", "S2.reconcile.sms"}))
	h.log.Printf("control untagged: tripped=%v failed=%v", controls[0].Tripped, controls[0].Failed)

	// 2. One extra key by hand, for a seeded recipient, with the campaign tag.
	victim := ""
	for _, m := range d.Msgs["sms"] {
		if m.State == "delivered" {
			victim = m.Address
			break
		}
	}
	if victim == "" {
		return errors.New("no delivered SMS to duplicate")
	}
	if err := post(victim, map[string]string{"campaign_id": r.id}, "manual-duplicate-1"); err != nil {
		return err
	}
	_, cs1, _, err := h.analyze(ctx, r, samples, hosts, analysisOptions{})
	if err != nil {
		return err
	}
	controls = append(controls, judgeControl("duplicate", "one extra Idempotency-Key posted by hand to the SMS service, for a recipient the campaign had already messaged, with the campaign tag",
		cs1, []string{"S2.duplicates.sms", "S2.reconcile.sms"}, []string{"S2.duplicates.email", "S1.provider.channel.sms"}))
	h.log.Printf("control duplicate: tripped=%v failed=%v", controls[1].Tripped, controls[1].Failed)

	// 3. The wrong campaign id: every provider-side number is then zero, and a
	// naive assertion on "duplicates == 0" would pass.
	_, cs3, _, err := h.analyze(ctx, r, samples, hosts, analysisOptions{providerCampaign: "00000000-0000-0000-0000-000000000000"})
	if err != nil {
		return err
	}
	controls = append(controls, judgeControl("wrong-campaign-id", "the provider asked about a campaign id that does not exist (every count is 0)",
		cs3, []string{"S2.duplicates.sms", "S2.reconcile.sms", "S2.reconcile.email", "S1.provider.campaign.sms"}, nil))
	h.log.Printf("control wrong id: tripped=%v failed=%v", controls[2].Tripped, controls[2].Failed)
	return h.finishControls(c, controls, false)
}

func (h *harness) finishControls(c *cli, controls []controlResult, baselinePass bool) error {
	if err := writeJSON(filepath.Join(c.out, "controls", controlsFile(controls)), controls); err != nil {
		return err
	}
	var blind []string
	for _, cr := range controls {
		h.log.Printf("control %-18s detector tripped: %v (failed: %v)", cr.Name, cr.Tripped, cr.Failed)
		if !cr.Tripped {
			blind = append(blind, cr.Name)
		}
	}
	if len(blind) > 0 {
		return fmt.Errorf("DETECTOR BLIND: %v did not trip", blind)
	}
	_ = baselinePass
	return nil
}

func controlsFile(cs []controlResult) string {
	names := make([]string, len(cs))
	for i, c := range cs {
		names[i] = c.Name
	}
	return "controls-" + strings.Join(names, "+") + ".json"
}

// runAndStop runs a campaign and returns its readings, without judging it.
func (h *harness) runAndStop(ctx context.Context, sc *scenario, index int) (*campaignRun, []sample, []hostSample, error) {
	r, err := h.runCampaign(ctx, sc, index)
	if err != nil {
		if r != nil {
			_, _ = r.mon.finish()
			r.host.finish()
		}
		return nil, nil, nil, err
	}
	samples, merr := r.mon.finish()
	if merr != nil {
		h.log.Printf("monitor: %v", merr)
	}
	return r, samples, r.host.finish(), nil
}
