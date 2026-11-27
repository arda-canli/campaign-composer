package api_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

// T16: the compose screen's records survive a reload, and the brief is the
// marketer's until Claude has drafted from it.

type pendingJSON struct {
	PendingQuestion *string `json:"pending_question"`
	Composing       bool    `json:"composing"`
}

func campaignPath(id uuid.UUID) string { return "/v1/campaigns/" + id.String() }

// asks is a compose run that ends in a question and proposes nothing.
func asks(question string) func(*store.FinishRun) {
	return func(f *store.FinishRun) {
		f.Kind, f.EndState, f.Draft = "message", "question", nil
		f.Conversation.PendingQuestion = question
	}
}

func (f *fixture) pending(id uuid.UUID) pendingJSON {
	f.t.Helper()
	rec := f.do(http.MethodGet, campaignPath(id), nil)
	if rec.Code != http.StatusOK {
		f.t.Fatalf("GET campaign: status %d: %s", rec.Code, rec.Body)
	}
	return decode[pendingJSON](f.t, rec)
}

func TestGetCampaign_CarriesThePendingQuestionAfterAQuestionRun(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, nil)
	f.composeRun(c, asks("Avrupa yakası mı, tüm İstanbul mu?"))

	got := f.pending(c.ID)

	if got.PendingQuestion == nil || *got.PendingQuestion != "Avrupa yakası mı, tüm İstanbul mu?" || got.Composing {
		t.Errorf("pending_question = %v, composing = %v; want the question, not composing", got.PendingQuestion, got.Composing)
	}
}

func TestGetCampaign_HasNoPendingQuestionUntilClaudeAsksOneAndAfterItIsAnswered(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, nil)
	if got := f.pending(c.ID); got.PendingQuestion != nil {
		t.Errorf("a campaign nobody composed has pending_question %q, want null", *got.PendingQuestion)
	}
	f.composeRun(c, asks("Hangi gün?"))
	f.env.Clock.Advance(time.Minute)

	f.composeRun(c, func(f *store.FinishRun) { f.Kind = "answer" }) // proposes

	if got := f.pending(c.ID); got.PendingQuestion != nil {
		t.Errorf("after the answer pending_question is %q, want null", *got.PendingQuestion)
	}
}

// While a run is working the question is being answered, so the screen must not
// offer it again; when the run is over (and did not answer it) it is back.
func TestGetCampaign_AQuestionIsHiddenWhileARunWorksAndBackIfTheRunFails(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, nil)
	f.composeRun(c, asks("Hangi gün?"))
	run := uuid.New()
	if err := f.env.Store.AcquireComposeLease(t.Context(), c.ID, run, f.env.Clock.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	during := f.pending(c.ID)

	if !during.Composing || during.PendingQuestion != nil {
		t.Errorf("while composing: composing = %v, pending_question = %v; want true and null", during.Composing, during.PendingQuestion)
	}
	failed := store.FinishRun{
		CampaignID: c.ID, RunID: run, Kind: "answer", EndState: "failed", FailureCode: "llm_unavailable", Turns: 1,
		StartedAt: f.env.Clock.Now(), FinishedAt: f.env.Clock.Now(), UserName: demoName,
	}
	if _, err := f.env.Store.FinishComposeRun(t.Context(), failed); err != nil {
		t.Fatal(err)
	}

	after := f.pending(c.ID)

	if after.Composing || after.PendingQuestion == nil || *after.PendingQuestion != "Hangi gün?" {
		t.Errorf("after the failed run: composing = %v, pending_question = %v; want false and the question still owed", after.Composing, after.PendingQuestion)
	}
}

// A campaign that is not a draft has no question to show.
func TestGetCampaign_APendingQuestionIsNotShownOnceTheCampaignIsNotADraft(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, nil)
	f.composeRun(c, asks("Hangi gün?"))
	f.approveInStore(c.ID)

	if got := f.pending(c.ID); got.PendingQuestion != nil {
		t.Errorf("pending_question = %q for an approving campaign, want null", *got.PendingQuestion)
	}
}

func TestPatch_TheAnswerCarriesThePendingQuestionToo(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, nil)
	f.composeRun(c, asks("Hangi gün?"))
	version := f.campaign(c.ID).Version

	rec := f.patch(c.ID, map[string]any{"version": version, "name": "Elle"})

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
	}
	if got := decode[pendingJSON](t, rec); got.PendingQuestion == nil || *got.PendingQuestion != "Hangi gün?" {
		t.Errorf("pending_question = %v after an edit, want the question still shown", got.PendingQuestion)
	}
}

// The question is model text for the signed-in marketer, as the stream already
// is. The runs route stays free of anything that was said.
func TestComposeRuns_StillCarryNoText(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, nil)
	f.composeRun(c, asks("Hangi gün, hangi saat, hangi şehir?"))

	body := f.do(http.MethodGet, runsPath(c.ID), nil).Body.String()

	if strings.Contains(body, "Hangi gün") || strings.Contains(body, "pending_question") {
		t.Errorf("the runs route carries the question: %s", body)
	}
}

func TestGetCampaign_WithoutAComposeReaderThereIsNoQuestionAndNoFailure(t *testing.T) {
	f := newFixture(t, func(o *fixtureOptions) { o.noComposeRecords = true })
	c := f.seed(1, nil)

	if got := f.pending(c.ID); got.PendingQuestion != nil {
		t.Errorf("pending_question = %q, want null", *got.PendingQuestion)
	}
}

// Row 7 through the route: after a question that follows the marketer's own
// edits, Claude's proposal is still what it proposed.
func TestProposal_IsStillClaudesAfterAQuestionRunFollowingTheMarketersEdits(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, nil)
	f.composeRun(c)
	edit := f.patch(c.ID, map[string]any{"version": f.campaign(c.ID).Version, "sms_body": "Merhaba {{first_name}}, elle yazdım."})
	if edit.Code != http.StatusOK {
		t.Fatalf("edit: status %d: %s", edit.Code, edit.Body)
	}
	f.env.Clock.Advance(time.Minute)

	f.composeRun(c, asks("Hangi gün?"), func(fin *store.FinishRun) {
		// What a question run stores as the last draft Claude saw: the edited one.
		fin.Conversation.LastProposal.SMSBody = "Merhaba {{first_name}}, elle yazdım."
	})

	got := decode[proposalAnswer](t, f.do(http.MethodGet, proposalPath(c.ID), nil)).Proposal
	if got == nil || got.SMSBody != goodSMS {
		t.Errorf("proposal = %+v, want Claude's SMS %q and not the marketer's edit", got, goodSMS)
	}
}

// ---- the brief ----

func TestPatch_TheBriefCanBeEditedBeforeClaudeHasDraftedFromIt(t *testing.T) {
	f := newFixture(t)
	created := f.create("Eski bir brief")
	id := mustParse(t, created.ID)
	newBrief := "  Yeni brief: sepetini unutanlara hatırlatma\nSamimi olsun.  "

	rec := f.patch(id, map[string]any{"version": created.Version, "brief": newBrief})

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
	}
	got := decode[campaignJSON](t, rec)
	if got.Brief != newBrief {
		t.Errorf("brief = %q, want it stored exactly as written, as create does", got.Brief)
	}
	if got.Name != "Yeni brief: sepetini unutanlara hatırlatma Samimi olsun." || got.Version != created.Version+1 {
		t.Errorf("name = %q, version = %d; want the name derived from the new brief and the next version", got.Name, got.Version)
	}
	if stored := f.campaign(id); stored.Brief != newBrief {
		t.Errorf("stored brief = %q", stored.Brief)
	}
}

// A name the marketer chose is theirs; only the name the brief gave follows the brief.
func TestPatch_TheNameFollowsTheBriefOnlyWhileTheMarketerHasNotNamedTheCampaign(t *testing.T) {
	t.Run("a name the marketer chose stays", func(t *testing.T) {
		f := newFixture(t)
		created := f.create("Eski brief")
		id := mustParse(t, created.ID)
		named := decode[campaignJSON](t, f.patch(id, map[string]any{"version": created.Version, "name": "Kasım kampanyası"}))

		got := decode[campaignJSON](t, f.patch(id, map[string]any{"version": named.Version, "brief": "Yeni brief"}))

		if got.Name != "Kasım kampanyası" || got.Brief != "Yeni brief" {
			t.Errorf("name = %q, brief = %q; want the marketer's name kept", got.Name, got.Brief)
		}
	})
	t.Run("a name sent with the brief wins", func(t *testing.T) {
		f := newFixture(t)
		created := f.create("Eski brief")

		got := decode[campaignJSON](t, f.patch(mustParse(t, created.ID), map[string]any{"version": created.Version, "brief": "Yeni brief", "name": "Elle verilen ad"}))

		if got.Name != "Elle verilen ad" {
			t.Errorf("name = %q, want the one in the same request", got.Name)
		}
	})
	t.Run("a name the brief gave follows it again after an edit that left it alone", func(t *testing.T) {
		f := newFixture(t)
		created := f.create("Birinci brief")
		id := mustParse(t, created.ID)
		first := decode[campaignJSON](t, f.patch(id, map[string]any{"version": created.Version, "brief": "İkinci brief"}))

		got := decode[campaignJSON](t, f.patch(id, map[string]any{"version": first.Version, "brief": "Üçüncü brief"}))

		if got.Name != "Üçüncü brief" {
			t.Errorf("name = %q, want it to keep following the brief", got.Name)
		}
	})
}

func TestPatch_ABriefOutsideOneToAThousandRunesIsRefusedLikeCreate(t *testing.T) {
	tests := []struct {
		name, brief, code string
	}{
		{"empty", "", "required"},
		{"whitespace only", " \n\t ", "required"},
		{"1001 runes", strings.Repeat("ş", 1001), "too_long"},
		{"a NUL character", "a\u0000b", "invalid"},
	}
	f := newFixture(t)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			created := f.create("Eski brief")
			id := mustParse(t, created.ID)
			f.spy.reset()

			p := wantProblem(t, f.patch(id, map[string]any{"version": created.Version, "brief": tc.brief}), http.StatusUnprocessableEntity, "invalid_draft")

			if !hasIssue(p.Issues, "brief", tc.code) {
				t.Errorf("issues = %+v, want one on brief with code %s", p.Issues, tc.code)
			}
			if n := f.spy.count("UpdateDraft"); n != 0 {
				t.Errorf("UpdateDraft was called %d times for a refused brief", n)
			}
			if got := f.campaign(id); got.Brief != "Eski brief" {
				t.Errorf("brief = %q, want it unchanged", got.Brief)
			}
		})
	}
	t.Run("exactly a thousand runes", func(t *testing.T) {
		created := f.create("Eski brief")
		brief := strings.Repeat("ş", 1000)

		rec := f.patch(mustParse(t, created.ID), map[string]any{"version": created.Version, "brief": brief})

		if rec.Code != http.StatusOK || decode[campaignJSON](t, rec).Brief != brief {
			t.Errorf("status = %d; a brief of 1000 runes must be accepted whole", rec.Code)
		}
	})
}

func TestPatch_TheBriefIsLockedOnceClaudeHasDraftedFromIt(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, nil)
	f.composeRun(c)
	cur := f.campaign(c.ID)

	p := wantProblem(t, f.patch(c.ID, map[string]any{"version": cur.Version, "brief": "Başka bir brief"}), http.StatusConflict, "conflict")

	if want := "the brief can't change once Claude has drafted from it; start a new campaign"; p.Detail != want {
		t.Errorf("detail = %q, want %q", p.Detail, want)
	}
	if got := f.campaign(c.ID); got.Brief != c.Brief || got.Version != cur.Version {
		t.Errorf("brief = %q, version = %d; want nothing changed", got.Brief, got.Version)
	}
	// The rest of the draft stays editable.
	if rec := f.patch(c.ID, map[string]any{"version": cur.Version, "name": "Elle"}); rec.Code != http.StatusOK {
		t.Errorf("an edit without the brief: status %d: %s", rec.Code, rec.Body)
	}
	if n := metric(t, f, "campaign_api_draft_edits_total", map[string]string{"op": "patch", "result": "conflict"}); n != 1 {
		t.Errorf("draft edits conflict = %v, want 1", n)
	}
}

// A run that failed before it said anything left no conversation.
func TestPatch_TheBriefStaysEditableAfterAFailedFirstRun(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, nil)
	f.composeRun(c, func(fin *store.FinishRun) { fin.EndState, fin.Conversation, fin.Draft = "failed", nil, nil })

	rec := f.patch(c.ID, map[string]any{"version": f.campaign(c.ID).Version, "brief": "Yeni brief"})

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200; body: %s", rec.Code, rec.Body)
	}
}

// The dry run answers what the save would, brief included.
func TestCheck_AnswersForTheBriefWhatASaveWould(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, nil)

	invalid := f.do(http.MethodPost, campaignPath(c.ID)+"/check", map[string]any{"brief": "  "})
	if invalid.Code != http.StatusOK || !strings.Contains(invalid.Body.String(), `"ok":false`) || !strings.Contains(invalid.Body.String(), `"field":"brief"`) {
		t.Errorf("a blank brief: status %d, body %s; want ok false with an issue on brief", invalid.Code, invalid.Body)
	}
	if ok := f.do(http.MethodPost, campaignPath(c.ID)+"/check", map[string]any{"brief": "Yeni brief"}); !strings.Contains(ok.Body.String(), `"ok":true`) {
		t.Errorf("a good brief: %s; want ok true", ok.Body)
	}
	f.composeRun(c)
	wantProblem(t, f.do(http.MethodPost, campaignPath(c.ID)+"/check", map[string]any{"brief": "Yeni brief"}), http.StatusConflict, "conflict")
}
