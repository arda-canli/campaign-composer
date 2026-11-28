package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/crm/contract"
	"github.com/arda-canli/campaign-composer/internal/crm/crmtest"
	"github.com/arda-canli/campaign-composer/internal/crm/store"
)

// personalData lists every email address and phone number of the standard
// customers, raw and in the forms a caller might type them.
func personalData() []string {
	var out []string
	for _, c := range crmtest.Standard() {
		phone := crmtest.Phone(c.Key)
		out = append(out, strings.ToLower(c.Key)+"@example.com", phone, strings.TrimPrefix(phone, "+"), "0"+strings.TrimPrefix(phone, "+90"))
	}
	return out
}

func TestMasking_SamplesAndLookupsNeverCarryRawContactData(t *testing.T) {
	srv := standard(t)
	var bodies []string
	bodies = append(bodies, string(expect(t, post(t, srv, "/v1/audience/sample", contract.SampleRequest{Rule: exampleRule(), Limit: 10}), http.StatusOK).Body))
	for _, c := range crmtest.Standard() {
		// Looked up by the very address that must not come back.
		for _, q := range []string{strings.ToLower(c.Key) + "@example.com", crmtest.Phone(c.Key)} {
			r := send(t, srv, http.MethodGet, "/v1/customers?query="+strings.ReplaceAll(q, "+", "%2B"), "")
			bodies = append(bodies, string(expect(t, r, http.StatusOK).Body))
		}
	}

	for _, body := range bodies {
		for _, raw := range personalData() {
			if strings.Contains(body, raw) {
				t.Fatalf("response carries %q unmasked:\n%s", raw, body)
			}
		}
	}
	if !strings.Contains(strings.Join(bodies, ""), "***") {
		t.Fatal("no masked value anywhere: the test would pass on empty answers")
	}
}

func TestMasking_ExportIsTheOnlyRouteThatReturnsAddresses(t *testing.T) {
	srv := standard(t)

	r := expect(t, post(t, srv, "/v1/audience/export", contract.ExportRequest{Rule: exampleRule(), Channel: contract.ChannelSMS, Limit: 10}), http.StatusOK)

	if !strings.Contains(string(r.Body), crmtest.Phone("ayse")) {
		t.Errorf("export lacks the unmasked phone number:\n%s", r.Body)
	}
}

func TestLogs_NeverCarryContactDataOrSearchTerms(t *testing.T) {
	srv := standard(t)

	// Every route, happy and failing, with contact data in paths, queries and bodies.
	for _, rt := range routes() {
		send(t, srv, rt.Method, rt.Path, rt.Body)
	}
	for _, c := range crmtest.Standard() {
		q := strings.ToLower(c.Key) + "@example.com"
		send(t, srv, http.MethodGet, "/v1/customers?query="+q, "")
		send(t, srv, http.MethodGet, "/v1/customers?query="+strings.ReplaceAll(crmtest.Phone(c.Key), "+", "%2B"), "")
	}
	post(t, srv, "/v1/audience/export", contract.ExportRequest{Rule: exampleRule(), Channel: contract.ChannelEmail, Limit: 10})
	send(t, srv, http.MethodPost, "/v1/audience/count", `{"rule":{"conditions":[{"type":"attribute","field":"city","op":"in","values":["ayse@example.com"]}]}}`)
	send(t, srv, http.MethodPost, "/v1/audience/count", `{"rule":`, withoutToken)

	logs := srv.Logs.String()
	if logs == "" {
		t.Fatal("no log output at all")
	}
	for _, raw := range append(personalData(), "ayse@example.com", "Ayşe") {
		if strings.Contains(logs, raw) {
			t.Fatalf("logs carry %q:\n%s", raw, logs)
		}
	}
}

// The handler checks the same bounds as the store, so a caller sees field
// errors instead of the store's refusal. This test keeps the two from drifting
// apart: each limit the contract names is the store's own limit.
func TestContractLimits_AreTheStoresLimits(t *testing.T) {
	s := standardStore(t)
	rule := exampleRule()
	now := crmtest.Now()

	cases := []struct {
		name string
		call func(over bool) error
	}{
		{"sample", func(over bool) error {
			_, err := s.Sample(t.Context(), rule, now, contract.MaxSampleLimit+boolInt(over), "")
			return err
		}},
		{"find", func(over bool) error {
			_, err := s.FindCustomers(t.Context(), "ay", contract.MaxFindLimit+boolInt(over))
			return err
		}},
		{"export", func(over bool) error {
			_, err := s.Export(t.Context(), rule, now, contract.ChannelSMS, uuid.Nil, contract.MaxExportLimit+boolInt(over))
			return err
		}},
		{"consent ids", func(over bool) error {
			_, err := s.ConsentedIDs(t.Context(), contract.ChannelSMS, make([]uuid.UUID, contract.MaxConsentIDs+boolInt(over)))
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.call(false); err != nil {
				t.Errorf("the contract's own maximum is refused by the store: %v", err)
			}
			if err := tc.call(true); err == nil {
				t.Errorf("one more than the contract's maximum is accepted by the store")
			}
		})
	}
	t.Run("query length", func(t *testing.T) {
		if _, err := s.FindCustomers(t.Context(), strings.Repeat("a", contract.MaxQueryRunes), 1); err != nil {
			t.Errorf("the contract's own maximum is refused by the store: %v", err)
		}
		if _, err := s.FindCustomers(t.Context(), strings.Repeat("a", contract.MaxQueryRunes+1), 1); err == nil {
			t.Error("one more than the contract's maximum is accepted by the store")
		}
	})
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func standardStore(t *testing.T) *store.Store {
	t.Helper()
	pool := crmtest.NewPool(t)
	crmtest.AddMany(t, pool, crmtest.Standard()...)
	return store.New(pool)
}
