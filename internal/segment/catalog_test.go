package segment_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/segment"
)

// The CRM serves its catalog as JSON and the app decodes it to validate rules
// locally, so the wire form is a contract: snake_case keys, and nothing lost
// on the way.
func TestCatalog_JSONRoundTrip(t *testing.T) {
	want := testCatalog()

	data, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var got segment.Catalog
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("catalog changed on the wire (-want +got):\n%s", diff)
	}
}

func TestCatalog_JSONKeysAreSnakeCase(t *testing.T) {
	data, err := json.Marshal(testCatalog())
	if err != nil {
		t.Fatal(err)
	}

	for _, key := range []string{
		`"attributes"`, `"numbers"`, `"events"`, `"spend"`, `"max_conditions"`, `"max_days"`, `"max_customer_ids"`,
		`"name"`, `"description"`, `"values"`, `"max_values"`, `"max_len"`, `"unit"`, `"min"`, `"max"`, `"max_amount"`,
	} {
		if !strings.Contains(string(data), key) {
			t.Errorf("catalog JSON has no %s key:\n%s", key, data)
		}
	}
	if strings.Contains(string(data), `"Attributes"`) || strings.Contains(string(data), `"MaxLen"`) {
		t.Errorf("catalog JSON still has Go field names:\n%s", data)
	}
}

// The CRM serves the limit to the app, which validates rules locally, so the
// value must survive the wire and not just the key.
func TestCatalog_JSONCarriesMaxCustomerIDs(t *testing.T) {
	data, err := json.Marshal(segment.DefaultCatalog(nil))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"max_customer_ids":10`) {
		t.Errorf("catalog JSON does not carry max_customer_ids 10:\n%s", data)
	}
}
