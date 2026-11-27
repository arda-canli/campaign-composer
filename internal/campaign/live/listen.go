package live

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

// listen keeps the LISTEN connection up until ctx ends: it holds one pool
// connection, takes notifications from it, and when it breaks (the backend was
// killed, the network dropped, Postgres restarted) replaces it after a backoff.
//
// Notifications sent while no connection listens are lost for good, so every
// new connection marks every watched campaign dirty. That is also what covers
// the gap between a subscriber's first read and the first LISTEN.
func (h *Hub) listen(ctx context.Context) {
	reconnecting := false
	failures := 0
	for {
		conn, err := h.connect(ctx)
		if err == nil {
			failures = 0
			h.markAllDirty()
			// After the marking, so a reader of the gauge that sees 1 knows
			// the campaigns are already dirty.
			h.m.listening.Set(1)
			if reconnecting {
				h.m.reconnects.Inc()
			}
			reconnecting = true
			err = h.receive(ctx, conn.Conn())
			h.m.listening.Set(0)
			h.discard(ctx, conn)
		}
		if ctx.Err() != nil {
			return
		}
		failures++
		delay := h.backoff.Delay(failures)
		h.log.WarnContext(ctx, "live status: the LISTEN connection is down", slog.Any("error", err), slog.Duration("retry_in", delay))
		if h.sleep(ctx, delay) != nil {
			return
		}
	}
}

// connect takes a connection from the pool and starts listening on it.
func (h *Hub) connect(ctx context.Context) (*pgxpool.Conn, error) {
	conn, err := h.pool.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("acquire a connection: %w", err)
	}
	if _, err := conn.Exec(ctx, "LISTEN "+pgx.Identifier{store.CampaignEventsChannel}.Sanitize()); err != nil {
		h.discard(ctx, conn)
		return nil, fmt.Errorf("listen: %w", err)
	}
	return conn, nil
}

// receive takes notifications from conn until it fails or ctx ends.
func (h *Hub) receive(ctx context.Context, conn *pgx.Conn) error {
	for {
		n, err := conn.WaitForNotification(ctx)
		if err != nil {
			return err
		}
		h.notified(n.Payload)
	}
}

// discard closes conn instead of handing it back: a session that LISTENs keeps
// collecting notifications for as long as it lives, so returning it to the pool
// would give the next borrower a connection that fills up. Releasing a closed
// connection makes the pool drop it and open a clean one when it needs one.
func (h *Hub) discard(ctx context.Context, conn *pgxpool.Conn) {
	// The caller's context may be the very reason we are here.
	closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
	defer cancel()
	_ = conn.Conn().Close(closeCtx)
	conn.Release()
}

// notified handles one notification: the payload is a campaign id, and the
// campaign is marked dirty if anyone here watches it.
func (h *Hub) notified(payload string) {
	id, err := uuid.Parse(payload)
	h.mu.Lock()
	w := h.watches[id]
	if err == nil && w != nil {
		w.dirty = true
	}
	h.mu.Unlock()
	if err == nil && w != nil {
		h.m.notifications.WithLabelValues(watchedYes).Inc()
	} else {
		h.m.notifications.WithLabelValues(watchedNo).Inc()
	}
}

// markAllDirty marks every watched campaign dirty.
func (h *Hub) markAllDirty() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, w := range h.watches {
		w.dirty = true
	}
}

// markActiveDirty is the heartbeat: it marks dirty each watched campaign that
// can still change without a notification, which is one the send worker is
// working on. A finished or not yet started campaign changes only through a
// notified transition, so it is left alone.
func (h *Hub) markActiveDirty() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, w := range h.watches {
		if w.status == domain.StatusApproving || w.status == domain.StatusSending {
			w.dirty = true
		}
	}
}

// flush is the debounce tick: it reads each dirty campaign that still has
// subscribers once and gives the snapshot to all of them. It returns when the
// reads are done, so a slow database slows the ticks down instead of piling
// reads up.
func (h *Hub) flush(ctx context.Context) {
	h.mu.Lock()
	var due []*watch
	for _, w := range h.watches {
		if w.dirty {
			w.dirty = false
			due = append(due, w)
		}
	}
	h.mu.Unlock()

	var reads sync.WaitGroup
	limit := make(chan struct{}, maxParallelReads)
	for _, w := range due {
		limit <- struct{}{}
		reads.Go(func() {
			defer func() { <-limit }()
			if err := h.read(ctx, w, nil); err != nil {
				// Dirty again, so the next tick tries again.
				h.mu.Lock()
				w.dirty = true
				h.mu.Unlock()
				if ctx.Err() == nil {
					h.log.WarnContext(ctx, "live status: reading a campaign failed",
						slog.String("campaign_id", w.id.String()), slog.Any("error", err))
				}
			}
		})
	}
	reads.Wait()
}
