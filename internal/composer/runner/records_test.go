package runner_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
)

// What a run leaves for the compose screen to read after a reload (T16): the
// draft Claude last proposed, and the question it is waiting on.

func (e *env) pendingQuestion(c domain.Campaign) string {
	e.t.Helper()
	got, err := e.Store.PendingQuestion(e.t.Context(), c.ID)
	if err != nil {
		e.t.Fatalf("PendingQuestion: %v", err)
	}
	return got
}

func (e *env) lastProposal(c domain.Campaign) *store.ProposalSnapshot {
	e.t.Helper()
	got, err := e.Store.LastProposal(e.t.Context(), c.ID)
	if err != nil {
		e.t.Fatalf("LastProposal: %v", err)
	}
	return got
}

func snapshotOfDraft(c domain.Campaign) *store.ProposalSnapshot {
	snap := store.ProposalSnapshot{
		Name: c.Name, SMSBody: c.SMSBody, EmailSubject: c.EmailSubject, EmailBody: c.EmailBody,
		Rule: c.Rule, RuleDescription: c.RuleDescription, Language: c.Language,
	}
	if a := c.AltCopy; a != nil {
		snap.AltLanguage, snap.AltSMSBody, snap.AltEmailSubject, snap.AltEmailBody = a.Language, a.SMSBody, a.EmailSubject, a.EmailBody
	}
	return &snap
}

// A brief that Claude answers with a question: nothing has been proposed, and
// the question is kept until the marketer answers it.
func TestCompose_AQuestionBeforeAnyProposalIsKeptAndProposesNothing(t *testing.T) {
	const question = "Avrupa yakası mı, tüm İstanbul mu?"
	e := newEnv(t, []llm.Step{llm.Reply(tools(askCall("toolu_1", question))), llm.Reply(tools(proposeCall("toolu_2")))})
	c := e.draft(1)

	e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`).all(t)

	if got := e.pendingQuestion(c); got != question {
		t.Errorf("pending question = %q, want %q", got, question)
	}
	if got := e.lastProposal(c); got != nil {
		t.Errorf("last proposal = %+v, want none: Claude has only asked", got)
	}

	e.open(c.ID, `{"answer":"Sadece Avrupa yakası"}`).all(t)

	if got := e.pendingQuestion(c); got != "" {
		t.Errorf("pending question = %q after the answer, want none", got)
	}
	if got, want := e.lastProposal(c), snapshotOfDraft(e.campaign(c.ID)); !cmp.Equal(want, got) {
		t.Errorf("last proposal = %+v, want what the answer run proposed %+v", got, want)
	}
}

// Row 7 and 8 through the runner: a question after the marketer's own edits
// leaves Claude's proposal as it was, and the answer replaces both records.
func TestCompose_AQuestionAfterTheMarketersEditsKeepsClaudesProposalAndWaitsForTheAnswer(t *testing.T) {
	e := newEnv(t, []llm.Step{
		llm.Reply(tools(proposeCall("toolu_1"))),
		llm.Reply(tools(askCall("toolu_2", "Hangi gün?"))),
		llm.Reply(tools(proposeCall("toolu_3"))),
	})
	c := e.draft(1)
	e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`).all(t)
	first := e.campaign(c.ID)
	claudes := snapshotOfDraft(first)
	if got := e.lastProposal(c); !cmp.Equal(claudes, got) {
		t.Fatalf("after the first run: last proposal = %+v, want %+v", got, claudes)
	}
	edited := domain.Draft{
		Name: first.Name, Rule: first.Rule, RuleDescription: first.RuleDescription, SMSBody: "Elle yazılmış SMS",
		EmailSubject: first.EmailSubject, EmailBody: first.EmailBody, Audience: first.Audience,
	}
	if _, err := e.Store.UpdateDraft(t.Context(), c.ID, first.Version, edited); err != nil {
		t.Fatal(err)
	}

	e.open(c.ID, `{"message":"Bir de tarih ekle"}`).all(t) // asks a question

	if got := e.pendingQuestion(c); got != "Hangi gün?" {
		t.Errorf("pending question = %q, want the question Claude asked", got)
	}
	if got := e.lastProposal(c); !cmp.Equal(claudes, got) {
		t.Errorf("after the question: last proposal = %+v, want Claude's own proposal %+v, not the marketer's edit", got, claudes)
	}

	e.open(c.ID, `{"answer":"Cuma"}`).all(t)

	if got := e.pendingQuestion(c); got != "" {
		t.Errorf("pending question = %q after the answer, want none", got)
	}
	if got, want := e.lastProposal(c), snapshotOfDraft(e.campaign(c.ID)); !cmp.Equal(want, got) {
		t.Errorf("after the answer: last proposal = %+v, want the new proposal %+v", got, want)
	}
}

// A run that fails writes nothing, so the question it was meant to answer is
// still owed, and the screen can still show it.
func TestCompose_AFailedAnswerRunLeavesTheQuestionPending(t *testing.T) {
	e := newEnv(t, []llm.Step{
		llm.Reply(tools(askCall("toolu_1", "Hangi gün?"))),
		llm.Fail(&llm.APIError{Kind: llm.ErrOverloaded, Status: 529, Message: "overloaded"}),
	})
	c := e.draft(1)
	e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`).all(t)

	e.open(c.ID, `{"answer":"Cuma"}`).all(t)

	if runs := e.runs(c.ID); len(runs) != 2 || runs[1].End != "failed" {
		t.Fatalf("run records = %+v, want the answer run failed", runs)
	}
	if got := e.pendingQuestion(c); got != "Hangi gün?" {
		t.Errorf("pending question = %q after a failed answer, want it still owed", got)
	}
}
