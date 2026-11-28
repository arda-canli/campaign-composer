package runner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/composer"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
)

// The messages are for the marketer: short, in plain words, and without
// internals.
const (
	msgInternal      = "Something went wrong on our side. Try again."
	msgPersistFailed = "Claude finished, but the result could not be saved. Try again."
	msgLeaseLost     = "This run was replaced by a newer one, so its result was discarded."
	msgNotDraft      = "The campaign was changed while Claude was working, so its proposal was not saved."
)

// Codes of the error events the runner adds to the engine's own.
const (
	codePersistFailed = "persist_failed"
	codeLeaseLost     = "lease_lost"
	codeNotDraft      = "not_draft"
)

// proposalFrame is the engine's proposal event with what only the runner
// knows: the version the draft was saved as, so that the UI can edit and
// approve it without reading the campaign again.
type proposalFrame struct {
	composer.ProposalEvent
	Version int `json:"version"`
}

// heldBack says whether an event waits until the run's outcome is persisted.
// The proposal must carry the saved version, and no event that says how the
// run ended may be shown before the database agrees: a proposal that was not
// saved is not one the marketer should see.
func heldBack(ev composer.Event) bool {
	switch ev.Type {
	case composer.EventProposal, composer.EventQuestion, composer.EventError, composer.EventDone:
		return true
	case composer.EventValidation:
		v, ok := ev.Data.(composer.ValidationEvent)
		return ok && v.OK
	}
	return false
}

// execute is the run itself, on its own goroutine: it renews the lease while
// the engine works, persists the outcome in one transaction, and then sends
// the events that wait for it. It owns the run slot and closes out when it is
// done. gone closes when the client stopped listening: from then on the
// events are dropped, and the run carries on.
//
// runCtx and cancel are the run's context and its cancel function. serve makes
// them, so that the run can be cancelled from the moment the client is told its
// id, before this goroutine has been scheduled.
func (r *Runner) execute(runCtx context.Context, cancel context.CancelFunc, j *job, out chan<- composer.Event, gone <-chan struct{}) {
	defer r.release()
	defer close(out)

	defer cancel()
	// Shutdown cancels every run after the grace period.
	defer context.AfterFunc(r.base, cancel)()

	send := func(ev composer.Event) {
		select {
		case out <- ev:
		case <-gone:
		}
	}

	// The lease is renewed until the outcome is persisted, which takes a
	// moment too.
	defer r.keepLease(runCtx, cancel, j)()
	var held []composer.Event
	emit := func(ev composer.Event) {
		if heldBack(ev) {
			held = append(held, ev)
			return
		}
		send(ev)
	}
	res := r.runEngine(runCtx, j, emit)
	// From here a cancel could change nothing: persisting the outcome does not
	// look at the run's context. The run is forgotten before its lease is
	// released below, so the campaign's next run is tracked after it and not
	// alongside it.
	r.untrack(j.campaignID, j.runID)

	fin, err := r.finishRecord(j, res)
	version := 0
	if err == nil {
		persistCtx, stop := context.WithTimeout(context.WithoutCancel(runCtx), persistTimeout)
		version, err = r.o.Store.FinishComposeRun(persistCtx, fin)
		stop()
	}
	if err != nil {
		held = r.persistFailed(err)
	} else {
		held = withVersion(held, version)
	}
	for _, ev := range held {
		send(ev)
	}
	r.logEnd(context.WithoutCancel(runCtx), j, res, err)
}

// runEngine runs the engine, and turns a panic in it into a failed run: a run
// is a goroutine of its own, outside the handler's recovery, and one run's bug
// must not end the process and every other run with it.
func (r *Runner) runEngine(ctx context.Context, j *job, emit func(composer.Event)) (res composer.Result) {
	defer func() {
		if p := recover(); p != nil {
			// The type only: the value can quote whatever the engine held.
			r.o.Log.ErrorContext(ctx, "compose: the run panicked",
				slog.String("campaign_id", j.campaignID.String()), slog.String("run_id", j.runID.String()),
				slog.String("panic_type", fmt.Sprintf("%T", p)))
			emit(composer.Event{Type: composer.EventError, Data: composer.ErrorEvent{Code: composer.CodeInternal, Message: msgInternal}})
			emit(composer.Event{Type: composer.EventDone, Data: composer.DoneEvent{End: composer.EndFailed}})
			res = composer.Result{
				End: composer.EndFailed, Owed: slices.Clone(j.in.Owed),
				Failure: &composer.Failure{Code: composer.CodeInternal, Message: msgInternal},
			}
		}
	}()
	return r.o.Engine.Run(ctx, j.in, emit)
}

// keepLease renews the run's lease every RenewEvery while it works, and
// cancels the run when the renewal shows the lease is gone: another run has
// the campaign, so this one's result would be discarded anyway. The returned
// function stops the renewal and waits for it.
func (r *Runner) keepLease(ctx context.Context, cancel context.CancelFunc, j *job) (stop func()) {
	tick, stopTicker := r.o.Ticker(r.o.RenewEvery)
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		defer stopTicker()
		for {
			select {
			case <-quit:
				return
			case <-ctx.Done():
				return
			case <-tick:
			}
			ok, err := r.o.Store.RenewComposeLease(ctx, j.campaignID, j.runID, r.o.Clock.Now().Add(r.o.Lease))
			switch {
			case err != nil:
				// A blip: the next tick tries again, and the lease has slack
				// for two missed renewals.
				r.o.Log.WarnContext(ctx, "compose: renewing the lease failed",
					slog.String("campaign_id", j.campaignID.String()), slog.String("run_id", j.runID.String()), slog.String("error_kind", errKind(err)))
			case !ok:
				r.o.Log.WarnContext(ctx, "compose: the lease was taken over, stopping the run",
					slog.String("campaign_id", j.campaignID.String()), slog.String("run_id", j.runID.String()))
				cancel()
				return
			}
		}
	}()
	return func() {
		close(quit)
		<-done
	}
}

// finishRecord is what the run persists. A run that proposed saves the
// draft; one that proposed or asked appends to the conversation, and the store
// keeps a proposal as Claude's own and a question as the one still pending. A
// failed or canceled run appends nothing (the engine guarantees it), so it only
// records itself and frees the lease.
func (r *Runner) finishRecord(j *job, res composer.Result) (store.FinishRun, error) {
	f := store.FinishRun{
		CampaignID: j.campaignID, RunID: j.runID, Kind: j.kind, EndState: string(res.End),
		Turns: res.Turns, Repairs: res.Repairs, Usage: res.Usage,
		StartedAt: j.started, FinishedAt: r.o.Clock.Now(), UserName: j.user,
	}
	if res.Failure != nil {
		f.FailureCode = res.Failure.Code
	}
	if res.End != composer.EndProposed && res.End != composer.EndQuestion {
		return f, nil
	}

	owed, err := encodeOwed(res.Owed)
	if err != nil {
		return f, fmt.Errorf("encode the owed results: %w", err)
	}
	seen := j.baseline
	if p := res.Proposal; p != nil {
		seen = store.ProposalSnapshot{
			Name: p.Name, SMSBody: p.SMSBody, EmailSubject: p.EmailSubject, EmailBody: p.EmailBody,
			Rule: &p.Rule, RuleDescription: p.Description, Language: p.Language,
		}
		if a := p.AltCopy; a != nil {
			seen.AltLanguage, seen.AltSMSBody, seen.AltEmailSubject, seen.AltEmailBody = a.Language, a.SMSBody, a.EmailSubject, a.EmailBody
		}
		f.Draft = &domain.Draft{
			Name: p.Name, Rule: &p.Rule, RuleDescription: p.Description,
			SMSBody: p.SMSBody, EmailSubject: p.EmailSubject, EmailBody: p.EmailBody,
			// Without these a compose run would wipe the language and the
			// alternate copy the approval and the sender read (D-024).
			Language: p.Language, AltCopy: p.AltCopy,
			Audience: &domain.Audience{
				Total: p.Count.Total, SMS: p.Count.SMS, Email: p.Count.Email, Both: &p.Count.Both,
				MaxFirstNameLen: domain.ChannelInts{SMS: p.Count.MaxFirstNameLen.SMS, Email: p.Count.MaxFirstNameLen.Email},
				NonGSMNames:     nonGSMNames(p.Count.NonGSMNames),
				Languages:       languages(p.Count.Languages),
			},
		}
	}
	f.Conversation = &store.ConversationWrite{
		Fingerprint: r.o.Engine.Fingerprint(), LastDay: j.in.Today, Owed: owed, LastProposal: seen,
		Appended: res.Appended, Replace: j.replace,
	}
	if res.End == composer.EndQuestion {
		// Kept so that a reload still shows what Claude is waiting on. It is
		// model text for the signed-in marketer, as the stream already is, and
		// stays out of the run record.
		f.Conversation.PendingQuestion = res.Question
	}
	return f, nil
}

// withVersion adds the saved version to the proposal event.
func withVersion(events []composer.Event, version int) []composer.Event {
	out := slices.Clone(events)
	for i, ev := range out {
		if p, ok := ev.Data.(composer.ProposalEvent); ok && ev.Type == composer.EventProposal {
			out[i].Data = proposalFrame{ProposalEvent: p, Version: version}
		}
	}
	return out
}

// persistFailed is the stream's ending when the outcome could not be saved:
// an error and done in place of everything held back.
func (r *Runner) persistFailed(err error) []composer.Event {
	code, msg := codePersistFailed, msgPersistFailed
	var le *store.LeaseError
	if errors.As(err, &le) {
		switch le.Reason {
		case store.LeaseLost:
			code, msg = codeLeaseLost, msgLeaseLost
			r.metrics.leaseLost.Inc()
		case store.LeaseNotDraft:
			code, msg = codeNotDraft, msgNotDraft
		}
	}
	return []composer.Event{
		{Type: composer.EventError, Data: composer.ErrorEvent{Code: code, Message: msg}},
		{Type: composer.EventDone, Data: composer.DoneEvent{End: composer.EndFailed}},
	}
}

// logEnd writes the one line of a run: the campaign, the run, how it ended
// and whether that was saved. Never the brief, the copy or customer data.
func (r *Runner) logEnd(ctx context.Context, j *job, res composer.Result, persistErr error) {
	attrs := []any{
		slog.String("campaign_id", j.campaignID.String()), slog.String("run_id", j.runID.String()),
		slog.String("end", string(res.End)), slog.Bool("persisted", persistErr == nil), slog.String("model", r.o.Model),
	}
	level := slog.LevelInfo
	if res.Failure != nil {
		attrs = append(attrs, slog.String("code", res.Failure.Code))
	}
	if persistErr != nil {
		attrs = append(attrs, slog.String("error_kind", errKind(persistErr)))
		level = slog.LevelError
	}
	r.o.Log.Log(ctx, level, "compose: run finished", attrs...)
}

// errKind names the kind of an error without quoting it: a database error can
// carry the row it refused, which holds the copy. A lease refusal is its
// reason, a Postgres error its SQLSTATE, anything else the type at the bottom
// of the chain.
func errKind(err error) string {
	if err == nil {
		return ""
	}
	var le *store.LeaseError
	if errors.As(err, &le) {
		return "lease_" + le.Reason
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return "pg_" + pg.Code
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	case errors.Is(err, context.Canceled):
		return "canceled"
	}
	for {
		next := errors.Unwrap(err)
		if next == nil {
			return fmt.Sprintf("%T", err)
		}
		err = next
	}
}

// nonGSMNames is the count's non_gsm_names as the audience stores it: a copy,
// and nil where the CRM did not report it, because unknown is not zero.
func nonGSMNames(c *crmclient.ChannelInts) *domain.ChannelInts {
	if c == nil {
		return nil
	}
	return &domain.ChannelInts{SMS: c.SMS, Email: c.Email}
}

// languages is the count's language split as the audience stores it: a copy,
// and nil where the CRM did not report it, because unknown is not "nobody".
func languages(in []crmclient.LanguageCount) []domain.LanguageCount {
	if in == nil {
		return nil
	}
	out := make([]domain.LanguageCount, len(in))
	for i, l := range in {
		out[i] = domain.LanguageCount{Language: l.Language, Total: l.Total, SMS: l.SMS, Email: l.Email}
	}
	return out
}
