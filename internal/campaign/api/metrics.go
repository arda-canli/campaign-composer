package api

import (
	"fmt"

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
	edits     *prometheus.CounterVec
	approvals *prometheus.CounterVec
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
		edits: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "campaign_api_draft_edits_total",
			Help: "Draft edits and dry-run checks, by op (patch or check) and result: ok, invalid (the marketer has something to fix), conflict, not_found, unavailable (the CRM could not answer) or error.",
		}, []string{"op", "result"}),
		approvals: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "campaign_api_approvals_total",
			Help: "Approval requests, by result: approved, not_approvable, conflict, not_found, unavailable or error.",
		}, []string{"result"}),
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
	for _, c := range []prometheus.Collector{m.edits, m.approvals} {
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
