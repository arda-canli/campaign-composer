// Package segmentsql compiles a validated segment rule into a parameterised
// SQL fragment over the CRM schema (rules.md A1: model output is never run as
// SQL).
//
// Safety rests on three properties, each pinned by a test:
//   - Table and column names come only from the fixed switches below, keyed by
//     the catalog's names. A name that is not in them is an error, so it can
//     never reach the SQL text.
//   - No value is ever formatted into the SQL text. Values, dates and the
//     event type are placeholders with arguments.
//   - The SQL text depends only on the shape of the rule, not on its values.
//
// Compile is meant for rules that [segment.Validate] accepted, but it does not
// rely on that: it re-checks everything it turns into SQL.
package segmentsql

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/arda-canli/campaign-composer/internal/segment"
)

// ErrInvalidRule is wrapped by every error Compile and ConsentPredicate
// return, so a caller can tell "the rule is not compilable" from a failure of
// its own.
var ErrInvalidRule = errors.New("segmentsql: invalid rule")

// Sanity limits. They only keep a bad number from overflowing Postgres'
// interval or numeric(12,2) arithmetic; the business bounds (a catalog's
// MaxDays, age range and so on) are segment.Validate's job.
const (
	maxWindowDays = 36_500
	maxAgeYears   = 200
	maxMinCount   = 100_000
	maxAmount     = 9_999_999_999.99 // numeric(12,2)
)

// Compile turns a validated rule into a WHERE fragment over "customers c",
// with $n placeholders numbered from argOffset+1, plus the arguments for
// them. The conditions are joined with AND.
//
// now is a parameter, never SQL's now(), so a result is reproducible in tests.
// Ages are measured against now's calendar date in UTC; event windows against
// the instant.
func Compile(r segment.Rule, now time.Time, argOffset int) (where string, args []any, err error) {
	if argOffset < 0 {
		return "", nil, fmt.Errorf("%w: negative argument offset %d", ErrInvalidRule, argOffset)
	}
	if len(r.Conditions) == 0 {
		return "", nil, fmt.Errorf("%w: no conditions", ErrInvalidRule)
	}

	b := &builder{next: argOffset, now: now.UTC()}
	parts := make([]string, 0, len(r.Conditions))
	for i, c := range r.Conditions {
		part, err := b.condition(c)
		if err != nil {
			return "", nil, fmt.Errorf("conditions[%d]: %w", i, err)
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, " AND "), b.args, nil
}

// ConsentPredicate returns "EXISTS (… consents …)", true for a customer ("c")
// who currently has consent granted on channel, with its one argument.
// Placeholders are numbered from argOffset+1.
func ConsentPredicate(channel string, argOffset int) (string, []any, error) {
	if argOffset < 0 {
		return "", nil, fmt.Errorf("%w: negative argument offset %d", ErrInvalidRule, argOffset)
	}
	if channel != "sms" && channel != "email" {
		return "", nil, fmt.Errorf("%w: unknown channel %q", ErrInvalidRule, channel)
	}
	return "EXISTS (SELECT 1 FROM consents k WHERE k.customer_id = c.id AND k.channel = $" +
		strconv.Itoa(argOffset+1) + " AND k.granted)", []any{channel}, nil
}

// builder numbers placeholders and collects their arguments.
type builder struct {
	next int // number of the last placeholder handed out
	args []any
	now  time.Time

	// The "now" placeholders are allocated on first use and then shared.
	// Postgres types a placeholder once, so the timestamp (events) and the
	// date (ages) need one each.
	nowTS, nowDate string
}

// arg adds v as an argument and returns its placeholder.
func (b *builder) arg(v any) string {
	b.args = append(b.args, v)
	b.next++
	return "$" + strconv.Itoa(b.next)
}

func (b *builder) timestamp() string {
	if b.nowTS == "" {
		b.nowTS = b.arg(b.now) + "::timestamptz"
	}
	return b.nowTS
}

func (b *builder) date() string {
	if b.nowDate == "" {
		today := time.Date(b.now.Year(), b.now.Month(), b.now.Day(), 0, 0, 0, 0, time.UTC)
		b.nowDate = b.arg(today) + "::date"
	}
	return b.nowDate
}

func (b *builder) condition(c segment.Condition) (string, error) {
	switch c.Type {
	case segment.TypeAttribute:
		return b.attribute(c)
	case segment.TypeNumber:
		return b.number(c)
	case segment.TypeEvent:
		return b.event(c)
	case segment.TypeSpend:
		return b.spend(c)
	case segment.TypeCustomer:
		return b.customer(c)
	}
	return "", fmt.Errorf("%w: unknown condition type %q", ErrInvalidRule, c.Type)
}

// attributeColumn maps a catalog attribute to its column.
func attributeColumn(field string) (string, bool) {
	switch field {
	case "city":
		return "c.city", true
	case "language":
		return "c.language", true
	}
	return "", false
}

func (b *builder) attribute(c segment.Condition) (string, error) {
	col, ok := attributeColumn(c.Field)
	if !ok {
		return "", fmt.Errorf("%w: unknown attribute field %q", ErrInvalidRule, c.Field)
	}
	if len(c.Values) == 0 {
		return "", fmt.Errorf("%w: attribute %s has no values", ErrInvalidRule, c.Field)
	}
	switch c.Op {
	case segment.OpIn:
		return col + " = ANY(" + b.arg(slices.Clone(c.Values)) + "::text[])", nil
	case segment.OpNotIn:
		return "NOT (" + col + " = ANY(" + b.arg(slices.Clone(c.Values)) + "::text[]))", nil
	}
	return "", fmt.Errorf("%w: op %q is not valid for an attribute", ErrInvalidRule, c.Op)
}

func (b *builder) number(c segment.Condition) (string, error) {
	// age is the only number the catalog has: it is derived from birth_date,
	// which no placeholder can name, so it gets a dedicated branch.
	if c.Field != "age" {
		return "", fmt.Errorf("%w: unknown number field %q", ErrInvalidRule, c.Field)
	}
	if c.Value == nil || *c.Value < 0 || *c.Value > maxAgeYears {
		return "", fmt.Errorf("%w: age needs a value between 0 and %d", ErrInvalidRule, maxAgeYears)
	}
	years := *c.Value
	switch c.Op {
	case segment.OpGTE:
		// At least X: the Xth birthday is today or earlier.
		today := b.date()
		return "c.birth_date <= (" + today + " - make_interval(years => " + b.arg(years) + "))", nil
	case segment.OpLTE:
		// At most X: the (X+1)th birthday has not happened yet.
		today := b.date()
		return "c.birth_date > (" + today + " - make_interval(years => " + b.arg(years+1) + "))", nil
	}
	return "", fmt.Errorf("%w: op %q is not valid for a number", ErrInvalidRule, c.Op)
}

// eventType maps a catalog event to the value stored in customer_events.type.
func eventType(name string) (string, bool) {
	switch name {
	case "cart_add", "purchase", "product_view":
		return name, true
	}
	return "", false
}

// window returns the FROM … WHERE part shared by every query over one
// customer's events of one type in the last days days.
func (b *builder) window(typ string, days *int) (string, error) {
	if days == nil || *days < 1 || *days > maxWindowDays {
		return "", fmt.Errorf("%w: days must be between 1 and %d", ErrInvalidRule, maxWindowDays)
	}
	// Placeholders are allocated left to right, so the numbering reads in the
	// order the text does.
	t := b.arg(typ)
	now := b.timestamp()
	return " FROM customer_events e WHERE e.customer_id = c.id AND e.type = " + t +
		" AND e.occurred_at >= " + now + " - make_interval(days => " + b.arg(*days) + ")", nil
}

func (b *builder) event(c segment.Condition) (string, error) {
	typ, ok := eventType(c.Event)
	if !ok {
		return "", fmt.Errorf("%w: unknown event %q", ErrInvalidRule, c.Event)
	}

	switch c.Op {
	case segment.OpOccurredWithinDays:
		minCount := 1
		if c.MinCount != nil {
			minCount = *c.MinCount
		}
		if minCount < 1 || minCount > maxMinCount {
			return "", fmt.Errorf("%w: min_count must be between 1 and %d", ErrInvalidRule, maxMinCount)
		}
		w, err := b.window(typ, c.Days)
		if err != nil {
			return "", err
		}
		if minCount == 1 {
			return "EXISTS (SELECT 1" + w + ")", nil
		}
		return "(SELECT count(*)" + w + ") >= " + b.arg(minCount), nil
	case segment.OpNotOccurredWithinDays:
		w, err := b.window(typ, c.Days)
		if err != nil {
			return "", err
		}
		return "NOT EXISTS (SELECT 1" + w + ")", nil
	}
	return "", fmt.Errorf("%w: op %q is not valid for an event", ErrInvalidRule, c.Op)
}

func (b *builder) spend(c segment.Condition) (string, error) {
	var cmp string
	switch c.Op {
	case segment.OpGTE:
		cmp = ">="
	case segment.OpLTE:
		cmp = "<="
	default:
		return "", fmt.Errorf("%w: op %q is not valid for spend", ErrInvalidRule, c.Op)
	}
	// Written as a negated range test so that NaN fails it too.
	if c.Amount == nil || !(*c.Amount >= 0 && *c.Amount <= maxAmount) {
		return "", fmt.Errorf("%w: spend needs an amount between 0 and %v", ErrInvalidRule, maxAmount)
	}
	w, err := b.window("purchase", c.Days)
	if err != nil {
		return "", err
	}
	// COALESCE: a customer with no purchases spent 0, which "at most" must match.
	return "COALESCE((SELECT sum(e.amount)" + w + "), 0) " + cmp + " " + b.arg(*c.Amount) + "::numeric", nil
}

// customer matches the named customers. The IDs go in as one array argument,
// so the SQL text does not depend on how many there are or which.
func (b *builder) customer(c segment.Condition) (string, error) {
	if c.Op != segment.OpIn {
		return "", fmt.Errorf("%w: op %q is not valid for a customer", ErrInvalidRule, c.Op)
	}
	if len(c.IDs) == 0 {
		return "", fmt.Errorf("%w: customer has no ids", ErrInvalidRule)
	}
	// Re-checked here, not trusted: a string Postgres cannot read as a uuid
	// would fail the whole query at run time instead of being refused up front.
	ids := make([]string, len(c.IDs))
	for i, id := range c.IDs {
		canon, ok := segment.ParseCustomerID(id)
		if !ok {
			return "", fmt.Errorf("%w: customer ids[%d] is not a UUID", ErrInvalidRule, i)
		}
		ids[i] = canon
	}
	return "c.id = ANY(" + b.arg(ids) + "::uuid[])", nil
}
