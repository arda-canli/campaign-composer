package proposal_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/content"
)

// content.ValidateAlt repeats the primary copy's copy-mismatch rule under the
// alt_ field names (the proposal package imports content, not the reverse).
// This pins the two to report the same fields for every channel selection and
// every blanked field.
func TestCopyMismatchParityWithContentValidateAlt(t *testing.T) {
	selections := []struct {
		name       string
		channels   []any
		sms, email bool
	}{
		{"sms", []any{"sms"}, true, false},
		{"email", []any{"email"}, false, true},
		{"both", []any{"sms", "email"}, true, true},
	}
	fields := []string{"sms_body", "email_subject", "email_body"}
	for _, sel := range selections {
		for mask := 0; mask < 1<<len(fields); mask++ {
			in := validInput()
			in["channels"] = sel.channels
			alt := content.Alt{Language: "en", SMSBody: "Hi", EmailSubject: "S", EmailBody: "B"}
			for i, f := range fields {
				if mask&(1<<i) != 0 {
					in[f] = ""
					switch f {
					case "sms_body":
						alt.SMSBody = ""
					case "email_subject":
						alt.EmailSubject = ""
					case "email_body":
						alt.EmailBody = ""
					}
				}
			}
			_, issues, err := validate(t, newCounter(), in, exampleBrief)
			if err != nil {
				t.Fatal(err)
			}
			var want []string
			for _, is := range issues {
				if is.Code == "copy_mismatch" {
					want = append(want, "alt_"+is.Field)
				}
			}
			var got []string
			for _, is := range content.ValidateAlt(alt, "tr", content.DefaultVars(), content.DefaultLimits(), sel.sms, sel.email, 10, 10) {
				if is.Code == content.CodeCopyMismatch {
					got = append(got, is.Field)
				}
			}
			if alt == (content.Alt{Language: "en"}) {
				continue // an alternate with no copy at all is "none", not a mismatch
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("%s, blanked mask %03b (-proposal +alt):\n%s", sel.name, mask, diff)
			}
		}
	}
}
