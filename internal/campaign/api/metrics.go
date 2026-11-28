package api

import (
	"fmt"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// Values of the "op" label of campaign_api_draft_edits_total.
const (
	opPatch = "patch"
	opCheck = "check"
)

// Values of the "result" label.
const (
	resultOK          = "ok"
	resultInvalid     = "invalid"
	resultConflict    = "conflict"
	resultNotFound    = "not_found"
	resultUnavailable = "unavailable"
	resultError       = "error"

	resultApproved      = "approved"
	resultNotApprovable = "not_approvable"
)

type metrics struct {
	scheduled   prometheus.Counter
	unscheduled prometheus.Counter
	edits       *prometheus.CounterVec
	approvals   *prometheus.CounterVec
	funnels     *prometheus.HistogramVec
}

// newMetrics registers the API's metrics on reg (nothing is registered when
// reg is nil, so the numbers still count but are not exposed). A name already
// taken on reg is an error and what was registered before it is removed again,
// so a failed New leaves reg as it found it. Every series is created up front,
// so a dashboard reads 0 rather than a gap.
//
// HTTP request counts and latencies are the server chain's job; these count
// what a request means for the marketer.
func newMetrics(reg prometheus.Registerer) (*metrics, error) {
	m := &metrics{
		scheduled: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "campaigns_scheduled_total",
			Help: "Campaigns approved for a later send time.",
		}),
		unscheduled: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "campaigns_unscheduled_total",
			Help: "Scheduled campaigns the marketer took back to a draft.",
		}),
		edits: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "campaign_api_draft_edits_total",
			Help: "Draft edits and dry-run checks, by op (patch or check) and result: ok, invalid (the marketer has something to fix), conflict, not_found, unavailable (the CRM could not answer) or error.",
		}, []string{"op", "result"}),
		approvals: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "campaign_api_approvals_total",
			Help: "Approval requests, by result: approved, not_approvable, conflict, not_found, unavailable or error.",
		}, []string{"result"}),
		funnels: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "campaign_api_funnel_duration_seconds",
			Help: "How long the audience funnel took to count (up to 19 CRM counts, at most 4 at once), by result: ok or unavailable (a count failed or the deadline passed).",
			// From a warm CRM (tens of milliseconds) to the 3 s deadline.
			Buckets: []float64{.05, .1, .25, .5, 1, 2, 3},
		}, []string{"result"}),
	}
	for _, result := range []string{resultOK, resultUnavailable} {
		m.funnels.WithLabelValues(result)
	}
	for _, op := range []string{opPatch, opCheck} {
		for _, result := range []string{resultOK, resultInvalid, resultConflict, resultNotFound, resultUnavailable, resultError} {
			m.edits.WithLabelValues(op, result)
		}
	}
	for _, result := range []string{resultApproved, resultNotApprovable, resultConflict, resultNotFound, resultUnavailable, resultError} {
		m.approvals.WithLabelValues(result)
	}
	if reg == nil {
		return m, nil
	}
	var registered []prometheus.Collector
	for _, c := range []prometheus.Collector{m.edits, m.approvals, m.funnels, m.scheduled, m.unscheduled} {
		if err := reg.Register(c); err != nil {
			for _, done := range registered {
				reg.Unregister(done)
			}
			return nil, fmt.Errorf("register metrics: %w", err)
		}
		registered = append(registered, c)
	}
	return m, nil
}

func (m *metrics) edit(op, result string) { m.edits.WithLabelValues(op, result).Inc() }

func (m *metrics) approval(result string) { m.approvals.WithLabelValues(result).Inc() }

func (m *metrics) funnelDone(result string, took time.Duration) {
	m.funnels.WithLabelValues(result).Observe(took.Seconds())
}
