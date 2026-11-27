package api_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/api"
	"github.com/arda-canli/campaign-composer/internal/campaign/approval"
	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/content"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// Row 11: whatever the marketer wrote and whoever is on the list stays out of
// the logs, on the happy paths and on every failure path.
func TestPrivacy_NoBriefCopyOrAddressReachesTheLogs(t *testing.T) {
	const (
		briefMarker   = "BRIEF-MARKER-7731 Sadık Müşterilere özel"
		smsMarker     = "SMS-MARKER-9921"
		subjectMarker = "SUBJECT-MARKER-4410"
		bodyMarker    = "BODY-MARKER-5518"
	)
	f := newFixture(t, withProbes(
		api.Probe{Name: "crm", Mode: "live", Check: func(context.Context) error { return errors.New("connection refused") }},
	))
	created := f.create(briefMarker)
	id := mustParse(t, created.ID)

	// The edits: valid, refused for content, refused for the rule, CRM down,
	// stale, and the dry run.
	f.patch(id, map[string]any{"version": 1, "rule": istanbul("istanbul"), "sms_body": smsMarker + " {{first_name}}", "email_subject": subjectMarker, "email_body": bodyMarker})
	f.patch(id, map[string]any{"version": 2, "sms_body": smsMarker + " {{surname}}"})
	f.patch(id, map[string]any{"version": 2, "sms_body": smsMarker + strings.Repeat("a", 200)})
	f.patch(id, map[string]any{"version": 1, "sms_body": smsMarker})
	f.check(id, map[string]any{"sms_body": smsMarker + " {{surname}}", "email_subject": subjectMarker})
	f.crm.script(func(segment.Rule) (crmclient.Count, error) {
		return crmclient.Count{}, &crmclient.UnavailableError{Status: 503}
	})
	f.patch(id, map[string]any{"version": 2, "rule": istanbul("istanbul"), "sms_body": smsMarker})
	f.check(id, map[string]any{"rule": istanbul("istanbul"), "sms_body": smsMarker})

	// Approval: every kind of answer, one of them quoting the copy.
	for _, err := range []error{
		nil,
		&approval.ValidationError{Content: []content.Issue{{Field: "sms_body", Code: "unknown_variable", Message: `unknown variable "` + smsMarker + `"`}}, Reason: "audience is empty"},
		&approval.DependencyError{Err: errors.New("crm unavailable: HTTP 503")},
		errors.New("something broke"),
	} {
		f.approver.script(func(approveCall) (domain.Campaign, error) {
			if err == nil {
				return domain.Campaign{ID: id, Status: domain.StatusApproving, Brief: briefMarker, Name: "n", SMSBody: smsMarker, ApprovedBy: demoName}, nil
			}
			return domain.Campaign{}, err
		})
		f.approve(id, map[string]any{"version": 2})
	}

	// Messages with real-looking addresses, one with an address in its error.
	c := f.sendingWithCopy(9)
	sms, email := f.recipient(c, 1, domain.ChannelSMS, domain.StateQueued), f.recipient(c, 2, domain.ChannelEmail, domain.StateQueued)
	failed := campaigntest.Message(c.ID, 3, domain.ChannelSMS, domain.StateFailed)
	failed.Address, failed.ErrorCode, failed.ErrorDetail = rawPhone, "provider_rejected", rawPhone+" is not a valid mobile number"
	f.env.Insert(t, failed)
	base := "/v1/campaigns/" + c.ID.String() + "/messages"
	f.do(http.MethodGet, base, nil)
	f.do(http.MethodGet, base+"?state=failed", nil)
	for _, m := range []uuid.UUID{sms.ID, email.ID, failed.ID} {
		f.do(http.MethodGet, base+"/"+m.String(), nil)
	}

	// The failure paths of the plumbing.
	f.do(http.MethodGet, "/v1/system", nil)
	f.spy.failWith("ListCampaigns", errors.New("connection reset"))
	f.do(http.MethodGet, "/v1/campaigns", nil)
	f.spy.failWith("CreateCampaign", errors.New("connection reset"))
	f.do(http.MethodPost, "/v1/campaigns", map[string]string{"brief": briefMarker})

	logs := f.logs.String()
	if !strings.Contains(logs, `"msg"`) {
		t.Fatal("nothing was logged at all; the test would prove nothing")
	}
	for _, secret := range []string{briefMarker, "BRIEF-MARKER", smsMarker, subjectMarker, bodyMarker, rawPhone, rawEmail, "905551234567", "elif.kaya", "Sadık"} {
		if strings.Contains(logs, secret) {
			t.Errorf("the logs contain %q:\n%s", secret, logs)
		}
	}
}
