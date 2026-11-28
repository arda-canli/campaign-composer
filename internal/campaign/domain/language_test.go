package domain_test

import (
	"encoding/json"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
)

func campaignWith(lang string, alt *domain.AltCopy) domain.Campaign {
	return domain.Campaign{
		Language: lang, AltCopy: alt,
		SMSBody: "Merhaba {{first_name}}", EmailSubject: "Konu", EmailBody: "Govde",
	}
}

func TestCopyFor(t *testing.T) {
	fullEN := &domain.AltCopy{Language: "en", SMSBody: "Hi", EmailSubject: "Subject", EmailBody: "Body"}
	tests := []struct {
		name string
		c    domain.Campaign
		lang string
		ch   domain.Channel
		want domain.ChannelCopy
	}{
		{"primary only, sms", campaignWith("tr", nil), "tr", domain.ChannelSMS, domain.ChannelCopy{SMSBody: "Merhaba {{first_name}}", Language: "tr"}},
		{"primary only, email", campaignWith("tr", nil), "tr", domain.ChannelEmail, domain.ChannelCopy{EmailSubject: "Konu", EmailBody: "Govde", Language: "tr"}},
		{"primary only, other language falls back", campaignWith("tr", nil), "en", domain.ChannelSMS, domain.ChannelCopy{SMSBody: "Merhaba {{first_name}}", Language: "tr"}},
		{"alt matches, sms", campaignWith("tr", fullEN), "en", domain.ChannelSMS, domain.ChannelCopy{SMSBody: "Hi", Language: "en"}},
		{"alt matches, email", campaignWith("tr", fullEN), "en", domain.ChannelEmail, domain.ChannelCopy{EmailSubject: "Subject", EmailBody: "Body", Language: "en"}},
		{"alt for the other language, recipient is primary", campaignWith("tr", fullEN), "tr", domain.ChannelSMS, domain.ChannelCopy{SMSBody: "Merhaba {{first_name}}", Language: "tr"}},
		{"alt lacks the sms text", campaignWith("tr", &domain.AltCopy{Language: "en", EmailSubject: "S", EmailBody: "B"}), "en", domain.ChannelSMS, domain.ChannelCopy{SMSBody: "Merhaba {{first_name}}", Language: "tr"}},
		{"alt blank sms text", campaignWith("tr", &domain.AltCopy{Language: "en", SMSBody: "  \n"}), "en", domain.ChannelSMS, domain.ChannelCopy{SMSBody: "Merhaba {{first_name}}", Language: "tr"}},
		{"alt email with subject but no body falls back whole", campaignWith("tr", &domain.AltCopy{Language: "en", EmailSubject: "S"}), "en", domain.ChannelEmail, domain.ChannelCopy{EmailSubject: "Konu", EmailBody: "Govde", Language: "tr"}},
		{"alt email with body but no subject falls back whole", campaignWith("tr", &domain.AltCopy{Language: "en", EmailBody: "B"}), "en", domain.ChannelEmail, domain.ChannelCopy{EmailSubject: "Konu", EmailBody: "Govde", Language: "tr"}},
		{"empty language", campaignWith("tr", fullEN), "", domain.ChannelSMS, domain.ChannelCopy{SMSBody: "Merhaba {{first_name}}", Language: "tr"}},
		{"unknown language", campaignWith("tr", fullEN), "de", domain.ChannelSMS, domain.ChannelCopy{SMSBody: "Merhaba {{first_name}}", Language: "tr"}},
		{"unknown campaign language", campaignWith("", nil), "tr", domain.ChannelSMS, domain.ChannelCopy{SMSBody: "Merhaba {{first_name}}"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if diff := cmp.Diff(tc.want, domain.CopyFor(tc.c, tc.lang, tc.ch)); diff != "" {
				t.Errorf("CopyFor (-want +got):\n%s", diff)
			}
		})
	}
}

func TestUncoveredLanguages(t *testing.T) {
	mixed := []domain.LanguageCount{
		{Language: "tr", Total: 90, SMS: 80, Email: 70},
		{Language: "en", Total: 10, SMS: 6, Email: 4},
	}
	fullEN := &domain.AltCopy{Language: "en", SMSBody: "Hi", EmailSubject: "S", EmailBody: "B"}
	smsOnlyEN := &domain.AltCopy{Language: "en", SMSBody: "Hi"}
	tests := []struct {
		name       string
		langs      []domain.LanguageCount
		primary    string
		alt        *domain.AltCopy
		sms, email bool
		want       []string
	}{
		{"mixed, no alt", mixed, "tr", nil, true, true, []string{"en"}},
		{"alt covers it", mixed, "tr", fullEN, true, true, nil},
		{"en customers not consented on the enabled channel", []domain.LanguageCount{{Language: "tr", SMS: 5}, {Language: "en", Total: 3, SMS: 0, Email: 3}}, "tr", nil, true, false, nil},
		{"counted by the enabled channel only", []domain.LanguageCount{{Language: "tr", SMS: 5}, {Language: "en", Total: 3, SMS: 0, Email: 3}}, "tr", nil, false, true, []string{"en"}},
		{"alt lacking a channel's copy does not cover", mixed, "tr", smsOnlyEN, true, true, []string{"en"}},
		{"alt with sms only covers an sms-only campaign", mixed, "tr", smsOnlyEN, true, false, nil},
		{"nil languages are unknown", nil, "tr", nil, true, true, nil},
		{"primary unknown covers nothing", mixed, "", nil, true, true, []string{"en", "tr"}},
		{"sorted", []domain.LanguageCount{{Language: "tr", SMS: 1}, {Language: "en", SMS: 1}}, "de", nil, true, false, []string{"en", "tr"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if diff := cmp.Diff(tc.want, domain.UncoveredLanguages(tc.langs, tc.primary, tc.alt, tc.sms, tc.email)); diff != "" {
				t.Errorf("UncoveredLanguages (-want +got):\n%s", diff)
			}
		})
	}
}

// Languages is unknown (nil, "null" on the wire) for an audience stored
// before the CRM counted them; unknown is not "no languages".
func TestAudience_LanguagesIsNullUntilCounted(t *testing.T) {
	var old domain.Audience
	if err := json.Unmarshal([]byte(`{"total":1,"sms":1,"email":1,"max_first_name_len":{"sms":1,"email":1}}`), &old); err != nil {
		t.Fatal(err)
	}
	if old.Languages != nil {
		t.Errorf("Languages = %v, want nil", old.Languages)
	}
	b, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	if string(raw["languages"]) != "null" {
		t.Errorf(`"languages" on the wire = %s, want null`, raw["languages"])
	}

	withLangs := domain.Audience{Languages: []domain.LanguageCount{{Language: "tr", Total: 3, SMS: 2, Email: 1}}}
	b, _ = json.Marshal(withLangs)
	var back domain.Audience
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(withLangs.Languages, back.Languages); diff != "" {
		t.Errorf("round trip (-want +got):\n%s", diff)
	}
}
