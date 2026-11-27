package segment_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/segment"
)

// update rewrites the golden file: go test ./internal/segment -run Golden -update
var update = flag.Bool("update", false, "rewrite golden files")

// schemaTree returns the tool schema as plain decoded JSON, which is how the
// API sees it, so the checks cannot depend on Go-side types.
func schemaTree(t *testing.T, c segment.Catalog) map[string]any {
	t.Helper()
	var tree map[string]any
	if err := json.Unmarshal([]byte(mustMarshal(t, segment.ToolSchema(c))), &tree); err != nil {
		t.Fatalf("schema is not valid JSON: %v", err)
	}
	return tree
}

func asMap(t *testing.T, v any, what string) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("%s is %T, want an object", what, v)
	}
	return m
}

func asStrings(t *testing.T, v any, what string) []string {
	t.Helper()
	list, ok := v.([]any)
	if !ok {
		t.Fatalf("%s is %T, want an array", what, v)
	}
	out := make([]string, 0, len(list))
	for _, e := range list {
		s, ok := e.(string)
		if !ok {
			t.Fatalf("%s holds a %T, want strings", what, e)
		}
		out = append(out, s)
	}
	return out
}

// variantsOf returns the anyOf variants of the conditions array.
func variantsOf(t *testing.T, tree map[string]any) []map[string]any {
	t.Helper()
	conds := asMap(t, asMap(t, tree["properties"], "properties")["conditions"], "conditions")
	items := asMap(t, conds["items"], "items")
	anyOf, ok := items["anyOf"].([]any)
	if !ok {
		t.Fatalf("items.anyOf is %T, want an array", items["anyOf"])
	}
	out := make([]map[string]any, 0, len(anyOf))
	for i, v := range anyOf {
		out = append(out, asMap(t, v, fmt.Sprintf("variant %d", i)))
	}
	return out
}

func propOf(t *testing.T, variant map[string]any, name string) map[string]any {
	t.Helper()
	return asMap(t, asMap(t, variant["properties"], "properties")[name], name)
}

func constOf(t *testing.T, variant map[string]any) string {
	t.Helper()
	s, _ := propOf(t, variant, "type")["const"].(string)
	return s
}

// forbiddenKeywords are the ones strict tool schemas do not support, so every
// bound must live in Go. $ref/$defs are banned outright: no recursion, and
// nothing needs sharing.
var forbiddenKeywords = []string{
	"minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum", "multipleOf",
	"minLength", "maxLength", "pattern",
	"minItems", "maxItems", "uniqueItems",
	"$ref", "$defs", "definitions",
}

// checkStrict walks every schema node and checks the strict-mode rules.
func checkStrict(t *testing.T, node any, path string) {
	t.Helper()
	m := asMap(t, node, path)

	for _, kw := range forbiddenKeywords {
		if _, found := m[kw]; found {
			t.Errorf("%s: forbidden keyword %q", path, kw)
		}
	}

	if m["type"] == "object" {
		if ap, ok := m["additionalProperties"].(bool); !ok || ap {
			t.Errorf("%s: additionalProperties = %v, want false", path, m["additionalProperties"])
		}
		props := asMap(t, m["properties"], path+".properties")
		required := asStrings(t, m["required"], path+".required")
		keys := make([]string, 0, len(props))
		for k := range props {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		slices.Sort(required)
		if diff := cmp.Diff(keys, required); diff != "" {
			t.Errorf("%s: required must name every property (-properties +required):\n%s", path, diff)
		}
		for name, p := range props {
			checkStrict(t, p, path+"."+name)
		}
	} else if _, has := m["additionalProperties"]; has {
		t.Errorf("%s: additionalProperties on a non-object", path)
	}

	if items, ok := m["items"]; ok {
		checkStrict(t, items, path+".items")
	}
	if anyOf, ok := m["anyOf"]; ok {
		list, isList := anyOf.([]any)
		if !isList {
			t.Fatalf("%s.anyOf is %T", path, anyOf)
		}
		for i, v := range list {
			checkStrict(t, v, fmt.Sprintf("%s.anyOf[%d]", path, i))
		}
	}
}

func TestToolSchemaIsStrictEverywhere(t *testing.T) {
	for name, c := range map[string]segment.Catalog{
		"default":           testCatalog(),
		"free-text cities":  segment.DefaultCatalog(nil),
		"attributes only":   {Attributes: testCatalog().Attributes, MaxConditions: 3, MaxDays: 30},
		"spend only":        {Spend: segment.SpendSpec{MaxAmount: 100}, MaxConditions: 3, MaxDays: 30},
		"customers only":    {MaxCustomerIDs: 5, MaxConditions: 3, MaxDays: 30},
		"no known city set": segment.DefaultCatalog([]string{}),
	} {
		t.Run(name, func(t *testing.T) {
			tree := schemaTree(t, c)
			if tree["type"] != "object" {
				t.Errorf("root type = %v, want object", tree["type"])
			}
			checkStrict(t, tree, "$")
		})
	}
}

func TestToolSchemaRootShape(t *testing.T) {
	tree := schemaTree(t, testCatalog())
	if diff := cmp.Diff([]string{"conditions"}, asStrings(t, tree["required"], "required")); diff != "" {
		t.Errorf("required mismatch (-want +got):\n%s", diff)
	}
	props := asMap(t, tree["properties"], "properties")
	if len(props) != 1 {
		t.Errorf("root has %d properties, want only conditions", len(props))
	}
	if got := asMap(t, props["conditions"], "conditions")["type"]; got != "array" {
		t.Errorf("conditions type = %v, want array", got)
	}
}

func TestToolSchemaVariantsAndEnumsFollowCatalog(t *testing.T) {
	c := testCatalog()
	variants := variantsOf(t, schemaTree(t, c))

	var types []string
	for _, v := range variants {
		types = append(types, constOf(t, v))
	}
	if diff := cmp.Diff([]string{"attribute", "number", "event", "spend", "customer"}, types); diff != "" {
		t.Fatalf("variant types mismatch (-want +got):\n%s", diff)
	}

	enum := func(variant int, prop string) []string {
		return asStrings(t, propOf(t, variants[variant], prop)["enum"], prop)
	}
	tests := []struct {
		name string
		got  []string
		want []string
	}{
		{"attribute fields", enum(0, "field"), []string{"city", "language"}},
		{"attribute ops", enum(0, "op"), []string{"in", "not_in"}},
		{"number fields", enum(1, "field"), []string{"age"}},
		{"number ops", enum(1, "op"), []string{"gte", "lte"}},
		{"events", enum(2, "event"), []string{"cart_add", "purchase", "product_view"}},
		{"event ops", enum(2, "op"), []string{"occurred_within_days", "not_occurred_within_days"}},
		{"spend ops", enum(3, "op"), []string{"gte", "lte"}},
		{"customer ops", enum(4, "op"), []string{"in"}},
	}
	for _, tc := range tests {
		if diff := cmp.Diff(tc.want, tc.got); diff != "" {
			t.Errorf("%s enum mismatch (-want +got):\n%s", tc.name, diff)
		}
	}

	// Every variant lists exactly the properties its condition type uses.
	wantProps := [][]string{
		{"type", "field", "op", "values"},
		{"type", "field", "op", "value"},
		{"type", "event", "op", "days", "min_count"},
		{"type", "op", "amount", "days"},
		{"type", "op", "ids"},
	}
	for i, v := range variants {
		got := make([]string, 0)
		for k := range asMap(t, v["properties"], "properties") {
			got = append(got, k)
		}
		slices.Sort(got)
		want := slices.Clone(wantProps[i])
		slices.Sort(want)
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("variant %s properties mismatch (-want +got):\n%s", types[i], diff)
		}
	}
}

// TestToolSchemaPropertiesAreConditionFields keeps the schema and the Go type
// in step: a property the struct has no JSON name for would be decoded as an
// unknown key and rejected.
func TestToolSchemaPropertiesAreConditionFields(t *testing.T) {
	jsonNames := map[string]bool{}
	ct := reflect.TypeFor[segment.Condition]()
	for f := range ct.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		jsonNames[name] = true
	}
	for _, v := range variantsOf(t, schemaTree(t, testCatalog())) {
		for name := range asMap(t, v["properties"], "properties") {
			if !jsonNames[name] {
				t.Errorf("variant %s has property %q, which Condition has no JSON field for", constOf(t, v), name)
			}
		}
	}
}

func TestToolSchemaDescriptionsStateTheBounds(t *testing.T) {
	tree := schemaTree(t, testCatalog())
	variants := variantsOf(t, tree)
	desc := func(variant int, prop string) string {
		if variant >= len(variants) {
			t.Errorf("the tool schema has no variant %d", variant)
			return ""
		}
		s, _ := propOf(t, variants[variant], prop)["description"].(string)
		return s
	}

	conds := asMap(t, asMap(t, tree["properties"], "properties")["conditions"], "conditions")
	tests := []struct {
		where string
		text  string
		want  string
	}{
		{"conditions", fmt.Sprint(conds["description"]), "1 to 10"},
		{"attribute field", desc(0, "field"), "İstanbul"}, // known values are listed
		{"attribute field", desc(0, "field"), "tr, en"},
		{"attribute field", desc(0, "field"), "up to 10 values"},
		{"attribute field", desc(0, "field"), "at most 40 characters"},
		{"number field", desc(1, "field"), "13 to 120 years"},
		{"event days", desc(2, "days"), "1 to 365"},
		{"event min_count", desc(2, "min_count"), "1 to 1000"},
		{"spend amount", desc(3, "amount"), "0 to 10,000,000"},
		{"spend days", desc(3, "days"), "1 to 365"},
		{"customer ids", desc(4, "ids"), "1 to 10"},
		{"customer ids", desc(4, "ids"), "find_customer"},
	}
	for _, tc := range tests {
		if !strings.Contains(tc.text, tc.want) {
			t.Errorf("%s description %q does not mention %q", tc.where, tc.text, tc.want)
		}
	}
}

func TestToolSchemaSkipsVariantsThatHaveNothingToChoose(t *testing.T) {
	c := testCatalog()
	c.Numbers = nil
	c.Events = nil
	c.MaxCustomerIDs = 0

	var types []string
	for _, v := range variantsOf(t, schemaTree(t, c)) {
		types = append(types, constOf(t, v))
	}
	// An empty enum is invalid JSON Schema, so those variants must not appear.
	if diff := cmp.Diff([]string{"attribute", "spend"}, types); diff != "" {
		t.Errorf("variant types mismatch (-want +got):\n%s", diff)
	}
}

func TestToolSchemaReturnsAFreshValueEachCall(t *testing.T) {
	c := testCatalog()
	first := segment.ToolSchema(c)
	want := mustMarshal(t, first)

	delete(first, "properties")
	first["required"] = nil

	if got := mustMarshal(t, segment.ToolSchema(c)); got != want {
		t.Errorf("a second call is affected by changes to the first result")
	}
}

func TestToolSchemaGolden(t *testing.T) {
	got, err := json.MarshalIndent(segment.ToolSchema(testCatalog()), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')

	path := filepath.Join("testdata", "tool_schema.golden.json")
	if *update {
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run with -update to create it): %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("tool schema differs from %s (run with -update to accept):\n%s", path, cmp.Diff(string(want), string(got)))
	}
}

// Row 4: the customer variant is typed, strict and carries the uuid format,
// which strict schemas support, instead of a length or pattern keyword, which
// they do not.
func TestToolSchemaCustomerVariant(t *testing.T) {
	c := testCatalog()
	var variant map[string]any
	for _, v := range variantsOf(t, schemaTree(t, c)) {
		if constOf(t, v) == "customer" {
			variant = v
		}
	}
	if variant == nil {
		t.Fatal("no customer variant in the tool schema")
	}

	if ap, ok := variant["additionalProperties"].(bool); !ok || ap {
		t.Errorf("additionalProperties = %v, want false", variant["additionalProperties"])
	}
	required := asStrings(t, variant["required"], "required")
	if diff := cmp.Diff([]string{"type", "op", "ids"}, required); diff != "" {
		t.Errorf("required mismatch (-want +got):\n%s", diff)
	}

	ids := propOf(t, variant, "ids")
	if ids["type"] != "array" {
		t.Errorf("ids type = %v, want array", ids["type"])
	}
	items := asMap(t, ids["items"], "ids.items")
	if diff := cmp.Diff(map[string]any{"type": "string", "format": "uuid"}, items); diff != "" {
		t.Errorf("ids.items mismatch (-want +got):\n%s", diff)
	}

	for name, text := range map[string]string{
		"variant": fmt.Sprint(variant["description"]),
		"ids":     fmt.Sprint(ids["description"]),
	} {
		if !strings.Contains(text, "find_customer") {
			t.Errorf("%s description %q does not tell Claude where the IDs come from", name, text)
		}
	}
	if got := fmt.Sprint(ids["description"]); !strings.Contains(got, "1 to 10") {
		t.Errorf("ids description %q does not state the bound", got)
	}

	// The bound follows the catalog.
	c.MaxCustomerIDs = 3
	for _, v := range variantsOf(t, schemaTree(t, c)) {
		if constOf(t, v) != "customer" {
			continue
		}
		if got := fmt.Sprint(propOf(t, v, "ids")["description"]); !strings.Contains(got, "1 to 3") {
			t.Errorf("ids description %q does not follow MaxCustomerIDs = 3", got)
		}
	}
}

// A catalog that allows no customer IDs would make the variant a promise the
// validator always breaks, so Claude is not offered it.
func TestToolSchemaOmitsCustomerVariantWithoutALimit(t *testing.T) {
	c := testCatalog()
	c.MaxCustomerIDs = 0

	var types []string
	for _, v := range variantsOf(t, schemaTree(t, c)) {
		types = append(types, constOf(t, v))
	}
	if diff := cmp.Diff([]string{"attribute", "number", "event", "spend"}, types); diff != "" {
		t.Errorf("variant types mismatch (-want +got):\n%s", diff)
	}
}
