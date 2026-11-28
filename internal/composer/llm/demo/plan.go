package demo

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/arda-canli/campaign-composer/internal/composer/proposal"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// condKind names the conditions the demo builds.
type condKind int

const (
	kindCity condKind = iota
	kindCart
	kindPurchase
)

const (
	maxNameRunes    = 80
	maxSummaryRunes = 400
	maxNoteRunes    = 50
)

// plan is what the demo would propose right now: the brief's reading, in the
// copy variant the conversation has reached. It is a value: every change
// returns a new plan.
type plan struct {
	in      interpretation
	variant variant
	dropped []condKind // conditions removed after an empty audience
	note    string     // a marketer request the demo could not apply
	// lastIssues is the signature of the last invalid proposal of this run,
	// and stuck says that the same one came back with nothing left to try.
	lastIssues string
	stuck      bool

	// langs is the language split of the last count the conversation holds:
	// nil when the CRM reported none. forceAlt is set when validation said a
	// language was uncovered that the split did not show (a newer count).
	langs    []langReach
	forceAlt bool
	// flipped says validation refused the main language the plan chose: the
	// count the demo read was older than the one validation used.
	flipped bool
}

// langReach is the consented reach of one language, per channel.
type langReach struct {
	language   language
	sms, email int
}

func newPlan(brief string, cities []string) plan {
	return plan{in: interpret(brief, cities)}
}

// rule builds the audience rule. Event conditions carry min_count 1 on both
// operators because the strict tool schema requires every property, which is
// how Claude's own calls look.
func (p plan) rule() segment.Rule {
	var cs []segment.Condition
	if p.has(kindCity) {
		cs = append(cs, segment.Condition{Type: segment.TypeAttribute, Field: "city", Op: segment.OpIn, Values: p.in.cities})
	}
	if p.has(kindCart) {
		days, one := p.in.days, 1
		cs = append(cs, segment.Condition{Type: segment.TypeEvent, Event: "cart_add", Op: segment.OpOccurredWithinDays, Days: &days, MinCount: &one})
	}
	if p.has(kindPurchase) {
		days, one := p.in.days, 1
		cs = append(cs, segment.Condition{Type: segment.TypeEvent, Event: "purchase", Op: segment.OpNotOccurredWithinDays, Days: &days, MinCount: &one})
	}
	return segment.Rule{Conditions: cs}
}

// has says whether the rule still has the condition: the brief asked for it
// and an empty audience has not taken it away.
func (p plan) has(k condKind) bool {
	if slices.Contains(p.dropped, k) {
		return false
	}
	switch k {
	case kindCity:
		return len(p.in.cities) > 0
	case kindCart:
		return p.in.cart
	default:
		return p.in.notBought
	}
}

func (p plan) conditions() int {
	n := 0
	for _, k := range []condKind{kindCity, kindCart, kindPurchase} {
		if p.has(k) {
			n++
		}
	}
	return n
}

// theme says what the copy is about: the cart reminder only fits an audience
// of people who put something in their cart.
func (p plan) theme() theme {
	if p.has(kindCart) {
		return themeCart
	}
	return themeGeneral
}

func (p plan) wants(c string) bool { return slices.Contains(p.in.channels, c) }

// proposal builds the propose_campaign input. Its field order is the order
// the tool schema serialises, so the audience streams before the copy.
func (p plan) proposal() proposal.Input {
	copyLang := p.copyLanguage()
	texts := renderCopy(copyLang, p.theme(), p.variant, p.in.discount)
	in := proposal.Input{
		Name:            p.name(),
		Rule:            p.rule(),
		AudienceSummary: p.summary(),
		Channels:        slices.Clone(p.in.channels),
		Language:        string(copyLang),
	}
	if p.wants(channelSMS) {
		in.SMSBody = texts.sms
	}
	if p.wants(channelEmail) {
		in.EmailSubject, in.EmailBody = texts.subject, texts.body
	}
	if other, ok := p.otherLanguage(); ok {
		alt := renderCopy(other, p.theme(), p.variant, p.in.discount)
		in.AltLanguage = string(other)
		if p.wants(channelSMS) {
			in.AltSMSBody = alt.sms
		}
		if p.wants(channelEmail) {
			in.AltEmailSubject, in.AltEmailBody = alt.subject, alt.body
		}
	}
	return in
}

// copyLanguage is the language of the main copy. It follows the audience, not
// the brief (D-024, amended): Turkish when Turkish speakers have consented on
// a channel the proposal uses, English when only English speakers have, and
// the brief's language when the count showed no languages. name and
// audience_summary stay in the brief's language, for the marketer.
func (p plan) copyLanguage() language {
	lang := p.in.lang
	reached := func(l language) bool {
		for _, r := range p.langs {
			if r.language == l && ((p.wants(channelSMS) && r.sms > 0) || (p.wants(channelEmail) && r.email > 0)) {
				return true
			}
		}
		return false
	}
	switch {
	case reached(langTR):
		lang = langTR
	case reached(langEN):
		lang = langEN
	}
	if p.flipped {
		if lang == langTR {
			return langEN
		}
		return langTR
	}
	return lang
}

// otherLanguage is the language the copy must also be written in: the one
// that is not the brief's, when the audience has consented customers who speak
// it on a channel the proposal uses, or validation has asked for it.
func (p plan) otherLanguage() (language, bool) {
	other := langEN
	if p.copyLanguage() == langEN {
		other = langTR
	}
	if p.forceAlt {
		return other, true
	}
	for _, l := range p.langs {
		if l.language == other && ((p.wants(channelSMS) && l.sms > 0) || (p.wants(channelEmail) && l.email > 0)) {
			return other, true
		}
	}
	return "", false
}

// name is the campaign title: what it is, where, and the offer.
func (p plan) name() string {
	tr := p.in.lang == langTR
	var s string
	switch {
	case tr && p.theme() == themeCart:
		s = "Sepet hatırlatma"
	case tr:
		s = "Müşteri hatırlatması"
	case p.theme() == themeCart:
		s = "Cart reminder"
	default:
		s = "Customer reminder"
	}
	if n := len(p.in.cities); p.has(kindCity) && n >= 1 && n <= 2 {
		s += " (" + strings.Join(p.in.cities, ", ") + ")"
	}
	if d := p.in.discount; d > 0 {
		if tr {
			s += fmt.Sprintf(": %%%d indirim", d)
		} else {
			s += fmt.Sprintf(": %d%% off", d)
		}
	}
	return capRunes(s, maxNameRunes)
}

// summary is the audience_summary: who is reached and every assumption made,
// in the brief's language. It also says, briefly, that this is the demo.
func (p plan) summary() string {
	ph := phrasesFor(p.in.lang)
	var parts []string

	if p.has(kindCity) {
		parts = append(parts, fmt.Sprintf(ph.cities, listCities(p.in.cities, ph)))
	}
	switch cart, buy := p.has(kindCart), p.has(kindPurchase); {
	case cart && buy:
		parts = append(parts, fmt.Sprintf(ph.cartNoBuy, p.in.days))
	case cart:
		parts = append(parts, fmt.Sprintf(ph.cart, p.in.days))
	case buy:
		parts = append(parts, fmt.Sprintf(ph.noBuy, p.in.days))
	}

	switch {
	case p.wants(channelSMS) && p.wants(channelEmail):
		parts = append(parts, ph.bothChannels)
	case p.wants(channelSMS):
		parts = append(parts, ph.smsOnly)
	default:
		parts = append(parts, ph.emailOnly)
	}

	if p.in.discount > 0 {
		parts = append(parts, fmt.Sprintf(ph.offer, p.in.discount))
	} else {
		parts = append(parts, ph.noOffer)
	}

	if p.in.behaviourAssumed {
		parts = append(parts, ph.behaviourAssumed)
	}
	switch {
	case p.in.daysClamped:
		parts = append(parts, fmt.Sprintf(ph.daysClamped, p.in.days))
	case p.in.daysAssumed && (p.has(kindCart) || p.has(kindPurchase)):
		parts = append(parts, fmt.Sprintf(ph.daysAssumed, p.in.days))
	}

	for _, k := range p.dropped {
		parts = append(parts, fmt.Sprintf(ph.dropped, p.describeDropped(k, ph)))
	}
	if p.note != "" {
		parts = append(parts, fmt.Sprintf(ph.note, p.note))
	}
	// The marker that this is the demo is never the part that gets cut.
	room := maxSummaryRunes - utf8.RuneCountInString(ph.demo) - 1
	return capRunes(strings.Join(parts, " "), room) + " " + ph.demo
}

// describeDropped names a condition the demo removed. A dropped city is
// named with its values: the sentence about the audience no longer does.
func (p plan) describeDropped(k condKind, ph phrases) string {
	if k == kindCity {
		return fmt.Sprintf(ph.droppedCity, listCities(p.in.cities, ph))
	}
	return ph.droppedPurchase
}

// listCities names up to three cities and counts the rest, so that ten cities
// cannot crowd out the assumptions.
func listCities(cities []string, ph phrases) string {
	if len(cities) <= 3 {
		return strings.Join(cities, ", ")
	}
	return fmt.Sprintf(ph.moreCities, strings.Join(cities[:2], ", "), len(cities)-2)
}

// capRunes shortens s to at most n characters, ending in an ellipsis when it
// had to cut.
func capRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// phrases are the sentences of an audience_summary, in one language.
type phrases struct {
	cities, moreCities               string
	cartNoBuy, cart, noBuy           string
	bothChannels, smsOnly, emailOnly string
	offer, noOffer                   string
	behaviourAssumed                 string
	daysAssumed, daysClamped         string
	dropped                          string
	droppedCity, droppedPurchase     string
	note                             string
	demo                             string
}

func phrasesFor(l language) phrases {
	if l == langEN {
		return phrases{
			cities:           "City: %s.",
			moreCities:       "%s and %d more cities",
			cartNoBuy:        "Customers who added something to their cart in the last %d days and did not buy.",
			cart:             "Customers who added something to their cart in the last %d days.",
			noBuy:            "Customers who did not buy in the last %d days.",
			bothChannels:     "Channels: SMS and email; the system leaves out anyone without consent.",
			smsOnly:          "Channel: SMS only; the system leaves out anyone without consent.",
			emailOnly:        "Channel: email only; the system leaves out anyone without consent.",
			offer:            "A %d%% discount reminder; no code or deadline given, so none is written.",
			noOffer:          "The brief gave no discount, so the copy states none.",
			behaviourAssumed: "The brief named no behaviour, so I assumed customers who left their cart.",
			daysAssumed:      "The brief named no window, so I assumed %d days.",
			daysClamped:      "A rule can look back at most %d days, so I used that.",
			dropped:          "Nobody matched the rule, so the %s was dropped.",
			droppedCity:      "city condition (%s)",
			droppedPurchase:  "did-not-buy condition",
			note:             "Your request (\"%s\") is beyond the demo, so the copy is unchanged.",
			demo:             "Demo mode: fixed templates, not Claude.",
		}
	}
	return phrases{
		cities:           "Şehir: %s.",
		moreCities:       "%s ve %d şehir daha",
		cartNoBuy:        "Son %d günde sepete ürün ekleyip alışveriş yapmayanlar.",
		cart:             "Son %d günde sepete ürün ekleyenler.",
		noBuy:            "Son %d günde alışveriş yapmayanlar.",
		bothChannels:     "Kanallar: SMS ve e-posta; izni olmayanlar sistem tarafından hariç tutulur.",
		smsOnly:          "Kanal: yalnızca SMS; izni olmayanlar sistem tarafından hariç tutulur.",
		emailOnly:        "Kanal: yalnızca e-posta; izni olmayanlar sistem tarafından hariç tutulur.",
		offer:            "%%%d indirim hatırlatması; kod ve son tarih verilmediği için yazılmadı.",
		noOffer:          "Brifte indirim yok, metinde de yok.",
		behaviourAssumed: "Brifte bir davranış belirtilmediği için sepetini bırakanları varsaydım.",
		daysAssumed:      "Süre belirtilmediği için %d gün varsaydım.",
		daysClamped:      "Bir kural en fazla %d gün geriye bakabildiği için onu kullandım.",
		dropped:          "Kurala uyan kimse çıkmadığı için %s kaldırıldı.",
		droppedCity:      "şehir koşulu (%s)",
		droppedPurchase:  "alışveriş yapmama koşulu",
		note:             "İsteğin (\"%s\") demoda uygulanamıyor, metin aynı kaldı.",
		demo:             "Demo modu: hazır şablonlar, Claude değil.",
	}
}

var (
	shorterRe  = regexp.MustCompile(`kisa|short`)
	friendlyRe = regexp.MustCompile(`samimi|friendl|warm|sicak`)
)

// refine applies a marketer message to the plan. Shortening and friendlier
// copy are the only requests the demo understands; anything else changes
// nothing and is said so in the audience_summary, never silently ignored. A
// message starts a new run, so the repair bookkeeping starts over; what an
// empty audience dropped stays dropped, because that is what is on the screen.
func (p plan) refine(text string) plan {
	p.stuck, p.lastIssues, p.note = false, "", ""
	switch skel := skeleton(text); {
	case shorterRe.MatchString(skel):
		p.variant = variantShort
	case friendlyRe.MatchString(skel):
		p.variant = variantFriendly
	default:
		p.note = capRunes(strings.Join(strings.Fields(text), " "), maxNoteRunes)
	}
	return p
}

// repair reacts to a proposal the engine's validation sent back.
//   - An empty audience drops the narrowest condition, and proposes again.
//   - Any other issue takes the shorter copy: the issues the demo can cause
//     are all about length.
//   - The same issues twice in a row, with nothing left to try, leave the
//     demo stuck: it ends its turn with text, so that the engine's nudge and
//     failure path shows in the demo.
func (p plan) repair(issues []proposal.Issue, raw string) plan {
	sig := signature(issues, raw)
	if slices.ContainsFunc(issues, func(i proposal.Issue) bool { return i.Code == proposal.CodePrimaryLanguage }) {
		if p.flipped {
			p.stuck = true
			return p
		}
		p.lastIssues, p.flipped = sig, true
		return p
	}
	if slices.ContainsFunc(issues, func(i proposal.Issue) bool { return i.Code == proposal.CodeMissingLanguageCopy }) {
		if p.forceAlt {
			p.stuck = true
			return p
		}
		p.lastIssues, p.forceAlt = sig, true
		return p
	}
	if slices.ContainsFunc(issues, func(i proposal.Issue) bool { return i.Code == proposal.CodeAudienceEmpty }) {
		p.lastIssues = sig
		k, ok := p.narrowest()
		if !ok {
			p.stuck = true
			return p
		}
		p.dropped = append(slices.Clone(p.dropped), k)
		return p
	}
	if sig == p.lastIssues {
		p.stuck = true
		return p
	}
	p.lastIssues, p.variant = sig, variantShort
	return p
}

// narrowest picks the condition to drop for an empty audience: the city
// first, since one city is the smallest slice of the customer base, then the
// "did not buy" exclusion. The cart condition is never dropped, so a cart
// reminder stays one, and neither is the last condition: a rule needs one.
func (p plan) narrowest() (condKind, bool) {
	for _, k := range []condKind{kindCity, kindPurchase} {
		if p.has(k) && p.conditions() > 1 {
			return k, true
		}
	}
	return 0, false
}

// signature identifies a set of issues, so that "the same issue again" is
// told apart from a different one. Issues that did not parse are compared by
// their text.
func signature(issues []proposal.Issue, raw string) string {
	if len(issues) == 0 {
		return raw
	}
	keys := make([]string, len(issues))
	for i, is := range issues {
		keys[i] = is.Field + ":" + is.Code
	}
	slices.Sort(keys)
	return strings.Join(keys, ",")
}
