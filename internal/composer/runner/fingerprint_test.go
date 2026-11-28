package runner_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/runner"
)

const staleFingerprint = "fingerprint-of-an-older-prompt"

// makeStale pretends the conversation was built before a deploy that changed
// the prompt, the model, the effort or the tools.
func makeStale(e *env, c domain.Campaign) {
	e.t.Helper()
	if _, err := e.Pool.Exec(e.t.Context(), `UPDATE composer_conversations SET fingerprint = $2 WHERE campaign_id = $1`, c.ID, staleFingerprint); err != nil {
		e.t.Fatal(err)
	}
}

// Row 6: the old turns are never replayed. A fresh conversation starts, seeded
// with the current draft as text, and replaces the old one.
func TestCompose_AChangedFingerprintStartsAFreshConversationSeededWithTheDraft(t *testing.T) {
	old := tools(proposeCall("toolu_1"))
	e := newEnv(t, []llm.Step{llm.Reply(oddly(old)), llm.Reply(tools(proposeCall("toolu_2")))})
	c := e.draft(1)
	e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`).all(t)
	first := e.campaign(c.ID)
	makeStale(e, c)

	frames := e.open(c.ID, `{"message":"Daha kısa yap"}`).all(t)

	if got := eventData(t, frames, "done")["end"]; got != "proposed" {
		t.Fatalf("done = %v (%v)", got, keys(frames))
	}
	reqs := e.Script.Requests()
	if len(reqs) != 2 {
		t.Fatalf("%d requests, want 2", len(reqs))
	}
	msgs := reqs[1].Messages
	if diff := cmp.Diff([]llm.Role{"user", "system"}, rolesOf(msgs)); diff != "" {
		t.Errorf("the fresh conversation's first request (-want +got):\n%s", diff)
	}
	for i, m := range msgs {
		if len(m.Raw) != 0 {
			t.Errorf("messages[%d] carries raw assistant content: the old turns were replayed:\n%s", i, m.Raw)
		}
	}
	text := msgs[0].Blocks[0].Text
	for _, want := range []string{
		"The marketer's brief:\n" + exampleBrief,
		"The current draft (made earlier, before a system update):",
		first.Name, first.SMSBody, first.EmailSubject,
		"The marketer now says: Daha kısa yap",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the seeded brief does not contain %q:\n%s", want, text)
		}
	}
	// Two conversations, each valid on its own.
	for i, rs := range [][]llm.TurnRequest{reqs[:1], reqs[1:]} {
		if err := llm.CheckInvariants(rs); err != nil {
			t.Errorf("conversation %d breaks the provider's invariants:\n%v", i+1, err)
		}
	}

	conv, ok, err := e.Store.LoadConversation(t.Context(), c.ID)
	if err != nil || !ok {
		t.Fatalf("LoadConversation = %v, %v", ok, err)
	}
	if conv.Fingerprint != e.Engine.Fingerprint() {
		t.Errorf("fingerprint = %q, want the running engine's", conv.Fingerprint)
	}
	if len(conv.Messages) != 3 || e.turnCount(c.ID) != 3 {
		t.Errorf("%d messages stored (%d turns), want only the fresh conversation's 3", len(conv.Messages), e.turnCount(c.ID))
	}
	for _, m := range conv.Messages {
		if strings.Contains(string(m.Raw), "toolu_1") {
			t.Errorf("an old turn survived the reset: %s", m.Raw)
		}
	}
	if got := e.campaign(c.ID); got.Version != 3 {
		t.Errorf("version = %d, want 3", got.Version)
	}
	if runs := e.runs(c.ID); len(runs) != 2 || runs[1].Kind != "message" {
		t.Errorf("run records = %+v, want the kind of the request kept (message)", runs)
	}
}

// A run that fails changes nothing, the stale conversation included: the
// reset happens only together with the fresh conversation that replaces it.
func TestCompose_AFailedRunOnAStaleConversationLeavesItAsItWas(t *testing.T) {
	e := newEnv(t, []llm.Step{
		llm.Reply(tools(proposeCall("toolu_1"))),
		llm.Fail(&llm.APIError{Kind: llm.ErrOverloaded, Status: 529, Message: "overloaded"}),
	})
	c := e.draft(1)
	e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`).all(t)
	makeStale(e, c)
	before, _, err := e.Store.LoadConversation(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}

	frames := e.open(c.ID, `{"message":"Daha kısa yap"}`).all(t)

	if got := eventData(t, frames, "done")["end"]; got != "failed" {
		t.Fatalf("done = %v", got)
	}
	after, ok, err := e.Store.LoadConversation(t.Context(), c.ID)
	if err != nil || !ok {
		t.Fatalf("LoadConversation = %v, %v", ok, err)
	}
	if after.Fingerprint != staleFingerprint || len(after.Messages) != len(before.Messages) || e.turnCount(c.ID) != len(before.Messages) {
		t.Errorf("the stale conversation changed: fingerprint %q, %d messages", after.Fingerprint, len(after.Messages))
	}
	if diff := cmp.Diff(before.Owed, after.Owed); diff != "" {
		t.Errorf("owed changed (-before +after):\n%s", diff)
	}
}

func TestBuildSeed(t *testing.T) {
	draft := runner.SeedDraft{Name: "Sepet %30", Description: "İstanbul, sepete ekledi", SMS: "Selam {{first_name}}", Subject: "Merhaba", Body: "Gövde"}

	t.Run("everything fits", func(t *testing.T) {
		got := runner.BuildSeed(exampleBrief, draft, "Daha kısa yap")
		want := exampleBrief + "\n\n" +
			"The current draft (made earlier, before a system update):\n" +
			"- name: Sepet %30\n- audience: İstanbul, sepete ekledi\n- sms: Selam {{first_name}}\n- email subject: Merhaba\n- email body: Gövde\n\n" +
			"The marketer now says: Daha kısa yap"
		if got != want {
			t.Errorf("seed (-want +got):\n%s", cmp.Diff(want, got))
		}
	})
	t.Run("the alternate copy is listed after the primary", func(t *testing.T) {
		d := draft
		d.AltLanguage, d.AltSMS, d.AltSubject, d.AltBody = "en", "Hi {{first_name}}", "Hello", "Body"
		got := runner.BuildSeed(exampleBrief, d, "Daha kısa yap")
		want := exampleBrief + "\n\n" +
			"The current draft (made earlier, before a system update):\n" +
			"- name: Sepet %30\n- audience: İstanbul, sepete ekledi\n- sms: Selam {{first_name}}\n- email subject: Merhaba\n- email body: Gövde\n" +
			"- alt language: en\n- alt sms: Hi {{first_name}}\n- alt email subject: Hello\n- alt email body: Body\n\n" +
			"The marketer now says: Daha kısa yap"
		if got != want {
			t.Errorf("seed (-want +got):\n%s", cmp.Diff(want, got))
		}
	})
	t.Run("an empty draft says only what was asked", func(t *testing.T) {
		got := runner.BuildSeed(exampleBrief, runner.SeedDraft{}, "Avrupa yakası")
		want := exampleBrief + "\n\nThe marketer now says: Avrupa yakası"
		if got != want {
			t.Errorf("seed (-want +got):\n%s", cmp.Diff(want, got))
		}
	})
	t.Run("never over the engine's limit, the message kept whole", func(t *testing.T) {
		long := runner.SeedDraft{
			Name: strings.Repeat("a", 80), Description: strings.Repeat("d", 300), SMS: strings.Repeat("s", 160),
			Subject: strings.Repeat("u", 80), Body: strings.Repeat("ş", 5000),
		}
		for _, textRunes := range []int{13, 400, 600, 800, 900} {
			text := strings.Repeat("m", textRunes)
			got := runner.BuildSeed(strings.Repeat("b", 1000), long, text)
			if n := utf8.RuneCountInString(got); n > 1000 {
				t.Errorf("text of %d runes: seed is %d runes, over 1000", textRunes, n)
			}
			if !strings.HasSuffix(got, text) || (len(got) > len(text) && !strings.HasSuffix(got, "The marketer now says: "+text)) {
				t.Errorf("text of %d runes: the message was cut or moved:\n...%s", textRunes, got[max(0, len(got)-60):])
			}
			// The long fields are cut before the short ones are touched.
			if textRunes <= 400 && !strings.Contains(got, "- name: "+strings.Repeat("a", 80)) {
				t.Errorf("text of %d runes: the name must survive while the long fields are cut:\n%s", textRunes, got)
			}
		}
	})
	t.Run("a message that leaves no room is sent alone", func(t *testing.T) {
		text := strings.Repeat("m", 990)
		if got := runner.BuildSeed(exampleBrief, draft, text); got != text {
			t.Errorf("seed = %d runes, want the message alone", utf8.RuneCountInString(got))
		}
	})
	t.Run("never cuts a character", func(t *testing.T) {
		got := runner.BuildSeed(strings.Repeat("ş", 1000), runner.SeedDraft{Body: strings.Repeat("İ", 2000)}, "x")
		if !utf8.ValidString(got) || utf8.RuneCountInString(got) > 1000 {
			t.Errorf("seed is not valid or too long: %d runes", utf8.RuneCountInString(got))
		}
	})
}
