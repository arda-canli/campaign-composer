package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/arda-canli/campaign-composer/internal/auth"
	"github.com/arda-canli/campaign-composer/internal/campaign/approval"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

// approveRequest is the body of POST /v1/campaigns/{id}/approve. It carries
// the version, and optionally when to send: who approves is the signed-in user,
// and a body that tries to say otherwise is refused as an unknown field.
type approveRequest struct {
	Version *int `json:"version"`
	// SendAt is an RFC 3339 time with an offset; absent or null sends now.
	SendAt *string `json:"send_at"`
}

// approvalProblem is the 422 of a campaign that cannot be approved as it
// stands.
type approvalProblem struct {
	extendedProblem
	// Issues are the problems of the copy, checked against the audience as it
	// is now.
	Issues []issueView `json:"issues"`
	// RuleIssues are the CRM's reasons for refusing the audience rule.
	RuleIssues []issueView `json:"rule_issues"`
	// Reason explains the rest: no rule, no copy, an empty audience.
	Reason string `json:"reason"`
}

// approve approves a draft. The work after the decision (materialising the
// audience, sending) is asynchronous, hence 202: the campaign comes back
// approving and the live stream tells the rest.
func (a *API) approve(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		notFound(w, r, "campaign")
		return
	}
	user, ok := auth.UserFrom(r.Context())
	if !ok {
		// require guarantees a user; refusing here keeps an approval from ever
		// being recorded without one if the wiring is wrong.
		problem(w, r, http.StatusUnauthorized, CodeUnauthorized, "sign in to continue")
		return
	}
	var req approveRequest
	if !decodeBody(w, r, &req) {
		return
	}
	var fe fieldErrors
	switch {
	case req.Version == nil:
		fe.add("version", fieldRequired, "send the version of the draft you reviewed")
	case *req.Version < 1:
		fe.add("version", fieldOutOfRange, "version must be at least 1, got %d", *req.Version)
	}
	if fe.reject(w, r) {
		return
	}
	var sendAt *time.Time
	if req.SendAt != nil {
		// Strict RFC 3339: the offset is required, so a time can never be read
		// in the server's zone by accident. A malformed one is a bad request,
		// not a problem with the campaign.
		at, err := time.Parse(time.RFC3339, *req.SendAt)
		if err != nil {
			problem(w, r, http.StatusBadRequest, CodeInvalidRequest, "send_at must be an RFC 3339 time with an offset, for example 2026-12-01T09:00:00+03:00")
			return
		}
		sendAt = &at
	}

	c, err := a.approver.Approve(r.Context(), id, user.DisplayName, *req.Version, sendAt)
	var (
		refused *approval.ValidationError
		down    *approval.DependencyError
	)
	switch {
	case err == nil:
		a.metrics.approval(resultApproved)
		if sendAt != nil {
			a.metrics.scheduled.Inc()
		}
		// Counts are zero: the campaign has just been approved and nothing is
		// materialised yet. The live stream carries the numbers from here.
		httpx.WriteJSON(w, http.StatusAccepted, newCampaignView(c, domain.NewCounts(), a.clock.Now()))
	case errors.As(err, &refused) && refused.Code == approval.SendAtOutOfRange:
		a.metrics.approval(resultNotApprovable)
		httpx.WriteProblem(w, r, httpx.Problem{
			Status: http.StatusUnprocessableEntity, Code: approval.SendAtOutOfRange, Detail: refused.Reason,
			Errors: []httpx.FieldError{{Field: "send_at", Code: approval.SendAtOutOfRange, Message: refused.Reason}},
		})
	case errors.As(err, &refused):
		a.metrics.approval(resultNotApprovable)
		writeExtended(w, r, approvalProblem{
			extendedProblem: newExtended(r, CodeNotApprovable, "the campaign cannot be approved as it stands"),
			Issues:          contentIssues(refused), RuleIssues: ruleIssues(refused), Reason: refused.Reason,
		})
	case errors.As(err, &down):
		a.metrics.approval(resultUnavailable)
		a.crmUnavailable(w, r, "approve", err)
	default:
		result := a.storeFailure(w, r, "approve", "campaign", err)
		a.metrics.approval(result)
	}
}

func contentIssues(e *approval.ValidationError) []issueView {
	out := make([]issueView, 0, len(e.Content))
	for _, i := range e.Content {
		out = append(out, issueView{Field: i.Field, Code: i.Code, Message: i.Message})
	}
	return out
}

func ruleIssues(e *approval.ValidationError) []issueView {
	out := make([]issueView, 0, len(e.Rule))
	for _, fe := range e.Rule {
		out = append(out, issueView{Field: "rule." + fe.Path, Code: fe.Code, Message: fe.Message})
	}
	return out
}

// unscheduleRequest is the body of POST /v1/campaigns/{id}/unschedule: the
// version of the scheduled campaign the marketer was looking at.
type unscheduleRequest struct {
	Version *int `json:"version"`
}

// unschedule takes a scheduled campaign back to an unapproved draft. It is
// refused with 409 unless the campaign is scheduled at that very version, which
// is how it loses, cleanly, to a campaign that has just started.
func (a *API) unschedule(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		notFound(w, r, "campaign")
		return
	}
	var req unscheduleRequest
	if !decodeBody(w, r, &req) {
		return
	}
	var fe fieldErrors
	switch {
	case req.Version == nil:
		fe.add("version", fieldRequired, "send the version of the scheduled campaign you saw")
	case *req.Version < 1:
		fe.add("version", fieldOutOfRange, "version must be at least 1, got %d", *req.Version)
	}
	if fe.reject(w, r) {
		return
	}
	c, err := a.store.Unschedule(r.Context(), id, *req.Version)
	if err != nil {
		a.storeFailure(w, r, "unschedule", "campaign", err)
		return
	}
	a.metrics.unscheduled.Inc()
	httpx.WriteJSON(w, http.StatusOK, newCampaignView(c, domain.NewCounts(), a.clock.Now()))
}
