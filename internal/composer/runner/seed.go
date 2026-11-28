package runner

import (
	"strings"
	"unicode/utf8"
)

// maxSeedRunes is the engine's limit for a brief, message or answer. The
// seeded brief of a fresh conversation has to fit it, because it goes in as
// the brief.
const maxSeedRunes = 1000

// minKeepRunes is the least a field of the context is cut down to. When the
// message leaves less room than that, the context is dropped and the message
// goes alone: the marketer's words matter more than what Claude wrote.
const minKeepRunes = 24

const (
	seedDraftHeader = "The current draft (made earlier, before a system update):"
	seedSayLabel    = "The marketer now says: "
)

// seedDraft is the draft as the marketer sees it.
type seedDraft struct {
	Name, Description, SMS, Subject, Body string
	// The alternate-language copy, empty when there is none.
	AltLanguage, AltSMS, AltSubject, AltBody string
}

// buildSeed writes the brief of a fresh conversation that replaces one whose
// turns can no longer be replayed: the original brief, the draft as it
// stands, and what the marketer says now. Claude then refines the draft and
// does not start over.
//
// It never exceeds maxSeedRunes. The message is kept whole; when the rest
// does not fit, the longest field is cut first, so the short ones (the name,
// the SMS) outlive the long ones (the email body).
func buildSeed(brief string, d seedDraft, text string) string {
	fields := []*string{&brief, &d.Name, &d.Description, &d.SMS, &d.Subject, &d.Body, &d.AltSMS, &d.AltSubject, &d.AltBody}
	for {
		out := assembleSeed(brief, d, text)
		over := utf8.RuneCountInString(out) - maxSeedRunes
		if over <= 0 {
			return out
		}
		longest := fields[0]
		for _, f := range fields[1:] {
			if utf8.RuneCountInString(*f) > utf8.RuneCountInString(*longest) {
				longest = f
			}
		}
		n := utf8.RuneCountInString(*longest)
		if n <= minKeepRunes {
			return text
		}
		*longest = clipRunes(*longest, max(minKeepRunes, n-over))
	}
}

func assembleSeed(brief string, d seedDraft, text string) string {
	var parts []string
	if brief != "" {
		parts = append(parts, brief)
	}
	var lines []string
	for _, f := range []struct{ label, value string }{
		{"name", d.Name}, {"audience", d.Description}, {"sms", d.SMS}, {"email subject", d.Subject}, {"email body", d.Body},
		{"alt language", d.AltLanguage}, {"alt sms", d.AltSMS}, {"alt email subject", d.AltSubject}, {"alt email body", d.AltBody},
	} {
		if f.value != "" {
			lines = append(lines, "- "+f.label+": "+f.value)
		}
	}
	if len(lines) > 0 {
		parts = append(parts, seedDraftHeader+"\n"+strings.Join(lines, "\n"))
	}
	parts = append(parts, seedSayLabel+text)
	return strings.Join(parts, "\n\n")
}

// clipRunes shortens s to n runes, the last of them an ellipsis.
func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
