package content

import (
	"strings"
	"unicode/utf8"
)

// The letters that stand in for a first name when a message is sized for the
// worst-case recipient. A name's length decides the character limits (C1); its
// letters decide the SMS encoding, because one character outside GSM-7 turns
// the whole message into UCS-2.
const (
	standInGSM = "x" // in GSM-7, and in no composed form with a neighbour
	standInUCS = "ş" // outside GSM-7: what Turkish names are made of
)

// FirstNames is what the CRM knows of the first names of the people one channel
// reaches: what the worst-case message is sized with.
type FirstNames struct {
	// MaxLen is the longest first name, in characters.
	MaxLen int
	// NonGSM is how many of them have a character outside GSM-7 (ç, ğ, ı, İ,
	// ş...), whose SMS is therefore UCS-2. Nil means unknown: an audience
	// counted before the CRM reported it, which is not the same as none.
	NonGSM *int
}

// wide reports whether the worst-case SMS must be sized as UCS-2 because of the
// names: some have a character outside GSM-7, or nobody knows, and the safer
// answer is assumed.
func (f FirstNames) wide() bool { return f.NonGSM == nil || *f.NonGSM > 0 }

// NamesEffect says what the audience's names did to the encoding of the
// worst-case SMS.
type NamesEffect int

const (
	// NamesNoEffect means the encoding is what the text alone gives.
	NamesNoEffect NamesEffect = iota
	// NamesNonGSM means the text alone is GSM-7, but some recipients' names
	// have a character outside GSM-7, so for them the SMS is UCS-2.
	NamesNonGSM
	// NamesUnknown is NamesNonGSM assumed, because the audience's names were
	// never checked.
	NamesUnknown
)

// SMSWorst is the SMS as it goes out to the recipient it costs most: the
// longest first name, and for a name with a character outside GSM-7 the UCS-2
// encoding.
type SMSWorst struct {
	// Text is the worst-case render, in NFC.
	Text string
	// Chars is its length in characters: the number the SMS limit (C1) is
	// checked against, whatever the encoding.
	Chars int
	// Info is how Text is encoded and split. When the names, not the text,
	// force UCS-2 (Effect is not NamesNoEffect) its NonGSM is empty: no
	// character of the text is the cause.
	Info   SMSInfo
	Effect NamesEffect
}

// WorstRender renders t for the recipient it is longest for: the first name
// takes firstNameLen characters and every other variable the catalog's longest
// value, never less than the variable's fallback (what a recipient with no
// value gets). The letters are a plain GSM-7 one, which suits every text that
// has no encoding to worry about; WorstSMS is for the SMS.
func (t Template) WorstRender(firstNameLen int) string {
	return t.worstRender(firstNameLen, standInGSM)
}

func (t Template) worstRender(firstNameLen int, letter string) string {
	values := make(map[string]string)
	for _, p := range t.parts {
		if !p.isVar() {
			continue
		}
		n, l := p.maxLen, standInGSM
		if p.name == VarFirstName {
			n, l = max(firstNameLen, p.fallbackLen), letter
		}
		values[p.name] = strings.Repeat(l, n)
	}
	return t.Render(values)
}

// WorstSMS is the worst-case render of t as an SMS, for the audience the first
// names describe. When the text alone is GSM-7 and some recipients' names have
// a character outside GSM-7, or it is not known, the worst case is the render
// with such a name: UCS-2, 70 characters per part, and parts and units to match.
// A text that does not use the first name is not affected by it.
func (t Template) WorstSMS(first FirstNames) SMSWorst {
	plain := t.WorstRender(first.MaxLen)
	info := AnalyzeSMS(plain)
	out := SMSWorst{Text: plain, Info: info}

	if info.Encoding == EncodingGSM7 && first.wide() {
		if wide := t.worstRender(first.MaxLen, standInUCS); wide != plain {
			out.Text, out.Info = wide, AnalyzeSMS(wide)
			// The stand-in is not in the text; naming it would blame a letter
			// nobody wrote.
			out.Info.NonGSM = []string{}
			out.Effect = NamesNonGSM
			if first.NonGSM == nil {
				out.Effect = NamesUnknown
			}
		}
	}
	out.Chars = utf8.RuneCountInString(out.Text)
	return out
}
