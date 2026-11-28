package runner_test

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
)

// Row 2: a refine after the marketer edited the draft by hand. The result
// owed to the last proposal is filled from the draft as it is now, and the
// edits since that proposal go to Claude.
func TestCompose_RefineFillsTheOwedResultFromTheCurrentDraftAndSendsTheEdits(t *testing.T) {
	const newSMS = "Elif'e özel: {{first_name}}, %30 indirim seni bekliyor."
	e := newEnv(t, []llm.Step{
		llm.Reply(oddly(tools(proposeCall("toolu_1")))),
		llm.Reply(oddly(tools(proposeCall("toolu_2")))),
	})
	c := e.draft(1)
	e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`).all(t)

	// The marketer edits the SMS by hand between the runs: a PATCH.
	first := e.campaign(c.ID)
	edited := domain.Draft{
		Name: first.Name, Rule: first.Rule, RuleDescription: first.RuleDescription, SMSBody: newSMS,
		EmailSubject: first.EmailSubject, EmailBody: first.EmailBody, Audience: first.Audience,
	}
	third, err := e.Store.UpdateDraft(t.Context(), c.ID, first.Version, edited)
	if err != nil || third.Version != 3 {
		t.Fatalf("UpdateDraft = version %d, %v; want 3", third.Version, err)
	}

	frames := e.open(c.ID, `{"message":"Daha kısa yap"}`).all(t)

	if got := eventData(t, frames, "done")["end"]; got != "proposed" {
		t.Fatalf("done = %v, want proposed (events %v)", got, keys(frames))
	}
	reqs := e.Script.Requests()
	if len(reqs) != 2 {
		t.Fatalf("%d requests, want 2", len(reqs))
	}
	msgs := reqs[1].Messages
	user := msgs[len(msgs)-1]
	wantBlocks := []llm.Block{
		{Type: llm.BlockToolResult, ToolUseID: "toolu_1", Content: `{"status":"saved","draft_version":3,"audience":{"sms":1100,"email":1200}}`},
		{Type: llm.BlockText, Text: "The marketer edited the draft since your last proposal:\n" +
			"- sms_body: " + strconv.Quote(first.SMSBody) + " → " + strconv.Quote(newSMS)},
		{Type: llm.BlockText, Text: "The marketer says:\nDaha kısa yap"},
	}
	if user.Role != llm.RoleUser {
		t.Errorf("the last message is %q, want the user's", user.Role)
	}
	if diff := cmp.Diff(wantBlocks, user.Blocks); diff != "" {
		t.Errorf("the refine message (-want +got):\n%s", diff)
	}
	// The history is replayed: the first run's turns are the prefix, and the
	// whole conversation obeys the provider's rules.
	if len(msgs) != 4 {
		t.Errorf("the refine request has %d messages, want brief, context, the proposal and the new user message", len(msgs))
	}
	e.checkInvariants()

	if got := eventData(t, frames, "proposal")["version"]; got != float64(4) {
		t.Errorf("proposal version = %v, want 4 (the manual edit was v3)", got)
	}
	if got := e.campaign(c.ID); got.Version != 4 {
		t.Errorf("version = %d, want 4", got.Version)
	}
	runs := e.runs(c.ID)
	if len(runs) != 2 || runs[1].Kind != "message" || runs[1].End != "proposed" {
		t.Errorf("run records = %+v, want a brief run then a message run", runs)
	}
}

// With no manual edit the refine tells Claude nothing about edits.
func TestCompose_RefineWithoutEditsSendsNone(t *testing.T) {
	e := newEnv(t, []llm.Step{llm.Reply(tools(proposeCall("toolu_1"))), llm.Reply(tools(proposeCall("toolu_2")))})
	c := e.draft(1)
	e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`).all(t)

	e.open(c.ID, `{"message":"Daha kısa yap"}`).all(t)

	msgs := e.Script.Requests()[1].Messages
	user := msgs[len(msgs)-1]
	if len(user.Blocks) != 2 || user.Blocks[0].Type != llm.BlockToolResult || user.Blocks[1].Text != "The marketer says:\nDaha kısa yap" {
		t.Errorf("blocks = %+v; want the result, then the message", user.Blocks)
	}
	// The result Claude reads is the saved version: v2 after the first run.
	if want := `{"status":"saved","draft_version":2,"audience":{"sms":1100,"email":1200}}`; user.Blocks[0].Content != want {
		t.Errorf("result = %s, want %s", user.Blocks[0].Content, want)
	}
}

// A day later the date goes after the user message as a system message.
func TestCompose_ARefineOnALaterDayAddsTheDate(t *testing.T) {
	e := newEnv(t, []llm.Step{llm.Reply(tools(proposeCall("toolu_1"))), llm.Reply(tools(proposeCall("toolu_2")))})
	c := e.draft(1)
	e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`).all(t)
	e.Clock.Advance(24 * time.Hour)

	e.open(c.ID, `{"message":"Yarın için güncelle"}`).all(t)

	msgs := e.Script.Requests()[1].Messages
	n := len(msgs)
	if msgs[n-1].Role != llm.RoleSystem || msgs[n-2].Role != llm.RoleUser {
		t.Fatalf("the date must be the last entry, after the user message: %v", rolesOf(msgs))
	}
	if got := msgs[n-1].Blocks[0].Text; got != "Today is 2026-11-27." {
		t.Errorf("date message = %q, want the marketer's new day", got)
	}
	e.checkInvariants()
}

func rolesOf(msgs []llm.Message) []llm.Role {
	out := make([]llm.Role, len(msgs))
	for i, m := range msgs {
		out[i] = m.Role
	}
	return out
}

// Row 3: Claude asks, the marketer answers.
func TestCompose_QuestionThenAnswer(t *testing.T) {
	const question = "Avrupa yakası mı, tüm İstanbul mu?"
	const answer = "Sadece Avrupa yakası"
	count := tools(countCall("toolu_1"), askCall("toolu_2", question))
	e := newEnv(t, []llm.Step{llm.Reply(count), llm.Reply(tools(proposeCall("toolu_3")))})
	c := e.draft(1)

	frames := e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`).all(t)

	wantKeys := []string{"run", "step", "step", "audience", "step", "step", "question", "done"}
	if diff := cmp.Diff(wantKeys, withoutDrafts(keys(frames))); diff != "" {
		t.Errorf("events of the question run (-want +got):\n%s", diff)
	}
	if got := eventData(t, frames, "question")["text"]; got != question {
		t.Errorf("question = %v", got)
	}
	if got := eventData(t, frames, "done")["end"]; got != "question" {
		t.Errorf("done = %v, want question", got)
	}
	if got := e.campaign(c.ID); got.Version != 1 || got.Name != c.Name {
		t.Errorf("a question changed the draft: %+v", got)
	}
	conv, ok, err := e.Store.LoadConversation(t.Context(), c.ID)
	if err != nil || !ok || len(conv.Messages) != 3 {
		t.Fatalf("conversation = %d messages, %v, %v; want the brief, its context and Claude's turn", len(conv.Messages), ok, err)
	}
	if runs := e.runs(c.ID); len(runs) != 1 || runs[0].End != "question" {
		t.Errorf("run records = %+v", runs)
	}
	if l := e.lease(c.ID); l.RunID != nil {
		t.Errorf("the lease is still held after a question: %+v", l)
	}

	// While a question is pending, only an answer continues the conversation.
	r := e.post(c.ID.String(), `{"message":"Daha kısa yap"}`)
	if r.status != http.StatusUnprocessableEntity || r.problem(t) != "question_pending" {
		t.Errorf("a message while a question is pending: %d %s", r.status, r.body)
	}
	if l := e.lease(c.ID); l.RunID != nil || l.Runs != 1 {
		t.Errorf("a refused request must give the lease back and not count as a run: %+v", l)
	}

	frames = e.open(c.ID, `{"answer":`+jsonString(answer)+`}`).all(t)

	if got := eventData(t, frames, "done")["end"]; got != "proposed" {
		t.Fatalf("done = %v, want proposed (%v)", got, keys(frames))
	}
	msgs := e.Script.Requests()[1].Messages
	user := msgs[len(msgs)-1]
	if len(user.Blocks) != 3 || user.Blocks[0].ToolUseID != "toolu_1" || user.Blocks[1].ToolUseID != "toolu_2" ||
		user.Blocks[1].Content != `{"status":"answered","note":"the marketer's answer is in their message below"}` ||
		user.Blocks[2].Type != llm.BlockText || user.Blocks[2].Text != "The marketer answers your question:\n"+answer {
		t.Errorf("the answer message = %+v; want both results (the question's neutral), then the answer as text", user.Blocks)
	}
	if got := e.campaign(c.ID); got.Version != 2 || got.SMSBody == "" {
		t.Errorf("the draft after the answer: %+v", got)
	}
	e.checkInvariants()

	// Nothing is pending any more: an answer is now refused.
	r = e.post(c.ID.String(), `{"answer":"yine de"}`)
	if r.status != http.StatusUnprocessableEntity || r.problem(t) != "no_question" {
		t.Errorf("an answer with no question pending: %d %s", r.status, r.body)
	}
}

// Every field the marketer can edit by hand is reported, in a fixed order.
func TestCompose_EditsToEveryFieldAreSent(t *testing.T) {
	e := newEnv(t, []llm.Step{llm.Reply(tools(proposeCall("toolu_1"))), llm.Reply(tools(proposeCall("toolu_2")))})
	c := e.draft(1)
	e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`).all(t)
	first := e.campaign(c.ID)
	edited := domain.Draft{
		Name: "Kasım sepeti", Rule: first.Rule, RuleDescription: first.RuleDescription, SMSBody: "Yeni SMS",
		EmailSubject: "Yeni konu", EmailBody: "Yeni gövde", Audience: first.Audience,
	}
	if _, err := e.Store.UpdateDraft(t.Context(), c.ID, first.Version, edited); err != nil {
		t.Fatal(err)
	}

	e.open(c.ID, `{"message":"Tamam"}`).all(t)

	msgs := e.Script.Requests()[1].Messages
	blocks := msgs[len(msgs)-1].Blocks
	want := "The marketer edited the draft since your last proposal:\n" +
		"- name: " + strconv.Quote(first.Name) + " → \"Kasım sepeti\"\n" +
		"- sms_body: " + strconv.Quote(first.SMSBody) + " → \"Yeni SMS\"\n" +
		"- email_subject: " + strconv.Quote(first.EmailSubject) + " → \"Yeni konu\"\n" +
		"- email_body: " + strconv.Quote(first.EmailBody) + " → \"Yeni gövde\""
	if len(blocks) != 3 || blocks[1].Text != want {
		t.Errorf("blocks = %+v\nwant the edits block:\n%s", blocks, want)
	}
}

// A run that only asks a question has told Claude about the edits, so the
// run after it must not tell them again: the baseline moves to the draft as
// Claude last saw it.
func TestCompose_AQuestionRunDoesNotRepeatEditsTheNextRunAlreadyHeard(t *testing.T) {
	e := newEnv(t, []llm.Step{
		llm.Reply(tools(proposeCall("toolu_1"))),
		llm.Reply(tools(askCall("toolu_2", "Hangi gün?"))),
		llm.Reply(tools(proposeCall("toolu_3"))),
	})
	c := e.draft(1)
	e.open(c.ID, `{"brief":`+jsonString(exampleBrief)+`}`).all(t)
	first := e.campaign(c.ID)
	edited := domain.Draft{
		Name: first.Name, Rule: first.Rule, RuleDescription: first.RuleDescription, SMSBody: "Elle yazılmış SMS",
		EmailSubject: first.EmailSubject, EmailBody: first.EmailBody, Audience: first.Audience,
	}
	if _, err := e.Store.UpdateDraft(t.Context(), c.ID, first.Version, edited); err != nil {
		t.Fatal(err)
	}
	e.open(c.ID, `{"message":"Bir de tarih ekle"}`).all(t) // asks a question
	reqs := e.Script.Requests()
	if got := reqs[1].Messages[len(reqs[1].Messages)-1].Blocks; len(got) != 3 || !strings.Contains(got[1].Text, "Elle yazılmış SMS") {
		t.Fatalf("the question run must have been told the edit: %+v", got)
	}

	e.open(c.ID, `{"answer":"Cuma"}`).all(t)

	msgs := e.Script.Requests()[2].Messages
	for _, b := range msgs[len(msgs)-1].Blocks {
		if strings.Contains(b.Text, "edited the draft") {
			t.Errorf("the answer run repeats edits Claude has already been told:\n%s", b.Text)
		}
	}
	e.checkInvariants()
}
