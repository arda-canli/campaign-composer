package segment_test

import (
	"encoding/json"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/segment"
)

// testCities is a small stand-in for the CRM's city list. It deliberately
// includes names whose spelling involves the Turkish dotted and dotless i.
var testCities = []string{"İstanbul", "Ankara", "İzmir", "Şanlıurfa", "Bartın"}

// exampleRuleJSON is the example brief: users in Istanbul who added to the cart
// in the last 30 days but did not purchase in that time.
const exampleRuleJSON = `{"conditions": [
  {"type": "attribute", "field": "city", "op": "in", "values": ["İstanbul"]},
  {"type": "event", "event": "cart_add", "op": "occurred_within_days", "days": 30},
  {"type": "event", "event": "purchase", "op": "not_occurred_within_days", "days": 30}
]}`

func ptr[T any](v T) *T { return &v }

func testCatalog() segment.Catalog { return segment.DefaultCatalog(testCities) }

func mustDecode(t *testing.T, s string) segment.Rule {
	t.Helper()
	r, err := segment.DecodeRule([]byte(s))
	if err != nil {
		t.Fatalf("DecodeRule(%s): %v", s, err)
	}
	return r
}

func mustMarshal(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return string(b)
}

// errKeys flattens errors to "path code" strings so tables stay readable and
// do not depend on message wording.
func errKeys(errs []segment.FieldError) []string {
	out := make([]string, 0, len(errs))
	for _, e := range errs {
		out = append(out, e.Path+" "+e.Code)
	}
	return out
}
