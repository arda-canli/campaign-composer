package segment_test

import (
	"math"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/segment"
)

func TestValidateExampleRule(t *testing.T) {
	r := mustDecode(t, exampleRuleJSON)

	got, errs := segment.Validate(r, testCatalog())
	if len(errs) != 0 {
		t.Fatalf("Validate returned errors: %+v", errs)
	}

	want := segment.Rule{Conditions: []segment.Condition{
		{Type: "attribute", Field: "city", Op: "in", Values: []string{"İstanbul"}},
		{Type: "event", Event: "cart_add", Op: "occurred_within_days", Days: ptr(30), MinCount: ptr(1)},
		{Type: "event", Event: "purchase", Op: "not_occurred_within_days", Days: ptr(30)},
	}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("normalised rule mismatch (-want +got):\n%s", diff)
	}
}

func TestValidateNormalisesTurkishCase(t *testing.T) {
	tests := []struct{ in, want string }{
		{"istanbul", "İstanbul"},
		{"ISTANBUL", "İstanbul"},
		{" Istanbul ", "İstanbul"},
		{"İSTANBUL", "İstanbul"},
		{"ıstanbul", "İstanbul"},
		{"\tİstanbul\n", "İstanbul"},
		{"izmir", "İzmir"},
		{"IZMIR", "İzmir"},
		{"şanlıurfa", "Şanlıurfa"},
		{"ŞANLIURFA", "Şanlıurfa"},
		{"BARTIN", "Bartın"},
		{"bartın", "Bartın"},
		{"ankara", "Ankara"},
		{"ANKARA", "Ankara"},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			r := segment.Rule{Conditions: []segment.Condition{
				{Type: "attribute", Field: "city", Op: "in", Values: []string{tc.in}},
			}}
			got, errs := segment.Validate(r, testCatalog())
			if len(errs) != 0 {
				t.Fatalf("unexpected errors: %+v", errs)
			}
			if v := got.Conditions[0].Values[0]; v != tc.want {
				t.Errorf("value = %q, want %q", v, tc.want)
			}
		})
	}
}

func TestValidateSuggestsClosestKnownValue(t *testing.T) {
	tests := []struct {
		name       string
		value      string
		wantSuggst string // empty means no suggestion expected
	}{
		{"typo", "Istanbull", "İstanbul"},
		{"missing letter", "Ankra", "Ankara"},
		{"dropped diacritics", "Sanliurfa", "Şanlıurfa"},
		{"nothing close", "Atlantis", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := segment.Rule{Conditions: []segment.Condition{
				{Type: "attribute", Field: "city", Op: "in", Values: []string{tc.value}},
			}}
			_, errs := segment.Validate(r, testCatalog())
			if len(errs) != 1 || errs[0].Code != "unknown_value" || errs[0].Path != "conditions[0].values[0]" {
				t.Fatalf("errors = %+v, want one unknown_value at conditions[0].values[0]", errs)
			}
			msg := errs[0].Message
			if tc.wantSuggst == "" {
				if strings.Contains(msg, "did you mean") {
					t.Errorf("message %q suggests a value, want none", msg)
				}
				return
			}
			if want := `did you mean "` + tc.wantSuggst + `"?`; !strings.Contains(msg, want) {
				t.Errorf("message %q does not contain %q", msg, want)
			}
		})
	}
}

// TestValidateErrorTable gives every validation code at least one row, each
// with the exact path.
func TestValidateErrorTable(t *testing.T) {
	cityIn := func(v ...string) segment.Condition {
		return segment.Condition{Type: "attribute", Field: "city", Op: "in", Values: v}
	}
	cityNotIn := func(v ...string) segment.Condition {
		return segment.Condition{Type: "attribute", Field: "city", Op: "not_in", Values: v}
	}
	occurred := func(event string, days int) segment.Condition {
		return segment.Condition{Type: "event", Event: event, Op: "occurred_within_days", Days: ptr(days)}
	}
	notOccurred := func(event string, days int) segment.Condition {
		return segment.Condition{Type: "event", Event: event, Op: "not_occurred_within_days", Days: ptr(days)}
	}

	elevenValid := make([]segment.Condition, 0, 11)
	for i := range 11 {
		elevenValid = append(elevenValid, segment.Condition{Type: "number", Field: "age", Op: "gte", Value: ptr(20 + i)})
	}
	elevenWithTwoBad := append([]segment.Condition(nil), elevenValid...)
	elevenWithTwoBad[2] = segment.Condition{Type: "number", Field: "age", Op: "gte", Value: ptr(5)}
	elevenWithTwoBad[10] = segment.Condition{Type: "number", Field: "age", Op: "gte", Value: ptr(500)}

	tests := []struct {
		name  string
		conds []segment.Condition
		want  []string
	}{
		// required
		{"missing type", []segment.Condition{{}}, []string{"conditions[0].type required"}},
		{"attribute missing field", []segment.Condition{{Type: "attribute", Op: "in", Values: []string{"Ankara"}}},
			[]string{"conditions[0].field required"}},
		{"attribute missing op", []segment.Condition{{Type: "attribute", Field: "city", Values: []string{"Ankara"}}},
			[]string{"conditions[0].op required"}},
		{"attribute missing values", []segment.Condition{{Type: "attribute", Field: "city", Op: "in"}},
			[]string{"conditions[0].values required"}},
		{"number missing value", []segment.Condition{{Type: "number", Field: "age", Op: "gte"}},
			[]string{"conditions[0].value required"}},
		{"number missing field", []segment.Condition{{Type: "number", Op: "gte", Value: ptr(20)}},
			[]string{"conditions[0].field required"}},
		{"event missing event", []segment.Condition{{Type: "event", Op: "occurred_within_days", Days: ptr(5)}},
			[]string{"conditions[0].event required"}},
		{"event missing days", []segment.Condition{{Type: "event", Event: "purchase", Op: "occurred_within_days"}},
			[]string{"conditions[0].days required"}},
		{"event missing op", []segment.Condition{{Type: "event", Event: "purchase", Days: ptr(5)}},
			[]string{"conditions[0].op required"}},
		{"spend missing amount", []segment.Condition{{Type: "spend", Op: "gte", Days: ptr(30)}},
			[]string{"conditions[0].amount required"}},
		{"spend missing days", []segment.Condition{{Type: "spend", Op: "gte", Amount: ptr(100.0)}},
			[]string{"conditions[0].days required"}},

		// unknown_type, unknown_field, unknown_event, unknown_op
		{"unknown type", []segment.Condition{{Type: "segment", Op: "in"}}, []string{"conditions[0].type unknown_type"}},
		{"unknown attribute field", []segment.Condition{{Type: "attribute", Field: "country", Op: "in", Values: []string{"TR"}}},
			[]string{"conditions[0].field unknown_field"}},
		{"number field used as attribute", []segment.Condition{{Type: "attribute", Field: "age", Op: "in", Values: []string{"30"}}},
			[]string{"conditions[0].field unknown_field"}},
		{"unknown number field", []segment.Condition{{Type: "number", Field: "height", Op: "gte", Value: ptr(20)}},
			[]string{"conditions[0].field unknown_field"}},
		{"unknown event", []segment.Condition{occurred("refund", 5)}, []string{"conditions[0].event unknown_event"}},
		{"attribute with gte", []segment.Condition{{Type: "attribute", Field: "city", Op: "gte", Values: []string{"Ankara"}}},
			[]string{"conditions[0].op unknown_op"}},
		{"number with in", []segment.Condition{{Type: "number", Field: "age", Op: "in", Value: ptr(20)}},
			[]string{"conditions[0].op unknown_op"}},
		{"event with gte", []segment.Condition{{Type: "event", Event: "purchase", Op: "gte", Days: ptr(5)}},
			[]string{"conditions[0].op unknown_op"}},
		{"spend with in", []segment.Condition{{Type: "spend", Op: "in", Amount: ptr(100.0), Days: ptr(30)}},
			[]string{"conditions[0].op unknown_op"}},

		// unexpected_field
		{"days on attribute", []segment.Condition{{Type: "attribute", Field: "city", Op: "in", Values: []string{"Ankara"}, Days: ptr(3)}},
			[]string{"conditions[0].days unexpected_field"}},
		{"values on number", []segment.Condition{{Type: "number", Field: "age", Op: "gte", Value: ptr(20), Values: []string{"x"}}},
			[]string{"conditions[0].values unexpected_field"}},
		{"field on event", []segment.Condition{{Type: "event", Field: "city", Event: "purchase", Op: "occurred_within_days", Days: ptr(5)}},
			[]string{"conditions[0].field unexpected_field"}},
		{"event name on spend", []segment.Condition{{Type: "spend", Event: "purchase", Op: "gte", Amount: ptr(10.0), Days: ptr(5)}},
			[]string{"conditions[0].event unexpected_field"}},
		{"amount on number", []segment.Condition{{Type: "number", Field: "age", Op: "gte", Value: ptr(20), Amount: ptr(1.0)}},
			[]string{"conditions[0].amount unexpected_field"}},
		{"value on attribute", []segment.Condition{{Type: "attribute", Field: "city", Op: "in", Values: []string{"Ankara"}, Value: ptr(1)}},
			[]string{"conditions[0].value unexpected_field"}},
		{"min_count above 1 on not_occurred", []segment.Condition{
			{Type: "event", Event: "purchase", Op: "not_occurred_within_days", Days: ptr(5), MinCount: ptr(2)}},
			[]string{"conditions[0].min_count unexpected_field"}},

		// out_of_range
		{"age below min", []segment.Condition{{Type: "number", Field: "age", Op: "gte", Value: ptr(12)}},
			[]string{"conditions[0].value out_of_range"}},
		{"age above max", []segment.Condition{{Type: "number", Field: "age", Op: "lte", Value: ptr(121)}},
			[]string{"conditions[0].value out_of_range"}},
		{"days zero", []segment.Condition{occurred("purchase", 0)}, []string{"conditions[0].days out_of_range"}},
		{"days negative", []segment.Condition{occurred("purchase", -4)}, []string{"conditions[0].days out_of_range"}},
		{"days 366", []segment.Condition{notOccurred("purchase", 366)}, []string{"conditions[0].days out_of_range"}},
		{"min_count zero", []segment.Condition{
			{Type: "event", Event: "purchase", Op: "occurred_within_days", Days: ptr(5), MinCount: ptr(0)}},
			[]string{"conditions[0].min_count out_of_range"}},
		{"min_count huge", []segment.Condition{
			{Type: "event", Event: "purchase", Op: "occurred_within_days", Days: ptr(5), MinCount: ptr(1001)}},
			[]string{"conditions[0].min_count out_of_range"}},
		{"amount negative", []segment.Condition{{Type: "spend", Op: "gte", Amount: ptr(-1.0), Days: ptr(30)}},
			[]string{"conditions[0].amount out_of_range"}},
		{"amount above max", []segment.Condition{{Type: "spend", Op: "gte", Amount: ptr(10_000_000.01), Days: ptr(30)}},
			[]string{"conditions[0].amount out_of_range"}},
		{"amount NaN", []segment.Condition{{Type: "spend", Op: "gte", Amount: ptr(math.NaN()), Days: ptr(30)}},
			[]string{"conditions[0].amount out_of_range"}},
		{"amount infinite", []segment.Condition{{Type: "spend", Op: "lte", Amount: ptr(math.Inf(1)), Days: ptr(30)}},
			[]string{"conditions[0].amount out_of_range"}},
		{"spend days 366", []segment.Condition{{Type: "spend", Op: "gte", Amount: ptr(10.0), Days: ptr(366)}},
			[]string{"conditions[0].days out_of_range"}},

		// too_many
		{"too many conditions", elevenValid, []string{"conditions too_many"}},
		{"too many values", []segment.Condition{{Type: "attribute", Field: "language", Op: "in", Values: []string{"tr", "en", "tr"}}},
			[]string{"conditions[0].values too_many"}},

		// too_long (checked before the known-value lookup)
		{"value too long", []segment.Condition{cityIn(strings.Repeat("a", 41))},
			[]string{"conditions[0].values[0] too_long"}},
		{"value of max length is checked against known values", []segment.Condition{cityIn(strings.Repeat("a", 40))},
			[]string{"conditions[0].values[0] unknown_value"}},
		{"too_long counts characters not bytes", []segment.Condition{cityIn(strings.Repeat("ş", 40))},
			[]string{"conditions[0].values[0] unknown_value"}},

		// unknown_value
		{"unknown city", []segment.Condition{cityIn("Atlantis")}, []string{"conditions[0].values[0] unknown_value"}},
		{"second value unknown", []segment.Condition{cityIn("Ankara", "Atlantis")},
			[]string{"conditions[0].values[1] unknown_value"}},
		{"unknown language", []segment.Condition{{Type: "attribute", Field: "language", Op: "in", Values: []string{"de"}}},
			[]string{"conditions[0].values[0] unknown_value"}},

		// empty
		{"no conditions", nil, []string{"conditions empty"}},
		{"empty values list", []segment.Condition{{Type: "attribute", Field: "city", Op: "in", Values: []string{}}},
			[]string{"conditions[0].values empty"}},
		{"blank value", []segment.Condition{cityIn("Ankara", "   ")}, []string{"conditions[0].values[1] empty"}},

		// contradiction
		{"occurred and not occurred in the same window", []segment.Condition{
			occurred("purchase", 30), notOccurred("purchase", 30)},
			[]string{"conditions[1] contradiction"}},
		{"occurred window inside the not-occurred window", []segment.Condition{
			occurred("purchase", 7), notOccurred("purchase", 30)},
			[]string{"conditions[1] contradiction"}},
		{"not occurred listed first", []segment.Condition{
			notOccurred("purchase", 30), occurred("purchase", 7)},
			[]string{"conditions[1] contradiction"}},
		{"not occurred listed first, same window", []segment.Condition{
			notOccurred("purchase", 30), occurred("purchase", 30)},
			[]string{"conditions[1] contradiction"}},
		// Attribute contradictions: the values still allowed on a field are the
		// intersection of its "in" lists minus the union of its "not_in" lists.
		// The error goes on the condition that empties that set.
		{"in and not_in with the same single value", []segment.Condition{
			cityIn("İstanbul"), cityNotIn("istanbul")},
			[]string{"conditions[1] contradiction"}},
		{"not_in listed before in", []segment.Condition{
			cityNotIn("İstanbul"), cityIn("İstanbul")},
			[]string{"conditions[1] contradiction"}},
		{"in lists with nothing in common", []segment.Condition{
			cityIn("Ankara"), cityIn("İzmir")},
			[]string{"conditions[1] contradiction"}},
		{"several not_in lists together cover the in list", []segment.Condition{
			cityIn("Ankara", "İzmir"), cityNotIn("Ankara"), cityNotIn("İzmir")},
			[]string{"conditions[2] contradiction"}},
		{"not_in empties what the in lists left", []segment.Condition{
			cityIn("Ankara", "İzmir"), cityIn("İzmir", "Bartın"), cityNotIn("İzmir")},
			[]string{"conditions[2] contradiction"}},
		{"reported once, on the condition that empties the set", []segment.Condition{
			cityIn("Ankara"), cityIn("İzmir"), cityIn("Bartın"), cityNotIn("Ankara")},
			[]string{"conditions[1] contradiction"}},
		{"an independent field is checked on its own", []segment.Condition{
			cityIn("Ankara"), cityNotIn("Ankara"),
			{Type: "attribute", Field: "language", Op: "in", Values: []string{"tr"}}},
			[]string{"conditions[1] contradiction"}},

		// Not contradictions: they must pass.
		{"occurred window wider than the not-occurred window", []segment.Condition{
			occurred("purchase", 60), notOccurred("purchase", 30)}, nil},
		{"same days on different events", []segment.Condition{
			occurred("cart_add", 30), notOccurred("purchase", 30)}, nil},
		{"not_in leaves one of the in values", []segment.Condition{
			cityIn("İstanbul", "Ankara"), cityNotIn("istanbul")}, nil},
		{"in lists that overlap", []segment.Condition{
			cityIn("Ankara", "İzmir"), cityIn("İzmir", "Bartın")}, nil},
		{"not_in on its own", []segment.Condition{
			cityNotIn("Ankara"), cityNotIn("İzmir")}, nil},
		{"in lists on different fields share nothing", []segment.Condition{
			cityIn("Ankara"),
			{Type: "attribute", Field: "language", Op: "in", Values: []string{"tr"}}}, nil},
		{"same value on different fields", []segment.Condition{
			{Type: "attribute", Field: "language", Op: "in", Values: []string{"tr"}},
			{Type: "attribute", Field: "city", Op: "not_in", Values: []string{"Ankara"}}}, nil},

		// Several errors are all returned, ordered by path.
		{"errors in different conditions are all reported", []segment.Condition{
			{Type: "attribute", Field: "country", Op: "in", Values: []string{"TR"}},
			{Type: "number", Field: "age", Op: "gte", Value: ptr(500)},
			occurred("refund", 0),
		}, []string{
			"conditions[0].field unknown_field",
			"conditions[1].value out_of_range",
			"conditions[2].days out_of_range",
			"conditions[2].event unknown_event",
		}},
		{"indices order numerically, not as text", elevenWithTwoBad, []string{
			"conditions too_many",
			"conditions[2].value out_of_range",
			"conditions[10].value out_of_range",
		}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, errs := segment.Validate(segment.Rule{Conditions: tc.conds}, testCatalog())
			got := errKeys(errs)
			if len(got) == 0 {
				got = nil
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("errors mismatch (-want +got):\n%s", diff)
			}
			for _, e := range errs {
				if e.Message == "" {
					t.Errorf("error %s %s has an empty message", e.Path, e.Code)
				}
			}
		})
	}
}

func TestValidateEventWindowDefaults(t *testing.T) {
	ev := func(op string, days int, minCount *int) segment.Condition {
		return segment.Condition{Type: "event", Event: "purchase", Op: op, Days: ptr(days), MinCount: minCount}
	}
	tests := []struct {
		name         string
		in           segment.Condition
		wantMinCount *int
	}{
		{"min_count omitted defaults to 1", ev("occurred_within_days", 30, nil), ptr(1)},
		{"explicit min_count kept", ev("occurred_within_days", 30, ptr(3)), ptr(3)},
		{"days 1 is valid", ev("occurred_within_days", 1, nil), ptr(1)},
		{"days 365 is valid", ev("occurred_within_days", 365, nil), ptr(1)},
		{"not_occurred has no min_count", ev("not_occurred_within_days", 30, nil), nil},
		{"not_occurred drops the 1 the tool schema forces", ev("not_occurred_within_days", 30, ptr(1)), nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, errs := segment.Validate(segment.Rule{Conditions: []segment.Condition{tc.in}}, testCatalog())
			if len(errs) != 0 {
				t.Fatalf("unexpected errors: %+v", errs)
			}
			if diff := cmp.Diff(tc.wantMinCount, got.Conditions[0].MinCount); diff != "" {
				t.Errorf("MinCount mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestValidateRemovesExactDuplicates(t *testing.T) {
	cartAdd := func(days int) segment.Condition {
		return segment.Condition{Type: "event", Event: "cart_add", Op: "occurred_within_days", Days: ptr(days)}
	}
	city := func(v string) segment.Condition {
		return segment.Condition{Type: "attribute", Field: "city", Op: "in", Values: []string{v}}
	}
	cityAnyOf := func(a, b string) segment.Condition {
		return segment.Condition{Type: "attribute", Field: "city", Op: "in", Values: []string{a, b}}
	}

	tests := []struct {
		name  string
		conds []segment.Condition
		want  []segment.Condition
	}{
		{
			name:  "exact duplicates collapse to the first",
			conds: []segment.Condition{cartAdd(30), city("Ankara"), cartAdd(30)},
			want: []segment.Condition{
				{Type: "event", Event: "cart_add", Op: "occurred_within_days", Days: ptr(30), MinCount: ptr(1)},
				city("Ankara"),
			},
		},
		{
			name:  "duplicates are found after normalisation",
			conds: []segment.Condition{city("istanbul"), city(" İSTANBUL ")},
			want:  []segment.Condition{city("İstanbul")},
		},
		{
			name:  "an omitted min_count equals an explicit 1",
			conds: []segment.Condition{cartAdd(30), {Type: "event", Event: "cart_add", Op: "occurred_within_days", Days: ptr(30), MinCount: ptr(1)}},
			want:  []segment.Condition{{Type: "event", Event: "cart_add", Op: "occurred_within_days", Days: ptr(30), MinCount: ptr(1)}},
		},
		{
			name:  "near-duplicates with different days are kept",
			conds: []segment.Condition{cartAdd(30), cartAdd(31)},
			want: []segment.Condition{
				{Type: "event", Event: "cart_add", Op: "occurred_within_days", Days: ptr(30), MinCount: ptr(1)},
				{Type: "event", Event: "cart_add", Op: "occurred_within_days", Days: ptr(31), MinCount: ptr(1)},
			},
		},
		{
			// in[Ankara] and in[İzmir] would contradict each other, so the second
			// condition widens the list instead.
			name:  "near-duplicates with different values are kept in the author's order",
			conds: []segment.Condition{city("Ankara"), cityAnyOf("Ankara", "İzmir"), city("Ankara")},
			want:  []segment.Condition{city("Ankara"), cityAnyOf("Ankara", "İzmir")},
		},
		{
			name: "values repeated inside one list collapse",
			conds: []segment.Condition{
				{Type: "attribute", Field: "city", Op: "in", Values: []string{"istanbul", "Ankara", "İstanbul"}}},
			want: []segment.Condition{
				{Type: "attribute", Field: "city", Op: "in", Values: []string{"İstanbul", "Ankara"}}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, errs := segment.Validate(segment.Rule{Conditions: tc.conds}, testCatalog())
			if len(errs) != 0 {
				t.Fatalf("unexpected errors: %+v", errs)
			}
			if diff := cmp.Diff(tc.want, got.Conditions); diff != "" {
				t.Errorf("conditions mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestValidateNumbersAndSpend(t *testing.T) {
	r := segment.Rule{Conditions: []segment.Condition{
		{Type: "number", Field: "age", Op: "gte", Value: ptr(13)},
		{Type: "number", Field: "age", Op: "lte", Value: ptr(120)},
		{Type: "spend", Op: "gte", Amount: ptr(5000.0), Days: ptr(90)},
		{Type: "spend", Op: "lte", Amount: ptr(0.0), Days: ptr(365)},
		{Type: "spend", Op: "lte", Amount: ptr(10_000_000.0), Days: ptr(1)},
	}}
	got, errs := segment.Validate(r, testCatalog())
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %+v", errs)
	}
	if diff := cmp.Diff(r.Conditions, got.Conditions); diff != "" {
		t.Errorf("a valid rule must come back unchanged (-want +got):\n%s", diff)
	}
}

func TestValidateClearsNegativeZeroAmount(t *testing.T) {
	r := segment.Rule{Conditions: []segment.Condition{
		{Type: "spend", Op: "lte", Amount: ptr(math.Copysign(0, -1)), Days: ptr(30)},
	}}
	got, errs := segment.Validate(r, testCatalog())
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %+v", errs)
	}
	if math.Signbit(*got.Conditions[0].Amount) {
		t.Error("amount is still negative zero")
	}
}

func TestValidateFreeTextAttribute(t *testing.T) {
	c := segment.DefaultCatalog(nil) // no known cities: city is free text
	r := segment.Rule{Conditions: []segment.Condition{
		{Type: "attribute", Field: "city", Op: "in", Values: []string{"  Gaziantep ", "anything goes"}},
	}}
	got, errs := segment.Validate(r, c)
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %+v", errs)
	}
	want := []string{"Gaziantep", "anything goes"}
	if diff := cmp.Diff(want, got.Conditions[0].Values); diff != "" {
		t.Errorf("values mismatch (-want +got):\n%s", diff)
	}
}

func TestValidateDoesNotShareMemoryWithInput(t *testing.T) {
	in := mustDecode(t, exampleRuleJSON)
	snapshot := mustMarshal(t, in)

	out, errs := segment.Validate(in, testCatalog())
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %+v", errs)
	}
	if got := mustMarshal(t, in); got != snapshot {
		t.Fatalf("Validate changed its input:\nbefore %s\nafter  %s", snapshot, got)
	}

	// Writing through the result must not reach the caller's rule either.
	out.Conditions[0].Values[0] = "changed"
	*out.Conditions[1].Days = 1
	if got := mustMarshal(t, in); got != snapshot {
		t.Errorf("the result aliases the input:\nbefore %s\nafter  %s", snapshot, got)
	}
}

func TestValidateReturnsZeroRuleOnError(t *testing.T) {
	r := segment.Rule{Conditions: []segment.Condition{{Type: "segment"}}}
	got, errs := segment.Validate(r, testCatalog())
	if len(errs) == 0 {
		t.Fatal("expected errors")
	}
	if diff := cmp.Diff(segment.Rule{}, got); diff != "" {
		t.Errorf("an invalid rule must not be returned (-want +got):\n%s", diff)
	}
}

func TestDefaultCatalogCopiesCities(t *testing.T) {
	cities := []string{"İstanbul", "Ankara"}
	c := segment.DefaultCatalog(cities)
	cities[0] = "changed"
	if got := c.Attributes[0].Values[0]; got != "İstanbul" {
		t.Errorf("catalog shares the caller's slice: city[0] = %q", got)
	}
}

// The message must let Claude (and a person) see which conditions clash.
func TestValidateAttributeContradictionNamesFieldAndConditions(t *testing.T) {
	r := segment.Rule{Conditions: []segment.Condition{
		{Type: "attribute", Field: "city", Op: "in", Values: []string{"Ankara"}},
		{Type: "number", Field: "age", Op: "gte", Value: ptr(20)},
		{Type: "attribute", Field: "city", Op: "not_in", Values: []string{"Ankara"}},
	}}
	_, errs := segment.Validate(r, testCatalog())
	if len(errs) != 1 || errs[0].Code != "contradiction" || errs[0].Path != "conditions[2]" {
		t.Fatalf("errors = %+v, want one contradiction at conditions[2]", errs)
	}
	for _, want := range []string{"city", "conditions[0]", "conditions[2]"} {
		if !strings.Contains(errs[0].Message, want) {
			t.Errorf("message %q does not mention %q", errs[0].Message, want)
		}
	}
	if strings.Contains(errs[0].Message, "conditions[1]") {
		t.Errorf("message %q names a condition on another field", errs[0].Message)
	}
}
