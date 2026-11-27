package runner

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/composer"
)

// runFrame is the first event of a stream: which run this is.
type runFrame struct {
	RunID string `json:"run_id"`
}

// writeBudget is how long one write to a client may take. A stream lives far
// longer than the server's WriteTimeout, so each write sets its own deadline;
// this is how long a client that has stopped reading can hold the stream.
const writeBudget = 10 * time.Second

// stream writes the run's events as server-sent events until the client
// leaves, out is closed (the run is over) or a write fails. Every way out but
// the run being over calls giveUp first, so the run drops its events and
// carries on without the client.
func (r *Runner) stream(w http.ResponseWriter, req *http.Request, runID uuid.UUID, out <-chan composer.Event, giveUp func()) {
	ctx := req.Context()
	rc := http.NewResponseController(w)
	hdr := w.Header()
	hdr.Set("Content-Type", "text/event-stream")
	hdr.Set("Cache-Control", "no-store")
	// Tells nginx-style proxies not to buffer the stream.
	hdr.Set("X-Accel-Buffering", "no")

	write := func(frame []byte) bool {
		// The server's WriteTimeout covers the whole response and would end a
		// stream that is meant to live for minutes, so each write moves the
		// deadline on. It is a moment on the real clock whatever Options.Clock
		// is: the connection compares it with the real time.
		if err := rc.SetWriteDeadline(time.Now().Add(writeBudget)); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return false
		}
		if _, err := w.Write(frame); err != nil {
			return false
		}
		return rc.Flush() == nil
	}

	keepAlive, stopKeepAlive := r.o.Ticker(r.o.KeepAlive)
	defer stopKeepAlive()

	first, err := frameOf(composer.Event{Type: "run", Data: runFrame{RunID: runID.String()}})
	if err != nil || !write(first) {
		giveUp()
		return
	}
	for {
		select {
		case <-ctx.Done():
			giveUp()
			return
		case ev, ok := <-out:
			if !ok {
				return
			}
			frame, err := frameOf(ev)
			if err != nil {
				// Our own types always encode; skipping the event keeps the
				// stream, and the run, alive.
				r.o.Log.ErrorContext(ctx, "compose: an event could not be encoded",
					slog.String("run_id", runID.String()), slog.String("event", ev.Type))
				continue
			}
			if !write(frame) {
				giveUp()
				return
			}
		case <-keepAlive:
			if !write([]byte(": keep-alive\n\n")) {
				giveUp()
				return
			}
		}
	}
}

// frameOf frames an event for the wire. Compact JSON has no raw newline, so
// one data line carries it.
func frameOf(ev composer.Event) ([]byte, error) {
	data, err := encodeData(ev.Data)
	if err != nil {
		return nil, err
	}
	frame := make([]byte, 0, len(data)+len(ev.Type)+16)
	frame = append(frame, "event: "...)
	frame = append(frame, ev.Type...)
	frame = append(frame, "\ndata: "...)
	frame = append(frame, data...)
	return append(frame, '\n', '\n'), nil
}
