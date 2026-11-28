package api

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// ComposeRecords reads what Claude's runs left on a campaign: the draft it last
// proposed, the question it is waiting on, whether it has drafted from the brief
// and the record of each run. *store.Store implements it.
type ComposeRecords interface {
	LastProposal(ctx context.Context, id uuid.UUID) (*store.ProposalSnapshot, error)
	PendingQuestion(ctx context.Context, id uuid.UUID) (string, error)
	HasConversation(ctx context.Context, id uuid.UUID) (bool, error)
	ComposeRuns(ctx context.Context, id uuid.UUID, limit int) ([]store.ComposeRun, error)
}

// proposalView is a proposal as the review screen reads it: the draft Claude
// last saw, for "Reset to Claude's draft" and for what the marketer changed.
// Rule is null for a proposal stored before the rule was kept with it.
type proposalView struct {
	Name            string        `json:"name"`
	Rule            *segment.Rule `json:"rule"`
	RuleDescription string        `json:"rule_description"`
	SMSBody         string        `json:"sms_body"`
	EmailSubject    string        `json:"email_subject"`
	EmailBody       string        `json:"email_body"`
	// Language and the alternate (D-024) are null where the proposal has none,
	// and for a proposal stored before they were kept.
	Language        *string `json:"language"`
	AltLanguage     *string `json:"alt_language"`
	AltSMSBody      *string `json:"alt_sms_body"`
	AltEmailSubject *string `json:"alt_email_subject"`
	AltEmailBody    *string `json:"alt_email_body"`
}

type proposalAnswer struct {
	// Proposal is null until Claude has proposed something.
	Proposal *proposalView `json:"proposal"`
}

// proposal answers with the draft Claude last proposed, which the marketer's
// own edits do not change.
func (a *API) proposal(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		notFound(w, r, "campaign")
		return
	}
	if a.records == nil {
		problem(w, r, http.StatusServiceUnavailable, CodeUnavailable, "Claude's draft could not be read; try again in a moment")
		return
	}
	snap, err := a.records.LastProposal(r.Context(), id)
	if err != nil {
		a.storeFailure(w, r, "proposal", "campaign", err)
		return
	}
	var out proposalAnswer
	if snap != nil {
		out.Proposal = &proposalView{
			Name: snap.Name, Rule: snap.Rule, RuleDescription: snap.RuleDescription,
			SMSBody: snap.SMSBody, EmailSubject: snap.EmailSubject, EmailBody: snap.EmailBody,
			Language: textPtr(snap.Language), AltLanguage: textPtr(snap.AltLanguage), AltSMSBody: textPtr(snap.AltSMSBody),
			AltEmailSubject: textPtr(snap.AltEmailSubject), AltEmailBody: textPtr(snap.AltEmailBody),
		}
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

type tokensView struct {
	Input      int `json:"input"`
	Output     int `json:"output"`
	CacheRead  int `json:"cache_read"`
	CacheWrite int `json:"cache_write"`
}

// runView is how one compose run went and what it cost. It has no field for
// anything that was said: not the brief, not Claude's text, not the copy.
type runView struct {
	Kind        string     `json:"kind"`
	End         string     `json:"end"`
	FailureCode *string    `json:"failure_code"`
	Turns       int        `json:"turns"`
	Repairs     int        `json:"repairs"`
	Tokens      tokensView `json:"tokens"`
	StartedAt   time.Time  `json:"started_at"`
	FinishedAt  time.Time  `json:"finished_at"`
	User        string     `json:"user"`
}

type runsAnswer struct {
	Runs []runView `json:"runs"`
}

// composeRuns lists the campaign's compose runs, newest first: how often Claude
// had to repair its answer, how it ended, what the cache saved. A campaign
// takes at most store.MaxComposeRuns runs, so one page is all of them.
func (a *API) composeRuns(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		notFound(w, r, "campaign")
		return
	}
	if a.records == nil {
		problem(w, r, http.StatusServiceUnavailable, CodeUnavailable, "the runs of this campaign could not be read; try again in a moment")
		return
	}
	runs, err := a.records.ComposeRuns(r.Context(), id, store.MaxComposeRuns)
	if err != nil {
		a.storeFailure(w, r, "runs", "campaign", err)
		return
	}
	out := runsAnswer{Runs: make([]runView, len(runs))}
	for i, run := range runs {
		out.Runs[i] = runView{
			Kind: run.Kind, End: run.EndState, FailureCode: textPtr(run.FailureCode), Turns: run.Turns, Repairs: run.Repairs,
			Tokens: tokensView{
				Input: run.Usage.InputTokens, Output: run.Usage.OutputTokens,
				CacheRead: run.Usage.CacheReadTokens, CacheWrite: run.Usage.CacheWriteTokens,
			},
			StartedAt: run.StartedAt, FinishedAt: run.FinishedAt, User: run.UserName,
		}
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
