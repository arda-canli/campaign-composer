package httpx

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/arda-canli/campaign-composer/internal/platform/logging"
)

// unmatchedRoute labels requests that no mux pattern matched. A fixed label
// keeps the cardinality of logs and metrics bounded however many random paths
// scanners probe.
const unmatchedRoute = "unmatched"

// Observation describes one finished request.
type Observation struct {
	Method string
	// Route is the matched ServeMux pattern (e.g. "POST /v1/messages"),
	// never the raw path, or "unmatched".
	Route     string
	Status    int
	Bytes     int64
	Duration  time.Duration
	RequestID string
}

type routeKey struct{}

// routeHolder is a mutable cell that Observe places in the request context
// and captureRoute fills in once the mux has chosen a pattern.
type routeHolder struct{ route string }

// captureRoute records the pattern the wrapped handler (normally the mux)
// matched into the request's routeHolder.
func captureRoute(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Deferred so the route is known even when the handler panics.
		defer func() {
			if h, ok := r.Context().Value(routeKey{}).(*routeHolder); ok && h.route == "" {
				// First writer wins: the innermost mux is the most specific.
				h.route = r.Pattern
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// Observe calls fn once per request, after the handler has finished. It is the
// shared basis of AccessLog and the metrics middleware.
//
// If the handler panics, the request is reported with status 500 (unless a
// response had already started) and the panic continues upwards, so a Recover
// placed outside Observe still sees the original value and stack.
func Observe(fn func(ctx context.Context, o Observation)) Middleware {
	return func(next http.Handler) http.Handler {
		// Also capture here so Observe(fn)(mux) works without Chain.
		next = captureRoute(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rw := wrapWriter(w)
			holder, ok := r.Context().Value(routeKey{}).(*routeHolder)
			if !ok {
				holder = &routeHolder{}
				r = r.WithContext(context.WithValue(r.Context(), routeKey{}, holder))
			}
			start := time.Now()

			defer func() {
				rec := recover()
				status := rw.finalStatus()
				if rec != nil && !rw.wroteHeader {
					status = http.StatusInternalServerError
				}
				route := holder.route
				if route == "" {
					route = unmatchedRoute
				}
				id := RequestIDFrom(r.Context())
				if id == "" {
					// RequestID may sit further in; it always echoes the id.
					id = rw.Header().Get(requestIDHeader)
				}
				fn(r.Context(), Observation{
					Method:    r.Method,
					Route:     route,
					Status:    status,
					Bytes:     rw.bytes,
					Duration:  time.Since(start),
					RequestID: id,
				})
				if rec != nil {
					panic(rec)
				}
			}()
			next.ServeHTTP(rw, r)
		})
	}
}

// AccessLogOption customises AccessLog.
type AccessLogOption func(*accessLogConfig)

type accessLogConfig struct {
	quiet map[string]struct{}
}

// AccessLogQuiet demotes the given routes (ServeMux patterns such as
// "GET /healthz") from Info to Debug. Container probes hit a few endpoints
// every few seconds, and logging each one at Info buries the traffic that
// matters. Server errors on a quiet route are still logged at Error, so a
// failing readiness probe stays visible.
func AccessLogQuiet(routes ...string) AccessLogOption {
	return func(c *accessLogConfig) {
		if c.quiet == nil {
			c.quiet = make(map[string]struct{}, len(routes))
		}
		for _, r := range routes {
			c.quiet[r] = struct{}{}
		}
	}
}

// AccessLog logs one line per request: method, route pattern, status, response
// bytes and duration. It logs at Error for 5xx and Info otherwise (Debug for
// routes named by AccessLogQuiet). It never records request bodies, query
// strings or raw paths, which can carry personal data.
func AccessLog(log *slog.Logger, opts ...AccessLogOption) Middleware {
	var cfg accessLogConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	return Observe(func(ctx context.Context, o Observation) {
		if o.RequestID != "" {
			// Replaces the attribute RequestID already put in ctx, if any,
			// so the line never carries the key twice.
			ctx = logging.WithAttrs(ctx, slog.String("request_id", o.RequestID))
		}
		level := slog.LevelInfo
		if _, quiet := cfg.quiet[o.Route]; quiet {
			level = slog.LevelDebug
		}
		if o.Status >= http.StatusInternalServerError {
			level = slog.LevelError
		}
		log.LogAttrs(ctx, level, "request",
			slog.String("method", o.Method),
			slog.String("route", o.Route),
			slog.Int("status", o.Status),
			slog.Int64("bytes", o.Bytes),
			slog.Float64("duration_ms", float64(o.Duration)/float64(time.Millisecond)),
		)
	})
}
