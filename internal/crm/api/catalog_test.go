package api_test

import (
	"net/http"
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
