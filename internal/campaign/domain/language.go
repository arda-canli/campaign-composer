package domain

import (
	"slices"
	"strings"
)

// AltCopy is a campaign's copy in the other language (D-024). Recipients whose
// language is Language get it instead of the primary copy, one whole channel
// at a time.
type AltCopy struct {
	Language     string `json:"language"`
	SMSBody      string `json:"sms_body"`
	EmailSubject string `json:"email_subject"`
	EmailBody    string `json:"email_body"`
}

// ChannelCopy is the copy chosen for one channel: SMS fills SMSBody, email
// fills EmailSubject and EmailBody, and the other fields stay empty.
type ChannelCopy struct {
	SMSBody      string
	EmailSubject string
	EmailBody    string
	// Language is the language of the copy chosen: the alternate's, or the
	// campaign's own, which is "" when unknown.
	Language string
}

func filled(s string) bool { return strings.TrimSpace(s) != "" }

// covers reports whether the alternate holds the whole copy of a channel:
// the SMS text, or the email subject and body together.
func (a *AltCopy) covers(ch Channel) bool {
	switch ch {
	case ChannelSMS:
		return filled(a.SMSBody)
	case ChannelEmail:
		return filled(a.EmailSubject) && filled(a.EmailBody)
	}
	return false
}

func primaryCopy(c Campaign, ch Channel) ChannelCopy {
	out := ChannelCopy{Language: c.Language}
	switch ch {
	case ChannelSMS:
		out.SMSBody = c.SMSBody
	case ChannelEmail:
		out.EmailSubject, out.EmailBody = c.EmailSubject, c.EmailBody
	}
	return out
}

// CopyFor picks the copy of a channel for a recipient who speaks language. It
// is the alternate's when there is one for that language and it has the
// channel's whole copy, and the primary copy otherwise. It never mixes fields
// of the two, so a half-written alternate email falls back as a whole. Both
// the materialise render guard and the sender use it, so they cannot disagree.
func CopyFor(c Campaign, language string, ch Channel) ChannelCopy {
	if a := c.AltCopy; a != nil && language != "" && language == a.Language && a.covers(ch) {
		out := ChannelCopy{Language: a.Language}
		switch ch {
		case ChannelSMS:
			out.SMSBody = a.SMSBody
		case ChannelEmail:
			out.EmailSubject, out.EmailBody = a.EmailSubject, a.EmailBody
		}
		return out
	}
	return primaryCopy(c, ch)
}

// UncoveredLanguages lists, sorted, the languages with at least one customer
// consented on an enabled channel that get neither the primary copy nor a
// complete alternate. A language counts by the SMS number when sms is on and
// the email number when email is on. langs nil means unknown and gives nil. An
// unknown primary ("") covers nothing.
func UncoveredLanguages(langs []LanguageCount, primary string, alt *AltCopy, sms, email bool) []string {
	if langs == nil {
		return nil
	}
	altCovers := alt != nil && (!sms || alt.covers(ChannelSMS)) && (!email || alt.covers(ChannelEmail))
	var out []string
	for _, l := range langs {
		reached := (sms && l.SMS > 0) || (email && l.Email > 0)
		if !reached || (primary != "" && l.Language == primary) || (altCovers && l.Language == alt.Language) {
			continue
		}
		out = append(out, l.Language)
	}
	slices.Sort(out)
	return out
}
