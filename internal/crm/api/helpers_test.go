package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/crm/apitest"
	"github.com/arda-canli/campaign-composer/internal/crm/contract"
	"github.com/arda-canli/campaign-composer/internal/crm/crmtest"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

func ptr[T any](v T) *T { return &v }

// exampleRule is the brief from the spec: İstanbul, cart_add and no purchase in
// 30 days. Over crmtest.Standard it selects ayse, bora, ece and ilker.
func exampleRule() segment.Rule {
	return segment.Rule{Conditions: []segment.Condition{
		{Type: segment.TypeAttribute, Field: "city", Op: segment.OpIn, Values: []string{"İstanbul"}},
		{Type: segment.TypeEvent, Event: "cart_add", Op: segment.OpOccurredWithinDays, Days: ptr(30)},
		{Type: segment.TypeEvent, Event: "purchase", Op: segment.OpNotOccurredWithinDays, Days: ptr(30)},
	}}
}

// standard starts the API over the eleven-customer dataset.
func standard(t *testing.T) *apitest.Server {
	t.Helper()
	return apitest.Start(t, apitest.Options{Customers: crmtest.Standard()})
}

// response is one HTTP answer, read to the end.
type response struct {
	Status int
	Header http.Header
	Body   []byte
}

// send makes an authenticated request with a JSON body (none when body is
// empty). mutate may change the request, for example to drop the token.
func send(t testing.TB, srv *apitest.Server, method, path, body string, mutate ...func(*http.Request)) response {
	t.Helper()
	var rd io.Reader = http.NoBody
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, srv.URL+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+srv.Token)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, m := range mutate {
		m(req)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response{Status: resp.StatusCode, Header: resp.Header, Body: data}
}

// post sends v as the JSON body of a POST.
func post(t testing.TB, srv *apitest.Server, path string, v any, mutate ...func(*http.Request)) response {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return send(t, srv, http.MethodPost, path, string(b), mutate...)
}

// decode parses a response body as T, failing the test if it is not.
func decode[T any](t testing.TB, r response) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(r.Body, &v); err != nil {
		t.Fatalf("response (status %d) is not the expected JSON: %v\n%s", r.Status, err, r.Body)
	}
	return v
}

// expect fails the test unless r has the given status, and returns it.
func expect(t testing.TB, r response, status int) response {
	t.Helper()
	if r.Status != status {
		t.Fatalf("status = %d, want %d\n%s", r.Status, status, r.Body)
	}
	return r
}

// problem asserts that r is a problem document with the given status and
// code, and returns it.
func problem(t testing.TB, r response, status int, code string) httpx.Problem {
	t.Helper()
	expect(t, r, status)
	if ct := r.Header.Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("Content-Type = %q, want application/problem+json", ct)
	}
	p := decode[httpx.Problem](t, r)
	if p.Code != code {
		t.Fatalf("problem code = %q, want %q\n%s", p.Code, code, r.Body)
	}
	return p
}

// fieldKeys flattens field errors to "field code" strings, so tables do not
// depend on message wording.
func fieldKeys(errs []httpx.FieldError) []string {
	out := make([]string, 0, len(errs))
	for _, e := range errs {
		out = append(out, e.Field+" "+e.Code)
	}
	return out
}

// idsOf returns the IDs of the standard customers called keys, in id order.
func idsOf(keys ...string) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(keys))
	for _, k := range keys {
		ids = append(ids, crmtest.ID(k))
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return ids
}

// metric returns the value of the sample of name whose labels include want:
// a counter's value, or a histogram's observation count. A metric that has no
// such sample reads as 0.
func metric(t testing.TB, reg *prometheus.Registry, name string, want map[string]string) float64 {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, fam := range families {
		if fam.GetName() != name {
			continue
		}
	samples:
		for _, m := range fam.GetMetric() {
			have := map[string]string{}
			for _, l := range m.GetLabel() {
				have[l.GetName()] = l.GetValue()
			}
			for k, v := range want {
				if have[k] != v {
					continue samples
				}
			}
			switch {
			case m.GetCounter() != nil:
				return m.GetCounter().GetValue()
			case m.GetHistogram() != nil:
				return float64(m.GetHistogram().GetSampleCount())
			}
		}
	}
	return 0
}

// withoutToken and withToken change the credentials of a request.
func withoutToken(r *http.Request) { r.Header.Del("Authorization") }

func withToken(token string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) }
}

// routes lists every API route with a request body that is valid for it, for
// tests that must cover them all.
func routes() []struct{ Name, Method, Path, Body string } {
	rule := `{"conditions":[{"type":"attribute","field":"city","op":"in","values":["İstanbul"]}]}`
	id := crmtest.ID("ayse").String()
	return []struct{ Name, Method, Path, Body string }{
		{"schema", http.MethodGet, "/v1/audience/schema", ""},
		{"count", http.MethodPost, "/v1/audience/count", `{"rule":` + rule + `}`},
		{"sample", http.MethodPost, "/v1/audience/sample", `{"rule":` + rule + `,"limit":3}`},
		{"find", http.MethodGet, "/v1/customers?query=Ay%C5%9Fe", ""},
		{"export", http.MethodPost, "/v1/audience/export", `{"rule":` + rule + `,"channel":"sms","limit":10}`},
		{"consents check", http.MethodPost, "/v1/consents/check", `{"channel":"sms","customer_ids":["` + id + `"]}`},
		{"consents update", http.MethodPatch, "/v1/customers/" + id + "/consents", `{"sms":true}`},
	}
}

func mustJSON(t testing.TB, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func idsFromRecipients(p contract.ExportPage) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(p.Recipients))
	for _, rc := range p.Recipients {
		ids = append(ids, rc.ID)
	}
	return ids
}
