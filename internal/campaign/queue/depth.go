package queue

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Depth is how many jobs of one queue are waiting or running. Finished jobs
// (completed, discarded, cancelled) are history and are not counted.
type Depth struct {
	Name string
	// Available jobs are ready to be worked; Running ones are being worked;
	// Retryable ones failed and wait for their next attempt; Scheduled ones
	// are not due yet.
	Available, Running, Retryable, Scheduled int
}

// depthQueues are the queues reported, in the order the status screen lists
// them: the two send queues, then the one materialise jobs run on.
var depthQueues = []string{QueueSMS, QueueEmail, QueueDefault}

// depthSQL counts the live jobs of the given queues in one pass. Measured at
// 100,000 jobs, most of them live: 22 ms, a parallel scan of the table, which is
// the right plan when nine in ten rows match; River's own index on (state,
// queue, ...) serves it when the live jobs are a small share. The depth is read
// on the status screen's poll, not on any send path.
const depthSQL = `
	SELECT queue,
	       count(*) FILTER (WHERE state = 'available'),
	       count(*) FILTER (WHERE state = 'running'),
	       count(*) FILTER (WHERE state = 'retryable'),
	       count(*) FILTER (WHERE state = 'scheduled')
	  FROM river_job
	 WHERE queue = ANY($1) AND state IN ('available', 'running', 'retryable', 'scheduled')
	 GROUP BY queue`

// DepthReader reads the queues' depth. This package owns River, so nothing else
// reads its tables.
type DepthReader struct{ pool *pgxpool.Pool }

// NewDepthReader returns a reader of the queues in pool's database.
func NewDepthReader(pool *pgxpool.Pool) *DepthReader { return &DepthReader{pool: pool} }

// Depths returns the depth of send_sms, send_email and default, in that order,
// each listed even when empty.
func (r *DepthReader) Depths(ctx context.Context) ([]Depth, error) {
	rows, err := r.pool.Query(ctx, depthSQL, depthQueues)
	if err != nil {
		return nil, fmt.Errorf("queue: count jobs: %w", err)
	}
	defer rows.Close()

	byName := make(map[string]Depth, len(depthQueues))
	for rows.Next() {
		var d Depth
		if err := rows.Scan(&d.Name, &d.Available, &d.Running, &d.Retryable, &d.Scheduled); err != nil {
			return nil, fmt.Errorf("queue: count jobs: %w", err)
		}
		byName[d.Name] = d
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("queue: count jobs: %w", err)
	}
	out := make([]Depth, len(depthQueues))
	for i, name := range depthQueues {
		out[i] = Depth{Name: name}
		if d, ok := byName[name]; ok {
			out[i] = d
		}
	}
	return out, nil
}
