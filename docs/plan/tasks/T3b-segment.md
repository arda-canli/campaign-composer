## Task T3b: Segment rule DSL (types, catalog, validation, tool schema)

**Goal:** One package that defines the audience rule Claude proposes. It validates and normalises a rule against an allow-list catalog, generates the strict JSON schema for Claude's tool from the same catalog, and describes a rule in plain language.

**Requirements:**
- A1: LLM output never runs as SQL; the rule is validated in the backend.
- AI1: structured output, validated in Go.

**Context:**
- `docs/plan/backend-plan.md` §3.10 and §3.11.
- `rules.md` §7.
- **The Claude API's strict tool schemas** support `object`, `array`, `string`, `integer`, `number`, `boolean`, `enum`, `const`, `anyOf`, `$ref`/`$defs` and `additionalProperties: false` (required on every object). They do **not** support recursive schemas, `minimum`/`maximum`, `minLength`/`maxLength` or complex array constraints. So every bound lives in Go.
- With `eager_input_streaming`, the API does not guarantee schema validity either, so Go validates everything.

**Scope:** `internal/segment` only, tests first. This is a pure package: standard library only, no database. (crm compiles rules to SQL in T5a.)

**Out of scope:**
- SQL, HTTP, files outside `internal/segment`, and `go.mod` changes.
- Don't touch `docs/`, `rules.md`, `ledger.md`, `DECISIONS.md` or `CLAUDE.md`. No git commands that change state.

**Contracts:**

```go
// A rule is a flat AND-list of conditions. OR is only possible as an "in" list on one field.
type Rule struct{ Conditions []Condition `json:"conditions"` }

// Condition is a tagged union; Type selects which fields are meaningful.
type Condition struct {
    Type   string   `json:"type"`                // "attribute" | "number" | "event" | "spend"
    Field  string   `json:"field,omitempty"`     // attribute, number
    Op     string   `json:"op"`
    Values []string `json:"values,omitempty"`    // attribute: in | not_in
    Value  *int     `json:"value,omitempty"`     // number: gte | lte
    Event  string   `json:"event,omitempty"`     // event
    Days   *int     `json:"days,omitempty"`      // event, spend
    MinCount *int   `json:"min_count,omitempty"` // event with occurred_within_days (default 1)
    Amount *float64 `json:"amount,omitempty"`    // spend: gte | lte, in TRY
}

type Catalog struct {
    Attributes []AttributeSpec // string attributes, ops in/not_in
    Numbers    []NumberSpec    // integer attributes, ops gte/lte
    Events     []EventSpec
    Spend      SpendSpec       // total purchase amount within N days
    MaxConditions int          // 10
    MaxDays       int          // 365
}
type AttributeSpec struct{ Name, Description string; Values []string /* canonical known values; empty = free text */; MaxValues, MaxLen int }
type NumberSpec    struct{ Name, Description, Unit string; Min, Max int }
type EventSpec     struct{ Name, Description string }
type SpendSpec     struct{ Description string; MaxAmount float64 }

// DefaultCatalog matches the CRM seed (T5a): attributes city (known values passed in) and language (tr, en);
// number age (13..120, unit "years"); events cart_add, purchase, product_view; spend up to 10,000,000 TRY.
func DefaultCatalog(cities []string) Catalog

type FieldError struct{ Path, Code, Message string } // Path like "conditions[1].days"; json snake_case
// Validate checks the rule and returns a normalised copy:
//   - trims values; maps known values case-insensitively with Turkish case rules ("istanbul", "ISTANBUL", "Istanbul" → "İstanbul")
//   - fills MinCount=1 when omitted on occurred_within_days
//   - sorts nothing (order is the author's), but removes exact duplicate conditions
// Errors are collected (never stop at the first) and ordered by path.
func Validate(r Rule, c Catalog) (Rule, []FieldError)

// ToolSchema returns the JSON schema for the "rule" property of Claude's propose_campaign
// and count_audience tools: {"type":"object","properties":{"conditions":{"type":"array","items":{"anyOf":[…4 variants…]}}},
// "required":["conditions"],"additionalProperties":false}. Each variant: "type" is a const, field/event/op are enums
// built from the catalog, every property is required, additionalProperties false. Descriptions state the bounds
// (e.g. "1 to 365") because the schema can't. No min/max/minLength/maxLength keywords anywhere.
func ToolSchema(c Catalog) map[string]any

// Describe renders a validated rule for people, in English, joined by " and ":
// "city is İstanbul", "city is one of İstanbul, Ankara", "age at least 25",
// "added to cart in the last 30 days", "no purchase in the last 30 days",
// "purchased at least 3 times in the last 90 days", "spent at least 5,000 TRY in the last 90 days".
func Describe(r Rule, c Catalog) string
```

**Validation codes:**

| Code | When |
|---|---|
| `required` | A required field is missing |
| `unknown_type` | |
| `unknown_field` | |
| `unknown_event` | |
| `unknown_op` | The op isn't valid for this type |
| `unexpected_field` | A field present that doesn't belong to the type, e.g. `days` on an attribute |
| `out_of_range` | A number outside its bounds |
| `too_many` | Over `MaxConditions` conditions, or over `MaxValues` values |
| `too_long` | A value over `MaxLen` |
| `unknown_value` | A value not in the known values when the catalog has a list. The message suggests the closest known value. |
| `empty` | No conditions, or an empty values list |
| `contradiction` | The same event with both `occurred_within_days` and `not_occurred_within_days` where the "occurred" window is within the "not occurred" window, so no one can match. Also `in` and `not_in` on the same field with the same value. |

**Acceptance.** Each row is at least one test.

| # | Behaviour |
|---|---|
| 1 | The spec's example rule (city in İstanbul; cart_add within 30 days; purchase not within 30 days) is valid, and `Describe` gives "city is İstanbul and added to cart in the last 30 days and no purchase in the last 30 days". |
| 2 | "istanbul", "ISTANBUL" and " Istanbul " all normalise to "İstanbul". "Istanbull" → `unknown_value` with the suggestion "İstanbul". |
| 3 | Each error code is produced by at least one table row, with the exact path. |
| 4 | Several errors in one rule are all returned, ordered by path. |
| 5 | `days` = 0, 366, or missing on an event → errors. `min_count` defaults to 1. `min_count` 0 → `out_of_range`. |
| 6 | Exact duplicate conditions are removed; near-duplicates (different days) are kept. |
| 7 | `ToolSchema`: walk the whole tree and assert that every object has `additionalProperties:false` and a `required` list naming all of its properties, and that no forbidden keyword (`minimum`, `maximum`, `minLength`, `maxLength`, `minItems`, `maxItems`, `pattern`, `$ref` recursion) appears anywhere. Enums equal the catalog names. Golden-file test (`testdata/tool_schema.golden.json`, with an `-update` flag). |
| 8 | Round trip: JSON → `Rule` → `Validate` → JSON is stable for the example rule. Unknown JSON keys in a condition are rejected when decoding through the helper `DecodeRule([]byte) (Rule, error)` (`DisallowUnknownFields`). |
| 9 | Fuzz test (`FuzzValidate`): random JSON never panics, and a returned rule with no errors always re-validates with no errors (idempotent normalisation). |

**Constraints:**
- Standard library only.
- No package-level mutable state.
- Doc comments on every exported identifier.

**Done when:** `go test -race ./internal/segment/...` is green (and the fuzz test runs 10 s locally without failure), `golangci-lint run ./internal/segment/...` is clean, and the report is delivered.

**Report format:**
1. The files.
2. Red and green evidence.
3. The final test, fuzz and lint output.
4. Deviations.
5. Open questions.
