package segmentsql_test

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/crm/segmentsql"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

var now = time.Date(2026, time.November, 20, 15, 30, 0, 0, time.FixedZone("TRT", 3*60*60))

// today is now's calendar date in UTC, the date ages are measured against.
var today = time.Date(2026, time.November, 20, 0, 0, 0, 0, time.UTC)

func ptr[T any](v T) *T { return &v }

func attr(field, op string, values ...string) segment.Condition {
	return segment.Condition{Type: segment.TypeAttribute, Field: field, Op: op, Values: values}
}

func age(op string, years int) segment.Condition {
	return segment.Condition{Type: segment.TypeNumber, Field: "age", Op: op, Value: ptr(years)}
}

func event(name, op string, days int) segment.Condition {
	return segment.Condition{Type: segment.TypeEvent, Event: name, Op: op, Days: ptr(days)}
}

func eventMin(name string, days, minCount int) segment.Condition {
	c := event(name, segment.OpOccurredWithinDays, days)
	c.MinCount = ptr(minCount)
	return c
}

func spend(op string, amount float64, days int) segment.Condition {
	return segment.Condition{Type: segment.TypeSpend, Op: op, Amount: ptr(amount), Days: ptr(days)}
}

// Two customer IDs in canonical form, for the golden and rejection tests.
const (
	idA = "3f2504e0-4f89-41d3-9a0c-0305e82c3301"
	idB = "9b2d4f1e-7c3a-4d8e-8f10-aa11bb22cc33"
)

func customers(ids ...string) segment.Condition {
	return segment.Condition{Type: segment.TypeCustomer, Op: segment.OpIn, IDs: ids}
}

func rule(cs ...segment.Condition) segment.Rule { return segment.Rule{Conditions: cs} }

// eventSQL is the subquery shared by the event golden tests: it takes the
// event type, the "now" timestamp and the window in days as placeholders.
func eventSQL(head, typ, nowArg, daysArg string) string {
	return head + " FROM customer_events e WHERE e.customer_id = c.id AND e.type = " + typ +
		" AND e.occurred_at >= " + nowArg + "::timestamptz - make_interval(days => " + daysArg + ")"
}

func TestCompile_Golden(t *testing.T) {
	tests := []struct {
		name     string
		rule     segment.Rule
		offset   int
		wantSQL  string
		wantArgs []any
	}{
		{
			name:     "city in",
			rule:     rule(attr("city", segment.OpIn, "İstanbul", "Ankara")),
			wantSQL:  "c.city = ANY($1::text[])",
			wantArgs: []any{[]string{"İstanbul", "Ankara"}},
		},
		{
			name:     "city not_in",
			rule:     rule(attr("city", segment.OpNotIn, "İzmir")),
			wantSQL:  "NOT (c.city = ANY($1::text[]))",
			wantArgs: []any{[]string{"İzmir"}},
		},
		{
			name:     "language in",
			rule:     rule(attr("language", segment.OpIn, "en")),
			wantSQL:  "c.language = ANY($1::text[])",
			wantArgs: []any{[]string{"en"}},
		},
		{
			name:     "language not_in",
			rule:     rule(attr("language", segment.OpNotIn, "en")),
			wantSQL:  "NOT (c.language = ANY($1::text[]))",
			wantArgs: []any{[]string{"en"}},
		},
		{
			name:     "age gte",
			rule:     rule(age(segment.OpGTE, 30)),
			wantSQL:  "c.birth_date <= ($1::date - make_interval(years => $2))",
			wantArgs: []any{today, 30},
		},
		{
			// "at most 30" means the 31st birthday has not happened yet.
			name:     "age lte",
			rule:     rule(age(segment.OpLTE, 30)),
			wantSQL:  "c.birth_date > ($1::date - make_interval(years => $2))",
			wantArgs: []any{today, 31},
		},
		{
			name:     "event occurred once",
			rule:     rule(event("cart_add", segment.OpOccurredWithinDays, 30)),
			wantSQL:  "EXISTS (" + eventSQL("SELECT 1", "$1", "$2", "$3") + ")",
			wantArgs: []any{"cart_add", now.UTC(), 30},
		},
		{
			name:     "event occurred with explicit min_count 1",
			rule:     rule(eventMin("cart_add", 30, 1)),
			wantSQL:  "EXISTS (" + eventSQL("SELECT 1", "$1", "$2", "$3") + ")",
			wantArgs: []any{"cart_add", now.UTC(), 30},
		},
		{
			name:     "event occurred at least three times",
			rule:     rule(eventMin("product_view", 7, 3)),
			wantSQL:  "(" + eventSQL("SELECT count(*)", "$1", "$2", "$3") + ") >= $4",
			wantArgs: []any{"product_view", now.UTC(), 7, 3},
		},
		{
			name:     "event not occurred",
			rule:     rule(event("purchase", segment.OpNotOccurredWithinDays, 30)),
			wantSQL:  "NOT EXISTS (" + eventSQL("SELECT 1", "$1", "$2", "$3") + ")",
			wantArgs: []any{"purchase", now.UTC(), 30},
		},
		{
			name:     "spend gte",
			rule:     rule(spend(segment.OpGTE, 1500.5, 90)),
			wantSQL:  "COALESCE((" + eventSQL("SELECT sum(e.amount)", "$1", "$2", "$3") + "), 0) >= $4::numeric",
			wantArgs: []any{"purchase", now.UTC(), 90, 1500.5},
		},
		{
			name:     "spend lte",
			rule:     rule(spend(segment.OpLTE, 200, 30)),
			wantSQL:  "COALESCE((" + eventSQL("SELECT sum(e.amount)", "$1", "$2", "$3") + "), 0) <= $4::numeric",
			wantArgs: []any{"purchase", now.UTC(), 30, 200.0},
		},
		{
			// The example brief: İstanbul, cart_add in 30 days, no purchase in 30 days.
			// Both event conditions share the one "now" placeholder, $3.
			name: "example rule",
			rule: rule(
				attr("city", segment.OpIn, "İstanbul"),
				event("cart_add", segment.OpOccurredWithinDays, 30),
				event("purchase", segment.OpNotOccurredWithinDays, 30),
			),
			wantSQL: "c.city = ANY($1::text[]) AND EXISTS (" + eventSQL("SELECT 1", "$2", "$3", "$4") +
				") AND NOT EXISTS (" + eventSQL("SELECT 1", "$5", "$3", "$6") + ")",
			wantArgs: []any{[]string{"İstanbul"}, "cart_add", now.UTC(), 30, "purchase", 30},
		},
		{
			// An age condition needs a date, an event condition a timestamp: they
			// cannot share a placeholder because Postgres types each one once.
			name:    "age and event use separate now placeholders",
			rule:    rule(age(segment.OpGTE, 18), event("cart_add", segment.OpOccurredWithinDays, 5)),
			wantSQL: "c.birth_date <= ($1::date - make_interval(years => $2)) AND EXISTS (" + eventSQL("SELECT 1", "$3", "$4", "$5") + ")",
			wantArgs: []any{
				today, 18, "cart_add", now.UTC(), 5,
			},
		},
		{
			// The IDs travel as one array, however many there are.
			name:     "customer in",
			rule:     rule(customers(idA, idB)),
			wantSQL:  "c.id = ANY($1::uuid[])",
			wantArgs: []any{[]string{idA, idB}},
		},
		{
			name:     "customer in, one id",
			rule:     rule(customers(idA)),
			wantSQL:  "c.id = ANY($1::uuid[])",
			wantArgs: []any{[]string{idA}},
		},
		{
			name:     "customer with a city",
			rule:     rule(customers(idA, idB), attr("city", segment.OpIn, "İstanbul")),
			wantSQL:  "c.id = ANY($1::uuid[]) AND c.city = ANY($2::text[])",
			wantArgs: []any{[]string{idA, idB}, []string{"İstanbul"}},
		},
		{
			name:     "two customer conditions are ANDed",
			rule:     rule(customers(idA, idB), customers(idB)),
			wantSQL:  "c.id = ANY($1::uuid[]) AND c.id = ANY($2::uuid[])",
			wantArgs: []any{[]string{idA, idB}, []string{idB}},
		},
		{
			name:     "customer placeholders start after the offset",
			rule:     rule(attr("city", segment.OpIn, "Ankara"), customers(idA)),
			offset:   3,
			wantSQL:  "c.city = ANY($4::text[]) AND c.id = ANY($5::uuid[])",
			wantArgs: []any{[]string{"Ankara"}, []string{idA}},
		},
		{
			// Validate writes IDs in lower case; Compile does too, so the
			// argument never depends on how the caller spelt it.
			name:     "an upper-case id is compiled in canonical form",
			rule:     rule(customers("3F2504E0-4F89-41D3-9A0C-0305E82C3301")),
			wantSQL:  "c.id = ANY($1::uuid[])",
			wantArgs: []any{[]string{idA}},
		},
		{
			name:     "placeholders start after the offset",
			rule:     rule(attr("city", segment.OpIn, "Ankara"), event("purchase", segment.OpNotOccurredWithinDays, 10)),
			offset:   4,
			wantSQL:  "c.city = ANY($5::text[]) AND NOT EXISTS (" + eventSQL("SELECT 1", "$6", "$7", "$8") + ")",
			wantArgs: []any{[]string{"Ankara"}, "purchase", now.UTC(), 10},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotSQL, gotArgs, err := segmentsql.Compile(tc.rule, now, tc.offset)
			if err != nil {
				t.Fatalf("Compile: %v", err)
			}
			if gotSQL != tc.wantSQL {
				t.Errorf("SQL mismatch\n got: %s\nwant: %s", gotSQL, tc.wantSQL)
			}
			if diff := cmp.Diff(tc.wantArgs, gotArgs); diff != "" {
				t.Errorf("args mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestCompile_NowIsTheParameterNotTheClock(t *testing.T) {
	_, args, err := segmentsql.Compile(rule(event("purchase", segment.OpNotOccurredWithinDays, 1)), now, 0)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := args[1].(time.Time)
	if !ok || !got.Equal(now) || got.Location() != time.UTC {
		t.Errorf("now arg = %v, want %v in UTC", args[1], now)
	}
}

func TestCompile_RejectsWhatItCannotCompile(t *testing.T) {
	tests := []struct {
		name string
		rule segment.Rule
	}{
		{"no conditions", rule()},
		{"unknown condition type", rule(segment.Condition{Type: "geo", Op: "in"})},
		{"empty condition type", rule(segment.Condition{})},
		{"unknown attribute field", rule(attr("email", segment.OpIn, "a"))},
		{"sql in the field name", rule(attr("city = 1 OR 1=1 --", segment.OpIn, "a"))},
		{"unknown attribute op", rule(attr("city", "like", "a"))},
		{"empty attribute values", rule(attr("city", segment.OpIn))},
		{"unknown number field", rule(segment.Condition{Type: segment.TypeNumber, Field: "height", Op: segment.OpGTE, Value: ptr(1)})},
		{"unknown number op", rule(age("eq", 30))},
		{"number without value", rule(segment.Condition{Type: segment.TypeNumber, Field: "age", Op: segment.OpGTE})},
		{"negative age", rule(age(segment.OpGTE, -1))},
		{"absurd age", rule(age(segment.OpLTE, 1_000_000))},
		{"unknown event", rule(event("refund", segment.OpOccurredWithinDays, 5))},
		{"sql in the event name", rule(event("cart_add' OR '1'='1", segment.OpOccurredWithinDays, 5))},
		{"unknown event op", rule(event("cart_add", "sometimes", 5))},
		{"attribute op on an event", rule(event("cart_add", segment.OpIn, 5))},
		{"event without days", rule(segment.Condition{Type: segment.TypeEvent, Event: "cart_add", Op: segment.OpOccurredWithinDays})},
		{"event with zero days", rule(event("cart_add", segment.OpOccurredWithinDays, 0))},
		{"event with absurd days", rule(event("cart_add", segment.OpOccurredWithinDays, math.MaxInt))},
		{"zero min_count", rule(eventMin("cart_add", 5, 0))},
		{"absurd min_count", rule(eventMin("cart_add", 5, math.MaxInt))},
		{"unknown spend op", rule(spend("eq", 5, 5))},
		{"spend without amount", rule(segment.Condition{Type: segment.TypeSpend, Op: segment.OpGTE, Days: ptr(5)})},
		{"spend without days", rule(segment.Condition{Type: segment.TypeSpend, Op: segment.OpGTE, Amount: ptr(5.0)})},
		{"negative spend", rule(spend(segment.OpGTE, -1, 5))},
		{"NaN spend", rule(spend(segment.OpGTE, math.NaN(), 5))},
		{"infinite spend", rule(spend(segment.OpLTE, math.Inf(1), 5))},
		{"second condition is bad", rule(attr("city", segment.OpIn, "Ankara"), attr("planet", segment.OpIn, "Mars"))},
		{"customer without ids", rule(segment.Condition{Type: segment.TypeCustomer, Op: segment.OpIn})},
		{"customer with an empty id list", rule(customers())},
		{"customer not_in", rule(segment.Condition{Type: segment.TypeCustomer, Op: segment.OpNotIn, IDs: []string{idA}})},
		{"customer without an op", rule(segment.Condition{Type: segment.TypeCustomer, IDs: []string{idA}})},
		{"customer id that is not a uuid", rule(customers("ayse"))},
		{"customer id with sql in it", rule(customers(idA, `'); DROP TABLE customers; --`))},
		{"braced customer id", rule(customers("{" + idA + "}"))},
		{"urn customer id", rule(customers("urn:uuid:" + idA))},
		{"customer id without hyphens", rule(customers("3f2504e04f8941d39a0c0305e82c3301"))},
		{"blank customer id", rule(customers(idA, ""))},
		{"a bad customer id after a good condition", rule(attr("city", segment.OpIn, "Ankara"), customers("nope"))},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sql, args, err := segmentsql.Compile(tc.rule, now, 0)
			if err == nil {
				t.Fatalf("Compile accepted it: %s %v", sql, args)
			}
			if sql != "" || args != nil {
				t.Errorf("a failed Compile must return nothing, got %q %v", sql, args)
			}
		})
	}

	t.Run("negative offset", func(t *testing.T) {
		if _, _, err := segmentsql.Compile(rule(attr("city", segment.OpIn, "Ankara")), now, -1); err == nil {
			t.Fatal("a negative offset was accepted")
		}
	})
}

func TestCompile_ErrorNamesTheCondition(t *testing.T) {
	_, _, err := segmentsql.Compile(rule(attr("city", segment.OpIn, "Ankara"), attr("planet", segment.OpIn, "Mars")), now, 0)
	if err == nil || !strings.Contains(err.Error(), "conditions[1]") {
		t.Fatalf("err = %v, want it to name conditions[1]", err)
	}
}

func TestCompile_ValuesNeverReachTheSQLText(t *testing.T) {
	const injection = `'; DROP TABLE customers; --`
	r := rule(attr("city", segment.OpIn, injection), attr("language", segment.OpNotIn, injection))

	gotSQL, gotArgs, err := segmentsql.Compile(r, now, 0)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	if strings.Contains(gotSQL, "DROP") || strings.ContainsAny(gotSQL, `'";`) {
		t.Errorf("a value reached the SQL text: %s", gotSQL)
	}
	want := []any{[]string{injection}, []string{injection}}
	if diff := cmp.Diff(want, gotArgs); diff != "" {
		t.Errorf("the value must travel as an argument (-want +got):\n%s", diff)
	}
}

// Row 6: the IDs are values like any other, so none of them may be in the SQL
// text, and the text is the same whichever customers are named.
func TestCompile_CustomerIDsNeverReachTheSQLText(t *testing.T) {
	gotSQL, gotArgs, err := segmentsql.Compile(rule(customers(idA, idB)), now, 0)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if want := "c.id = ANY($1::uuid[])"; gotSQL != want {
		t.Errorf("SQL = %q, want %q", gotSQL, want)
	}
	for _, id := range []string{idA, idB} {
		if strings.Contains(gotSQL, id) || strings.Contains(gotSQL, id[:8]) {
			t.Errorf("an ID reached the SQL text: %s", gotSQL)
		}
	}
	if diff := cmp.Diff([]any{[]string{idA, idB}}, gotArgs); diff != "" {
		t.Errorf("the IDs must travel as one array argument (-want +got):\n%s", diff)
	}

	otherSQL, _, err := segmentsql.Compile(rule(customers("00000000-0000-4000-8000-000000000001")), now, 0)
	if err != nil || otherSQL != gotSQL {
		t.Errorf("the SQL text depends on the IDs\n first: %s\nsecond: %s (%v)", gotSQL, otherSQL, err)
	}
}

func TestCompile_DoesNotShareMemoryWithTheRule(t *testing.T) {
	r := rule(attr("city", segment.OpIn, "Ankara"))

	_, args, err := segmentsql.Compile(r, now, 0)
	if err != nil {
		t.Fatal(err)
	}
	values, ok := args[0].([]string)
	if !ok {
		t.Fatalf("args[0] = %T, want []string", args[0])
	}
	values[0] = "changed"

	if r.Conditions[0].Values[0] != "Ankara" {
		t.Error("mutating the compiled args changed the caller's rule")
	}

	c := rule(customers(idA))
	_, args, err = segmentsql.Compile(c, now, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(args) != 1 {
		t.Fatalf("args = %v, want one", args)
	}
	ids, ok := args[0].([]string)
	if !ok {
		t.Fatalf("args[0] = %T, want []string", args[0])
	}
	ids[0] = "changed"
	if c.Conditions[0].IDs[0] != idA {
		t.Error("mutating the compiled args changed the caller's customer IDs")
	}
}

func TestConsentPredicate(t *testing.T) {
	for _, channel := range []string{"sms", "email"} {
		t.Run(channel, func(t *testing.T) {
			gotSQL, gotArgs, err := segmentsql.ConsentPredicate(channel, 2)
			if err != nil {
				t.Fatalf("ConsentPredicate: %v", err)
			}
			wantSQL := "EXISTS (SELECT 1 FROM consents k WHERE k.customer_id = c.id AND k.channel = $3 AND k.granted)"
			if gotSQL != wantSQL {
				t.Errorf("SQL mismatch\n got: %s\nwant: %s", gotSQL, wantSQL)
			}
			if diff := cmp.Diff([]any{channel}, gotArgs); diff != "" {
				t.Errorf("args mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestConsentPredicate_RejectsBadInput(t *testing.T) {
	for _, tc := range []struct {
		channel string
		offset  int
	}{
		{"push", 0}, {"", 0}, {"SMS", 0}, {"sms' OR '1'='1", 0}, {"sms", -1},
	} {
		if sql, _, err := segmentsql.ConsentPredicate(tc.channel, tc.offset); err == nil {
			t.Errorf("ConsentPredicate(%q, %d) = %q, want an error", tc.channel, tc.offset, sql)
		}
	}
}
