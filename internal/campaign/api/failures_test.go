package api_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
)

// A database that fails is our side's problem: the marketer is told to try
// again, and the cause (which can name hosts and statements) stays in the log.
func TestStoreFailuresAreInternalErrorsWithoutTheCause(t *testing.T) {
	const cause = "pq: password authentication failed for user svc_campaign at 10.4.4.4"
	tests := []struct {
		name   string
		method string
		fail   string
		do     func(f *fixture, c domain.Campaign, m domain.Message) (string, string, any)
	}{
		{"create", "CreateCampaign", "CreateCampaign", func(*fixture, domain.Campaign, domain.Message) (string, string, any) {
			return http.MethodPost, "/v1/campaigns", map[string]string{"brief": "b"}
		}},
		{"list", "ListCampaigns", "ListCampaigns", func(*fixture, domain.Campaign, domain.Message) (string, string, any) {
			return http.MethodGet, "/v1/campaigns", nil
		}},
		{"list totals", "TotalsForCampaigns", "TotalsForCampaigns", func(*fixture, domain.Campaign, domain.Message) (string, string, any) {
			return http.MethodGet, "/v1/campaigns", nil
		}},
		{"get", "GetCampaign", "GetCampaign", func(_ *fixture, c domain.Campaign, _ domain.Message) (string, string, any) {
			return http.MethodGet, "/v1/campaigns/" + c.ID.String(), nil
		}},
		{"get counts", "CountsByState", "CountsByState", func(_ *fixture, c domain.Campaign, _ domain.Message) (string, string, any) {
			return http.MethodGet, "/v1/campaigns/" + c.ID.String(), nil
		}},
		{"patch", "UpdateDraft", "UpdateDraft", func(_ *fixture, c domain.Campaign, _ domain.Message) (string, string, any) {
			return http.MethodPatch, "/v1/campaigns/" + c.ID.String(), map[string]any{"version": 1, "name": "x"}
		}},
		{"messages", "ListMessages", "ListMessages", func(_ *fixture, c domain.Campaign, _ domain.Message) (string, string, any) {
			return http.MethodGet, "/v1/campaigns/" + c.ID.String() + "/messages", nil
		}},
		{"message", "GetMessage", "GetMessage", func(_ *fixture, c domain.Campaign, m domain.Message) (string, string, any) {
			return http.MethodGet, "/v1/campaigns/" + c.ID.String() + "/messages/" + m.ID.String(), nil
		}},
		{"message events", "DeliveryEventsFor", "DeliveryEventsFor", func(_ *fixture, c domain.Campaign, m domain.Message) (string, string, any) {
			return http.MethodGet, "/v1/campaigns/" + c.ID.String() + "/messages/" + m.ID.String(), nil
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			c := f.sendingWithCopy(1)
			m := f.recipient(c, 1, domain.ChannelSMS, domain.StateQueued)
			f.spy.failWith(tt.fail, errors.New(cause))
			method, path, body := tt.do(f, c, m)
			if tt.name == "patch" {
				// A draft to edit: the sending campaign above is not one.
				d := f.seed(2, nil)
				path = "/v1/campaigns/" + d.ID.String()
			}

			rec := f.do(method, path, body)

			wantProblem(t, rec, http.StatusInternalServerError, "internal")
			if strings.Contains(rec.Body.String(), "10.4.4.4") || strings.Contains(rec.Body.String(), "svc_campaign") {
				t.Errorf("the response leaks the cause: %s", rec.Body)
			}
			if !strings.Contains(f.logs.String(), "10.4.4.4") {
				t.Errorf("the cause must be in the log for the operator:\n%s", f.logs)
			}
		})
	}
}

func TestAnUnknownMessageOrCampaignIsNotFoundNotAnInternalError(t *testing.T) {
	f := newFixture(t)

	wantProblem(t, f.do(http.MethodGet, "/v1/campaigns/"+uuid.NewString()+"/messages/"+uuid.NewString(), nil), http.StatusNotFound, "not_found")
}
