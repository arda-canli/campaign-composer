package runner_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/proposal"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
)

func englishAlt(in *proposal.Input) {
	in.AltLanguage = "en"
	in.AltSMSBody = "Hi {{first_name}}, your cart is waiting! 30% off."
	in.AltEmailSubject = "{{first_name}}, your cart is waiting"
	in.AltEmailBody = "Hello {{first_name}},\n\nThere is 30% off the items in your cart today."
}

// (e) A compose run saves the language, the alternate copy and the audience's
// language split in the draft; without them a run would wipe what the
// approval and the sender read.
func TestCompose_ThePersistedDraftCarriesTheLanguageAndTheAlternate(t *testing.T) {
	langs := []crmclient.LanguageCount{
		{Language: "en", Total: 300, SMS: 250, Email: 280},
		{Language: "tr", Total: 984, SMS: 850, Email: 920},
	}
	e := newEnv(t, []llm.Step{
		llm.Reply(tools(countCall("toolu_1"))),
		llm.Reply(tools(proposeCall("toolu_2", englishAlt))),
	}, func(o *envOptions) { o.languages = langs })
	c := e.draft(1)

	frames := e.open(c.ID, `{"brief":`+jsonString(caseBrief)+`}`).all(t)
	if got := eventData(t, frames, "done")["end"]; got != "proposed" {
		t.Fatalf("done = %v (%v)", got, keys(frames))
	}

	got := e.campaign(c.ID)
	if got.Language != "tr" {
		t.Errorf("Language = %q, want tr", got.Language)
	}
	want := &domain.AltCopy{
		Language: "en", SMSBody: "Hi {{first_name}}, your cart is waiting! 30% off.",
		EmailSubject: "{{first_name}}, your cart is waiting",
		EmailBody:    "Hello {{first_name}},\n\nThere is 30% off the items in your cart today.",
	}
	if diff := cmp.Diff(want, got.AltCopy); diff != "" {
		t.Errorf("AltCopy (-want +got):\n%s", diff)
	}
	wantLangs := []domain.LanguageCount{
		{Language: "en", Total: 300, SMS: 250, Email: 280},
		{Language: "tr", Total: 984, SMS: 850, Email: 920},
	}
	if got.Audience == nil {
		t.Fatal("no audience saved")
	}
	if diff := cmp.Diff(wantLangs, got.Audience.Languages); diff != "" {
		t.Errorf("Audience.Languages (-want +got):\n%s", diff)
	}
}

// A later proposal with no alternate clears the earlier one: the draft is
// exactly what Claude last proposed.
func TestCompose_ARefineWithoutAnAlternateClearsIt(t *testing.T) {
	langs := []crmclient.LanguageCount{{Language: "tr", Total: 1284, SMS: 1100, Email: 1200}}
	e := newEnv(t, []llm.Step{
		llm.Reply(tools(proposeCall("toolu_1", englishAlt))),
		llm.Reply(tools(proposeCall("toolu_2"))),
	}, func(o *envOptions) { o.languages = langs })
	c := e.draft(1)
	e.open(c.ID, `{"brief":`+jsonString(caseBrief)+`}`).all(t)
	if e.campaign(c.ID).AltCopy == nil {
		t.Fatal("the first run saved no alternate")
	}
	e.open(c.ID, `{"message":"Sadece Türkçe"}`).all(t)
	if got := e.campaign(c.ID).AltCopy; got != nil {
		t.Errorf("AltCopy = %+v, want nil", got)
	}
}
