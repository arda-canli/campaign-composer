// Package seed generates the CRM's fake customers and loads them into its
// database (RS2). Everything is fictional: emails are on the reserved
// example.com and example.org domains (RFC 2606) and phone numbers come from a
// +90555 range, so nothing generated here can reach a real person.
//
// Generation is deterministic: the same [Options] give the same customers,
// byte for byte (under the pinned Go toolchain, whose math/rand/v2 sequences
// are fixed). Each customer draws from its own random stream, so a population
// of 100,000 starts with exactly the customers a population of 5,000 has.
package seed

import (
	"encoding/binary"
	"errors"
	"fmt"
	"iter"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/segment"
)

const (
	defaultCustomers = 5000
	defaultSeed      = 42

	// maxCustomers is what the phone range holds: +90555 plus 7 digits.
	maxCustomers = 10_000_000

	// eventWindow is how far back events go from Options.Now.
	eventWindow = 90 * 24 * time.Hour
)

// Options describe a generated population. The zero value of Customers and
// Seed means their defaults (5,000 and 42); Now has no default, because the
// clock is injected.
type Options struct {
	// Customers is how many to generate.
	Customers int
	// Seed makes the population reproducible.
	Seed int64
	// Now is the reference time: events fall in the 90 days before it. It is
	// truncated to the day, so two runs on the same day produce the same data.
	Now time.Time
}

func (o Options) withDefaults() Options {
	if o.Customers == 0 {
		o.Customers = defaultCustomers
	}
	if o.Seed == 0 {
		o.Seed = defaultSeed
	}
	o.Now = o.Now.UTC().Truncate(24 * time.Hour)
	return o
}

// Validate reports whether the options can be generated.
func (o Options) Validate() error {
	o = o.withDefaults()
	switch {
	case o.Now.IsZero():
		return errors.New("seed: Now is required")
	case o.Customers < 0 || o.Customers > maxCustomers:
		return fmt.Errorf("seed: customers must be between 0 and %d, got %d", maxCustomers, o.Customers)
	}
	return nil
}

// Customer is one generated customer with the events and consents that belong
// to it.
type Customer struct {
	ID        uuid.UUID
	FirstName string
	LastName  string
	Email     string
	Phone     string // E.164
	City      string
	District  string // empty outside İstanbul and Ankara
	Language  string // "tr" or "en"
	BirthDate time.Time
	CreatedAt time.Time
	Events    []Event   // in time order
	Consents  []Consent // sms first, then email
}

// Event is one row of customer_events.
type Event struct {
	Type       string // cart_add, purchase or product_view
	OccurredAt time.Time
	// AmountKurus is the purchase amount in kuruş (1/100 TRY); zero on every
	// other event type. Whole kuruş avoid floating point in the hash and the COPY.
	AmountKurus int64
}

// Consent is one row of consents.
type Consent struct {
	Channel   string // sms or email
	Granted   bool
	Source    string
	UpdatedAt time.Time
}

// Generate streams the customers described by o, never holding more than one
// in memory. o must be valid (see [Options.Validate]); an invalid one yields
// whatever the numbers imply, typically nothing.
func Generate(o Options) iter.Seq[Customer] {
	o = o.withDefaults()
	g := newGenerator(o)
	return func(yield func(Customer) bool) {
		for i := range o.Customers {
			if !yield(g.customer(i)) {
				return
			}
		}
	}
}

// ExampleRule is the brief from the spec: customers in İstanbul who added
// something to their cart in the last 30 days and did not buy in that time.
// The seed is calibrated so that it matches about a quarter of the customers.
func ExampleRule() segment.Rule {
	thirty := 30
	return segment.Rule{Conditions: []segment.Condition{
		{Type: segment.TypeAttribute, Field: "city", Op: segment.OpIn, Values: []string{"İstanbul"}},
		{Type: segment.TypeEvent, Event: "cart_add", Op: segment.OpOccurredWithinDays, Days: &thirty},
		{Type: segment.TypeEvent, Event: "purchase", Op: segment.OpNotOccurredWithinDays, Days: &thirty},
	}}
}

// generator holds what is the same for every customer of one population.
type generator struct {
	o         Options
	cityTotal int
	phoneKey  uint64 // scatters the phone numbers differently per seed
}

func newGenerator(o Options) *generator {
	g := &generator{o: o, phoneKey: mix(bits(o.Seed)) % 10_000_000}
	for _, c := range cities {
		g.cityTotal += c.weight
	}
	return g
}

// bits reinterprets a seed or an index as the unsigned number the generator
// works with. Seeds may be negative, and a negative seed is as good as any
// other; indexes are never negative.
func bits[T ~int | ~int64](n T) uint64 {
	return uint64(n) //nolint:gosec // G115: a bit-for-bit conversion is the point
}

// mix is the splitmix64 finaliser. PCG streams started from neighbouring
// numbers are correlated for their first outputs, so seeds are mixed first.
func mix(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

// Tuning of the activity model. The numbers were chosen so that the example rule
// matches about a quarter of all customers and about 70% of İstanbul's, and
// so that customers who shop more also consent more.
const (
	activitySigma = 0.8 // spread of the log of a customer's activity level

	viewsPer90   = 9.0
	cartsPer90   = 7.0
	buysPer90    = 0.35
	buyMedianTRY = 400.0
	buySigma     = 0.9
)

func (g *generator) customer(i int) Customer {
	// Seeded on purpose: reproducible fake data is the requirement, and nothing
	// here is secret.
	r := rand.New(rand.NewPCG(mix(bits(g.o.Seed)), mix(bits(i)+1))) //nolint:gosec // G404: see above
	now := g.o.Now

	var raw [16]byte
	binary.BigEndian.PutUint64(raw[:8], r.Uint64())
	binary.BigEndian.PutUint64(raw[8:], r.Uint64())
	raw[6] = raw[6]&0x0f | 0x40 // version 4
	raw[8] = raw[8]&0x3f | 0x80 // RFC 4122 variant

	c := Customer{
		ID:        uuid.UUID(raw),
		FirstName: firstNames[r.IntN(len(firstNames))],
		LastName:  lastNames[r.IntN(len(lastNames))],
		Language:  "tr",
	}
	place := g.pickCity(r)
	c.City = place.name
	if len(place.districts) > 0 {
		c.District = place.districts[r.IntN(len(place.districts))]
	}
	if r.IntN(100) < 10 {
		c.Language = "en"
	}

	// Birth dates between 1960 and 2006, most of them in the middle.
	first, last := time.Date(1960, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2006, 12, 31, 0, 0, 0, 0, time.UTC)
	span := int(last.Sub(first).Hours() / 24)
	c.BirthDate = first.AddDate(0, 0, (r.IntN(span+1)+r.IntN(span+1))/2)

	// Signed up between one day and three years ago.
	c.CreatedAt = now.Add(-time.Duration(86400+r.Int64N(3*365*86400-86400)) * time.Second)

	domain := "example.com"
	if r.IntN(100) < 15 {
		domain = "example.org"
	}
	c.Email = fmt.Sprintf("%s.%s%d@%s", asciiFold(c.FirstName), asciiFold(c.LastName), i+1, domain)
	// 7919 is prime and coprime to 10^7, so i -> i*7919 is a bijection on the
	// 7-digit space: unique numbers that do not read like a counter.
	c.Phone = fmt.Sprintf("+90555%07d", (bits(i)*7919+g.phoneKey)%10_000_000)

	// How active the customer is drives the events; whether they were recently
	// active drives the consents (see consents).
	activity := math.Exp(activitySigma * r.NormFloat64())
	c.Events = g.events(r, c.CreatedAt, activity)
	c.Consents = g.consents(r, c.CreatedAt, g.recentlyActive(c.Events))
	return c
}

// recentlyActive reports whether a customer added something to their cart in
// the 30 days before Now.
func (g *generator) recentlyActive(evs []Event) bool {
	since := g.o.Now.AddDate(0, 0, -30)
	return slices.ContainsFunc(evs, func(e Event) bool {
		return e.Type == "cart_add" && !e.OccurredAt.Before(since)
	})
}

func (g *generator) pickCity(r *rand.Rand) city {
	n := r.IntN(g.cityTotal)
	for _, c := range cities {
		if n < c.weight {
			return c
		}
		n -= c.weight
	}
	return cities[0]
}

// events draws the customer's last 90 days. Purchases are each preceded by a
// cart_add, as a real basket would be; the rest of the cart_adds are baskets
// that were never bought, which is what the example rule looks for.
func (g *generator) events(r *rand.Rand, createdAt time.Time, activity float64) []Event {
	now := g.o.Now
	from := now.Add(-eventWindow)
	if createdAt.After(from) {
		from = createdAt
	}
	seconds := int64(now.Sub(from) / time.Second)
	// Someone who joined last week has had a week, not 90 days, to act.
	scale := activity * float64(now.Sub(from)) / float64(eventWindow)
	at := func() time.Time { return now.Add(-time.Duration(1+r.Int64N(seconds)) * time.Second) }

	var evs []Event
	for range poisson(r, viewsPer90*scale) {
		evs = append(evs, Event{Type: "product_view", OccurredAt: at()})
	}
	for range poisson(r, cartsPer90*scale) {
		evs = append(evs, Event{Type: "cart_add", OccurredAt: at()})
	}
	for range poisson(r, buysPer90*scale) {
		bought := at()
		kurus := int64(math.Round(100 * math.Min(5000, math.Max(50, buyMedianTRY*math.Exp(buySigma*r.NormFloat64())))))
		evs = append(evs, Event{Type: "purchase", OccurredAt: bought, AmountKurus: kurus})
		// The basket was filled up to two days before the purchase.
		if basket := bought.Add(-time.Duration(3600+r.Int64N(2*86400-3600)) * time.Second); !basket.Before(from) {
			evs = append(evs, Event{Type: "cart_add", OccurredAt: basket})
		}
	}
	// Equal times fall back to the type, so the order, and with it the ids the
	// database assigns, never depends on how the events were drawn.
	slices.SortStableFunc(evs, func(a, b Event) int {
		if c := a.OccurredAt.Compare(b.OccurredAt); c != 0 {
			return c
		}
		return strings.Compare(a.Type, b.Type)
	})
	return evs
}

// Consent rates. Overall about 80% have agreed to SMS and 70% to email, but
// customers who have been shopping recently (the large majority) are likelier
// to have opted in (85% and 75%), so the idle minority's rates are low. SMS follows email: whoever agreed to email says yes to SMS
// 30 points more often than whoever did not.
const (
	emailActive, emailIdle = 0.75, 0.47
	smsActive, smsIdle     = 0.85, 0.57
	smsGivenEmailGap       = 0.30
)

// consents draws the SMS and email answers. The SMS probability is shifted up
// or down by the email answer so that the correlation does not change its
// average: P(sms | email) = base + (1-pe)*gap, P(sms | no email) = base - pe*gap.
func (g *generator) consents(r *rand.Rand, createdAt time.Time, active bool) []Consent {
	pe, ps := emailIdle, smsIdle
	if active {
		pe, ps = emailActive, smsActive
	}
	email := r.Float64() < pe
	if email {
		ps += (1 - pe) * smsGivenEmailGap
	} else {
		ps -= pe * smsGivenEmailGap
	}
	sms := r.Float64() < clampP(ps)

	answer := func(channel string, granted bool) Consent {
		window := int64(g.o.Now.Sub(createdAt) / time.Second)
		return Consent{
			Channel:   channel,
			Granted:   granted,
			Source:    consentSource(r, granted),
			UpdatedAt: createdAt.Add(time.Duration(r.Int64N(min(window, 30*86400))) * time.Second),
		}
	}
	return []Consent{answer("sms", sms), answer("email", email)}
}

func clampP(p float64) float64 { return math.Max(0.02, math.Min(0.98, p)) }

// consentSource picks where an answer came from: mostly the İYS registry or
// the signup form. People who opted out are likelier to have used the
// preference centre.
func consentSource(r *rand.Rand, granted bool) string {
	n := r.IntN(100)
	if granted {
		switch {
		case n < 50:
			return "iys"
		case n < 90:
			return "signup"
		case n < 97:
			return "preference_center"
		}
		return "api"
	}
	switch {
	case n < 40:
		return "iys"
	case n < 70:
		return "preference_center"
	case n < 95:
		return "signup"
	}
	return "api"
}

// poisson draws a count with mean lambda. Knuth's method is exact but takes
// O(lambda) steps, so large means use the normal approximation.
func poisson(r *rand.Rand, lambda float64) int {
	if lambda <= 0 {
		return 0
	}
	if lambda > 30 {
		return max(0, int(math.Round(lambda+math.Sqrt(lambda)*r.NormFloat64())))
	}
	limit, p, k := math.Exp(-lambda), 1.0, 0
	for {
		p *= r.Float64()
		if p <= limit {
			return k
		}
		k++
	}
}

// asciiFold lower-cases a Turkish name into letters an email address allows.
func asciiFold(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case 'ç', 'Ç':
			return 'c'
		case 'ğ', 'Ğ':
			return 'g'
		case 'ı', 'İ', 'I':
			return 'i'
		case 'ö', 'Ö':
			return 'o'
		case 'ş', 'Ş':
			return 's'
		case 'ü', 'Ü':
			return 'u'
		}
		return r | 0x20 // ASCII upper to lower; names hold no other characters
	}, s)
}
