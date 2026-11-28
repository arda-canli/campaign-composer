package api_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/arda-canli/campaign-composer/internal/crm/contract"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

func TestSchema(t *testing.T) {
	srv := standard(t)

	got := decode[contract.Schema](t, expect(t, send(t, srv, http.MethodGet, "/v1/audience/schema", ""), http.StatusOK))

	if got.Today != "2026-11-20" {
		t.Errorf("today = %q, want the fake clock's day 2026-11-20", got.Today)
	}
	if got.Customers != 11 {
		t.Errorf("customers = %d, want 11", got.Customers)
	}
	// The catalog offers exactly the cities that exist, in Turkish order.
	wantCities := []string{"Ankara", "Bursa", "İstanbul", "İzmir", "Konya"}
	if diff := cmp.Diff(wantCities, got.Catalog.Attributes[0].Values); diff != "" {
		t.Errorf("city values (-want +got):\n%s", diff)
	}
	if got.Catalog.Attributes[0].Name != "city" {
		t.Errorf("first attribute = %q, want city", got.Catalog.Attributes[0].Name)
	}

	// The tool schema is generated from the catalog that was served, so a
	// client that rebuilds it from the catalog gets the same thing.
	if diff := cmp.Diff(jsonNormalised(t, segment.ToolSchema(got.Catalog)), jsonNormalised(t, got.ToolSchema)); diff != "" {
		t.Errorf("tool_schema is not segment.ToolSchema(catalog) (-want +got):\n%s", diff)
	}
}

// jsonNormalised passes v through JSON so that two values compare by what
// they say on the wire.
func jsonNormalised(t *testing.T, v any) any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCount(t *testing.T) {
	srv := standard(t)

	got := decode[contract.Count](t, expect(t, post(t, srv, "/v1/audience/count", contract.RuleRequest{Rule: exampleRule()}), http.StatusOK))

	want := contract.Count{
		Rule: segment.Rule{Conditions: []segment.Condition{
			{Type: segment.TypeAttribute, Field: "city", Op: segment.OpIn, Values: []string{"İstanbul"}},
			// Validation fills in min_count, which proves the response carries
			// the normalised rule and not an echo.
			{Type: segment.TypeEvent, Event: "cart_add", Op: segment.OpOccurredWithinDays, Days: ptr(30), MinCount: ptr(1)},
			{Type: segment.TypeEvent, Event: "purchase", Op: segment.OpNotOccurredWithinDays, Days: ptr(30)},
		}},
		Description:     "city is İstanbul and added to cart in the last 30 days and no purchase in the last 30 days",
		Total:           4,
		SMS:             4,
		Email:           2,
		Both:            2,
		MaxFirstNameLen: contract.ChannelInts{SMS: 5, Email: 5},
		// Ayşe and İlker have letters outside GSM-7, and they are on both channels.
		NonGSMNames: &contract.ChannelInts{SMS: 2, Email: 2},
	}
	// The languages split has its own tests below.
	if diff := cmp.Diff(want, got, cmpopts.IgnoreFields(contract.Count{}, "Languages")); diff != "" {
		t.Errorf("count (-want +got):\n%s", diff)
	}
}

// The answer always carries the field, even when nobody has such a name: a
// zero is a fact, and an absent key means "an old CRM, unknown". Bursa's one
// customer declined both channels, so nobody counts.
func TestCount_NonGSMNamesIsAlwaysOnTheWire(t *testing.T) {
	srv := standard(t)
	nobody := `{"rule":{"conditions":[{"type":"attribute","field":"city","op":"in","values":["Bursa"]}]}}`

	raw := expect(t, send(t, srv, http.MethodPost, "/v1/audience/count", nobody), http.StatusOK)

	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw.Body, &keys); err != nil {
		t.Fatal(err)
	}
	if got := string(keys["non_gsm_names"]); got != `{"sms":0,"email":0}` {
		t.Errorf("non_gsm_names = %s, want {\"sms\":0,\"email\":0}", got)
	}
}

func TestCount_NormalisationShowsThrough(t *testing.T) {
	srv := standard(t)
	body := `{"rule":{"conditions":[{"type":"attribute","field":"city","op":"in","values":["istanbul"," ISTANBUL "]}]}}`

	got := decode[contract.Count](t, expect(t, send(t, srv, http.MethodPost, "/v1/audience/count", body), http.StatusOK))

	// Spelt as the catalog spells it, de-duplicated, and counted as such.
	if diff := cmp.Diff([]string{"İstanbul"}, got.Rule.Conditions[0].Values); diff != "" {
		t.Errorf("normalised values (-want +got):\n%s", diff)
	}
	if got.Total != 5 {
		t.Errorf("total = %d, want the 5 customers of İstanbul", got.Total)
	}
}

func TestInvalidRules_AreRejectedWithFieldPathsOnEveryRoute(t *testing.T) {
	srv := standard(t)
	// Three problems at once: all are reported, not just the first.
	rule := `{"conditions":[
	  {"type":"attribute","field":"planet","op":"in","values":["Mars"]},
	  {"type":"event","event":"cart_add","op":"occurred_within_days","days":9999},
	  {"type":"attribute","field":"city","op":"in","values":["Atlantis"]}]}`
	wantErrors := []string{
		"conditions[0].field unknown_field",
		"conditions[1].days out_of_range",
		"conditions[2].values[0] unknown_value",
	}

	for _, tc := range []struct{ name, path, extra string }{
		{"count", "/v1/audience/count", ``},
		{"sample", "/v1/audience/sample", `,"limit":3`},
		{"export", "/v1/audience/export", `,"channel":"sms","limit":10`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := send(t, srv, http.MethodPost, tc.path, `{"rule":`+rule+tc.extra+`}`)

			p := problem(t, r, http.StatusUnprocessableEntity, contract.CodeInvalidRule)
			if diff := cmp.Diff(wantErrors, fieldKeys(p.Errors)); diff != "" {
				t.Errorf("errors (-want +got):\n%s", diff)
			}
			for _, e := range p.Errors {
				if e.Message == "" {
					t.Errorf("error %q has no message for Claude to repair the rule from", e.Field)
				}
			}
		})
	}
}

func TestInvalidRules_AMissingRuleIsAnEmptyOne(t *testing.T) {
	srv := standard(t)

	p := problem(t, send(t, srv, http.MethodPost, "/v1/audience/count", `{}`), http.StatusUnprocessableEntity, contract.CodeInvalidRule)

	if diff := cmp.Diff([]string{"conditions empty"}, fieldKeys(p.Errors)); diff != "" {
		t.Errorf("errors (-want +got):\n%s", diff)
	}
}

func TestSample(t *testing.T) {
	srv := standard(t)

	r := expect(t, post(t, srv, "/v1/audience/sample", contract.SampleRequest{Rule: exampleRule(), Limit: 10, Seed: "s1"}), http.StatusOK)
	got := decode[contract.Customers](t, r).Customers

	if len(got) != 4 {
		t.Fatalf("got %d customers, want the 4 of the audience", len(got))
	}
	byName := map[string]contract.Customer{}
	for _, c := range got {
		byName[c.FirstName] = c
	}
	ayse, ok := byName["Ayşe"]
	if !ok {
		t.Fatalf("Ayşe is not in the sample: %+v", got)
	}
	want := contract.Customer{
		ID: ayse.ID, FirstName: "Ayşe", LastInitial: "T", City: "İstanbul",
		Email: "a***@example.com", Phone: ayse.Phone,
		SMSConsent: true, EmailConsent: true, Language: "tr",
		LastCartAdd: ayse.LastCartAdd, // 10 days before the clock; checked below
	}
	if diff := cmp.Diff(want, ayse); diff != "" {
		t.Errorf("Ayşe (-want +got):\n%s", diff)
	}
	if ayse.LastCartAdd == nil || ayse.LastCartAdd.Year() != 2026 || ayse.LastCartAdd.Month() != 11 || ayse.LastCartAdd.Day() != 10 {
		t.Errorf("last_cart_add = %v, want 2026-11-10", ayse.LastCartAdd)
	}
	if ayse.LastPurchase != nil {
		t.Errorf("last_purchase = %v, want null: she never bought", ayse.LastPurchase)
	}
	if !strings.Contains(string(r.Body), `"last_purchase":null`) {
		t.Errorf("a missing purchase must be an explicit null:\n%s", r.Body)
	}
}

func TestSample_SameSeedSameCustomers(t *testing.T) {
	srv := standard(t)
	ask := func(seed string) string {
		return string(expect(t, post(t, srv, "/v1/audience/sample", contract.SampleRequest{Rule: exampleRule(), Limit: 2, Seed: seed}), http.StatusOK).Body)
	}

	if a, b := ask("alpha"), ask("alpha"); a != b {
		t.Errorf("the same seed gave different samples:\n%s\n%s", a, b)
	}
}

func TestSample_BoundsAndSeed(t *testing.T) {
	srv := standard(t)
	req := func(limit int, seed string) response {
		return post(t, srv, "/v1/audience/sample", contract.SampleRequest{Rule: exampleRule(), Limit: limit, Seed: seed})
	}

	for _, limit := range []int{1, 10} {
		expect(t, req(limit, ""), http.StatusOK)
	}
	for _, limit := range []int{-1, 0, 11, 1000} {
		p := problem(t, req(limit, ""), http.StatusUnprocessableEntity, contract.CodeInvalidRequest)
		if diff := cmp.Diff([]string{"limit out_of_range"}, fieldKeys(p.Errors)); diff != "" {
			t.Errorf("limit %d: errors (-want +got):\n%s", limit, diff)
		}
	}
	// The store owns the seed's rules; its refusal is a 422, not a 5xx.
	problem(t, req(3, strings.Repeat("x", 201)), http.StatusUnprocessableEntity, contract.CodeInvalidRequest)
}

func TestExport_PagesThroughConsentedRecipients(t *testing.T) {
	srv := standard(t)
	page := func(channel string, after *string, limit int) contract.ExportPage {
		t.Helper()
		body := `{"rule":` + mustJSON(t, exampleRule()) + `,"channel":"` + channel + `","limit":` + strconv.Itoa(limit)
		if after != nil {
			body += `,"after":"` + *after + `"`
		}
		return decode[contract.ExportPage](t, expect(t, send(t, srv, http.MethodPost, "/v1/audience/export", body+"}"), http.StatusOK))
	}

	t.Run("sms: four recipients, unmasked phones", func(t *testing.T) {
		got := page("sms", nil, 10)

		want := idsOf("ayse", "bora", "ece", "ilker")
		if diff := cmp.Diff(want, idsFromRecipients(got)); diff != "" {
			t.Errorf("recipients (-want +got):\n%s", diff)
		}
		if got.Next != nil {
			t.Errorf("next = %v, want null: the page was not full", got.Next)
		}
		for _, rc := range got.Recipients {
			if !strings.HasPrefix(rc.Address, "+90555") || strings.Contains(rc.Address, "*") {
				t.Errorf("address %q is not an unmasked phone number", rc.Address)
			}
		}
		if got.Recipients[0].FirstName == "" || got.Recipients[0].Language == "" {
			t.Errorf("recipient lacks name or language: %+v", got.Recipients[0])
		}
	})

	t.Run("email: only the consented, with email addresses", func(t *testing.T) {
		got := page("email", nil, 10)

		if diff := cmp.Diff(idsOf("ayse", "ilker"), idsFromRecipients(got)); diff != "" {
			t.Errorf("recipients (-want +got):\n%s", diff)
		}
		for _, rc := range got.Recipients {
			if !strings.HasSuffix(rc.Address, "@example.com") || strings.Contains(rc.Address, "*") {
				t.Errorf("address %q is not an unmasked email", rc.Address)
			}
		}
	})

	t.Run("a full page names the next one, and the walk ends with a null", func(t *testing.T) {
		first := page("sms", nil, 3)
		if len(first.Recipients) != 3 || first.Next == nil || *first.Next != first.Recipients[2].ID {
			t.Fatalf("first page = %d recipients, next %v; want 3 and the last id", len(first.Recipients), first.Next)
		}
		after := first.Next.String()
		second := page("sms", &after, 3)

		walked := append(idsFromRecipients(first), idsFromRecipients(second)...)
		if diff := cmp.Diff(idsOf("ayse", "bora", "ece", "ilker"), walked); diff != "" {
			t.Errorf("walk (-want +got):\n%s", diff)
		}
		if second.Next != nil {
			t.Errorf("last page next = %v, want null", second.Next)
		}
	})

	t.Run("an exactly full last page is followed by an empty one", func(t *testing.T) {
		first := page("sms", nil, 4)
		after := first.Next.String()
		empty := page("sms", &after, 4)

		if len(empty.Recipients) != 0 || empty.Next != nil {
			t.Errorf("after a full page: %d recipients, next %v; want none and null", len(empty.Recipients), empty.Next)
		}
		if !strings.Contains(mustJSON(t, empty), `"recipients":[]`) {
			t.Errorf("an empty page must encode [] and not null: %s", mustJSON(t, empty))
		}
	})
}

func TestExport_RejectsBadRequests(t *testing.T) {
	srv := standard(t)
	rule := mustJSON(t, exampleRule())

	tests := []struct {
		name, body string
		status     int
		code       string
		fields     []string
	}{
		{"unknown channel", `{"rule":` + rule + `,"channel":"fax","limit":10}`, 422, contract.CodeInvalidRequest, []string{"channel invalid"}},
		{"no channel", `{"rule":` + rule + `,"limit":10}`, 422, contract.CodeInvalidRequest, []string{"channel required"}},
		{"limit zero", `{"rule":` + rule + `,"channel":"sms","limit":0}`, 422, contract.CodeInvalidRequest, []string{"limit out_of_range"}},
		{"limit over 1000", `{"rule":` + rule + `,"channel":"sms","limit":1001}`, 422, contract.CodeInvalidRequest, []string{"limit out_of_range"}},
		{"both wrong", `{"rule":` + rule + `,"channel":"fax","limit":0}`, 422, contract.CodeInvalidRequest, []string{"channel invalid", "limit out_of_range"}},
		{"cursor that is no uuid", `{"rule":` + rule + `,"channel":"sms","limit":10,"after":"abc"}`, 400, contract.CodeInvalidRequest, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := problem(t, send(t, srv, http.MethodPost, "/v1/audience/export", tc.body), tc.status, tc.code)

			if tc.fields != nil {
				if diff := cmp.Diff(tc.fields, fieldKeys(p.Errors)); diff != "" {
					t.Errorf("errors (-want +got):\n%s", diff)
				}
			}
		})
	}
}

func TestFindCustomers(t *testing.T) {
	srv := standard(t)
	find := func(rawQuery string) response { return send(t, srv, http.MethodGet, "/v1/customers?"+rawQuery, "") }
	names := func(r response) []string {
		var out []string
		for _, c := range decode[contract.Customers](t, expect(t, r, http.StatusOK)).Customers {
			out = append(out, c.FirstName)
		}
		return out
	}

	t.Run("by a name prefix", func(t *testing.T) {
		if diff := cmp.Diff([]string{"Ayşe"}, names(find("query=Ay%C5%9Fe"))); diff != "" {
			t.Errorf("names (-want +got):\n%s", diff)
		}
	})
	t.Run("by exact email, still answered masked", func(t *testing.T) {
		r := find("query=ayse@example.com&limit=1")
		if diff := cmp.Diff([]string{"Ayşe"}, names(r)); diff != "" {
			t.Errorf("names (-want +got):\n%s", diff)
		}
		if strings.Contains(string(r.Body), "ayse@example.com") {
			t.Errorf("the email came back unmasked:\n%s", r.Body)
		}
	})
	t.Run("nobody is an empty list, not null", func(t *testing.T) {
		r := expect(t, find("query=Zzzz"), http.StatusOK)
		if string(r.Body) != "{\"customers\":[]}\n" {
			t.Errorf("body = %q", r.Body)
		}
	})
}

func TestFindCustomers_RejectsBadQueries(t *testing.T) {
	srv := standard(t)

	tests := []struct {
		name, rawQuery, field, code string
	}{
		{"no query", "limit=2", "query", contract.FieldRequired},
		{"one character", "query=a", "query", contract.FieldTooShort},
		{"one character and spaces", "query=%20a%20", "query", contract.FieldTooShort},
		{"over 100 characters", "query=" + strings.Repeat("a", 101), "query", contract.FieldTooLong},
		{"limit over 5", "query=ay&limit=6", "limit", contract.FieldOutOfRange},
		{"limit zero", "query=ay&limit=0", "limit", contract.FieldOutOfRange},
		{"limit not a number", "query=ay&limit=many", "limit", contract.FieldInvalid},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := problem(t, send(t, srv, http.MethodGet, "/v1/customers?"+tc.rawQuery, ""), http.StatusUnprocessableEntity, contract.CodeInvalidRequest)

			if diff := cmp.Diff([]string{tc.field + " " + tc.code}, fieldKeys(p.Errors)); diff != "" {
				t.Errorf("errors (-want +got):\n%s", diff)
			}
		})
	}
	t.Run("a query of exactly 2 and of 100 characters is fine", func(t *testing.T) {
		expect(t, send(t, srv, http.MethodGet, "/v1/customers?query=ay", ""), http.StatusOK)
		expect(t, send(t, srv, http.MethodGet, "/v1/customers?query="+strings.Repeat("a", 100), ""), http.StatusOK)
	})
}

// The languages split is on the wire as an array of exact-shaped rows, and an
// empty audience gets [] and not null: for a client, null means "an old CRM".
func TestCount_LanguagesShapeOnTheWire(t *testing.T) {
	srv := standard(t)
	istanbul := `{"rule":{"conditions":[{"type":"attribute","field":"city","op":"in","values":["İstanbul"]}]}}`

	raw := expect(t, send(t, srv, http.MethodPost, "/v1/audience/count", istanbul), http.StatusOK)

	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw.Body, &keys); err != nil {
		t.Fatal(err)
	}
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal(keys["languages"], &rows); err != nil || len(rows) == 0 {
		t.Fatalf("languages = %s (%v), want a non-empty array", keys["languages"], err)
	}
	for _, k := range []string{"language", "total", "sms", "email"} {
		if _, ok := rows[0][k]; !ok {
			t.Errorf("language row %v lacks %q", rows[0], k)
		}
	}
	if len(rows[0]) != 4 {
		t.Errorf("language row has %d keys, want exactly 4", len(rows[0]))
	}
	got := decode[contract.Count](t, raw)
	sum := 0
	for _, l := range got.Languages {
		sum += l.Total
	}
	if sum != got.Total {
		t.Errorf("language totals add up to %d, want %d", sum, got.Total)
	}
}

func TestCount_LanguagesEmptyAudienceIsAnEmptyArray(t *testing.T) {
	srv := standard(t)
	mars := `{"rule":{"conditions":[{"type":"attribute","field":"language","op":"in","values":["en"]},{"type":"attribute","field":"city","op":"in","values":["Bursa"]}]}}`

	raw := expect(t, send(t, srv, http.MethodPost, "/v1/audience/count", mars), http.StatusOK)

	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw.Body, &keys); err != nil {
		t.Fatal(err)
	}
	if got := string(keys["languages"]); got != `[]` {
		t.Errorf("languages = %s, want []", got)
	}
}
