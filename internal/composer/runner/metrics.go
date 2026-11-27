package runner

import "github.com/prometheus/client_golang/prometheus"

// The reasons a request is turned away (composer_runner_rejected_total), a
// cancel request with no run to stop (no_run) included. The lease refusals use
// the store's reasons (composing, not_draft, run_limit).
// A label value comes from this fixed set and never from a request.
const (
	reasonBusy            = "busy"
	reasonShuttingDown    = "shutting_down"
	reasonInvalid         = "invalid_request"
	reasonUnauthenticated = "unauthenticated"
	reasonNotFound        = "not_found"
	reasonState           = "state"
	reasonNoRun           = "no_run"
	reasonInternal        = "internal"
)

type metrics struct {
	active    prometheus.Gauge
	rejected  *prometheus.CounterVec
	leaseLost prometheus.Counter
}

// newMetrics registers the runner's metrics on reg. A failure leaves reg as
// it was found.
func newMetrics(reg prometheus.Registerer) (*metrics, error) {
	m := &metrics{
		active: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "composer_runner_active",
			Help: "Compose runs in flight in this process.",
		}),
		rejected: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "composer_runner_rejected_total",
			Help: "Compose requests turned away before a run started, by reason.",
		}, []string{"reason"}),
		leaseLost: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "composer_runner_lease_lost_total",
			Help: "Runs whose lease was taken over before they finished; their result was discarded.",
		}),
	}
	all := []prometheus.Collector{m.active, m.rejected, m.leaseLost}
	for i, c := range all {
		if err := reg.Register(c); err != nil {
			for _, done := range all[:i] {
				reg.Unregister(done)
			}
			return nil, err
		}
	}
	return m, nil
}
