package pacer

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
)

// State is what one channel's throttle row says right now.
type State struct {
	Channel domain.Channel
	// Paused is true while a 429's pause is still ahead.
	Paused bool
	// PausedUntil is when the pause ends; nil unless Paused.
	PausedUntil *time.Time
	// ReservedAhead is how far past now the slots already handed out reach: the
	// work that is spoken for. Zero when the bookings are all in the past.
	ReservedAhead time.Duration
}

// stateAllSQL reads every throttle row against one reading of the database's
// clock, like the pacer's own statements: a worker host whose clock is wrong
// changes nothing. Both columns start at -infinity ("no constraint"), which is
// why next_slot is raised to the clock before the difference is taken, and why
// the pause end is only read when it is ahead.
const stateAllSQL = `
WITH clk AS (SELECT clock_timestamp() AS t)
SELECT c.channel,
       c.paused_until > clk.t,
       CASE WHEN c.paused_until > clk.t THEN c.paused_until END,
       (extract(epoch FROM GREATEST(c.next_slot, clk.t) - clk.t) * 1000000)::bigint
  FROM channel_throttle c, clk`

// StateReader reads the throttle rows. The api process uses it for the status
// screen; it builds no pacer, which belongs to the worker.
type StateReader struct{ pool *pgxpool.Pool }

// NewStateReader returns a reader of the pacer state in pool's database.
func NewStateReader(pool *pgxpool.Pool) *StateReader { return &StateReader{pool: pool} }

// States returns the state of each channel, SMS first. A channel without a
// row (an unmigrated database) is left out rather than invented.
func (r *StateReader) States(ctx context.Context) ([]State, error) {
	rows, err := r.pool.Query(ctx, stateAllSQL)
	if err != nil {
		return nil, fmt.Errorf("pacer: read the state: %w", err)
	}
	defer rows.Close()

	byChannel := make(map[domain.Channel]State, len(channels))
	for rows.Next() {
		var (
			channel string
			s       State
			ahead   int64
		)
		if err := rows.Scan(&channel, &s.Paused, &s.PausedUntil, &ahead); err != nil {
			return nil, fmt.Errorf("pacer: read the state: %w", err)
		}
		s.Channel = domain.Channel(channel)
		s.ReservedAhead = time.Duration(ahead) * time.Microsecond
		if s.PausedUntil != nil {
			u := s.PausedUntil.UTC()
			s.PausedUntil = &u
		}
		byChannel[s.Channel] = s
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("pacer: read the state: %w", err)
	}
	out := make([]State, 0, len(channels))
	for _, ch := range channels {
		if s, ok := byChannel[ch]; ok {
			out = append(out, s)
		}
	}
	return out, nil
}
