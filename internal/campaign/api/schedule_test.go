package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/arda-canli/campaign-composer/internal/campaign/approval"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

// Scheduled sending (D-023), as the UI meets it.

func (f *fixture) unschedule(id uuid.UUID, body any) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.do(http.MethodPost, "/v1/campaigns/"+id.String()+"/unschedule", body)
}

// seedScheduled stores campaign n as a draft and schedules it for sendAt.
func (f *fixture) seedScheduled(n uint, sendAt time.Time) domain.Campaign {
	f.t.Helper()
	c := f.seed(n, nil)
	err := f.env.Store.InTx(f.t.Context(), func(tx pgx.Tx) error {
		return f.env.Store.ScheduleCampaign(f.t.Context(), tx, c.ID, c.Version, store.Schedule{
			ApprovedBy: demoName, ApprovedAt: epoch, SendAt: sendAt, ScheduleID: uuid.New(),
		})
	})
	if err != nil {
		f.t.Fatalf("ScheduleCampaign: %v", err)
	}
	got, err := f.env.Store.GetCampaign(f.t.Context(), c.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return got
}

// Acceptance 12: send_at reaches the approver, as the instant the offset names.
func TestApprove_SendAtIsParsedWithItsOffsetAndPassedOn(t *testing.T) {
	f := newFixture(t)
	id := uuid.New()
	sendAt := time.Date(2026, 12, 1, 9, 0, 0, 0, time.FixedZone("", 3*3600))
	f.approver.script(func(c approveCall) (domain.Campaign, error) {
		at := c.SendAt.UTC() // the store answers in UTC
		return domain.Campaign{ID: c.ID, Name: "n", Brief: "b", Status: domain.StatusScheduled, Version: c.Version + 1,
			SendAt: &at, ApprovedBy: c.Approver, ApprovedAt: &at, CreatedAt: epoch, UpdatedAt: epoch}, nil
	})

	rec := f.approve(id, map[string]any{"version": 3, "send_at": "2026-12-01T09:00:00+03:00"})

	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202; body: %s", rec.Code, rec.Body)
	}
	calls := f.approver.asked()
	if len(calls) != 1 || calls[0].SendAt == nil || !calls[0].SendAt.Equal(sendAt) {
		t.Fatalf("the approver was asked %+v, want send_at %v", calls, sendAt)
	}
	got := decode[campaignJSON](t, rec)
	if got.Status != "scheduled" || got.SendAt == nil || *got.SendAt != "2026-12-01T06:00:00Z" {
		t.Errorf("campaign = status %q send_at %v; want scheduled at 2026-12-01T06:00:00Z", got.Status, got.SendAt)
	}
	if n := metric(t, f, "campaigns_scheduled_total", nil); n != 1 {
		t.Errorf("campaigns_scheduled_total = %v, want 1", n)
	}
	if n := metric(t, f, "campaign_api_approvals_total", map[string]string{"result": "approved"}); n != 1 {
		t.Errorf("approvals approved = %v, want 1", n)
	}
}

func TestApprove_WithoutSendAtTheApproverGetsNone(t *testing.T) {
	f := newFixture(t)

	f.approve(uuid.New(), map[string]any{"version": 1})

	if calls := f.approver.asked(); len(calls) != 1 || calls[0].SendAt != nil {
		t.Errorf("approver calls = %+v, want one with no send_at", calls)
	}
	if n := metric(t, f, "campaigns_scheduled_total", nil); n != 0 {
		t.Errorf("campaigns_scheduled_total = %v after a send-now approval", n)
	}
}

// Acceptance 2 (API half): a send_at that is not an RFC 3339 time with an
// offset is a malformed request, not a validation problem of the campaign.
func TestApprove_AMalformedSendAtIsA400AndNothingIsAsked(t *testing.T) {
	for name, sendAt := range map[string]any{
		"words":             "tomorrow morning",
		"no offset":         "2026-12-01T09:00:00",
		"a date only":       "2026-12-01",
		"a number":          1764576000,
		"an empty string":   "",
		"an impossible day": "2026-02-30T09:00:00Z",
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)

			rec := f.approve(uuid.New(), map[string]any{"version": 1, "send_at": sendAt})

			wantProblem(t, rec, http.StatusBadRequest, "invalid_request")
			if calls := f.approver.asked(); len(calls) != 0 {
				t.Errorf("the approver was called: %+v", calls)
			}
		})
	}
}

func TestApprove_ASendAtOfNullMeansSendNow(t *testing.T) {
	f := newFixture(t)

	rec := f.approve(uuid.New(), `{"version":1,"send_at":null}`)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
	}
	if calls := f.approver.asked(); len(calls) != 1 || calls[0].SendAt != nil {
		t.Errorf("approver calls = %+v, want one with no send_at", calls)
	}
}

func TestApprove_ASendAtOutOfRangeIsA422WithItsOwnCode(t *testing.T) {
	f := newFixture(t)
	f.approver.script(func(approveCall) (domain.Campaign, error) {
		return domain.Campaign{}, &approval.ValidationError{Code: approval.SendAtOutOfRange, Reason: "the send time must be from 1m0s to 720h0m0s from now"}
	})

	rec := f.approve(uuid.New(), map[string]any{"version": 1, "send_at": "2026-12-01T09:00:00Z"})

	p := wantProblem(t, rec, http.StatusUnprocessableEntity, "send_at_out_of_range")
	if len(p.Errors) != 1 || p.Errors[0].Field != "send_at" || p.Errors[0].Code != "send_at_out_of_range" {
		t.Errorf("errors = %+v, want one on send_at", p.Errors)
	}
	if n := metric(t, f, "campaign_api_approvals_total", map[string]string{"result": "not_approvable"}); n != 1 {
		t.Errorf("approvals not_approvable = %v, want 1", n)
	}
	if n := metric(t, f, "campaigns_scheduled_total", nil); n != 0 {
		t.Errorf("campaigns_scheduled_total = %v for a refusal", n)
	}
}

// Acceptance 12: approving, editing and composing a scheduled campaign are
// refused with a code of their own, so the UI says "unschedule it first"
// instead of "reload".
func TestScheduled_ApprovePatchAreRefusedWithTheScheduledCode(t *testing.T) {
	f := newFixture(t)
	c := f.seedScheduled(1, epoch.Add(2*time.Hour))
	f.approver.script(func(approveCall) (domain.Campaign, error) {
		return domain.Campaign{}, store.ErrScheduled
	})

	wantProblem(t, f.approve(c.ID, map[string]any{"version": c.Version}), http.StatusConflict, "scheduled")
	wantProblem(t, f.patch(c.ID, map[string]any{"version": c.Version, "name": "x"}), http.StatusConflict, "scheduled")
	wantProblem(t, f.do(http.MethodPost, "/v1/campaigns/"+c.ID.String()+"/check", map[string]any{"version": c.Version}), http.StatusConflict, "scheduled")
}

// Acceptance 12.
func TestUnschedule_ReturnsTheCampaignAsAnUnapprovedDraft(t *testing.T) {
	f := newFixture(t)
	sendAt := epoch.Add(2 * time.Hour)
	c := f.seedScheduled(1, sendAt)
	got := decode[campaignJSON](t, f.do(http.MethodGet, "/v1/campaigns/"+c.ID.String(), nil))
	if got.Status != "scheduled" || got.SendAt == nil || *got.SendAt != rfc3339(sendAt) {
		t.Fatalf("the scheduled campaign = status %q send_at %v", got.Status, got.SendAt)
	}

	rec := f.unschedule(c.ID, map[string]any{"version": c.Version})

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body)
	}
	after := decode[campaignJSON](t, rec)
	if after.Status != "draft" || after.Version != c.Version+1 || after.SendAt != nil || after.ApprovedBy != nil || after.ApprovedAt != nil {
		t.Errorf("campaign = status %q version %d send_at %v approved_by %v approved_at %v; want an unapproved draft at version %d",
			after.Status, after.Version, after.SendAt, after.ApprovedBy, after.ApprovedAt, c.Version+1)
	}
	if diff := cmp.Diff(campaignKeys, keysOf(t, rec.Body.Bytes())); diff != "" {
		t.Errorf("keys of a Campaign (-want +got):\n%s", diff)
	}
	if n := metric(t, f, "campaigns_unscheduled_total", nil); n != 1 {
		t.Errorf("campaigns_unscheduled_total = %v, want 1", n)
	}
}

func TestUnschedule_RefusesWhatIsNotScheduledAtThatVersion(t *testing.T) {
	f := newFixture(t)
	scheduled := f.seedScheduled(1, epoch.Add(2*time.Hour))
	draft := f.seed(2, nil)

	wantProblem(t, f.unschedule(scheduled.ID, map[string]any{"version": scheduled.Version - 1}), http.StatusConflict, "conflict")
	wantProblem(t, f.unschedule(draft.ID, map[string]any{"version": draft.Version}), http.StatusConflict, "conflict")
	wantProblem(t, f.unschedule(uuid.New(), map[string]any{"version": 1}), http.StatusNotFound, "not_found")
	wantProblem(t, f.do(http.MethodPost, "/v1/campaigns/not-an-id/unschedule", map[string]any{"version": 1}), http.StatusNotFound, "not_found")
	if n := metric(t, f, "campaigns_unscheduled_total", nil); n != 0 {
		t.Errorf("campaigns_unscheduled_total = %v after refusals", n)
	}
	if got, _ := f.env.Store.GetCampaign(t.Context(), scheduled.ID); got.Status != domain.StatusScheduled {
		t.Errorf("the scheduled campaign is %s after refused unschedules", got.Status)
	}
}

func TestUnschedule_NeedsAVersionAndKnowsNoOtherField(t *testing.T) {
	f := newFixture(t)
	c := f.seedScheduled(1, epoch.Add(2*time.Hour))

	p := wantProblem(t, f.unschedule(c.ID, map[string]any{}), http.StatusUnprocessableEntity, "invalid_request")
	if len(p.Errors) != 1 || p.Errors[0].Field != "version" || p.Errors[0].Code != "required" {
		t.Errorf("errors = %+v, want version required", p.Errors)
	}
	wantProblem(t, f.unschedule(c.ID, map[string]any{"version": 0}), http.StatusUnprocessableEntity, "invalid_request")
	wantProblem(t, f.unschedule(c.ID, `{"version":1,"send_at":"2026-12-01T09:00:00Z"}`), http.StatusBadRequest, "invalid_request")
}

// Acceptance 12: send_at is in the campaign view and in the list, and null for
// a campaign that is not scheduled.
func TestScheduled_SendAtIsInTheViewAndTheList(t *testing.T) {
	f := newFixture(t)
	sendAt := epoch.Add(30 * time.Hour)
	scheduled := f.seedScheduled(1, sendAt)
	draft := f.seed(2, nil)

	list := decode[listJSON](t, f.do(http.MethodGet, "/v1/campaigns", nil))

	byID := map[string]summaryJSON{}
	for _, c := range list.Campaigns {
		byID[c.ID] = c
	}
	if s := byID[scheduled.ID.String()]; s.Status != "scheduled" || s.SendAt == nil || *s.SendAt != rfc3339(sendAt) {
		t.Errorf("scheduled summary = status %q send_at %v, want scheduled at %s", s.Status, s.SendAt, rfc3339(sendAt))
	}
	if d := byID[draft.ID.String()]; d.SendAt != nil {
		t.Errorf("a draft's summary send_at = %v, want null", d.SendAt)
	}
	view := decode[campaignJSON](t, f.do(http.MethodGet, "/v1/campaigns/"+draft.ID.String(), nil))
	if view.SendAt != nil {
		t.Errorf("a draft's send_at = %v, want null", view.SendAt)
	}
}

// The report shows the estimate beside the fresh count: the view carries it,
// null for a campaign that was never scheduled.
func TestCampaignView_ExposesTheScheduledAudience(t *testing.T) {
	f := newFixture(t)
	draft := f.seed(1, nil)
	sched := f.seedScheduled(2, epoch.Add(time.Hour))

	type view struct {
		ScheduledAudience *domain.Audience `json:"scheduled_audience"`
	}
	raw := f.do(http.MethodGet, "/v1/campaigns/"+draft.ID.String(), nil)
	if !strings.Contains(raw.Body.String(), `"scheduled_audience":null`) {
		t.Errorf("draft body = %s, want an explicit null scheduled_audience", raw.Body)
	}
	got := decode[view](t, f.do(http.MethodGet, "/v1/campaigns/"+sched.ID.String(), nil))
	if got.ScheduledAudience == nil || !cmp.Equal(got.ScheduledAudience, sched.ScheduledAudience) {
		t.Errorf("scheduled view audience = %+v, want %+v", got.ScheduledAudience, sched.ScheduledAudience)
	}
}
