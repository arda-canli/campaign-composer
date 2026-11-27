// Package metrics exposes Prometheus metrics: a registry with the Go runtime
// collectors, a /metrics handler, and HTTP request metrics (rate, errors,
// duration).
package metrics

import (
	"context"
	"net/http"
	"strconv"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

// NewRegistry returns a registry that already includes the Go runtime and
// process collectors. A private registry (instead of the global default) keeps
// tests isolated and avoids package-level mutable state.
func NewRegistry() *prometheus.Registry {
	reg := prometheus.NewRegistry()
	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	return reg
}

// Handler serves reg in the Prometheus text exposition format.
func Handler(reg *prometheus.Registry) http.Handler {
	return promhttp.HandlerFor(reg, promhttp.HandlerOpts{Registry: reg})
}

// HTTPMetrics records RED metrics for HTTP handlers.
type HTTPMetrics struct {
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
}

// NewHTTPMetrics registers http_requests_total and
// http_request_duration_seconds on reg. service is attached as a constant
// label, so several services can share one registry. It panics if the same
// service registers twice, which is a wiring bug.
func NewHTTPMetrics(reg prometheus.Registerer, service string) *HTTPMetrics {
	constLabels := prometheus.Labels{"service": service}
	m := &HTTPMetrics{
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name:        "http_requests_total",
			Help:        "HTTP requests handled, by route pattern, method and status code.",
			ConstLabels: constLabels,
		}, []string{"route", "method", "code"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:        "http_request_duration_seconds",
			Help:        "HTTP request latency in seconds, by route pattern and method.",
			ConstLabels: constLabels,
			Buckets:     prometheus.DefBuckets,
		}, []string{"route", "method"}),
	}
	reg.MustRegister(m.requests, m.duration)
	return m
}

// Middleware records each request. The route label is the matched ServeMux
// pattern ("unmatched" if none), never the raw path, so the number of series
// stays bounded no matter what clients request.
func (m *HTTPMetrics) Middleware() httpx.Middleware {
	return httpx.Observe(func(_ context.Context, o httpx.Observation) {
		method := normalizeMethod(o.Method)
		m.requests.WithLabelValues(o.Route, method, strconv.Itoa(o.Status)).Inc()
		m.duration.WithLabelValues(o.Route, method).Observe(o.Duration.Seconds())
	})
}

// normalizeMethod folds methods outside the standard set into "OTHER". The
// method is client-controlled, so using it verbatim would let a caller create
// unlimited series.
func normalizeMethod(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodConnect,
		http.MethodOptions, http.MethodTrace:
		return method
	default:
		return "OTHER"
	}
}
