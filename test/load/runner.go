//go:build load

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/arda-canli/campaign-composer/test/load/viewer"
)

// harness is one stack and one signed-in client, shared by the runs on it.
type harness struct {
	stack *stack
	api   *api
	log   *log.Logger
	out   string // directory the results go to
	// offset is the VM's clock minus the host's, measured at the start: host
	// readings are converted with it where they are set against database times.
	offset time.Duration
	// campaigns is every campaign created on this stack, so the channel-wide
	// provider count can be set against the sum of the per-campaign counts.
	campaigns []string
	toolPath  string // the linux build of test/load/tool, mounted into containers
	// workerReplicas is how many worker containers the stack runs (R4 scales
	// them); the worker's metrics are read from each and added up.
	workerReplicas int
	// withdrawn is every customer this harness has withdrawn consent for on this
	// stack, so that "nobody else was touched" holds across consecutive runs.
	withdrawn map[string]bool
}

func (h *harness) vm(t time.Time) time.Time { return t.Add(h.offset) }

// measureOffset reads the VM's clock a few times and keeps the reading with the
// shortest round trip.
func (h *harness) measureOffset(ctx context.Context) error {
	best := time.Hour
	for range 5 {
		before := time.Now()
		rows, err := h.stack.query(ctx, "postgres", "SELECT (extract(epoch from clock_timestamp())*1000000)::bigint")
		after := time.Now()
		if err != nil || len(rows) != 1 {
			return problem(err, "read the VM clock (%d rows)", len(rows))
		}
		vm, perr := micros(rows[0])
		if perr != nil {
			return perr
		}
		if rtt := after.Sub(before); rtt < best {
			best = rtt
			h.offset = vm.Sub(before.Add(rtt / 2))
		}
	}
	h.log.Printf("clock: VM minus host = %s (best round trip %s)", h.offset.Round(time.Millisecond), best.Round(time.Millisecond))
	return nil
}

type revokeSpec struct {
	At float64 // progress at which consent is withdrawn
	// Pct is how much of the audience is withdrawn: part from the head of the
	// send queue (messages about to be sent: the race that matters), the rest
	// at random from those still waiting.
	Pct     float64
	HeadPer int // customers taken from the front of each channel's queue
}

type killSpec struct {
	Service string
	At      float64 // progress at which the service is killed
	Outage  time.Duration
}

type scenario struct {
	Name    string
	Label   string
	Cities  []string
	Cap     int
	G       time.Duration
	Env     []string
	Revoke  *revokeSpec
	Kill    *killSpec
	Viewers int // viewers on the host, for the api kill
	// ContainerViewers holds this many live streams open from a container on the
	// public network (R6): it shares the VM's clock with the api.
	ContainerViewers int
	Clean            bool
	Deadline         func(expectedDrain time.Duration) time.Duration
	// Exact asserts the provider's count equals the app's accepted-or-beyond
	// exactly (R2 has no lost acknowledgements and no kills).
	Exact bool
	// NoFailures asserts that no message ended failed (R5).
	NoFailures bool
	// Control marks a run whose purpose is to trip a detector.
	Control string
	// The scaling runs (T12b) send for seconds, not minutes, so they read the
	// machine from a running `docker stats` and sample the database faster.
	// NoProbe leaves the round-trip probe out: it is information only since F1
	// and its containers would be noise at these rates.
	FastHost     bool
	MonitorEvery time.Duration
	NoProbe      bool
}

// campaignRun is a campaign in flight: what the run loop and the analysis
// share.
type campaignRun struct {
	sc       *scenario
	index    int
	id       string
	draft    campaignView
	audience map[string]int
	dir      string

	approveHost time.Time
	mon         *monitor
	host        interface{ finish() []hostSample }
	before      map[string]metrics
	after       map[string]metrics

	revoked *revocation
	killed  *killRecord
	viewers []viewer.Result
	events  []chartEvent
	// R6
	containerViewers *viewersReport
	establishedS     float64
	apiPoll          []apiPoint
	nginxLog         nginxSummary
	// rtt measures the pacer's second look at the clock while the run is on;
	// rttReport is its summary, taken when the run has ended.
	rtt       *rttProbe
	rttReport rttReport
}

// stopRTT ends the round-trip probe once and keeps its report.
func (r *campaignRun) stopRTT() {
	if r.rtt == nil {
		return
	}
	r.rttReport = r.rtt.finish()
	r.rtt = nil
}

type apiPoint struct {
	AtS         float64 `json:"second_since_approval"`
	Subscribers float64 `json:"live_subscribers"`
	Goroutines  float64 `json:"goroutines"`
	RSSMiB      float64 `json:"rss_mib"`
	CPUSeconds  float64 `json:"process_cpu_seconds_total"`
}

type chartEvent struct {
	At    time.Time // VM clock
	Label string
}

// runCampaign creates, approves and follows one campaign to its end, and
// returns the evidence. It does not judge it: analyze does.
func (h *harness) runCampaign(ctx context.Context, sc *scenario, index int) (*campaignRun, error) {
	r := &campaignRun{sc: sc, index: index, audience: map[string]int{}}
	r.dir = fmt.Sprintf("%s/%s/run%d", h.out, sc.Name, index)

	draft, err := h.api.newDraft(ctx, fmt.Sprintf("%s run %d", sc.Label, index), sc.Cities)
	if err != nil {
		return nil, err
	}
	r.draft = draft
	h.campaigns = append(h.campaigns, draft.ID)
	r.id = draft.ID
	if draft.Audience == nil {
		return nil, fmt.Errorf("the draft has no audience count")
	}
	r.audience["sms"], r.audience["email"] = draft.Audience.SMS, draft.Audience.Email
	h.log.Printf("%s run %d: campaign %s, audience %d customers, %d by SMS, %d by email", sc.Name, index, r.id, draft.Audience.Total, r.audience["sms"], r.audience["email"])

	r.before = h.scrape(ctx)
	every := 1500 * time.Millisecond
	if sc.MonitorEvery > 0 {
		every = sc.MonitorEvery
	}
	if r.mon, err = startMonitor(ctx, h.stack, r.id, every, sc.Kill != nil); err != nil {
		return nil, err
	}
	if sc.FastHost {
		stream, serr := startStatsStream(ctx)
		if serr != nil {
			return nil, serr
		}
		r.host = stream
	} else {
		r.host = startHostMonitor(ctx, 12*time.Second)
	}
	if !sc.NoProbe {
		r.rtt = startRTTProbe(ctx, h.log.Printf)
	}
	defer r.stopRTT() // an early return must not leave a probe container on the network

	var viewerWG sync.WaitGroup
	viewerCtx, stopViewers := context.WithCancel(ctx)
	defer stopViewers()
	if sc.Viewers > 0 {
		cfg, cerr := h.api.liveConfig(r.id)
		if cerr != nil {
			return nil, cerr
		}
		cfg.Now = func() time.Time { return time.Now().Add(h.offset) }
		r.viewers = make([]viewer.Result, sc.Viewers)
		for i := range sc.Viewers {
			viewerWG.Add(1)
			go func() {
				defer viewerWG.Done()
				r.viewers[i] = viewer.Run(viewerCtx, cfg)
			}()
		}
		time.Sleep(3 * time.Second) // let them connect
	}

	var cvWait func() (*viewersReport, error)
	pollCtx, stopPoll := context.WithCancel(ctx)
	defer stopPoll()
	if sc.ContainerViewers > 0 {
		var verr error
		if cvWait, verr = h.startContainerViewers(ctx, r, sc.ContainerViewers); verr != nil {
			return nil, verr
		}
		go h.pollAPI(pollCtx, r)
	}

	if err := h.api.approve(ctx, draft); err != nil {
		return nil, err
	}
	r.approveHost = time.Now()
	h.log.Printf("%s run %d: approved", sc.Name, index)

	expected := time.Duration(float64(max(r.audience["sms"], r.audience["email"]))/(0.9*float64(sc.Cap))) * time.Second
	deadline := sc.Deadline(expected)
	done := make(chan struct{})
	var waitErr error
	go func() {
		defer close(done)
		_, waitErr = h.api.waitStatus(ctx, r.id, deadline, "completed", "failed")
	}()

	var revokedDone, killedDone bool
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
loop:
	for {
		select {
		case <-done:
			break loop
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-tick.C:
		}
		s, ok := r.mon.latest()
		if !ok {
			continue
		}
		progress := float64(s.accepted("sms")+s.accepted("email")) / float64(max(r.audience["sms"]+r.audience["email"], 1))
		if sc.Revoke != nil && !revokedDone && progress >= sc.Revoke.At {
			revokedDone = true
			if r.revoked, err = h.revoke(ctx, r, sc.Revoke); err != nil {
				return nil, fmt.Errorf("withdraw consent: %w", err)
			}
			r.events = append(r.events, chartEvent{At: r.revoked.StartedVM, Label: fmt.Sprintf("consent withdrawn (%d customers)", r.revoked.Customers)})
		}
		if sc.Kill != nil && !killedDone && progress >= sc.Kill.At {
			killedDone = true
			if r.killed, err = h.kill(ctx, r, sc.Kill, progress); err != nil {
				return nil, fmt.Errorf("kill %s: %w", sc.Kill.Service, err)
			}
			r.events = append(r.events,
				chartEvent{At: r.killed.KillIssuedVM, Label: "kill " + sc.Kill.Service},
				chartEvent{At: r.killed.RestartedVM, Label: sc.Kill.Service + " restarted"})
		}
	}
	if waitErr != nil {
		return r, fmt.Errorf("the campaign did not finish: %w", waitErr)
	}

	// Viewers get the final snapshot a moment after the status changes.
	if sc.Viewers > 0 {
		wait := make(chan struct{})
		go func() { viewerWG.Wait(); close(wait) }()
		select {
		case <-wait:
		case <-time.After(45 * time.Second):
			stopViewers()
			<-wait
		}
	}
	if cvWait != nil {
		rep, verr := cvWait()
		if verr != nil {
			return r, fmt.Errorf("the viewers: %w", verr)
		}
		r.containerViewers = rep
	}
	stopPoll()
	r.stopRTT()
	r.nginxLog = h.nginxLog(ctx, r.approveHost.Add(-5*time.Second))
	// One more reading of the system after the end, then stop.
	time.Sleep(3 * time.Second)
	r.after = h.scrape(ctx)
	return r, nil
}

// revocation is the withdrawal of consent made in the middle of a send.
type revocation struct {
	Customers    int
	Head         int
	Random       int
	IDs          []string
	StartedVM    time.Time
	EndedVM      time.Time
	Patched      int
	Failed       int
	Statuses     map[string]int
	TRev         map[string]time.Time // customer|channel -> consents.updated_at
	AllWithdrawn bool
}

func (h *harness) revoke(ctx context.Context, r *campaignRun, spec *revokeSpec) (*revocation, error) {
	rev := &revocation{}
	seen := map[string]bool{}
	var ordered []string
	add := func(ids []string) {
		for _, id := range ids {
			if !seen[id] {
				seen[id] = true
				ordered = append(ordered, id)
			}
		}
	}
	// The messages next in line: what the workers are about to send. These make
	// the withdrawal race the sends, which is the case that can go wrong.
	for _, q := range []string{"send_sms", "send_email"} {
		rows, err := h.stack.query(ctx, "campaign", fmt.Sprintf(`SELECT DISTINCT m.customer_id FROM (
  SELECT args->>'message_id' AS mid FROM river_job
   WHERE kind = 'message.send' AND queue = '%s' AND state = 'available' ORDER BY priority, scheduled_at, id LIMIT %d) j
  JOIN messages m ON m.id = j.mid::uuid`, q, spec.HeadPer))
		if err != nil {
			return nil, err
		}
		add(rows)
	}
	rev.Head = len(ordered)
	wantRandom := max(int(spec.Pct*float64(r.draft.Audience.Total))-rev.Head, 0)
	for _, ch := range channels {
		rows, err := h.stack.query(ctx, "campaign", fmt.Sprintf(`SELECT customer_id FROM messages WHERE campaign_id = '%s' AND channel = '%s' AND state = 'queued' ORDER BY md5(customer_id::text || 'k42') LIMIT %d`,
			r.id, ch, wantRandom/2+1))
		if err != nil {
			return nil, err
		}
		add(rows)
	}
	rev.Customers, rev.Random, rev.IDs = len(ordered), len(ordered)-rev.Head, ordered
	if h.withdrawn == nil {
		h.withdrawn = map[string]bool{}
	}
	for _, id := range ordered {
		h.withdrawn[id] = true
	}
	if rev.Customers == 0 {
		return nil, fmt.Errorf("no customer to withdraw: the queue is empty")
	}

	rep, err := h.tool(ctx, strings.NewReader(strings.Join(ordered, "\n")+"\n"), "backend", "consents", "-crm", "http://crm:8070", "-token", crmToken, "-workers", "16")
	if err != nil {
		return nil, err
	}
	var cr struct {
		Patched    int            `json:"patched"`
		Failed     int            `json:"failed"`
		Statuses   map[string]int `json:"statuses"`
		FirstStart float64        `json:"first_start_epoch_seconds"`
		LastEnd    float64        `json:"last_end_epoch_seconds"`
	}
	if err := json.Unmarshal(rep, &cr); err != nil {
		return nil, fmt.Errorf("decode the consents report: %w: %s", err, rep)
	}
	rev.Patched, rev.Failed, rev.Statuses = cr.Patched, cr.Failed, cr.Statuses
	rev.StartedVM = time.Unix(0, int64(cr.FirstStart*1e9)).UTC()
	rev.EndedVM = time.Unix(0, int64(cr.LastEnd*1e9)).UTC()
	h.log.Printf("%s run %d: consent withdrawn for %d customers (%d head of the queue, %d random) in %s; failures %d",
		r.sc.Name, r.index, rev.Customers, rev.Head, rev.Random, rev.EndedVM.Sub(rev.StartedVM).Round(time.Millisecond), rev.Failed)
	if rev.Failed > 0 {
		return nil, fmt.Errorf("%d consent withdrawals failed: %v", rev.Failed, rev.Statuses)
	}

	// The CRM's own record of when each withdrawal happened.
	rev.TRev = map[string]time.Time{}
	rev.AllWithdrawn = true
	for start := 0; start < len(ordered); start += 500 {
		end := min(start+500, len(ordered))
		quoted := make([]string, 0, end-start)
		for _, id := range ordered[start:end] {
			quoted = append(quoted, "'"+id+"'")
		}
		rows, err := h.stack.copyCSV(ctx, "crm", fmt.Sprintf(`SELECT customer_id, channel, granted, (extract(epoch from updated_at)*1000000)::bigint FROM consents WHERE customer_id IN (%s)`, strings.Join(quoted, ",")))
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			at, perr := micros(row[3])
			if perr != nil {
				return nil, perr
			}
			rev.TRev[row[0]+"|"+row[1]] = at
			if row[2] != "f" {
				rev.AllWithdrawn = false
			}
		}
	}
	return rev, nil
}

// tool runs the container-side binary on one of the project's networks and
// returns its stdout. network is "backend" or "public".
func (h *harness) tool(ctx context.Context, stdin *strings.Reader, network string, args ...string) ([]byte, error) {
	net := "campaign-composer_" + network
	argv := []string{"run", "--rm", "-i", "--network", net, "--ulimit", "nofile=65536:65536",
		"-v", h.toolPath + ":/tool:ro", "--entrypoint", "/tool", "nginx:1.27-alpine"}
	cmd := exec.CommandContext(ctx, "docker", append(argv, args...)...) //nolint:gosec // fixed binary; harness-built arguments
	if stdin != nil {
		cmd.Stdin = stdin
	}
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("tool %s: %w: %s", args[0], err, strings.TrimSpace(errOut.String()))
	}
	return out.Bytes(), nil
}

// killRecord is what a kill did and what was in flight when it happened.
type killRecord struct {
	Service        string
	Progress       float64
	SendingAtKill  int
	RiverRunning   map[string]int
	SendingIDs     []string
	KillIssuedVM   time.Time
	RestartedVM    time.Time
	OutageSeconds  float64
	StartupSeconds float64
}

func (h *harness) kill(ctx context.Context, r *campaignRun, spec *killSpec, progress float64) (*killRecord, error) {
	k := &killRecord{Service: spec.Service, Progress: progress, RiverRunning: map[string]int{}}
	rows, err := h.stack.query(ctx, "campaign", fmt.Sprintf(`SELECT id FROM messages WHERE campaign_id = '%s' AND state = 'sending'`, r.id))
	if err != nil {
		return nil, err
	}
	k.SendingIDs, k.SendingAtKill = rows, len(rows)
	rows, err = h.stack.query(ctx, "campaign", `SELECT queue||'/'||count(*) FROM river_job WHERE kind = 'message.send' AND state = 'running' GROUP BY queue`)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		var q string
		var n int
		if i := strings.LastIndexByte(row, '/'); i > 0 {
			q = row[:i]
			_, _ = fmt.Sscanf(row[i+1:], "%d", &n)
			k.RiverRunning[q] = n
		}
	}

	issued := time.Now()
	k.KillIssuedVM = h.vm(issued)
	if _, err := h.stack.compose(ctx, nil, "kill", "-s", "SIGKILL", spec.Service); err != nil {
		return nil, err
	}
	h.log.Printf("%s run %d: killed %s at %.0f%% (sending %d, river running %v)", r.sc.Name, r.index, spec.Service, progress*100, k.SendingAtKill, k.RiverRunning)
	select {
	case <-time.After(spec.Outage):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	started := time.Now()
	if _, err := h.stack.compose(ctx, nil, "start", spec.Service); err != nil {
		return nil, err
	}
	k.RestartedVM = h.vm(time.Now())
	k.OutageSeconds = started.Sub(issued).Seconds()
	k.StartupSeconds = time.Since(started).Seconds()
	h.log.Printf("%s run %d: %s started again %.1fs after the kill", r.sc.Name, r.index, spec.Service, k.OutageSeconds+k.StartupSeconds)
	return k, nil
}
