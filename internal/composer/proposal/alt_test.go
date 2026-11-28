package proposal_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
)

// mixedCounter is a count whose audience speaks Turkish and English.
func mixedCounter() *fakeCounter {
	c := newCounter()
	c.count.Languages = []crmclient.LanguageCount{
		{Language: "en", Total: 300, SMS: 250, Email: 280},
		{Language: "tr", Total: 984, SMS: 850, Email: 920},
	}
	return c
}

func withAlt(in obj) obj {
	in["alt_language"] = "en"
	in["alt_sms_body"] = "Hi {{first_name}}, your cart is waiting! 30% off."
	in["alt_email_subject"] = "{{first_name}}, your cart is waiting"
	in["alt_email_body"] = "Hello {{first_name}},\n\nThere is 30% off the items in your cart today."
	return in
}

func TestValidateAltCopyIsCarriedThrough(t *testing.T) {
	p, issues, err := validate(t, mixedCounter(), withAlt(validInput()), caseBrief)
	if err != nil || len(issues) != 0 {
		t.Fatalf("err = %v, issues = %+v; want neither", err, issues)
	}
	want := &domain.AltCopy{
		Language: "en", SMSBody: "Hi {{first_name}}, your cart is waiting! 30% off.",
		EmailSubject: "{{first_name}}, your cart is waiting",
		EmailBody:    "Hello {{first_name}},\n\nThere is 30% off the items in your cart today.",
	}
	if diff := cmp.Diff(want, p.AltCopy); diff != "" {
		t.Errorf("AltCopy (-want +got):\n%s", diff)
	}
	if p.Language != "tr" {
		t.Errorf("Language = %q, want tr", p.Language)
	}
}

func TestValidateNoAltCopyWhenTheAudienceSpeaksOneLanguage(t *testing.T) {
	c := newCounter()
	c.count.Languages = []crmclient.LanguageCount{{Language: "tr", Total: 1284, SMS: 1100, Email: 1200}}
	p, issues, err := validate(t, c, validInput(), caseBrief)
	if err != nil || len(issues) != 0 {
		t.Fatalf("err = %v, issues = %+v; want neither", err, issues)
	}
	if p.AltCopy != nil {
		t.Errorf("AltCopy = %+v, want nil when alt_language is empty", p.AltCopy)
	}
}

func TestValidateUnknownLanguagesAreNotAnIssue(t *testing.T) {
	// newCounter's Languages is nil: the CRM did not say.
	_, issues, err := validate(t, newCounter(), validInput(), caseBrief)
	if err != nil || len(issues) != 0 {
		t.Fatalf("err = %v, issues = %+v; want neither", err, issues)
	}
}

func TestValidateMissingLanguageCopy(t *testing.T) {
	_, issues, err := validate(t, mixedCounter(), validInput(), caseBrief)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"alt_language missing_language_copy"}, keys(issues)); diff != "" {
		t.Fatalf("issues (-want +got):\n%s", diff)
	}
	msg := issues[0].Message
	for _, want := range []string{`"en"`, "250", "280", "alt_sms_body"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q lacks %q", msg, want)
		}
	}
}

func TestValidateMissingLanguageCopyCountsOnlySelectedChannels(t *testing.T) {
	in := validInput()
	in["channels"] = []any{"sms"}
	in["email_subject"], in["email_body"] = "", ""
	_, issues, err := validate(t, mixedCounter(), in, caseBrief)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"alt_language missing_language_copy"}, keys(issues)); diff != "" {
		t.Fatalf("issues (-want +got):\n%s", diff)
	}
	if msg := issues[0].Message; !strings.Contains(msg, "250") || strings.Contains(msg, "280") {
		t.Errorf("message %q should count the SMS audience only", msg)
	}
}

func TestValidateLanguageWithNoConsentedReachIsNotMissing(t *testing.T) {
	c := newCounter()
	c.count.Languages = []crmclient.LanguageCount{
		{Language: "en", Total: 40, SMS: 0, Email: 0},
		{Language: "tr", Total: 1284, SMS: 1100, Email: 1200},
	}
	if _, issues, err := validate(t, c, validInput(), caseBrief); err != nil || len(issues) != 0 {
		t.Fatalf("err = %v, issues = %+v; want neither", err, issues)
	}
}

func TestValidateAltCopyChecks(t *testing.T) {
	cases := []struct {
		name string
		mut  func(obj)
		want []string
	}{
		{"sms over the limit", func(in obj) { in["alt_sms_body"] = strings.Repeat("a", 161) }, []string{"alt_sms_body too_long"}},
		{"subject over the limit", func(in obj) { in["alt_email_subject"] = strings.Repeat("a", 81) }, []string{"alt_email_subject too_long"}},
		{"unknown variable", func(in obj) { in["alt_sms_body"] = "Hi {{surname}}" }, []string{"alt_sms_body unknown_variable"}},
		{"alt sms missing while sms is a channel", func(in obj) { in["alt_sms_body"] = "" }, []string{"alt_sms_body copy_mismatch", "alt_language missing_language_copy"}},
		{"alt text without a language", func(in obj) { in["alt_language"] = "" }, []string{"alt_language invalid", "alt_language missing_language_copy"}},
		{"alt language equals the primary", func(in obj) { in["alt_language"] = "tr" }, []string{"alt_language invalid", "alt_language missing_language_copy"}},
		{"unknown alt language", func(in obj) { in["alt_language"] = "de" }, []string{"alt_language invalid", "alt_language missing_language_copy"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := withAlt(validInput())
			tc.mut(in)
			_, issues, err := validate(t, mixedCounter(), in, caseBrief)
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tc.want, keys(issues)); diff != "" {
				t.Errorf("issues (-want +got):\n%s", diff)
			}
		})
	}
}

func TestValidateAltForALanguageNobodySpeaksWarns(t *testing.T) {
	c := newCounter()
	c.count.Languages = []crmclient.LanguageCount{{Language: "tr", Total: 1284, SMS: 1100, Email: 1200}}
	p, issues, err := validate(t, c, withAlt(validInput()), caseBrief)
	if err != nil || len(issues) != 0 {
		t.Fatalf("err = %v, issues = %+v; want neither", err, issues)
	}
	if got := codes(p.Warnings); !contains(got, "alt_language_unused") {
		t.Errorf("warnings = %v, want alt_language_unused", got)
	}
}

func TestValidateAltForAKnownLanguageDoesNotWarn(t *testing.T) {
	p, _, _ := validate(t, mixedCounter(), withAlt(validInput()), caseBrief)
	if got := codes(p.Warnings); contains(got, "alt_language_unused") {
		t.Errorf("warnings = %v, want no alt_language_unused", got)
	}
}

func TestValidateAltFieldsMustBeStrings(t *testing.T) {
	in := withAlt(validInput())
	in["alt_sms_body"] = 5
	_, issues, err := validate(t, mixedCounter(), in, caseBrief)
	if err != nil {
		t.Fatal(err)
	}
	if got := keys(issues); !contains(got, "alt_sms_body invalid_json_field") {
		t.Errorf("issues = %v, want alt_sms_body invalid_json_field", got)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
