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

// Results of a scheduled campaign's start, the values of the result label on
// schedule_promotions_total.
const (
	// promotionPromoted: this job moved the campaign from scheduled to approving.
	promotionPromoted = "promoted"
	// promotionJoined: the other channel's job had promoted it already.
	promotionJoined = "joined"
	// promotionEmpty: nobody could be reached, so the campaign went back to a draft.
	promotionEmpty = "audience_empty"
	// promotionCRMUnavailable: the CRM never answered, so it went back to a draft.
	promotionCRMUnavailable = "crm_unavailable"
	// promotionRuleRejected: the CRM no longer accepts the rule, so it went back to a draft.
	promotionRuleRejected = "rule_rejected"
)

type workerMetrics struct {
	pages      *prometheus.CounterVec
	messages   *prometheus.CounterVec
	promotions *prometheus.CounterVec
	stale      prometheus.Counter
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
		promotions: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "schedule_promotions_total",
			Help: "Scheduled campaigns' first materialise jobs finished, by result: promoted, joined (the other channel promoted it), audience_empty, crm_unavailable or rule_rejected.",
		}, []string{"result"}),
		stale: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "schedule_stale_jobs_total",
			Help: "Scheduled materialise jobs that fired for a campaign that is no longer on their schedule (unscheduled, rescheduled or already started) and cancelled themselves.",
		}),
	}
	for _, result := range []string{promotionPromoted, promotionJoined, promotionEmpty, promotionCRMUnavailable, promotionRuleRejected} {
		m.promotions.WithLabelValues(result)
	}
	if err := errors.Join(reg.Register(m.pages), reg.Register(m.messages), reg.Register(m.promotions), reg.Register(m.stale)); err != nil {
		return nil, fmt.Errorf("register materialize metrics: %w", err)
	}
	return m, nil
}
