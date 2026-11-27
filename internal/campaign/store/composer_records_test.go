package store_test

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

func claudeAsks(question string, seen store.ProposalSnapshot) func(*store.FinishRun) {
	return func(f *store.FinishRun) {
		f.Kind, f.EndState, f.Draft = "message", "question", nil
		f.Conversation.LastProposal, f.Conversation.PendingQuestion = seen, question
	}
}

// editedBy puts the marketer's own words in the draft and returns what Claude
// is shown of it when the next run starts: the snapshot a question run stores.
func (e env) editedBy(t *testing.T, id uuid.UUID, sms string) store.ProposalSnapshot {
	t.Helper()
	saved, err := e.store.GetCampaign(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	d := domain.Draft{Name: saved.Name, Rule: saved.Rule, RuleDescription: saved.RuleDescription, SMSBody: sms, EmailSubject: saved.EmailSubject, EmailBody: saved.EmailBody, Audience: saved.Audience}
	if _, err := e.store.UpdateDraft(t.Context(), id, saved.Version, d); err != nil {
		t.Fatalf("UpdateDraft: %v", err)
	}
	return store.ProposalSnapshot{Name: d.Name, SMSBody: sms, EmailSubject: d.EmailSubject, EmailBody: d.EmailBody, Rule: d.Rule, RuleDescription: d.RuleDescription}
}

// T16 row 7: "Claude's proposal" is what a run last proposed. A run that ends in a
// question stores the draft as the marketer had edited it (that is what Claude
// was shown), and that must not become Claude's proposal.
func TestLastProposal_AQuestionRunAfterTheMarketersEditsDoesNotReplaceClaudesProposal(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, e.acquire(t, c.ID), proposed(claudesDraft()))); err != nil {
		t.Fatal(err)
	}
	seen := e.editedBy(t, c.ID, "Elle yazılmış SMS")

	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, e.acquire(t, c.ID), claudeAsks("Hangi gün?", seen))); err != nil {
		t.Fatal(err)
	}

	got, err := e.store.LastProposal(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(ptr(claudesDraft()), got); diff != "" {
		t.Errorf("after a question (-want Claude's proposal +got):\n%s", diff)
	}
	// What Claude saw is still kept, for the next run to tell the edits from.
	conv, ok, err := e.store.LoadConversation(t.Context(), c.ID)
	if err != nil || !ok || conv.LastProposal == nil || conv.LastProposal.SMSBody != "Elle yazılmış SMS" {
		t.Errorf("conversation last proposal = %+v, %v, %v; want the draft Claude was shown", conv.LastProposal, ok, err)
	}
}

func TestLastProposal_ALaterProposalReplacesIt(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, e.acquire(t, c.ID), proposed(claudesDraft()))); err != nil {
		t.Fatal(err)
	}
	later := claudesDraft()
	later.Name, later.SMSBody = "Kasım sepeti", "Daha kısa"

	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, e.acquire(t, c.ID), proposed(later))); err != nil {
		t.Fatal(err)
	}

	got, err := e.store.LastProposal(t.Context(), c.ID)
	if err != nil || !cmp.Equal(ptr(later), got) {
		t.Errorf("LastProposal = %+v, %v; want the later proposal", got, err)
	}
}

// A conversation written before the column existed has no last_proposed. Its
// last_proposal is the best there is, as long as it is a proposal.
func TestLastProposal_ARowFromBeforeFallsBackToTheSnapshotWhenItIsAProposal(t *testing.T) {
	tests := []struct {
		name     string
		snapshot string
		want     *store.ProposalSnapshot
	}{
		{"a proposal with its copy and rule", `{"name":"Sepet %30","sms_body":"Selam","email_subject":"Konu","email_body":"Gövde"}`,
			&store.ProposalSnapshot{Name: "Sepet %30", SMSBody: "Selam", EmailSubject: "Konu", EmailBody: "Gövde"}},
		{"only a name, which every draft has (it is derived from the brief): nothing was proposed", `{"name":"Son 30 günde sepetine ürün ekleyip"}`, nil},
		{"no name", `{}`, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			c := e.createDraft(t, 1)
			if _, err := e.store.FinishComposeRun(t.Context(), finish(c, e.acquire(t, c.ID))); err != nil {
				t.Fatal(err)
			}
			if _, err := e.pool.Exec(t.Context(), `UPDATE composer_conversations SET last_proposed = NULL, last_proposal = $2::jsonb WHERE campaign_id = $1`, c.ID, tc.snapshot); err != nil {
				t.Fatal(err)
			}

			got, err := e.store.LastProposal(t.Context(), c.ID)

			if err != nil || !cmp.Equal(tc.want, got) {
				t.Errorf("LastProposal = %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

// A conversation that is replaced (its fingerprint changed) starts a fresh row;
// Claude's earlier proposal is still the one "Reset to Claude's draft" means.
func TestLastProposal_SurvivesAReplacedConversationThatEndsInAQuestion(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, e.acquire(t, c.ID), proposed(claudesDraft()))); err != nil {
		t.Fatal(err)
	}
	asks := func(f *store.FinishRun) {
		claudeAsks("Hangi gün?", store.ProposalSnapshot{Name: "x", SMSBody: "y"})(f)
		f.Conversation.Replace, f.Conversation.Fingerprint = true, "fp-2"
	}

	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, e.acquire(t, c.ID), asks)); err != nil {
		t.Fatal(err)
	}

	got, err := e.store.LastProposal(t.Context(), c.ID)
	if err != nil || !cmp.Equal(ptr(claudesDraft()), got) {
		t.Errorf("LastProposal = %+v, %v; want Claude's earlier proposal", got, err)
	}
}

// T16 row 8: the question waits in the conversation until a run that writes the
// conversation again answers it. A run that fails writes nothing, so it leaves
// the question where it was.
func TestPendingQuestion_IsSetByAQuestionRunAndClearedByTheNextOneThatWritesTheConversation(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	pending := func(want string) {
		t.Helper()
		got, err := e.store.PendingQuestion(t.Context(), c.ID)
		if err != nil || got != want {
			t.Errorf("PendingQuestion = %q, %v; want %q", got, err, want)
		}
	}
	pending("") // no conversation

	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, e.acquire(t, c.ID), proposed(claudesDraft()))); err != nil {
		t.Fatal(err)
	}
	pending("") // a proposal asks nothing

	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, e.acquire(t, c.ID), claudeAsks("Hangi gün?", claudesDraft()))); err != nil {
		t.Fatal(err)
	}
	pending("Hangi gün?")

	failed := func(f *store.FinishRun) { f.Kind, f.EndState, f.Conversation, f.Draft = "answer", "failed", nil, nil }
	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, e.acquire(t, c.ID), failed)); err != nil {
		t.Fatal(err)
	}
	pending("Hangi gün?") // the failed run changed nothing: the question is still owed

	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, e.acquire(t, c.ID), claudeAsks("Hangi saat?", claudesDraft()))); err != nil {
		t.Fatal(err)
	}
	pending("Hangi saat?") // a new question replaces the old

	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, e.acquire(t, c.ID), func(f *store.FinishRun) { f.Kind = "answer" })); err != nil {
		t.Fatal(err)
	}
	pending("") // answered by a proposal
}

func TestPendingQuestion_AResetConversationHasNone(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	if _, err := e.store.FinishComposeRun(t.Context(), finish(c, e.acquire(t, c.ID), claudeAsks("Hangi gün?", claudesDraft()))); err != nil {
		t.Fatal(err)
	}
	if err := e.store.InTx(t.Context(), func(tx pgx.Tx) error { return e.store.ResetConversation(t.Context(), tx, c.ID) }); err != nil {
		t.Fatal(err)
	}

	got, err := e.store.PendingQuestion(t.Context(), c.ID)

	if err != nil || got != "" {
		t.Errorf("PendingQuestion = %q, %v; want none after the conversation was reset", got, err)
	}
}

func TestPendingQuestion_UnknownCampaignIsErrNotFound(t *testing.T) {
	e := newEnv(t)

	_, err := e.store.PendingQuestion(t.Context(), uuid.New())

	if !errors.Is(err, store.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}
