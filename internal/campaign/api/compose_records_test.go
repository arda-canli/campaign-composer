package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

func proposalPath(id uuid.UUID) string { return "/v1/campaigns/" + id.String() + "/proposal" }
func runsPath(id uuid.UUID) string     { return "/v1/campaigns/" + id.String() + "/runs" }

// proposalAnswer is GET /v1/campaigns/{id}/proposal as the UI reads it.
type proposalAnswer struct {
	Proposal *struct {
		Name            string        `json:"name"`
		Rule            *segment.Rule `json:"rule"`
		RuleDescription string        `json:"rule_description"`
		SMSBody         string        `json:"sms_body"`
		EmailSubject    string        `json:"email_subject"`
		EmailBody       string        `json:"email_body"`
		Language        *string       `json:"language"`
		AltLanguage     *string       `json:"alt_language"`
		AltSMSBody      *string       `json:"alt_sms_body"`
		AltEmailSubject *string       `json:"alt_email_subject"`
		AltEmailBody    *string       `json:"alt_email_body"`
	} `json:"proposal"`
}

// composeRun leaves what a finished compose run leaves: the proposal Claude
// made as the draft and as the snapshot it last saw, and the run's record.
func (f *fixture) composeRun(c domain.Campaign, mods ...func(*store.FinishRun)) {
	f.t.Helper()
	run := uuid.New()
	until := f.env.Clock.Now().Add(time.Minute)
	if err := f.env.Store.AcquireComposeLease(f.t.Context(), c.ID, run, until); err != nil {
		f.t.Fatalf("AcquireComposeLease: %v", err)
	}
	rule := istanbul("İstanbul")
	fin := store.FinishRun{
		CampaignID: c.ID, RunID: run, Kind: "brief", EndState: "proposed", Turns: 3, Repairs: 1,
		Usage:     llm.Usage{InputTokens: 1100, OutputTokens: 900, CacheReadTokens: 2900, CacheWriteTokens: 400},
		StartedAt: f.env.Clock.Now(), FinishedAt: f.env.Clock.Now().Add(8 * time.Second), UserName: demoName,
		Conversation: &store.ConversationWrite{
			Fingerprint: "fp", LastDay: f.env.Clock.Now(),
			LastProposal: store.ProposalSnapshot{
				Name: "Sepet %30", SMSBody: goodSMS, EmailSubject: goodSubject, EmailBody: goodBody,
				Rule: &rule, RuleDescription: "city is İstanbul",
			},
			Appended: []llm.Message{{Role: llm.RoleUser, Blocks: []llm.Block{{Type: llm.BlockText, Text: "The marketer's brief:\n" + c.Brief}}}},
		},
		Draft: &domain.Draft{
			Name: "Sepet %30", Rule: &rule, RuleDescription: "city is İstanbul",
			SMSBody: goodSMS, EmailSubject: goodSubject, EmailBody: goodBody,
		},
	}
	for _, m := range mods {
		m(&fin)
	}
	if _, err := f.env.Store.FinishComposeRun(f.t.Context(), fin); err != nil {
		f.t.Fatalf("FinishComposeRun: %v", err)
	}
}

// T15 row 5: nothing before a proposal, then what Claude proposed.
func TestProposal_IsNullBeforeClaudeHasProposedAnything(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, nil)

	rec := f.do(http.MethodGet, proposalPath(c.ID), nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
	}
	if diff := cmp.Diff([]string{"proposal"}, keysOf(t, rec.Body.Bytes())); diff != "" {
		t.Errorf("keys (-want +got):\n%s", diff)
	}
	if !strings.Contains(rec.Body.String(), `"proposal":null`) {
		t.Errorf("body = %s, want an explicit null proposal", rec.Body)
	}
}

func TestProposal_IsWhatClaudeProposedAndStaysSoWhenTheMarketerEditsTheDraft(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, func(c *domain.Campaign) { c.Brief = "brief of the marketer" })
	f.composeRun(c)
	wantRule := istanbul("İstanbul")

	rec := f.do(http.MethodGet, proposalPath(c.ID), nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
	}
	var doc struct {
		Proposal map[string]json.RawMessage `json:"proposal"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(doc.Proposal))
	for k := range doc.Proposal {
		keys = append(keys, k)
	}
	if diff := cmp.Diff(sorted("name", "rule", "rule_description", "sms_body", "email_subject", "email_body",
		"language", "alt_language", "alt_sms_body", "alt_email_subject", "alt_email_body"), sorted(keys...)); diff != "" {
		t.Errorf("keys of a proposal (-want +got):\n%s", diff)
	}
	got := decode[proposalAnswer](t, rec).Proposal
	if got == nil || got.Name != "Sepet %30" || got.SMSBody != goodSMS || got.EmailSubject != goodSubject || got.EmailBody != goodBody ||
		got.RuleDescription != "city is İstanbul" || !cmp.Equal(got.Rule, &wantRule) {
		t.Fatalf("proposal = %+v, want what the run proposed", got)
	}

	// The marketer rewrites the SMS and the rule through the API: the draft
	// moves, the proposal does not.
	version := f.campaign(c.ID).Version
	edit := f.patch(c.ID, map[string]any{"version": version, "name": "Elle", "rule": istanbul("Ankara"), "sms_body": "Merhaba {{first_name}}, elle yazdım."})
	if edit.Code != http.StatusOK {
		t.Fatalf("PATCH = %d: %s", edit.Code, edit.Body)
	}
	if now := f.campaign(c.ID); now.SMSBody == goodSMS || now.Name != "Elle" {
		t.Fatalf("the draft was not edited: %+v", now)
	}

	again := decode[proposalAnswer](t, f.do(http.MethodGet, proposalPath(c.ID), nil)).Proposal
	if diff := cmp.Diff(got, again); diff != "" {
		t.Errorf("the proposal after the marketer's edit (-before +after):\n%s", diff)
	}
}

// A proposal stored before the rule was kept has the copy and no rule. Such a
// row is also from before last_proposed, so the test makes it one.
func TestProposal_ASnapshotWithoutARuleHasANullRule(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, nil)
	f.composeRun(c)
	if _, err := f.env.Pool.Exec(t.Context(), `UPDATE composer_conversations SET last_proposed = NULL, last_proposal = '{"name":"Sepet","sms_body":"Selam","email_subject":"Konu","email_body":"Gövde"}'::jsonb WHERE campaign_id = $1`, c.ID); err != nil {
		t.Fatal(err)
	}

	rec := f.do(http.MethodGet, proposalPath(c.ID), nil)

	got := decode[proposalAnswer](t, rec).Proposal
	if got == nil || got.Name != "Sepet" || got.Rule != nil || got.RuleDescription != "" || !strings.Contains(rec.Body.String(), `"rule":null`) {
		t.Errorf("proposal = %+v (%s), want the copy, a null rule and an empty description", got, rec.Body)
	}
}

// Reset to Claude's draft must give back the alternate copy as well (D-024).
func TestProposal_CarriesTheLanguageAndTheAlternateWhenThereIsOne(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, nil)
	f.composeRun(c, func(fin *store.FinishRun) {
		fin.Conversation.LastProposal.Language = "tr"
		fin.Conversation.LastProposal.AltLanguage = "en"
		fin.Conversation.LastProposal.AltSMSBody = "Hi {{first_name}}, 30% off."
		fin.Conversation.LastProposal.AltEmailSubject = "30% off"
		fin.Conversation.LastProposal.AltEmailBody = "Hello {{first_name}}"
	})

	got := decode[proposalAnswer](t, f.do(http.MethodGet, proposalPath(c.ID), nil)).Proposal

	if got == nil || got.Language == nil || *got.Language != "tr" || got.AltLanguage == nil || *got.AltLanguage != "en" ||
		got.AltSMSBody == nil || *got.AltSMSBody != "Hi {{first_name}}, 30% off." ||
		got.AltEmailSubject == nil || *got.AltEmailSubject != "30% off" || got.AltEmailBody == nil || *got.AltEmailBody != "Hello {{first_name}}" {
		t.Errorf("proposal = %+v, want language tr and the English alternate", got)
	}
}

func TestProposal_WithoutAnAlternateHasNullAlternateFields(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, nil)
	f.composeRun(c)

	rec := f.do(http.MethodGet, proposalPath(c.ID), nil)

	got := decode[proposalAnswer](t, rec).Proposal
	if got == nil || got.AltLanguage != nil || got.AltSMSBody != nil || got.AltEmailSubject != nil || got.AltEmailBody != nil || got.Language != nil {
		t.Errorf("proposal = %+v, want null language and alternate fields", got)
	}
	if !strings.Contains(rec.Body.String(), `"alt_language":null`) {
		t.Errorf("body = %s, want explicit nulls", rec.Body)
	}
}

func TestProposalAndRuns_AnUnknownCampaignIs404(t *testing.T) {
	f := newFixture(t)

	for _, id := range []string{uuid.NewString(), "not-a-uuid"} {
		wantProblem(t, f.do(http.MethodGet, "/v1/campaigns/"+id+"/proposal", nil), http.StatusNotFound, "not_found")
		wantProblem(t, f.do(http.MethodGet, "/v1/campaigns/"+id+"/runs", nil), http.StatusNotFound, "not_found")
	}
}

func TestProposalAndRuns_NeedASessionAreNotCachedAndNeedTheirReader(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, nil)
	for _, path := range []string{proposalPath(c.ID), runsPath(c.ID)} {
		wantProblem(t, f.anonymous(http.MethodGet, path, nil), http.StatusUnauthorized, "unauthenticated")
		if cc := f.do(http.MethodGet, path, nil).Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("%s: Cache-Control = %q, want no-store", path, cc)
		}
	}

	bare := newFixture(t, func(o *fixtureOptions) { o.noComposeRecords = true })
	d := bare.seed(1, nil)
	for _, path := range []string{proposalPath(d.ID), runsPath(d.ID)} {
		if rec := bare.do(http.MethodGet, path, nil); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s without a reader = %d, want 503", path, rec.Code)
		}
	}
}

// runsAnswer is GET /v1/campaigns/{id}/runs as the UI reads it.
type runsAnswer struct {
	Runs []struct {
		Kind        string  `json:"kind"`
		End         string  `json:"end"`
		FailureCode *string `json:"failure_code"`
		Turns       int     `json:"turns"`
		Repairs     int     `json:"repairs"`
		Tokens      struct {
			Input      int `json:"input"`
			Output     int `json:"output"`
			CacheRead  int `json:"cache_read"`
			CacheWrite int `json:"cache_write"`
		} `json:"tokens"`
		StartedAt  string `json:"started_at"`
		FinishedAt string `json:"finished_at"`
		User       string `json:"user"`
	} `json:"runs"`
}

var runKeys = sorted("kind", "end", "failure_code", "turns", "repairs", "tokens", "started_at", "finished_at", "user")

// T15 row 6: the runs, newest first, with every field.
func TestRuns_AreTheRecordsNewestFirstWithEveryField(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, nil)
	first := f.env.Clock.Now()
	f.composeRun(c)
	f.env.Clock.Advance(time.Minute)
	second := f.env.Clock.Now()
	f.composeRun(c, func(fin *store.FinishRun) {
		fin.Kind, fin.EndState, fin.FailureCode, fin.Conversation, fin.Draft = "message", "failed", "llm_unavailable", nil, nil
		fin.Turns, fin.Repairs, fin.Usage = 1, 0, llm.Usage{InputTokens: 50, CacheReadTokens: 1400}
		fin.UserName = "Mert D."
	})

	rec := f.do(http.MethodGet, runsPath(c.ID), nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
	}
	if diff := cmp.Diff([]string{"runs"}, keysOf(t, rec.Body.Bytes())); diff != "" {
		t.Errorf("keys (-want +got):\n%s", diff)
	}
	got := decode[runsAnswer](t, rec).Runs
	if len(got) != 2 {
		t.Fatalf("%d runs, want 2: %s", len(got), rec.Body)
	}
	failed, proposed := got[0], got[1]
	if failed.Kind != "message" || failed.End != "failed" || failed.FailureCode == nil || *failed.FailureCode != "llm_unavailable" ||
		failed.Turns != 1 || failed.Repairs != 0 || failed.User != "Mert D." ||
		failed.Tokens.Input != 50 || failed.Tokens.Output != 0 || failed.Tokens.CacheRead != 1400 || failed.Tokens.CacheWrite != 0 ||
		failed.StartedAt != rfc3339(second) || failed.FinishedAt != rfc3339(second.Add(8*time.Second)) {
		t.Errorf("the newest run (failed) = %+v", failed)
	}
	if proposed.Kind != "brief" || proposed.End != "proposed" || proposed.FailureCode != nil || proposed.Turns != 3 || proposed.Repairs != 1 ||
		proposed.User != demoName || proposed.Tokens.Input != 1100 || proposed.Tokens.Output != 900 || proposed.Tokens.CacheRead != 2900 || proposed.Tokens.CacheWrite != 400 ||
		proposed.StartedAt != rfc3339(first) || proposed.FinishedAt != rfc3339(first.Add(8*time.Second)) {
		t.Errorf("the older run (proposed) = %+v", proposed)
	}

	// The shape is the UI's contract: every run has exactly these keys, and
	// the failure code is an explicit null for a run that did not fail.
	var raw struct {
		Runs []map[string]json.RawMessage `json:"runs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for i, r := range raw.Runs {
		keys := make([]string, 0, len(r))
		for k := range r {
			keys = append(keys, k)
		}
		if diff := cmp.Diff(runKeys, sorted(keys...)); diff != "" {
			t.Errorf("run %d keys (-want +got):\n%s", i, diff)
		}
		var tokens map[string]json.RawMessage
		if err := json.Unmarshal(r["tokens"], &tokens); err != nil {
			t.Fatal(err)
		}
		tk := make([]string, 0, len(tokens))
		for k := range tokens {
			tk = append(tk, k)
		}
		if diff := cmp.Diff(sorted("input", "output", "cache_read", "cache_write"), sorted(tk...)); diff != "" {
			t.Errorf("run %d token keys (-want +got):\n%s", i, diff)
		}
	}
	if string(raw.Runs[1]["failure_code"]) != "null" {
		t.Errorf("failure_code of a run that did not fail = %s, want null", raw.Runs[1]["failure_code"])
	}
}

func TestRuns_ACampaignThatNeverComposedHasAnEmptyList(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, nil)

	rec := f.do(http.MethodGet, runsPath(c.ID), nil)

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"runs":[]`) {
		t.Errorf("status = %d, body = %s; want 200 and an empty array, never null", rec.Code, rec.Body)
	}
}

// What was said never leaves through the runs: not the brief, not Claude's
// copy, not the rule. The key set above proves there is no field for it; this
// proves nothing smuggles it through the ones that exist.
func TestRuns_NeverCarryTheBriefOrWhatClaudeWrote(t *testing.T) {
	f := newFixture(t)
	c := f.seed(1, func(c *domain.Campaign) { c.Brief = "CANARY-BRIEF-Istanbul" })
	f.composeRun(c)

	rec := f.do(http.MethodGet, runsPath(c.ID), nil)

	for _, private := range []string{"CANARY-BRIEF", "Istanbul", "İstanbul", goodSMS, goodSubject, goodBody, "Sepet %30", "marketer's brief"} {
		if strings.Contains(rec.Body.String(), private) {
			t.Errorf("the runs carry %q: %s", private, rec.Body)
		}
	}
	for _, private := range []string{"CANARY-BRIEF", goodSMS} {
		if strings.Contains(f.logs.String(), private) {
			t.Errorf("the logs carry %q:\n%s", private, f.logs)
		}
	}
}
