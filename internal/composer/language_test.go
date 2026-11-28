package composer_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/composer"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/proposal"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// mixedLanguages is an audience that speaks Turkish and English.
var mixedLanguages = []crmclient.LanguageCount{
	{Language: "en", Total: 300, SMS: 250, Email: 280},
	{Language: "tr", Total: 984, SMS: 850, Email: 920},
}

func mixedAudience(languages []crmclient.LanguageCount) func(*composer.Options) {
	return func(o *composer.Options) {
		o.CRM = &fakeCRM{CountFn: func(_ context.Context, _ int, r segment.Rule) (crmclient.Count, error) {
			c := standardCount(r)
			c.Languages = languages
			return c, nil
		}}
	}
}

func withEnglishAlt(in *proposal.Input) {
	in.AltLanguage = "en"
	in.AltSMSBody = "Hi {{first_name}}, your cart is waiting! 30% off."
	in.AltEmailSubject = "{{first_name}}, your cart is waiting"
	in.AltEmailBody = "Hello {{first_name}},\n\nThere is 30% off the items in your cart today."
}

func runMixed(t *testing.T, languages []crmclient.LanguageCount, steps ...llm.Step) (*env, composer.Result) {
	t.Helper()
	e := newEnv(t, llm.NewScript(steps...), mixedAudience(languages))
	return e, e.run(briefInput(exampleBrief))
}

func TestLanguages_TheCountResultShowsTheSplit(t *testing.T) {
	_, res := runMixed(t, mixedLanguages,
		llm.Reply(tools(countCall("toolu_1"))),
		llm.Reply(tools(proposeCall("toolu_2", withEnglishAlt))),
	)
	_ = proposalOf(t, res)
	body := decodeObject(t, results(res.Appended[3])[0].Content)
	want := []any{
		map[string]any{"language": "en", "total": 300.0, "sms": 250.0, "email": 280.0},
		map[string]any{"language": "tr", "total": 984.0, "sms": 850.0, "email": 920.0},
	}
	if diff := cmp.Diff(want, body["languages"]); diff != "" {
		t.Errorf("count result languages (-want +got):\n%s", diff)
	}
}

func TestLanguages_TheCountResultOmitsAnUnknownSplit(t *testing.T) {
	_, res := runMixed(t, nil,
		llm.Reply(tools(countCall("toolu_1"))),
		llm.Reply(tools(proposeCall("toolu_2"))),
	)
	_ = proposalOf(t, res)
	if _, ok := decodeObject(t, results(res.Appended[3])[0].Content)["languages"]; ok {
		t.Error("an unknown split must be left out, not shown as an empty list")
	}
}

// (a) Claude omits the alternate for a mixed audience, is told, and fixes it.
func TestLanguages_MissingAlternateIsRepaired(t *testing.T) {
	_, res := runMixed(t, mixedLanguages,
		llm.Reply(tools(countCall("toolu_1"))),
		llm.Reply(tools(proposeCall("toolu_2"))),
		llm.Reply(tools(proposeCall("toolu_3", withEnglishAlt))),
	)
	p := proposalOf(t, res)
	if res.Repairs != 1 {
		t.Errorf("Repairs = %d, want 1", res.Repairs)
	}
	repair := results(res.Appended[5])
	if len(repair) != 1 || !repair[0].IsError {
		t.Fatalf("the invalid proposal's result = %+v", repair)
	}
	if diff := cmp.Diff([]string{"alt_language missing_language_copy"}, issueKeys(t, repair[0].Content)); diff != "" {
		t.Errorf("issues (-want +got):\n%s", diff)
	}
	if !strings.Contains(repair[0].Content, "250") || !strings.Contains(repair[0].Content, "en") {
		t.Errorf("the message must name the language and its reach: %s", repair[0].Content)
	}
	if p.AltCopy == nil || p.AltCopy.Language != "en" {
		t.Errorf("AltCopy = %+v, want the English alternate", p.AltCopy)
	}
}

// (b) An alternate SMS over the limit is repaired on its own field.
func TestLanguages_AlternateOverTheLimitIsRepaired(t *testing.T) {
	_, res := runMixed(t, mixedLanguages,
		llm.Reply(tools(countCall("toolu_1"))),
		llm.Reply(tools(proposeCall("toolu_2", withEnglishAlt, func(in *proposal.Input) {
			in.AltSMSBody = "{{first_name}} " + strings.Repeat("a", 161)
		}))),
		llm.Reply(tools(proposeCall("toolu_3", withEnglishAlt))),
	)
	_ = proposalOf(t, res)
	if diff := cmp.Diff([]string{"alt_sms_body too_long"}, issueKeys(t, results(res.Appended[5])[0].Content)); diff != "" {
		t.Errorf("issues (-want +got):\n%s", diff)
	}
}

// (c) One language in the audience: no alternate needed.
func TestLanguages_SingleLanguageNeedsNoAlternate(t *testing.T) {
	_, res := runMixed(t, []crmclient.LanguageCount{{Language: "tr", Total: 1284, SMS: 1100, Email: 1200}},
		llm.Reply(tools(countCall("toolu_1"))),
		llm.Reply(tools(proposeCall("toolu_2"))),
	)
	p := proposalOf(t, res)
	if res.Repairs != 0 || p.AltCopy != nil {
		t.Errorf("Repairs = %d, AltCopy = %+v; want none", res.Repairs, p.AltCopy)
	}
}

// (d) The alternate streams after the primary copy, in the schema's order.
func TestLanguages_AlternateStreamsAfterThePrimaryCopy(t *testing.T) {
	in := validProposal()
	withEnglishAlt(&in)
	m := map[string]any{}
	raw, _ := json.Marshal(in)
	_ = json.Unmarshal(raw, &m)
	// Written the way the schema orders it: alt_language right after language.
	order := []string{"name", "rule", "audience_summary", "channels", "language", "alt_language",
		"sms_body", "email_subject", "email_body", "alt_sms_body", "alt_email_subject", "alt_email_body"}
	var b strings.Builder
	b.WriteByte('{')
	for i, k := range order {
		if i > 0 {
			b.WriteByte(',')
		}
		kb, _ := json.Marshal(k)
		vb, _ := json.Marshal(m[k])
		b.Write(kb)
		b.WriteByte(':')
		b.Write(vb)
	}
	b.WriteByte('}')

	e, res := runMixed(t, mixedLanguages,
		llm.Reply(tools(countCall("toolu_1"))),
		llm.Reply(tools(call("toolu_2", "propose_campaign", b.String()))),
	)
	_ = proposalOf(t, res)

	var first []string
	last := map[string]string{}
	for _, ev := range e.events {
		if ev.Type != composer.EventDraft {
			continue
		}
		d, ok := ev.Data.(composer.DraftEvent)
		if !ok {
			t.Fatalf("draft event data is %T", ev.Data)
		}
		if !slices.Contains(first, d.Field) {
			first = append(first, d.Field)
		}
		last[d.Field] = d.Text
	}
	want := []string{"name", "audience_summary", "sms_body", "email_subject", "email_body", "alt_sms_body", "alt_email_subject", "alt_email_body"}
	if diff := cmp.Diff(want, first); diff != "" {
		t.Errorf("fields in order of first appearance (-want +got):\n%s", diff)
	}
	if last["alt_sms_body"] != in.AltSMSBody || last["alt_email_body"] != in.AltEmailBody {
		t.Errorf("the last alternate drafts must equal the copy: %+v", last)
	}
}

func TestLanguages_TheProposalEventCarriesTheAlternateAndTheSplit(t *testing.T) {
	e, res := runMixed(t, mixedLanguages,
		llm.Reply(tools(countCall("toolu_1"))),
		llm.Reply(tools(proposeCall("toolu_2", withEnglishAlt))),
	)
	_ = proposalOf(t, res)
	ev := eventAt[composer.ProposalEvent](t, e.events, composer.EventProposal, 0)
	if ev.AltLanguage != "en" || ev.AltSMSBody == "" || ev.AltEmailSubject == "" || ev.AltEmailBody == "" {
		t.Errorf("proposal event alternate = %q %q %q %q", ev.AltLanguage, ev.AltSMSBody, ev.AltEmailSubject, ev.AltEmailBody)
	}
	if diff := cmp.Diff(mixedLanguages, ev.Count.Languages); diff != "" {
		t.Errorf("proposal event count.Languages (-want +got):\n%s", diff)
	}
	raw, _ := json.Marshal(ev)
	var keys map[string]json.RawMessage
	_ = json.Unmarshal(raw, &keys)
	for _, k := range []string{"language", "sms_body", "email_subject", "email_body", "alt_language", "alt_sms_body", "alt_email_subject", "alt_email_body"} {
		if _, ok := keys[k]; !ok {
			t.Errorf("proposal event JSON lacks %q", k)
		}
	}
}

func englishMainTurkishAlt(in *proposal.Input) {
	in.Language = "en"
	in.SMSBody = "Hi {{first_name}}, your cart is waiting! 30% off."
	in.EmailSubject = "{{first_name}}, your cart is waiting"
	in.EmailBody = "Hello {{first_name}},\n\nThere is 30% off the items in your cart today."
	in.AltLanguage = "tr"
	in.AltSMSBody = "Selam {{first_name}}, sepetin seni bekliyor! %30 indirim."
	in.AltEmailSubject = "{{first_name}}, sepetin seni bekliyor"
	in.AltEmailBody = "Merhaba {{first_name}},\n\nSepetinde bugün %30 indirim var."
}

// An English main copy for an audience with Turkish speakers is sent back, and
// the repaired proposal is Turkish with the English alternate.
func TestLanguages_AnEnglishMainCopyForAMixedAudienceIsRepaired(t *testing.T) {
	_, res := runMixed(t, mixedLanguages,
		llm.Reply(tools(countCall("toolu_1"))),
		llm.Reply(tools(proposeCall("toolu_2", englishMainTurkishAlt))),
		llm.Reply(tools(proposeCall("toolu_3", withEnglishAlt))),
	)
	p := proposalOf(t, res)
	if res.Repairs != 1 {
		t.Errorf("Repairs = %d, want 1", res.Repairs)
	}
	if diff := cmp.Diff([]string{"language primary_language"}, issueKeys(t, results(res.Appended[5])[0].Content)); diff != "" {
		t.Errorf("issues (-want +got):\n%s", diff)
	}
	if p.Language != "tr" || p.AltCopy == nil || p.AltCopy.Language != "en" {
		t.Errorf("Language = %q, AltCopy = %+v; want tr with the English alternate", p.Language, p.AltCopy)
	}
}
