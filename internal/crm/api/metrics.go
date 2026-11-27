package api

import (
	"context"
	"errors"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/crm/store"
)

// Metrics are the API's own metrics, on top of the generic HTTP ones every
// service has: how its database queries fare, and the catalog refresh.
type Metrics struct {
	queries   *prometheus.CounterVec
	duration  *prometheus.HistogramVec
	refreshes *prometheus.CounterVec
}

// NewMetrics registers crm_queries_total, crm_query_duration_seconds and
// crm_catalog_refresh_total on reg. It panics if the same registry registers
// them twice, which is a wiring bug.
func NewMetrics(reg prometheus.Registerer) *Metrics {
	m := &Metrics{
		queries: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "crm_queries_total",
			Help: "Database queries run for API requests, by operation and result (ok, not_found, invalid, timeout, canceled, error). Requests rejected before reaching the database are not counted.",
		}, []string{"op", "result"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "crm_query_duration_seconds",
			Help: "Database query time in seconds, by operation, whatever the result.",
			// Queries are bounded by the store's 5 s statement timeout; the
			// interesting range is a few milliseconds to that limit.
			Buckets: []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5},
		}, []string{"op"}),
		refreshes: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "crm_catalog_refresh_total",
			Help: "Rebuilds of the audience catalog from the database, by result (ok, error).",
		}, []string{"result"}),
	}
	reg.MustRegister(m.queries, m.duration, m.refreshes)
	return m
}

func (m *Metrics) query(op string, err error, took time.Duration) {
	m.queries.WithLabelValues(op, resultOf(err)).Inc()
	m.duration.WithLabelValues(op).Observe(took.Seconds())
}

func (m *Metrics) refreshed(err error) {
	result := "ok"
	if err != nil {
		result = "error"
	}
	m.refreshes.WithLabelValues(result).Inc()
}

// resultOf is the "result" label of a query. A cancelled request is told
// apart from a failing database: the caller gave up, nothing broke.
func resultOf(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, store.ErrNotFound):
		return "not_found"
	case errors.Is(err, store.ErrInvalidArgument):
		return "invalid"
	case errors.Is(err, store.ErrTimeout):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	}
	return "error"
}
