package segment_test

import (
	"strings"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/segment"
)

func TestDescribeExampleRule(t *testing.T) {
	c := testCatalog()
	r, errs := segment.Validate(mustDecode(t, exampleRuleJSON), c)
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %+v", errs)
	}
	const want = "city is İstanbul and added to cart in the last 30 days and no purchase in the last 30 days"
	if got := segment.Describe(r, c); got != want {
		t.Errorf("Describe =\n  %q\nwant\n  %q", got, want)
	}
}

func TestDescribeConditions(t *testing.T) {
	tests := []struct {
		name string
		cond segment.Condition
		want string
	}{
		{"one city", segment.Condition{Type: "attribute", Field: "city", Op: "in", Values: []string{"İstanbul"}},
			"city is İstanbul"},
		{"several cities", segment.Condition{Type: "attribute", Field: "city", Op: "in", Values: []string{"İstanbul", "Ankara"}},
			"city is one of İstanbul, Ankara"},
		{"one city excluded", segment.Condition{Type: "attribute", Field: "city", Op: "not_in", Values: []string{"İzmir"}},
			"city is not İzmir"},
		{"several cities excluded", segment.Condition{Type: "attribute", Field: "city", Op: "not_in", Values: []string{"İzmir", "Ankara"}},
			"city is not one of İzmir, Ankara"},
		{"age at least", segment.Condition{Type: "number", Field: "age", Op: "gte", Value: ptr(25)},
			"age at least 25"},
		{"age at most", segment.Condition{Type: "number", Field: "age", Op: "lte", Value: ptr(40)},
			"age at most 40"},

		{"cart add", segment.Condition{Type: "event", Event: "cart_add", Op: "occurred_within_days", Days: ptr(30), MinCount: ptr(1)},
			"added to cart in the last 30 days"},
		{"cart add without min_count", segment.Condition{Type: "event", Event: "cart_add", Op: "occurred_within_days", Days: ptr(30)},
			"added to cart in the last 30 days"},
		{"cart add several times", segment.Condition{Type: "event", Event: "cart_add", Op: "occurred_within_days", Days: ptr(14), MinCount: ptr(2)},
			"added to cart at least 2 times in the last 14 days"},
		{"no cart add", segment.Condition{Type: "event", Event: "cart_add", Op: "not_occurred_within_days", Days: ptr(30)},
			"no cart addition in the last 30 days"},
		{"purchase", segment.Condition{Type: "event", Event: "purchase", Op: "occurred_within_days", Days: ptr(7), MinCount: ptr(1)},
			"purchased in the last 7 days"},
		{"purchase several times", segment.Condition{Type: "event", Event: "purchase", Op: "occurred_within_days", Days: ptr(90), MinCount: ptr(3)},
			"purchased at least 3 times in the last 90 days"},
		{"no purchase", segment.Condition{Type: "event", Event: "purchase", Op: "not_occurred_within_days", Days: ptr(30)},
			"no purchase in the last 30 days"},
		{"product view", segment.Condition{Type: "event", Event: "product_view", Op: "occurred_within_days", Days: ptr(7), MinCount: ptr(1)},
			"viewed a product in the last 7 days"},
		{"no product view", segment.Condition{Type: "event", Event: "product_view", Op: "not_occurred_within_days", Days: ptr(7)},
			"no product view in the last 7 days"},
		{"a single day", segment.Condition{Type: "event", Event: "purchase", Op: "occurred_within_days", Days: ptr(1), MinCount: ptr(1)},
			"purchased in the last day"},
		{"an event the describer has no wording for", segment.Condition{Type: "event", Event: "wishlist_add", Op: "occurred_within_days", Days: ptr(10), MinCount: ptr(1)},
			"wishlist add in the last 10 days"},
		{"no event the describer has no wording for", segment.Condition{Type: "event", Event: "wishlist_add", Op: "not_occurred_within_days", Days: ptr(10)},
			"no wishlist add in the last 10 days"},

		{"spend at least", segment.Condition{Type: "spend", Op: "gte", Amount: ptr(5000.0), Days: ptr(90)},
			"spent at least 5,000 TRY in the last 90 days"},
		{"spend at most", segment.Condition{Type: "spend", Op: "lte", Amount: ptr(250.0), Days: ptr(30)},
			"spent at most 250 TRY in the last 30 days"},
		{"spend with thousands groups", segment.Condition{Type: "spend", Op: "gte", Amount: ptr(10_000_000.0), Days: ptr(365)},
			"spent at least 10,000,000 TRY in the last 365 days"},
		{"spend with kuruş", segment.Condition{Type: "spend", Op: "gte", Amount: ptr(1234567.5), Days: ptr(30)},
			"spent at least 1,234,567.50 TRY in the last 30 days"},
		{"spend of zero", segment.Condition{Type: "spend", Op: "lte", Amount: ptr(0.0), Days: ptr(30)},
			"spent at most 0 TRY in the last 30 days"},

		{"one customer", customers(idA), "customer is a specific customer"},
		{"several customers", customers(idA, idB, idC), "customer is one of 3 specific customers"},
		{"two customers", customers(idA, idB), "customer is one of 2 specific customers"},
	}
	c := testCatalog()
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := segment.Describe(segment.Rule{Conditions: []segment.Condition{tc.cond}}, c)
			if got != tc.want {
				t.Errorf("Describe = %q, want %q", got, tc.want)
			}
			// The funnel labels each step with one condition's wording; it must
			// be the very text rule_description is made of.
			if got := segment.DescribeCondition(tc.cond); got != tc.want {
				t.Errorf("DescribeCondition = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDescribeJoinsWithAnd(t *testing.T) {
	r := segment.Rule{Conditions: []segment.Condition{
		{Type: "number", Field: "age", Op: "gte", Value: ptr(25)},
		{Type: "attribute", Field: "language", Op: "in", Values: []string{"tr"}},
	}}
	if got, want := segment.Describe(r, testCatalog()), "age at least 25 and language is tr"; got != want {
		t.Errorf("Describe = %q, want %q", got, want)
	}
}

// Describe is DescribeCondition joined with " and ", so a label built from one
// condition can never drift from the sentence it is a part of.
func TestDescribeIsTheConditionsJoinedWithAnd(t *testing.T) {
	c := testCatalog()
	r, errs := segment.Validate(mustDecode(t, exampleRuleJSON), c)
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %+v", errs)
	}
	parts := make([]string, len(r.Conditions))
	for i, cond := range r.Conditions {
		parts[i] = segment.DescribeCondition(cond)
	}
	if got, want := strings.Join(parts, " and "), segment.Describe(r, c); got != want {
		t.Errorf("the conditions joined = %q, Describe = %q", got, want)
	}
}

func TestDescribeEmptyRule(t *testing.T) {
	if got := segment.Describe(segment.Rule{}, testCatalog()); got != "" {
		t.Errorf("Describe(empty) = %q, want empty", got)
	}
}

// Describe is documented for validated rules, but it must not panic on
// anything else: it runs on the way to showing an error to a person.
func TestDescribeDoesNotPanicOnUnvalidatedRules(t *testing.T) {
	r := segment.Rule{Conditions: []segment.Condition{
		{},
		{Type: "event"},
		{Type: "number"},
		{Type: "spend"},
		{Type: "attribute"},
		{Type: "customer"},
		{Type: "mystery"},
	}}
	_ = segment.Describe(r, testCatalog())
}

// IDs mean nothing to a marketer, so they are never part of the wording.
func TestDescribeNeverPrintsCustomerIDs(t *testing.T) {
	r := segment.Rule{Conditions: []segment.Condition{
		{Type: "attribute", Field: "city", Op: "in", Values: []string{"İstanbul"}},
		customers(idA, idB),
	}}
	got := segment.Describe(r, testCatalog())
	if want := "city is İstanbul and customer is one of 2 specific customers"; got != want {
		t.Errorf("Describe = %q, want %q", got, want)
	}
	for _, id := range []string{idA, idB} {
		if strings.Contains(got, id) || strings.Contains(got, id[:8]) {
			t.Errorf("Describe %q prints part of the ID %s", got, id)
		}
	}
}
