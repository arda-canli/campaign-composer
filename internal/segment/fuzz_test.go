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
