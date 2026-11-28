package runner

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/auth"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/composer"
)

// job is a run ready to start: the lease is held and the engine's input is
// built.
type job struct {
	campaignID, runID uuid.UUID
	kind              string // what the request was: brief, message or answer
	user              string
	in                composer.RunInput
	// replace says the stored conversation is to be replaced by the fresh one
	// this run starts, because its fingerprint changed.
	replace bool
	// baseline is the draft as Claude saw it at the start of the run, to tell
	// the marketer's later edits from it when the run only asks a question.
	baseline store.ProposalSnapshot
	started  time.Time
}

// prepare takes the campaign's lease and builds the run's input from the
// stored conversation. It acquires the lease first, so that what it reads
// cannot change under it. Whatever it refuses after taking the lease it gives
// back, and the refused request does not count as a run.
func (r *Runner) prepare(ctx context.Context, id uuid.UUID, user auth.User, kind composer.InputKind, kindName, text string) (*job, *refusal) {
	started := r.o.Clock.Now()
	runID := r.o.NewID()
	if err := r.o.Store.AcquireComposeLease(ctx, id, runID, started.Add(r.o.Lease)); err != nil {
		switch ref := leaseRefusal(err); {
		case ref != nil:
			return nil, ref
		case errors.Is(err, store.ErrNotFound):
			return nil, notFound()
		}
		r.logFailure(ctx, "compose: taking the lease failed", id, runID, err)
		return nil, internalError()
	}

	j, ref := r.build(ctx, id, runID, user, kind, kindName, text, started)
	if ref != nil {
		r.giveBack(ctx, id, runID)
		return nil, ref
	}
	return j, nil
}

// giveBack releases a lease for a run that never began. It does not use the
// request's context: a client that has already left must not strand the lease.
func (r *Runner) giveBack(ctx context.Context, id, runID uuid.UUID) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
	defer cancel()
	if err := r.o.Store.ReleaseComposeLease(ctx, id, runID); err != nil {
		r.logFailure(ctx, "compose: giving the lease back failed", id, runID, err)
	}
}

func (r *Runner) build(ctx context.Context, id, runID uuid.UUID, user auth.User, kind composer.InputKind, kindName, text string, started time.Time) (*job, *refusal) {
	camp, err := r.o.Store.GetCampaign(ctx, id)
	if err != nil {
		r.logFailure(ctx, "compose: reading the campaign failed", id, runID, err)
		return nil, internalError()
	}
	conv, has, err := r.o.Store.LoadConversation(ctx, id)
	if err != nil {
		r.logFailure(ctx, "compose: loading the conversation failed", id, runID, err)
		return nil, internalError()
	}
	owed, err := decodeOwed(conv.Owed)
	if err != nil {
		r.logFailure(ctx, "compose: the stored owed results are unreadable", id, runID, err)
		return nil, internalError()
	}
	if ref := mismatch(kind, has, owed); ref != nil {
		return nil, ref
	}

	now := r.o.Clock.Now().In(r.o.Location)
	name := user.DisplayName
	if name == "" {
		name = user.Username
	}
	j := &job{campaignID: id, runID: runID, kind: kindName, user: name, started: started, baseline: snapshotOf(camp)}

	switch {
	case !has:
		j.in = composer.RunInput{Kind: composer.KindBrief, Text: text, Brief: text, Today: now, CustomerCount: r.customerCount(ctx)}
	case conv.Fingerprint != r.o.Engine.Fingerprint():
		// What the conversation was built with has changed (the model, the
		// prompt, the effort or the tools), so its turns cannot be replayed:
		// the provider would refuse them or drop the thinking. A fresh
		// conversation starts, seeded with the draft as text, and replaces
		// the old one when it succeeds.
		d := seedDraft{Name: camp.Name, Description: camp.RuleDescription, SMS: camp.SMSBody, Subject: camp.EmailSubject, Body: camp.EmailBody}
		if a := camp.AltCopy; a != nil {
			d.AltLanguage, d.AltSMS, d.AltSubject, d.AltBody = a.Language, a.SMSBody, a.EmailSubject, a.EmailBody
		}
		j.in = composer.RunInput{
			Kind: composer.KindBrief, Text: buildSeed(camp.Brief, d, text), Brief: camp.Brief, Today: now, CustomerCount: r.customerCount(ctx),
		}
		j.replace = true
	default:
		j.in = composer.RunInput{
			History: conv.Messages, Owed: fillOwed(owed, camp), Kind: kind, Text: text, Edits: editsOf(conv.LastProposal, camp),
			Brief: camp.Brief, Today: now, LastToday: conv.LastDay,
		}
	}
	return j, nil
}

// mismatch refuses a request the conversation cannot take: a brief where one
// already exists, a message or an answer where none does, an answer when no
// question is pending, a message while one is.
func mismatch(kind composer.InputKind, has bool, owed []composer.Owed) *refusal {
	unprocessable := func(code, detail string) *refusal {
		return &refusal{status: http.StatusUnprocessableEntity, code: code, detail: detail, reason: reasonState}
	}
	asking := slices.ContainsFunc(owed, func(o composer.Owed) bool { return o.ToolName == toolAsk })
	switch {
	case kind == composer.KindBrief && has:
		return unprocessable("conversation_exists", "this campaign already has a conversation; send a message to refine it")
	case kind != composer.KindBrief && !has:
		return unprocessable("no_conversation", "this campaign has no conversation yet; send a brief first")
	case kind == composer.KindAnswer && !asking:
		return unprocessable("no_question", "Claude has not asked anything; send a message instead")
	case kind == composer.KindMessage && asking:
		return unprocessable("question_pending", "Claude is waiting for the answer to its question; send an answer")
	}
	return nil
}

// owedJSON is how an owed result is stored.
type owedJSON struct {
	ToolUseID string `json:"tool_use_id"`
	ToolName  string `json:"tool_name"`
	Content   string `json:"content,omitempty"`
	IsError   bool   `json:"is_error,omitempty"`
	Fill      bool   `json:"fill,omitempty"`
}

func decodeOwed(raw json.RawMessage) ([]composer.Owed, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var stored []owedJSON
	if err := json.Unmarshal(raw, &stored); err != nil {
		return nil, err
	}
	out := make([]composer.Owed, len(stored))
	for i, o := range stored {
		out[i] = composer.Owed{ToolUseID: o.ToolUseID, ToolName: o.ToolName, Content: o.Content, IsError: o.IsError, Fill: o.Fill}
	}
	return out, nil
}

func encodeOwed(owed []composer.Owed) (json.RawMessage, error) {
	stored := make([]owedJSON, len(owed))
	for i, o := range owed {
		stored[i] = owedJSON{ToolUseID: o.ToolUseID, ToolName: o.ToolName, Content: o.Content, IsError: o.IsError, Fill: o.Fill}
	}
	return json.Marshal(stored)
}

// fillOwed fills the result owed to the proposal: what was saved, as the
// draft stands now. Only the runner knows it, and it is the draft after the
// marketer's own edits, so Claude is told the version that is on screen.
func fillOwed(owed []composer.Owed, c domain.Campaign) []composer.Owed {
	out := slices.Clone(owed)
	for i, o := range out {
		if o.Fill && o.Content == "" && o.ToolName == toolPropose {
			out[i].Content = savedResult(c)
		}
	}
	return out
}

// saved is the result Claude reads for a proposal that became the draft.
type saved struct {
	Status       string        `json:"status"`
	DraftVersion int           `json:"draft_version"`
	Audience     savedAudience `json:"audience"`
}

type savedAudience struct {
	SMS   int `json:"sms"`
	Email int `json:"email"`
}

func savedResult(c domain.Campaign) string {
	res := saved{Status: "saved", DraftVersion: c.Version}
	if c.Audience != nil {
		res.Audience = savedAudience{SMS: c.Audience.SMS, Email: c.Audience.Email}
	}
	// A struct of strings and integers cannot fail to encode.
	b, _ := json.Marshal(res)
	return string(b)
}

func snapshotOf(c domain.Campaign) store.ProposalSnapshot {
	snap := store.ProposalSnapshot{
		Name: c.Name, SMSBody: c.SMSBody, EmailSubject: c.EmailSubject, EmailBody: c.EmailBody,
		Rule: c.Rule, RuleDescription: c.RuleDescription, Language: c.Language,
	}
	if a := c.AltCopy; a != nil {
		snap.AltLanguage, snap.AltSMSBody, snap.AltEmailSubject, snap.AltEmailBody = a.Language, a.SMSBody, a.EmailSubject, a.EmailBody
	}
	return snap
}

// editsOf lists what the marketer changed by hand since Claude last saw the
// draft.
func editsOf(seen *store.ProposalSnapshot, c domain.Campaign) []composer.Edit {
	if seen == nil {
		return nil
	}
	now := snapshotOf(c)
	var out []composer.Edit
	for _, f := range []struct{ field, before, after string }{
		{"name", seen.Name, now.Name},
		{"sms_body", seen.SMSBody, now.SMSBody},
		{"email_subject", seen.EmailSubject, now.EmailSubject},
		{"email_body", seen.EmailBody, now.EmailBody},
		{"alt_language", seen.AltLanguage, now.AltLanguage},
		{"alt_sms_body", seen.AltSMSBody, now.AltSMSBody},
		{"alt_email_subject", seen.AltEmailSubject, now.AltEmailSubject},
		{"alt_email_body", seen.AltEmailBody, now.AltEmailBody},
	} {
		if f.before != f.after {
			out = append(out, composer.Edit{Field: f.field, Before: f.before, After: f.after})
		}
	}
	return out
}

// countCache remembers the CRM's size.
type countCache struct {
	mu   sync.Mutex
	n    int
	at   time.Time
	have bool
}

// customerCount is the CRM's size for the context of a brief, 0 when it is
// not known. A failure is not an error of the run: the context just leaves the
// figure out, and the tools meet the same CRM and fail the run properly if it
// is down.
func (r *Runner) customerCount(ctx context.Context) int {
	if r.o.CustomerCount == nil {
		return 0
	}
	now := r.o.Clock.Now()
	r.count.mu.Lock()
	if r.count.have && now.Sub(r.count.at) < countTTL {
		n := r.count.n
		r.count.mu.Unlock()
		return n
	}
	r.count.mu.Unlock()

	n, err := r.o.CustomerCount(ctx)
	if err != nil || n < 0 {
		r.o.Log.WarnContext(ctx, "compose: the customer count is unavailable", "error_kind", errKind(err))
		return 0
	}
	r.count.mu.Lock()
	r.count.n, r.count.at, r.count.have = n, now, true
	r.count.mu.Unlock()
	return n
}
