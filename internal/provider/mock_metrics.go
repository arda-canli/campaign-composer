package provider

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
)

// Values of the "kind" label of provider_faults_injected_total.
const (
	faultKindLatency = "latency"
	faultKind429     = "429"
	faultKind5xx     = "5xx"
	faultKindAckLost = "ack_lost"
)

// Values of the "source" label of provider_rate_limited_total: the mock's own
// limiter, or a random 429 the limiter had nothing to do with.
const (
	sourceLimiter = "limiter"
	sourceRandom  = "random"
)

// Values of the "kind" label of provider_magic_total.
const (
	magicKindInvalid       = "invalid_recipient"
	magicKindUndeliverable = "undeliverable"
)

// MockMetrics are the metrics of the mock's realism: what it injected and
// refused. Like the other provider metrics they carry the channel as a
// constant label, because one process serves one channel.
type MockMetrics struct {
	faults  *prometheus.CounterVec
	limited *prometheus.CounterVec
	magic   *prometheus.CounterVec
}

// NewMockMetrics registers provider_faults_injected_total,
// provider_rate_limited_total and provider_magic_total on reg. Every label
// value is created at zero so the series exist before the first event, which
// lets a dashboard (and a load test's before/after diff) rely on them. It
// panics if the same registry registers them twice, which is a wiring bug.
func NewMockMetrics(reg prometheus.Registerer, channel contract.Channel) *MockMetrics {
	labels := prometheus.Labels{"channel": string(channel)}
	m := &MockMetrics{
		faults: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name:        "provider_faults_injected_total",
			Help:        "Faults the mock injected, by kind: latency, 429 (random), 5xx, or ack_lost (message stored, acknowledgement answered 503).",
			ConstLabels: labels,
		}, []string{"kind"}),
		limited: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name:        "provider_rate_limited_total",
			Help:        "Requests answered 429, by source: limiter (the mock's own token bucket) or random (an injected fault).",
			ConstLabels: labels,
		}, []string{"source"}),
		magic: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name:        "provider_magic_total",
			Help:        "Requests to magic recipients, by kind: invalid_recipient (refused) or undeliverable (accepted, will fail).",
			ConstLabels: labels,
		}, []string{"kind"}),
	}
	for _, k := range []string{faultKindLatency, faultKind429, faultKind5xx, faultKindAckLost} {
		m.faults.WithLabelValues(k)
	}
	for _, s := range []string{sourceLimiter, sourceRandom} {
		m.limited.WithLabelValues(s)
	}
	for _, k := range []string{magicKindInvalid, magicKindUndeliverable} {
		m.magic.WithLabelValues(k)
	}
	reg.MustRegister(m.faults, m.limited, m.magic)
	return m
}
