package segment

import (
	"fmt"
	"strings"
)

// Describe renders a validated rule for people, in English, joined by " and ",
// for example "city is İstanbul and no purchase in the last 30 days". It
// never panics on a rule that was not validated, but then the text may not
// make sense.
//
// The catalog is part of the signature so callers need not change if the
// wording ever draws on it; today the phrasing is fixed, and an event with no
// built-in wording is described by its name.
func Describe(r Rule, _ Catalog) string {
	parts := make([]string, 0, len(r.Conditions))
	for _, c := range r.Conditions {
		parts = append(parts, DescribeCondition(c))
	}
	return strings.Join(parts, " and ")
}

// DescribeCondition renders one condition for people, in English: the part of
// Describe between two "and"s. The audience funnel labels each step with it.
// Like Describe it never panics on a condition that was not validated.
func DescribeCondition(c Condition) string {
	switch c.Type {
	case TypeAttribute:
		return describeAttribute(c)
	case TypeNumber:
		return fmt.Sprintf("%s %s %d", c.Field, bound(c.Op), deref(c.Value))
	case TypeEvent:
		return describeEvent(c)
	case TypeSpend:
		return fmt.Sprintf("spent %s %s TRY %s", bound(c.Op), formatAmount(deref(c.Amount)), lastDays(deref(c.Days)))
	case TypeCustomer:
		return describeCustomer(c)
	}
	return "an unrecognised condition"
}

func describeAttribute(c Condition) string {
	list := strings.Join(c.Values, ", ")
	neg := ""
	if c.Op == OpNotIn {
		neg = "not "
	}
	if len(c.Values) == 1 {
		return fmt.Sprintf("%s is %s%s", c.Field, neg, list)
	}
	return fmt.Sprintf("%s is %sone of %s", c.Field, neg, list)
}

// describeCustomer says how many customers, never which: an ID means nothing
// to a marketer, and the text may be shown to one.
func describeCustomer(c Condition) string {
	if len(c.IDs) == 1 {
		return "customer is a specific customer"
	}
	return fmt.Sprintf("customer is one of %d specific customers", len(c.IDs))
}

func describeEvent(c Condition) string {
	did, noun := eventWording(c.Event)
	window := lastDays(deref(c.Days))

	if c.Op == OpNotOccurredWithinDays {
		return fmt.Sprintf("no %s %s", noun, window)
	}
	if n := deref(c.MinCount); n > 1 {
		return fmt.Sprintf("%s at least %d times %s", did, n, window)
	}
	return fmt.Sprintf("%s %s", did, window)
}

// eventWording gives the phrase for "it happened" and the noun for "it did
// not happen". Events without built-in wording use their humanised name for
// both.
func eventWording(event string) (did, noun string) {
	switch event {
	case "cart_add":
		return "added to cart", "cart addition"
	case "purchase":
		return "purchased", "purchase"
	case "product_view":
		return "viewed a product", "product view"
	}
	name := strings.ReplaceAll(event, "_", " ")
	return name, name
}

// bound is the wording shared by number and spend conditions.
func bound(op string) string {
	if op == OpLTE {
		return "at most"
	}
	return "at least"
}

func lastDays(d int) string {
	if d == 1 {
		return "in the last day"
	}
	return fmt.Sprintf("in the last %d days", d)
}

// deref reads an optional value, taking a missing one as zero so that
// describing an unvalidated rule cannot dereference nil.
func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}
