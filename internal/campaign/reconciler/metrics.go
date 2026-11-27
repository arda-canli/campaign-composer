package reconciler

import (
	"fmt"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

// Results of asking the provider about one message, the values of the result
// label on reconcile_checked_total. The first four are what
// store.ApplyDeliveryEvent answered; the rest are the cases where there was
// nothing to apply.
const (
	resultApplied   = string(store.ResultApplied)
	resultDuplicate = string(store.ResultDuplicate)
	resultStale     = string(store.ResultStale)
	resultIgnored   = string(store.ResultIgnored)
	// The provider says the message is still on its way.
	resultStillAccepted = "still_accepted"
	// The provider does not know the message, or refused the question.
	resultMissing = "missing"
	// The provider could not be reached or is throttling.
	resultUnavailable = "unavailable"
	// The provider refused our token (401 or 403): a configuration problem of
	// the whole channel.
	resultUnauthorized = "unauthorized"
	// The provider could not resolve the message within GiveUpAfter, so it was
	// failed as undelivered.
	resultExpired = "expired"
	// The provider answered with a status the contract does not have.
	resultUnknownStatus = "unknown_status"
)

var allResults = []string{
	resultApplied, resultDuplicate, resultStale, resultIgnored,
	resultStillAccepted, resultMissing, resultUnavailable, resultUnauthorized, resultExpired, resultUnknownStatus,
}

var channels = []domain.Channel{domain.ChannelSMS, domain.ChannelEmail}

type metrics struct {
	checked *prometheus.CounterVec
	stuck   *prometheus.GaugeVec
}

func newMetrics(reg prometheus.Registerer) (*metrics, error) {
	m := &metrics{
		checked: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "reconcile_checked_total",
			Help: "Stuck messages the reconciler asked the provider about, by channel and result.",
		}, []string{"channel", "result"}),
		stuck: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "reconcile_stuck",
			Help: "Messages the last reconcile run found due to be asked about, by channel. At most one batch; one asked about within the stuck-after time is not due.",
		}, []string{"channel"}),
	}
	// Every series exists from the start, so rate() and absent() queries work
	// before the first message is ever stuck.
	for _, ch := range channels {
		m.stuck.WithLabelValues(string(ch))
		for _, r := range allResults {
			m.checked.WithLabelValues(string(ch), r)
		}
	}
	for _, c := range []prometheus.Collector{m.checked, m.stuck} {
		if err := reg.Register(c); err != nil {
			return nil, fmt.Errorf("register metrics: %w", err)
		}
	}
	return m, nil
}
