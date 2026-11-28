package seed

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// testNow is a day, as the seed requires.
var testNow = time.Date(2026, time.November, 20, 0, 0, 0, 0, time.UTC)

func opts(customers int, seed int64) Options {
	return Options{Customers: customers, Seed: seed, Now: testNow}
}

// fingerprint hashes everything Generate produces for o, field by field in a
// fixed text form, so two runs can be compared byte for byte.
func fingerprint(o Options) string {
	h := sha256.New()
	for c := range Generate(o) {
		fmt.Fprintf(h, "%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s\n", c.ID, c.FirstName, c.LastName, c.Email, c.Phone,
			c.City, c.District, c.Language, c.BirthDate.Format(time.DateOnly), c.CreatedAt.Format(time.RFC3339Nano), "")
		for _, e := range c.Events {
			fmt.Fprintf(h, "e|%s|%s|%d\n", e.Type, e.OccurredAt.Format(time.RFC3339Nano), e.AmountKurus)
		}
		for _, k := range c.Consents {
			fmt.Fprintf(h, "k|%s|%t|%s|%s\n", k.Channel, k.Granted, k.Source, k.UpdatedAt.Format(time.RFC3339Nano))
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func TestGenerate_IsDeterministic(t *testing.T) {
	a, b := fingerprint(opts(500, 42)), fingerprint(opts(500, 42))

	if a != b {
		t.Fatalf("two runs with the same options differ:\n%s\n%s", a, b)
	}
}

func TestGenerate_SeedAndNowChangeTheData(t *testing.T) {
	base := fingerprint(opts(300, 42))

	if fingerprint(opts(300, 43)) == base {
		t.Error("a different Seed produced the same data")
	}
	later := opts(300, 42)
	later.Now = testNow.AddDate(0, 0, 1)
	if fingerprint(later) == base {
		t.Error("a different Now produced the same data")
	}
}

func TestGenerate_NowIsTruncatedToTheDay(t *testing.T) {
	noon := opts(100, 42)
	noon.Now = testNow.Add(12*time.Hour + 34*time.Minute)

	if fingerprint(noon) != fingerprint(opts(100, 42)) {
		t.Error("the time of day in Now changed the data")
	}
}

func TestGenerate_ZeroValuesMeanTheDefaults(t *testing.T) {
	n := 0
	for range Generate(Options{Now: testNow}) {
		n++
	}
	if n != 5000 {
		t.Errorf("default population = %d, want 5000", n)
	}
	if fingerprint(Options{Customers: 50, Now: testNow}) != fingerprint(opts(50, 42)) {
		t.Error("a zero Seed is not the default 42")
	}
}

func TestGenerate_AnEarlierCustomerDoesNotDependOnHowManyFollow(t *testing.T) {
	// Each customer has its own random stream, so a 100k load starts with
	// exactly the people a 5k load has.
	small, large := slices.Collect(limit(Generate(opts(10, 42)), 10)), slices.Collect(limit(Generate(opts(1000, 42)), 10))

	for i := range small {
		if small[i].ID != large[i].ID || small[i].Email != large[i].Email || len(small[i].Events) != len(large[i].Events) {
			t.Fatalf("customer %d differs between a 10 and a 1000 population", i)
		}
	}
}

func limit[T any](seq func(func(T) bool), n int) func(func(T) bool) {
	return func(yield func(T) bool) {
		i := 0
		seq(func(v T) bool {
			if i >= n {
				return false
			}
			i++
			return yield(v)
		})
	}
}

func TestGenerate_Streams(t *testing.T) {
	// A billion customers would never fit in memory; stopping early must be cheap.
	n := 0
	for range Generate(Options{Customers: 1_000_000_000, Seed: 1, Now: testNow}) {
		if n++; n == 3 {
			break
		}
	}
	if n != 3 {
		t.Fatalf("n = %d", n)
	}
}

func TestNameTables(t *testing.T) {
	if len(firstNames) < 120 || len(lastNames) < 80 {
		t.Fatalf("%d first names and %d surnames, want at least 120 and 80", len(firstNames), len(lastNames))
	}
	for name, list := range map[string][]string{"first names": firstNames, "surnames": lastNames} {
		seen := map[string]bool{}
		for _, n := range list {
			if seen[n] {
				t.Errorf("duplicate %s entry %q", name, n)
			}
			seen[n] = true
			if n != strings.TrimSpace(n) || n == "" {
				t.Errorf("%s entry %q has stray spaces", name, n)
			}
		}
	}

	longest := 0
	var holders []string
	for _, n := range firstNames {
		switch l := utf8.RuneCountInString(n); {
		case l > longest:
			longest, holders = l, []string{n}
		case l == longest:
			holders = append(holders, n)
		}
	}
	// C1 is checked against the longest real first name; Gülşahnur is the
	// worst case the demo is built around.
	if longest != 9 || !slices.Equal(holders, []string{"Gülşahnur"}) {
		t.Errorf("longest first name is %d characters held by %v, want only Gülşahnur at 9", longest, holders)
	}
}

func TestCityTable(t *testing.T) {
	total := 0
	for _, c := range cities {
		total += c.weight
	}
	if total != 1000 {
		t.Errorf("city weights sum to %d, want 1000", total)
	}
	if len(cities) < 17 {
		t.Errorf("%d cities, want İstanbul, Ankara, İzmir and about 15 more", len(cities))
	}
	for _, c := range cities {
		if (c.name == "İstanbul" || c.name == "Ankara") && len(c.districts) == 0 {
			t.Errorf("%s has no districts", c.name)
		}
	}
}

var (
	emailRe = regexp.MustCompile(`^[a-z]+\.[a-z]+[0-9]+@example\.(com|org)$`)
	phoneRe = regexp.MustCompile(`^\+90555[0-9]{7}$`)
)

func TestGenerate_Population(t *testing.T) {
	o := opts(5000, 42)
	var all []Customer
	for c := range Generate(o) {
		all = append(all, c)
	}
	if len(all) != 5000 {
		t.Fatalf("got %d customers", len(all))
	}

	ids, emails, phones := map[any]bool{}, map[string]bool{}, map[string]bool{}
	byCity := map[string]int{}
	var english, smsGranted, emailGranted, withEvents int
	longest := 0
	for _, c := range all {
		if ids[c.ID] || emails[c.Email] || phones[c.Phone] {
			t.Fatalf("duplicate id, email or phone for %s %s", c.FirstName, c.LastName)
		}
		ids[c.ID], emails[c.Email], phones[c.Phone] = true, true, true

		if !emailRe.MatchString(c.Email) {
			t.Fatalf("email %q is not first.last<n>@example.com|org, ASCII only", c.Email)
		}
		if !phoneRe.MatchString(c.Phone) {
			t.Fatalf("phone %q is not +90555 plus 7 digits", c.Phone)
		}
		if c.BirthDate.Year() < 1960 || c.BirthDate.Year() > 2006 {
			t.Fatalf("birth date %v outside 1960..2006", c.BirthDate)
		}
		if c.CreatedAt.After(o.Now) || c.CreatedAt.Before(o.Now.AddDate(-4, 0, 0)) {
			t.Fatalf("created_at %v is not in the past few years", c.CreatedAt)
		}
		if (c.City == "İstanbul" || c.City == "Ankara") != (c.District != "") {
			t.Fatalf("%s has district %q: only İstanbul and Ankara get districts", c.City, c.District)
		}
		if c.Language != "tr" && c.Language != "en" {
			t.Fatalf("language %q", c.Language)
		}
		byCity[c.City]++
		if c.Language == "en" {
			english++
		}
		longest = max(longest, utf8.RuneCountInString(c.FirstName))

		if len(c.Consents) != 2 || c.Consents[0].Channel != "sms" || c.Consents[1].Channel != "email" {
			t.Fatalf("consents = %+v, want one sms and one email row", c.Consents)
		}
		for _, k := range c.Consents {
			if !slices.Contains([]string{"signup", "iys", "preference_center", "api"}, k.Source) {
				t.Fatalf("consent source %q", k.Source)
			}
			if k.UpdatedAt.Before(c.CreatedAt) || k.UpdatedAt.After(o.Now) {
				t.Fatalf("consent updated_at %v outside [created_at, now]", k.UpdatedAt)
			}
		}
		if c.Consents[0].Granted {
			smsGranted++
		}
		if c.Consents[1].Granted {
			emailGranted++
		}

		if len(c.Events) > 0 {
			withEvents++
		}
		var prev time.Time
		for _, e := range c.Events {
			if e.OccurredAt.Before(o.Now.AddDate(0, 0, -90)) || !e.OccurredAt.Before(o.Now) || e.OccurredAt.Before(c.CreatedAt) {
				t.Fatalf("event at %v outside [max(now-90d, created_at), now)", e.OccurredAt)
			}
			if e.OccurredAt.Before(prev) {
				t.Fatal("events are not in time order")
			}
			prev = e.OccurredAt
			switch e.Type {
			case "purchase":
				if e.AmountKurus < 5000 || e.AmountKurus > 500000 {
					t.Fatalf("purchase of %d kuruş outside 50..5000 TRY", e.AmountKurus)
				}
			case "cart_add", "product_view":
				if e.AmountKurus != 0 {
					t.Fatalf("%s carries an amount", e.Type)
				}
			default:
				t.Fatalf("event type %q", e.Type)
			}
		}
	}

	share := func(n int) float64 { return float64(n) / float64(len(all)) }
	within := func(name string, got, lo, hi float64) {
		t.Helper()
		if got < lo || got > hi {
			t.Errorf("%s = %.3f, want within [%.2f, %.2f]", name, got, lo, hi)
		}
	}
	within("İstanbul share", share(byCity["İstanbul"]), 0.33, 0.37)
	within("Ankara share", share(byCity["Ankara"]), 0.10, 0.14)
	within("İzmir share", share(byCity["İzmir"]), 0.07, 0.11)
	within("English share", share(english), 0.08, 0.12)
	within("SMS consent", share(smsGranted), 0.78, 0.82)
	within("email consent", share(emailGranted), 0.68, 0.72)
	within("customers with events", share(withEvents), 0.95, 1.0)
	if len(byCity) < 17 {
		t.Errorf("%d cities in use, want at least 17", len(byCity))
	}
	if longest != 9 {
		t.Errorf("longest generated first name has %d characters, want 9 (Gülşahnur)", longest)
	}
}

func TestGenerate_ConsentIsCorrelatedAcrossChannels(t *testing.T) {
	var both, smsOnly, emailOnly, neither float64
	for c := range Generate(opts(5000, 7)) {
		switch s, e := c.Consents[0].Granted, c.Consents[1].Granted; {
		case s && e:
			both++
		case s:
			smsOnly++
		case e:
			emailOnly++
		default:
			neither++
		}
	}
	n := both + smsOnly + emailOnly + neither
	if n == 0 {
		t.Fatal("no customers generated")
	}
	pSMS, pEmail := (both+smsOnly)/n, (both+emailOnly)/n
	// Independent channels would give pSMS*pEmail overlap; correlation means more.
	if overlap := both / n; overlap < pSMS*pEmail+0.03 {
		t.Errorf("both = %.3f, independence would give %.3f: the channels are not correlated", overlap, pSMS*pEmail)
	}
}

func TestGenerate_PhoneAndEmailsAreFictional(t *testing.T) {
	for c := range limit(Generate(opts(2000, 3)), 2000) {
		if !strings.HasSuffix(c.Email, "@example.com") && !strings.HasSuffix(c.Email, "@example.org") {
			t.Fatalf("%q is not on a reserved domain", c.Email)
		}
	}
}

func TestOptionsValidate(t *testing.T) {
	tests := []struct {
		name string
		o    Options
		ok   bool
	}{
		{"defaults with a clock", Options{Now: testNow}, true},
		{"explicit", opts(100, 5), true},
		{"no clock", Options{Customers: 10}, false},
		{"negative customers", Options{Customers: -1, Now: testNow}, false},
		{"more than the phone range holds", Options{Customers: 10_000_001, Now: testNow}, false},
	}
	for _, tc := range tests {
		if err := tc.o.Validate(); (err == nil) != tc.ok {
			t.Errorf("%s: Validate() = %v, want ok=%v", tc.name, err, tc.ok)
		}
	}
}

func TestCaseRule(t *testing.T) {
	r := ExampleRule()

	if len(r.Conditions) != 3 || r.Conditions[0].Values[0] != "İstanbul" ||
		r.Conditions[1].Event != "cart_add" || r.Conditions[2].Event != "purchase" {
		t.Errorf("ExampleRule = %+v", r)
	}
}
