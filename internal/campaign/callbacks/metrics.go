package callbacks

import (
	"errors"
	"fmt"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/signing"
)

// Values of the "result" label of callbacks_total beyond the four store
// results: a request that never reached the store, and one whose store call
// failed.
const (
	resultBadSignature = "bad_signature"
	resultInvalid      = "invalid"
	resultError        = "error"
)

// signatureReasons are the values of the "reason" label of
// callback_signature_failures_total, one per way a signature can fail.
var signatureReasons = []string{"missing", "malformed", "stale", "mismatch"}

// signatureReason names why Verify refused a request. It is for metrics and
// logs only: the answer to the caller is the same for every reason.
func signatureReason(err error) string {
	switch {
	case errors.Is(err, signing.ErrMissing):
		return "missing"
	case errors.Is(err, signing.ErrMalformed):
		return "malformed"
	case errors.Is(err, signing.ErrStale):
		return "stale"
	case errors.Is(err, signing.ErrMismatch):
		return "mismatch"
	default:
		// Verify returns only the four above; a new one must not mint a new
		// label value unnoticed.
		return "mismatch"
	}
}

type metrics struct {
	total    *prometheus.CounterVec
	apply    *prometheus.HistogramVec
	sigFails *prometheus.CounterVec
}

// newMetrics registers the intake's metrics on reg (nothing is registered when
// reg is nil, so the numbers still count but are not exposed). A name already
// taken on reg is an error, and what was registered before it is removed
// again, so a failed New leaves reg as it found it.
//
// Every series is created up front, so a dashboard sees 0 rather than a gap
// before the first callback of each kind.
func newMetrics(reg prometheus.Registerer) (*metrics, error) {
	m := &metrics{
		total: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "callbacks_total",
			Help: "Delivery callbacks received, by channel and result: applied, duplicate, stale, ignored, bad_signature, invalid (rejected before the store) or error (the store failed).",
		}, []string{"channel", "result"}),
		apply: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "callback_apply_seconds",
			Help:    "Time the store took to apply one delivery callback, including failed attempts.",
			Buckets: []float64{0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5},
		}, []string{"channel"}),
		sigFails: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "callback_signature_failures_total",
			Help: "Delivery callbacks refused for their signature, by channel and reason: missing, malformed, stale or mismatch.",
		}, []string{"channel", "reason"}),
	}
	for _, ch := range []domain.Channel{domain.ChannelSMS, domain.ChannelEmail} {
		for _, result := range []string{
			string(store.ResultApplied), string(store.ResultDuplicate), string(store.ResultStale), string(store.ResultIgnored),
			resultBadSignature, resultInvalid, resultError,
		} {
			m.total.WithLabelValues(string(ch), result)
		}
		m.apply.WithLabelValues(string(ch))
		for _, reason := range signatureReasons {
			m.sigFails.WithLabelValues(string(ch), reason)
		}
	}
	if reg == nil {
		return m, nil
	}
	var registered []prometheus.Collector
	for _, c := range []prometheus.Collector{m.total, m.apply, m.sigFails} {
		if err := reg.Register(c); err != nil {
			for _, done := range registered {
				reg.Unregister(done)
			}
			return nil, fmt.Errorf("register callback metrics: %w", err)
		}
		registered = append(registered, c)
	}
	return m, nil
}

func (m *metrics) count(ch domain.Channel, result string) {
	m.total.WithLabelValues(string(ch), result).Inc()
}

func (m *metrics) observeApply(ch domain.Channel, d time.Duration) {
	m.apply.WithLabelValues(string(ch)).Observe(d.Seconds())
}

func (m *metrics) signatureFailed(ch domain.Channel, reason string) {
	m.sigFails.WithLabelValues(string(ch), reason).Inc()
	m.count(ch, resultBadSignature)
}
