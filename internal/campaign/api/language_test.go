package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/jackc/pgx/v5"

	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

const (
	enSMS     = "Hi {{first_name}}, your cart is waiting: 30% off!"
	enSubject = "{{first_name}}, 30% off your cart"
	enBody    = "Hello {{first_name}},\n\n30% off the items in your cart."
)

func altBody() map[string]any {
	return map[string]any{"language": "en", "sms_body": enSMS, "email_subject": enSubject, "email_body": enBody}
}

// bilingual is a draft with primary copy in tr and an en alternate, saved
// through the API.
func (f *fixture) bilingual() (campaignJSON, uuid.UUID) {
	f.t.Helper()
	id := mustParse(f.t, f.create("brief").ID)
	rec := f.patch(id, map[string]any{
		"version": 1, "rule": istanbul("İstanbul"), "language": "tr",
		"sms_body": goodSMS, "email_subject": goodSubject, "email_body": goodBody, "alt_copy": altBody(),
	})
	if rec.Code != http.StatusOK {
		f.t.Fatalf("setup patch: %d %s", rec.Code, rec.Body)
	}
	return decode[campaignJSON](f.t, rec), id
}

func TestPatch_SavesTheLanguageAndTheAlternateCopy(t *testing.T) {
	f := newFixture(t)

	got, id := f.bilingual()

	want := &domain.AltCopy{Language: "en", SMSBody: enSMS, EmailSubject: enSubject, EmailBody: enBody}
	if got.Language == nil || *got.Language != "tr" || !cmp.Equal(want, got.AltCopy) {
		t.Errorf("response language/alt_copy = %v / %+v, want tr / %+v", got.Language, got.AltCopy, want)
	}
	if s := f.campaign(id); s.Language != "tr" || !cmp.Equal(want, s.AltCopy) {
		t.Errorf("stored language/alt = %q / %+v", s.Language, s.AltCopy)
	}
}

// Existing clients never send the new fields; an edit of the primary copy must
// not wipe what is stored.
func TestPatch_AnAbsentAlternateAndLanguageAreKept(t *testing.T) {
	f := newFixture(t)
	_, id := f.bilingual()

	rec := f.patch(id, map[string]any{"version": 2, "name": "Renamed", "sms_body": goodSMS + " Hemen!"})

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	s := f.campaign(id)
	if s.Language != "tr" || s.AltCopy == nil || s.AltCopy.SMSBody != enSMS {
		t.Errorf("stored language/alt = %q / %+v, want both kept", s.Language, s.AltCopy)
	}
}

func TestPatch_NullClearsTheAlternateAndTheLanguage(t *testing.T) {
	f := newFixture(t)
	_, id := f.bilingual()

	rec := f.patch(id, map[string]any{"version": 2, "alt_copy": nil, "language": nil})

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	got := decode[campaignJSON](t, rec)
	s := f.campaign(id)
	if got.AltCopy != nil || got.Language != nil || s.AltCopy != nil || s.Language != "" {
		t.Errorf("after null: response %v/%+v, stored %q/%+v; want everything cleared", got.Language, got.AltCopy, s.Language, s.AltCopy)
	}
}

func TestPatch_AnAlternateWithEveryFieldEmptyIsNoAlternate(t *testing.T) {
	f := newFixture(t)
	_, id := f.bilingual()

	rec := f.patch(id, map[string]any{"version": 2, "alt_copy": map[string]any{"language": "", "sms_body": "", "email_subject": "", "email_body": " "}})

	if rec.Code != http.StatusOK || f.campaign(id).AltCopy != nil {
		t.Errorf("status %d, stored alt %+v; want 200 and none", rec.Code, f.campaign(id).AltCopy)
	}
}

func TestPatch_AlternateIssues(t *testing.T) {
	long := strings.Repeat("a", 150) + "{{first_name}}" // 150 + the 12-letter name = 162
	tests := []struct {
		name        string
		language    any
		alt         map[string]any
		field, code string
	}{
		{"unsupported alt language", "tr", map[string]any{"language": "de", "sms_body": enSMS, "email_subject": enSubject, "email_body": enBody}, "alt_language", "invalid"},
		{"alt language equals the primary", "tr", map[string]any{"language": "tr", "sms_body": enSMS, "email_subject": enSubject, "email_body": enBody}, "alt_language", "invalid"},
		{"alt sms over the limit", "tr", map[string]any{"language": "en", "sms_body": long, "email_subject": enSubject, "email_body": enBody}, "alt_sms_body", "too_long_worst_case"},
		{"unknown variable", "tr", map[string]any{"language": "en", "sms_body": "Hi {{nope}}", "email_subject": enSubject, "email_body": enBody}, "alt_sms_body", "unknown_variable"},
		{"alt lacks a channel in use", "tr", map[string]any{"language": "en", "sms_body": enSMS}, "alt_email_subject", "copy_mismatch"},
		{"bad primary language", "fr", nil, "language", "invalid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			id := mustParse(t, f.create("brief").ID)
			body := map[string]any{"version": 1, "rule": istanbul("İstanbul"), "language": tt.language,
				"sms_body": goodSMS, "email_subject": goodSubject, "email_body": goodBody}
			if tt.alt != nil {
				body["alt_copy"] = tt.alt
			}

			p := wantProblem(t, f.patch(id, body), http.StatusUnprocessableEntity, "invalid_draft")
			if !hasIssue(p.Issues, tt.field, tt.code) {
				t.Errorf("issues = %+v, want one on %s with code %s", p.Issues, tt.field, tt.code)
			}
			if f.campaign(id).Version != 1 {
				t.Error("nothing may be saved")
			}
			// The check answers the same, and writes nothing.
			c := decode[checkJSON](t, f.check(id, body))
			if c.OK || !hasIssue(c.Issues, tt.field, tt.code) {
				t.Errorf("check ok=%v issues=%+v, want the same issue", c.OK, c.Issues)
			}
		})
	}
}

// A language the audience speaks that has no copy is a warning, never an issue.
func TestPatchAndCheck_AnUncoveredLanguageIsOnlyAWarning(t *testing.T) {
	f := newFixture(t)
	f.crm.script(func(r segment.Rule) (crmclient.Count, error) {
		c := crmAnswer(r)
		c.Languages = []crmclient.LanguageCount{{Language: "tr", Total: 600, SMS: 500, Email: 560}, {Language: "en", Total: 400, SMS: 300, Email: 340}}
		return c, nil
	})
	id := mustParse(t, f.create("brief").ID)
	body := map[string]any{"version": 1, "rule": istanbul("İstanbul"), "language": "tr", "sms_body": goodSMS, "email_subject": goodSubject, "email_body": goodBody}

	c := decode[checkJSON](t, f.check(id, body))
	if !c.OK || len(c.Issues) != 0 {
		t.Errorf("check ok=%v issues=%+v, want ok", c.OK, c.Issues)
	}
	var found bool
	for _, w := range c.Warnings {
		if w.Code == "missing_language_copy" {
			found = true
			if len(w.Languages) != 1 || w.Languages[0] != (domain.LanguageCount{Language: "en", Total: 400, SMS: 300, Email: 340}) {
				t.Errorf("warning languages = %+v, want en with its counts", w.Languages)
			}
		}
	}
	if !found {
		t.Errorf("warnings = %+v, want missing_language_copy", c.Warnings)
	}
	if rec := f.patch(id, body); rec.Code != http.StatusOK {
		t.Errorf("patch status %d, want 200: %s", rec.Code, rec.Body)
	}

	// With the alternate written, the warning goes.
	body["version"], body["alt_copy"] = 2, altBody()
	for _, w := range decode[checkJSON](t, f.check(id, body)).Warnings {
		if w.Code == "missing_language_copy" {
			t.Errorf("warning %+v remains although en is covered", w)
		}
	}
}

// D-024: the message detail says what language the recipient has, which
// language's copy they were sent, and shows that copy.
func TestMessageDetail_ShowsTheLanguageAndTheCopyOfThatLanguage(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, func(c *domain.Campaign) {
		c.SMSBody, c.EmailSubject, c.EmailBody = smsTemplate, subjectTpl, emailBodyTpl
		c.Language = "tr"
		c.AltCopy = &domain.AltCopy{Language: "en", SMSBody: "Hello {{first_name}}, 30% off", EmailSubject: "", EmailBody: ""}
	})
	for _, step := range [][2]domain.CampaignStatus{{domain.StatusDraft, domain.StatusApproving}, {domain.StatusApproving, domain.StatusSending}} {
		if err := f.env.Store.InTx(t.Context(), func(tx pgx.Tx) error {
			return f.env.Store.TransitionCampaign(t.Context(), tx, c.ID, step[0], step[1], domain.CampaignPatch{})
		}); err != nil {
			t.Fatal(err)
		}
	}
	mk := func(n uint, ch domain.Channel, lang string) detailJSON {
		m := campaigntest.Message(c.ID, n, ch, domain.StateQueued)
		m.Vars, m.Address, m.Language = map[string]string{"first_name": "Elif"}, rawPhone, lang
		if ch == domain.ChannelEmail {
			m.Address = rawEmail
		}
		f.env.Insert(t, m)
		return decode[detailJSON](t, f.do(http.MethodGet, "/v1/campaigns/"+c.ID.String()+"/messages/"+m.ID.String(), nil))
	}
	str := func(p *string) string {
		if p == nil {
			return "<null>"
		}
		return *p
	}

	enSMS := mk(1, domain.ChannelSMS, "en")
	trSMS := mk(2, domain.ChannelSMS, "tr")
	enEmail := mk(3, domain.ChannelEmail, "en") // the alternate has no email: the primary, whole
	unknown := mk(4, domain.ChannelSMS, "")

	if str(enSMS.Language) != "en" || str(enSMS.CopyLanguage) != "en" || enSMS.Rendered["sms_body"] != "Hello Elif, 30% off" {
		t.Errorf("en sms = language %s, copy %s, rendered %v", str(enSMS.Language), str(enSMS.CopyLanguage), enSMS.Rendered)
	}
	if str(trSMS.Language) != "tr" || str(trSMS.CopyLanguage) != "tr" || strings.HasPrefix(trSMS.Rendered["sms_body"], "Hello") {
		t.Errorf("tr sms = language %s, copy %s, rendered %v", str(trSMS.Language), str(trSMS.CopyLanguage), trSMS.Rendered)
	}
	if str(enEmail.Language) != "en" || str(enEmail.CopyLanguage) != "tr" || enEmail.Rendered["email_subject"] != "Sepetin seni bekliyor, Elif" {
		t.Errorf("en email = language %s, copy %s, rendered %v", str(enEmail.Language), str(enEmail.CopyLanguage), enEmail.Rendered)
	}
	if unknown.Language != nil || str(unknown.CopyLanguage) != "tr" {
		t.Errorf("unknown = language %s, copy %s; want null and the primary's", str(unknown.Language), str(unknown.CopyLanguage))
	}
}

// The stats say how each channel went per language; the split is what the store
// counted.
func TestRunStats_SplitsEachChannelByLanguage(t *testing.T) {
	f := newFixture(t, withRunStats(statsOf(store.CampaignStats{Channels: map[domain.Channel]*store.ChannelStats{
		domain.ChannelSMS: {Total: 3, States: allStates(map[domain.MessageState]int{domain.StateDelivered: 2, domain.StateFailed: 1}),
			Languages: []store.LanguageStats{
				{Language: "", Total: 1, States: allStates(map[domain.MessageState]int{domain.StateFailed: 1})},
				{Language: "tr", Total: 2, States: allStates(map[domain.MessageState]int{domain.StateDelivered: 2})},
			}},
	}})))
	c := f.seed(1, nil)

	got := decode[runStatsJSON](t, f.do(http.MethodGet, statsPath(c), nil))

	type lang = struct {
		Language *string        `json:"language"`
		Total    int            `json:"total"`
		States   map[string]int `json:"states"`
	}
	tr := "tr"
	want := []lang{
		{nil, 1, map[string]int{"queued": 0, "sending": 0, "accepted": 0, "delivered": 0, "undelivered": 0, "failed": 1, "skipped": 0}},
		{&tr, 2, map[string]int{"queued": 0, "sending": 0, "accepted": 0, "delivered": 2, "undelivered": 0, "failed": 0, "skipped": 0}},
	}
	if diff := cmp.Diff(want, got.Channels.SMS.Languages); diff != "" {
		t.Errorf("sms languages (-want +got):\n%s", diff)
	}
}

// D-024: the sample's preview is rendered with the copy each person would be
// sent, and says which language's copy that is.
func TestSample_PreviewsTheCopyOfEachPersonsLanguage(t *testing.T) {
	people := []crmclient.Customer{
		{FirstName: "Ayşe", City: "İstanbul", SMSConsent: true, EmailConsent: true, Language: "tr"},
		{FirstName: "Bob", City: "İstanbul", SMSConsent: true, EmailConsent: true, Language: "en"},
		{FirstName: "Chris", City: "İstanbul", SMSConsent: true, EmailConsent: true},
	}
	type rendered = map[string]struct {
		CopyLanguage *string `json:"copy_language"`
		SMSBody      *string `json:"sms_body"`
		EmailSubject *string `json:"email_subject"`
		EmailBody    *string `json:"email_body"`
	}
	type sampled struct {
		Customers []struct {
			Language *string  `json:"language"`
			Rendered rendered `json:"rendered"`
		} `json:"customers"`
	}
	for _, tc := range []struct {
		name string
		alt  *domain.AltCopy
		// wantSMS and wantSubject per person: Ayşe, Bob, Chris.
		wantSMS, wantSubject, wantSMSLang, wantEmailLang [3]string
	}{
		{
			name: "full alternate", alt: &domain.AltCopy{Language: "en", SMSBody: enSMS, EmailSubject: enSubject, EmailBody: enBody},
			wantSMS:       [3]string{"Merhaba Ayşe, sepetin seni bekliyor! %30 indirim.", "Hi Bob, your cart is waiting: 30% off!", "Merhaba Chris, sepetin seni bekliyor! %30 indirim."},
			wantSubject:   [3]string{"Sepetindeki ürünler seni bekliyor, Ayşe", "Bob, 30% off your cart", "Sepetindeki ürünler seni bekliyor, Chris"},
			wantSMSLang:   [3]string{"tr", "en", "tr"},
			wantEmailLang: [3]string{"tr", "en", "tr"},
		},
		{
			name: "alternate without email: the whole primary email", alt: &domain.AltCopy{Language: "en", SMSBody: enSMS},
			wantSMS:       [3]string{"Merhaba Ayşe, sepetin seni bekliyor! %30 indirim.", "Hi Bob, your cart is waiting: 30% off!", "Merhaba Chris, sepetin seni bekliyor! %30 indirim."},
			wantSubject:   [3]string{"Sepetindeki ürünler seni bekliyor, Ayşe", "Sepetindeki ürünler seni bekliyor, Bob", "Sepetindeki ürünler seni bekliyor, Chris"},
			wantSMSLang:   [3]string{"tr", "en", "tr"},
			wantEmailLang: [3]string{"tr", "tr", "tr"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, withSampler(samplerOf(people...)))
			// Seeded in the store: an alternate without the email channel is one the
			// API refuses to save while email is on, but the preview must still be
			// right for a campaign that holds one.
			r := funnelRule()
			c := f.seed(1, func(c *domain.Campaign) {
				c.Rule, c.RuleDescription = &r, segment.Describe(r, catalog)
				c.Language, c.AltCopy = "tr", tc.alt
				c.SMSBody, c.EmailSubject, c.EmailBody = goodSMS, goodSubject, goodBody
			})

			got := decode[sampled](t, f.do(http.MethodGet, samplePath(c, ""), nil))

			if len(got.Customers) != 3 {
				t.Fatalf("customers = %d", len(got.Customers))
			}
			for i, cust := range got.Customers {
				sms, email := cust.Rendered["sms"], cust.Rendered["email"]
				if sms.SMSBody == nil || *sms.SMSBody != tc.wantSMS[i] || sms.CopyLanguage == nil || *sms.CopyLanguage != tc.wantSMSLang[i] {
					t.Errorf("person %d sms = %+v, want %q in %s", i, sms, tc.wantSMS[i], tc.wantSMSLang[i])
				}
				if email.EmailSubject == nil || *email.EmailSubject != tc.wantSubject[i] || email.CopyLanguage == nil || *email.CopyLanguage != tc.wantEmailLang[i] {
					t.Errorf("person %d email = %+v, want subject %q in %s", i, email, tc.wantSubject[i], tc.wantEmailLang[i])
				}
			}
			if got.Customers[2].Language != nil {
				t.Errorf("an unknown language must be null, got %v", *got.Customers[2].Language)
			}
		})
	}
}
