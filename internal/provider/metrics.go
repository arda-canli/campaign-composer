package provider

import (
	"context"
	"strconv"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

// Metrics are the provider's own request metrics, on top of the generic HTTP
// ones every service has. They carry channel and mode as constant labels: one
// process serves one channel in one mode, so the labels are fixed for its
// lifetime, and dashboards can still split by them.
type Metrics struct {
	requests *prometheus.CounterVec
	replays  prometheus.Counter
	duration prometheus.Histogram
}

// NewMetrics registers provider_requests_total,
// provider_idempotent_replays_total and provider_request_duration_seconds on
// reg. It panics if the same registry registers them twice, which is a wiring
// bug.
func NewMetrics(reg prometheus.Registerer, channel contract.Channel, mode string) *Metrics {
	ch := string(channel)
	m := &Metrics{
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name:        "provider_requests_total",
			Help:        "API requests handled, by HTTP status code. Includes requests rejected for authentication.",
			ConstLabels: prometheus.Labels{"channel": ch, "mode": mode},
		}, []string{"code"}),
		replays: prometheus.NewCounter(prometheus.CounterOpts{
			Name:        "provider_idempotent_replays_total",
			Help:        "Sends answered from an earlier request with the same Idempotency-Key.",
			ConstLabels: prometheus.Labels{"channel": ch},
		}),
		duration: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:        "provider_request_duration_seconds",
			Help:        "API request latency in seconds.",
			ConstLabels: prometheus.Labels{"channel": ch},
			// Mock mode answers in a few milliseconds; real providers in
			// tens to hundreds. 1 ms to 1 s covers both.
			Buckets: []float64{0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1},
		}),
	}
	reg.MustRegister(m.requests, m.replays, m.duration)
	return m
}

// Middleware counts and times every request that passes through it. It is
// placed outside authentication so rejected calls are counted too.
func (m *Metrics) Middleware() httpx.Middleware {
	return httpx.Observe(func(_ context.Context, o httpx.Observation) {
		m.requests.WithLabelValues(strconv.Itoa(o.Status)).Inc()
		m.duration.Observe(o.Duration.Seconds())
	})
}

// replay records one idempotent replay.
func (m *Metrics) replay() { m.replays.Inc() }
