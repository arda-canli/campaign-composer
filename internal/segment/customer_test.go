package segment_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/segment"
)

// Three fixed customer IDs in canonical form, so a test can name them.
const (
	idA = "3f2504e0-4f89-41d3-9a0c-0305e82c3301"
	idB = "9b2d4f1e-7c3a-4d8e-8f10-aa11bb22cc33"
	idC = "0f8fad5b-d9cb-469f-a165-70867728950e"
)

func customers(ids ...string) segment.Condition {
	return segment.Condition{Type: segment.TypeCustomer, Op: segment.OpIn, IDs: ids}
}

// idsOf returns n distinct canonical IDs.
func idsOf(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1)
	}
	return out
}

// Row 1: a valid customer condition is normalised, never rejected.
func TestValidateCustomerIDsAreNormalised(t *testing.T) {
	ten := idsOf(10)
	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{"one id", []string{idA}, []string{idA}},
		{"several ids keep the author's order", []string{idB, idA, idC}, []string{idB, idA, idC}},
		{"upper case becomes lower case", []string{strings.ToUpper(idA)}, []string{idA}},
		{"mixed case becomes lower case", []string{"3F2504e0-4F89-41d3-9A0C-0305E82C3301"}, []string{idA}},
		{"surrounding whitespace is trimmed", []string{" " + idA + "\n"}, []string{idA}},
		{"a repeated id keeps the first", []string{idA, idB, idA}, []string{idA, idB}},
		{"a repeat in another case is still a repeat", []string{idA, strings.ToUpper(idA), idB}, []string{idA, idB}},
		{"ten ids is the limit", ten, ten},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, errs := segment.Validate(segment.Rule{Conditions: []segment.Condition{customers(tc.in...)}}, testCatalog())
			if len(errs) != 0 {
				t.Fatalf("unexpected errors: %+v", errs)
			}
			want := segment.Rule{Conditions: []segment.Condition{customers(tc.want...)}}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("normalised rule mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// A customer condition travels with the others: it is neither dropped nor
// mistaken for one of them.
func TestValidateCustomerConditionNextToOthers(t *testing.T) {
	r := segment.Rule{Conditions: []segment.Condition{
		{Type: "attribute", Field: "city", Op: "in", Values: []string{"istanbul"}},
		customers(strings.ToUpper(idA)),
		{Type: "event", Event: "purchase", Op: "not_occurred_within_days", Days: ptr(30)},
	}}
	got, errs := segment.Validate(r, testCatalog())
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %+v", errs)
	}
	want := []segment.Condition{
		{Type: "attribute", Field: "city", Op: "in", Values: []string{"İstanbul"}},
		customers(idA),
		{Type: "event", Event: "purchase", Op: "not_occurred_within_days", Days: ptr(30)},
	}
	if diff := cmp.Diff(want, got.Conditions); diff != "" {
		t.Errorf("conditions mismatch (-want +got):\n%s", diff)
	}
}

// Two customer conditions that differ only in their IDs are different
// conditions: the duplicate check must look at the IDs.
func TestValidateCustomerDuplicates(t *testing.T) {
	tests := []struct {
		name  string
		conds []segment.Condition
		want  []segment.Condition
	}{
		{"an exact repeat collapses to the first",
			[]segment.Condition{customers(idA, idB), customers(strings.ToUpper(idA), idB)},
			[]segment.Condition{customers(idA, idB)}},
		{"conditions that differ in their IDs are both kept",
			[]segment.Condition{customers(idA, idB), customers(idB, idC)},
			[]segment.Condition{customers(idA, idB), customers(idB, idC)}},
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

// Row 2 and row 3: every way a customer condition can be wrong, with the
// exact path and code. Contradictions are here too, as they are reported by
// the same pass.
func TestValidateCustomerErrorTable(t *testing.T) {
	cityIn := segment.Condition{Type: "attribute", Field: "city", Op: "in", Values: []string{"Ankara"}}
	ageGTE := segment.Condition{Type: "number", Field: "age", Op: "gte", Value: ptr(20)}

	tests := []struct {
		name  string
		conds []segment.Condition
		want  []string
	}{
		// ids: required / empty / too_many
		{"ids missing", []segment.Condition{{Type: "customer", Op: "in"}},
			[]string{"conditions[0].ids required"}},
		{"zero ids", []segment.Condition{{Type: "customer", Op: "in", IDs: []string{}}},
			[]string{"conditions[0].ids empty"}},
		{"eleven ids", []segment.Condition{customers(idsOf(11)...)},
			[]string{"conditions[0].ids too_many"}},
		{"eleven ids with repeats still count as eleven", []segment.Condition{customers(append(idsOf(10), idsOf(1)...)...)},
			[]string{"conditions[0].ids too_many"}},

		// ids[j]: invalid / empty
		{"not a uuid", []segment.Condition{customers("ayse")},
			[]string{"conditions[0].ids[0] invalid"}},
		{"the second id is bad", []segment.Condition{customers(idA, "not-a-uuid")},
			[]string{"conditions[0].ids[1] invalid"}},
		{"braced uuid", []segment.Condition{customers("{" + idA + "}")},
			[]string{"conditions[0].ids[0] invalid"}},
		{"urn uuid", []segment.Condition{customers("urn:uuid:" + idA)},
			[]string{"conditions[0].ids[0] invalid"}},
		{"uuid without hyphens", []segment.Condition{customers(strings.ReplaceAll(idA, "-", ""))},
			[]string{"conditions[0].ids[0] invalid"}},
		{"hyphens in the wrong places", []segment.Condition{customers("3f2504e04-f89-41d3-9a0c-0305e82c3301")},
			[]string{"conditions[0].ids[0] invalid"}},
		{"a hex digit where a hyphen belongs", []segment.Condition{customers("3f2504e0a4f89-41d3-9a0c-0305e82c3301")},
			[]string{"conditions[0].ids[0] invalid"}},
		{"a non-hex digit", []segment.Condition{customers("3f2504e0-4f89-41d3-9a0c-0305e82c330g")},
			[]string{"conditions[0].ids[0] invalid"}},
		{"one character too long", []segment.Condition{customers(idA + "0")},
			[]string{"conditions[0].ids[0] invalid"}},
		{"a non-ASCII digit that looks like a number", []segment.Condition{customers("3f2504e0-4f89-41d3-9a0c-0305e82c330١")},
			[]string{"conditions[0].ids[0] invalid"}},
		{"blank id", []segment.Condition{customers(idA, "   ")},
			[]string{"conditions[0].ids[1] empty"}},
		{"every bad id is reported", []segment.Condition{customers("x", idA, "y")},
			[]string{"conditions[0].ids[0] invalid", "conditions[0].ids[2] invalid"}},
		{"the path carries the condition index", []segment.Condition{cityIn, ageGTE, customers(idA, "nope")},
			[]string{"conditions[2].ids[1] invalid"}},

		// op
		{"op not_in", []segment.Condition{{Type: "customer", Op: "not_in", IDs: []string{idA}}},
			[]string{"conditions[0].op unknown_op"}},
		{"op gte", []segment.Condition{{Type: "customer", Op: "gte", IDs: []string{idA}}},
			[]string{"conditions[0].op unknown_op"}},
		{"op missing", []segment.Condition{{Type: "customer", IDs: []string{idA}}},
			[]string{"conditions[0].op required"}},

		// unexpected_field, both directions
		{"ids on an attribute condition",
			[]segment.Condition{{Type: "attribute", Field: "city", Op: "in", Values: []string{"Ankara"}, IDs: []string{idA}}},
			[]string{"conditions[0].ids unexpected_field"}},
		{"ids on a number condition",
			[]segment.Condition{{Type: "number", Field: "age", Op: "gte", Value: ptr(20), IDs: []string{idA}}},
			[]string{"conditions[0].ids unexpected_field"}},
		{"ids on an event condition",
			[]segment.Condition{{Type: "event", Event: "purchase", Op: "occurred_within_days", Days: ptr(5), IDs: []string{idA}}},
			[]string{"conditions[0].ids unexpected_field"}},
		{"ids on a spend condition",
			[]segment.Condition{{Type: "spend", Op: "gte", Amount: ptr(5.0), Days: ptr(5), IDs: []string{idA}}},
			[]string{"conditions[0].ids unexpected_field"}},
		{"values on a customer condition",
			[]segment.Condition{{Type: "customer", Op: "in", IDs: []string{idA}, Values: []string{"Ankara"}}},
			[]string{"conditions[0].values unexpected_field"}},
		{"field on a customer condition",
			[]segment.Condition{{Type: "customer", Op: "in", IDs: []string{idA}, Field: "city"}},
			[]string{"conditions[0].field unexpected_field"}},
		{"days on a customer condition",
			[]segment.Condition{{Type: "customer", Op: "in", IDs: []string{idA}, Days: ptr(3)}},
			[]string{"conditions[0].days unexpected_field"}},
		{"every stray field is reported",
			[]segment.Condition{{Type: "customer", Op: "in", IDs: []string{idA}, Value: ptr(1), Event: "purchase", MinCount: ptr(2), Amount: ptr(1.0)}},
			[]string{ // ordered by path
				"conditions[0].amount unexpected_field",
				"conditions[0].event unexpected_field",
				"conditions[0].min_count unexpected_field",
				"conditions[0].value unexpected_field",
			}},

		// contradiction: customer conditions intersect, like attribute "in" lists
		{"disjoint ids", []segment.Condition{customers(idA), customers(idB)},
			[]string{"conditions[1] contradiction"}},
		{"disjoint lists of several ids", []segment.Condition{customers(idA, idB), customers(idC)},
			[]string{"conditions[1] contradiction"}},
		{"disjoint ids, the upper-case spelling is the same id", []segment.Condition{customers(idA), customers(strings.ToUpper(idB))},
			[]string{"conditions[1] contradiction"}},
		{"reported once, on the condition that empties the set",
			[]segment.Condition{customers(idA), customers(idB), customers(idC)},
			[]string{"conditions[1] contradiction"}},
		{"the intersection empties only at the third condition",
			[]segment.Condition{customers(idA, idB), customers(idB, idC), customers(idA, idC)},
			[]string{"conditions[2] contradiction"}},
		{"other conditions in between do not hide it",
			[]segment.Condition{customers(idA), cityIn, ageGTE, customers(idB)},
			[]string{"conditions[3] contradiction"}},

		// Not contradictions: they must pass.
		{"ids that overlap", []segment.Condition{customers(idA, idB), customers(idB, idC)}, nil},
		{"a subset", []segment.Condition{customers(idA, idB, idC), customers(idB)}, nil},
		{"a customer condition and an attribute condition", []segment.Condition{customers(idA), cityIn}, nil},
		{"ten ids", []segment.Condition{customers(idsOf(10)...)}, nil},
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

// Overlapping customer conditions are both kept: they are ANDed, so the
// intersection is what the compiled rule matches (checked against Postgres in
// the segmentsql tests).
func TestValidateOverlappingCustomerConditionsAreKept(t *testing.T) {
	r := segment.Rule{Conditions: []segment.Condition{customers(idA, idB), customers(idB, idC)}}
	got, errs := segment.Validate(r, testCatalog())
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %+v", errs)
	}
	if diff := cmp.Diff(r, got); diff != "" {
		t.Errorf("the rule must come back as written (-want +got):\n%s", diff)
	}
}

func TestValidateCustomerIDLimitComesFromTheCatalog(t *testing.T) {
	tests := []struct {
		name string
		max  int
		ids  []string
		want []string
	}{
		{"within a small limit", 2, []string{idA, idB}, nil},
		{"over a small limit", 2, []string{idA, idB, idC}, []string{"conditions[0].ids too_many"}},
		// Limits are used as given: zero means the catalog offers no customer
		// condition, which shows up at once instead of being silently lifted.
		{"zero rejects every customer condition", 0, []string{idA}, []string{"conditions[0].ids too_many"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := testCatalog()
			c.MaxCustomerIDs = tc.max
			_, errs := segment.Validate(segment.Rule{Conditions: []segment.Condition{customers(tc.ids...)}}, c)
			got := errKeys(errs)
			if len(got) == 0 {
				got = nil
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("errors mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// The messages are what Claude repairs the rule from, so they must say what
// is wrong and what to do about it.
func TestValidateCustomerMessagesGuideTheRepair(t *testing.T) {
	_, errs := segment.Validate(segment.Rule{Conditions: []segment.Condition{
		customers("ayse"),
		customers(idsOf(11)...),
	}}, testCatalog())
	if len(errs) != 2 {
		t.Fatalf("errors = %+v, want 2", errs)
	}
	for i, want := range [][]string{
		{"UUID", "find_customer"},
		{"at most 10", "got 11"},
	} {
		for _, w := range want {
			if !strings.Contains(errs[i].Message, w) {
				t.Errorf("message %q does not mention %q", errs[i].Message, w)
			}
		}
	}
}

func TestValidateCustomerContradictionNamesTheConditions(t *testing.T) {
	r := segment.Rule{Conditions: []segment.Condition{
		customers(idA),
		{Type: "number", Field: "age", Op: "gte", Value: ptr(20)},
		customers(idB),
	}}
	_, errs := segment.Validate(r, testCatalog())
	if len(errs) != 1 || errs[0].Code != "contradiction" || errs[0].Path != "conditions[2]" {
		t.Fatalf("errors = %+v, want one contradiction at conditions[2]", errs)
	}
	for _, want := range []string{"conditions[0]", "conditions[2]"} {
		if !strings.Contains(errs[0].Message, want) {
			t.Errorf("message %q does not mention %q", errs[0].Message, want)
		}
	}
	if strings.Contains(errs[0].Message, "conditions[1]") {
		t.Errorf("message %q names a condition on another type", errs[0].Message)
	}
	// IDs mean nothing to a marketer and the message may be shown to one.
	for _, id := range []string{idA, idB} {
		if strings.Contains(errs[0].Message, id) {
			t.Errorf("message %q prints an ID", errs[0].Message)
		}
	}
}

func TestValidateCustomerIDsDoNotShareMemoryWithInput(t *testing.T) {
	in := segment.Rule{Conditions: []segment.Condition{customers(idA, idB)}}
	out, errs := segment.Validate(in, testCatalog())
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %+v", errs)
	}
	out.Conditions[0].IDs[0] = "changed"
	if in.Conditions[0].IDs[0] != idA {
		t.Error("the result aliases the caller's ID list")
	}
}

func TestDecodeRuleKnowsIDs(t *testing.T) {
	r, err := segment.DecodeRule([]byte(`{"conditions":[{"type":"customer","op":"in","ids":["` + idA + `"]}]}`))
	if err != nil {
		t.Fatalf("DecodeRule: %v", err)
	}
	if diff := cmp.Diff(segment.Rule{Conditions: []segment.Condition{customers(idA)}}, r); diff != "" {
		t.Errorf("decoded rule mismatch (-want +got):\n%s", diff)
	}
	if got, want := mustMarshal(t, r), `{"conditions":[{"type":"customer","op":"in","ids":["`+idA+`"]}]}`; got != want {
		t.Errorf("JSON = %s, want %s", got, want)
	}
}

func TestDefaultCatalogLimitsCustomerIDs(t *testing.T) {
	if got := segment.DefaultCatalog(nil).MaxCustomerIDs; got != 10 {
		t.Errorf("MaxCustomerIDs = %d, want 10", got)
	}
}

func TestParseCustomerID(t *testing.T) {
	tests := []struct {
		in     string
		want   string
		wantOK bool
	}{
		{idA, idA, true},
		{strings.ToUpper(idA), idA, true},
		{"00000000-0000-0000-0000-000000000000", "00000000-0000-0000-0000-000000000000", true},
		{" " + idA, "", false}, // trimming is Validate's job
		{"{" + idA + "}", "", false},
		{"urn:uuid:" + idA, "", false},
		{strings.ReplaceAll(idA, "-", ""), "", false},
		{"3f2504e0a4f89-41d3-9a0c-0305e82c3301", "", false}, // a hex digit where a hyphen belongs
		{"", "", false},
		{"3f2504e0-4f89-41d3-9a0c-0305e82c33", "", false},
	}
	for _, tc := range tests {
		got, ok := segment.ParseCustomerID(tc.in)
		if got != tc.want || ok != tc.wantOK {
			t.Errorf("ParseCustomerID(%q) = %q, %v; want %q, %v", tc.in, got, ok, tc.want, tc.wantOK)
		}
	}
}
