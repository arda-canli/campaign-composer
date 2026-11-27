package provider

import (
	"context"
	"log/slog"
	"time"
)

// runLoop calls tick until ctx is done and then returns nil. tick returns how
// many items it handled; when that reaches batch there is probably more
// waiting, so the next tick starts at once instead of after interval. This is
// what lets a backlog drain at full speed while an idle loop costs one cheap
// query per interval.
//
// A failing tick does not stop the loop: the database may be restarting, and
// the next tick will find the same rows. To keep an outage from writing a log
// line per tick, the failure is logged once when it starts, and its end once
// when the loop recovers; the repeats in between are Debug.
func runLoop(ctx context.Context, interval time.Duration, batch int, log *slog.Logger, what string, tick func(context.Context) (int, error)) error {
	l := loop{log: log, what: what, batch: batch}
	for ctx.Err() == nil {
		if l.step(ctx, tick) {
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(interval):
		}
	}
	return nil
}

// loop is the bookkeeping of one runLoop: whether the last tick failed, so
// that a failure is reported when it starts and again when it ends.
type loop struct {
	log     *slog.Logger
	what    string
	batch   int
	failing bool
}

// step runs one tick and reports whether the next one should start at once.
func (l *loop) step(ctx context.Context, tick func(context.Context) (int, error)) (again bool) {
	n, err := tick(ctx)
	switch {
	case ctx.Err() != nil:
		// Shutting down. An error now is most likely the cancellation itself
		// interrupting a query, not a failure worth reporting.
		return false
	case err != nil:
		level := slog.LevelDebug
		if !l.failing {
			level, l.failing = slog.LevelError, true
		}
		l.log.LogAttrs(ctx, level, l.what+" failed", slog.Any("error", err))
		return false
	}
	if l.failing {
		l.log.InfoContext(ctx, l.what+" recovered")
		l.failing = false
	}
	return n >= l.batch
}
