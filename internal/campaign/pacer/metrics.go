package pacer

import (
	"errors"
	"fmt"

	"github.com/prometheus/client_golang/prometheus"
)

type metrics struct {
	wait      *prometheus.HistogramVec
	snoozes   *prometheus.CounterVec
	slots     *prometheus.CounterVec
	late      *prometheus.HistogramVec
	lateSlots *prometheus.CounterVec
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
			Help: "Slots reserved, by channel. Its rate is the channel's send rate, less the slots lost to a pause, a cancelled context or lateness.",
		}, []string{"channel"}),
		late: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "pacer_late_seconds",
			Help: "How long after its slot a worker was ready to send, by channel: every slot that was used or given up for lateness, not those lost to a pause. Zero when on time.",
			// Dense around the default tolerance of 30 ms: the question the
			// histogram answers is how often, and by how much, it is exceeded.
			Buckets: []float64{0.001, 0.005, 0.01, 0.02, 0.03, 0.05, 0.1, 0.25, 0.5, 1},
		}, []string{"channel"}),
		lateSlots: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "pacer_late_slots_total",
			Help: "Slots given up because the worker woke later than the tolerance after them, by channel. The worker takes a fresh slot instead of sending late.",
		}, []string{"channel"}),
	}
	err := errors.Join(reg.Register(m.wait), reg.Register(m.snoozes), reg.Register(m.slots),
		reg.Register(m.late), reg.Register(m.lateSlots))
	if err != nil {
		return nil, fmt.Errorf("register metrics: %w", err)
	}
	// Series that exist at zero let rate() and alerts work before the first
	// event; the label values are a small closed set.
	for _, ch := range channels {
		m.wait.WithLabelValues(string(ch))
		m.slots.WithLabelValues(string(ch))
		m.late.WithLabelValues(string(ch))
		m.lateSlots.WithLabelValues(string(ch))
		for _, reason := range []string{reasonHorizon, reasonPaused} {
			m.snoozes.WithLabelValues(string(ch), reason)
		}
	}
	return m, nil
}
