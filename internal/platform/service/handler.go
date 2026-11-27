package service

import (
	"log/slog"
	"net/http"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/platform/health"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
	"github.com/arda-canli/campaign-composer/internal/platform/metrics"
)

// HandlerOptions configures Handler.
type HandlerOptions struct {
	// Name labels this server's HTTP metrics (the "service" label).
	Name     string
	Log      *slog.Logger
	Registry *prometheus.Registry
	Health   *health.Health
	// Routes adds the service's own routes to the mux; it may be nil.
	Routes func(mux *http.ServeMux)
}

// Handler builds a server's HTTP handler: /healthz, /readyz and /metrics, any
// extra routes, all wrapped in the standard middleware chain (request ID,
// panic recovery, access log, request metrics). Container probes and metric
// scrapes log at Debug so they don't flood the Info stream.
func Handler(o HandlerOptions) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /healthz", o.Health.Live())
	mux.Handle("GET /readyz", o.Health.Ready())
	mux.Handle("GET /metrics", metrics.Handler(o.Registry))
	if o.Routes != nil {
		o.Routes(mux)
	}
	// The mux must be the handler Chain wraps: route capture relies on it.
	return httpx.Chain(mux,
		httpx.RequestID(),
		httpx.Recover(o.Log),
		httpx.AccessLog(o.Log, httpx.AccessLogQuiet("GET /healthz", "GET /readyz", "GET /metrics")),
		metrics.NewHTTPMetrics(o.Registry, o.Name).Middleware(),
	)
}
