package segmentsql_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arda-canli/campaign-composer/internal/crm/crmtest"
	"github.com/arda-canli/campaign-composer/internal/crm/segmentsql"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// idOf is the ID crmtest gives the customer named key.
func idOf(key string) string { return crmtest.ID(key).String() }

// matching runs where over the standard dataset and returns the keys it selects.
func matching(t *testing.T, pool *pgxpool.Pool, where string, args []any) []string {
	t.Helper()
	rows, err := pool.Query(t.Context(), "SELECT c.email FROM customers c WHERE "+where, args...)
	if err != nil {
		t.Fatalf("query %q: %v", where, err)
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var email string
		if err := rows.Scan(&email); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, crmtest.KeyOf(email))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	slices.Sort(keys)
	return keys
}

func TestCompile_SemanticsOnTheStandardDataset(t *testing.T) {
	pool := crmtest.NewPool(t)
	crmtest.AddMany(t, pool, crmtest.Standard()...)
	now := crmtest.Now()

	tests := []struct {
		name string
		rule segment.Rule
		want []string
	}{
		{"city in", rule(attr("city", segment.OpIn, "İstanbul")), []string{"ayse", "bora", "ece", "gul", "ilker"}},
		{"city in two", rule(attr("city", segment.OpIn, "İzmir", "Bursa")), []string{"deniz", "hakan"}},
		{"city not_in", rule(attr("city", segment.OpNotIn, "İstanbul", "Ankara")), []string{"deniz", "hakan", "kemal"}},
		{"language in", rule(attr("language", segment.OpIn, "en")), []string{"deniz", "ilker", "jale"}},
		{"language not_in", rule(attr("language", segment.OpNotIn, "en")), []string{"ayse", "bora", "cem", "ece", "fatih", "gul", "hakan", "kemal"}},

		// Age boundaries: ayse's birthday is today, bora's tomorrow, ece's was yesterday.
		{"age gte 30 includes a birthday today", rule(age(segment.OpGTE, 30)), []string{"ayse", "cem", "ece", "fatih", "hakan", "ilker", "kemal"}},
		{"age lte 29 excludes a birthday today", rule(age(segment.OpLTE, 29)), []string{"bora", "deniz", "gul", "jale"}},
		{"age gte 29 includes a birthday tomorrow", rule(age(segment.OpGTE, 29)), []string{"ayse", "bora", "cem", "ece", "fatih", "hakan", "ilker", "kemal"}},
		{"age lte 30 includes a birthday today", rule(age(segment.OpLTE, 30)), []string{"ayse", "bora", "deniz", "ece", "gul", "ilker", "jale"}},
		{"age gte 41 includes hakan's birthday today", rule(age(segment.OpGTE, 41)), []string{"fatih", "hakan", "kemal"}},
		{"age gte 42", rule(age(segment.OpGTE, 42)), []string{"fatih", "kemal"}},
		{"age gte 26 includes a leap-day birth", rule(age(segment.OpGTE, 26)), []string{"ayse", "bora", "cem", "ece", "fatih", "gul", "hakan", "ilker", "kemal"}},
		{"age gte 27 excludes it", rule(age(segment.OpGTE, 27)), []string{"ayse", "bora", "cem", "ece", "fatih", "hakan", "ilker", "kemal"}},

		{"cart_add in 30 days", rule(event("cart_add", segment.OpOccurredWithinDays, 30)), []string{"ayse", "bora", "cem", "ece", "ilker", "jale"}},
		{"cart_add in 7 days", rule(event("cart_add", segment.OpOccurredWithinDays, 7)), []string{"cem", "ece", "jale"}},
		{"cart_add in 29 days", rule(event("cart_add", segment.OpOccurredWithinDays, 29)), []string{"ayse", "cem", "ece", "ilker", "jale"}},
		{"cart_add twice in 60 days", rule(eventMin("cart_add", 60, 2)), []string{"ilker"}},
		{"cart_add twice in 30 days", rule(eventMin("cart_add", 30, 2)), nil},
		{"product_view three times in 7 days", rule(eventMin("product_view", 7, 3)), []string{"cem"}},
		{"product_view four times in 7 days", rule(eventMin("product_view", 7, 4)), nil},
		{"no purchase in 30 days", rule(event("purchase", segment.OpNotOccurredWithinDays, 30)), []string{"ayse", "bora", "deniz", "ece", "hakan", "ilker"}},
		{"no cart_add in 90 days", rule(event("cart_add", segment.OpNotOccurredWithinDays, 90)), []string{"deniz", "fatih", "hakan", "kemal"}},

		{"spend gte 1000 in 30 days", rule(spend(segment.OpGTE, 1000, 30)), []string{"fatih", "jale"}},
		{"spend gte 1000.01 in 30 days", rule(spend(segment.OpGTE, 1000.01, 30)), []string{"jale"}},
		{"spend gte 500 in 30 days", rule(spend(segment.OpGTE, 500, 30)), []string{"cem", "fatih", "jale"}},
		{"spend gte 500 in 90 days", rule(spend(segment.OpGTE, 500, 90)), []string{"cem", "ece", "fatih", "jale"}},
		{"spend lte 0 means never bought", rule(spend(segment.OpLTE, 0, 30)), []string{"ayse", "bora", "deniz", "ece", "hakan", "ilker"}},
		// 0.10 + 0.20 is exactly 0.30 in numeric; the float 0.3 must not tip it over.
		{"spend lte 0.3 is not fooled by float rounding", rule(spend(segment.OpLTE, 0.3, 30)), []string{"ayse", "bora", "deniz", "ece", "hakan", "ilker", "kemal"}},
		{"spend gte 0.3 is not fooled by float rounding", rule(spend(segment.OpGTE, 0.3, 30)), []string{"cem", "fatih", "gul", "jale", "kemal"}},
		{"spend gte 0 matches everyone", rule(spend(segment.OpGTE, 0, 30)), []string{"ayse", "bora", "cem", "deniz", "ece", "fatih", "gul", "hakan", "ilker", "jale", "kemal"}},

		{
			name: "the example rule",
			rule: rule(attr("city", segment.OpIn, "İstanbul"), event("cart_add", segment.OpOccurredWithinDays, 30), event("purchase", segment.OpNotOccurredWithinDays, 30)),
			want: []string{"ayse", "bora", "ece", "ilker"},
		},
		{
			name: "attribute, age and language together",
			rule: rule(attr("city", segment.OpIn, "İstanbul"), age(segment.OpGTE, 30), attr("language", segment.OpIn, "tr")),
			want: []string{"ayse", "ece"},
		},
		// Customer conditions: the IDs are those crmtest gives its customers.
		{"customer in one", rule(customers(idOf("ayse"))), []string{"ayse"}},
		{"customer in several", rule(customers(idOf("cem"), idOf("ayse"), idOf("bora"))), []string{"ayse", "bora", "cem"}},
		{"customer in, nobody has that id", rule(customers("00000000-0000-4000-8000-000000000001")), nil},
		{"customer in, one of the ids exists", rule(customers("00000000-0000-4000-8000-000000000001", idOf("deniz"))), []string{"deniz"}},
		{"customer in, written in upper case", rule(customers(strings.ToUpper(idOf("ayse")))), []string{"ayse"}},
		{
			// A named customer who does not fit the rest of the rule is not reached.
			name: "customer and city together",
			rule: rule(customers(idOf("ayse"), idOf("cem"), idOf("deniz"), idOf("ece")), attr("city", segment.OpIn, "İstanbul")),
			want: []string{"ayse", "ece"},
		},
		{
			name: "customer and the example rule together",
			rule: rule(
				customers(idOf("ayse"), idOf("cem"), idOf("ilker"), idOf("fatih")),
				attr("city", segment.OpIn, "İstanbul"),
				event("cart_add", segment.OpOccurredWithinDays, 30),
				event("purchase", segment.OpNotOccurredWithinDays, 30),
			),
			want: []string{"ayse", "ilker"},
		},
		{
			// Row 3 of T3c: overlapping customer conditions apply their intersection.
			name: "two overlapping customer conditions apply the intersection",
			rule: rule(
				customers(idOf("ayse"), idOf("bora"), idOf("cem")),
				customers(idOf("bora"), idOf("cem"), idOf("deniz")),
			),
			want: []string{"bora", "cem"},
		},
		{
			name: "two disjoint customer conditions match nobody",
			rule: rule(customers(idOf("ayse")), customers(idOf("bora"))),
			want: nil,
		},
		{
			name: "contradictory conditions match nobody",
			rule: rule(attr("city", segment.OpIn, "Ankara"), attr("city", segment.OpIn, "İzmir")),
			want: nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			where, args, err := segmentsql.Compile(tc.rule, now, 0)
			if err != nil {
				t.Fatalf("Compile: %v", err)
			}
			if diff := cmp.Diff(tc.want, matching(t, pool, where, args)); diff != "" {
				t.Errorf("matched customers (-want +got):\n%s", diff)
			}
		})
	}
}

func TestCompile_OffsetSitsBehindExistingArguments(t *testing.T) {
	pool := crmtest.NewPool(t)
	crmtest.AddMany(t, pool, crmtest.Standard()...)
	where, args, err := segmentsql.Compile(rule(attr("city", segment.OpIn, "Ankara")), crmtest.Now(), 2)
	if err != nil {
		t.Fatal(err)
	}

	// $1 and $2 belong to the caller; the compiled fragment starts at $3.
	got := matching(t, pool, "c.email <> $1 AND c.language <> $2 AND "+where, append([]any{"cem@example.com", "xx"}, args...))

	if diff := cmp.Diff([]string{"fatih", "jale"}, got); diff != "" {
		t.Errorf("(-want +got):\n%s", diff)
	}
}

func TestConsentPredicate_Semantics(t *testing.T) {
	pool := crmtest.NewPool(t)
	crmtest.AddMany(t, pool, crmtest.Standard()...)

	// A customer with no row, and one who declined, are both not consented.
	tests := []struct {
		channel string
		want    []string
	}{
		{"sms", []string{"ayse", "bora", "ece", "fatih", "gul", "ilker", "jale"}},
		{"email", []string{"ayse", "cem", "fatih", "gul", "ilker"}},
	}
	for _, tc := range tests {
		t.Run(tc.channel, func(t *testing.T) {
			where, args, err := segmentsql.ConsentPredicate(tc.channel, 0)
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tc.want, matching(t, pool, where, args)); diff != "" {
				t.Errorf("consented customers (-want +got):\n%s", diff)
			}
		})
	}
}

// A named customer is reached only on the channels they consented to. The
// predicate is ANDed on exactly as the CRM's export does it.
func TestCompile_CustomerConditionRespectsConsent(t *testing.T) {
	pool := crmtest.NewPool(t)
	crmtest.AddMany(t, pool, crmtest.Standard()...)
	now := crmtest.Now()

	// ayse has both, bora only SMS, cem only email, deniz has no consent row,
	// hakan declined both.
	named := rule(customers(idOf("ayse"), idOf("bora"), idOf("cem"), idOf("deniz"), idOf("hakan")))
	tests := []struct {
		channel string
		want    []string
	}{
		{"sms", []string{"ayse", "bora"}},
		{"email", []string{"ayse", "cem"}},
	}
	for _, tc := range tests {
		t.Run(tc.channel, func(t *testing.T) {
			where, args, err := segmentsql.Compile(named, now, 0)
			if err != nil {
				t.Fatal(err)
			}
			consent, cargs, err := segmentsql.ConsentPredicate(tc.channel, len(args))
			if err != nil {
				t.Fatal(err)
			}
			got := matching(t, pool, where+" AND "+consent, append(args, cargs...))
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("reached on %s (-want +got):\n%s", tc.channel, diff)
			}
		})
	}
}
