package demo

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/arda-canli/campaign-composer/internal/content"
)

var (
	allLanguages = []language{langTR, langEN}
	allThemes    = []theme{themeCart, themeGeneral}
	allVariants  = []variant{variantStandard, variantShort, variantFriendly}
)

// Row 7: every variant of every language and theme, with and without an
// offer, passes the content rules for the longest first name the spec allows.
func TestEveryTemplateFitsTheLimitsForA20CharacterName(t *testing.T) {
	name := strings.Repeat("ş", 20) // the widest: a Turkish letter in every position
	vars := content.DefaultVars()

	for _, l := range allLanguages {
		for _, th := range allThemes {
			for _, v := range allVariants {
				// 100 is the widest percentage: "%100" is one character more than "%30".
				for _, discount := range []int{0, 30, 100} {
					id := fmt.Sprintf("%s/theme%d/variant%d/discount%d", l, th, v, discount)
					c := renderCopy(l, th, v, discount)

					for _, slot := range []string{"<offer>", "<tag>", "%!", "%d"} {
						for _, s := range []string{c.sms, c.subject, c.body} {
							if strings.Contains(s, slot) {
								t.Errorf("%s: %q still has the slot or format residue %q", id, s, slot)
							}
						}
					}
					d := content.Draft{SMSBody: c.sms, EmailSubject: c.subject, EmailBody: c.body}
					for _, is := range content.Validate(d, vars, content.DefaultLimits(), content.MaxLens{content.VarFirstName: 20}) {
						t.Errorf("%s: %s: %s (%d/%d)", id, is.Field, is.Message, is.Actual, is.Limit)
					}

					// Render with the name explicitly, as a second opinion on Validate.
					for field, limit := range map[string]int{c.sms: 160, c.subject: 80} {
						tpl, issues := content.Parse(field, vars)
						if len(issues) > 0 {
							t.Fatalf("%s: %q: %v", id, field, issues)
						}
						if n := utf8.RuneCountInString(tpl.Render(map[string]string{content.VarFirstName: name})); n > limit {
							t.Errorf("%s: %q renders to %d characters, limit %d", id, field, n, limit)
						}
					}
					if !strings.Contains(c.sms, "{{first_name}}") || !strings.Contains(c.subject, "{{first_name}}") || !strings.Contains(c.body, "{{first_name}}") {
						t.Errorf("%s: every text personalises with {{first_name}}", id)
					}
					pct := strconv.Itoa(discount)
					for field, text := range map[string]string{"sms": c.sms, "subject": c.subject, "body": c.body} {
						switch has := strings.Contains(text, pct); {
						case discount > 0 && !has:
							t.Errorf("%s: the %s %q lacks the discount", id, field, text)
						case discount == 0 && strings.Contains(text, "%"):
							t.Errorf("%s: the %s %q mentions a discount the brief did not give", id, field, text)
						}
					}
				}
			}
		}
	}
}

// The SMS template without its name must leave room for 20 characters.
func TestSMSTemplatesLeaveRoomForTheName(t *testing.T) {
	for _, l := range allLanguages {
		for _, th := range allThemes {
			for _, v := range allVariants {
				c := renderCopy(l, th, v, 100)
				if c.sms == "" {
					t.Fatalf("%s/%d/%d: no sms template", l, th, v)
				}
				bare := strings.ReplaceAll(c.sms, "{{first_name}}", "")
				if n := utf8.RuneCountInString(bare); n > 140 {
					t.Errorf("%s/%d/%d: %d characters before the name, want at most 140", l, th, v, n)
				}
			}
		}
	}
}

// Shorter means shorter, warmer means longer, in every language and theme.
func TestVariantsDifferInTheWayTheirNamesSay(t *testing.T) {
	for _, l := range allLanguages {
		for _, th := range allThemes {
			std, short, friendly := renderCopy(l, th, variantStandard, 30), renderCopy(l, th, variantShort, 30), renderCopy(l, th, variantFriendly, 30)
			if len(short.sms) >= len(std.sms) || len(short.body) >= len(std.body) {
				t.Errorf("%s/%d: the short variant is not shorter than the standard one", l, th)
			}
			if len(friendly.body) <= len(std.body) {
				t.Errorf("%s/%d: the friendly body is not longer than the standard one", l, th)
			}
			if std.sms == friendly.sms || std.sms == short.sms || short.sms == friendly.sms {
				t.Errorf("%s/%d: two variants share the same sms", l, th)
			}
		}
	}
}

// The copy never invents what the brief did not give.
func TestTemplatesInventNoCodesOrDeadlines(t *testing.T) {
	banned := []string{"kod", "code", "bugün", "today", "yarın", "tomorrow", "hafta", "week", "saat", "hour", "son gün", "last day", "http", "www", "ücretsiz", "free", "kargo", "shipping"}
	for _, l := range allLanguages {
		for _, th := range allThemes {
			for _, v := range allVariants {
				c := renderCopy(l, th, v, 30)
				if c.sms == "" || c.subject == "" || c.body == "" {
					t.Fatalf("%s/%d/%d: a template is missing: %+v", l, th, v, c)
				}
				for _, s := range []string{c.sms, c.subject, c.body} {
					low := strings.ToLower(s)
					for _, b := range banned {
						if strings.Contains(low, b) {
							t.Errorf("%s/%d/%d: %q contains %q", l, th, v, s, b)
						}
					}
				}
			}
		}
	}
}

// An unknown value falls back to the standard Turkish cart copy, never to
// nothing: a bug elsewhere must not put empty copy in front of a marketer.
func TestUnknownValuesFallBackToTheStandardTurkishCartCopy(t *testing.T) {
	want := renderCopy(langTR, themeCart, variantStandard, 0)
	if got := renderCopy("xx", theme(9), variant(9), 0); got != want || want.sms == "" {
		t.Errorf("fallback = %+v, want %+v", got, want)
	}
}
