package store_test

import (
	"bytes"
	"crypto/md5" //nolint:gosec // md5 is what the SQL orders by; the test pins that formula, it is not a security use
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arda-canli/campaign-composer/internal/crm/crmtest"
	"github.com/arda-canli/campaign-composer/internal/crm/segmentsql"
	"github.com/arda-canli/campaign-composer/internal/crm/store"
	"github.com/arda-canli/campaign-composer/internal/platform/logging"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

func ptr[T any](v T) *T { return &v }

func rule(cs ...segment.Condition) segment.Rule { return segment.Rule{Conditions: cs} }

func city(names ...string) segment.Condition {
	return segment.Condition{Type: segment.TypeAttribute, Field: "city", Op: segment.OpIn, Values: names}
}

func event(name, op string, days int) segment.Condition {
	return segment.Condition{Type: segment.TypeEvent, Event: name, Op: op, Days: ptr(days)}
}

// exampleRule is the brief from the spec: İstanbul, cart_add and no purchase in 30 days.
func exampleRule() segment.Rule {
	return rule(city("İstanbul"),
		event("cart_add", segment.OpOccurredWithinDays, 30),
		event("purchase", segment.OpNotOccurredWithinDays, 30))
}

// standard returns a store over the eleven-customer dataset (see crmtest.Standard).
func standard(t *testing.T) (*store.Store, *pgxpool.Pool) {
	t.Helper()
	pool := crmtest.NewPool(t)
	crmtest.AddMany(t, pool, crmtest.Standard()...)
	return store.New(pool), pool
}

func TestCount(t *testing.T) {
	s, _ := standard(t)
	now := crmtest.Now()

	tests := []struct {
		name string
		rule segment.Rule
		want store.AudienceCount
	}{
		{
			// Everyone: 7 consented to SMS, 5 to email, 4 to both. The longest
			// first name among them is "Muhammed" (8) for SMS and "Gülşahnur"
			// (9) for email; deniz's "Abdurrahman" (11) has no consent and must
			// not count. Of the SMS people Ayşe and İlker have a letter outside
			// GSM-7; of the email people Ayşe, Gülşahnur and İlker do (Gül's ü
			// is GSM-7).
			name: "all customers",
			rule: rule(segment.Condition{Type: segment.TypeSpend, Op: segment.OpGTE, Amount: ptr(0.0), Days: ptr(30)}),
			want: counts(11, 7, 5, 4, 8, 9, 2, 3),
		},
		{"istanbul", rule(city("İstanbul")), counts(5, 5, 3, 3, 5, 5, 2, 2)},
		{"the example rule", exampleRule(), counts(4, 4, 2, 2, 5, 5, 2, 2)},
		{"nobody", rule(city("Mars")), counts(0, 0, 0, 0, 0, 0, 0, 0)},
		{"nobody consented", rule(city("Bursa")), counts(1, 0, 0, 0, 0, 0, 0, 0)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.Count(t.Context(), tc.rule, now)
			if err != nil {
				t.Fatalf("Count: %v", err)
			}
			if diff := cmp.Diff(tc.want, got, cmpopts.IgnoreFields(store.AudienceCount{}, "Languages")); diff != "" {
				t.Errorf("(-want +got):\n%s", diff)
			}
		})
	}
}

func counts(total, sms, email, both, smsLen, emailLen, smsNonGSM, emailNonGSM int) store.AudienceCount {
	c := store.AudienceCount{Total: total, SMS: sms, Email: email, Both: both}
	c.MaxFirstNameLen.SMS, c.MaxFirstNameLen.Email = smsLen, emailLen
	c.NonGSMNames.SMS, c.NonGSMNames.Email = smsNonGSM, emailNonGSM
	return c
}

// How many of the consented people have a first name that forces an SMS into
// UCS-2. The names cover every case that tells the CRM's answer from a guess:
// the Turkish letters outside GSM-7 (ş ğ ı İ ç), the ones inside it (Ç Ö Ü ö ü),
// an extension character, a name written decomposed (which NFC turns into a
// GSM-7 letter in one case and a non-GSM one in the other) and a character
// outside the BMP. A person who declined both channels does not count however
// their name is spelt.
func TestCount_NonGSMNames(t *testing.T) {
	pool := crmtest.NewPool(t)
	both := map[string]bool{"sms": true, "email": true}
	smsOnly, emailOnly := map[string]bool{"sms": true}, map[string]bool{"email": true}
	crmtest.AddMany(t, pool,
		crmtest.Customer{Key: "a", First: "Şule", Consents: both},
		crmtest.Customer{Key: "b", First: "Buğra", Consents: smsOnly},
		crmtest.Customer{Key: "c", First: "Kızıl", Consents: emailOnly},
		crmtest.Customer{Key: "d", First: "İpek", Consents: both},
		crmtest.Customer{Key: "e", First: "Seçil", Consents: smsOnly},
		crmtest.Customer{Key: "f", First: "Çetin", Consents: both},
		crmtest.Customer{Key: "g", First: "Özge", Consents: smsOnly},
		crmtest.Customer{Key: "h", First: "Gökhan", Consents: emailOnly},
		crmtest.Customer{Key: "i", First: "Ümit", Consents: both},
		crmtest.Customer{Key: "j", First: "Ali€", Consents: smsOnly},
		crmtest.Customer{Key: "k", First: "Gu\u0308l", Consents: emailOnly}, // u + diaeresis: ü after NFC
		crmtest.Customer{Key: "l", First: "S\u0327ule", Consents: smsOnly},  // S + cedilla: Ş after NFC
		crmtest.Customer{Key: "m", First: "Çağrı", Consents: map[string]bool{"sms": false, "email": false}},
		crmtest.Customer{Key: "n", First: "Ay\U0001F600", Consents: emailOnly},
		crmtest.Customer{Key: "o", First: "Gül", Consents: both},
		crmtest.Customer{Key: "p", First: "Şener"}, // no consent row at all
	)
	s := store.New(pool)

	got, err := s.Count(t.Context(), rule(city("İstanbul")), crmtest.Now())

	if err != nil {
		t.Fatalf("Count: %v", err)
	}
	// SMS: a b d e f g i j l o, of which a b d e l have such a name.
	// Email: a c d f h i k n o, of which a c d n do.
	if got.Total != 16 || got.SMS != 10 || got.Email != 9 {
		t.Fatalf("total, sms, email = %d, %d, %d; want 16, 10, 9: the fixture changed", got.Total, got.SMS, got.Email)
	}
	if got.NonGSMNames.SMS != 5 || got.NonGSMNames.Email != 4 {
		t.Errorf("non-GSM names sms, email = %d, %d; want 5, 4", got.NonGSMNames.SMS, got.NonGSMNames.Email)
	}
}

// The standard customers hold every consent combination: ayse, fatih, gul and
// ilker both channels; bora, ece and jale SMS only; cem email only; deniz,
// hakan and kemal neither. The audience's overlap is therefore 4, while the
// "lower bound" max(0, sms + email - total) a client could work out is 1: the
// people with neither consent make the two differ, which is why the CRM counts
// the overlap itself.
func TestCount_BothIsTheTrueOverlapNotTheBound(t *testing.T) {
	s, _ := standard(t)
	everyone := rule(segment.Condition{Type: segment.TypeSpend, Op: segment.OpGTE, Amount: ptr(0.0), Days: ptr(30)})

	got, err := s.Count(t.Context(), everyone, crmtest.Now())
	if err != nil {
		t.Fatalf("Count: %v", err)
	}

	bound := max(0, got.SMS+got.Email-got.Total)
	if got.Total != 11 || got.SMS != 7 || got.Email != 5 || got.Both != 4 {
		t.Errorf("total, sms, email, both = %d, %d, %d, %d; want 11, 7, 5, 4", got.Total, got.SMS, got.Email, got.Both)
	}
	if got.Both == bound {
		t.Errorf("both = %d equals the bound %d: the fixture no longer shows that the bound is wrong", got.Both, bound)
	}
	// The four combinations add up to the audience, which is what makes the
	// legend exact.
	smsOnly, emailOnly, neither := got.SMS-got.Both, got.Email-got.Both, got.Total-got.SMS-got.Email+got.Both
	if smsOnly != 3 || emailOnly != 1 || neither != 3 || got.Both+smsOnly+emailOnly+neither != got.Total {
		t.Errorf("sms only, email only, neither = %d, %d, %d; want 3, 1, 3 summing with both to the total", smsOnly, emailOnly, neither)
	}
}

func TestCount_RejectsAnUncompilableRule(t *testing.T) {
	s, _ := standard(t)

	_, err := s.Count(t.Context(), rule(city()), crmtest.Now())

	if !errors.Is(err, segmentsql.ErrInvalidRule) {
		t.Fatalf("err = %v, want it to wrap segmentsql.ErrInvalidRule", err)
	}
}

// byMD5 is the order Sample promises: md5 of the id's text followed by the seed.
func byMD5(seed string, ids ...uuid.UUID) []uuid.UUID {
	key := func(id uuid.UUID) string {
		sum := md5.Sum([]byte(id.String() + seed)) //nolint:gosec // see the import
		return hex.EncodeToString(sum[:])
	}
	out := slices.Clone(ids)
	slices.SortFunc(out, func(a, b uuid.UUID) int {
		if c := compareStrings(key(a), key(b)); c != 0 {
			return c
		}
		return bytes.Compare(a[:], b[:])
	})
	return out
}

func compareStrings(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func sampleIDs(cs []store.SampleCustomer) []uuid.UUID {
	ids := make([]uuid.UUID, len(cs))
	for i, c := range cs {
		ids[i] = c.ID
	}
	return ids
}

func TestSample_IsDeterministicPerSeed(t *testing.T) {
	s, _ := standard(t)
	istanbul := []uuid.UUID{crmtest.ID("ayse"), crmtest.ID("bora"), crmtest.ID("ece"), crmtest.ID("gul"), crmtest.ID("ilker")}

	orders := map[string]bool{}
	for _, seed := range []string{"a", "b", "c", "d", "e", "f"} {
		first, err := s.Sample(t.Context(), rule(city("İstanbul")), crmtest.Now(), 3, seed)
		if err != nil {
			t.Fatalf("Sample: %v", err)
		}
		again, err := s.Sample(t.Context(), rule(city("İstanbul")), crmtest.Now(), 3, seed)
		if err != nil {
			t.Fatal(err)
		}

		if diff := cmp.Diff(sampleIDs(first), sampleIDs(again)); diff != "" {
			t.Errorf("seed %q gave two different samples (-first +again):\n%s", seed, diff)
		}
		want := byMD5(seed, istanbul...)[:3]
		if diff := cmp.Diff(want, sampleIDs(first)); diff != "" {
			t.Errorf("seed %q order is not md5(id || seed) (-want +got):\n%s", seed, diff)
		}
		orders[uuidsKey(sampleIDs(first))] = true
	}
	if len(orders) < 2 {
		t.Error("six seeds all produced the same sample; the seed has no effect")
	}
}

func uuidsKey(ids []uuid.UUID) string {
	var b bytes.Buffer
	for _, id := range ids {
		b.WriteString(id.String())
	}
	return b.String()
}

func TestSample_MasksAndDescribes(t *testing.T) {
	s, _ := standard(t)
	now := crmtest.Now()

	got, err := s.Sample(t.Context(), rule(city("İstanbul")), now, 10, "seed")
	if err != nil {
		t.Fatalf("Sample: %v", err)
	}

	byID := map[uuid.UUID]store.SampleCustomer{}
	for _, c := range got {
		byID[c.ID] = c
	}
	if len(byID) != 5 {
		t.Fatalf("got %d customers, want 5", len(byID))
	}

	ayse := byID[crmtest.ID("ayse")]
	cartAdd := now.Add(-crmtest.Days(10))
	if ayse.FirstName != "Ayşe" || ayse.LastInitial != "T" || ayse.City != "İstanbul" || ayse.District != "" {
		t.Errorf("ayse = %+v", ayse)
	}
	if ayse.Email != "a***@example.com" {
		t.Errorf("email %q is not masked", ayse.Email)
	}
	if want := logging.MaskPhone(crmtest.Phone("ayse")); ayse.Phone != want {
		t.Errorf("phone = %q, want %q", ayse.Phone, want)
	}
	if !ayse.SMSConsent || !ayse.EmailConsent {
		t.Errorf("ayse consents = %v/%v, want both", ayse.SMSConsent, ayse.EmailConsent)
	}
	if ayse.LastCartAdd == nil || !ayse.LastCartAdd.Equal(cartAdd) || ayse.LastPurchase != nil {
		t.Errorf("ayse last events = %v / %v", ayse.LastCartAdd, ayse.LastPurchase)
	}

	if ayse.Language != "tr" {
		t.Errorf("ayse.Language = %q, want tr", ayse.Language)
	}
	if got := byID[crmtest.ID("ilker")].Language; got != "en" {
		t.Errorf("ilker.Language = %q, want en", got)
	}

	// The latest of several events wins: ilker added to the cart 29 and 31 days ago.
	ilker := byID[crmtest.ID("ilker")]
	if ilker.LastCartAdd == nil || !ilker.LastCartAdd.Equal(now.Add(-crmtest.Days(29))) {
		t.Errorf("ilker.LastCartAdd = %v, want 29 days ago", ilker.LastCartAdd)
	}
	gul := byID[crmtest.ID("gul")]
	if gul.LastPurchase == nil || !gul.LastPurchase.Equal(now.Add(-crmtest.Days(10))) {
		t.Errorf("gul.LastPurchase = %v, want 10 days ago", gul.LastPurchase)
	}
	// bora consented to SMS only.
	if bora := byID[crmtest.ID("bora")]; !bora.SMSConsent || bora.EmailConsent {
		t.Errorf("bora consents = %v/%v, want SMS only", bora.SMSConsent, bora.EmailConsent)
	}

	for _, c := range got {
		if !strings.Contains(c.Email, "***@") || !strings.Contains(c.Phone, "*") {
			t.Errorf("customer %v is not masked: email %q, phone %q", c.ID, c.Email, c.Phone)
		}
	}
}

func TestSample_EnforcesTheLimitBounds(t *testing.T) {
	s, _ := standard(t)

	for _, limit := range []int{-1, 0, 11, 1000} {
		if _, err := s.Sample(t.Context(), rule(city("İstanbul")), crmtest.Now(), limit, "s"); !errors.Is(err, store.ErrInvalidArgument) {
			t.Errorf("limit %d: err = %v, want ErrInvalidArgument", limit, err)
		}
	}
	for _, limit := range []int{1, 10} {
		if _, err := s.Sample(t.Context(), rule(city("İstanbul")), crmtest.Now(), limit, "s"); err != nil {
			t.Errorf("limit %d: %v", limit, err)
		}
	}
}

func TestSample_NeverReturnsMoreThanTheAudience(t *testing.T) {
	s, _ := standard(t)

	got, err := s.Sample(t.Context(), rule(city("Bursa")), crmtest.Now(), 10, "s")
	if err != nil || len(got) != 1 {
		t.Fatalf("got %d customers, err %v; want exactly hakan", len(got), err)
	}
}

func TestFindCustomers(t *testing.T) {
	pool := crmtest.NewPool(t)
	crmtest.AddMany(t, pool, crmtest.Standard()...)
	crmtest.AddMany(t, pool,
		crmtest.Customer{Key: "alice", First: "Alice", Last: "Yılmaz"},
		crmtest.Customer{Key: "al_ice", First: "Al_ice", Last: "100%"},
		crmtest.Customer{Key: "sule", First: "Şule", Last: "Çelik"},
		crmtest.Customer{Key: "isil", First: "Işıl", Last: "İnan"},
		crmtest.Customer{Key: "ali", First: "Ali", Last: "Çakır"},
	)
	s := store.New(pool)

	tests := []struct {
		name  string
		query string
		limit int
		want  []string // keys, in result order
	}{
		{"exact email", "ayse@example.com", 5, []string{"ayse"}},
		{"email is case-insensitive", "  AYSE@Example.com ", 5, []string{"ayse"}},
		{"unknown email", "nobody@example.com", 5, nil},
		{"an email is never a name prefix", "ayse@", 5, nil},
		{"exact E.164 phone", crmtest.Phone("cem"), 5, []string{"cem"}},
		{"phone with spaces and dashes", spaced(crmtest.Phone("cem")), 5, []string{"cem"}},
		{"phone without the plus", crmtest.Phone("cem")[1:], 5, []string{"cem"}},
		{"phone in national format", "0" + crmtest.Phone("cem")[3:], 5, []string{"cem"}},
		{"unknown phone", "+905559999999", 5, nil},
		{"first-name prefix", "Ayş", 5, []string{"ayse"}},
		{"prefix is case-insensitive", "AYŞ", 5, []string{"ayse"}},
		{"turkish capitals fold", "şule", 5, []string{"sule"}},
		{"turkish lower to capital", "ÇELİK", 5, []string{"sule"}},
		{"dotless and dotted i are one letter", "ışıl", 5, []string{"isil"}},
		{"capital I folds like the others", "IŞIL", 5, []string{"isil"}},
		{"s and ş stay apart", "isil", 5, nil},
		{"İ finds its lower-case spelling", "ilker", 5, []string{"ilker"}},
		{"last-name prefix", "Yılm", 5, []string{"alice"}},
		{"first and last name", "Alice Yılmaz", 5, []string{"alice"}},
		{"first name does not match another's last name", "Alice Çelik", 5, nil},
		{"one token matches either name", "Çakır", 5, []string{"ali"}},
		// Ordered by last name in byte order: "100%" < "Yılmaz" < "Çakır".
		{"prefix hits several, ordered by last name", "Al", 5, []string{"al_ice", "alice", "ali"}},
		{"limit applies", "Al", 2, []string{"al_ice", "alice"}},
		// "_" and "%" are literal characters, not LIKE wildcards.
		{"underscore is literal", "Al_", 5, []string{"al_ice"}},
		{"percent alone matches nothing", "%", 5, nil},
		{"percent is literal", "100%", 5, []string{"al_ice"}},
		{"backslash is literal", `\`, 5, nil},
		{"no match", "Zzzz", 5, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.FindCustomers(t.Context(), tc.query, tc.limit)
			if err != nil {
				t.Fatalf("FindCustomers(%q): %v", tc.query, err)
			}

			keys := make([]string, len(got))
			for i, c := range got {
				keys[i] = keyOfID(t, c.ID, "ayse", "cem", "alice", "al_ice", "sule", "isil", "ali", "ilker")
			}
			if diff := cmp.Diff(tc.want, keys, cmpEmpty); diff != "" {
				t.Errorf("(-want +got):\n%s", diff)
			}
			for _, c := range got {
				if !strings.Contains(c.Email, "***@") || !strings.Contains(c.Phone, "*") {
					t.Errorf("result is not masked: %+v", c)
				}
			}
		})
	}
}

func TestFindCustomers_RejectsBadArguments(t *testing.T) {
	s, _ := standard(t)

	tests := []struct {
		name  string
		query string
		limit int
	}{
		{"empty query", "", 5},
		{"blank query", "   ", 5},
		{"limit zero", "ayse", 0},
		{"limit above five", "ayse", 6},
		{"negative limit", "ayse", -1},
		{"query with a NUL byte", "ay\x00se", 5},
		{"query too long", strings.Repeat("a", 101), 5},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := s.FindCustomers(t.Context(), tc.query, tc.limit); !errors.Is(err, store.ErrInvalidArgument) {
				t.Errorf("err = %v, want ErrInvalidArgument", err)
			}
		})
	}
}

var cmpEmpty = cmpopts.EquateEmpty()

func spaced(phone string) string { return phone[:3] + " " + phone[3:6] + "-" + phone[6:] }

// keyOfID names a customer by the first key that hashes to its ID.
func keyOfID(t *testing.T, id uuid.UUID, keys ...string) string {
	t.Helper()
	for _, k := range keys {
		if crmtest.ID(k) == id {
			return k
		}
	}
	t.Fatalf("unexpected customer %v", id)
	return ""
}

func TestExport_PagesThroughConsentedRecipientsOnce(t *testing.T) {
	pool := crmtest.NewPool(t)
	// 3,000 customers: 2,500 in İstanbul with SMS consent (the audience),
	// 250 in İstanbul who declined, and 250 consented ones in Ankara.
	ids := crmtest.Bulk(t, pool, 3000, func(i int) crmtest.Customer {
		c := crmtest.Customer{City: "İstanbul", First: "Ayşe", Language: "tr", Consents: map[string]bool{"sms": true, "email": false}}
		switch {
		case i >= 2750:
			c.City = "Ankara"
		case i >= 2500:
			c.Consents["sms"] = false
		}
		return c
	})
	s := store.New(pool)

	want := slices.Clone(ids[:2500])
	slices.SortFunc(want, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })

	var got []store.Recipient
	var sizes []int
	after := uuid.Nil
	for {
		page, err := s.Export(t.Context(), rule(city("İstanbul")), crmtest.Now(), "sms", after, 1000)
		if err != nil {
			t.Fatalf("Export after %v: %v", after, err)
		}
		sizes = append(sizes, len(page))
		got = append(got, page...)
		if len(page) < 1000 {
			break
		}
		after = page[len(page)-1].ID
	}

	gotIDs := make([]uuid.UUID, len(got))
	for i, r := range got {
		gotIDs[i] = r.ID
	}
	if diff := cmp.Diff(want, gotIDs); diff != "" {
		t.Fatalf("recipients are not every consented customer once, in id order (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]int{1000, 1000, 500}, sizes); diff != "" {
		t.Errorf("page sizes (-want +got):\n%s", diff)
	}
	if r := got[0]; r.FirstName != "Ayşe" || r.Language != "tr" || !strings.HasPrefix(r.Address, "+90555") || strings.Contains(r.Address, "*") {
		t.Errorf("recipient = %+v, want an unmasked phone", r)
	}
}

func TestExport_ChannelPicksTheAddress(t *testing.T) {
	s, _ := standard(t)

	sms, err := s.Export(t.Context(), rule(city("Ankara")), crmtest.Now(), "sms", uuid.Nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	email, err := s.Export(t.Context(), rule(city("Ankara")), crmtest.Now(), "email", uuid.Nil, 10)
	if err != nil {
		t.Fatal(err)
	}

	// Ankara: cem (email), fatih (both), jale (sms, English).
	wantSMS := []store.Recipient{
		{ID: crmtest.ID("fatih"), FirstName: "Fatih", Address: crmtest.Phone("fatih"), Language: "tr"},
		{ID: crmtest.ID("jale"), FirstName: "Muhammed", Address: crmtest.Phone("jale"), Language: "en"},
	}
	wantEmail := []store.Recipient{
		{ID: crmtest.ID("cem"), FirstName: "Gülşahnur", Address: "cem@example.com", Language: "tr"},
		{ID: crmtest.ID("fatih"), FirstName: "Fatih", Address: "fatih@example.com", Language: "tr"},
	}
	byID := func(a, b store.Recipient) int { return bytes.Compare(a.ID[:], b.ID[:]) }
	slices.SortFunc(wantSMS, byID)
	slices.SortFunc(wantEmail, byID)
	if diff := cmp.Diff(wantSMS, sms); diff != "" {
		t.Errorf("sms (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(wantEmail, email); diff != "" {
		t.Errorf("email (-want +got):\n%s", diff)
	}
}

func TestExport_RejectsBadArguments(t *testing.T) {
	s, _ := standard(t)
	r := rule(city("Ankara"))

	for _, tc := range []struct {
		name    string
		channel string
		limit   int
	}{
		{"unknown channel", "push", 10},
		{"limit zero", "sms", 0},
		{"limit above 1000", "sms", 1001},
	} {
		if _, err := s.Export(t.Context(), r, crmtest.Now(), tc.channel, uuid.Nil, tc.limit); !errors.Is(err, store.ErrInvalidArgument) {
			t.Errorf("%s: err = %v, want ErrInvalidArgument", tc.name, err)
		}
	}
}

func TestConsentedIDs(t *testing.T) {
	s, _ := standard(t)
	ids := func(keys ...string) []uuid.UUID {
		out := make([]uuid.UUID, len(keys))
		for i, k := range keys {
			out[i] = crmtest.ID(k)
		}
		return out
	}
	unknown := uuid.MustParse("00000000-0000-4000-8000-0000000000aa")

	tests := []struct {
		name    string
		channel string
		in      []uuid.UUID
		want    []uuid.UUID
	}{
		{"sms subset, in the order asked", "sms", ids("jale", "cem", "ayse", "deniz", "hakan"), ids("jale", "ayse")},
		{"email subset", "email", ids("jale", "cem", "ayse", "deniz", "hakan"), ids("cem", "ayse")},
		{"declined and missing rows are not consented", "sms", ids("hakan", "deniz", "kemal"), nil},
		{"unknown ids are dropped", "email", append(ids("ayse"), unknown), ids("ayse")},
		{"duplicates are answered once", "sms", ids("ayse", "ayse"), ids("ayse")},
		{"nothing asked", "sms", nil, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.ConsentedIDs(t.Context(), tc.channel, tc.in)
			if err != nil {
				t.Fatalf("ConsentedIDs: %v", err)
			}
			if diff := cmp.Diff(tc.want, got, cmpEmpty); diff != "" {
				t.Errorf("(-want +got):\n%s", diff)
			}
		})
	}
}

func TestConsentedIDs_BoundsAndChannel(t *testing.T) {
	s, _ := standard(t)
	many := func(n int) []uuid.UUID {
		out := make([]uuid.UUID, n)
		for i := range out {
			out[i] = uuid.New()
		}
		return out
	}

	if _, err := s.ConsentedIDs(t.Context(), "sms", many(100)); err != nil {
		t.Errorf("100 ids: %v", err)
	}
	if _, err := s.ConsentedIDs(t.Context(), "sms", many(101)); !errors.Is(err, store.ErrInvalidArgument) {
		t.Errorf("101 ids: err = %v, want ErrInvalidArgument", err)
	}
	if _, err := s.ConsentedIDs(t.Context(), "push", many(1)); !errors.Is(err, store.ErrInvalidArgument) {
		t.Errorf("unknown channel: err = %v, want ErrInvalidArgument", err)
	}
}

func TestSetConsent(t *testing.T) {
	s, pool := standard(t)
	ctx := t.Context()
	at := crmtest.Now().Add(time.Hour)

	consent := func(key, channel string) (granted bool, source string, updated time.Time, found bool) {
		err := pool.QueryRow(ctx, `SELECT granted, source, updated_at FROM consents WHERE customer_id = $1 AND channel = $2`,
			crmtest.ID(key), channel).Scan(&granted, &source, &updated)
		return granted, source, updated, err == nil
	}

	t.Run("opt-out updates the existing row", func(t *testing.T) {
		if err := s.SetConsent(ctx, crmtest.ID("ayse"), "sms", false, "preference_center", at); err != nil {
			t.Fatalf("SetConsent: %v", err)
		}
		granted, source, updated, found := consent("ayse", "sms")
		if !found || granted || source != "preference_center" || !updated.Equal(at) {
			t.Errorf("consent = %v %q %v (found %v)", granted, source, updated, found)
		}
		if got, _ := s.ConsentedIDs(ctx, "sms", []uuid.UUID{crmtest.ID("ayse")}); len(got) != 0 {
			t.Error("ayse still counts as consented after the opt-out")
		}
		if granted, _, _, _ := consent("ayse", "email"); !granted {
			t.Error("the other channel changed")
		}
	})

	t.Run("a missing row is inserted", func(t *testing.T) {
		if err := s.SetConsent(ctx, crmtest.ID("deniz"), "email", true, "api", at); err != nil {
			t.Fatalf("SetConsent: %v", err)
		}
		granted, source, _, found := consent("deniz", "email")
		if !found || !granted || source != "api" {
			t.Errorf("consent = %v %q (found %v)", granted, source, found)
		}
	})

	t.Run("setting it twice is idempotent", func(t *testing.T) {
		for range 2 {
			if err := s.SetConsent(ctx, crmtest.ID("cem"), "sms", true, "signup", at); err != nil {
				t.Fatalf("SetConsent: %v", err)
			}
		}
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM consents WHERE customer_id = $1 AND channel = 'sms'`, crmtest.ID("cem")).Scan(&n); err != nil || n != 1 {
			t.Errorf("rows = %d, err %v, want 1", n, err)
		}
	})

	t.Run("unknown customer", func(t *testing.T) {
		err := s.SetConsent(ctx, uuid.MustParse("00000000-0000-4000-8000-0000000000aa"), "sms", true, "api", at)
		if !errors.Is(err, store.ErrNotFound) {
			t.Errorf("err = %v, want ErrNotFound", err)
		}
	})

	t.Run("bad channel or source", func(t *testing.T) {
		if err := s.SetConsent(ctx, crmtest.ID("ayse"), "push", true, "api", at); !errors.Is(err, store.ErrInvalidArgument) {
			t.Errorf("channel: err = %v, want ErrInvalidArgument", err)
		}
		if err := s.SetConsent(ctx, crmtest.ID("ayse"), "sms", true, "telepathy", at); !errors.Is(err, store.ErrInvalidArgument) {
			t.Errorf("source: err = %v, want ErrInvalidArgument", err)
		}
	})
}

func TestCities(t *testing.T) {
	pool := crmtest.NewPool(t)
	var cs []crmtest.Customer
	for _, c := range []string{"Denizli", "Çanakkale", "İzmir", "Bursa", "Şanlıurfa", "Sakarya", "Hatay", "Iğdır", "Ankara", "Denizli", "Bursa"} {
		cs = append(cs, crmtest.Customer{Key: "k-" + c + "-" + string(rune('a'+len(cs))), City: c})
	}
	crmtest.AddMany(t, pool, cs...)

	got, err := store.New(pool).Cities(t.Context())
	if err != nil {
		t.Fatalf("Cities: %v", err)
	}

	// Distinct, and in Turkish alphabetical order (Ç after C, Ş after S,
	// dotless I before dotted İ), whatever collation the database was made with.
	want := []string{"Ankara", "Bursa", "Çanakkale", "Denizli", "Hatay", "Iğdır", "İzmir", "Sakarya", "Şanlıurfa"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("(-want +got):\n%s", diff)
	}
}

func TestCities_EmptyDatabase(t *testing.T) {
	got, err := store.New(crmtest.NewPool(t)).Cities(t.Context())
	if err != nil || len(got) != 0 {
		t.Errorf("Cities = %v, %v; want none", got, err)
	}
}

func languageRule(lang string) segment.Rule {
	return rule(segment.Condition{Type: segment.TypeAttribute, Field: "language", Op: segment.OpIn, Values: []string{lang}})
}

func everyone() segment.Rule {
	return rule(segment.Condition{Type: segment.TypeSpend, Op: segment.OpGTE, Amount: ptr(0.0), Days: ptr(30)})
}

// Languages splits the audience by language and by consent in the same query as
// the totals, so the numbers agree.
func TestCount_LanguagesSplitTheAudience(t *testing.T) {
	s, _ := standard(t)

	got, err := s.Count(t.Context(), everyone(), crmtest.Now())
	if err != nil {
		t.Fatalf("Count: %v", err)
	}

	var total, sms, email int
	for _, l := range got.Languages {
		total, sms, email = total+l.Total, sms+l.SMS, email+l.Email
	}
	if total != got.Total || sms != got.SMS || email != got.Email {
		t.Errorf("language sums = %d, %d, %d; want the totals %d, %d, %d", total, sms, email, got.Total, got.SMS, got.Email)
	}
	if len(got.Languages) != 2 {
		t.Fatalf("languages = %+v, want tr and en", got.Languages)
	}
	// Ordered by total descending, then language.
	if got.Languages[0].Total < got.Languages[1].Total {
		t.Errorf("languages = %+v, want the larger first", got.Languages)
	}
	// en: deniz (neither), ilker (both), jale (sms) and others; spelled out below.
	want := map[string]store.LanguageCount{}
	for _, l := range got.Languages {
		want[l.Language] = l
	}
	if en := want["en"]; en.Total < 3 || en.SMS < 2 || en.Email < 1 {
		t.Errorf("en = %+v, want at least deniz, ilker and jale", en)
	}
}

func TestCount_LanguagesExactMixedAudience(t *testing.T) {
	pool := crmtest.NewPool(t)
	both, sms, email := map[string]bool{"sms": true, "email": true}, map[string]bool{"sms": true}, map[string]bool{"email": true}
	crmtest.AddMany(t, pool,
		crmtest.Customer{Key: "a", Language: "tr", Consents: both},
		crmtest.Customer{Key: "b", Language: "tr", Consents: sms},
		crmtest.Customer{Key: "c", Language: "tr"},
		crmtest.Customer{Key: "d", Language: "en", Consents: email},
		crmtest.Customer{Key: "e", Language: "en", Consents: both},
		crmtest.Customer{Key: "f", Language: "tr", Consents: map[string]bool{"sms": false, "email": true}},
	)
	s := store.New(pool)

	got, err := s.Count(t.Context(), rule(city("İstanbul")), crmtest.Now())
	if err != nil {
		t.Fatalf("Count: %v", err)
	}

	want := []store.LanguageCount{{Language: "tr", Total: 4, SMS: 2, Email: 2}, {Language: "en", Total: 2, SMS: 1, Email: 2}}
	if diff := cmp.Diff(want, got.Languages); diff != "" {
		t.Errorf("languages (-want +got):\n%s", diff)
	}
	if got.Total != 6 || got.SMS != 3 || got.Email != 4 {
		t.Errorf("totals = %d, %d, %d; want 6, 3, 4", got.Total, got.SMS, got.Email)
	}
}

func TestCount_LanguagesTieBreaksByLanguage(t *testing.T) {
	pool := crmtest.NewPool(t)
	crmtest.AddMany(t, pool, crmtest.Customer{Key: "a", Language: "tr"}, crmtest.Customer{Key: "b", Language: "en"})

	got, err := store.New(pool).Count(t.Context(), rule(city("İstanbul")), crmtest.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Languages) != 2 || got.Languages[0].Language != "en" || got.Languages[1].Language != "tr" {
		t.Errorf("languages = %+v, want en before tr on a tie", got.Languages)
	}
}

func TestCount_LanguagesOnlyOnePresent(t *testing.T) {
	s, _ := standard(t)

	got, err := s.Count(t.Context(), languageRule("en"), crmtest.Now())
	if err != nil {
		t.Fatalf("Count: %v", err)
	}

	if len(got.Languages) != 1 || got.Languages[0].Language != "en" || got.Languages[0].Total != got.Total ||
		got.Languages[0].SMS != got.SMS || got.Languages[0].Email != got.Email {
		t.Errorf("languages = %+v, want one en row equal to the totals %d, %d, %d", got.Languages, got.Total, got.SMS, got.Email)
	}
}

func TestCount_LanguagesEmptyAudienceIsNotNil(t *testing.T) {
	s, _ := standard(t)

	got, err := s.Count(t.Context(), rule(city("Mars")), crmtest.Now())
	if err != nil {
		t.Fatalf("Count: %v", err)
	}

	if got.Languages == nil || len(got.Languages) != 0 {
		t.Errorf("languages = %#v, want an empty, non-nil slice", got.Languages)
	}
	if got.Total != 0 {
		t.Errorf("total = %d, want 0", got.Total)
	}
}
