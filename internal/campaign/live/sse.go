package live

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

const (
	// retryAfter is what a client is told to wait, in seconds, when the hub is
	// full or shutting down.
	retryAfter = 5
	// retryMillis is the reconnection delay the stream asks the browser for.
	retryMillis = 2000
	// writeBudget is how long one write to a client may take. A stream lives
	// far longer than the server's WriteTimeout, so each write sets its own
	// deadline; this is how long a client that has stopped reading can hold
	// the stream's goroutine.
	writeBudget = 10 * time.Second
)

// Problem codes of the answers before the stream starts (httpx.Problem.Code).
const (
	codeNotFound       = "not_found"
	codeTooManyStreams = "too_many_streams"
	codeUnavailable    = "unavailable"
)

// Handler serves a campaign's live status as server-sent events: GET
// RoutePattern. Problems that arise before the stream starts are problem
// documents; once it has started, an error can only end it, and the browser
// reconnects after the retry delay.
func (h *Hub) Handler() http.Handler { return http.HandlerFunc(h.serve) }

func (h *Hub) serve(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	raw := r.PathValue("id")
	id, err := uuid.Parse(raw)
	// Parse also takes braced, URN and unhyphenated forms; our ids are always
	// the canonical 36 characters.
	if err != nil || len(raw) != 36 {
		httpx.WriteProblem(w, r, httpx.Problem{Status: http.StatusNotFound, Code: codeNotFound, Detail: "no such campaign"})
		return
	}

	ch, unsub, err := h.Subscribe(ctx, id)
	switch {
	case err == nil:
	case errors.Is(err, store.ErrNotFound):
		httpx.WriteProblem(w, r, httpx.Problem{Status: http.StatusNotFound, Code: codeNotFound, Detail: "no such campaign"})
		return
	case errors.Is(err, ErrTooManySubscribers):
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		httpx.WriteProblem(w, r, httpx.Problem{Status: http.StatusServiceUnavailable, Code: codeTooManyStreams,
			Detail: "too many live streams are open on this server; try again shortly"})
		return
	case errors.Is(err, ErrClosed):
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		httpx.WriteProblem(w, r, httpx.Problem{Status: http.StatusServiceUnavailable, Code: codeUnavailable,
			Detail: "the server is shutting down"})
		return
	default:
		if ctx.Err() == nil {
			h.log.ErrorContext(ctx, "live status: the first read failed",
				slog.String("campaign_id", id.String()), slog.Any("error", err))
		}
		// The error text stays in the log: it can name hosts and statements.
		httpx.WriteProblem(w, r, httpx.Problem{Status: http.StatusServiceUnavailable, Code: codeUnavailable,
			Detail: "the status could not be read; try again"})
		return
	}
	defer unsub()

	h.log.DebugContext(ctx, "live status: stream opened", slog.String("campaign_id", id.String()))
	h.stream(ctx, w, ch)
	h.log.DebugContext(ctx, "live status: stream closed", slog.String("campaign_id", id.String()))
}

// stream writes the events of ch until the client leaves, ch is closed (the
// hub is shutting down) or a write fails.
func (h *Hub) stream(ctx context.Context, w http.ResponseWriter, ch <-chan Snapshot) {
	rc := http.NewResponseController(w)
	hdr := w.Header()
	hdr.Set("Content-Type", "text/event-stream")
	hdr.Set("Cache-Control", "no-store")
	// Tells nginx-style proxies not to buffer the stream.
	hdr.Set("X-Accel-Buffering", "no")

	send := func(frame []byte) bool {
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

	keepAlive, stopKeepAlive := h.ticker(h.keepAlive)
	defer stopKeepAlive()

	if !send([]byte("retry: " + strconv.Itoa(retryMillis) + "\n\n")) {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case snap, ok := <-ch:
			if !ok {
				return
			}
			frame, err := statusEvent(snap)
			if err != nil {
				h.log.ErrorContext(ctx, "live status: encoding a snapshot failed",
					slog.String("campaign_id", snap.CampaignID.String()), slog.Any("error", err))
				return
			}
			if !send(frame) {
				return
			}
		case <-keepAlive:
			if !send([]byte(": keep-alive\n\n")) {
				return
			}
		}
	}
}

// statusEvent frames snap as a "status" event. JSON from json.Marshal has no
// raw newline, so one data line carries it.
func statusEvent(snap Snapshot) ([]byte, error) {
	data, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	frame := make([]byte, 0, len(data)+32)
	frame = append(frame, "event: status\ndata: "...)
	frame = append(frame, data...)
	return append(frame, '\n', '\n'), nil
}
