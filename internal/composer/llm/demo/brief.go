package demo

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/arda-canli/campaign-composer/internal/segment"
)

// The heuristics are written against the skeleton of the brief (see
// skeleton), so each one covers the Turkish spelling, its ASCII spelling and
// any capitalisation at once.
var (
	daysRe      = regexp.MustCompile(`(\d+)\s*(?:gun|days?)`)
	cartRe      = regexp.MustCompile(`sepet|cart`)
	notBoughtRe = regexp.MustCompile(`alisveris yapmayan|almayan|didn't buy|didnt buy|did not buy|haven't bought|have not bought|without buying|not purchased`)
	discountRe  = regexp.MustCompile(`%\s*(\d+)|(\d+)\s*%`)
	onlySMSRe   = regexp.MustCompile(`(?:sadece|yalnizca|yalniz|only) sms|sms only`)
	onlyMailRe  = regexp.MustCompile(`(?:sadece|yalnizca|yalniz|only) e-?(?:posta|mail)|e-?mail only`)
)

const (
	defaultDays = 30
	// maxDays is the longest window segment.DefaultCatalog allows. The demo
	// does not see the catalog's limits, only its cities, so it clamps to the
	// documented bound rather than propose a rule the CRM would refuse.
	maxDays = 365
	// maxCities is the most values one city condition may list.
	maxCities = 10

	channelSMS   = "sms"
	channelEmail = "email"
)

// interpretation is what the demo reads out of a brief.
type interpretation struct {
	cities      []string // in the catalog's spelling, in the order the brief names them
	days        int
	daysAssumed bool // the brief named no window
	daysClamped bool // the brief named a longer window than a rule may have
	cart        bool // customers who added to the cart
	notBought   bool // customers who did not buy
	// behaviourAssumed marks a brief that named neither a cart nor a missing
	// purchase and no city: the demo then plays the spec's own audience.
	behaviourAssumed bool
	discount         int // a percentage, 0 when the brief gave none
	lang             language
	channels         []string
}

// interpret reads a brief against the catalog's cities.
func interpret(brief string, cities []string) interpretation {
	skel := skeleton(brief)
	words := splitWords(brief)
	named, used := matchCities(words, cities)

	in := interpretation{
		cities:    named,
		days:      defaultDays,
		cart:      cartRe.MatchString(skel),
		notBought: notBoughtRe.MatchString(skel),
		lang:      detectLanguage(words, used),
		channels:  []string{channelSMS, channelEmail},
	}

	in.daysAssumed = true
	if m := daysRe.FindStringSubmatch(skel); m != nil {
		// An absurdly long number overflows Atoi; that is "too long", the same
		// as any window past the bound.
		n, err := strconv.Atoi(m[1])
		switch {
		case err != nil || n > maxDays:
			in.days, in.daysAssumed, in.daysClamped = maxDays, false, true
		case n >= 1:
			in.days, in.daysAssumed = n, false
		}
	}

	if !in.cart && !in.notBought && len(in.cities) == 0 {
		in.cart, in.notBought, in.behaviourAssumed = true, true, true
	}

	for _, m := range discountRe.FindAllStringSubmatch(skel, -1) {
		digits := m[1] + m[2]
		if n, err := strconv.Atoi(digits); err == nil && n >= 1 && n <= 100 {
			in.discount = n
			break
		}
	}

	switch sms, mail := onlySMSRe.MatchString(skel), onlyMailRe.MatchString(skel); {
	case sms && !mail:
		in.channels = []string{channelSMS}
	case mail && !sms:
		in.channels = []string{channelEmail}
	}
	return in
}

// skeleton folds s the way the validator folds city names (segment.FoldKey:
// case-insensitive, with the Turkish dotted and dotless i) and then drops the
// other Turkish diacritics, so "Alışveriş", "ALISVERIS" and "alisveris" are
// one text. People type Turkish without diacritics all the time, and a model
// answers either way.
func skeleton(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case 'ş':
			return 's'
		case 'ç':
			return 'c'
		case 'ğ':
			return 'g'
		case 'ö':
			return 'o'
		case 'ü':
			return 'u'
		case '’', '‘', 'ʼ':
			return '\''
		}
		return r
	}, segment.FoldKey(s))
}

// word is a run of letters and digits of the brief, as written and folded.
type word struct{ raw, skel string }

// splitWords cuts text into words. An apostrophe ends a word, so the city in
// "İstanbul'daki" is a word of its own.
func splitWords(text string) []word {
	var out []word
	start := -1
	flush := func(end int) {
		if start >= 0 {
			raw := text[start:end]
			out = append(out, word{raw: raw, skel: skeleton(raw)})
			start = -1
		}
	}
	for i, r := range text {
		// Marks belong to the word: "İ" may arrive as "I" plus U+0307.
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) {
			if start < 0 {
				start = i
			}
			continue
		}
		flush(i)
	}
	flush(len(text))
	return out
}

// matchCities finds the catalog cities the brief names, as whole words and in
// the order of the brief. It also reports which words made them up, so that
// language detection can ignore them: "İzmir" says nothing about the language
// of an English brief.
func matchCities(words []word, cities []string) (named []string, used map[int]bool) {
	type hit struct {
		pos  int
		city string
	}
	var hits []hit
	used = make(map[int]bool)
	for _, city := range cities {
		parts := splitWords(city)
		if len(parts) == 0 {
			continue
		}
		for i := 0; i+len(parts) <= len(words); i++ {
			if !slices.EqualFunc(parts, words[i:i+len(parts)], func(a, b word) bool { return a.skel == b.skel }) {
				continue
			}
			hits = append(hits, hit{i, city})
			for j := range parts {
				used[i+j] = true
			}
			break
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return a.pos - b.pos })
	for _, h := range hits {
		if !slices.Contains(named, h.city) && len(named) < maxCities {
			named = append(named, h.city)
		}
	}
	return named, used
}

// Turkish words and word stems that do not occur in English. Stems are
// matched as prefixes, for the suffixes Turkish stacks on them ("sepetine").
var (
	turkishWords = []string{"ve", "bir", "icin", "ile", "bu", "daha", "ama", "olsun", "urun", "gun", "gunde", "icinde", "sadece"}
	turkishStems = []string{"sepet", "kullanici", "musteri", "indirim", "kampanya", "alisveris", "hatirlat", "gonder", "samimi", "kisa", "yapmayan", "mesaj", "lutfen"}
)

const turkishLetters = "çğıöşüÇĞİÖŞÜ"

// detectLanguage says Turkish when the brief has a Turkish letter or a common
// Turkish word outside the city names, English otherwise.
func detectLanguage(words []word, cityWords map[int]bool) language {
	for i, w := range words {
		if cityWords[i] {
			continue
		}
		if strings.ContainsAny(w.raw, turkishLetters) || slices.Contains(turkishWords, w.skel) {
			return langTR
		}
		for _, stem := range turkishStems {
			if strings.HasPrefix(w.skel, stem) {
				return langTR
			}
		}
	}
	return langEN
}
