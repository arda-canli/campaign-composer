package segmentsql_test

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/crm/segmentsql"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

var placeholder = regexp.MustCompile(`\$(\d+)`)

// FuzzCompile feeds arbitrary JSON through the same path as production
// (DecodeRule, then Validate) and holds Compile to the safety properties of
// the package: it never panics, it compiles whatever Validate accepts, every
// placeholder has exactly one argument, the SQL text has no literals, and the
// text depends only on the rule's shape, never on the values in it.
//
// The catalog has no city list on purpose: city is then free text, so the
// fuzzer can push arbitrary strings into the one attribute that takes them.
func FuzzCompile(f *testing.F) {
	for _, seed := range []string{
		`{"conditions":[{"type":"attribute","field":"city","op":"in","values":["İstanbul"]},{"type":"event","event":"cart_add","op":"occurred_within_days","days":30},{"type":"event","event":"purchase","op":"not_occurred_within_days","days":30}]}`,
		`{"conditions":[{"type":"attribute","field":"city","op":"in","values":["'; DROP TABLE customers; --"]}]}`,
		`{"conditions":[{"type":"attribute","field":"city","op":"not_in","values":["\" OR \"1\"=\"1","a'b","\\","\u0000","$1","%"]}]}`,
		`{"conditions":[{"type":"number","field":"age","op":"gte","value":18},{"type":"number","field":"age","op":"lte","value":65}]}`,
		`{"conditions":[{"type":"event","event":"product_view","op":"occurred_within_days","days":7,"min_count":3}]}`,
		`{"conditions":[{"type":"spend","op":"gte","amount":1500.5,"days":90},{"type":"spend","op":"lte","amount":0.1,"days":30}]}`,
		`{"conditions":[{"type":"attribute","field":"language","op":"in","values":["tr","en"]}]}`,
		`{"conditions":[{"type":"customer","op":"in","ids":["3f2504e0-4f89-41d3-9a0c-0305E82C3301","9b2d4f1e-7c3a-4d8e-8f10-aa11bb22cc33"]},{"type":"attribute","field":"city","op":"in","values":["İstanbul"]}]}`,
		`{"conditions":[{"type":"customer","op":"in","ids":["3f2504e0-4f89-41d3-9a0c-0305e82c3301"]},{"type":"customer","op":"in","ids":["3f2504e0-4f89-41d3-9a0c-0305e82c3301","0f8fad5b-d9cb-469f-a165-70867728950e"]}]}`,
		`{"conditions":[{"type":"customer","op":"in","ids":["{3f2504e0-4f89-41d3-9a0c-0305e82c3301}","'; DROP TABLE customers; --"]}]}`,
	} {
		f.Add([]byte(seed), uint8(0))
	}

	catalog := segment.DefaultCatalog(nil)
	f.Fuzz(func(t *testing.T, data []byte, offset uint8) {
		rule, err := segment.DecodeRule(data)
		if err != nil {
			return
		}
		valid, errs := segment.Validate(rule, catalog)
		if len(errs) > 0 {
			return
		}

		argOffset := int(offset % 8)
		sql, args, err := segmentsql.Compile(valid, now, argOffset)
		if err != nil {
			t.Fatalf("Validate accepted the rule but Compile refused it: %v\nrule: %s", err, data)
		}

		// No literal can be in the text: no quote, statement break or comment.
		if strings.ContainsAny(sql, `'"\;`) || strings.Contains(sql, "--") || strings.Contains(sql, "/*") {
			t.Fatalf("the SQL text holds a literal: %s", sql)
		}
		checkPlaceholders(t, sql, argOffset, len(args))

		// Replace every attribute value: the text must not change.
		other := slices.Clone(valid.Conditions)
		for i, c := range other {
			switch c.Type {
			case segment.TypeAttribute:
				other[i].Values = []string{"another value"}
			case segment.TypeCustomer:
				other[i].IDs = []string{"00000000-0000-4000-8000-000000000001"}
			}
		}
		sql2, _, err := segmentsql.Compile(segment.Rule{Conditions: other}, now, argOffset)
		if err != nil || sql2 != sql {
			t.Fatalf("the SQL text depends on a value\n first: %s\nsecond: %s (%v)", sql, sql2, err)
		}

		// Each attribute value must travel in an argument.
		var sent []string
		for _, a := range args {
			if vs, ok := a.([]string); ok {
				sent = append(sent, vs...)
			}
		}
		for _, c := range valid.Conditions {
			for _, v := range append(slices.Clone(c.Values), c.IDs...) {
				if !slices.Contains(sent, v) {
					t.Fatalf("value %q is in no argument", v)
				}
			}
		}
	})
}

// checkPlaceholders asserts the text uses exactly $(offset+1)..$(offset+n).
func checkPlaceholders(t *testing.T, sql string, offset, n int) {
	t.Helper()
	used := map[int]bool{}
	for _, m := range placeholder.FindAllStringSubmatch(sql, -1) {
		i, err := strconv.Atoi(m[1])
		if err != nil {
			t.Fatalf("bad placeholder %q", m[0])
		}
		used[i] = true
	}
	for i := offset + 1; i <= offset+n; i++ {
		if !used[i] {
			t.Fatalf("argument $%d is never referenced: %s", i, sql)
		}
		delete(used, i)
	}
	if len(used) != 0 {
		t.Fatalf("placeholders without an argument: %v in %s", used, sql)
	}
}
