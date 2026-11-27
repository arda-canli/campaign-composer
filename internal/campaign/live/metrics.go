package live

import (
	"fmt"

	"github.com/prometheus/client_golang/prometheus"
)

// Values of the "watched" label of live_notifications_total.
const (
	watchedYes = "true"
	watchedNo  = "false"
)

type metrics struct {
	subscribers prometheus.Gauge
	watched     prometheus.Gauge
	listening   prometheus.Gauge
	reads       prometheus.Counter
	readErrors  prometheus.Counter
	// pacingReadErrors counts the throttle reads that failed. The snapshot
	// goes out without its pacing, so this is where that shows.
	pacingReadErrors prometheus.Counter
	pushes           prometheus.Counter
	reconnects       prometheus.Counter
	notifications    *prometheus.CounterVec
}

// newMetrics registers the hub's metrics on reg (nothing is registered when
// reg is nil, so the numbers still count but are not exposed). A name already
// taken on reg is an error, and what was registered before it is removed
// again, so a failed NewHub leaves reg as it found it.
//
// Every series exists from the start, so a dashboard sees 0 rather than a gap
// before the first event of each kind.
func newMetrics(reg prometheus.Registerer) (*metrics, error) {
	m := &metrics{
		subscribers: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "live_subscribers",
			Help: "Open live status streams (subscribers) in this process.",
		}),
		watched: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "live_campaigns_watched",
			Help: "Campaigns with at least one subscriber. Each costs one status read per debounce tick while it changes, however many subscribers it has.",
		}),
		listening: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "live_listening",
			Help: "1 while the hub holds its LISTEN connection, 0 while it is down or reconnecting. Without it the dashboard still updates, but only on the heartbeat.",
		}),
		reads: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "live_reads_total",
			Help: "Status snapshots read from the database (a campaign read and a counts query): one per dirty campaign per debounce tick, plus one per new subscriber.",
		}),
		readErrors: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "live_read_errors_total",
			Help: "Snapshot reads that failed. A failed tick read is retried on the next tick.",
		}),
		pacingReadErrors: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "live_pacing_read_errors_total",
			Help: "Throttle reads that failed while building a snapshot. The snapshot is still sent, with its pacing null.",
		}),
		pushes: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "live_pushes_total",
			Help: "Snapshots handed to subscribers, one per subscriber per push.",
		}),
		reconnects: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "live_listen_reconnects_total",
			Help: "Times the LISTEN connection was lost and then re-established.",
		}),
		notifications: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "live_notifications_total",
			Help: "campaign_events notifications received, by whether anyone in this process was watching that campaign.",
		}, []string{"watched"}),
	}
	m.notifications.WithLabelValues(watchedYes)
	m.notifications.WithLabelValues(watchedNo)
	if reg == nil {
		return m, nil
	}
	var registered []prometheus.Collector
	for _, c := range []prometheus.Collector{
		m.subscribers, m.watched, m.listening, m.reads, m.readErrors, m.pacingReadErrors, m.pushes, m.reconnects, m.notifications,
	} {
		if err := reg.Register(c); err != nil {
			for _, done := range registered {
				reg.Unregister(done)
			}
			return nil, fmt.Errorf("register live metrics: %w", err)
		}
		registered = append(registered, c)
	}
	return m, nil
}
