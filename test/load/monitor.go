//go:build load

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// sample is one reading of the system under test. Everything in it comes from
// one SQL statement, so the numbers belong together.
type sample struct {
	VM     float64         `json:"vm"` // the VM's clock, epoch seconds
	States map[string]int  `json:"states"`
	River  map[string]int  `json:"river"`
	Paused map[string]bool `json:"paused"`
	Conns  int             `json:"conns"`
	Active int             `json:"active"`
	// AttemptMax is the highest River attempt of any send job per queue (only
	// read when the run asks for it: it scans the job table).
	AttemptMax map[string]int     `json:"attempt_max"`
	Elapsed    time.Duration      `json:"-"` // how long the reading took
	Host       time.Time          `json:"-"`
	Extra      map[string]float64 `json:"-"`
}

// accepted is how many messages of a channel have been taken by the provider,
// whatever became of them since.
func (s sample) accepted(channel string) int {
	n := 0
	for _, st := range []string{"accepted", "delivered", "undelivered"} {
		n += s.States[channel+"/"+st]
	}
	return n
}

// monitor samples the campaign database while a campaign runs. It keeps the
// latest reading for the run's triggers (a kill at 30% accepted) and every
// reading for the charts.
type monitor struct {
	mu      sync.Mutex
	samples []sample
	err     error
	stop    context.CancelFunc
	done    chan struct{}
}

func samplerSQL(campaignID string, attempts bool) string {
	attemptMax := `'{}'::json`
	if attempts {
		attemptMax = `(SELECT coalesce(json_object_agg(queue, m), '{}'::json) FROM (SELECT queue, max(attempt) AS m FROM river_job WHERE kind = 'message.send' GROUP BY queue) a)`
	}
	return fmt.Sprintf(`SELECT json_build_object(
  'vm', extract(epoch from clock_timestamp()),
  'states', (SELECT coalesce(json_object_agg(k, n), '{}'::json) FROM (SELECT channel||'/'||state AS k, count(*) AS n FROM messages WHERE campaign_id = '%s' GROUP BY 1) s),
  'river', (SELECT coalesce(json_object_agg(k, n), '{}'::json) FROM (SELECT queue||'/'||state AS k, count(*) AS n FROM river_job WHERE kind = 'message.send' AND state IN ('available','running','scheduled','retryable') GROUP BY 1) r),
  'paused', (SELECT coalesce(json_object_agg(channel, paused_until > clock_timestamp()), '{}'::json) FROM channel_throttle),
  'conns', (SELECT count(*) FROM pg_stat_activity WHERE backend_type = 'client backend'),
  'active', (SELECT count(*) FROM pg_stat_activity WHERE backend_type = 'client backend' AND state = 'active'),
  'attempt_max', %s
)`, campaignID, attemptMax)
}

// startMonitor samples every interval until stop is called.
func startMonitor(ctx context.Context, st *stack, campaignID string, interval time.Duration, attempts bool) (*monitor, error) {
	ctx, cancel := context.WithCancel(ctx)
	sess, err := st.openSession(ctx, "campaign")
	if err != nil {
		cancel()
		return nil, err
	}
	m := &monitor{stop: cancel, done: make(chan struct{})}
	sql := samplerSQL(campaignID, attempts)
	go func() {
		defer close(m.done)
		defer sess.close()
		tick := time.NewTicker(interval)
		defer tick.Stop()
		for {
			began := time.Now()
			rows, err := sess.query(ctx, sql)
			if err == nil && len(rows) == 1 {
				var s sample
				if jerr := json.Unmarshal([]byte(rows[0]), &s); jerr == nil {
					s.Host, s.Elapsed = began, time.Since(began)
					m.mu.Lock()
					m.samples = append(m.samples, s)
					m.mu.Unlock()
				} else {
					m.fail(jerr)
				}
			} else if err != nil && ctx.Err() == nil {
				m.fail(err)
			}
			select {
			case <-tick.C:
			case <-ctx.Done():
				return
			}
		}
	}()
	return m, nil
}

func (m *monitor) fail(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err == nil {
		m.err = err
	}
}

// latest is the newest reading, and whether there is one.
func (m *monitor) latest() (sample, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.samples) == 0 {
		return sample{}, false
	}
	return m.samples[len(m.samples)-1], true
}

// finish stops the sampler and returns every reading.
func (m *monitor) finish() ([]sample, error) {
	m.stop()
	<-m.done
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]sample(nil), m.samples...), m.err
}

// hostSample is one `docker stats` and load-average reading of the machine:
// this project's containers and, for honesty about the noise, the CPU of the
// other project's containers sharing the Docker VM.
type hostSample struct {
	At       time.Time          `json:"at"`
	Load1    float64            `json:"load1"`
	Load5    float64            `json:"load5"`
	CPU      map[string]float64 `json:"cpu_percent"`
	MemMiB   map[string]float64 `json:"mem_mib"`
	OtherCPU float64            `json:"other_projects_cpu_percent"`
}

func readLoad(ctx context.Context) (l1, l5 float64) {
	out, err := exec.CommandContext(ctx, "sysctl", "-n", "vm.loadavg").Output()
	if err != nil {
		return 0, 0
	}
	f := strings.Fields(strings.Trim(string(out), "{} \n"))
	if len(f) >= 2 {
		l1, _ = strconv.ParseFloat(f[0], 64)
		l5, _ = strconv.ParseFloat(f[1], 64)
	}
	return l1, l5
}

// readStats runs `docker stats --no-stream` (read-only). Containers of this
// project are those named campaign-composer-*; the rest is somebody else's and
// only its CPU total is kept.
func readStats(ctx context.Context) (hostSample, error) {
	out, err := exec.CommandContext(ctx, "docker", "stats", "--no-stream", "--format", "{{.Name}}\t{{.CPUPerc}}\t{{.MemUsage}}").Output()
	if err != nil {
		return hostSample{}, fmt.Errorf("docker stats: %w", err)
	}
	h := hostSample{At: time.Now(), CPU: map[string]float64{}, MemMiB: map[string]float64{}}
	h.Load1, h.Load5 = readLoad(ctx)
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Split(line, "\t")
		if len(f) != 3 {
			continue
		}
		cpu, _ := strconv.ParseFloat(strings.TrimSuffix(f[1], "%"), 64)
		if name, ok := strings.CutPrefix(f[0], "campaign-composer-"); ok && !strings.HasPrefix(f[0], "campaign-composer-test-") {
			h.CPU[strings.TrimSuffix(name, "-1")] = cpu
			h.MemMiB[strings.TrimSuffix(name, "-1")] = parseMiB(strings.Fields(f[2])[0])
		} else {
			h.OtherCPU += cpu
		}
	}
	return h, nil
}

func parseMiB(s string) float64 {
	mult := 1.0
	switch {
	case strings.HasSuffix(s, "GiB"):
		mult, s = 1024, strings.TrimSuffix(s, "GiB")
	case strings.HasSuffix(s, "MiB"):
		s = strings.TrimSuffix(s, "MiB")
	case strings.HasSuffix(s, "KiB"):
		mult, s = 1.0/1024, strings.TrimSuffix(s, "KiB")
	}
	v, _ := strconv.ParseFloat(s, 64)
	return v * mult
}

// hostMonitor samples the machine every interval.
type hostMonitor struct {
	mu      sync.Mutex
	samples []hostSample
	stop    context.CancelFunc
	done    chan struct{}
}

func startHostMonitor(ctx context.Context, interval time.Duration) *hostMonitor {
	ctx, cancel := context.WithCancel(ctx)
	h := &hostMonitor{stop: cancel, done: make(chan struct{})}
	go func() {
		defer close(h.done)
		for {
			if s, err := readStats(ctx); err == nil {
				h.mu.Lock()
				h.samples = append(h.samples, s)
				h.mu.Unlock()
			}
			select {
			case <-time.After(interval):
			case <-ctx.Done():
				return
			}
		}
	}()
	return h
}

func (h *hostMonitor) finish() []hostSample {
	h.stop()
	<-h.done
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]hostSample(nil), h.samples...)
}
