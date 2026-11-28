package content_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/content"
)

type altIssue struct{ Field, Code string }

func validateAlt(a content.Alt, primary string, sms, email bool, smsMax, emailMax int) []altIssue {
	var out []altIssue
	for _, i := range content.ValidateAlt(a, primary, content.DefaultVars(), content.DefaultLimits(), sms, email, smsMax, emailMax) {
		out = append(out, altIssue{i.Field, i.Code})
	}
	return out
}

func TestValidateAlt(t *testing.T) {
	good := content.Alt{Language: "en", SMSBody: "Hi {{first_name}}, 30% off", EmailSubject: "30% off", EmailBody: "Hello {{first_name}}"}
	with := func(f func(*content.Alt)) content.Alt { a := good; f(&a); return a }

	tests := []struct {
		name       string
		alt        content.Alt
		primary    string
		sms, email bool
		smsMax     int
		want       []altIssue
	}{
		{"valid on both", good, "tr", true, true, 10, nil},
		{"all empty is no issue", content.Alt{}, "tr", true, true, 10, nil},
		{"same language as the primary", good, "en", true, true, 10, []altIssue{{"alt_language", "invalid"}}},
		{"unknown primary allows either", good, "", true, true, 10, nil},
		{"bad language", with(func(a *content.Alt) { a.Language = "de" }), "tr", true, true, 10, []altIssue{{"alt_language", "invalid"}}},
		{"copy without a language", with(func(a *content.Alt) { a.Language = "" }), "tr", true, true, 10, []altIssue{{"alt_language", "invalid"}}},
		{"language without copy", content.Alt{Language: "en"}, "tr", true, false, 10,
			[]altIssue{{"alt_sms_body", "copy_mismatch"}}},
		{"missing sms for an sms channel", with(func(a *content.Alt) { a.SMSBody = "" }), "tr", true, true, 10, []altIssue{{"alt_sms_body", "copy_mismatch"}}},
		{"missing email subject", with(func(a *content.Alt) { a.EmailSubject = " " }), "tr", true, true, 10, []altIssue{{"alt_email_subject", "copy_mismatch"}}},
		{"email text for an sms-only campaign", good, "tr", true, false, 10,
			[]altIssue{{"alt_email_subject", "copy_mismatch"}, {"alt_email_body", "copy_mismatch"}}},
		{"sms text for an email-only campaign", good, "tr", false, true, 10, []altIssue{{"alt_sms_body", "copy_mismatch"}}},
		{"sms too long after personalisation", with(func(a *content.Alt) { a.SMSBody = "Hi {{first_name}} " + strings.Repeat("a", 140) }), "tr", true, true, 20,
			[]altIssue{{"alt_sms_body", "too_long_worst_case"}}},
		{"unknown variable in the email body", with(func(a *content.Alt) { a.EmailBody = "Hi {{surname}}" }), "tr", true, true, 10,
			[]altIssue{{"alt_email_body", "unknown_variable"}}},
		{"email subject over its limit", with(func(a *content.Alt) { a.EmailSubject = strings.Repeat("s", 81) }), "tr", true, true, 10,
			[]altIssue{{"alt_email_subject", "too_long"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if diff := cmp.Diff(tc.want, validateAlt(tc.alt, tc.primary, tc.sms, tc.email, tc.smsMax, 10)); diff != "" {
				t.Errorf("issues (-want +got):\n%s", diff)
			}
		})
	}
}
