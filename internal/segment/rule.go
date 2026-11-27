// Package segment defines the audience rule that Claude proposes for a
// campaign: a flat AND-list of typed conditions.
//
// The package is pure (standard library only, no database). It validates and
// normalises a rule against an allow-list [Catalog], generates the strict JSON
// schema for Claude's tools from that same catalog, and describes a rule in
// plain language. Compiling a rule to SQL is the CRM's job; a rule that
// [Validate] accepted is the only thing the CRM ever compiles, so model output
// never reaches a query directly.
package segment

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// Condition types, the values of [Condition.Type].
const (
	// TypeAttribute matches a string attribute against a list of values.
	TypeAttribute = "attribute"
	// TypeNumber compares an integer attribute with a bound.
	TypeNumber = "number"
	// TypeEvent matches on events that did, or did not, happen in a window.
	TypeEvent = "event"
	// TypeSpend compares the total purchase amount in a window with a bound.
	TypeSpend = "spend"
	// TypeCustomer targets specific customers by ID.
	TypeCustomer = "customer"
)

// Condition operators, the values of [Condition.Op].
const (
	// OpIn is the attribute and customer operator "value is one of the list".
	OpIn = "in"
	// OpNotIn is the attribute operator "value is none of the list".
	OpNotIn = "not_in"
	// OpGTE is the number and spend operator "at least".
	OpGTE = "gte"
	// OpLTE is the number and spend operator "at most".
	OpLTE = "lte"
	// OpOccurredWithinDays is the event operator "happened min_count or more
	// times in the last N days".
	OpOccurredWithinDays = "occurred_within_days"
	// OpNotOccurredWithinDays is the event operator "did not happen in the
	// last N days".
	OpNotOccurredWithinDays = "not_occurred_within_days"
)

// Rule is a flat AND-list of conditions. OR is only possible as an "in" list
// on one attribute: a flat list keeps Claude's tool schema non-recursive,
// which strict schemas require.
type Rule struct {
	Conditions []Condition `json:"conditions"`
}

// Condition is a tagged union: Type selects which of the other fields are
// meaningful, and [Validate] rejects fields that do not belong to the type.
type Condition struct {
	Type     string   `json:"type"`                // attribute | number | event | spend | customer
	Field    string   `json:"field,omitempty"`     // attribute, number
	Op       string   `json:"op"`                  // depends on Type
	Values   []string `json:"values,omitempty"`    // attribute: in | not_in
	IDs      []string `json:"ids,omitempty"`       // customer: in
	Value    *int     `json:"value,omitempty"`     // number: gte | lte
	Event    string   `json:"event,omitempty"`     // event
	Days     *int     `json:"days,omitempty"`      // event, spend
	MinCount *int     `json:"min_count,omitempty"` // event with occurred_within_days (default 1)
	Amount   *float64 `json:"amount,omitempty"`    // spend: gte | lte, in TRY
}

// DecodeRule parses a rule from JSON. Unknown keys and trailing data are
// errors, so a misspelt key cannot silently turn into a missing field.
// Decoding only checks the shape; [Validate] checks the content.
func DecodeRule(data []byte) (Rule, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()

	var r Rule
	if err := dec.Decode(&r); err != nil {
		return Rule{}, fmt.Errorf("decode segment rule: %w", err)
	}
	// A second Decode must hit EOF, otherwise there is trailing data.
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return Rule{}, errors.New("decode segment rule: unexpected data after the rule")
	}
	return r, nil
}
