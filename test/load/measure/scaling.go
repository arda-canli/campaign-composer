package measure

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// StepStat is one step of an open-loop ramp as the generator saw it.
type StepStat struct {
	Rate    float64 // offered requests per second
	Seconds float64 // how long the step lasted
	Started int64   // requests the generator started
	OK      int64   // 2xx, first time
	// Replayed is a 2xx the service marked as a replay of an earlier key.
	Replayed    int64
	Limited     int64 // 429
	Unavailable int64 // 5xx
	Other       int64 // any other status
	Failed      int64 // no HTTP answer at all
	// Dropped is an arrival the generator could not start for lack of a free
	// virtual user: the generator, not the service, was the limit.
	Dropped       int64
	P50, P95, P99 float64 // milliseconds, every answered request of the step
}

// Served is the requests answered with success.
func (s StepStat) Served() int64 { return s.OK + s.Replayed }

// Errors is the requests that did not end in success.
func (s StepStat) Errors() int64 { return s.Limited + s.Unavailable + s.Other + s.Failed }

// ErrorRate is Errors over Started. A step that started nothing has a rate of
// 1, so that an empty step can never pass for a clean one.
func (s StepStat) ErrorRate() float64 {
	if s.Started <= 0 {
		return 1
	}
	return float64(s.Errors()) / float64(s.Started)
}

// AchievedPerSecond is Served over the step's length.
func (s StepStat) AchievedPerSecond() float64 {
	if s.Seconds <= 0 {
		return 0
	}
	return float64(s.Served()) / s.Seconds
}

// SLO is what a step must meet to count as sustained.
type SLO struct {
	P99MS        float64 // the 99th percentile latency, ms
	MaxErrorRate float64 // share of started requests that may fail
	MinAchieved  float64 // share of the offered rate that must be served
}

// Broken lists how s misses the SLO; empty when it meets it. Dropped arrivals
// are reported on their own: they say the generator ran out of virtual users,
// so the step measures the generator as much as the service.
func (o SLO) Broken(s StepStat) []string {
	var why []string
	if s.P99 > o.P99MS {
		why = append(why, fmt.Sprintf("p99 %.1f ms over %.0f ms", s.P99, o.P99MS))
	}
	if r := s.ErrorRate(); r > o.MaxErrorRate {
		why = append(why, fmt.Sprintf("error rate %.3f%% over %.3f%%", r*100, o.MaxErrorRate*100))
	}
	if got := s.AchievedPerSecond(); got < o.MinAchieved*s.Rate {
		why = append(why, fmt.Sprintf("achieved %.0f/s of %.0f/s offered, under %.0f%%", got, s.Rate, o.MinAchieved*100))
	}
	// Dropped arrivals are held to the same allowance as errors: a few that
	// found no free virtual user at an instant are noise, a share above it is a
	// step the generator could not offer.
	if s.Dropped > 0 && float64(s.Dropped) > o.MaxErrorRate*float64(s.Started+s.Dropped) {
		why = append(why, fmt.Sprintf("generator: %d of %d arrivals dropped for lack of a free virtual user", s.Dropped, s.Started+s.Dropped))
	}
	return why
}

// FirstBreak is the first step that misses the SLO and why; -1 when none does.
func FirstBreak(steps []StepStat, slo SLO) (int, []string) {
	for i, s := range steps {
		if why := slo.Broken(s); len(why) > 0 {
			return i, why
		}
	}
	return -1, nil
}

// Sizing is one coherent configuration of the send path for a rate.
type Sizing struct {
	WorkersPerQueue int // per replica
	DBMaxConns      int // the worker's pool, per replica
	DBMinConns      int
	PGMaxConns      int // the Postgres setting that holds every pool
}

const (
	minWorkersPerQueue = 32
	// A worker sleeps until its slot, which is up to a horizon ahead, and then
	// runs for the job time: it is busy for horizon + job time per message, so
	// a channel at cap messages a second needs cap x (horizon + job) workers in
	// flight. 30% on top covers the jobs that snooze and come back.
	workerSlackPercent = 130
	maxPoolPerReplica  = 300
	warmConns          = 64
	// The other holders of Postgres connections: the api (40), the crm (10),
	// the harness's samplers and probes (40), and each messaging service's pool.
	apiConns, crmConns, harnessConns = 40, 10, 40
)

// Size derives the configuration for a per-channel cap: workers per queue from
// the formula above, split across the replicas; a pool of 2.5 connections per
// worker of one queue (both queues, a quarter spare), at most 300 per replica;
// and Postgres's max_connections as the sum of every holder, rounded up to 50,
// never below the product's 300.
func Size(perChannelCap int, horizon, jobTime time.Duration, replicas, providerPool int) Sizing {
	replicas = max(replicas, 1)
	// Integer arithmetic: floating point turns 390 into 390.00000000000006 and
	// the ceiling into 391.
	busy := (horizon + jobTime).Microseconds()
	total := ceilDiv(int64(perChannelCap)*busy*workerSlackPercent, 100*int64(time.Second/time.Microsecond))
	return SizePools(max(int(ceilDiv(total, int64(replicas))), minWorkersPerQueue), replicas, providerPool)
}

// SizePools is the rest of Size for a given number of workers per queue per
// replica: the pool, its warm connections and Postgres's max_connections.
func SizePools(workersPerQueue, replicas, providerPool int) Sizing {
	replicas = max(replicas, 1)
	pool := min(int(ceilDiv(int64(workersPerQueue)*5, 2)), maxPoolPerReplica)
	holders := replicas*pool + apiConns + 2*providerPool + crmConns + harnessConns
	return Sizing{
		WorkersPerQueue: workersPerQueue,
		DBMaxConns:      pool,
		DBMinConns:      min(warmConns, pool),
		PGMaxConns:      max(int(ceilDiv(int64(holders), 50))*50, 300),
	}
}

func ceilDiv(a, b int64) int64 { return (a + b - 1) / b }

// Point is one reading of a series.
type Point struct {
	At time.Time
	V  float64
}

// ValueAt is the series' value at t, interpolated between its neighbours and
// clamped to the first and last reading outside the series. NaN for no series:
// a zero would read as a measurement. The series must be in time order.
func ValueAt(ps []Point, t time.Time) float64 {
	if len(ps) == 0 {
		return math.NaN()
	}
	if !t.After(ps[0].At) {
		return ps[0].V
	}
	last := ps[len(ps)-1]
	if !t.Before(last.At) {
		return last.V
	}
	i, _ := slices.BinarySearchFunc(ps, t, func(p Point, t time.Time) int { return p.At.Compare(t) })
	a, b := ps[i-1], ps[i]
	if !b.At.After(a.At) {
		return b.V
	}
	frac := float64(t.Sub(a.At)) / float64(b.At.Sub(a.At))
	return a.V + (b.V-a.V)*frac
}

// DeltaBetween is how much a cumulative counter grew between from and to; zero
// for a reversed window.
func DeltaBetween(ps []Point, from, to time.Time) float64 {
	if !to.After(from) {
		return 0
	}
	return ValueAt(ps, to) - ValueAt(ps, from)
}

func within(ps []Point, from, to time.Time) []float64 {
	var out []float64
	for _, p := range ps {
		if !p.At.Before(from) && !p.At.After(to) {
			out = append(out, p.V)
		}
	}
	return out
}

// MeanBetween is the mean of the readings taken in [from, to] and how many
// there were; NaN and 0 when there is none.
func MeanBetween(ps []Point, from, to time.Time) (float64, int) {
	vals := within(ps, from, to)
	if len(vals) == 0 {
		return math.NaN(), 0
	}
	sum := 0.0
	for _, v := range vals {
		sum += v
	}
	return sum / float64(len(vals)), len(vals)
}

// MaxBetween is the largest reading taken in [from, to]; NaN when there is none.
func MaxBetween(ps []Point, from, to time.Time) float64 {
	vals := within(ps, from, to)
	if len(vals) == 0 {
		return math.NaN()
	}
	return slices.Max(vals)
}

// SustainedRate is the rate of events between their loPct-th and hiPct-th
// percentile in time: the plateau of a send without the ramp at either end. It
// does not reorder ts. Fewer than two distinct instants give zero.
func SustainedRate(ts []time.Time, loPct, hiPct float64) float64 {
	if len(ts) < 2 {
		return 0
	}
	sorted := slices.Clone(ts)
	slices.SortFunc(sorted, func(a, b time.Time) int { return a.Compare(b) })
	at := func(p float64) int {
		return min(max(int(math.Round(p/100*float64(len(sorted)-1))), 0), len(sorted)-1)
	}
	lo, hi := at(loPct), at(hiPct)
	span := sorted[hi].Sub(sorted[lo]).Seconds()
	if hi <= lo || span <= 0 {
		return 0
	}
	return float64(hi-lo) / span
}

// MeanWaits is, per wait kind, the mean number of backends found in it per
// sample (a sample without the kind counts as zero in it).
func MeanWaits(samples []map[string]int) map[string]float64 {
	out := map[string]float64{}
	if len(samples) == 0 {
		return out
	}
	for _, s := range samples {
		for k, n := range s {
			out[k] += float64(n)
		}
	}
	for k := range out {
		out[k] /= float64(len(samples))
	}
	return out
}

// Bucket is one cumulative histogram bucket (Prometheus's le and its count).
type Bucket struct{ Le, Count float64 }

// BucketQuantile is the upper bound of the bucket in which the q-th quantile
// (0..1) falls: an upper estimate, like Prometheus's without interpolation.
// +Inf when it falls past the last finite bucket (a finite number would
// understate it); NaN for an empty histogram.
func BucketQuantile(buckets []Bucket, q float64) float64 {
	if len(buckets) == 0 {
		return math.NaN()
	}
	sorted := slices.Clone(buckets)
	slices.SortFunc(sorted, func(a, b Bucket) int {
		switch {
		case a.Le < b.Le:
			return -1
		case a.Le > b.Le:
			return 1
		}
		return 0
	})
	total := sorted[len(sorted)-1].Count
	if total <= 0 {
		return math.NaN()
	}
	for _, b := range sorted {
		if b.Count >= q*total {
			return b.Le
		}
	}
	return math.Inf(1)
}

// K6Step is one step of the k6 summary the load script prints.
type K6Step struct {
	Rate         float64 `json:"rate"`
	Started      int64   `json:"started"`
	OK           int64   `json:"ok"`
	Replayed     int64   `json:"replayed"`
	ReplayMissed int64   `json:"replay_missed"`
	HTTP429      int64   `json:"http429"`
	HTTP5xx      int64   `json:"http5xx"`
	Other        int64   `json:"other"`
	Failed       int64   `json:"failed"`
	Dropped      int64   `json:"dropped"`
	First        K6Trend `json:"first_ms"`
	Replay       K6Trend `json:"replay_ms"`
	All          K6Trend `json:"all_ms"`
	FirstStartMS float64 `json:"first_start_ms"`
	LastStartMS  float64 `json:"last_start_ms"`
}

// K6Trend is a latency distribution in milliseconds.
type K6Trend struct {
	Count float64 `json:"count"`
	Min   float64 `json:"min"`
	P50   float64 `json:"p50"`
	P90   float64 `json:"p90"`
	P95   float64 `json:"p95"`
	P99   float64 `json:"p99"`
	P999  float64 `json:"p999"`
	Max   float64 `json:"max"`
	Avg   float64 `json:"avg"`
}

// K6Summary is what the script printed.
type K6Summary struct {
	Seconds float64           `json:"seconds"`
	Offsets []int             `json:"offsets"`
	Steps   map[string]K6Step `json:"steps"`
}

const (
	k6Begin = "@@R1-SUMMARY@@"
	k6End   = "@@END@@"
)

// ParseK6Summary finds the summary in k6's standard output, which also carries
// its banner and progress lines around it. A missing or empty summary is an
// error: a run that printed nothing must not read as a run that went well.
func ParseK6Summary(out []byte) (K6Summary, error) {
	start := bytes.Index(out, []byte(k6Begin))
	end := bytes.Index(out, []byte(k6End))
	if start < 0 || end < 0 || end < start {
		return K6Summary{}, errors.New("k6 printed no summary between its markers (did the script fail to start?)")
	}
	var s K6Summary
	if err := json.Unmarshal(out[start+len(k6Begin):end], &s); err != nil {
		return K6Summary{}, fmt.Errorf("decode k6's summary: %w", err)
	}
	if len(s.Steps) == 0 {
		return K6Summary{}, errors.New("k6's summary has no steps")
	}
	if s.Seconds <= 0 {
		return K6Summary{}, errors.New("k6's summary does not say how long a step lasted")
	}
	return s, nil
}

// Stats turns the summary into the ramp's steps, in the order of rates.
func (s K6Summary) Stats(rates []int) ([]StepStat, error) {
	out := make([]StepStat, 0, len(rates))
	for _, r := range rates {
		k, ok := s.Steps[strconv.Itoa(r)]
		if !ok {
			return nil, fmt.Errorf("k6's summary has no step at %d/s", r)
		}
		out = append(out, StepStat{
			Rate: float64(r), Seconds: s.Seconds, Started: k.Started, OK: k.OK, Replayed: k.Replayed,
			Limited: k.HTTP429, Unavailable: k.HTTP5xx, Other: k.Other, Failed: k.Failed, Dropped: k.Dropped,
			P50: k.All.P50, P95: k.All.P95, P99: k.All.P99,
		})
	}
	return out, nil
}

// ClassifyStatement names the statements of the send path that the scaling
// runs isolate in pg_stat_statements: the pacer's slot reservation (the hot
// row), the state change with its attempt row (D-020), and the provider's
// accept path. Anything else is "other".
func ClassifyStatement(query string) string {
	has := func(sub string) bool { return strings.Contains(query, sub) }
	switch {
	case has("UPDATE channel_throttle") && has("paused_until = GREATEST(paused_until"):
		return "pacer.pause"
	case has("UPDATE channel_throttle"):
		return "pacer.acquire"
	case has("channel_throttle"):
		return "pacer.state"
	case has("INSERT INTO message_attempts"):
		return "message.transition+attempt"
	case has("INSERT INTO provider_messages"):
		return "provider.insert"
	case has("SELECT EXISTS") && has("provider_messages"):
		return "provider.haskey"
	case has("UPDATE provider_messages SET replay_count"):
		return "provider.replay"
	case has("FROM provider_messages WHERE channel = $1 AND idempotency_key"):
		return "provider.read"
	case has("river_"):
		return "river"
	}
	return "other"
}
