package segment_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/segment"
)

// FuzzValidate feeds arbitrary JSON through DecodeRule and Validate. The
// properties are the ones the rest of the system relies on: no panic, the
// input is left alone, an invalid rule never escapes, and a valid rule is a
// fixed point of Validate (so storing and re-validating it is safe).
func FuzzValidate(f *testing.F) {
	seeds := []string{
		exampleRuleJSON,
		`{"conditions":[]}`,
		`{}`,
		`{"conditions":[{}]}`,
		`{"conditions":[null]}`,
		`{"conditions":[{"type":"attribute","field":"city","op":"in","values":["istanbul"," ANKARA ","İZMİR","izmir"]}]}`,
		`{"conditions":[{"type":"attribute","field":"city","op":"in","values":["İstanbul","ıstanbul"]}]}`,
		`{"conditions":[{"type":"attribute","field":"language","op":"not_in","values":["tr"]},{"type":"attribute","field":"language","op":"in","values":["tr"]}]}`,
		`{"conditions":[{"type":"number","field":"age","op":"gte","value":25},{"type":"number","field":"age","op":"lte","value":120}]}`,
		`{"conditions":[{"type":"spend","op":"gte","amount":5000.5,"days":90},{"type":"spend","op":"lte","amount":-0,"days":1}]}`,
		`{"conditions":[{"type":"event","event":"purchase","op":"occurred_within_days","days":7,"min_count":3},{"type":"event","event":"purchase","op":"not_occurred_within_days","days":30,"min_count":1}]}`,
		`{"conditions":[{"type":"event","event":"purchase","op":"occurred_within_days","days":30},{"type":"event","event":"purchase","op":"occurred_within_days","days":30,"min_count":1}]}`,
		`{"conditions":[{"type":"event","event":"cart_add","op":"occurred_within_days","days":0}]}`,
		`{"conditions":[{"type":"event","event":"cart_add","op":"occurred_within_days","days":366,"min_count":0}]}`,
		`{"conditions":[{"type":"event","event":"cart_add","op":"occurred_within_days","days":9223372036854775807}]}`,
		`{"conditions":[{"type":"attribute","field":"city","op":"in","values":["\u0000"," Ankara "]}]}`,
		`{"conditions":[{"type":"attribute","op":"in","extra":1}]}`,
		`{"conditions":[{"type":"customer","op":"in","ids":["3F2504E0-4F89-41D3-9A0C-0305E82C3301"," 9b2d4f1e-7c3a-4d8e-8f10-aa11bb22cc33 ","3f2504e0-4f89-41d3-9a0c-0305e82c3301"]}]}`,
		`{"conditions":[{"type":"customer","op":"in","ids":["3f2504e0-4f89-41d3-9a0c-0305e82c3301"]},{"type":"customer","op":"in","ids":["9b2d4f1e-7c3a-4d8e-8f10-aa11bb22cc33"]}]}`,
		`{"conditions":[{"type":"customer","op":"in","ids":["3f2504e0-4f89-41d3-9a0c-0305e82c3301","0f8fad5b-d9cb-469f-a165-70867728950e"]},{"type":"customer","op":"in","ids":["0f8fad5b-d9cb-469f-a165-70867728950e"]}]}`,
		`{"conditions":[{"type":"customer","op":"in","ids":["{3f2504e0-4f89-41d3-9a0c-0305e82c3301}","urn:uuid:3f2504e0-4f89-41d3-9a0c-0305e82c3301",""]}]}`,
		`{"conditions":[{"type":"customer","op":"not_in","ids":[]}]}`,
		`{"conditions":[{"type":"customer","op":"in","ids":["3f2504e0-4f89-41d3-9a0c-0305e82c3301"],"values":["x"]}]}`,
		`[]`,
		`null`,
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}

	c := testCatalog()
	f.Fuzz(func(t *testing.T, data []byte) {
		in, err := segment.DecodeRule(data)
		if err != nil {
			return // not a rule at all; DecodeRule rejecting it is the correct outcome
		}
		before := mustMarshal(t, in)

		out, errs := segment.Validate(in, c)

		if after := mustMarshal(t, in); after != before {
			t.Fatalf("Validate changed its input:\nbefore %s\nafter  %s", before, after)
		}

		if len(errs) > 0 {
			if diff := cmp.Diff(segment.Rule{}, out); diff != "" {
				t.Fatalf("errors were returned together with a rule (-want +got):\n%s", diff)
			}
			for _, e := range errs {
				if e.Path == "" || e.Code == "" || e.Message == "" {
					t.Fatalf("incomplete error %+v", e)
				}
			}
			return
		}

		if n := len(out.Conditions); n < 1 || n > c.MaxConditions {
			t.Fatalf("a valid rule has %d conditions, want 1 to %d", n, c.MaxConditions)
		}
		for i, cond := range out.Conditions {
			if cond.Days != nil && (*cond.Days < 1 || *cond.Days > c.MaxDays) {
				t.Fatalf("conditions[%d].days = %d escaped validation", i, *cond.Days)
			}
			if cond.Type == segment.TypeCustomer {
				if n := len(cond.IDs); n < 1 || n > c.MaxCustomerIDs {
					t.Fatalf("conditions[%d] has %d ids, want 1 to %d", i, n, c.MaxCustomerIDs)
				}
				for _, id := range cond.IDs {
					if canon, ok := segment.ParseCustomerID(id); !ok || canon != id {
						t.Fatalf("conditions[%d] holds the non-canonical id %q", i, id)
					}
				}
			}
		}

		again, errs := segment.Validate(out, c)
		if len(errs) != 0 {
			t.Fatalf("a validated rule failed to re-validate: %+v\nrule: %s", errs, mustMarshal(t, out))
		}
		if diff := cmp.Diff(out, again); diff != "" {
			t.Fatalf("normalisation is not idempotent (-first +second):\n%s", diff)
		}

		decoded, err := segment.DecodeRule([]byte(mustMarshal(t, out)))
		if err != nil {
			t.Fatalf("a validated rule does not survive JSON: %v", err)
		}
		if diff := cmp.Diff(out, decoded); diff != "" {
			t.Fatalf("JSON round trip changed the rule (-before +after):\n%s", diff)
		}

		if segment.Describe(out, c) == "" {
			t.Fatal("Describe returned nothing for a valid rule")
		}
	})
}
