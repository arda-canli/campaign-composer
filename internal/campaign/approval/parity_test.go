package approval_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/campaign/approval"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/composer/proposal"
	"github.com/arda-canli/campaign-composer/internal/content"
	"github.com/arda-canli/campaign-composer/internal/crm/contract"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// staticCounter answers every count with one canned result.
type staticCounter struct{ c crmclient.Count }

func (s staticCounter) Count(context.Context, segment.Rule) (crmclient.Count, error) { return s.c, nil }

// The composer must never accept copy that approval later rejects, and must
// not reject copy approval would accept. Both validate the copy of the
// selected channels through content.ValidateChannels; this table feeds the
// same copy and audience to both and asserts they find the same issues.
func TestComposerAndApprovalAgreeOnContent(t *testing.T) {
	longName := strings.Repeat("a", 162) + "{{first_name}}" // 169 with the fallback "Merhaba", 171 with 9 characters
	tests := []struct {
		name                 string
		sms, subject, body   string // "" for a channel that is not used
		smsMax, emailMax     int
		wantIssues           []string // "field code"
		wantWorstCaseOfField map[string]int
	}{
		{name: "valid for both channels", sms: smsTemplate, subject: subjectTemplate, body: bodyTemplate, smsMax: 10, emailMax: 12},
		{
			name: "an sms that fits its own audience but not the email audience's",
			sms:  padded(151), subject: subjectTemplate, body: bodyTemplate, smsMax: 5, emailMax: 12,
		},
		{
			name: "an sms-only campaign ignores a huge email name",
			sms:  padded(151), smsMax: 5, emailMax: 200,
		},
		{
			name:    "an email-only campaign ignores a huge sms name",
			subject: subjectTemplate, body: bodyTemplate, smsMax: 500, emailMax: 12,
		},
		{
			name: "an sms too long for its own audience",
			sms:  padded(151), subject: subjectTemplate, body: bodyTemplate, smsMax: 12, emailMax: 5,
			wantIssues:           []string{"sms_body too_long_worst_case"},
			wantWorstCaseOfField: map[string]int{"sms_body": 163},
		},
		{
			name: "a subject too long for the email audience, not the sms one",
			sms:  smsTemplate, subject: padded(70), body: bodyTemplate, smsMax: 5, emailMax: 12,
			wantIssues:           []string{"email_subject too_long_worst_case"},
			wantWorstCaseOfField: map[string]int{"email_subject": 82},
		},
		{
			name: "an sms too long even for the fallback name",
			sms:  longName, subject: subjectTemplate, body: bodyTemplate, smsMax: 9, emailMax: 9,
			wantIssues: []string{"sms_body too_long"},
		},
		{
			name: "an sms with no variable, too long",
			sms:  strings.Repeat("a", 161), subject: subjectTemplate, body: bodyTemplate, smsMax: 9, emailMax: 9,
			wantIssues: []string{"sms_body too_long"},
		},
		{
			name: "an unknown variable and a broken template",
			sms:  "Selam {{last_name}}", subject: "x }} y", body: bodyTemplate, smsMax: 9, emailMax: 9,
			wantIssues: []string{"sms_body unknown_variable", "email_subject malformed_template"},
		},
		{
			name: "everything wrong at once",
			sms:  padded(153), subject: padded(70), body: "Merhaba {{nope}}", smsMax: 12, emailMax: 14,
			wantIssues: []string{"sms_body too_long_worst_case", "email_subject too_long_worst_case", "email_body unknown_variable"},
		},
		{
			// Approval calls an unfinished email "empty"; the composer calls it a
			// copy mismatch with the channels. Same problem, same field.
			name: "an email with a subject and no body",
			sms:  smsTemplate, subject: subjectTemplate, body: "", smsMax: 9, emailMax: 9,
			wantIssues: []string{"email_body empty"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			count := crmclient.Count{
				Total: 1000, SMS: 500, Email: 500,
				MaxFirstNameLen: crmclient.ChannelInts{SMS: tc.smsMax, Email: tc.emailMax},
			}

			// Approval.
			f := newFixture(t)
			f.crm.count = count
			svc := f.service(t)
			draft := f.draft(t, 1, draftSpec{smsBody: ptr(tc.sms), emailSubject: ptr(tc.subject), emailBody: ptr(tc.body)})
			_, err := svc.Approve(t.Context(), draft.ID, marketer, draft.Version, nil)
			var approvalIssues []content.Issue
			if err != nil {
				var ve *approval.ValidationError
				if !errors.As(err, &ve) {
					t.Fatalf("approve: %v", err)
				}
				approvalIssues = ve.Content
			}

			// Composer: the same copy as a proposal for the channels the copy implies.
			var channels []string
			if tc.sms != "" {
				channels = append(channels, contract.ChannelSMS)
			}
			if tc.subject != "" || tc.body != "" {
				channels = append(channels, contract.ChannelEmail)
			}
			raw, merr := json.Marshal(map[string]any{
				"name": "Cart reminder", "rule": rule(), "audience_summary": "Istanbul customers who added to cart",
				"channels": channels, "language": "tr",
				"sms_body": tc.sms, "email_subject": tc.subject, "email_body": tc.body,
			})
			if merr != nil {
				t.Fatal(merr)
			}
			p, composerIssues, perr := proposal.Validate(t.Context(), raw, segment.DefaultCatalog([]string{"İstanbul"}), staticCounter{count}, "")
			if perr != nil {
				t.Fatalf("proposal.Validate: %v", perr)
			}

			if diff := cmp.Diff(tc.wantIssues, approvalKeys(approvalIssues)); diff != "" {
				t.Errorf("approval's issues (-want +got):\n%s", diff)
			}
			// The composer reports an unfinished channel as a copy mismatch.
			var wantComposer []string
			for _, k := range tc.wantIssues {
				wantComposer = append(wantComposer, strings.Replace(k, " empty", " copy_mismatch", 1))
			}
			if diff := cmp.Diff(wantComposer, composerKeys(composerIssues)); diff != "" {
				t.Errorf("the composer's issues differ from approval's (-want +got):\n%s", diff)
			}

			// The numbers agree where it is the worst case that overflowed.
			for _, is := range approvalIssues {
				want, ok := tc.wantWorstCaseOfField[is.Field]
				if !ok || is.Code != content.CodeTooLongWorstCase {
					continue
				}
				if is.Actual != want {
					t.Errorf("approval's %s = %d characters, want %d", is.Field, is.Actual, want)
				}
				if msg := messageOf(composerIssues, is.Field); !strings.Contains(msg, fmt.Sprintf("is %d characters", is.Actual)) {
					t.Errorf("the composer's message %q does not give approval's %d", msg, is.Actual)
				}
			}
			if len(composerIssues) == 0 && p.Name == "" {
				t.Error("no issues, but no proposal either")
			}
		})
	}
}

// What the marketer is shown for the SMS must be what the composer proposed and
// what approval carried: the encoding, units and parts of the worst-case
// recipient, which depend on whether the audience's names have letters outside
// GSM-7. The composer, approval and content.WorstSMS (which the review screen's
// check uses too) are fed the same copy and the same count; they must give the
// same numbers, and a draft that is valid for one is valid for all.
func TestComposerApprovalAndContentAgreeOnTheWorstCaseSMS(t *testing.T) {
	names := map[string]*crmclient.ChannelInts{
		"none have letters outside GSM-7": {SMS: 0, Email: 0},
		"some have":                       {SMS: 17, Email: 3},
		"unknown":                         nil,
	}
	templates := map[string]string{
		"one part in GSM-7":    smsTemplate,
		"three parts in UCS-2": strings.Repeat("a", 138) + "{{first_name}}", // 150 characters with 12 letters
		"UCS-2 by its text":    "Selam {{first_name}}, ışık ve şeker",
		"extension characters": strings.Repeat("€", 60) + "{{first_name}}",
	}
	for tname, tpl := range templates {
		for nname, nonGSM := range names {
			t.Run(tname+", "+nname, func(t *testing.T) {
				count := crmclient.Count{
					Total: 1000, SMS: 500, Email: 500,
					MaxFirstNameLen: crmclient.ChannelInts{SMS: 12, Email: 12}, NonGSMNames: nonGSM,
				}
				parsed, issues := content.Parse(tpl, content.DefaultVars())
				if len(issues) != 0 {
					t.Fatal(issues)
				}
				want := parsed.WorstSMS(content.FirstNames{MaxLen: 12, NonGSM: smsNonGSM(nonGSM)})

				// The composer.
				raw, err := json.Marshal(map[string]any{
					"name": "Cart reminder", "rule": rule(), "audience_summary": "Istanbul customers who added to cart",
					"channels": []string{"sms"}, "language": "tr", "sms_body": tpl, "email_subject": "", "email_body": "",
				})
				if err != nil {
					t.Fatal(err)
				}
				p, composerIssues, perr := proposal.Validate(t.Context(), raw, segment.DefaultCatalog([]string{"İstanbul"}), staticCounter{count}, "")
				if perr != nil {
					t.Fatalf("proposal.Validate: %v", perr)
				}

				// Approval, which stores the audience it counted.
				f := newFixture(t)
				f.crm.count = count
				svc := f.service(t)
				draft := f.draft(t, 1, draftSpec{smsBody: ptr(tpl), emailSubject: ptr(""), emailBody: ptr("")})
				approved, aerr := svc.Approve(t.Context(), draft.ID, marketer, draft.Version, nil)

				if len(composerIssues) != 0 || aerr != nil {
					t.Fatalf("composer issues %+v, approval error %v; want both to accept: the copy fits", composerIssues, aerr)
				}
				if p.SMS == nil {
					t.Fatal("the composer gave no SMS analysis")
				}
				if diff := cmp.Diff(want.Info, *p.SMS); diff != "" {
					t.Errorf("composer's SMS differs from content.WorstSMS's (-want +got):\n%s", diff)
				}
				if p.WorstCase["sms_body"] != want.Chars {
					t.Errorf("composer's worst case = %d characters, want %d", p.WorstCase["sms_body"], want.Chars)
				}
				switch stored := approved.Audience.NonGSMNames; {
				case nonGSM == nil && stored != nil:
					t.Errorf("approval stored %+v for an unknown count, want nil", stored)
				case nonGSM != nil && (stored == nil || stored.SMS != nonGSM.SMS || stored.Email != nonGSM.Email):
					t.Errorf("approval stored %+v, want the count's %+v", stored, nonGSM)
				}
			})
		}
	}
}

// smsNonGSM is the SMS number of a count's non_gsm_names, nil when unknown.
func smsNonGSM(c *crmclient.ChannelInts) *int {
	if c == nil {
		return nil
	}
	return &c.SMS
}

func approvalKeys(issues []content.Issue) []string {
	var out []string
	for _, is := range issues {
		out = append(out, is.Field+" "+is.Code)
	}
	return out
}

func composerKeys(issues []proposal.Issue) []string {
	var out []string
	for _, is := range issues {
		out = append(out, is.Field+" "+is.Code)
	}
	return out
}

func messageOf(issues []proposal.Issue, field string) string {
	for _, is := range issues {
		if is.Field == field {
			return is.Message
		}
	}
	return ""
}

// The composer validates a proposal's alternate copy with content.ValidateAlt
// and approval validates the stored one with the same function. This feeds the
// same alternate and counts to approval and to ValidateAlt and asserts the same
// issues, so neither side can drift.
func TestComposerAndApprovalAgreeOnAltCopy(t *testing.T) {
	enSMS := "Hi {{first_name}}, 30% off!"
	enSubj, enBody := "{{first_name}}, 30% off", "Hello {{first_name}}, 30% off your cart."
	tests := []struct {
		name             string
		alt              domain.AltCopy
		smsMax, emailMax int
	}{
		{"valid", domain.AltCopy{Language: "en", SMSBody: enSMS, EmailSubject: enSubj, EmailBody: enBody}, 10, 12},
		{"sms over the limit for the longest name", domain.AltCopy{Language: "en", SMSBody: padded(151), EmailSubject: enSubj, EmailBody: enBody}, 12, 12},
		{"subject over the limit for the longest name", domain.AltCopy{Language: "en", SMSBody: enSMS, EmailSubject: padded(70), EmailBody: enBody}, 5, 12},
		{"unknown variable", domain.AltCopy{Language: "en", SMSBody: "Hi {{nope}}", EmailSubject: enSubj, EmailBody: enBody}, 5, 5},
		{"same language as the primary", domain.AltCopy{Language: "tr", SMSBody: enSMS, EmailSubject: enSubj, EmailBody: enBody}, 5, 5},
		{"unsupported language", domain.AltCopy{Language: "de", SMSBody: enSMS, EmailSubject: enSubj, EmailBody: enBody}, 5, 5},
		{"email channel missing from the alternate", domain.AltCopy{Language: "en", SMSBody: enSMS}, 5, 5},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.crm.count = crmclient.Count{Total: 1000, SMS: 500, Email: 500, MaxFirstNameLen: crmclient.ChannelInts{SMS: tc.smsMax, Email: tc.emailMax}}
			svc := f.service(t)
			alt := tc.alt
			d := f.draft(t, 1, draftSpec{language: "tr", alt: &alt})
			_, err := svc.Approve(t.Context(), d.ID, marketer, d.Version, nil)
			var got []content.Issue
			if err != nil {
				var ve *approval.ValidationError
				if !errors.As(err, &ve) {
					t.Fatalf("approve: %v", err)
				}
				got = ve.Content
			}
			want := content.ValidateAlt(content.Alt{Language: alt.Language, SMSBody: alt.SMSBody, EmailSubject: alt.EmailSubject, EmailBody: alt.EmailBody},
				"tr", content.DefaultVars(), content.DefaultLimits(), true, true, tc.smsMax, tc.emailMax)
			if diff := cmp.Diff(approvalKeys(want), approvalKeys(got)); diff != "" {
				t.Errorf("approval's alt issues differ from ValidateAlt's (-want +got):\n%s", diff)
			}
		})
	}
}
