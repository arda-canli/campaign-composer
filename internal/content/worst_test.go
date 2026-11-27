package content_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/arda-canli/campaign-composer/internal/content"
)

func parse(t *testing.T, src string) content.Template {
	t.Helper()
	tpl, issues := content.Parse(src, content.DefaultVars())
	if len(issues) > 0 {
		t.Fatalf("Parse(%q): %+v", src, issues)
	}
	return tpl
}

func count(n int) *int { return &n }

func show(n *int) string {
	if n == nil {
		return "unknown"
	}
	return strconv.Itoa(*n)
}

// GSMChars is what the CRM builds its predicate from, so it must be exactly the
// alphabet AnalyzeSMS judges by: every character of it is GSM-7, none is the
// escape, and there are 127 basic characters and 10 extension ones.
func TestGSMChars_IsTheWholeAlphabetOnce(t *testing.T) {
	seen := map[rune]bool{}
	for _, r := range content.GSMChars() {
		if seen[r] {
			t.Errorf("%U appears twice", r)
		}
		seen[r] = true
		if got := content.AnalyzeSMS(string(r)); got.Encoding != content.EncodingGSM7 {
			t.Errorf("%U is in GSMChars but AnalyzeSMS calls it %s", r, got.Encoding)
		}
	}
	if len(seen) != 127+10 {
		t.Errorf("GSMChars has %d distinct characters, want 137 (127 basic + 10 extension)", len(seen))
	}
	if seen[0x1B] {
		t.Error("the escape (0x1B) is not a character of the alphabet")
	}
	// The other way round: every character the sibling test table lists is here.
	for _, r := range append(append([]rune{}, gsmBasic...), gsmExtension...) {
		if !seen[r] {
			t.Errorf("%U is a GSM-7 character but GSMChars lacks it", r)
		}
	}
}

// The case the stand-in 'x' got wrong: a GSM-7 template sent to people whose
// names have ş, ğ, ı or İ goes out as UCS-2, at 70 characters per part.
func TestWorstSMS_AGSMTemplateIsUCS2WhenNamesHaveNonGSMLetters(t *testing.T) {
	// 150 characters with a 12-letter name: one GSM-7 part, three UCS-2 parts.
	tpl := parse(t, strings.Repeat("a", 138)+"{{first_name}}")

	got := tpl.WorstSMS(content.FirstNames{MaxLen: 12, NonGSM: count(3)})

	if got.Info.Encoding != content.EncodingUCS2 || got.Info.Units != 150 || got.Info.Parts != 3 || got.Info.PerPart != 67 {
		t.Errorf("info = %+v, want UCS-2, 150 units, 3 parts of 67", got.Info)
	}
	if got.Chars != 150 || utf8.RuneCountInString(got.Text) != 150 {
		t.Errorf("chars = %d, text has %d: the character count must not depend on the encoding", got.Chars, utf8.RuneCountInString(got.Text))
	}
	if got.Effect != content.NamesNonGSM {
		t.Errorf("effect = %v, want NamesNonGSM: the names, not the text, forced UCS-2", got.Effect)
	}
	if len(got.Info.NonGSM) != 0 {
		t.Errorf("NonGSM = %q, want none: no character of the text forces UCS-2, a name does", got.Info.NonGSM)
	}
}

// Without such names nothing changes: same text, same encoding, GSM-7.
func TestWorstSMS_IsUnchangedWhenNoNameHasANonGSMLetter(t *testing.T) {
	tpl := parse(t, strings.Repeat("a", 138)+"{{first_name}}")

	got := tpl.WorstSMS(content.FirstNames{MaxLen: 12, NonGSM: count(0)})

	if got.Info.Encoding != content.EncodingGSM7 || got.Info.Units != 150 || got.Info.Parts != 1 || got.Info.PerPart != 160 {
		t.Errorf("info = %+v, want GSM-7, 150 septets, 1 part", got.Info)
	}
	if got.Effect != content.NamesNoEffect {
		t.Errorf("effect = %v, want NamesNoEffect", got.Effect)
	}
}

// An audience counted before the CRM reported non-GSM names is unknown, not
// clean: the safer UCS-2 is assumed, and the result says that it was assumed.
func TestWorstSMS_UnknownNamesAssumeUCS2AndSaySo(t *testing.T) {
	tpl := parse(t, strings.Repeat("a", 138)+"{{first_name}}")

	got := tpl.WorstSMS(content.FirstNames{MaxLen: 12, NonGSM: nil})

	if got.Info.Encoding != content.EncodingUCS2 || got.Info.Parts != 3 {
		t.Errorf("info = %+v, want UCS-2 in 3 parts", got.Info)
	}
	if got.Effect != content.NamesUnknown {
		t.Errorf("effect = %v, want NamesUnknown", got.Effect)
	}
}

// Names only matter to a template that uses them, and a text that is UCS-2 by
// itself is UCS-2 whatever the names are.
func TestWorstSMS_NamesDoNotChangeWhatTheyDoNotTouch(t *testing.T) {
	tests := []struct {
		name       string
		src        string
		names      content.FirstNames
		wantEnc    content.Encoding
		wantEffect content.NamesEffect
		wantNonGSM []string
	}{
		{"no variable, non-GSM names", "Sepetin seni bekliyor", content.FirstNames{MaxLen: 12, NonGSM: count(9)}, content.EncodingGSM7, content.NamesNoEffect, nil},
		{"no variable, unknown names", "Sepetin seni bekliyor", content.FirstNames{MaxLen: 12}, content.EncodingGSM7, content.NamesNoEffect, nil},
		{"UCS-2 text, non-GSM names", "Sepetin seni bekliyor ışık {{first_name}}", content.FirstNames{MaxLen: 12, NonGSM: count(9)}, content.EncodingUCS2, content.NamesNoEffect, []string{"ı", "ş"}},
		{"UCS-2 text, no such names", "Sepetin seni bekliyor ışık {{first_name}}", content.FirstNames{MaxLen: 12, NonGSM: count(0)}, content.EncodingUCS2, content.NamesNoEffect, []string{"ı", "ş"}},
		{"extension characters stay GSM-7", "100€ {{first_name}}", content.FirstNames{MaxLen: 12, NonGSM: count(0)}, content.EncodingGSM7, content.NamesNoEffect, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parse(t, tc.src).WorstSMS(tc.names)

			if got.Info.Encoding != tc.wantEnc || got.Effect != tc.wantEffect {
				t.Errorf("encoding, effect = %s, %v; want %s, %v", got.Info.Encoding, got.Effect, tc.wantEnc, tc.wantEffect)
			}
			if !slices.Equal(got.Info.NonGSM, append([]string{}, tc.wantNonGSM...)) {
				t.Errorf("NonGSM = %q, want %q", got.Info.NonGSM, tc.wantNonGSM)
			}
		})
	}
}

// lengthTheLimitSees is the number Validate reports for src when the limit is
// zero, so that every length is over it: the length the limit is checked
// against, for the audience whose longest first name has maxLen characters. A
// name shorter than the fallback still reserves the fallback.
func lengthTheLimitSees(t *testing.T, src string, maxLen int) int {
	t.Helper()
	issues := content.Validate(content.Draft{SMSBody: src, EmailSubject: "s", EmailBody: "b"}, content.DefaultVars(),
		content.Limits{SMSBody: 0, EmailSubject: 1, EmailBody: 1}, content.MaxLens{content.VarFirstName: maxLen})
	if len(issues) != 1 || issues[0].Field != content.FieldSMSBody {
		t.Fatalf("Validate(%q, limit 0) = %+v, want one sms_body issue", src, issues)
	}
	return issues[0].Actual
}

// One measure: the number of characters of the worst-case text is the number
// the limits are checked against, for every combination of names and template.
func TestWorstSMS_CharsAreTheNumberTheLimitIsCheckedAgainst(t *testing.T) {
	sources := []string{
		"{{first_name}}", "Selam {{first_name}}!", "{{first_name}} {{first_name}} {{first_name}}",
		"Merhaba İndirim {{first_name}}", "no variables here", "{{ first_name }}€",
	}
	for _, src := range sources {
		tpl := parse(t, src)
		for _, maxLen := range []int{0, 3, 7, 12, 50} {
			for _, nonGSM := range []*int{nil, count(0), count(4)} {
				got := tpl.WorstSMS(content.FirstNames{MaxLen: maxLen, NonGSM: nonGSM})
				want := lengthTheLimitSees(t, src, maxLen)
				if got.Chars != want || utf8.RuneCountInString(got.Text) != want {
					t.Errorf("%q, longest name %d, non-GSM %s: chars %d, text %d, limit check %d", src, maxLen, show(nonGSM), got.Chars, utf8.RuneCountInString(got.Text), want)
				}
			}
		}
	}
}

// WorstRender is the same text for the channels that have no encoding.
func TestWorstRender_SizesEveryVariableAtItsLongestKnownValue(t *testing.T) {
	tpl := parse(t, "Selam {{first_name}}!")

	if got := tpl.WorstRender(9); got != "Selam xxxxxxxxx!" {
		t.Errorf("WorstRender(9) = %q", got)
	}
	// Shorter than the fallback ("Merhaba", 7): the fallback's length.
	if got := utf8.RuneCountInString(tpl.WorstRender(2)); got != len("Selam !")+7 {
		t.Errorf("WorstRender(2) has %d characters, want the fallback's %d", got, len("Selam !")+7)
	}
}
