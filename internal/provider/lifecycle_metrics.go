package provider

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
)

// Values of the "result" label of provider_callbacks_total.
const (
	resultDelivered = "delivered"
	resultRetry     = "retry"
	resultDead      = "dead"
)

// LifecycleMetrics are the metrics of the mock delivery lifecycle: the
// advancer's transitions and the dispatcher's callbacks. Like Metrics, they
// carry the channel as a constant label because one process serves one
// channel.
type LifecycleMetrics struct {
	transitions *prometheus.CounterVec
	lag         prometheus.Histogram
	callbacks   *prometheus.CounterVec
	callbackDur prometheus.Histogram
	backlog     prometheus.Gauge
}

// NewLifecycleMetrics registers provider_lifecycle_transitions_total,
// provider_lifecycle_lag_seconds, provider_callbacks_total,
// provider_callback_duration_seconds and provider_callback_backlog on reg. It
// panics if the same registry registers them twice, which is a wiring bug.
func NewLifecycleMetrics(reg prometheus.Registerer, channel contract.Channel) *LifecycleMetrics {
	labels := prometheus.Labels{"channel": string(channel)}
	m := &LifecycleMetrics{
		transitions: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name:        "provider_lifecycle_transitions_total",
			Help:        "Messages moved from accepted to their final status, by that status.",
			ConstLabels: labels,
		}, []string{"status"}),
		lag: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name: "provider_lifecycle_lag_seconds",
			Help: "How long after its planned time a message was moved to its final status: how late the mock is.",
			// The mock keeps up to within a tick (100 ms) in normal running;
			// the long buckets show a backlog after downtime.
			ConstLabels: labels,
			Buckets:     []float64{0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 300, 3600},
		}),
		callbacks: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name:        "provider_callbacks_total",
			Help:        "Delivery-status callback attempts, by result: delivered, retry (will be tried again) or dead (given up).",
			ConstLabels: labels,
		}, []string{"result"}),
		callbackDur: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:        "provider_callback_duration_seconds",
			Help:        "Time the app took to answer a callback, including failed and timed-out attempts.",
			ConstLabels: labels,
			Buckets:     []float64{0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5},
		}),
		backlog: prometheus.NewGauge(prometheus.GaugeOpts{
			Name:        "provider_callback_backlog",
			Help:        "Callbacks waiting to be delivered (pending or in flight), sampled every few seconds.",
			ConstLabels: labels,
		}),
	}
	reg.MustRegister(m.transitions, m.lag, m.callbacks, m.callbackDur, m.backlog)
	return m
}

func (m *LifecycleMetrics) transition(status string, lag time.Duration) {
	m.transitions.WithLabelValues(status).Inc()
	m.lag.Observe(lag.Seconds())
}

func (m *LifecycleMetrics) callback(result string, took time.Duration) {
	m.callbacks.WithLabelValues(result).Inc()
	m.callbackDur.Observe(took.Seconds())
}

func (m *LifecycleMetrics) setBacklog(n int) { m.backlog.Set(float64(n)) }
