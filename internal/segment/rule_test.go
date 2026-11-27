package segment_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/segment"
)

func TestDecodeRuleRejectsBadInput(t *testing.T) {
	tests := []struct {
		name string
		in   string
	}{
		{"unknown key in a condition", `{"conditions":[{"type":"event","event":"purchase","op":"occurred_within_days","days":5,"extra":1}]}`},
		{"misspelt key", `{"conditions":[{"type":"event","evnt":"purchase","op":"occurred_within_days","days":5}]}`},
		{"unknown top-level key", `{"conditions":[],"or":[]}`},
		{"days as a string", `{"conditions":[{"type":"event","event":"purchase","op":"occurred_within_days","days":"30"}]}`},
		{"days as a fraction", `{"conditions":[{"type":"event","event":"purchase","op":"occurred_within_days","days":2.5}]}`},
		{"values as a string", `{"conditions":[{"type":"attribute","field":"city","op":"in","values":"Ankara"}]}`},
		{"not an object", `[]`},
		{"trailing data", exampleRuleJSON + ` {}`},
		{"empty input", ``},
		{"truncated", `{"conditions":[`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := segment.DecodeRule([]byte(tc.in)); err == nil {
				t.Errorf("DecodeRule(%q) succeeded, want an error", tc.in)
			}
		})
	}
}

func TestDecodeRuleAcceptsTrailingWhitespace(t *testing.T) {
	if _, err := segment.DecodeRule([]byte(exampleRuleJSON + "\n\n  ")); err != nil {
		t.Errorf("DecodeRule: %v", err)
	}
}

// TestRuleRoundTripIsStable: JSON -> Rule -> Validate -> JSON gives the same
// bytes however many times it is repeated.
func TestRuleRoundTripIsStable(t *testing.T) {
	const want = `{"conditions":[` +
		`{"type":"attribute","field":"city","op":"in","values":["İstanbul"]},` +
		`{"type":"event","op":"occurred_within_days","event":"cart_add","days":30,"min_count":1},` +
		`{"type":"event","op":"not_occurred_within_days","event":"purchase","days":30}]}`

	c := testCatalog()
	in := exampleRuleJSON
	for i := range 3 {
		normalised, errs := segment.Validate(mustDecode(t, in), c)
		if len(errs) != 0 {
			t.Fatalf("round %d: unexpected errors: %+v", i, errs)
		}
		got := mustMarshal(t, normalised)
		if i == 0 && !strings.Contains(got, `"city"`) {
			t.Fatalf("unexpected JSON %s", got)
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Fatalf("round %d JSON mismatch (-want +got):\n%s", i, diff)
		}
		in = got
	}
}
