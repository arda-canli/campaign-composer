package segment

import (
	"fmt"
	"strings"
)

// ToolSchema returns the JSON schema for the "rule" property of Claude's
// propose_campaign and count_audience tools, generated from the catalog so
// that Claude is only ever offered what [Validate] accepts.
//
// The schema is a strict-mode one: every object lists all its properties as
// required and forbids additional ones, it is not recursive, and it uses no
// numeric or length keywords (minimum, maxLength and so on), which strict
// mode does not support. The bounds therefore appear in the descriptions, and
// only [Validate] enforces them. Each call returns a new value the caller may
// modify.
func ToolSchema(c Catalog) map[string]any {
	var variants []any
	if len(c.Attributes) > 0 {
		variants = append(variants, attributeVariant(c))
	}
	if len(c.Numbers) > 0 {
		variants = append(variants, numberVariant(c))
	}
	if len(c.Events) > 0 {
		variants = append(variants, eventVariant(c))
	}
	variants = append(variants, spendVariant(c))
	if c.MaxCustomerIDs >= 1 {
		variants = append(variants, customerVariant(c))
	}

	return object(
		"Audience rule: every condition must hold (AND). There is no OR; to match any of several values, "+
			"use one attribute condition with op in and several values.",
		prop{"conditions", map[string]any{
			"type":        "array",
			"description": fmt.Sprintf("1 to %d conditions, all of which must hold.", c.MaxConditions),
			"items":       map[string]any{"anyOf": variants},
		}},
	)
}

// prop is one property of an object schema.
type prop struct {
	name   string
	schema map[string]any
}

// object builds an object schema in which every property is required and no
// others are allowed. Deriving both lists from one slice keeps them in step.
func object(description string, props ...prop) map[string]any {
	properties := make(map[string]any, len(props))
	required := make([]string, 0, len(props))
	for _, p := range props {
		properties[p.name] = p.schema
		required = append(required, p.name)
	}
	return map[string]any{
		"type":                 "object",
		"description":          description,
		"properties":           properties,
		"required":             required,
		"additionalProperties": false,
	}
}

func typeConst(name string) prop {
	return prop{"type", map[string]any{"type": "string", "const": name}}
}

func enumProp(name, description string, values []string) prop {
	return prop{name, map[string]any{"type": "string", "enum": values, "description": description}}
}

func integerProp(name, description string) prop {
	return prop{name, map[string]any{"type": "integer", "description": description}}
}

func attributeVariant(c Catalog) map[string]any {
	fields := make([]string, 0, len(c.Attributes))
	details := make([]string, 0, len(c.Attributes))
	for _, a := range c.Attributes {
		fields = append(fields, a.Name)

		values := "free text"
		if len(a.Values) > 0 {
			values = "known values: " + strings.Join(a.Values, ", ")
		}
		details = append(details, fmt.Sprintf("%s (%s; %s; up to %d values of at most %d characters)",
			a.Name, a.Description, values, a.MaxValues, a.MaxLen))
	}

	return object(
		"Match a text attribute: the customer's value is one of the listed values (op in) or none of them (op not_in).",
		typeConst(TypeAttribute),
		enumProp("field", "Attribute to match. "+strings.Join(details, "; ")+".", fields),
		enumProp("op", "in: the value is one of values. not_in: the value is none of values.", []string{OpIn, OpNotIn}),
		prop{"values", map[string]any{
			"type":        "array",
			"items":       map[string]any{"type": "string"},
			"description": "At least 1 value. Where the field has known values, copy them exactly as listed.",
		}},
	)
}

func numberVariant(c Catalog) map[string]any {
	fields := make([]string, 0, len(c.Numbers))
	details := make([]string, 0, len(c.Numbers))
	for _, n := range c.Numbers {
		fields = append(fields, n.Name)

		unit := ""
		if n.Unit != "" {
			unit = " " + n.Unit
		}
		details = append(details, fmt.Sprintf("%s (%s, %d to %d%s)", n.Name, n.Description, n.Min, n.Max, unit))
	}

	return object(
		"Compare a whole-number attribute with a bound.",
		typeConst(TypeNumber),
		enumProp("field", "Number to compare. "+strings.Join(details, "; ")+".", fields),
		enumProp("op", "gte: at least value. lte: at most value.", []string{OpGTE, OpLTE}),
		integerProp("value", "Whole number inside the field's range."),
	)
}

func eventVariant(c Catalog) map[string]any {
	events := make([]string, 0, len(c.Events))
	details := make([]string, 0, len(c.Events))
	for _, e := range c.Events {
		events = append(events, e.Name)
		details = append(details, fmt.Sprintf("%s (%s)", e.Name, e.Description))
	}

	return object(
		"Match customers by what they did, or did not do, in the last N days.",
		typeConst(TypeEvent),
		enumProp("event", "Event to look for. "+strings.Join(details, "; ")+".", events),
		enumProp("op", "occurred_within_days: it happened at least min_count times in the window. "+
			"not_occurred_within_days: it did not happen at all in the window.",
			[]string{OpOccurredWithinDays, OpNotOccurredWithinDays}),
		integerProp("days", fmt.Sprintf("Window length in whole days, 1 to %d, counted back from now.", c.MaxDays)),
		integerProp("min_count", fmt.Sprintf("Whole number, 1 to %d: how many times the event must have happened. "+
			"Only counts with occurred_within_days; with not_occurred_within_days send 1.", maxMinCount)),
	)
}

func spendVariant(c Catalog) map[string]any {
	return object(
		"Compare the customer's spend with a bound: "+c.Spend.Description+".",
		typeConst(TypeSpend),
		enumProp("op", "gte: spent at least amount. lte: spent at most amount.", []string{OpGTE, OpLTE}),
		prop{"amount", map[string]any{
			"type":        "number",
			"description": fmt.Sprintf("Amount in TRY, 0 to %s.", formatAmount(c.Spend.MaxAmount)),
		}},
		integerProp("days", fmt.Sprintf("Window length in whole days, 1 to %d, counted back from now.", c.MaxDays)),
	)
}

func customerVariant(c Catalog) map[string]any {
	return object(
		"Target specific customers by ID, for example one person the marketer named. "+
			"Only IDs that the find_customer tool returned may be used; never invent or guess an ID.",
		typeConst(TypeCustomer),
		enumProp("op", "in: the customer is one of ids.", []string{OpIn}),
		prop{"ids", map[string]any{
			"type": "array",
			// The uuid format is one strict schemas support; a length or pattern
			// keyword is not, so ParseCustomerID is the real check.
			"items":       map[string]any{"type": "string", "format": "uuid"},
			"description": fmt.Sprintf("1 to %d customer IDs (UUIDs), copied exactly from find_customer results.", c.MaxCustomerIDs),
		}},
	)
}
