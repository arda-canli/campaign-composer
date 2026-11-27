package segment

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// Validation error codes, the values of [FieldError.Code].
const (
	// CodeRequired means a required field is missing.
	CodeRequired = "required"
	// CodeUnknownType means the condition type is not in the catalog.
	CodeUnknownType = "unknown_type"
	// CodeUnknownField means the attribute or number field is not in the catalog.
	CodeUnknownField = "unknown_field"
	// CodeUnknownEvent means the event is not in the catalog.
	CodeUnknownEvent = "unknown_event"
	// CodeUnknownOp means the operator is not valid for the condition type.
	CodeUnknownOp = "unknown_op"
	// CodeUnexpectedField means a field is present that does not belong to the type.
	CodeUnexpectedField = "unexpected_field"
	// CodeOutOfRange means a number is outside its bounds.
	CodeOutOfRange = "out_of_range"
	// CodeTooMany means there are too many conditions, values or customer IDs.
	CodeTooMany = "too_many"
	// CodeTooLong means a value is longer than the attribute allows.
	CodeTooLong = "too_long"
	// CodeUnknownValue means a value is not one of the attribute's known values.
	CodeUnknownValue = "unknown_value"
	// CodeEmpty means there are no conditions, or an empty or blank list or value.
	CodeEmpty = "empty"
	// CodeInvalid means a value is not in the form its field requires, such as
	// a customer ID that is not a UUID.
	CodeInvalid = "invalid"
	// CodeContradiction means the rule can never match anyone.
	CodeContradiction = "contradiction"
)

// conditionTypes lists the condition types for error messages.
const conditionTypes = "attribute, number, event, spend, customer"

// maxMinCount bounds [Condition.MinCount]. The catalog has no field for it:
// the number only guards against absurd input, not business policy.
const maxMinCount = 1000

// FieldError is one validation problem. Path points at the offending part of
// the rule, such as "conditions[1].days"; Message is written so that Claude
// can repair the rule from it.
type FieldError struct {
	Path    string `json:"path"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Validate checks r against the catalog and returns a normalised copy:
//   - values are trimmed and mapped onto the catalog's spelling, ignoring case
//     with Turkish letters in mind ("istanbul", "ISTANBUL" and " Istanbul "
//     all become "İstanbul");
//   - a value repeated inside one list, and an exact duplicate condition,
//     are dropped (the first wins; nothing is sorted, the order is the author's);
//   - customer IDs are trimmed and written in canonical lower-case form, and
//     an ID repeated inside one list is dropped;
//   - min_count is filled with 1 on occurred_within_days, and removed from
//     not_occurred_within_days, where the tool schema forces the author to
//     send a filler 1.
//
// Every problem is reported, never just the first, ordered by path (indices
// compare as numbers). When there are errors the returned rule is the zero
// Rule, so an unvalidated rule cannot be used by mistake. The input is never
// modified, and the result shares no memory with it.
func Validate(r Rule, c Catalog) (Rule, []FieldError) {
	v := &validator{cat: c}

	if len(r.Conditions) == 0 {
		v.add("conditions", CodeEmpty, "a rule needs at least one condition")
	}
	if len(r.Conditions) > c.MaxConditions {
		v.add("conditions", CodeTooMany, "a rule may have at most %d conditions, got %d", c.MaxConditions, len(r.Conditions))
	}

	kept := make([]Condition, 0, len(r.Conditions))
	seen := make(map[conditionKey]struct{}, len(r.Conditions))
	cross := newCrossChecks()
	for i, cond := range r.Conditions {
		norm, ok := v.condition(i, cond)
		if !ok {
			continue
		}
		key := keyOf(norm)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		v.errs = append(v.errs, cross.check(i, norm)...)
		kept = append(kept, norm)
	}

	if len(v.errs) > 0 {
		slices.SortStableFunc(v.errs, func(a, b FieldError) int { return comparePaths(a.Path, b.Path) })
		return Rule{}, v.errs
	}
	return Rule{Conditions: kept}, nil
}

type validator struct {
	cat  Catalog
	errs []FieldError
}

func (v *validator) add(path, code, format string, args ...any) {
	v.errs = append(v.errs, FieldError{Path: path, Code: code, Message: fmt.Sprintf(format, args...)})
}

// condition validates one condition and returns its normalised copy. ok is
// false when the condition produced any error.
func (v *validator) condition(i int, c Condition) (out Condition, ok bool) {
	base := fmt.Sprintf("conditions[%d]", i)
	before := len(v.errs)

	switch c.Type {
	case "":
		v.add(base+".type", CodeRequired, "type is required; use one of "+conditionTypes)
	case TypeAttribute:
		out = v.attribute(base, c)
	case TypeNumber:
		out = v.number(base, c)
	case TypeEvent:
		out = v.event(base, c)
	case TypeSpend:
		out = v.spend(base, c)
	case TypeCustomer:
		out = v.customer(base, c)
	default:
		v.add(base+".type", CodeUnknownType, "unknown type %q; use one of "+conditionTypes, c.Type)
	}
	return out, len(v.errs) == before
}

// fieldSet names the optional Condition fields, so each type can declare the
// ones that belong to it.
type fieldSet uint

const (
	fField fieldSet = 1 << iota
	fValues
	fIDs
	fValue
	fEvent
	fDays
	fMinCount
	fAmount
)

// rejectUnexpected reports every field that is set but not in allowed. The
// schema's tagged union makes such a field a sign that Claude mixed up two
// condition types, which is worth saying out loud rather than ignoring.
func (v *validator) rejectUnexpected(base string, c Condition, allowed fieldSet) {
	fields := [...]struct {
		bit  fieldSet
		name string
		set  bool
	}{
		{fField, "field", c.Field != ""},
		{fValues, "values", c.Values != nil},
		{fIDs, "ids", c.IDs != nil},
		{fValue, "value", c.Value != nil},
		{fEvent, "event", c.Event != ""},
		{fDays, "days", c.Days != nil},
		{fMinCount, "min_count", c.MinCount != nil},
		{fAmount, "amount", c.Amount != nil},
	}
	for _, f := range fields {
		if f.set && allowed&f.bit == 0 {
			v.add(base+"."+f.name, CodeUnexpectedField, "%s does not belong on a %s condition", f.name, c.Type)
		}
	}
}

// op validates the operator against the ones allowed for the condition type.
func (v *validator) op(base string, c Condition, allowed ...string) string {
	switch {
	case c.Op == "":
		v.add(base+".op", CodeRequired, "op is required for a %s condition; use one of %s", c.Type, strings.Join(allowed, ", "))
	case !slices.Contains(allowed, c.Op):
		v.add(base+".op", CodeUnknownOp, "op %q is not valid for a %s condition; use one of %s", c.Op, c.Type, strings.Join(allowed, ", "))
	default:
		return c.Op
	}
	return ""
}

func (v *validator) attribute(base string, c Condition) Condition {
	v.rejectUnexpected(base, c, fField|fValues)
	out := Condition{Type: TypeAttribute}

	spec, found := v.cat.attribute(c.Field)
	switch {
	case c.Field == "":
		v.add(base+".field", CodeRequired, "field is required for an attribute condition; use one of %s", names(v.cat.Attributes, AttributeSpec.name))
	case !found:
		v.add(base+".field", CodeUnknownField, "unknown attribute field %q; use one of %s", c.Field, names(v.cat.Attributes, AttributeSpec.name))
	default:
		out.Field = c.Field
	}

	out.Op = v.op(base, c, OpIn, OpNotIn)

	switch {
	case c.Values == nil:
		v.add(base+".values", CodeRequired, "values is required for an attribute condition")
	case len(c.Values) == 0:
		v.add(base+".values", CodeEmpty, "values must list at least one value")
	case found:
		out.Values = v.attributeValues(base+".values", c.Values, spec)
	}
	return out
}

// attributeValues trims, bounds and canonicalises one value list.
func (v *validator) attributeValues(path string, raw []string, spec AttributeSpec) []string {
	if len(raw) > spec.MaxValues {
		v.add(path, CodeTooMany, "%s takes at most %d values, got %d", spec.Name, spec.MaxValues, len(raw))
	}

	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for j, s := range raw {
		vp := fmt.Sprintf("%s[%d]", path, j)
		s = strings.TrimSpace(s)
		switch {
		case s == "":
			v.add(vp, CodeEmpty, "a value must not be blank")
			continue
		case utf8.RuneCountInString(s) > spec.MaxLen:
			v.add(vp, CodeTooLong, "a %s value may be at most %d characters", spec.Name, spec.MaxLen)
			continue
		}

		if len(spec.Values) > 0 {
			canon, ok := canonicalValue(s, spec.Values)
			if !ok {
				v.unknownValue(vp, s, spec)
				continue
			}
			s = canon
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func (v *validator) unknownValue(path, value string, spec AttributeSpec) {
	if near, ok := closestValue(value, spec.Values); ok {
		v.add(path, CodeUnknownValue, "%q is not a known %s; did you mean %q?", value, spec.Name, near)
		return
	}
	v.add(path, CodeUnknownValue, "%q is not a known %s; use only values from the audience schema", value, spec.Name)
}

func (v *validator) number(base string, c Condition) Condition {
	v.rejectUnexpected(base, c, fField|fValue)
	out := Condition{Type: TypeNumber}

	spec, found := v.cat.number(c.Field)
	switch {
	case c.Field == "":
		v.add(base+".field", CodeRequired, "field is required for a number condition; use one of %s", names(v.cat.Numbers, NumberSpec.name))
	case !found:
		v.add(base+".field", CodeUnknownField, "unknown number field %q; use one of %s", c.Field, names(v.cat.Numbers, NumberSpec.name))
	default:
		out.Field = c.Field
	}

	out.Op = v.op(base, c, OpGTE, OpLTE)

	switch {
	case c.Value == nil:
		v.add(base+".value", CodeRequired, "value is required for a number condition")
	case found && (*c.Value < spec.Min || *c.Value > spec.Max):
		v.add(base+".value", CodeOutOfRange, "%s must be between %d and %d, got %d", spec.Name, spec.Min, spec.Max, *c.Value)
	default:
		out.Value = clone(c.Value)
	}
	return out
}

func (v *validator) event(base string, c Condition) Condition {
	v.rejectUnexpected(base, c, fEvent|fDays|fMinCount)
	out := Condition{Type: TypeEvent}

	switch {
	case c.Event == "":
		v.add(base+".event", CodeRequired, "event is required; use one of %s", names(v.cat.Events, EventSpec.name))
	case !v.cat.hasEvent(c.Event):
		v.add(base+".event", CodeUnknownEvent, "unknown event %q; use one of %s", c.Event, names(v.cat.Events, EventSpec.name))
	default:
		out.Event = c.Event
	}

	out.Op = v.op(base, c, OpOccurredWithinDays, OpNotOccurredWithinDays)
	out.Days = v.days(base, c.Days)

	switch out.Op {
	case OpOccurredWithinDays:
		switch {
		case c.MinCount == nil:
			one := 1
			out.MinCount = &one
		case *c.MinCount < 1 || *c.MinCount > maxMinCount:
			v.add(base+".min_count", CodeOutOfRange, "min_count must be between 1 and %d, got %d", maxMinCount, *c.MinCount)
		default:
			out.MinCount = clone(c.MinCount)
		}
	case OpNotOccurredWithinDays:
		// The tool schema requires every property, so a filler 1 is expected
		// here and dropped; anything else asks for something we cannot express.
		if c.MinCount != nil && *c.MinCount != 1 {
			v.add(base+".min_count", CodeUnexpectedField, "min_count only applies to occurred_within_days; omit it or use 1 with not_occurred_within_days")
		}
	}
	return out
}

func (v *validator) spend(base string, c Condition) Condition {
	v.rejectUnexpected(base, c, fAmount|fDays)
	out := Condition{Type: TypeSpend}

	out.Op = v.op(base, c, OpGTE, OpLTE)

	switch {
	case c.Amount == nil:
		v.add(base+".amount", CodeRequired, "amount is required for a spend condition")
	// Written as a negated range test so that NaN and infinities fail it too.
	case !(*c.Amount >= 0 && *c.Amount <= v.cat.Spend.MaxAmount):
		v.add(base+".amount", CodeOutOfRange, "amount must be between 0 and %s TRY, got %v", formatAmount(v.cat.Spend.MaxAmount), *c.Amount)
	default:
		a := *c.Amount
		if a == 0 {
			a = 0 // turns a negative zero into a plain one, so it never prints as "-0"
		}
		out.Amount = &a
	}

	out.Days = v.days(base, c.Days)
	return out
}

func (v *validator) customer(base string, c Condition) Condition {
	v.rejectUnexpected(base, c, fIDs)
	out := Condition{Type: TypeCustomer}

	out.Op = v.op(base, c, OpIn)

	switch {
	case c.IDs == nil:
		v.add(base+".ids", CodeRequired, "ids is required for a customer condition")
	case len(c.IDs) == 0:
		v.add(base+".ids", CodeEmpty, "ids must list at least one customer ID")
	default:
		out.IDs = v.customerIDs(base+".ids", c.IDs)
	}
	return out
}

// customerIDs bounds one ID list, writes each ID in canonical form and drops
// repeats. The bound is on the IDs sent, not on the distinct ones, as for
// attribute values.
func (v *validator) customerIDs(path string, raw []string) []string {
	if len(raw) > v.cat.MaxCustomerIDs {
		v.add(path, CodeTooMany, "a customer condition takes at most %d ids, got %d", v.cat.MaxCustomerIDs, len(raw))
	}

	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for j, s := range raw {
		ip := fmt.Sprintf("%s[%d]", path, j)
		s = strings.TrimSpace(s)
		if s == "" {
			v.add(ip, CodeEmpty, "an id must not be blank")
			continue
		}
		id, ok := ParseCustomerID(s)
		if !ok {
			v.add(ip, CodeInvalid, "%q is not a UUID; use customer IDs exactly as find_customer returned them", s)
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// days validates a day window and returns a copy, or nil when it is invalid.
func (v *validator) days(base string, d *int) *int {
	switch {
	case d == nil:
		v.add(base+".days", CodeRequired, "days is required; use a whole number from 1 to %d", v.cat.MaxDays)
	case *d < 1 || *d > v.cat.MaxDays:
		v.add(base+".days", CodeOutOfRange, "days must be between 1 and %d, got %d", v.cat.MaxDays, *d)
	default:
		return clone(d)
	}
	return nil
}

func clone[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// names lists catalog entry names for an error message.
func names[T any](entries []T, name func(T) string) string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = name(e)
	}
	return strings.Join(out, ", ")
}

func (s AttributeSpec) name() string { return s.Name }
func (s NumberSpec) name() string    { return s.Name }
func (s EventSpec) name() string     { return s.Name }

func (c Catalog) attribute(name string) (AttributeSpec, bool) {
	for _, a := range c.Attributes {
		if a.Name == name {
			return a, true
		}
	}
	return AttributeSpec{}, false
}

func (c Catalog) number(name string) (NumberSpec, bool) {
	for _, n := range c.Numbers {
		if n.Name == name {
			return n, true
		}
	}
	return NumberSpec{}, false
}

func (c Catalog) hasEvent(name string) bool {
	return slices.ContainsFunc(c.Events, func(e EventSpec) bool { return e.Name == name })
}

// conditionKey is a comparable form of a normalised condition, used to spot
// exact duplicates without comparing every pair.
type conditionKey struct {
	typ, field, op, event string
	values, ids           string
	value, days, minCount opt[int]
	amount                opt[float64]
}

type opt[T comparable] struct {
	set bool
	v   T
}

func optOf[T comparable](p *T) opt[T] {
	if p == nil {
		return opt[T]{}
	}
	return opt[T]{set: true, v: *p}
}

func keyOf(c Condition) conditionKey {
	return conditionKey{
		typ: c.Type, field: c.Field, op: c.Op, event: c.Event,
		// %q quotes each element, so no choice of characters can make two
		// different lists print alike.
		values:   fmt.Sprintf("%q", c.Values),
		ids:      fmt.Sprintf("%q", c.IDs),
		value:    optOf(c.Value),
		days:     optOf(c.Days),
		minCount: optOf(c.MinCount),
		amount:   optOf(c.Amount),
	}
}

// crossChecks finds contradictions between conditions. It sees only
// conditions that are valid on their own and are not duplicates, in the
// author's order, and reports each contradiction on the condition that
// completes it.
type crossChecks struct {
	occurred    map[string]window // event -> shortest "occurred" window so far
	notOccurred map[string]window // event -> longest "not occurred" window so far
	attributes  map[string]*allowedValues
	customers   *allowedValues // customer conditions all constrain the one customer ID
}

// allowedValues tracks, for one attribute field, which values can still
// match: those in every "in" list and in no "not_in" list. A customer has one
// value per attribute, so all the conditions on the field must agree on it.
// Customer conditions reuse it for the ID, which has "in" lists only.
type allowedValues struct {
	candidates map[string]struct{} // intersection of the "in" lists; nil until the first one
	excluded   map[string]struct{} // union of the "not_in" lists
	conditions []int               // indices of the conditions on the field so far
	empty      bool                // already reported, so it is reported only once
}

type window struct{ days, index int }

func newCrossChecks() *crossChecks {
	return &crossChecks{
		occurred:    map[string]window{},
		notOccurred: map[string]window{},
		attributes:  map[string]*allowedValues{},
	}
}

func (x *crossChecks) check(i int, c Condition) []FieldError {
	switch c.Type {
	case TypeEvent:
		return x.checkEvent(i, c)
	case TypeAttribute:
		return x.checkAttribute(i, c)
	case TypeCustomer:
		return x.checkCustomer(i, c)
	}
	return nil
}

// checkEvent: "occurred in the last d1 days" and "did not occur in the last
// d2 days" cannot both hold when d1 <= d2, whatever min_count is, because the
// occurrences d1 asks for fall inside the d2 window that must be empty.
func (x *crossChecks) checkEvent(i int, c Condition) []FieldError {
	days := *c.Days
	path := fmt.Sprintf("conditions[%d]", i)
	var errs []FieldError

	switch c.Op {
	case OpOccurredWithinDays:
		if n, ok := x.notOccurred[c.Event]; ok && days <= n.days {
			errs = append(errs, contradiction(path, "%s occurring in the last %d days contradicts conditions[%d], which requires no %s in the last %d days",
				c.Event, days, n.index, c.Event, n.days))
		}
		if o, ok := x.occurred[c.Event]; !ok || days < o.days {
			x.occurred[c.Event] = window{days, i}
		}
	case OpNotOccurredWithinDays:
		if o, ok := x.occurred[c.Event]; ok && o.days <= days {
			errs = append(errs, contradiction(path, "no %s in the last %d days contradicts conditions[%d], which requires %s in the last %d days",
				c.Event, days, o.index, c.Event, o.days))
		}
		if n, ok := x.notOccurred[c.Event]; !ok || days > n.days {
			x.notOccurred[c.Event] = window{days, i}
		}
	}
	return errs
}

// checkAttribute flags the condition that leaves a field with no value that
// can match. A set that is merely redundant, such as in[A,B] with not_in[A],
// still matches someone and passes.
func (x *crossChecks) checkAttribute(i int, c Condition) []FieldError {
	a := x.attributes[c.Field]
	if a == nil {
		a = &allowedValues{excluded: map[string]struct{}{}}
		x.attributes[c.Field] = a
	}
	a.conditions = append(a.conditions, i)

	if c.Op == OpNotIn {
		for _, v := range c.Values {
			a.excluded[v] = struct{}{}
		}
	} else {
		a.intersect(c.Values)
	}

	if a.empty || !a.isEmpty() {
		return nil
	}
	a.empty = true

	return []FieldError{contradiction(fmt.Sprintf("conditions[%d]", i),
		"no %s value can satisfy %s together", c.Field, conditionRefs(a.conditions))}
}

// checkCustomer flags the customer condition that leaves no customer who
// could match: every customer condition must hold, and a person has one ID,
// so the IDs allowed are the intersection of the lists.
func (x *crossChecks) checkCustomer(i int, c Condition) []FieldError {
	if x.customers == nil {
		x.customers = &allowedValues{excluded: map[string]struct{}{}}
	}
	a := x.customers
	a.conditions = append(a.conditions, i)
	a.intersect(c.IDs)

	if a.empty || !a.isEmpty() {
		return nil
	}
	a.empty = true

	return []FieldError{contradiction(fmt.Sprintf("conditions[%d]", i),
		"no customer can match %s together: their customer ID lists have no ID in common", conditionRefs(a.conditions))}
}

// conditionRefs names conditions by path, for contradiction messages.
func conditionRefs(indices []int) string {
	refs := make([]string, len(indices))
	for k, idx := range indices {
		refs[k] = fmt.Sprintf("conditions[%d]", idx)
	}
	return strings.Join(refs, ", ")
}

// intersect narrows the candidates to the values of one more "in" list.
func (a *allowedValues) intersect(values []string) {
	next := make(map[string]struct{}, len(values))
	for _, v := range values {
		if _, keep := a.candidates[v]; keep || a.candidates == nil {
			next[v] = struct{}{}
		}
	}
	a.candidates = next
}

// isEmpty reports whether an "in" list exists and every value it allowed has
// been ruled out. With no "in" list the field is open, so it cannot be empty.
func (a *allowedValues) isEmpty() bool {
	if a.candidates == nil {
		return false
	}
	for v := range a.candidates {
		if _, out := a.excluded[v]; !out {
			return false
		}
	}
	return true
}

func contradiction(path, format string, args ...any) FieldError {
	return FieldError{Path: path, Code: CodeContradiction, Message: fmt.Sprintf(format, args...)}
}
