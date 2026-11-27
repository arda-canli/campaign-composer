package api_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/approval"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/content"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

func (f *fixture) approve(id uuid.UUID, body any) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.do(http.MethodPost, "/v1/campaigns/"+id.String()+"/approve", body)
}

// Row 7: approval records who approved, and every refusal has its status.
func TestApprove_TheApproverIsTheSignedInUserNeverTheBody(t *testing.T) {
	f := newFixture(t)
	id := uuid.New()

	rec := f.approve(id, map[string]any{"version": 3})

	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202; body: %s", rec.Code, rec.Body)
	}
	want := []approveCall{{ID: id, Approver: demoName, Version: 3}}
	if diff := cmp.Diff(want, f.approver.asked()); diff != "" {
		t.Errorf("what the approver was asked (-want +got):\n%s", diff)
	}
	got := decode[campaignJSON](t, rec)
	if got.Status != "approving" || got.ApprovedBy == nil || *got.ApprovedBy != demoName || got.ApprovedAt == nil {
		t.Errorf("campaign = status %q, approved_by %v, approved_at %v; want approving and the user", got.Status, got.ApprovedBy, got.ApprovedAt)
	}
	if diff := cmp.Diff(campaignKeys, keysOf(t, rec.Body.Bytes())); diff != "" {
		t.Errorf("keys of a Campaign (-want +got):\n%s", diff)
	}
	for _, ch := range []string{"sms", "email"} {
		for _, s := range stateNames {
			if n, ok := got.Counts[ch][s]; !ok || n != 0 {
				t.Errorf("counts[%s][%s] = %d, present %v; want a present zero", ch, s, n, ok)
			}
		}
	}
	if n := metric(t, f, "campaign_api_approvals_total", map[string]string{"result": "approved"}); n != 1 {
		t.Errorf("approvals approved = %v, want 1", n)
	}
}

func TestApprove_ABodyThatTriesToNameTheApproverIsRefused(t *testing.T) {
	f := newFixture(t)

	rec := f.approve(uuid.New(), `{"version":1,"approver":"Mallory"}`)

	wantProblem(t, rec, http.StatusBadRequest, "invalid_request")
	if calls := f.approver.asked(); len(calls) != 0 {
		t.Errorf("the approver was called with %+v although the body was refused", calls)
	}
}

func TestApprove_MapsEveryApprovalErrorToItsStatus(t *testing.T) {
	validation := &approval.ValidationError{
		Content: []content.Issue{{Field: "sms_body", Code: "too_long_worst_case", Message: "sms body could reach 163 characters"}},
		Rule:    []segment.FieldError{{Path: "conditions[0].values[0]", Code: "unknown_value", Message: "unknown city"}},
		Reason:  "audience is empty",
	}
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
		result     string
	}{
		{"not approvable", validation, http.StatusUnprocessableEntity, "not_approvable", "not_approvable"},
		{"not approvable, wrapped", fmt.Errorf("approve: %w", validation), http.StatusUnprocessableEntity, "not_approvable", "not_approvable"},
		{"the CRM cannot answer", &approval.DependencyError{Err: errors.New("dial tcp 10.1.2.3:8070: refused")}, http.StatusServiceUnavailable, "unavailable", "unavailable"},
		{"not found", fmt.Errorf("campaign x: %w", store.ErrNotFound), http.StatusNotFound, "not_found", "not_found"},
		{"conflict", fmt.Errorf("campaign x is approving at version 2: %w", store.ErrConflict), http.StatusConflict, "conflict", "conflict"},
		{"anything else", errors.New("pq: connection to 10.1.2.3 lost"), http.StatusInternalServerError, "internal", "error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.approver.script(func(approveCall) (domain.Campaign, error) { return domain.Campaign{}, tt.err })

			rec := f.approve(uuid.New(), map[string]any{"version": 1})

			p := wantProblem(t, rec, tt.wantStatus, tt.wantCode)
			if strings.Contains(rec.Body.String(), "10.1.2.3") {
				t.Errorf("the response leaks an internal error text: %s", rec.Body)
			}
			if n := metric(t, f, "campaign_api_approvals_total", map[string]string{"result": tt.result}); n != 1 {
				t.Errorf("approvals %s = %v, want 1", tt.result, n)
			}
			if tt.wantCode != "not_approvable" {
				return
			}
			if diff := cmp.Diff([]issueJSON{{Field: "sms_body", Code: "too_long_worst_case", Message: "sms body could reach 163 characters"}}, p.Issues); diff != "" {
				t.Errorf("issues (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff([]issueJSON{{Field: "rule.conditions[0].values[0]", Code: "unknown_value", Message: "unknown city"}}, p.RuleIssues); diff != "" {
				t.Errorf("rule_issues (-want +got):\n%s", diff)
			}
			if p.Reason != "audience is empty" {
				t.Errorf("reason = %q, want %q", p.Reason, "audience is empty")
			}
		})
	}
}

func TestApprove_ANotApprovableAnswerAlwaysHasAllThreeMembers(t *testing.T) {
	f := newFixture(t)
	f.approver.script(func(approveCall) (domain.Campaign, error) {
		return domain.Campaign{}, &approval.ValidationError{Reason: "the campaign has no audience rule"}
	})

	rec := f.approve(uuid.New(), map[string]any{"version": 1})

	wantProblem(t, rec, http.StatusUnprocessableEntity, "not_approvable")
	body := rec.Body.String()
	for _, want := range []string{`"issues":[]`, `"rule_issues":[]`, `"reason":"the campaign has no audience rule"`} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %s: %s", want, body)
		}
	}
}

func TestApprove_RefusesMalformedRequests(t *testing.T) {
	f := newFixture(t)
	tests := []struct {
		name string
		path string
		body any
		want int
		code string
	}{
		{"no version", "/v1/campaigns/" + uuid.NewString() + "/approve", `{}`, http.StatusUnprocessableEntity, "invalid_request"},
		{"version 0", "/v1/campaigns/" + uuid.NewString() + "/approve", `{"version":0}`, http.StatusUnprocessableEntity, "invalid_request"},
		{"not JSON", "/v1/campaigns/" + uuid.NewString() + "/approve", `{"version":`, http.StatusBadRequest, "invalid_request"},
		{"a malformed id", "/v1/campaigns/not-a-uuid/approve", `{"version":1}`, http.StatusNotFound, "not_found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantProblem(t, f.do(http.MethodPost, tt.path, tt.body), tt.want, tt.code)
		})
	}
	if calls := f.approver.asked(); len(calls) != 0 {
		t.Errorf("the approver was called for refused requests: %+v", calls)
	}
}
