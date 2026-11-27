package approval

import (
	"errors"
	"fmt"

	"github.com/prometheus/client_golang/prometheus"
)

// Outcomes of one materialise page, the values of the outcome label on
// materialize_pages_total.
const (
	// pageWritten: the page was written and its follow-up queued.
	pageWritten = "written"
	// pageStale: the campaign was no longer approving, so the job did nothing.
	pageStale = "stale"
	// pageRetry: the CRM could not serve the page; River will try again.
	pageRetry = "retry"
	// pageCampaignFailed: the campaign was marked failed.
	pageCampaignFailed = "campaign_failed"
)

type workerMetrics struct {
	pages    *prometheus.CounterVec
	messages *prometheus.CounterVec
}

func newWorkerMetrics(reg prometheus.Registerer) (*workerMetrics, error) {
	m := &workerMetrics{
		pages: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "materialize_pages_total",
			Help: "Materialise page jobs finished, by channel and outcome (written, stale, retry or campaign_failed).",
		}, []string{"channel", "outcome"}),
		messages: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "materialize_messages_total",
			Help: "Message rows newly written by materialisation, by channel and state: queued to be sent, or failed because the text rendered too long.",
		}, []string{"channel", "state"}),
	}
	if err := errors.Join(reg.Register(m.pages), reg.Register(m.messages)); err != nil {
		return nil, fmt.Errorf("register materialize metrics: %w", err)
	}
	return m, nil
}
