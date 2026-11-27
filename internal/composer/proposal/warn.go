package proposal

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/arda-canli/campaign-composer/internal/content"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// tinyAudience is the reach below which the marketer is told the audience is
// small: a campaign to a handful of people is usually a mistake in the rule.
const tinyAudience = 10

// cityAttribute is the catalog attribute whose known values are the cities.
const cityAttribute = "city"

// warnings are the soft checks of step 6. They concern a proposal that is
// valid and are for the marketer, who reviews every proposal; Claude never
// sees them. Together with the rule's plain-language description they make a
// "valid but wrong" proposal easy to catch.
func warnings(brief string, cat segment.Catalog, rule segment.Rule, sel channels, c crmclient.Count, sms *content.SMSInfo, names content.NamesEffect) []Warning {
	var out []Warning

	if cities := citiesMissingFromRule(brief, cat, rule); len(cities) > 0 {
		out = append(out, Warning{
			Code: WarnBriefCityNotInRule,
			Message: fmt.Sprintf("The brief mentions %s, but the audience rule has no city condition, so it reaches customers in every city.",
				strings.Join(cities, ", ")),
		})
	}

	// The two channels overlap, so the larger one is the honest lower bound
	// on how many different people are reached.
	most := 0
	for _, ch := range reach(sel, c) {
		most = max(most, ch.n)
	}
	if most < tinyAudience {
		out = append(out, Warning{
			Code:    WarnTinyAudience,
			Message: fmt.Sprintf("Only %d people can be reached on the selected channels.", most),
		})
	}

	if sms != nil && sms.Encoding == content.EncodingUCS2 {
		out = append(out, Warning{Code: WarnSMSUCS2, Message: ucs2Message(sms, names, c)})
	}
	return out
}

// ucs2Message says why the SMS goes out as UCS-2: a character of the text, or
// the audience's names, known or only assumed.
func ucs2Message(sms *content.SMSInfo, names content.NamesEffect, c crmclient.Count) string {
	const cost = "%d characters per part instead of 160, and it takes %d part(s)."
	switch names {
	case content.NamesNonGSM:
		return fmt.Sprintf("%d of the people reached by SMS have a first name with characters outside GSM-7, so their SMS is sent as UCS-2: "+cost,
			c.NonGSMNames.SMS, sms.PerPart, sms.Parts)
	case content.NamesUnknown:
		return fmt.Sprintf("This audience's first names were not checked for characters outside GSM-7, so the SMS is assumed to go out as UCS-2: "+cost,
			sms.PerPart, sms.Parts)
	}
	return fmt.Sprintf("The SMS has characters outside GSM-7 (%s), so it is sent as UCS-2: "+cost, strings.Join(sms.NonGSM, " "), sms.PerPart, sms.Parts)
}

// citiesMissingFromRule lists the catalog's cities that the brief names while
// the rule has no city condition at all.
func citiesMissingFromRule(brief string, cat segment.Catalog, rule segment.Rule) []string {
	if strings.TrimSpace(brief) == "" {
		return nil
	}
	for _, c := range rule.Conditions {
		if c.Type == segment.TypeAttribute && c.Field == cityAttribute {
			return nil
		}
	}

	folded := segment.FoldKey(brief)
	var out []string
	for _, a := range cat.Attributes {
		if a.Name != cityAttribute {
			continue
		}
		for _, city := range a.Values {
			if mentionsWord(folded, segment.FoldKey(city)) {
				out = append(out, city)
			}
		}
	}
	return out
}

// mentionsWord reports whether word occurs in text as a whole word: not as
// part of a longer one ("Ankaralılar" does not mention Ankara). An apostrophe
// ends a word, which is how Turkish attaches its suffixes: "İstanbul'daki".
func mentionsWord(text, word string) bool {
	if word == "" {
		return false
	}
	for from := 0; from < len(text); {
		i := strings.Index(text[from:], word)
		if i < 0 {
			return false
		}
		start := from + i
		end := start + len(word)
		before, _ := utf8.DecodeLastRuneInString(text[:start])
		after, _ := utf8.DecodeRuneInString(text[end:])
		if (start == 0 || !isWordRune(before)) && (end == len(text) || !isWordRune(after)) {
			return true
		}
		_, size := utf8.DecodeRuneInString(text[start:])
		from = start + size
	}
	return false
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
