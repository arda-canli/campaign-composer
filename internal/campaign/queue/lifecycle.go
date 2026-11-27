package queue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/arda-canli/campaign-composer/internal/platform/health"
)

// ReadyCheck reports whether client is running: started and not yet stopped.
// It backs the worker's /readyz "queue" check. Register it after Start
// returns.
func ReadyCheck(client *river.Client[pgx.Tx]) health.Check {
	return func(context.Context) error {
		stopped := client.Stopped()
		if stopped == nil {
			return errors.New("queue client has not been started")
		}
		select {
		case <-stopped:
			return errors.New("queue client has stopped")
		default:
			return nil
		}
	}
}

// Stopper is the part of a River client Shutdown needs.
type Stopper interface {
	Stop(ctx context.Context) error
	StopAndCancel(ctx context.Context) error
}

// Shutdown stops a worker client in two steps. First it stops fetching and
// gives running jobs graceful to finish. If any are still running by then it
// cancels their contexts and waits up to hard for them to return. A job cut
// off this way is not lost: River's rescuer retries it, and sends are
// idempotent, so the retry cannot double-send.
//
// ctx only carries values: it is detached from cancellation, because a
// process is normally shut down by cancelling its context, and a drain that
// honoured that would drain nothing.
func Shutdown(ctx context.Context, c Stopper, graceful, hard time.Duration, log *slog.Logger) error {
	base := context.WithoutCancel(ctx)

	drainCtx, cancel := context.WithTimeout(base, graceful)
	defer cancel()
	err := c.Stop(drainCtx)
	if err == nil {
		return nil
	}
	log.WarnContext(base, "jobs still running after the drain window; cancelling them",
		slog.Duration("graceful", graceful), slog.String("reason", err.Error()))

	cancelCtx, cancelHard := context.WithTimeout(base, hard)
	defer cancelHard()
	if err := c.StopAndCancel(cancelCtx); err != nil {
		return fmt.Errorf("queue: force-stop client: %w", err)
	}
	return nil
}
