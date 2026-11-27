package content_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/content"
)

func validateChannels(d content.Draft, sms, email bool, smsMax, emailMax int) []content.Issue {
	return content.ValidateChannels(d, content.DefaultVars(), content.DefaultLimits(), sms, email, smsMax, emailMax)
}

func TestValidateChannelsChecksOnlyTheSelectedChannels(t *testing.T) {
	broken := content.Draft{
		SMSBody:      strings.Repeat("a", 200), // too long
		EmailSubject: "",                       // empty
		EmailBody:    "Merhaba {{last_name}}",  // unknown variable
	}

	t.Run("sms only: the email fields are never looked at", func(t *testing.T) {
		d := broken
		d.SMSBody = okDraft().SMSBody
		if issues := validateChannels(d, true, false, 10, 10); len(issues) != 0 {
			t.Errorf("issues = %+v, want none", issues)
		}
	})
	t.Run("email only: the sms body is never looked at", func(t *testing.T) {
		d := okDraft()
		d.SMSBody = broken.SMSBody
		if issues := validateChannels(d, false, true, 10, 10); len(issues) != 0 {
			t.Errorf("issues = %+v, want none", issues)
		}
	})
	t.Run("neither channel", func(t *testing.T) {
		if issues := validateChannels(broken, false, false, 10, 10); issues != nil {
			t.Errorf("issues = %+v, want nil", issues)
		}
	})
	t.Run("a selected channel's empty field is an issue", func(t *testing.T) {
		d := okDraft()
		d.EmailSubject = "  "
		issues := validateChannels(d, true, true, 10, 10)
		if len(issues) != 1 || issues[0].Field != content.FieldEmailSubject || issues[0].Code != content.CodeEmpty {
			t.Errorf("issues = %+v, want one empty email_subject", issues)
		}
	})
}

func TestValidateChannelsSizesEachChannelWithItsOwnLongestName(t *testing.T) {
	d := okDraft()
	d.SMSBody = strings.Repeat("a", 151) + "{{first_name}}"     // 158 with "Merhaba", 163 with 12, 156+... see below
	d.EmailSubject = strings.Repeat("s", 70) + "{{first_name}}" // 77 with "Merhaba", 82 with 12, 75 with 5 -> 77

	t.Run("an sms that fits the sms audience but not the email audience", func(t *testing.T) {
		// SMS names are at most 5 characters (the fallback, 7, reserves more),
		// so 151+7 = 158 fits; the email audience's 12 would make it 163.
		issues := validateChannels(d, true, false, 5, 12)
		if len(issues) != 0 {
			t.Errorf("issues = %+v, want none: email's longer names are not sms recipients'", issues)
		}
	})
	t.Run("the email subject is sized with the email audience's name", func(t *testing.T) {
		issues := validateChannels(d, true, true, 5, 12)
		want := []content.Issue{{
			Field: content.FieldEmailSubject, Code: content.CodeTooLongWorstCase,
			Message: issues0Message(issues), Limit: 80, Actual: 82,
		}}
		if diff := cmp.Diff(want, issues); diff != "" {
			t.Errorf("issues (-want +got):\n%s", diff)
		}
	})
	t.Run("the email body too, and the sms body with the sms name", func(t *testing.T) {
		d := okDraft()
		d.SMSBody = strings.Repeat("a", 151) + "{{first_name}}"
		d.EmailBody = strings.Repeat("b", 4990) + "{{first_name}}"
		issues := validateChannels(d, true, true, 12, 5)
		// sms: 151 + 12 = 163 over 160; email body: 4990 + 7 (fallback) = 4997 fits.
		if len(issues) != 1 || issues[0].Field != content.FieldSMSBody || issues[0].Actual != 163 {
			t.Errorf("issues = %+v, want one sms_body of 163", issues)
		}
	})
	t.Run("a bigger name on the other channel changes nothing", func(t *testing.T) {
		a := validateChannels(d, true, true, 5, 5)
		b := validateChannels(d, true, true, 5, 12)
		if len(a) != 0 || len(b) != 1 {
			t.Fatalf("a = %+v, b = %+v; want none and one", a, b)
		}
		if again := validateChannels(d, true, false, 5, 99); len(again) != 0 {
			t.Errorf("sms-only with a huge email name: issues = %+v, want none", again)
		}
	})
}

func issues0Message(issues []content.Issue) string {
	if len(issues) == 0 {
		return ""
	}
	return issues[0].Message
}

// With one name length for both channels, ValidateChannels is Validate with
// the unselected channels' fields left out: same issues, same order.
func TestValidateChannelsAgreesWithValidate(t *testing.T) {
	drafts := map[string]content.Draft{
		"valid":              okDraft(),
		"sms too long":       {SMSBody: strings.Repeat("a", 161), EmailSubject: okDraft().EmailSubject, EmailBody: okDraft().EmailBody},
		"sms worst case":     {SMSBody: strings.Repeat("a", 151) + "{{first_name}}", EmailSubject: okDraft().EmailSubject, EmailBody: okDraft().EmailBody},
		"subject worst case": {SMSBody: okDraft().SMSBody, EmailSubject: strings.Repeat("s", 70) + "{{first_name}}", EmailBody: okDraft().EmailBody},
		"unknown variable":   {SMSBody: "Selam {{last_name}}", EmailSubject: "{{first_name}}", EmailBody: "Merhaba {{nope}}"},
		"broken syntax":      {SMSBody: "Selam {{first_name", EmailSubject: "x }} y", EmailBody: "ok"},
		"empty fields":       {},
		"everything wrong": {
			SMSBody: strings.Repeat("a", 170) + "{{x}}", EmailSubject: strings.Repeat("s", 90), EmailBody: " ",
		},
	}
	for name, d := range drafts {
		for _, n := range []int{0, 3, 10, 14} {
			want := content.Validate(d, content.DefaultVars(), content.DefaultLimits(), content.MaxLens{"first_name": n})
			got := validateChannels(d, true, true, n, n)
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("%s, name length %d: ValidateChannels differs from Validate (-want +got):\n%s", name, n, diff)
			}
		}
	}
}
