package api_test

import (
	"net/http"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/crm/contract"
	"github.com/arda-canli/campaign-composer/internal/crm/crmtest"
)

func checkConsents(t *testing.T, srvPost func(string, any) response, channel string, ids ...uuid.UUID) []uuid.UUID {
	t.Helper()
	r := expect(t, srvPost("/v1/consents/check", contract.ConsentCheckRequest{Channel: channel, CustomerIDs: ids}), http.StatusOK)
	return decode[contract.ConsentCheckResponse](t, r).Consented
}

func TestConsentsCheck(t *testing.T) {
	srv := standard(t)
	postTo := func(path string, v any) response { return post(t, srv, path, v) }
	unknown := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	// ayse: both; bora: sms only; cem: email only; hakan declined both; deniz has no consent rows.
	ids := []uuid.UUID{crmtest.ID("ayse"), crmtest.ID("bora"), crmtest.ID("cem"), crmtest.ID("hakan"), crmtest.ID("deniz"), unknown}

	t.Run("sms", func(t *testing.T) {
		got := checkConsents(t, postTo, "sms", ids...)
		if diff := cmp.Diff([]uuid.UUID{crmtest.ID("ayse"), crmtest.ID("bora")}, got); diff != "" {
			t.Errorf("consented (-want +got):\n%s", diff)
		}
	})
	t.Run("email", func(t *testing.T) {
		got := checkConsents(t, postTo, "email", ids...)
		if diff := cmp.Diff([]uuid.UUID{crmtest.ID("ayse"), crmtest.ID("cem")}, got); diff != "" {
			t.Errorf("consented (-want +got):\n%s", diff)
		}
	})
	t.Run("nobody consented is an empty list, not null", func(t *testing.T) {
		r := expect(t, postTo("/v1/consents/check", contract.ConsentCheckRequest{Channel: "sms", CustomerIDs: []uuid.UUID{crmtest.ID("hakan")}}), http.StatusOK)
		if string(r.Body) != "{\"consented\":[]}\n" {
			t.Errorf("body = %q", r.Body)
		}
	})
	t.Run("no ids at all is fine", func(t *testing.T) {
		r := expect(t, send(t, srv, http.MethodPost, "/v1/consents/check", `{"channel":"sms","customer_ids":[]}`), http.StatusOK)
		if string(r.Body) != "{\"consented\":[]}\n" {
			t.Errorf("body = %q", r.Body)
		}
	})
}

func TestConsentsCheck_RejectsBadRequests(t *testing.T) {
	srv := standard(t)
	many := func(n int) []uuid.UUID {
		out := make([]uuid.UUID, n)
		for i := range out {
			out[i] = uuid.New()
		}
		return out
	}

	tests := []struct {
		name string
		req  contract.ConsentCheckRequest
		want []string
	}{
		{"101 ids", contract.ConsentCheckRequest{Channel: "sms", CustomerIDs: many(101)}, []string{"customer_ids too_many"}},
		{"unknown channel", contract.ConsentCheckRequest{Channel: "fax", CustomerIDs: many(1)}, []string{"channel invalid"}},
		{"no channel", contract.ConsentCheckRequest{CustomerIDs: many(1)}, []string{"channel required"}},
		{"both wrong", contract.ConsentCheckRequest{Channel: "fax", CustomerIDs: many(101)}, []string{"channel invalid", "customer_ids too_many"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := problem(t, post(t, srv, "/v1/consents/check", tc.req), http.StatusUnprocessableEntity, contract.CodeInvalidRequest)

			if diff := cmp.Diff(tc.want, fieldKeys(p.Errors)); diff != "" {
				t.Errorf("errors (-want +got):\n%s", diff)
			}
		})
	}
	t.Run("exactly 100 ids is fine", func(t *testing.T) {
		expect(t, post(t, srv, "/v1/consents/check", contract.ConsentCheckRequest{Channel: "sms", CustomerIDs: many(100)}), http.StatusOK)
	})
}

func TestUpdateConsents(t *testing.T) {
	t.Run("withdrawing takes effect for the next check and the next export", func(t *testing.T) {
		srv := standard(t)
		path := "/v1/customers/" + crmtest.ID("ayse").String() + "/consents"

		r := expect(t, send(t, srv, http.MethodPatch, path, `{"sms":false}`), http.StatusOK)

		if got := decode[contract.ConsentState](t, r); got != (contract.ConsentState{SMS: false, Email: true}) {
			t.Errorf("state = %+v, want sms withdrawn and email untouched", got)
		}
		postTo := func(p string, v any) response { return post(t, srv, p, v) }
		if got := checkConsents(t, postTo, "sms", crmtest.ID("ayse")); len(got) != 0 {
			t.Errorf("ayse still consents to sms: %v", got)
		}
		export := expect(t, post(t, srv, "/v1/audience/export", contract.ExportRequest{Rule: exampleRule(), Channel: "sms", Limit: 10}), http.StatusOK)
		if diff := cmp.Diff(idsOf("bora", "ece", "ilker"), idsFromRecipients(decode[contract.ExportPage](t, export))); diff != "" {
			t.Errorf("export after the withdrawal (-want +got):\n%s", diff)
		}
	})

	t.Run("granting, on both channels at once", func(t *testing.T) {
		srv := standard(t)
		path := "/v1/customers/" + crmtest.ID("hakan").String() + "/consents"

		r := expect(t, send(t, srv, http.MethodPatch, path, `{"sms":true,"email":true}`), http.StatusOK)

		if got := decode[contract.ConsentState](t, r); got != (contract.ConsentState{SMS: true, Email: true}) {
			t.Errorf("state = %+v, want both granted", got)
		}
	})

	t.Run("a customer who never answered is not consented, and can be granted", func(t *testing.T) {
		srv := standard(t)
		path := "/v1/customers/" + crmtest.ID("deniz").String() + "/consents"

		r := expect(t, send(t, srv, http.MethodPatch, path, `{"email":true}`), http.StatusOK)

		if got := decode[contract.ConsentState](t, r); got != (contract.ConsentState{SMS: false, Email: true}) {
			t.Errorf("state = %+v, want email only", got)
		}
	})
}

func TestUpdateConsents_RejectsBadRequests(t *testing.T) {
	srv := standard(t)
	ayse := "/v1/customers/" + crmtest.ID("ayse").String() + "/consents"

	t.Run("an unknown customer is a 404", func(t *testing.T) {
		path := "/v1/customers/" + uuid.New().String() + "/consents"

		problem(t, send(t, srv, http.MethodPatch, path, `{"sms":true}`), http.StatusNotFound, contract.CodeNotFound)
	})
	t.Run("nothing to change", func(t *testing.T) {
		p := problem(t, send(t, srv, http.MethodPatch, ayse, `{}`), http.StatusUnprocessableEntity, contract.CodeInvalidRequest)

		if diff := cmp.Diff([]string{"body required"}, fieldKeys(p.Errors)); diff != "" {
			t.Errorf("errors (-want +got):\n%s", diff)
		}
	})
	t.Run("an id that is no uuid", func(t *testing.T) {
		p := problem(t, send(t, srv, http.MethodPatch, "/v1/customers/ayse/consents", `{"sms":true}`), http.StatusUnprocessableEntity, contract.CodeInvalidRequest)

		if diff := cmp.Diff([]string{"id invalid"}, fieldKeys(p.Errors)); diff != "" {
			t.Errorf("errors (-want +got):\n%s", diff)
		}
	})
	t.Run("a flag that is no boolean", func(t *testing.T) {
		problem(t, send(t, srv, http.MethodPatch, ayse, `{"sms":"yes"}`), http.StatusBadRequest, contract.CodeInvalidRequest)
	})
	t.Run("an unknown channel", func(t *testing.T) {
		problem(t, send(t, srv, http.MethodPatch, ayse, `{"fax":true}`), http.StatusBadRequest, contract.CodeInvalidRequest)
	})
	t.Run("the state survives the failures above", func(t *testing.T) {
		postTo := func(p string, v any) response { return post(t, srv, p, v) }
		if got := checkConsents(t, postTo, "sms", crmtest.ID("ayse")); len(got) != 1 {
			t.Errorf("ayse lost her sms consent: %v", got)
		}
	})
}
