package sender

import (
	"errors"
	"fmt"

	"github.com/prometheus/client_golang/prometheus"
)

// consentMetrics are the consent batcher's metrics.
type consentMetrics struct {
	batchSize *prometheus.HistogramVec
	calls     *prometheus.CounterVec
}

func newConsentMetrics(reg prometheus.Registerer) *consentMetrics {
	m := &consentMetrics{
		batchSize: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "consent_batch_size",
			Help: "Distinct customers per consent check call. Near 1 means batching is not happening; near 100 means the window is full every time.",
			// The batch limit is crm's 100.
			Buckets: []float64{1, 2, 5, 10, 20, 50, 100},
		}, []string{"channel"}),
		calls: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "consent_calls_total",
			Help: "Consent check calls to crm, by channel and result (ok or error).",
		}, []string{"channel", "result"}),
	}
	reg.MustRegister(m.batchSize, m.calls)
	return m
}

// Outcomes of a send job, the values of the outcome label on
// sender_jobs_total.
const (
	outcomeAccepted       = "accepted"
	outcomeReplayed       = "replayed"
	outcomeAlreadyDone    = "already_done"
	outcomeSkippedConsent = "skipped_consent"
	outcomeRateLimited    = "rate_limited"
	outcomeRejected       = "rejected"
	outcomeUnavailable    = "unavailable"
	outcomeFailedFinal    = "failed_final"
	outcomeTooLong        = "too_long"
	outcomeSnoozedPacer   = "snoozed_pacer"
	outcomeNotFound       = "not_found"
)

// senderMetrics are the send worker's metrics.
type senderMetrics struct {
	jobs     *prometheus.CounterVec
	provider *prometheus.HistogramVec
	paused   *prometheus.CounterVec
}

func newSenderMetrics(reg prometheus.Registerer) (*senderMetrics, error) {
	m := &senderMetrics{
		jobs: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "sender_jobs_total",
			Help: "Send jobs finished, by channel and outcome. A job that is retried or snoozed counts once per run.",
		}, []string{"channel", "outcome"}),
		provider: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "sender_provider_seconds",
			Help: "Time of the call to the SMS or email service, by channel and result.",
			// Mock mode answers in milliseconds; a real provider, or a
			// stalled one, in up to the client timeout.
			Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10},
		}, []string{"channel", "result"}),
		paused: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "sender_channel_paused_total",
			Help: "Times a 429 from the service paused a whole channel, by channel. Pauses the pacer could not record are not counted.",
		}, []string{"channel"}),
	}
	if err := errors.Join(reg.Register(m.jobs), reg.Register(m.provider), reg.Register(m.paused)); err != nil {
		return nil, fmt.Errorf("register sender metrics: %w", err)
	}
	return m, nil
}
