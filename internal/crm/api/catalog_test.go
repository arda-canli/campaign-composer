package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/crm/contract"
	"github.com/arda-canli/campaign-composer/internal/crm/crmtest"
)

// A city that joins the CRM after startup is refused until the catalog is
// refreshed: the catalog is a snapshot, refreshed on a timer, not a query per
// request.
func TestCatalogRefresh_ANewCityBecomesValid(t *testing.T) {
	srv := standard(t)
	eskisehir := `{"rule":{"conditions":[{"type":"attribute","field":"city","op":"in","values":["Eskişehir"]}]}}`
	crmtest.Add(t, srv.Pool, crmtest.Customer{Key: "eda", First: "Eda", City: "Eskişehir", Consents: map[string]bool{"sms": true}})

	before := send(t, srv, http.MethodPost, "/v1/audience/count", eskisehir)
	p := problem(t, before, http.StatusUnprocessableEntity, contract.CodeInvalidRule)
	if diff := cmp.Diff([]string{"conditions[0].values[0] unknown_value"}, fieldKeys(p.Errors)); diff != "" {
		t.Errorf("before the refresh (-want +got):\n%s", diff)
	}

	if err := srv.API.RefreshCatalog(t.Context()); err != nil {
		t.Fatalf("RefreshCatalog: %v", err)
	}

	got := decode[contract.Count](t, expect(t, send(t, srv, http.MethodPost, "/v1/audience/count", eskisehir), http.StatusOK))
	if got.Total != 1 || got.SMS != 1 {
		t.Errorf("count after the refresh = %+v, want the one new customer", got)
	}
	schema := decode[contract.Schema](t, expect(t, send(t, srv, http.MethodGet, "/v1/audience/schema", ""), http.StatusOK))
	if schema.Customers != 12 {
		t.Errorf("schema customers = %d, want 12 after the refresh", schema.Customers)
	}
}

// The app validates rules against the catalog the CRM serves, so the customer
// limit must be in the JSON on the wire, and the tool schema built from the
// same catalog must offer the customer condition.
func TestSchema_ServesTheCustomerConditionLimit(t *testing.T) {
	srv := standard(t)

	var raw struct {
		Catalog    map[string]any `json:"catalog"`
		ToolSchema map[string]any `json:"tool_schema"`
	}
	body := expect(t, send(t, srv, http.MethodGet, "/v1/audience/schema", ""), http.StatusOK).Body
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("schema is not JSON: %v\n%s", err, body)
	}

	if got := raw.Catalog["max_customer_ids"]; got != float64(10) {
		t.Errorf("catalog.max_customer_ids = %v, want 10", got)
	}

	var types []string
	conds, _ := raw.ToolSchema["properties"].(map[string]any)["conditions"].(map[string]any)
	variants, _ := conds["items"].(map[string]any)["anyOf"].([]any)
	for _, v := range variants {
		typ, _ := v.(map[string]any)["properties"].(map[string]any)["type"].(map[string]any)["const"].(string)
		types = append(types, typ)
	}
	if diff := cmp.Diff([]string{"attribute", "number", "event", "spend", "customer"}, types); diff != "" {
		t.Errorf("tool_schema variants (-want +got):\n%s", diff)
	}
}

// The limit the CRM advertises is the one it enforces, and a customer
// condition counts only those who consented on each channel.
func TestCount_CustomerConditionUsesTheServedLimit(t *testing.T) {
	srv := standard(t)
	rule := func(ids ...string) string {
		quoted := make([]string, len(ids))
		for i, id := range ids {
			quoted[i] = `"` + id + `"`
		}
		return `{"rule":{"conditions":[{"type":"customer","op":"in","ids":[` + strings.Join(quoted, ",") + `]}]}}`
	}
	id := func(key string) string { return crmtest.ID(key).String() }

	t.Run("counts the named customers by channel", func(t *testing.T) {
		// ayse has both consents, bora SMS only, cem email only; the rule is
		// given in upper case and comes back normalised.
		got := decode[contract.Count](t, expect(t, send(t, srv, http.MethodPost, "/v1/audience/count",
			rule(strings.ToUpper(id("ayse")), id("bora"), id("cem"))), http.StatusOK))

		if got.Total != 3 || got.SMS != 2 || got.Email != 2 || got.Both != 1 {
			t.Errorf("count = total %d sms %d email %d both %d, want 3, 2, 2, 1", got.Total, got.SMS, got.Email, got.Both)
		}
		if want := "customer is one of 3 specific customers"; got.Description != want {
			t.Errorf("description = %q, want %q", got.Description, want)
		}
		wantIDs := []string{id("ayse"), id("bora"), id("cem")}
		if diff := cmp.Diff(wantIDs, got.Rule.Conditions[0].IDs); diff != "" {
			t.Errorf("normalised ids (-want +got):\n%s", diff)
		}
	})

	t.Run("the limit is enforced", func(t *testing.T) {
		ten := make([]string, 10)
		for i := range ten {
			ten[i] = fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1)
		}
		expect(t, send(t, srv, http.MethodPost, "/v1/audience/count", rule(ten...)), http.StatusOK)

		p := problem(t, send(t, srv, http.MethodPost, "/v1/audience/count",
			rule(append(ten, fmt.Sprintf("00000000-0000-4000-8000-%012d", 11))...)),
			http.StatusUnprocessableEntity, contract.CodeInvalidRule)
		if diff := cmp.Diff([]string{"conditions[0].ids too_many"}, fieldKeys(p.Errors)); diff != "" {
			t.Errorf("errors (-want +got):\n%s", diff)
		}
	})

	t.Run("a bad id is a field error", func(t *testing.T) {
		p := problem(t, send(t, srv, http.MethodPost, "/v1/audience/count", rule(id("ayse"), "ayse")),
			http.StatusUnprocessableEntity, contract.CodeInvalidRule)
		if diff := cmp.Diff([]string{"conditions[0].ids[1] invalid"}, fieldKeys(p.Errors)); diff != "" {
			t.Errorf("errors (-want +got):\n%s", diff)
		}
	})
}
