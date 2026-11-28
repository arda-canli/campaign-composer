//go:build load

package main

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"sync"
	"time"

	"github.com/arda-canli/campaign-composer/test/load/measure"
)

// rttReport is the round trip of the pacer's second look at the clock, as a
// probe measured it while the run was under load.
type rttReport struct {
	Samples int     `json:"samples"`
	P50MS   float64 `json:"p50_ms"`
	P95MS   float64 `json:"p95_ms"`
	P99MS   float64 `json:"p99_ms"`
	MaxMS   float64 `json:"max_ms"`
	How     string  `json:"how"`
}

// Duration is the p99 as a duration; the bound is derived from it.
func (r rttReport) P99() time.Duration { return time.Duration(r.P99MS * float64(time.Millisecond)) }

// MaxRTT is the worst sample as a duration.
func (r rttReport) Max() time.Duration { return time.Duration(r.MaxMS * float64(time.Millisecond)) }

// rttProbe measures what pacer.readState costs on the real network while the
// campaign runs. The pacer's second look is `stateSQL` through a pgx pool on the
// worker; the probe runs the same statement with pgbench, from a throwaway
// container on the backend network (so the request crosses the bridge as the
// worker's does), at 25 a second in bursts of 10 s, and keeps pgbench's own
// per-transaction times.
type rttProbe struct {
	mu      sync.Mutex
	samples []float64 // ms
	stop    chan struct{}
	done    chan struct{}
	err     error
}

// The statement is pacer.stateSQL with the channel filled in.
const rttSQL = `WITH clk AS (SELECT clock_timestamp() AS t) SELECT GREATEST(c.paused_until, clk.t), GREATEST(c.next_slot, clk.t), clk.t FROM channel_throttle c, clk WHERE c.channel = 'sms';`

func startRTTProbe(ctx context.Context, log func(string, ...any)) *rttProbe {
	p := &rttProbe{stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(p.done)
		for {
			select {
			case <-p.stop:
				return
			case <-ctx.Done():
				return
			default:
			}
			// A burst always runs to its end: killing the client would leave the
			// container on the network and make the next `down` fail.
			out, err := runPgbenchBurst(context.WithoutCancel(ctx), 10)
			if err != nil {
				p.mu.Lock()
				if p.err == nil {
					p.err = err
				}
				p.mu.Unlock()
				log("rtt probe: %v", err)
				select {
				case <-time.After(2 * time.Second):
				case <-p.stop:
					return
				}
				continue
			}
			ms, perr := measure.ParsePgbenchLog(bytes.NewReader(out))
			p.mu.Lock()
			if perr != nil && p.err == nil {
				p.err = perr
			}
			p.samples = append(p.samples, ms...)
			p.mu.Unlock()
		}
	}()
	return p
}

func runPgbenchBurst(ctx context.Context, seconds int) ([]byte, error) {
	script := fmt.Sprintf(`printf '%%s\n' "%s" > /tmp/rtt.sql && pgbench -h postgres -U postgres -d campaign -n -f /tmp/rtt.sql -c 1 -j 1 -R 25 -T %d -l --log-prefix=/tmp/rtt >/dev/null 2>&1; cat /tmp/rtt.[0-9]*`, rttSQL, seconds)
	cmd := exec.CommandContext(ctx, "docker", "run", "--rm", "--network", "campaign-composer_backend", "-e", "PGPASSWORD=postgres_demo", //nolint:gosec // fixed image and arguments
		"--entrypoint", "sh", "postgres:18-alpine", "-c", script)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("pgbench burst: %w: %s", err, errOut.String())
	}
	return out.Bytes(), nil
}

// finish lets the current burst end, and summarises what was measured.
func (p *rttProbe) finish() rttReport {
	close(p.stop)
	<-p.done
	p.mu.Lock()
	defer p.mu.Unlock()
	rep := rttReport{Samples: len(p.samples), How: "pgbench, the pacer's stateSQL on channel_throttle, 25/s in 10 s bursts, from a throwaway container on the backend network, over the whole run"}
	if len(p.samples) > 0 {
		rep.P50MS, rep.P95MS, rep.P99MS = measure.Percentile(p.samples, 50), measure.Percentile(p.samples, 95), measure.Percentile(p.samples, 99)
		rep.MaxMS = measure.Summarize(p.samples).Max
	}
	if p.err != nil {
		rep.How += fmt.Sprintf(" (a burst failed: %v)", p.err)
	}
	return rep
}
