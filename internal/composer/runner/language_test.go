package runner_test

import (
	"strconv"
	"strings"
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

	frames := e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`).all(t)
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
	e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`).all(t)
	if e.campaign(c.ID).AltCopy == nil {
		t.Fatal("the first run saved no alternate")
	}
	e.open(c.ID, `{"message":"Sadece Türkçe"}`).all(t)
	if got := e.campaign(c.ID).AltCopy; got != nil {
		t.Errorf("AltCopy = %+v, want nil", got)
	}
}

// editedDraft is the saved draft with its alternate replaced: what a PATCH by
// the marketer leaves.
func editedDraft(c domain.Campaign, alt *domain.AltCopy) domain.Draft {
	return domain.Draft{
		Name: c.Name, Rule: c.Rule, RuleDescription: c.RuleDescription, SMSBody: c.SMSBody,
		EmailSubject: c.EmailSubject, EmailBody: c.EmailBody, Audience: c.Audience,
		Language: c.Language, AltCopy: alt,
	}
}

func composedWithAlt(t *testing.T) (*env, domain.Campaign) {
	t.Helper()
	langs := []crmclient.LanguageCount{
		{Language: "en", Total: 300, SMS: 250, Email: 280},
		{Language: "tr", Total: 984, SMS: 850, Email: 920},
	}
	e := newEnv(t, []llm.Step{
		llm.Reply(oddly(tools(proposeCall("toolu_1", englishAlt)))),
		llm.Reply(oddly(tools(proposeCall("toolu_2", englishAlt)))),
	}, func(o *envOptions) { o.languages = langs })
	c := e.draft(1)
	e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`).all(t)
	return e, e.campaign(c.ID)
}

// lastUserBlocks are the blocks of the user message of the second request.
func lastUserBlocks(t *testing.T, e *env) []llm.Block {
	t.Helper()
	reqs := e.Script.Requests()
	if len(reqs) != 2 {
		t.Fatalf("%d requests, want 2", len(reqs))
	}
	msgs := reqs[1].Messages
	return msgs[len(msgs)-1].Blocks
}

func TestCompose_AHandEditToTheAlternateReachesTheRefine(t *testing.T) {
	e, first := composedWithAlt(t)
	edited := *first.AltCopy
	edited.SMSBody = "Hey {{first_name}}, 30% off waits in your cart."
	if _, err := e.Store.UpdateDraft(t.Context(), first.ID, first.Version, editedDraft(first, &edited)); err != nil {
		t.Fatal(err)
	}

	e.open(first.ID, `{"message":"Make it shorter"}`).all(t)

	blocks := lastUserBlocks(t, e)
	want := "The marketer edited the draft since your last proposal:\n" +
		"- alt_sms_body: " + strconv.Quote(first.AltCopy.SMSBody) + " → " + strconv.Quote(edited.SMSBody)
	if len(blocks) != 3 || blocks[1].Text != want {
		t.Errorf("blocks = %+v\nwant the edits block to be exactly:\n%s", blocks, want)
	}
}

func TestCompose_ClearingTheAlternateIsReportedAsAnEdit(t *testing.T) {
	e, first := composedWithAlt(t)
	if _, err := e.Store.UpdateDraft(t.Context(), first.ID, first.Version, editedDraft(first, nil)); err != nil {
		t.Fatal(err)
	}

	e.open(first.ID, `{"message":"Make it shorter"}`).all(t)

	blocks := lastUserBlocks(t, e)
	if len(blocks) != 3 {
		t.Fatalf("blocks = %+v, want the result, the edits and the message", blocks)
	}
	for _, want := range []string{
		`- alt_language: "en" → ""`,
		"- alt_sms_body: " + strconv.Quote(first.AltCopy.SMSBody) + ` → ""`,
		"- alt_email_subject: " + strconv.Quote(first.AltCopy.EmailSubject) + ` → ""`,
		"- alt_email_body: " + strconv.Quote(first.AltCopy.EmailBody) + ` → ""`,
	} {
		if !strings.Contains(blocks[1].Text, want) {
			t.Errorf("the edits lack %q:\n%s", want, blocks[1].Text)
		}
	}
}

func TestCompose_TheSnapshotKeepsTheAlternate(t *testing.T) {
	e, first := composedWithAlt(t)
	snap := e.lastProposal(first)
	if snap.AltLanguage != "en" || snap.AltSMSBody != first.AltCopy.SMSBody ||
		snap.AltEmailSubject != first.AltCopy.EmailSubject || snap.AltEmailBody != first.AltCopy.EmailBody {
		t.Errorf("snapshot = %+v, want Claude's alternate", snap)
	}
}

func TestCompose_TheSeedAfterAFingerprintResetIncludesTheAlternate(t *testing.T) {
	e, first := composedWithAlt(t)
	makeStale(e, first)

	e.open(first.ID, `{"message":"Daha kısa yap"}`).all(t)

	text := e.Script.Requests()[1].Messages[0].Blocks[0].Text
	for _, want := range []string{
		"- alt language: en",
		"- alt sms: " + first.AltCopy.SMSBody,
		"- alt email subject: " + first.AltCopy.EmailSubject,
		"- alt email body: " + first.AltCopy.EmailBody,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the seeded brief lacks %q:\n%s", want, text)
		}
	}
}
