//go:build load

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// Tokens of the demo stack (docker-compose.yml defaults).
const (
	smsToken   = "sms_service_demo_token"   //nolint:gosec // the public demo defaults of docker-compose.yml
	emailToken = "email_service_demo_token" //nolint:gosec // the public demo defaults of docker-compose.yml
	crmToken   = "crm_api_demo_token"       //nolint:gosec // the public demo defaults of docker-compose.yml
)

var channels = []string{"sms", "email"}

func providerURL(channel string) string {
	if channel == "sms" {
		return "http://sms-service:8090"
	}
	return "http://email-service:8090"
}

func providerToken(channel string) string {
	if channel == "sms" {
		return smsToken
	}
	return emailToken
}

// provStats is the provider's GET /v1/stats.
type provStats struct {
	Accepted int64 `json:"accepted"`
	Replays  struct {
		Idempotent   int64 `json:"idempotent"`
		AfterAckLost int64 `json:"after_ack_lost"`
	} `json:"replays"`
	Rejected    map[string]int64 `json:"rejected"`
	RateLimited struct {
		Limiter int64 `json:"limiter"`
		Random  int64 `json:"random"`
	} `json:"rate_limited"`
	Faults struct {
		FiveXX  int64 `json:"5xx"`
		AckLost int64 `json:"ack_lost"`
	} `json:"faults"`
	DuplicateRecipients int64 `json:"duplicate_recipients"`
	MaxPerRecipient     int64 `json:"max_per_recipient"`
	MaxInAnySecond      int64 `json:"max_in_any_second"`
}

// providerStats asks a provider for its numbers: for one campaign, or (empty
// campaignID) for the whole channel.
func (h *harness) providerStats(ctx context.Context, channel, campaignID string) (provStats, error) {
	url := providerURL(channel) + "/v1/stats"
	if campaignID != "" {
		url += "?campaign_id=" + campaignID
	}
	b, err := h.stack.httpGet(ctx, url, providerToken(channel))
	if err != nil {
		return provStats{}, err
	}
	var st provStats
	if err := json.Unmarshal(b, &st); err != nil {
		return st, fmt.Errorf("decode %s stats: %w: %.200s", channel, err, b)
	}
	return st, nil
}

// micros is a Postgres timestamp as the harness reads it: epoch microseconds.
func micros(s string) (time.Time, error) {
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse timestamp %q: %w", s, err)
	}
	return time.UnixMicro(v).UTC(), nil
}

type provRow struct {
	Recipient  string
	AcceptedAt time.Time
	AckLost    bool
	Replays    int
}

type appMsg struct {
	ID       string
	Customer string
	Address  string
	State    string
	Code     string
	Attempts int
}

type attemptRow struct {
	MessageID string
	N         int
	Outcome   string
	Status    int
	Code      string
	Started   time.Time
	DurMS     int
}

// campaignData is everything one campaign left behind, read after it ended.
type campaignData struct {
	Status         string
	ApprovedAt     time.Time
	MaterializedAt time.Time
	CompletedAt    time.Time
	Msgs           map[string][]appMsg
	Prov           map[string][]provRow
	Attempts       map[string][]attemptRow
	// Channel* are every row of the channel, whatever campaign tagged it, in
	// the run's time span: S1 is per channel, not per campaign.
	ChannelAccepted map[string][]time.Time
	ChannelAttempts map[string][]time.Time
}

// collect reads one campaign's record from the app's side (campaignID) and from
// the provider's side (providerRef, the tag the provider stored; it differs from
// campaignID only when a negative control points the analysis at the wrong one).
func (h *harness) collect(ctx context.Context, campaignID, providerRef string, from, to time.Time) (*campaignData, error) {
	d := &campaignData{
		Msgs: map[string][]appMsg{}, Prov: map[string][]provRow{}, Attempts: map[string][]attemptRow{},
		ChannelAccepted: map[string][]time.Time{}, ChannelAttempts: map[string][]time.Time{},
	}
	rows, err := h.stack.query(ctx, "campaign", fmt.Sprintf(`SELECT status,
 coalesce((extract(epoch from approved_at)*1000000)::bigint, 0),
 coalesce((extract(epoch from materialized_at)*1000000)::bigint, 0),
 coalesce((extract(epoch from completed_at)*1000000)::bigint, 0)
 FROM campaigns WHERE id = '%s'`, campaignID))
	if err != nil || len(rows) != 1 {
		return nil, problem(err, "read the campaign row (%d rows)", len(rows))
	}
	f := strings.Split(rows[0], "\t")
	d.Status = f[0]
	for i, dst := range []*time.Time{&d.ApprovedAt, &d.MaterializedAt, &d.CompletedAt} {
		v, perr := strconv.ParseInt(f[i+1], 10, 64)
		if perr != nil {
			return nil, fmt.Errorf("parse campaign time %q: %w", f[i+1], perr)
		}
		if v != 0 {
			*dst = time.UnixMicro(v).UTC()
		}
	}

	msgs, err := h.stack.copyCSV(ctx, "campaign", fmt.Sprintf(
		`SELECT channel, id, customer_id, address, state, coalesce(error_code, ''), attempts FROM messages WHERE campaign_id = '%s'`, campaignID))
	if err != nil {
		return nil, err
	}
	for _, r := range msgs {
		n, _ := strconv.Atoi(r[6])
		d.Msgs[r[0]] = append(d.Msgs[r[0]], appMsg{ID: r[1], Customer: r[2], Address: r[3], State: r[4], Code: r[5], Attempts: n})
	}

	att, err := h.stack.copyCSV(ctx, "campaign", fmt.Sprintf(
		`SELECT channel, message_id, attempt, outcome, coalesce(http_status, 0), coalesce(error_code, ''), (extract(epoch from started_at)*1000000)::bigint, duration_ms
		 FROM message_attempts WHERE campaign_id = '%s'`, campaignID))
	if err != nil {
		return nil, err
	}
	for _, r := range att {
		n, _ := strconv.Atoi(r[2])
		st, _ := strconv.Atoi(r[4])
		at, perr := micros(r[6])
		if perr != nil {
			return nil, perr
		}
		dur, _ := strconv.Atoi(r[7])
		d.Attempts[r[0]] = append(d.Attempts[r[0]], attemptRow{MessageID: r[1], N: n, Outcome: r[3], Status: st, Code: r[5], Started: at, DurMS: dur})
	}

	prov, err := h.stack.copyCSV(ctx, "messaging", fmt.Sprintf(
		`SELECT channel, recipient, (extract(epoch from accepted_at)*1000000)::bigint, ack_lost, replay_count FROM provider_messages WHERE campaign_ref = '%s'`, providerRef))
	if err != nil {
		return nil, err
	}
	for _, r := range prov {
		at, perr := micros(r[2])
		if perr != nil {
			return nil, perr
		}
		n, _ := strconv.Atoi(r[4])
		d.Prov[r[0]] = append(d.Prov[r[0]], provRow{Recipient: r[1], AcceptedAt: at, AckLost: r[3] == "t", Replays: n})
	}

	// The channel-wide series in the run's span, tagged or not.
	span := func(col string) string {
		return fmt.Sprintf(`%s >= to_timestamp(%d / 1000000.0) AND %s <= to_timestamp(%d / 1000000.0)`, col, from.UnixMicro(), col, to.UnixMicro())
	}
	ca, err := h.stack.copyCSV(ctx, "messaging", `SELECT channel, (extract(epoch from accepted_at)*1000000)::bigint FROM provider_messages WHERE `+span("accepted_at"))
	if err != nil {
		return nil, err
	}
	for _, r := range ca {
		at, perr := micros(r[1])
		if perr != nil {
			return nil, perr
		}
		d.ChannelAccepted[r[0]] = append(d.ChannelAccepted[r[0]], at)
	}
	cs, err := h.stack.copyCSV(ctx, "campaign", `SELECT channel, (extract(epoch from started_at)*1000000)::bigint FROM message_attempts WHERE `+span("started_at"))
	if err != nil {
		return nil, err
	}
	for _, r := range cs {
		at, perr := micros(r[1])
		if perr != nil {
			return nil, perr
		}
		d.ChannelAttempts[r[0]] = append(d.ChannelAttempts[r[0]], at)
	}
	return d, nil
}

// metrics is a Prometheus text exposition, reduced to the series the harness
// reads: name{labels} -> value.
type metrics map[string]float64

var interesting = []string{
	"pacer_", "sender_", "consent_", "live_", "river_", "go_goroutines", "process_resident_memory_bytes", "process_cpu_seconds_total",
	"mock_", "provider_", "http_requests_total", "callbacks_", "callback_", "reconcil", "completer_", "approval_", "materialize_",
}

func parseMetrics(b []byte) metrics {
	m := metrics{}
	sc := bufio.NewScanner(strings.NewReader(string(b)))
	sc.Buffer(make([]byte, 0, 1<<20), 1<<24)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		keep := false
		for _, p := range interesting {
			if strings.HasPrefix(line, p) {
				keep = true
				break
			}
		}
		if !keep {
			continue
		}
		i := strings.LastIndexByte(line, ' ')
		if i < 0 {
			continue
		}
		v, err := strconv.ParseFloat(line[i+1:], 64)
		if err != nil {
			continue
		}
		m[line[:i]] = v
	}
	return m
}

// scrape reads /metrics of every service (reached on the internal network).
func (h *harness) scrape(ctx context.Context) map[string]metrics {
	targets := map[string]string{
		"worker": "http://worker:8081/metrics", "api": "http://api:8080/metrics",
		"sms-service": "http://sms-service:8090/metrics", "email-service": "http://email-service:8090/metrics", "crm": "http://crm:8070/metrics",
	}
	out := map[string]metrics{}
	for name, url := range targets {
		if name == "worker" && h.workerReplicas > 1 {
			if m, ok := h.scrapeWorkers(ctx); ok {
				out[name] = m
				continue
			}
		}
		if b, err := h.stack.httpGet(ctx, url, ""); err == nil {
			out[name] = parseMetrics(b)
		}
	}
	return out
}

// scrapeWorkers reads /metrics of every worker replica and adds the series up.
// The service name resolves to every replica's address and a plain request
// would reach one of them, so the addresses are asked for first. Counters add
// up to the system's total; the gauges add up to a total too, which is what the
// goroutine and memory series mean here.
func (h *harness) scrapeWorkers(ctx context.Context) (metrics, bool) {
	out, _, err := h.stack.exec(ctx, nil, toolbox, "nslookup", "worker")
	if err != nil {
		return nil, false
	}
	var addrs []string
	seen := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		// busybox: "Address 1: 172.18.0.5 campaign-composer-worker-1.campaign-composer_backend"
		if i := strings.Index(line, "Address"); i >= 0 {
			for _, f := range strings.Fields(line[i:]) {
				if net.ParseIP(f) != nil && !seen[f] && !strings.HasPrefix(f, "127.") {
					seen[f] = true
					addrs = append(addrs, f)
				}
			}
		}
	}
	if len(addrs) < h.workerReplicas {
		h.log.Printf("scrape: %d worker addresses found for %d replicas (%v)", len(addrs), h.workerReplicas, addrs)
	}
	if len(addrs) == 0 {
		return nil, false
	}
	sum := metrics{}
	for _, a := range addrs {
		b, err := h.stack.httpGet(ctx, "http://"+a+":8081/metrics", "")
		if err != nil {
			continue
		}
		for k, v := range parseMetrics(b) {
			sum[k] += v
		}
	}
	return sum, true
}

// diffMetrics is after - before for each series; a series that fell (a process
// restarted) keeps its after value and is listed in reset.
func diffMetrics(before, after metrics) (delta metrics, reset []string) {
	delta = metrics{}
	for k, v := range after {
		b, ok := before[k]
		switch {
		case !ok:
			delta[k] = v
		case v < b:
			delta[k] = v
			reset = append(reset, k)
		default:
			delta[k] = v - b
		}
	}
	return delta, reset
}
