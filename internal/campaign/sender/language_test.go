package sender_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
)

const (
	enSMS     = "Hi {{first_name}}, your cart is waiting: 30% off!"
	enSubject = "{{first_name}}, 30% off your cart"
	enBody    = "Hello {{first_name}},\n\n30% off the items in your cart."
)

func withLanguages(primary string, alt *domain.AltCopy) fixtureOpt {
	return func(c *fixtureConfig) { c.campaign.Language, c.campaign.AltCopy = primary, alt }
}

// inLanguage is a queued message for customer n whose recipient speaks lang.
func (f *fixture) inLanguage(n int, ch domain.Channel, lang string) domain.Message {
	m := f.message(n, ch, domain.StateQueued, map[string]string{"first_name": "Elif"})
	m.Language = lang
	return f.add(m)
}

// D-024: each send renders the whole-channel copy domain.CopyFor picks for the
// message's language, and the provider receives exactly that.
func TestWork_RendersTheCopyOfTheRecipientsLanguage(t *testing.T) {
	fullEN := &domain.AltCopy{Language: "en", SMSBody: enSMS, EmailSubject: enSubject, EmailBody: enBody}
	tests := []struct {
		name         string
		alt          *domain.AltCopy
		language     string
		wantSMS      string
		wantSubject  string
		wantEmailTxt string
	}{
		{"tr recipient gets the primary", fullEN, "tr", "Selam Elif, sepetindeki ürünler seni bekliyor: %30 indirim!", "Elif, sepetinde %30 indirim seni bekliyor", "Merhaba Elif,\n\nSepetindeki ürünlere %30 indirim."},
		{"en recipient gets the alternate", fullEN, "en", "Hi Elif, your cart is waiting: 30% off!", "Elif, 30% off your cart", "Hello Elif,\n\n30% off the items in your cart."},
		{"en recipient, alternate has no email: whole primary email", &domain.AltCopy{Language: "en", SMSBody: enSMS}, "en", "Hi Elif, your cart is waiting: 30% off!", "Elif, sepetinde %30 indirim seni bekliyor", "Merhaba Elif,\n\nSepetindeki ürünlere %30 indirim."},
		{"alternate cleared: everyone gets the primary", nil, "en", "Selam Elif, sepetindeki ürünler seni bekliyor: %30 indirim!", "Elif, sepetinde %30 indirim seni bekliyor", "Merhaba Elif,\n\nSepetindeki ürünlere %30 indirim."},
		{"unknown language gets the primary", fullEN, "", "Selam Elif, sepetindeki ürünler seni bekliyor: %30 indirim!", "Elif, sepetinde %30 indirim seni bekliyor", "Merhaba Elif,\n\nSepetindeki ürünlere %30 indirim."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, withLanguages("tr", tc.alt))
			smsMsg := f.inLanguage(1, domain.ChannelSMS, tc.language)
			emailMsg := f.inLanguage(2, domain.ChannelEmail, tc.language)

			if err := f.work(smsMsg, 1); err != nil {
				t.Fatalf("sms: %v", err)
			}
			if err := f.work(emailMsg, 1); err != nil {
				t.Fatalf("email: %v", err)
			}

			if got := f.sms.callLog(); len(got) != 1 || got[0].req.Body != tc.wantSMS {
				t.Errorf("sms the provider received = %+v, want body %q", got, tc.wantSMS)
			}
			got := f.email.callLog()
			if len(got) != 1 {
				t.Fatalf("email calls = %d, want 1", len(got))
			}
			if diff := cmp.Diff([]string{tc.wantSubject, tc.wantEmailTxt}, []string{got[0].req.Subject, got[0].req.Text}); diff != "" {
				t.Errorf("email subject/text (-want +got):\n%s", diff)
			}
		})
	}
}

// The post-render C1 check guards the copy that was really rendered: a name
// that breaks the en SMS limit does not break the shorter tr copy.
func TestWork_TheLimitCheckUsesTheRenderedLanguageCopy(t *testing.T) {
	f := newFixture(t, withLanguages("tr", &domain.AltCopy{Language: "en", SMSBody: "AAAAA{{first_name}}"}), withCampaignText("B{{first_name}}", "", ""))
	name := make([]rune, 158)
	for i := range name {
		name[i] = 'a'
	}
	vars := map[string]string{"first_name": string(name)}
	trMsg := f.message(1, domain.ChannelSMS, domain.StateQueued, vars)
	trMsg.Language = "tr"
	enMsg := f.message(2, domain.ChannelSMS, domain.StateQueued, vars)
	enMsg.Language = "en"
	trMsg, enMsg = f.add(trMsg), f.add(enMsg)

	_ = f.work(trMsg, 1)
	_ = f.work(enMsg, 1)

	if got := f.get(trMsg.ID).State; got != domain.StateAccepted {
		t.Errorf("tr message = %s, want accepted (159 characters)", got)
	}
	if m := f.get(enMsg.ID); m.State != domain.StateFailed || m.ErrorCode != "too_long_after_render" {
		t.Errorf("en message = %s/%q, want failed/too_long_after_render (163 characters)", m.State, m.ErrorCode)
	}
}
