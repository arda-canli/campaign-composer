package demo

import (
	"fmt"
	"strings"
)

// The copy templates. They are the only thing the demo "writes", so they are
// fixed text, reviewed like code, and every one is tested against the content
// rules for the longest first name the spec allows (20 characters) and the
// widest discount ("%100").
//
// Rules for writing them:
//   - {{first_name}} is the only variable.
//   - A discount appears only when the brief gave one, and only as the
//     percentage: never an invented code, a deadline, a link or a promise.
//   - No brand or sender name and no opt-out line: the system adds those.
//   - Plain ASCII punctuation in the SMS, no emoji. (Turkish letters already
//     make an SMS UCS-2; the validator warns about that, and the marketer sees
//     it.)
//
// Each text has two slots. offerSlot takes a whole sentence that ends in a
// space, and the text reads naturally without it. tagSlot, in subjects, takes
// a short tail such as ": 30% off". A slot is filled with the offer when the
// brief had a discount, and with nothing when it did not.
const (
	offerSlot = "<offer>"
	tagSlot   = "<tag>"
)

type language string

const (
	langTR language = "tr"
	langEN language = "en"
)

// theme is what the campaign is about. The cart theme only fits an audience
// of people who put something in their cart; any other audience gets the
// general one.
type theme int

const (
	themeCart theme = iota
	themeGeneral
)

type variant int

const (
	variantStandard variant = iota // warm and compact: the first proposal
	variantShort
	variantFriendly
)

type copyTexts struct{ sms, subject, body string }

// Offer sentences and subject tails, with %d the percentage. Turkish writes
// the sign before the number.
const (
	trOfferSentence = "Üstelik %%%d indirim var. "
	trOfferTag      = ": %%%d indirim var"
	enOfferSentence = "Plus, there's %d%% off. "
	enOfferTag      = ": %d%% off"
)

// Turkish, cart theme.
const (
	trCartStdSMS     = "Selam {{first_name}}, sepetindeki ürünler seni bekliyor! " + offerSlot + "İstediğin zaman kaldığın yerden devam edebilirsin."
	trCartStdSubject = "{{first_name}}, sepetindeki ürünler seni bekliyor" + tagSlot
	trCartStdBody    = "Merhaba {{first_name}},\n\nSepetine eklediğin ürünler hâlâ seni bekliyor. " + offerSlot +
		"Acelen yok, hazır olduğunda kaldığın yerden devam edebilirsin.\n\nGörüşmek üzere!"

	trCartShortSMS     = "{{first_name}}, sepetin seni bekliyor. " + offerSlot + "Bir göz at!"
	trCartShortSubject = "{{first_name}}, sepetin seni bekliyor" + tagSlot
	trCartShortBody    = "Merhaba {{first_name}},\n\nSepetindeki ürünler seni bekliyor. " + offerSlot + "Bir göz atman yeterli.\n\nGörüşmek üzere!"

	trCartFriendlySMS     = "Selam {{first_name}}, sepetindeki ürünler seni özledi! " + offerSlot + "Hazır olduğunda kaldığın yerden devam edebilirsin, biz buradayız."
	trCartFriendlySubject = "{{first_name}}, sepetindeki ürünler seni özledi" + tagSlot
	trCartFriendlyBody    = "Merhaba {{first_name}},\n\nSepetine koyduğun ürünler seni özledi! " + offerSlot +
		"Acelen yok; hazır olduğunda kaldığın yerden devam edebilirsin, biz de burada olacağız.\n\nİyi alışverişler, sevgiler!"
)

// Turkish, general theme.
const (
	trGenStdSMS     = "Selam {{first_name}}, seni tekrar görmek isteriz! " + offerSlot + "Göz atmak istersen bekliyoruz."
	trGenStdSubject = "{{first_name}}, senin için bir hatırlatmamız var" + tagSlot
	trGenStdBody    = "Merhaba {{first_name}},\n\nSeni tekrar görmek isteriz. " + offerSlot + "Göz atmak istersen kapımız her zaman açık.\n\nGörüşmek üzere!"

	trGenShortSMS     = "{{first_name}}, seni özledik! " + offerSlot + "Bir göz at."
	trGenShortSubject = "{{first_name}}, seni özledik" + tagSlot
	trGenShortBody    = "Merhaba {{first_name}},\n\nSeni özledik. " + offerSlot + "Bir göz atman yeterli.\n\nGörüşmek üzere!"

	trGenFriendlySMS     = "Selam {{first_name}}! Seni çok özledik, ne zaman istersen yine bekleriz. " + offerSlot + "Gönlünce göz atabilirsin."
	trGenFriendlySubject = "{{first_name}}, seni çok özledik" + tagSlot
	trGenFriendlyBody    = "Merhaba {{first_name}},\n\nSeni çok özledik! " + offerSlot + "Acelen yok; gönlünce göz atabilirsin, biz de burada olacağız.\n\nİyi günler, sevgiler!"
)

// English, cart theme.
const (
	enCartStdSMS     = "Hi {{first_name}}, the items in your cart are waiting for you! " + offerSlot + "Pick up right where you left off."
	enCartStdSubject = "{{first_name}}, the items in your cart are waiting" + tagSlot
	enCartStdBody    = "Hi {{first_name}},\n\nThe items you added to your cart are still waiting for you. " + offerSlot +
		"No rush: pick up right where you left off whenever you're ready.\n\nSee you soon!"

	enCartShortSMS     = "{{first_name}}, your cart is waiting. " + offerSlot + "Take a look!"
	enCartShortSubject = "{{first_name}}, your cart is waiting" + tagSlot
	enCartShortBody    = "Hi {{first_name}},\n\nYour cart is waiting. " + offerSlot + "Just take a look.\n\nSee you soon!"

	enCartFriendlySMS     = "Hi {{first_name}}! The items in your cart miss you already. " + offerSlot + "Come back whenever you like, we'll be here."
	enCartFriendlySubject = "{{first_name}}, your cart misses you" + tagSlot
	enCartFriendlyBody    = "Hi {{first_name}},\n\nThe items you picked out are missing you! " + offerSlot +
		"No rush at all: come back whenever you like and pick up where you left off, we'll be right here.\n\nWarm wishes!"
)

// English, general theme.
const (
	enGenStdSMS     = "Hi {{first_name}}, we'd love to see you again! " + offerSlot + "Take a look whenever you like."
	enGenStdSubject = "{{first_name}}, a quick note for you" + tagSlot
	enGenStdBody    = "Hi {{first_name}},\n\nWe'd love to see you again. " + offerSlot + "Take a look whenever you like.\n\nSee you soon!"

	enGenShortSMS     = "{{first_name}}, we miss you! " + offerSlot + "Take a look."
	enGenShortSubject = "{{first_name}}, we miss you" + tagSlot
	enGenShortBody    = "Hi {{first_name}},\n\nWe miss you. " + offerSlot + "Just take a look.\n\nSee you soon!"

	enGenFriendlySMS     = "Hi {{first_name}}! We've missed you and would love to see you again. " + offerSlot + "Drop by whenever you like."
	enGenFriendlySubject = "{{first_name}}, we've really missed you" + tagSlot
	enGenFriendlyBody    = "Hi {{first_name}},\n\nWe've really missed you! " + offerSlot + "No rush: take a look whenever you like, we'll be right here.\n\nWarm wishes!"
)

// renderCopy picks the texts and fills the slots. discount is a percentage,
// 0 for none.
func renderCopy(l language, th theme, v variant, discount int) copyTexts {
	t := template(l, th, v)
	offer, tag := "", ""
	if discount > 0 {
		sentence, tail := trOfferSentence, trOfferTag
		if l == langEN {
			sentence, tail = enOfferSentence, enOfferTag
		}
		offer, tag = fmt.Sprintf(sentence, discount), fmt.Sprintf(tail, discount)
	}
	fill := func(s string) string {
		return strings.TrimSpace(strings.NewReplacer(offerSlot, offer, tagSlot, tag).Replace(s))
	}
	return copyTexts{sms: fill(t.sms), subject: fill(t.subject), body: fill(t.body)}
}

// template returns the raw texts, slots and all. The cases cover every
// combination; an unknown value falls back to the standard Turkish cart copy
// rather than to nothing.
func template(l language, th theme, v variant) copyTexts {
	type key struct {
		l  language
		th theme
		v  variant
	}
	switch (key{l, th, v}) {
	case key{langTR, themeCart, variantStandard}:
		return copyTexts{trCartStdSMS, trCartStdSubject, trCartStdBody}
	case key{langTR, themeCart, variantShort}:
		return copyTexts{trCartShortSMS, trCartShortSubject, trCartShortBody}
	case key{langTR, themeCart, variantFriendly}:
		return copyTexts{trCartFriendlySMS, trCartFriendlySubject, trCartFriendlyBody}
	case key{langTR, themeGeneral, variantStandard}:
		return copyTexts{trGenStdSMS, trGenStdSubject, trGenStdBody}
	case key{langTR, themeGeneral, variantShort}:
		return copyTexts{trGenShortSMS, trGenShortSubject, trGenShortBody}
	case key{langTR, themeGeneral, variantFriendly}:
		return copyTexts{trGenFriendlySMS, trGenFriendlySubject, trGenFriendlyBody}
	case key{langEN, themeCart, variantStandard}:
		return copyTexts{enCartStdSMS, enCartStdSubject, enCartStdBody}
	case key{langEN, themeCart, variantShort}:
		return copyTexts{enCartShortSMS, enCartShortSubject, enCartShortBody}
	case key{langEN, themeCart, variantFriendly}:
		return copyTexts{enCartFriendlySMS, enCartFriendlySubject, enCartFriendlyBody}
	case key{langEN, themeGeneral, variantStandard}:
		return copyTexts{enGenStdSMS, enGenStdSubject, enGenStdBody}
	case key{langEN, themeGeneral, variantShort}:
		return copyTexts{enGenShortSMS, enGenShortSubject, enGenShortBody}
	case key{langEN, themeGeneral, variantFriendly}:
		return copyTexts{enGenFriendlySMS, enGenFriendlySubject, enGenFriendlyBody}
	}
	return copyTexts{trCartStdSMS, trCartStdSubject, trCartStdBody}
}
