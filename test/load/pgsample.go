//go:build load

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/arda-canli/campaign-composer/test/load/measure"
)

// pgSample is one reading of what Postgres is doing, taken every second while a
// scaling run is on: the commits of the two databases (a cumulative count), who
// is waiting for what, and how much the WAL has been written and flushed. All of
// it comes from one statement, so the numbers belong together.
type pgSample struct {
	VM      float64            `json:"vm"` // the VM's clock, epoch seconds
	Commits map[string]float64 `json:"commits"`
	// Waits counts the active backends of each database by what they wait for:
	// "campaign|Lock:transactionid", "messaging|IO:WalSync", "campaign|cpu" (no
	// wait event: running).
	Waits map[string]int `json:"waits"`
	// Pacer is the active backends running a statement on channel_throttle, and
	// PacerLock those of them waiting for a lock: the row the pacer serialises on.
	Pacer      int     `json:"pacer"`
	PacerLock  int     `json:"pacer_lock"`
	Ungranted  int     `json:"ungranted_locks"`
	Conns      int     `json:"conns"`
	Active     int     `json:"active"`
	IdleInTx   int     `json:"idle_in_transaction"`
	WALBytes   float64 `json:"wal_bytes"`
	WALFsyncs  float64 `json:"wal_fsyncs"`
	WALFsyncMS float64 `json:"wal_fsync_ms"`
}

const pgSampleSQL = `SELECT json_build_object(
 'vm', extract(epoch from clock_timestamp()),
 'commits', (SELECT coalesce(json_object_agg(datname, xact_commit), '{}'::json) FROM pg_stat_database WHERE datname IN ('campaign','messaging')),
 'waits', (SELECT coalesce(json_object_agg(k, n), '{}'::json) FROM (
    SELECT datname || '|' || coalesce(wait_event_type || ':' || wait_event, 'cpu') AS k, count(*) AS n
      FROM pg_stat_activity
     WHERE backend_type = 'client backend' AND state = 'active' AND pid <> pg_backend_pid() AND datname IN ('campaign','messaging')
     GROUP BY 1) w),
 'pacer', (SELECT count(*) FROM pg_stat_activity WHERE backend_type = 'client backend' AND state = 'active' AND pid <> pg_backend_pid() AND query LIKE '%channel_throttle%'),
 'pacer_lock', (SELECT count(*) FROM pg_stat_activity WHERE backend_type = 'client backend' AND state = 'active' AND pid <> pg_backend_pid() AND query LIKE '%channel_throttle%' AND wait_event_type = 'Lock'),
 'ungranted_locks', (SELECT count(*) FROM pg_locks WHERE NOT granted),
 'conns', (SELECT count(*) FROM pg_stat_activity WHERE backend_type = 'client backend'),
 'active', (SELECT count(*) FROM pg_stat_activity WHERE backend_type = 'client backend' AND state = 'active' AND pid <> pg_backend_pid()),
 'idle_in_transaction', (SELECT count(*) FROM pg_stat_activity WHERE backend_type = 'client backend' AND state = 'idle in transaction'),
 'wal_bytes', (SELECT wal_bytes FROM pg_stat_wal),
 'wal_fsyncs', (SELECT coalesce(sum(fsyncs), 0) FROM pg_stat_io WHERE object = 'wal' AND context = 'normal'),
 'wal_fsync_ms', (SELECT coalesce(sum(fsync_time), 0) FROM pg_stat_io WHERE object = 'wal' AND context = 'normal')
)`

// pgSampler reads pgSampleSQL every second on one long-lived psql session, so
// the sampler itself costs one cheap statement a second and no new connection.
type pgSampler struct {
	mu      sync.Mutex
	samples []pgSample
	err     error
	stop    context.CancelFunc
	done    chan struct{}
}

func startPGSampler(ctx context.Context, st *stack, every time.Duration) (*pgSampler, error) {
	ctx, cancel := context.WithCancel(ctx)
	sess, err := st.openSession(ctx, "postgres")
	if err != nil {
		cancel()
		return nil, err
	}
	p := &pgSampler{stop: cancel, done: make(chan struct{})}
	go func() {
		defer close(p.done)
		defer sess.close()
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			rows, err := sess.query(ctx, pgSampleSQL)
			switch {
			case err != nil && ctx.Err() == nil:
				p.fail(err)
			case err == nil && len(rows) == 1:
				var s pgSample
				if jerr := json.Unmarshal([]byte(rows[0]), &s); jerr != nil {
					p.fail(jerr)
				} else {
					p.mu.Lock()
					p.samples = append(p.samples, s)
					p.mu.Unlock()
				}
			}
			select {
			case <-tick.C:
			case <-ctx.Done():
				return
			}
		}
	}()
	return p, nil
}

func (p *pgSampler) fail(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err == nil {
		p.err = err
	}
}

func (p *pgSampler) finish() ([]pgSample, error) {
	p.stop()
	<-p.done
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]pgSample(nil), p.samples...), p.err
}

// at is a sample's time on the VM's clock.
func (s pgSample) at() time.Time { return time.Unix(0, int64(s.VM*1e9)).UTC() }

// points turns one field of the samples into a series for measure's helpers.
func pgPoints(samples []pgSample, field func(pgSample) float64) []measure.Point {
	out := make([]measure.Point, 0, len(samples))
	for _, s := range samples {
		out = append(out, measure.Point{At: s.at(), V: field(s)})
	}
	return out
}

// pgWaitProfile is the mean number of active backends per wait kind between
// from and to, largest first, keeping only kinds that average at least atLeast.
func pgWaitProfile(samples []pgSample, from, to time.Time, atLeast float64) []waitShare {
	var in []map[string]int
	for _, s := range samples {
		if !s.at().Before(from) && !s.at().After(to) {
			in = append(in, s.Waits)
		}
	}
	var out []waitShare
	for k, v := range measure.MeanWaits(in) {
		if v >= atLeast {
			out = append(out, waitShare{Wait: k, MeanBackends: v})
		}
	}
	// Largest first; the name breaks ties so the output is stable.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && (out[j].MeanBackends > out[j-1].MeanBackends || (out[j].MeanBackends == out[j-1].MeanBackends && out[j].Wait < out[j-1].Wait)); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

type waitShare struct {
	Wait         string  `json:"wait"`
	MeanBackends float64 `json:"mean_active_backends"`
}

// pgssRow is one line of pg_stat_statements.
type pgssRow struct {
	Database  string  `json:"database"`
	Kind      string  `json:"kind"`
	Calls     int64   `json:"calls"`
	TotalMS   float64 `json:"total_exec_ms"`
	MeanMS    float64 `json:"mean_exec_ms"`
	StddevMS  float64 `json:"stddev_exec_ms"`
	Rows      int64   `json:"rows"`
	WALBytes  int64   `json:"wal_bytes"`
	SharedHit int64   `json:"shared_blks_hit"`
	Query     string  `json:"query"`
}

// pgssReset starts a fresh count for the next run.
func (h *harness) pgssReset(ctx context.Context) error {
	_, err := h.stack.query(ctx, "postgres", "SELECT pg_stat_statements_reset()")
	return err
}

// pgssTop reads the statements that took the most time since the last reset.
func (h *harness) pgssTop(ctx context.Context, limit int) ([]pgssRow, error) {
	rows, err := h.stack.copyCSV(ctx, "postgres", fmt.Sprintf(`SELECT d.datname, s.calls, s.total_exec_time, s.mean_exec_time, s.stddev_exec_time, s.rows, s.wal_bytes, s.shared_blks_hit,
 left(regexp_replace(s.query, '\s+', ' ', 'g'), 600)
 FROM pg_stat_statements s JOIN pg_database d ON d.oid = s.dbid
 WHERE d.datname IN ('campaign', 'messaging')
 ORDER BY s.total_exec_time DESC LIMIT %d`, limit))
	if err != nil {
		return nil, err
	}
	var out []pgssRow
	for _, r := range rows {
		if len(r) < 9 {
			continue
		}
		calls, _ := strconv.ParseInt(r[1], 10, 64)
		total, _ := strconv.ParseFloat(r[2], 64)
		mean, _ := strconv.ParseFloat(r[3], 64)
		sd, _ := strconv.ParseFloat(r[4], 64)
		nrows, _ := strconv.ParseInt(r[5], 10, 64)
		wal, _ := strconv.ParseInt(r[6], 10, 64)
		hit, _ := strconv.ParseInt(r[7], 10, 64)
		out = append(out, pgssRow{
			Database: r[0], Kind: measure.ClassifyStatement(r[8]), Calls: calls, TotalMS: total, MeanMS: mean, StddevMS: sd,
			Rows: nrows, WALBytes: wal, SharedHit: hit, Query: shorten(r[8], 160),
		})
	}
	return out, nil
}

func shorten(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
