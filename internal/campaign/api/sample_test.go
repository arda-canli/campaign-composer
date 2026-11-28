package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/api"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

type sampleCall struct {
	rule  segment.Rule
	limit int
	seed  string
}

// fakeSampler is the crm's sample: it remembers what it was asked and answers
// from a script.
type fakeSampler struct {
	mu     sync.Mutex
	calls  []sampleCall
	answer func(ctx context.Context) ([]crmclient.Customer, error)
}

func (s *fakeSampler) Sample(ctx context.Context, r segment.Rule, limit int, seed string) ([]crmclient.Customer, error) {
	s.mu.Lock()
	s.calls = append(s.calls, sampleCall{r, limit, seed})
	answer := s.answer
	s.mu.Unlock()
	return answer(ctx)
}

func (s *fakeSampler) asked() []sampleCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]sampleCall(nil), s.calls...)
}

func samplerOf(customers ...crmclient.Customer) *fakeSampler {
	return &fakeSampler{answer: func(context.Context) ([]crmclient.Customer, error) { return customers, nil }}
}

func withSampler(s api.Sampler) func(*fixtureOptions) {
	return func(o *fixtureOptions) { o.sampler = s }
}

// The crm hands out masked customers; what the API forwards is the same.
func maskedCustomers() []crmclient.Customer {
	cart := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	return []crmclient.Customer{
		{
			ID: uuid.MustParse("0192f000-0000-7000-8000-000000000001"), FirstName: "Ayşe", LastInitial: "Y.", City: "İstanbul", District: "Kadıköy",
			Email: "a***@example.com", Phone: "+90 555 *** ** 01", SMSConsent: true, EmailConsent: false, LastCartAdd: &cart,
		},
		{
			ID: uuid.MustParse("0192f000-0000-7000-8000-000000000002"), FirstName: "Bora", LastInitial: "K.", City: "İstanbul",
			Email: "b***@example.com", Phone: "+90 555 *** ** 02", SMSConsent: true, EmailConsent: true,
		},
	}
}

func samplePath(c domain.Campaign, query string) string {
	return "/v1/campaigns/" + c.ID.String() + "/sample" + query
}

// sampleJSON is GET /v1/campaigns/{id}/sample.
type sampleJSON struct {
	RuleVersion int `json:"rule_version"`
	Customers   []struct {
		FirstName    string  `json:"first_name"`
		LastInitial  string  `json:"last_initial"`
		City         string  `json:"city"`
		District     *string `json:"district"`
		SMSConsent   bool    `json:"sms_consent"`
		EmailConsent bool    `json:"email_consent"`
		Email        string  `json:"email"`
		Phone        string  `json:"phone"`
	} `json:"customers"`
}

// Row 2: the marketer sees who these people are, as the crm masked them.
func TestSample_ForwardsTheCRMsMaskedCustomersAndNothingElse(t *testing.T) {
	s := samplerOf(maskedCustomers()...)
	f := newFixture(t, withSampler(s))
	c := f.seedWithRule(1, funnelRule())

	rec := f.do(http.MethodGet, samplePath(c, ""), nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
	}
	if diff := cmp.Diff(sorted("rule_version", "customers"), keysOf(t, rec.Body.Bytes())); diff != "" {
		t.Errorf("keys (-want +got):\n%s", diff)
	}
	got := decode[sampleJSON](t, rec)
	if got.RuleVersion != c.Version || len(got.Customers) != 2 {
		t.Fatalf("rule_version = %d with %d customers, want %d with 2", got.RuleVersion, len(got.Customers), c.Version)
	}
	first := got.Customers[0]
	if first.FirstName != "Ayşe" || first.LastInitial != "Y." || first.City != "İstanbul" || first.District == nil || *first.District != "Kadıköy" ||
		!first.SMSConsent || first.EmailConsent || first.Email != "a***@example.com" || first.Phone != "+90 555 *** ** 01" {
		t.Errorf("customer 0 = %+v, want the crm's masked values untouched", first)
	}
	if second := got.Customers[1]; second.District != nil || !strings.Contains(rec.Body.String(), `"district":null`) {
		t.Errorf("customer 1 = %+v, want a null district for an absent one", second)
	}

	// Every customer has exactly the keys of the contract.
	var raw struct {
		Customers []map[string]any `json:"customers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	want := sorted("first_name", "last_initial", "city", "district", "sms_consent", "email_consent", "email", "phone", "language", "rendered")
	for i, cust := range raw.Customers {
		keys := make([]string, 0, len(cust))
		for k := range cust {
			keys = append(keys, k)
		}
		if diff := cmp.Diff(want, sorted(keys...)); diff != "" {
			t.Errorf("customer %d keys (-want +got):\n%s", i, diff)
		}
	}
}

// The browser has no use for ids, and an id is a handle on a person: they stay
// on the server, with the cart and purchase dates the crm also sends.
func TestSample_NoIdAndNoDatesReachTheBrowser(t *testing.T) {
	f := newFixture(t, withSampler(samplerOf(maskedCustomers()...)))
	c := f.seedWithRule(1, funnelRule())

	body := f.do(http.MethodGet, samplePath(c, ""), nil).Body.String()

	for _, leak := range []string{"0192f000", `"id"`, "last_cart_add", "last_purchase", "2026-11-20"} {
		if strings.Contains(body, leak) {
			t.Errorf("the answer contains %q: %s", leak, body)
		}
	}
	if m := regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`).FindString(body); m != "" {
		t.Errorf("the answer contains an id: %s", m)
	}
}

// The privacy pin: the crm masks addresses, and the API neither unmasks nor
// adds one. Whatever the sample holds, no address in the clear is in the answer.
func TestSample_NoUnmaskedAddressAppearsInTheAnswer(t *testing.T) {
	f := newFixture(t, withSampler(samplerOf(maskedCustomers()...)))
	c := f.seedWithRule(1, funnelRule())

	body := f.do(http.MethodGet, samplePath(c, "?limit=10"), nil).Body.String()

	if m := regexp.MustCompile(`[A-Za-z0-9._%+*-]+@[A-Za-z0-9.-]+\.[a-z]{2,}`).FindAllString(body, -1); len(m) != 2 || m[0] != "a***@example.com" || m[1] != "b***@example.com" {
		t.Errorf("addresses in the answer = %q, want only the two masked ones", m)
	}
	if m := regexp.MustCompile(`\+?\d[\d ]{8,}\d`).FindString(body); m != "" {
		t.Errorf("a phone number in the clear is in the answer: %q", m)
	}
}

// The preview people must not change on every reload or on every save of the
// copy (the screen would flicker between different customers while the
// marketer types) and must change when the audience does.
func TestSample_TheSeedFollowsTheRuleNotTheVersion(t *testing.T) {
	s := samplerOf(maskedCustomers()...)
	f := newFixture(t, withSampler(s))
	c := f.seedWithRule(1, funnelRule())
	rule := funnelRule()

	f.do(http.MethodGet, samplePath(c, ""), nil)
	f.do(http.MethodGet, samplePath(c, ""), nil)
	// Copy-only saves: the version moves, the audience does not.
	f.patch(c.ID, map[string]any{"version": 1, "name": "yeni ad", "sms_body": goodSMS})
	f.patch(c.ID, map[string]any{"version": 2, "sms_body": goodSMS + " Bugün!"})
	f.do(http.MethodGet, samplePath(c, ""), nil)
	// A rule that differs: another audience.
	rule.Conditions[0].Values = []string{"Ankara"}
	f.patch(c.ID, map[string]any{"version": 3, "rule": rule})
	f.do(http.MethodGet, samplePath(c, ""), nil)

	calls := s.asked()
	if len(calls) != 4 {
		t.Fatalf("%d calls, want 4", len(calls))
	}
	if now := f.campaign(c.ID); now.Version != 4 {
		t.Fatalf("campaign version = %d, want 4: the saves did not all land", now.Version)
	}
	if calls[0].seed != calls[1].seed || calls[1].seed != calls[2].seed {
		t.Errorf("seeds = %q, %q, %q: a reload or a copy-only save changed the preview people", calls[0].seed, calls[1].seed, calls[2].seed)
	}
	if calls[3].seed == calls[0].seed {
		t.Errorf("the seed %q did not change with the rule", calls[3].seed)
	}
	if diff := cmp.Diff(funnelRule(), calls[0].rule); diff != "" {
		t.Errorf("the crm was asked about a different rule than the stored one (-want +got):\n%s", diff)
	}
	for i, call := range calls {
		if !strings.HasPrefix(call.seed, c.ID.String()+":") || len(call.seed) > 200 {
			t.Errorf("seed %d = %q, want the campaign id, a colon and a short hash (the crm takes at most 200 bytes)", i, call.seed)
		}
	}
}

// The id keeps two campaigns with the same rule from showing the same people;
// the hash part is the audience's, so it is the same for the same audience
// however the rule is spelt.
func TestSample_TheSeedIsPerCampaignAndPerAudience(t *testing.T) {
	s := samplerOf(maskedCustomers()...)
	f := newFixture(t, withSampler(s))
	spelt := funnelRule() // "city is İstanbul" in the catalog's spelling, min_count not yet filled in
	spelt.Conditions[0].Values = []string{"istanbul"}
	normalised := funnelRule()
	normalised.Conditions[1].MinCount = intp(1)
	a, b, c := f.seedWithRule(1, funnelRule()), f.seedWithRule(2, funnelRule()), f.seedWithRule(3, spelt)
	d := f.seedWithRule(4, normalised)

	for _, id := range []domain.Campaign{a, b, c, d} {
		f.do(http.MethodGet, samplePath(id, ""), nil)
	}

	calls := s.asked()
	if len(calls) != 4 {
		t.Fatalf("%d calls, want 4", len(calls))
	}
	if calls[0].seed == calls[1].seed {
		t.Errorf("two campaigns with one rule got the one seed %q", calls[0].seed)
	}
	hashOf := func(seed string) string { return seed[strings.Index(seed, ":")+1:] }
	for i, call := range calls[1:] {
		if hashOf(call.seed) != hashOf(calls[0].seed) {
			t.Errorf("campaign %d's hash %q differs from %q for the same audience", i+2, hashOf(call.seed), hashOf(calls[0].seed))
		}
	}
}

func TestSample_LimitDefaultsToFiveAndIsBetweenOneAndTen(t *testing.T) {
	for _, tt := range []struct {
		query string
		want  int
	}{{"", 5}, {"?limit=", 5}, {"?limit=1", 1}, {"?limit=10", 10}, {"?limit=7", 7}} {
		t.Run("accepts "+tt.query, func(t *testing.T) {
			s := samplerOf()
			f := newFixture(t, withSampler(s))
			c := f.seedWithRule(1, funnelRule())

			rec := f.do(http.MethodGet, samplePath(c, tt.query), nil)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body)
			}
			if calls := s.asked(); len(calls) != 1 || calls[0].limit != tt.want {
				t.Errorf("the crm was asked %+v, want one call with limit %d", calls, tt.want)
			}
		})
	}
	for _, query := range []string{"?limit=0", "?limit=11", "?limit=-1", "?limit=abc", "?limit=2.5"} {
		t.Run("refuses "+query, func(t *testing.T) {
			s := samplerOf()
			f := newFixture(t, withSampler(s))
			c := f.seedWithRule(1, funnelRule())

			rec := f.do(http.MethodGet, samplePath(c, query), nil)

			p := wantProblem(t, rec, http.StatusUnprocessableEntity, "invalid_request")
			if len(p.Errors) != 1 || p.Errors[0].Field != "limit" {
				t.Errorf("errors = %+v, want one on limit", p.Errors)
			}
			if len(s.asked()) != 0 {
				t.Error("the crm was asked with a limit the API refuses")
			}
		})
	}
}

func TestSample_ACampaignWithoutARuleIsA409(t *testing.T) {
	s := samplerOf()
	f := newFixture(t, withSampler(s))
	c := f.seed(1, nil)

	p := wantProblem(t, f.do(http.MethodGet, samplePath(c, ""), nil), http.StatusConflict, "conflict")

	if !strings.Contains(p.Detail, "no audience yet") || len(s.asked()) != 0 {
		t.Errorf("detail = %q, crm calls = %d; want a 409 that says there is no audience yet, with no call", p.Detail, len(s.asked()))
	}
}

func TestSample_ARuleWithNoConditionsIsA409(t *testing.T) {
	s := samplerOf()
	f := newFixture(t, withSampler(s))
	c := f.seedWithRule(1, segment.Rule{Conditions: []segment.Condition{}})

	wantProblem(t, f.do(http.MethodGet, samplePath(c, ""), nil), http.StatusConflict, "conflict")
	if len(s.asked()) != 0 {
		t.Error("the crm was asked to sample an empty rule")
	}
}

func TestSample_ACRMThatFailsIsA503AndItsErrorStaysInTheLogs(t *testing.T) {
	s := &fakeSampler{answer: func(context.Context) ([]crmclient.Customer, error) {
		return nil, &crmclient.UnavailableError{Status: 503, Err: errors.New("dial tcp 10.9.8.7:8070: connection refused")}
	}}
	f := newFixture(t, withSampler(s))
	c := f.seedWithRule(1, funnelRule())

	rec := f.do(http.MethodGet, samplePath(c, ""), nil)

	wantProblem(t, rec, http.StatusServiceUnavailable, "unavailable")
	if strings.Contains(rec.Body.String(), "10.9.8.7") || strings.Contains(rec.Body.String(), "refused") {
		t.Errorf("the cause reached the response: %s", rec.Body)
	}
	if !strings.Contains(f.logs.String(), "sample") {
		t.Errorf("the failure was not logged:\n%s", f.logs)
	}
}

func TestSample_ARuleTheCRMRefusesIsA409ThatSaysToEditIt(t *testing.T) {
	s := &fakeSampler{answer: func(context.Context) ([]crmclient.Customer, error) {
		return nil, &crmclient.InvalidRuleError{Errors: []segment.FieldError{{Path: "conditions[0]", Code: "unknown_value", Message: "no such city"}}}
	}}
	f := newFixture(t, withSampler(s))
	c := f.seedWithRule(1, funnelRule())

	rec := f.do(http.MethodGet, samplePath(c, ""), nil)

	wantProblem(t, rec, http.StatusConflict, "conflict")
	if !strings.Contains(rec.Body.String(), "edit the rule") {
		t.Errorf("the answer does not say what to do: %s", rec.Body)
	}
}

func TestSample_WithoutASamplerTheRouteIs503(t *testing.T) {
	f := newFixture(t)
	c := f.seedWithRule(1, funnelRule())

	wantProblem(t, f.do(http.MethodGet, samplePath(c, ""), nil), http.StatusServiceUnavailable, "unavailable")
}

func TestSample_AnUnknownCampaignIs404AndTheCRMIsNotAsked(t *testing.T) {
	s := samplerOf()
	f := newFixture(t, withSampler(s))

	for _, id := range []string{uuid.NewString(), "not-a-uuid"} {
		wantProblem(t, f.do(http.MethodGet, "/v1/campaigns/"+id+"/sample", nil), http.StatusNotFound, "not_found")
	}
	if len(s.asked()) != 0 {
		t.Error("the crm was asked about a campaign that does not exist")
	}
}

func TestSample_NothingItLogsNamesACustomer(t *testing.T) {
	s := &fakeSampler{answer: func(context.Context) ([]crmclient.Customer, error) { return nil, errors.New("boom") }}
	f := newFixture(t, withSampler(s))
	c := f.seedWithRule(1, funnelRule())

	f.do(http.MethodGet, samplePath(c, ""), nil)

	for _, private := range []string{"İstanbul", c.Brief} {
		if strings.Contains(f.logs.String(), private) {
			t.Errorf("the logs carry %q:\n%s", private, f.logs)
		}
	}
}

func TestSample_RequiresASessionAndIsNotCached(t *testing.T) {
	f := newFixture(t, withSampler(samplerOf()))
	c := f.seedWithRule(1, funnelRule())

	wantProblem(t, f.anonymous(http.MethodGet, samplePath(c, ""), nil), http.StatusUnauthorized, "unauthenticated")
	if cc := f.do(http.MethodGet, samplePath(c, ""), nil).Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
}
