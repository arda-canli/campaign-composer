package crmclient_test

import (
	"errors"
	"fmt"
	"net/http/httptrace"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/crm/apitest"
	"github.com/arda-canli/campaign-composer/internal/crm/crmtest"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// exampleRule is the brief from the spec; over crmtest.Standard it selects ayse,
// bora, ece and ilker.
func exampleRule() segment.Rule {
	return segment.Rule{Conditions: []segment.Condition{
		{Type: segment.TypeAttribute, Field: "city", Op: segment.OpIn, Values: []string{"istanbul"}},
		{Type: segment.TypeEvent, Event: "cart_add", Op: segment.OpOccurredWithinDays, Days: ptr(30)},
		{Type: segment.TypeEvent, Event: "purchase", Op: segment.OpNotOccurredWithinDays, Days: ptr(30)},
	}}
}

func startStandard(t *testing.T) (*crmclient.Client, *apitest.Server) {
	t.Helper()
	srv := apitest.Start(t, apitest.Options{Token: token, Customers: crmtest.Standard()})
	return newClient(t, srv.URL), srv
}

func TestAgainstTheRealCRM_Audience(t *testing.T) {
	c, _ := startStandard(t)

	t.Run("schema", func(t *testing.T) {
		got, err := c.Schema(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if got.Today != "2026-11-20" || got.Customers != 11 {
			t.Errorf("schema = today %q, %d customers", got.Today, got.Customers)
		}
		// The app validates locally with the catalog it was given.
		if _, errs := segment.Validate(exampleRule(), got.Catalog); len(errs) != 0 {
			t.Errorf("the served catalog rejects the example rule: %v", errs)
		}
	})

	t.Run("count normalises, describes and sizes the audience", func(t *testing.T) {
		got, err := c.Count(t.Context(), exampleRule())
		if err != nil {
			t.Fatal(err)
		}
		if got.Rule.Conditions[0].Values[0] != "İstanbul" {
			t.Errorf("the rule came back as %v, want it normalised to İstanbul", got.Rule.Conditions[0].Values)
		}
		want := crmclient.Count{
			Rule: got.Rule, Description: got.Description, Total: 4, SMS: 4, Email: 2, Both: 2,
			MaxFirstNameLen: crmclient.ChannelInts{SMS: 5, Email: 5},
			// Ayşe and İlker, on both channels.
			NonGSMNames: &crmclient.ChannelInts{SMS: 2, Email: 2},
			// İlker is the one English speaker, on both channels.
			Languages: []crmclient.LanguageCount{
				{Language: "tr", Total: 3, SMS: 3, Email: 1},
				{Language: "en", Total: 1, SMS: 1, Email: 1},
			},
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("(-want +got):\n%s", diff)
		}
		if got.Description == "" {
			t.Error("no description")
		}
	})

	t.Run("sample and find are masked", func(t *testing.T) {
		sample, err := c.Sample(t.Context(), exampleRule(), 10, "seed")
		if err != nil || len(sample) != 4 {
			t.Fatalf("Sample = %d customers, %v; want 4", len(sample), err)
		}
		for _, cust := range sample {
			if cust.Language != "tr" && cust.Language != "en" {
				t.Errorf("sample customer %s has language %q, want tr or en", cust.FirstName, cust.Language)
			}
		}
		found, err := c.FindCustomers(t.Context(), "ayse@example.com", 1)
		if err != nil || len(found) != 1 || found[0].FirstName != "Ayşe" {
			t.Fatalf("FindCustomers = %+v, %v", found, err)
		}
		if found[0].Email != "a***@example.com" {
			t.Errorf("email = %q, want it masked", found[0].Email)
		}
	})

	t.Run("an invalid rule is an InvalidRuleError with paths", func(t *testing.T) {
		bad := segment.Rule{Conditions: []segment.Condition{{Type: segment.TypeAttribute, Field: "planet", Op: segment.OpIn, Values: []string{"Mars"}}}}

		_, err := c.Count(t.Context(), bad)

		var inv *crmclient.InvalidRuleError
		if !errors.As(err, &inv) || len(inv.Errors) != 1 || inv.Errors[0].Path != "conditions[0].field" || inv.Errors[0].Code != segment.CodeUnknownField {
			t.Fatalf("err = %v, want one unknown_field error at conditions[0].field", err)
		}
	})
}

func TestAgainstTheRealCRM_Consents(t *testing.T) {
	c, _ := startStandard(t)
	ayse, hakan := crmtest.ID("ayse"), crmtest.ID("hakan")

	got, err := c.ConsentedIDs(t.Context(), "sms", []uuid.UUID{ayse, hakan})
	if err != nil || !slices.Equal(got, []uuid.UUID{ayse}) {
		t.Fatalf("ConsentedIDs = %v, %v; want only ayse", got, err)
	}

	state, err := c.SetConsent(t.Context(), ayse, ptr(false), nil)
	if err != nil || (state != crmclient.ConsentState{SMS: false, Email: true}) {
		t.Fatalf("SetConsent = %+v, %v", state, err)
	}
	if got, _ := c.ConsentedIDs(t.Context(), "sms", []uuid.UUID{ayse}); len(got) != 0 {
		t.Errorf("ayse still consents to sms after withdrawing: %v", got)
	}

	_, err = c.SetConsent(t.Context(), uuid.New(), ptr(true), nil)
	var nf *crmclient.NotFoundError
	if !errors.As(err, &nf) {
		t.Errorf("an unknown customer: err = %v, want *NotFoundError", err)
	}

	_, err = c.SetConsent(t.Context(), ayse, nil, nil)
	var req *crmclient.RequestError
	if !errors.As(err, &req) || req.Status != 422 {
		t.Errorf("nothing to set: err = %v, want *RequestError{Status: 422}", err)
	}
}

func TestAgainstTheRealCRM_WrongTokenIsARequestError(t *testing.T) {
	srv := apitest.Start(t, apitest.Options{Token: token})
	c := newClient(t, srv.URL, func(o *crmclient.Options) { o.Token = "not-the-token" })

	_, err := c.Schema(t.Context())

	var req *crmclient.RequestError
	if !errors.As(err, &req) || req.Status != 401 || req.Code != "unauthorized" {
		t.Fatalf("err = %v, want *RequestError{401, unauthorized}", err)
	}
}

// The approval export walks the whole audience page by page; every recipient
// must come out exactly once, and the ones who did not consent not at all.
func TestAgainstTheRealCRM_ExportWalksEveryRecipientOnce(t *testing.T) {
	srv := apitest.Start(t, apitest.Options{Token: token})
	const total = 2800
	ids := crmtest.Bulk(t, srv.Pool, total, func(i int) crmtest.Customer {
		consents := map[string]bool{"sms": i%7 != 0, "email": true} // every seventh declined sms
		return crmtest.Customer{City: "İstanbul", Events: []crmtest.Event{{Type: "cart_add", At: crmtest.Now().AddDate(0, 0, -5)}}, Consents: consents}
	})
	var want []uuid.UUID
	for i, id := range ids {
		if i%7 != 0 {
			want = append(want, id)
		}
	}
	c := newClient(t, srv.URL)

	for _, limit := range []int{1000, 700} {
		t.Run(fmt.Sprintf("pages of %d", limit), func(t *testing.T) {
			var got []uuid.UUID
			var after *uuid.UUID
			pages := 0
			for {
				page, next, err := c.Export(t.Context(), caseRuleCity(), "sms", after, limit)
				if err != nil {
					t.Fatal(err)
				}
				pages++
				if len(page) > limit {
					t.Fatalf("page of %d recipients with limit %d", len(page), limit)
				}
				for _, rc := range page {
					got = append(got, rc.ID)
				}
				if next == nil {
					break
				}
				after = next
				if pages > 10 {
					t.Fatal("the walk does not end")
				}
			}

			if len(got) != len(want) {
				t.Fatalf("walked %d recipients, want %d", len(got), len(want))
			}
			seen := map[uuid.UUID]bool{}
			for _, id := range got {
				if seen[id] {
					t.Fatalf("recipient %s came out twice", id)
				}
				seen[id] = true
			}
			for _, id := range want {
				if !seen[id] {
					t.Fatalf("recipient %s never came out", id)
				}
			}
		})
	}
}

// caseRuleCity selects everyone in İstanbul.
func caseRuleCity() segment.Rule {
	return segment.Rule{Conditions: []segment.Condition{
		{Type: segment.TypeAttribute, Field: "city", Op: segment.OpIn, Values: []string{"İstanbul"}},
	}}
}

func TestAgainstTheRealCRM_ConnectionsAreReused(t *testing.T) {
	c, _ := startStandard(t)

	var reused, total int
	for range 10 {
		ctx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{
			GotConn: func(info httptrace.GotConnInfo) {
				total++
				if info.Reused {
					reused++
				}
			},
		})
		if _, err := c.Count(ctx, exampleRule()); err != nil {
			t.Fatal(err)
		}
	}
	if total != 10 || reused != 9 {
		t.Errorf("reused %d of %d connections, want 9 of 10", reused, total)
	}
}
