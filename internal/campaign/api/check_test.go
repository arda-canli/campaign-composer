package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/composer/proposal"
	"github.com/arda-canli/campaign-composer/internal/content"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

type checkJSON struct {
	OK       bool        `json:"ok"`
	Issues   []issueJSON `json:"issues"`
	Warnings []struct {
		Code      string                 `json:"code"`
		Message   string                 `json:"message"`
		Languages []domain.LanguageCount `json:"languages"`
	} `json:"warnings"`
	Audience        *domain.Audience `json:"audience"`
	RuleDescription string           `json:"rule_description"`
	WorstCase       map[string]int   `json:"worst_case"`
	SMS             *struct {
		Encoding string `json:"encoding"`
		Parts    int    `json:"parts"`
		Chars    int    `json:"chars"`
	} `json:"sms"`
}

var checkKeys = sorted("ok", "issues", "warnings", "audience", "rule_description", "worst_case", "sms")

func (f *fixture) check(c uuid.UUID, body any) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.do(http.MethodPost, "/v1/campaigns/"+c.String()+"/check", body)
}

func (c checkJSON) warningCodes() []string {
	codes := make([]string, 0, len(c.Warnings))
	for _, w := range c.Warnings {
		codes = append(codes, w.Code)
	}
	slices.Sort(codes)
	return codes
}

// Row 6: the check answers what a save would, and never saves.
func TestCheck_ValidDraftIsOkAndNothingIsSaved(t *testing.T) {
	f := newFixture(t)
	before := f.create("brief")
	id := mustParse(t, before.ID)
	f.spy.reset()

	rec := f.check(id, map[string]any{"rule": istanbul("istanbul"), "sms_body": "Selam {{first_name}}!", "email_subject": "Merhaba {{first_name}}", "email_body": "Gövde"})

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body)
	}
	got := decode[checkJSON](t, rec)
	if !got.OK || got.Issues == nil || len(got.Issues) != 0 {
		t.Errorf("ok, issues = %v, %v; want true and an empty array", got.OK, got.Issues)
	}
	both := 750
	wantAudience := &domain.Audience{Total: 1000, SMS: 800, Email: 900, Both: &both, MaxFirstNameLen: domain.ChannelInts{SMS: 12, Email: 14}, NonGSMNames: &domain.ChannelInts{}}
	if diff := cmp.Diff(wantAudience, got.Audience); diff != "" {
		t.Errorf("audience (-want +got):\n%s", diff)
	}
	if got.RuleDescription != "city is İstanbul" {
		t.Errorf("rule_description = %q, want %q", got.RuleDescription, "city is İstanbul")
	}
	// "Selam " + 12 characters + "!" on SMS; "Merhaba " + 14 characters on email.
	if diff := cmp.Diff(map[string]int{"sms_body": 19, "email_subject": 22}, got.WorstCase); diff != "" {
		t.Errorf("worst_case (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(checkKeys, keysOf(t, rec.Body.Bytes())); diff != "" {
		t.Errorf("keys of a Check (-want +got):\n%s", diff)
	}

	if n := f.spy.count("UpdateDraft"); n != 0 {
		t.Errorf("UpdateDraft was called %d times by a check", n)
	}
	after := f.campaign(id)
	if after.Version != 1 || after.SMSBody != "" || after.Rule != nil || after.Audience != nil {
		t.Errorf("a check changed the stored campaign: %+v", after)
	}
}

func TestCheck_ReportsTheSameIssuesAsAPatchWould(t *testing.T) {
	for _, tt := range invalidEdits() {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			if tt.crm != nil {
				f.crm.script(tt.crm)
			}
			viaCheck, viaPatch := mustParse(t, f.create("brief").ID), mustParse(t, f.create("brief").ID)
			patchBody := map[string]any{"version": 1}
			for k, v := range tt.body {
				patchBody[k] = v
			}

			checked := decode[checkJSON](t, f.check(viaCheck, tt.body))
			patched := wantProblem(t, f.patch(viaPatch, patchBody), http.StatusUnprocessableEntity, "invalid_draft")

			if checked.OK || !hasIssue(checked.Issues, tt.field, tt.code) {
				t.Errorf("check: ok = %v, issues = %+v; want not ok with an issue on %s (%s)", checked.OK, checked.Issues, tt.field, tt.code)
			}
			if diff := cmp.Diff(patched.Issues, checked.Issues); diff != "" {
				t.Errorf("the check's issues differ from the patch's (-patch +check):\n%s", diff)
			}
			warnings := func(p problemJSON) []string {
				var codes []string
				for _, w := range p.Warnings {
					codes = append(codes, w.Code)
				}
				slices.Sort(codes)
				return codes
			}
			if diff := cmp.Diff(warnings(patched), checked.warningCodes(), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("the check's warnings differ from the patch's (-patch +check):\n%s", diff)
			}
			if got := f.campaign(viaCheck); got.Version != 1 {
				t.Errorf("the checked campaign changed: version %d", got.Version)
			}
		})
	}
}

func TestCheck_UsesTheStoredDraftForWhatTheBodyLeavesOut(t *testing.T) {
	f := newFixture(t)
	id := mustParse(t, f.create("brief").ID)
	f.patch(id, map[string]any{"version": 1, "rule": istanbul("İstanbul"), "sms_body": "Selam {{first_name}}!"})

	got := decode[checkJSON](t, f.check(id, map[string]any{"email_subject": "Konu", "email_body": "Gövde"}))

	if !got.OK || got.Audience == nil || got.RuleDescription != "city is İstanbul" {
		t.Errorf("ok, audience, description = %v, %v, %q; want the stored rule to be counted", got.OK, got.Audience, got.RuleDescription)
	}
	if got.SMS == nil || got.WorstCase["sms_body"] != 19 || got.WorstCase["email_subject"] != 4 {
		t.Errorf("sms %+v, worst_case %v; want the stored SMS and the new subject sized", got.SMS, got.WorstCase)
	}
}

func TestCheck_WorstCaseAndSMSEncodingForTurkishAndPlainText(t *testing.T) {
	tests := []struct {
		name         string
		sms          string
		maxName      int
		wantChars    int
		wantEncoding string
		wantParts    int
		wantWarnings []string
	}{
		// "Selam " 6 + name + "!" 1.
		{"plain ASCII is GSM-7", "Selam {{first_name}}!", 12, 19, "GSM-7", 1, nil},
		// ü and ö are in the GSM alphabet; "ürün öneri " is 11 characters.
		{"ü and ö stay GSM-7", "ürün öneri {{first_name}}", 12, 23, "GSM-7", 1, nil},
		// İ is not: one such letter makes the whole message UCS-2. 23 literal characters.
		{"a Turkish letter makes it UCS-2", "İndirim seni bekliyor, {{first_name}}", 12, 35, "UCS-2", 1, []string{"sms_ucs2"}},
		{"UCS-2 over 70 units needs two parts", strings.Repeat("ş", 100), 12, 100, "UCS-2", 2, []string{"sms_multipart", "sms_ucs2"}},
		{"GSM-7 over 160 septets would need two parts", strings.Repeat("a", 150) + "{{first_name}}", 12, 162, "GSM-7", 2, []string{"sms_multipart"}},
		// A name shorter than the fallback "Merhaba" (7) is sized by the fallback.
		{"a short longest name is sized by the fallback", "Selam {{first_name}}!", 3, 14, "GSM-7", 1, nil},
		{"a longest name of zero (nobody consented) is sized by the fallback", "Selam {{first_name}}!", 0, 14, "GSM-7", 1, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.crm.script(func(r segment.Rule) (crmclient.Count, error) {
				c := crmAnswer(r)
				c.MaxFirstNameLen.SMS = tt.maxName
				return c, nil
			})
			id := mustParse(t, f.create("brief").ID)

			got := decode[checkJSON](t, f.check(id, map[string]any{"rule": istanbul("İstanbul"), "sms_body": tt.sms}))

			if got.SMS == nil {
				t.Fatalf("sms = null, want the encoding of %q", tt.sms)
			}
			if got.SMS.Chars != tt.wantChars || got.SMS.Encoding != tt.wantEncoding || got.SMS.Parts != tt.wantParts {
				t.Errorf("sms = %+v, want chars %d, %s, %d part(s)", *got.SMS, tt.wantChars, tt.wantEncoding, tt.wantParts)
			}
			if got.WorstCase["sms_body"] != tt.wantChars {
				t.Errorf("worst_case.sms_body = %d, want %d (the characters of the worst case)", got.WorstCase["sms_body"], tt.wantChars)
			}
			wantWarnings := tt.wantWarnings
			if diff := cmp.Diff(wantWarnings, filterSMS(got.warningCodes()), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("SMS warnings (-want +got):\n%s", diff)
			}
		})
	}
}

// filterSMS keeps the warnings about the SMS encoding, which these cases are about.
func filterSMS(codes []string) []string {
	var out []string
	for _, c := range codes {
		if strings.HasPrefix(c, "sms_") {
			out = append(out, c)
		}
	}
	return out
}

func TestCheck_WorstCaseAgreesWithTheLengthIssue(t *testing.T) {
	f := newFixture(t)
	id := mustParse(t, f.create("brief").ID)

	got := decode[checkJSON](t, f.check(id, map[string]any{"rule": istanbul("İstanbul"), "sms_body": strings.Repeat("a", 150) + " {{first_name}}"}))

	// 150 + a space + the longest name (12) = 163.
	if got.WorstCase["sms_body"] != 163 || !hasIssue(got.Issues, "sms_body", "too_long_worst_case") {
		t.Fatalf("worst_case %v, issues %+v; want 163 and a worst-case issue", got.WorstCase, got.Issues)
	}
	for _, i := range got.Issues {
		if i.Code == "too_long_worst_case" && !strings.Contains(i.Message, "163") {
			t.Errorf("the issue says %q; the number it states must be the worst_case, 163", i.Message)
		}
	}
}

// The copy is over the limit even for a recipient with no name, so the issue is
// the plain too_long, and it states the same number the counters show: the
// worst case (209), not what the fallback name gives (204).
func TestCheck_AnOverlongCopyStatesTheWorstCaseNotTheFallbacks(t *testing.T) {
	f := newFixture(t)
	id := mustParse(t, f.create("brief").ID)

	got := decode[checkJSON](t, f.check(id, map[string]any{"rule": istanbul("İstanbul"), "sms_body": strings.Repeat("a", 197) + "{{first_name}}"}))

	// 197 + the fallback "Merhaba" (7) = 204; 197 + the longest name (12) = 209.
	if got.WorstCase["sms_body"] != 209 || !hasIssue(got.Issues, "sms_body", "too_long") {
		t.Fatalf("worst_case %v, issues %+v; want 209 and a too_long issue", got.WorstCase, got.Issues)
	}
	for _, i := range got.Issues {
		if i.Field == "sms_body" && (!strings.Contains(i.Message, "209") || strings.Contains(i.Message, "204")) {
			t.Errorf("the issue says %q; it must state the worst_case, 209, and not the fallback's 204", i.Message)
		}
	}
}

func TestCheck_WarningsTellWhatApprovalWillCareAbout(t *testing.T) {
	tests := []struct {
		name string
		body map[string]any
		crm  func(segment.Rule) (crmclient.Count, error)
		want []string
	}{
		{"nothing yet", map[string]any{}, nil, []string{"no_copy", "no_rule"}},
		{"copy but no rule", map[string]any{"sms_body": "Selam"}, nil, []string{"no_rule"}},
		{"a rule but no copy", map[string]any{"rule": istanbul("İstanbul")}, nil, []string{"no_copy"}},
		{"everything in place", map[string]any{"rule": istanbul("İstanbul"), "sms_body": "Selam", "email_subject": "Konu", "email_body": "Gövde"}, nil, nil},
		{
			"SMS copy but nobody consented to SMS",
			map[string]any{"rule": istanbul("İstanbul"), "sms_body": "Selam", "email_subject": "Konu", "email_body": "Gövde"},
			func(r segment.Rule) (crmclient.Count, error) { c := crmAnswer(r); c.SMS = 0; return c, nil },
			[]string{"no_sms_audience"},
		},
		{
			"email copy but nobody consented to email",
			map[string]any{"rule": istanbul("İstanbul"), "sms_body": "Selam", "email_subject": "Konu", "email_body": "Gövde"},
			func(r segment.Rule) (crmclient.Count, error) { c := crmAnswer(r); c.Email = 0; return c, nil },
			[]string{"no_email_audience"},
		},
		{
			"an empty channel without copy is not worth a warning",
			map[string]any{"rule": istanbul("İstanbul"), "sms_body": "Selam"},
			func(r segment.Rule) (crmclient.Count, error) { c := crmAnswer(r); c.Email = 0; return c, nil },
			nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			if tt.crm != nil {
				f.crm.script(tt.crm)
			}
			id := mustParse(t, f.create("brief").ID)

			got := decode[checkJSON](t, f.check(id, tt.body))

			if !got.OK {
				t.Errorf("ok = false with issues %+v; warnings never make a check fail", got.Issues)
			}
			if diff := cmp.Diff(tt.want, got.warningCodes(), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("warning codes (-want +got):\n%s", diff)
			}
			for _, w := range got.Warnings {
				if w.Message == "" {
					t.Errorf("warning %q has no message", w.Code)
				}
			}
		})
	}
}

func TestCheck_WithoutARuleThereIsNoAudienceAndNoDescription(t *testing.T) {
	f := newFixture(t)
	id := mustParse(t, f.create("brief").ID)

	rec := f.check(id, map[string]any{"sms_body": "Selam"})

	got := decode[checkJSON](t, rec)
	if got.Audience != nil || got.RuleDescription != "" || got.SMS == nil {
		t.Errorf("audience %v, description %q, sms %v; want null, \"\" and the SMS analysed", got.Audience, got.RuleDescription, got.SMS)
	}
	if !strings.Contains(rec.Body.String(), `"audience":null`) {
		t.Errorf("audience must be a JSON null: %s", rec.Body)
	}
}

func TestCheck_NoSMSCopyMeansNoSMSAnalysis(t *testing.T) {
	f := newFixture(t)
	id := mustParse(t, f.create("brief").ID)

	rec := f.check(id, map[string]any{"email_subject": "Konu", "email_body": "Gövde"})

	got := decode[checkJSON](t, rec)
	if got.SMS != nil || !strings.Contains(rec.Body.String(), `"sms":null`) {
		t.Errorf("sms = %+v, want null", got.SMS)
	}
	if _, ok := got.WorstCase["sms_body"]; ok {
		t.Errorf("worst_case = %v, want no sms_body without an SMS", got.WorstCase)
	}
}

func TestCheck_IgnoresTheVersionButNeedsADraft(t *testing.T) {
	f := newFixture(t)
	id := mustParse(t, f.create("brief").ID)
	f.patch(id, map[string]any{"version": 1, "name": "ilk"})

	if rec := f.check(id, map[string]any{"version": 1, "sms_body": "Selam"}); rec.Code != http.StatusOK {
		t.Errorf("a check with a stale version: status = %d, want 200 (the version is not needed); body: %s", rec.Code, rec.Body)
	}

	approving := f.seed(2, nil)
	f.approveInStore(approving.ID)
	wantProblem(t, f.check(approving.ID, map[string]any{"sms_body": "Selam"}), http.StatusConflict, "conflict")
	wantProblem(t, f.check(uuid.New(), map[string]any{"sms_body": "Selam"}), http.StatusNotFound, "not_found")
	wantProblem(t, f.do(http.MethodPost, "/v1/campaigns/not-a-uuid/check", map[string]any{}), http.StatusNotFound, "not_found")
}

func TestCheck_CRMDownIsServiceUnavailable(t *testing.T) {
	f := newFixture(t)
	f.crm.script(func(segment.Rule) (crmclient.Count, error) {
		return crmclient.Count{}, &crmclient.UnavailableError{Status: 503}
	})
	id := mustParse(t, f.create("brief").ID)

	wantProblem(t, f.check(id, map[string]any{"rule": istanbul("İstanbul")}), http.StatusServiceUnavailable, "unavailable")

	if n := metric(t, f, "campaign_api_draft_edits_total", map[string]string{"op": "check", "result": "unavailable"}); n != 1 {
		t.Errorf("check unavailable = %v, want 1", n)
	}
}

func TestCheck_RefusesMalformedBodies(t *testing.T) {
	f := newFixture(t)
	id := mustParse(t, f.create("brief").ID)

	wantProblem(t, f.check(id, `{"status":"sending"}`), http.StatusBadRequest, "invalid_request")
	wantProblem(t, f.check(id, `{"sms_body":`), http.StatusBadRequest, "invalid_request")
}

// A GSM-7 text sent to people whose names have ç, ğ, ı, İ or ş is UCS-2 for
// them: the worst case must show their encoding, units and parts, while the
// characters (what the limit counts) do not change.
func TestCheck_NamesWithNonGSMLettersMakeTheWorstCaseUCS2(t *testing.T) {
	// 138 characters and a 12-letter name: 150 characters, 1 part in GSM-7 and 3 in UCS-2.
	longSMS := strings.Repeat("a", 138) + "{{first_name}}"
	tests := []struct {
		name         string
		sms          string
		nonGSM       *crmclient.ChannelInts
		wantEncoding string
		wantParts    int
		wantWarnings []string
		wantNote     string // what the sms_ucs2 warning says, a substring
	}{
		{"none have such a name", longSMS, &crmclient.ChannelInts{SMS: 0, Email: 9}, "GSM-7", 1, nil, ""},
		{"some have", longSMS, &crmclient.ChannelInts{SMS: 31, Email: 0}, "UCS-2", 3, []string{"sms_multipart", "sms_ucs2"}, "31 of the people reached by SMS"},
		{"only the email people have", longSMS, &crmclient.ChannelInts{SMS: 0, Email: 44}, "GSM-7", 1, nil, ""},
		{"unknown is assumed to be the worst", longSMS, nil, "UCS-2", 3, []string{"sms_multipart", "sms_ucs2"}, "assum"},
		{"names do not matter to a text without them", strings.Repeat("a", 150), &crmclient.ChannelInts{SMS: 31}, "GSM-7", 1, nil, ""},
		{"a text that is UCS-2 by itself says so", strings.Repeat("ş", 10) + "{{first_name}}", &crmclient.ChannelInts{SMS: 31}, "UCS-2", 1, []string{"sms_ucs2"}, "characters outside the GSM alphabet"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.crm.script(func(r segment.Rule) (crmclient.Count, error) {
				c := crmAnswer(r)
				c.NonGSMNames = tt.nonGSM
				return c, nil
			})
			id := mustParse(t, f.create("brief").ID)

			got := decode[checkJSON](t, f.check(id, map[string]any{"rule": istanbul("İstanbul"), "sms_body": tt.sms}))

			if got.SMS == nil {
				t.Fatal("sms = null")
			}
			if got.SMS.Encoding != tt.wantEncoding || got.SMS.Parts != tt.wantParts {
				t.Errorf("sms = %+v, want %s in %d part(s)", *got.SMS, tt.wantEncoding, tt.wantParts)
			}
			// The characters, what C1 limits, are the same whatever the encoding.
			if want := utf8.RuneCountInString(strings.ReplaceAll(tt.sms, "{{first_name}}", strings.Repeat("x", 12))); got.SMS.Chars != want || got.WorstCase["sms_body"] != want {
				t.Errorf("chars = %d, worst_case = %d, want %d: the encoding must not change the character count", got.SMS.Chars, got.WorstCase["sms_body"], want)
			}
			if diff := cmp.Diff(tt.wantWarnings, filterSMS(got.warningCodes()), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("SMS warnings (-want +got):\n%s", diff)
			}
			if tt.wantNote != "" {
				var msg string
				for _, w := range got.Warnings {
					if w.Code == "sms_ucs2" {
						msg = w.Message
					}
				}
				if !strings.Contains(msg, tt.wantNote) {
					t.Errorf("the sms_ucs2 warning = %q, want it to say %q", msg, tt.wantNote)
				}
			}
		})
	}
}

// The count's non_gsm_names travels with the audience, as the CRM counted it,
// and an answer without it is stored as unknown (null), not as zeros.
func TestCheck_TheAudienceCarriesTheNonGSMNames(t *testing.T) {
	for _, tt := range []struct {
		name string
		got  *crmclient.ChannelInts
		want *domain.ChannelInts
	}{
		{"counted", &crmclient.ChannelInts{SMS: 31, Email: 4}, &domain.ChannelInts{SMS: 31, Email: 4}},
		{"none", &crmclient.ChannelInts{}, &domain.ChannelInts{}},
		{"unknown", nil, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.crm.script(func(r segment.Rule) (crmclient.Count, error) {
				c := crmAnswer(r)
				c.NonGSMNames = tt.got
				return c, nil
			})
			id := mustParse(t, f.create("brief").ID)

			rec := f.check(id, map[string]any{"rule": istanbul("İstanbul"), "sms_body": "Selam"})
			saved := f.patch(id, map[string]any{"version": 1, "rule": istanbul("İstanbul"), "sms_body": "Selam"})

			if diff := cmp.Diff(tt.want, decode[checkJSON](t, rec).Audience.NonGSMNames); diff != "" {
				t.Errorf("check audience.non_gsm_names (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.want, decode[campaignJSON](t, saved).Audience.NonGSMNames); diff != "" {
				t.Errorf("saved audience.non_gsm_names (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.want, f.campaign(id).Audience.NonGSMNames); diff != "" {
				t.Errorf("stored audience.non_gsm_names (-want +got):\n%s", diff)
			}
		})
	}
}

// The review screen's counters, the composer's proposal and content.WorstSMS
// must tell the same story about the worst-case SMS: the T9a-1 parity (one
// validation for the composer and for approval) extended to the encoding. One
// table, one count, three answers.
func TestCheck_AgreesWithTheComposerAndContentOnTheWorstCaseSMS(t *testing.T) {
	names := map[string]*crmclient.ChannelInts{
		"none":    {SMS: 0, Email: 0},
		"some":    {SMS: 17, Email: 3},
		"unknown": nil,
	}
	templates := map[string]string{
		"gsm":        "Selam {{first_name}}!",
		"long gsm":   strings.Repeat("a", 138) + "{{first_name}}",
		"ucs2":       "Selam {{first_name}}, ışık ve şeker",
		"extensions": strings.Repeat("€", 60) + "{{first_name}}",
		"no name":    "Sepetin seni bekliyor",
	}
	for tname, tpl := range templates {
		for nname, nonGSM := range names {
			t.Run(tname+", "+nname, func(t *testing.T) {
				count := crmAnswer(segment.Rule{})
				count.NonGSMNames = nonGSM
				f := newFixture(t)
				f.crm.script(func(r segment.Rule) (crmclient.Count, error) {
					c := count
					c.Rule = r
					return c, nil
				})
				id := mustParse(t, f.create("brief").ID)

				got := decode[checkJSON](t, f.check(id, map[string]any{"rule": istanbul("İstanbul"), "sms_body": tpl}))

				parsed, issues := content.Parse(tpl, content.DefaultVars())
				if len(issues) != 0 {
					t.Fatal(issues)
				}
				var smsNonGSM *int
				if nonGSM != nil {
					smsNonGSM = &nonGSM.SMS
				}
				want := parsed.WorstSMS(content.FirstNames{MaxLen: count.MaxFirstNameLen.SMS, NonGSM: smsNonGSM})
				raw, err := json.Marshal(map[string]any{
					"name": "Cart reminder", "rule": istanbul("İstanbul"), "audience_summary": "Istanbul customers",
					"channels": []string{"sms"}, "language": "tr", "sms_body": tpl, "email_subject": "", "email_body": "",
				})
				if err != nil {
					t.Fatal(err)
				}
				p, pissues, perr := proposal.Validate(t.Context(), raw, catalog, composerCounter{count}, "")
				if perr != nil || len(pissues) != 0 {
					t.Fatalf("proposal.Validate: %v, %+v", perr, pissues)
				}

				if got.SMS == nil || p.SMS == nil {
					t.Fatalf("check's sms = %+v, composer's = %+v; want both", got.SMS, p.SMS)
				}
				if got.SMS.Encoding != string(want.Info.Encoding) || got.SMS.Parts != want.Info.Parts || got.SMS.Chars != want.Chars {
					t.Errorf("check says %+v; content.WorstSMS says %s, %d part(s), %d characters", *got.SMS, want.Info.Encoding, want.Info.Parts, want.Chars)
				}
				if string(p.SMS.Encoding) != got.SMS.Encoding || p.SMS.Parts != got.SMS.Parts || p.WorstCase["sms_body"] != got.SMS.Chars {
					t.Errorf("composer says %s, %d part(s), %d characters; check says %+v", p.SMS.Encoding, p.SMS.Parts, p.WorstCase["sms_body"], *got.SMS)
				}
				// The same warning in both, where there is one.
				if hasCode(got.warningCodes(), "sms_ucs2") != slices.ContainsFunc(p.Warnings, func(w proposal.Warning) bool { return w.Code == proposal.WarnSMSUCS2 }) {
					t.Errorf("check warns %v, composer warns %+v", got.warningCodes(), p.Warnings)
				}
			})
		}
	}
}

// composerCounter answers the composer's Count with one canned answer.
type composerCounter struct{ c crmclient.Count }

func (c composerCounter) Count(context.Context, segment.Rule) (crmclient.Count, error) {
	return c.c, nil
}

func hasCode(codes []string, code string) bool { return slices.Contains(codes, code) }

// With no rule there is no audience and so no names: a GSM-7 draft is not
// reported UCS-2 for want of knowing who it goes to.
func TestCheck_NoAudienceYetAssumesNothingAboutNames(t *testing.T) {
	f := newFixture(t)
	id := mustParse(t, f.create("brief").ID)

	got := decode[checkJSON](t, f.check(id, map[string]any{"sms_body": "Selam {{first_name}}!"}))

	if got.SMS == nil || got.SMS.Encoding != "GSM-7" {
		t.Errorf("sms = %+v, want GSM-7: there is nobody whose name could change it", got.SMS)
	}
	if codes := filterSMS(got.warningCodes()); len(codes) != 0 {
		t.Errorf("SMS warnings = %v, want none", codes)
	}
}
