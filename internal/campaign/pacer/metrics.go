package pacer

import (
	"errors"
	"fmt"

	"github.com/prometheus/client_golang/prometheus"
)

type metrics struct {
	wait    *prometheus.HistogramVec
	snoozes *prometheus.CounterVec
	slots   *prometheus.CounterVec
}

func newMetrics(reg prometheus.Registerer) (*metrics, error) {
	m := &metrics{
		wait: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "pacer_wait_seconds",
			Help: "How long a worker waited for the slot it was given, by channel. Zero when the slot was already due.",
			// A slot is at most a horizon (500 ms by default) ahead.
			Buckets: []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5},
		}, []string{"channel"}),
		snoozes: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "pacer_snoozes_total",
			Help: "Requests held back instead of sent, by channel and reason: horizon (the channel is booked too far ahead) or paused (a 429 paused it).",
		}, []string{"channel", "reason"}),
		slots: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "pacer_slots_total",
			Help: "Slots reserved, by channel. Its rate is the channel's send rate, less the slots lost to a pause or a cancelled context.",
		}, []string{"channel"}),
	}
	if err := errors.Join(reg.Register(m.wait), reg.Register(m.snoozes), reg.Register(m.slots)); err != nil {
		return nil, fmt.Errorf("register metrics: %w", err)
	}
	// Series that exist at zero let rate() and alerts work before the first
	// event; the label values are a small closed set.
	for _, ch := range channels {
		m.wait.WithLabelValues(string(ch))
		m.slots.WithLabelValues(string(ch))
		for _, reason := range []string{reasonHorizon, reasonPaused} {
			m.snoozes.WithLabelValues(string(ch), reason)
		}
	}
	return m, nil
}
