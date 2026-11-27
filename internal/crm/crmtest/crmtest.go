// Package crmtest builds small, hand-made CRM datasets in a throwaway
// database, so segment and store tests can assert on exactly which customers a
// query returns. It is for tests only; nothing outside _test files imports it.
package crmtest

import (
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arda-canli/campaign-composer/internal/crm"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres/pgtest"
)

// Now returns the fixed "current time" the hand-built datasets are written
// against, so a test never depends on the wall clock.
func Now() time.Time { return time.Date(2026, time.November, 20, 12, 0, 0, 0, time.UTC) }

// Event is one row of customer_events. Amount is TRY and only meaningful on
// purchases.
type Event struct {
	Type   string
	At     time.Time
	Amount float64
}

// Customer describes one customer to insert. Only Key is required; every
// other field has a plain default.
type Customer struct {
	// Key names the customer in the test. The ID, email and phone derive from
	// it, so a test can find "alice" again with [ID].
	Key string
	// First defaults to Key, Last to "Test", City to "İstanbul", Language to
	// "tr" and Birth ("2006-01-02") to 1990-01-01.
	First, Last, City, District, Language, Birth string
	// Phone and Email override the ones derived from Key. Bulk inserts set
	// them from a counter, because the derived phone can collide at scale.
	Phone, Email string
	Events       []Event
	// Consents maps a channel to whether it is granted; a channel that is
	// absent has no consent row at all.
	Consents map[string]bool
}

// NewPool returns a pool on a fresh crm database with the schema applied.
func NewPool(t testing.TB) *pgxpool.Pool {
	t.Helper()
	_, pool := pgtest.New(t)
	if err := postgres.Migrate(t.Context(), pool, crm.MigrationsFS, crm.MigrationsDir); err != nil {
		t.Fatalf("crmtest: migrate: %v", err)
	}
	return pool
}

// ID returns the customer ID that [Add] gives the customer named key.
func ID(key string) uuid.UUID { return uuid.NewSHA1(uuid.NameSpaceOID, []byte(key)) }

// Add inserts one customer with its events and consents and returns its ID.
func Add(t testing.TB, pool *pgxpool.Pool, c Customer) uuid.UUID {
	t.Helper()
	return AddMany(t, pool, c)[0]
}

// AddMany inserts several customers in one round trip.
func AddMany(t testing.TB, pool *pgxpool.Pool, customers ...Customer) []uuid.UUID {
	t.Helper()
	var batch pgx.Batch
	ids := make([]uuid.UUID, len(customers))
	for i, c := range customers {
		ids[i] = queue(t, &batch, c)
	}
	res := pool.SendBatch(t.Context(), &batch)
	defer func() { _ = res.Close() }()
	for range batch.Len() {
		if _, err := res.Exec(); err != nil {
			t.Fatalf("crmtest: insert: %v", err)
		}
	}
	return ids
}

// Bulk inserts n customers built by build, with unique keys, emails and
// phones taken from the index, and returns their IDs in index order.
func Bulk(t testing.TB, pool *pgxpool.Pool, n int, build func(i int) Customer) []uuid.UUID {
	t.Helper()
	ids := make([]uuid.UUID, 0, n)
	const chunk = 500
	for start := 0; start < n; start += chunk {
		cs := make([]Customer, 0, chunk)
		for i := start; i < min(start+chunk, n); i++ {
			c := build(i)
			c.Key = fmt.Sprintf("bulk-%06d", i)
			c.Email = fmt.Sprintf("bulk%06d@example.com", i)
			c.Phone = fmt.Sprintf("+90555%07d", i)
			cs = append(cs, c)
		}
		ids = append(ids, AddMany(t, pool, cs...)...)
	}
	return ids
}

func queue(t testing.TB, b *pgx.Batch, c Customer) uuid.UUID {
	t.Helper()
	if c.Key == "" {
		t.Fatal("crmtest: Customer.Key is required")
	}
	id := ID(c.Key)
	birth, err := time.Parse(time.DateOnly, orDefault(c.Birth, "1990-01-01"))
	if err != nil {
		t.Fatalf("crmtest: bad Birth %q: %v", c.Birth, err)
	}
	email := orDefault(c.Email, strings.ToLower(c.Key)+"@example.com")
	phone := orDefault(c.Phone, derivedPhone(c.Key))
	var district *string
	if c.District != "" {
		district = &c.District
	}
	b.Queue(`INSERT INTO customers (id, first_name, last_name, email, phone, city, district, language, birth_date, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		id, orDefault(c.First, c.Key), orDefault(c.Last, "Test"), email, phone,
		orDefault(c.City, "İstanbul"), district, orDefault(c.Language, "tr"), birth, Now().AddDate(-1, 0, 0))
	for _, e := range c.Events {
		var amount *string
		if e.Type == "purchase" {
			s := strconv.FormatFloat(e.Amount, 'f', 2, 64)
			amount = &s
		}
		b.Queue(`INSERT INTO customer_events (customer_id, type, occurred_at, amount) VALUES ($1, $2, $3, $4::numeric)`,
			id, e.Type, e.At, amount)
	}
	for channel, granted := range c.Consents {
		b.Queue(`INSERT INTO consents (customer_id, channel, granted, source, updated_at) VALUES ($1, $2, $3, 'iys', $4)`,
			id, channel, granted, Now())
	}
	return id
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// Phone returns the phone number [Add] gives the customer named key, unless
// the Customer sets its own.
func Phone(key string) string { return derivedPhone(key) }

// derivedPhone maps a key to a fictional +90555 number. Seven digits leave
// room for a handful of hand-built customers without a collision.
func derivedPhone(key string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return fmt.Sprintf("+90555%07d", h.Sum32()%10_000_000)
}

// ago returns the instant d before [Now].
func ago(d time.Duration) time.Time { return Now().Add(-d) }

// Days is n whole days as a duration, for building event times.
func Days(n int) time.Duration { return time.Duration(n) * 24 * time.Hour }

// Standard is the eleven-customer dataset the semantics tests are written
// against, relative to [Now] (2026-11-20 12:00 UTC). Every customer exists to
// sit on one side of a boundary:
//
//	key    city      lang  born        age  events                                       consents
//	ayse   İstanbul  tr    1996-11-20  30*  cart_add 10d, product_view 3d                sms, email
//	bora   İstanbul  tr    1996-11-21  29†  cart_add exactly 30d, purchase 30d+1s (150)  sms
//	cem    Ankara    tr    1990-06-15  36   product_view 1d 2d 3d, cart_add 5d,          email
//	                                        purchase 5d (500), 20d (250.50)
//	deniz  İzmir     en    2010-01-01  16   none                                         none
//	ece    İstanbul  tr    1996-11-19  30   purchase 40d (1000), cart_add 2d             sms
//	fatih  Ankara    tr    1960-01-01  66   purchase 10d (400), 25d (600), cart_add 100d sms, email
//	gul    İstanbul  tr    2000-02-29  26   cart_add 40d, purchase 10d (99.90)           sms, email
//	hakan  Bursa     tr    1985-11-20  41*  none                                         sms and email, both declined
//	ilker  İstanbul  en    1995-12-31  30   cart_add 29d and 31d, product_view 6d        sms, email
//	jale   Ankara    en    2006-11-20  20*  cart_add 1d, purchase 1d (5000)              sms
//	kemal  Konya     tr    1980-01-01  46   purchase 3d (0.10) and 4d (0.20)             none
//
// * the birthday is today; † it is tomorrow. "Nd" means N days before Now.
//
// First names are set where a test needs a long one: cem is "Gülşahnur" (9,
// email only), jale "Muhammed" (8, SMS only) and the unconsented deniz
// "Abdurrahman" (11), who must never count towards a maximum.
func Standard() []Customer {
	ev := func(typ string, d time.Duration) Event { return Event{Type: typ, At: ago(d)} }
	buy := func(d time.Duration, amount float64) Event {
		return Event{Type: "purchase", At: ago(d), Amount: amount}
	}
	both := map[string]bool{"sms": true, "email": true}

	return []Customer{
		{Key: "ayse", First: "Ayşe", Birth: "1996-11-20",
			Events:   []Event{ev("cart_add", Days(10)), ev("product_view", Days(3))},
			Consents: both},
		{Key: "bora", First: "Bora", Birth: "1996-11-21",
			Events:   []Event{ev("cart_add", Days(30)), buy(Days(30)+time.Second, 150)},
			Consents: map[string]bool{"sms": true}},
		{Key: "cem", First: "Gülşahnur", City: "Ankara", Birth: "1990-06-15",
			Events: []Event{ev("product_view", Days(1)), ev("product_view", Days(2)), ev("product_view", Days(3)),
				ev("cart_add", Days(5)), buy(Days(5), 500), buy(Days(20), 250.50)},
			Consents: map[string]bool{"email": true}},
		{Key: "deniz", First: "Abdurrahman", City: "İzmir", Language: "en", Birth: "2010-01-01"},
		{Key: "ece", First: "Ece", Birth: "1996-11-19",
			Events:   []Event{buy(Days(40), 1000), ev("cart_add", Days(2))},
			Consents: map[string]bool{"sms": true}},
		{Key: "fatih", First: "Fatih", City: "Ankara", Birth: "1960-01-01",
			Events:   []Event{buy(Days(10), 400), buy(Days(25), 600), ev("cart_add", Days(100))},
			Consents: both},
		{Key: "gul", First: "Gül", Birth: "2000-02-29",
			Events:   []Event{ev("cart_add", Days(40)), buy(Days(10), 99.90)},
			Consents: both},
		{Key: "hakan", First: "Hakan", City: "Bursa", Birth: "1985-11-20",
			Consents: map[string]bool{"sms": false, "email": false}},
		{Key: "ilker", First: "İlker", Language: "en", Birth: "1995-12-31",
			Events:   []Event{ev("cart_add", Days(29)), ev("cart_add", Days(31)), ev("product_view", Days(6))},
			Consents: both},
		{Key: "jale", First: "Muhammed", City: "Ankara", Language: "en", Birth: "2006-11-20",
			Events:   []Event{ev("cart_add", Days(1)), buy(Days(1), 5000)},
			Consents: map[string]bool{"sms": true}},
		{Key: "kemal", First: "Kemal", City: "Konya", Birth: "1980-01-01",
			Events: []Event{buy(Days(3), 0.10), buy(Days(4), 0.20)}},
	}
}

// KeyOf recovers a [Standard] customer's key from its email, which is how the
// semantics tests turn query results back into readable names.
func KeyOf(email string) string { return strings.TrimSuffix(email, "@example.com") }
