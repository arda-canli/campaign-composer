package composer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/arda-canli/campaign-composer/internal/composer/jsonscan"
	"github.com/arda-canli/campaign-composer/internal/composer/llm"
	"github.com/arda-canli/campaign-composer/internal/composer/proposal"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// CRM is what the composer needs from the CRM service. *crmclient.Client
// satisfies it.
type CRM interface {
	Count(ctx context.Context, r segment.Rule) (crmclient.Count, error)
	Sample(ctx context.Context, r segment.Rule, limit int, seed string) ([]crmclient.Customer, error)
	FindCustomers(ctx context.Context, query string, limit int) ([]crmclient.Customer, error)
}

// draftFields are the string fields of propose_campaign that stream to the UI.
var draftFields = []string{"name", "audience_summary", "sms_body", "email_subject", "email_body",
	"alt_sms_body", "alt_email_subject", "alt_email_body"}

// run is the state of one Run call. It is never shared, so nothing in it
// needs a lock.
type run struct {
	e      *Engine
	in     RunInput
	emitFn func(Event)
	parent context.Context
	ctx    context.Context // parent plus the wall clock
	began  time.Time
	brief  string // the original brief, for the proposal's warnings

	// msgs is the conversation as the model sees it; appended is what this
	// run added to it.
	msgs, appended []llm.Message

	maxTokens       int
	maxTokensRaised bool
	seed            string // the run's first tool_use ID

	usage               llm.Usage
	inTokens, outTokens int
	turns               int
	seq                 int // the last step number handed out, see StepEvent.Seq
	repairs, nudges     int
	invalidJSON         int
	dropped             []llm.Transformation
}

// Run runs one compose run: the loop of design §5. It never returns an
// error: every way a run can end is a Result, and the UI has been told by
// events. A failed or canceled run changes nothing, so the caller can retry
// from the conversation as it was.
//
// The model's call is made on the goroutine of Run and emit is called from
// it, synchronously and never concurrently, provided the LLM calls its
// delta callback from the goroutine of Turn.
func (e *Engine) Run(ctx context.Context, in RunInput, emit func(Event)) Result {
	if emit == nil {
		emit = func(Event) {}
	}
	runCtx, cancel := context.WithTimeout(ctx, e.budgets.WallClock)
	defer cancel()
	r := &run{
		e: e, in: in, emitFn: emit, parent: ctx, ctx: runCtx, began: e.opts.Clock.Now(),
		brief: in.Brief, maxTokens: e.budgets.MaxTokens, msgs: slices.Clone(in.History),
	}
	if r.brief == "" && in.Kind == KindBrief {
		r.brief = in.Text
	}

	res := r.loop()
	e.metrics.runEnded(res)
	r.logEnd(ctx, res)
	return res
}

func (r *run) emit(typ string, data any) { r.emitFn(Event{Type: typ, Data: data}) }

func (r *run) add(m ...llm.Message) {
	r.msgs = append(r.msgs, m...)
	r.appended = append(r.appended, m...)
}

func assistant(raw []byte) llm.Message {
	return llm.Message{Role: llm.RoleAssistant, Raw: slices.Clone(raw)}
}

func (r *run) loop() Result {
	added, f := r.start()
	if f != nil {
		return r.failWith(f)
	}
	r.add(added...)

	b := r.e.budgets
	for r.turns < b.MaxTurns {
		if res, stop := r.interrupted(); stop {
			return res
		}
		r.turns++
		turn, took, err := r.callModel()
		if err != nil {
			if res, stop := r.interrupted(); stop {
				return res
			}
			r.e.metrics.llmRequest("error")
			return r.failWith(r.modelFailure(err))
		}
		calls := toolUses(turn.Blocks)
		r.account(turn, calls, took)
		if r.inTokens > b.InputTokens || r.outTokens > b.OutputTokens {
			return r.failWith(&Failure{Code: CodeTokenBudget, Message: msgTokenBudget})
		}

		switch turn.StopReason {
		case llm.StopToolUse:
			if len(calls) == 0 {
				return r.failWith(&Failure{Code: CodeUnexpectedStop, Message: msgUnexpected})
			}
			if res, finished := r.toolUse(turn, calls); finished {
				return res
			}
		case llm.StopEndTurn:
			// Opus returns its between-tool text inside thinking, so text
			// here is a turn with nothing for the marketer. One nudge, then
			// give up.
			if len(calls) > 0 {
				return r.failWith(&Failure{Code: CodeUnexpectedStop, Message: msgUnexpected})
			}
			if r.nudges++; r.nudges > b.MaxNudges {
				return r.failWith(&Failure{Code: CodeNoProposal, Message: msgNoProposal})
			}
			r.add(assistant(turn.Raw), userText(nudge))
		case llm.StopMaxTokens:
			// The turn is not appended, whatever it holds: it may end in
			// half a tool input, which can be neither stored nor replayed.
			// The same request goes again with more room, once.
			if r.maxTokensRaised {
				return r.failWith(&Failure{Code: CodeOutputLimit, Message: msgOutputLimit})
			}
			r.maxTokensRaised = true
			r.maxTokens = min(2*b.MaxTokens, b.MaxTokensCap)
		case llm.StopRefusal:
			// Never run what a refused turn asked for.
			return r.failWith(&Failure{Code: CodeDeclined, Message: declinedMessage(turn.StopDetails)})
		default:
			return r.failWith(&Failure{Code: CodeUnexpectedStop, Message: msgUnexpected})
		}
	}
	return r.failWith(&Failure{Code: CodeTurnBudget, Message: msgTurnBudget})
}

func declinedMessage(details string) string {
	if details == "" {
		return msgDeclined
	}
	return "Claude declined this request (" + clip(details, 200) + ")."
}

func toolUses(blocks []llm.Block) []llm.Block {
	var out []llm.Block
	for _, b := range blocks {
		if b.Type == llm.BlockToolUse {
			out = append(out, b)
		}
	}
	return out
}

// interrupted ends the run when its context is done: canceled when the
// caller gave up, a timeout when the wall clock ran out.
func (r *run) interrupted() (Result, bool) {
	if r.ctx.Err() == nil {
		return Result{}, false
	}
	if errors.Is(r.parent.Err(), context.Canceled) {
		res := r.result(EndCanceled)
		r.emit(EventDone, DoneEvent{End: EndCanceled})
		return res, true
	}
	return r.failWith(&Failure{Code: CodeTimeout, Message: msgTimeout}), true
}

// callModel makes one model call and forwards the proposal's streamed fields.
func (r *run) callModel() (llm.Turn, time.Duration, error) {
	req := llm.TurnRequest{
		System:    r.e.system,
		Tools:     r.e.Tools(),
		Messages:  slices.Clone(r.msgs),
		MaxTokens: r.maxTokens,
		Effort:    r.e.opts.Effort,
	}
	d := &drafter{emit: r.emit}
	start := r.e.opts.Clock.Now()
	turn, err := r.e.opts.LLM.Turn(r.ctx, req, d.onDelta)
	return turn, r.e.opts.Clock.Now().Sub(start), err
}

// drafter turns the streamed input of the first propose_campaign call of a
// turn into draft events. Text deltas are not shown: the marketer sees only
// the proposal being written.
type drafter struct {
	emit func(string, any)
	id   string
	sc   *jsonscan.Scanner
}

func (d *drafter) onDelta(dl llm.Delta) {
	switch dl.Kind {
	case llm.DeltaToolStart:
		// Only the first proposal is validated, so only it is shown.
		if dl.ToolName == toolPropose && d.sc == nil {
			d.id, d.sc = dl.ToolUseID, jsonscan.New(draftFields...)
		}
	case llm.DeltaToolInput:
		if d.sc == nil || dl.ToolUseID != d.id {
			return
		}
		// A syntax error stops the stream of drafts; the final input is
		// validated on its own and the repair or re-issue handles it.
		for _, u := range d.sc.Feed(dl.PartialJSON) {
			d.emit(EventDraft, DraftEvent{Field: u.Field, Text: u.Text})
		}
	case llm.DeltaText:
	}
}

// account records a finished model call: usage, metrics, dropped thinking
// and the log line.
func (r *run) account(turn llm.Turn, calls []llm.Block, took time.Duration) {
	u := turn.Usage
	r.usage.InputTokens += u.InputTokens
	r.usage.OutputTokens += u.OutputTokens
	r.usage.CacheReadTokens += u.CacheReadTokens
	r.usage.CacheWriteTokens += u.CacheWriteTokens
	r.inTokens += u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens
	r.outTokens += u.OutputTokens
	r.e.metrics.llmResponse(string(turn.StopReason), u)

	for _, t := range turn.InputTransformations {
		if t.Type != "thinking_dropped" {
			continue
		}
		// Each one means the provider could not bind our history to a
		// thinking block: a bug in how we keep it.
		r.dropped = append(r.dropped, t)
		r.e.metrics.thinkingDropped(t.Reason)
		r.e.opts.Log.WarnContext(r.ctx, "composer thinking dropped", "reason", t.Reason, "path", t.Path, "turn", r.turns)
	}

	names := make([]string, len(calls))
	for i, c := range calls {
		names[i] = toolLabel(c.ToolName)
	}
	r.e.opts.Log.InfoContext(r.ctx, "composer turn",
		"turn", r.turns,
		"stop_reason", string(turn.StopReason),
		"tools", names,
		"ms", took.Milliseconds(),
		"input_tokens", u.InputTokens,
		"output_tokens", u.OutputTokens,
		"cache_read_tokens", u.CacheReadTokens,
		"cache_write_tokens", u.CacheWriteTokens,
		"prompt_version", promptVersion,
		"model", r.e.opts.Model,
	)
}

// toolLabel is the tool's name when it is one of ours, and "unknown"
// otherwise: a name is model text, which neither a log line nor a metric
// label may carry.
func toolLabel(name string) string {
	if isTool(name) {
		return name
	}
	return "unknown"
}

// modelFailure maps a failed model call to the run's failure and logs what
// kind it was, never the provider's own message.
func (r *run) modelFailure(err error) *Failure {
	f := llmFailure(err)
	var api *llm.APIError
	if errors.As(err, &api) {
		r.e.opts.Log.WarnContext(r.ctx, "composer model call failed", "kind", api.Kind.String(), "status", api.Status)
	} else {
		r.e.opts.Log.ErrorContext(r.ctx, "composer model call failed", "error_type", fmt.Sprintf("%T", err))
	}
	return f
}

// turnState is what the calls of one turn have produced so far.
type turnState struct {
	owed                 []Owed
	proposed             *proposal.Proposal
	question             string
	proposedAt           int // index in owed, or -1
	questionAt           int
	seenPropose, seenAsk bool
}

// toolUse acts on a turn that stopped for tool calls: it runs them, and
// either ends the run, drops the turn for a re-issue, or appends the turn
// and its results and lets the loop go on. finished says whether the run
// ended; a dropped turn is neither.
func (r *run) toolUse(turn llm.Turn, calls []llm.Block) (res Result, finished bool) {
	if r.seed == "" {
		r.seed = calls[0].ToolUseID
	}
	st := turnState{proposedAt: -1, questionAt: -1}
	for i, c := range calls {
		if msg := st.admit(i, c, r.e.budgets.MaxToolCalls); msg != "" {
			st.owed = append(st.owed, Owed{ToolUseID: c.ToolUseID, ToolName: c.ToolName, Content: errorOutcome(msg).content, IsError: true})
			r.e.metrics.toolCall(c.ToolName, false)
			continue
		}
		out, stop := r.call(c)
		if stop != nil {
			return *stop, true
		}
		if out.retry {
			// A proposal whose input is not a JSON object cannot be stored
			// or replayed, so the turn is dropped and asked for again. It has
			// its own budget: it says nothing about the proposal's content.
			if r.invalidJSON++; r.invalidJSON > r.e.budgets.MaxInvalidJSON {
				return r.failWith(&Failure{Code: CodeInvalidJSON, Message: msgInvalidJSON}), true
			}
			return Result{}, false
		}
		o := Owed{ToolUseID: c.ToolUseID, ToolName: c.ToolName, Content: out.content, IsError: out.isError}
		switch {
		case out.proposal != nil:
			st.proposed, st.proposedAt, o.Fill = out.proposal, len(st.owed), true
		case out.issues != nil:
			// The last invalid proposal is shown too: the failure state lists
			// its issues.
			r.repairs++
			r.emit(EventValidation, ValidationEvent{OK: false, Repair: r.repairs, Issues: out.issues})
			if r.repairs > r.e.budgets.MaxRepairs {
				return r.failWith(&Failure{Code: CodeInvalidAfterRepairs, Message: msgInvalidRepair, Issues: out.issues}), true
			}
		case out.question != "":
			st.question, st.questionAt, o.Fill = out.question, len(st.owed), true
		}
		st.owed = append(st.owed, o)
	}

	switch {
	case st.proposed != nil:
		// A proposal wins over a question of the same turn: asking about
		// something it has already settled would be noise.
		if st.questionAt >= 0 {
			st.owed[st.questionAt] = Owed{ToolUseID: st.owed[st.questionAt].ToolUseID, ToolName: toolAsk, Content: errorOutcome(errAskAfterPropose).content, IsError: true}
		}
		r.add(assistant(turn.Raw))
		return r.proposed(st.proposed, st.owed), true
	case st.question != "":
		r.add(assistant(turn.Raw))
		return r.asked(st.question, st.owed), true
	}
	blocks := make([]llm.Block, len(st.owed))
	for i, o := range st.owed {
		blocks[i] = llm.Block{Type: llm.BlockToolResult, ToolUseID: o.ToolUseID, Content: o.Content, IsError: o.IsError}
	}
	r.add(assistant(turn.Raw), llm.Message{Role: llm.RoleUser, Blocks: blocks})
	return Result{}, false
}

// admit says why a call is answered with an error without being run, or ""
// when it should run.
func (st *turnState) admit(i int, c llm.Block, maxCalls int) string {
	switch {
	case i >= maxCalls:
		return errTooManyCalls
	case !isTool(c.ToolName):
		return errUnknownTool
	case c.ToolName == toolPropose:
		if st.seenPropose {
			return errTwoProposals
		}
		st.seenPropose = true
	case c.ToolName == toolAsk:
		if st.seenAsk {
			return errTwoQuestions
		}
		st.seenAsk = true
	}
	return ""
}

// call runs one tool call with its own timeout, around its step events. It
// returns a Result to end the run with when the run's context is done or the
// call failed the run.
func (r *run) call(c llm.Block) (outcome, *Result) {
	p := r.plan(c)
	// Only a call that runs has step events, so the numbers have no gaps.
	r.seq++
	seq := r.seq
	r.step(seq, c.ToolName, PhaseStart, 0, p.summary)

	ctx, cancel := context.WithTimeout(r.ctx, r.e.budgets.ToolTimeout)
	start := r.e.opts.Clock.Now()
	out := p.run(ctx)
	took := r.e.opts.Clock.Now().Sub(start)
	cancel()

	if res, stop := r.interrupted(); stop {
		return out, &res
	}
	failed := out.isError || out.retry || out.fail != nil
	phase := PhaseDone
	if failed {
		phase = PhaseError
	}
	r.step(seq, c.ToolName, phase, took, p.summary)
	r.e.metrics.toolCall(c.ToolName, !failed)

	if out.fail != nil {
		res := r.failWith(out.fail)
		return out, &res
	}
	if out.audience != nil {
		r.emit(EventAudience, *out.audience)
	}
	return out, nil
}

func (r *run) step(seq int, tool, phase string, took time.Duration, summary string) {
	r.emit(EventStep, StepEvent{Turn: r.turns, Seq: seq, Tool: tool, Phase: phase, MS: took.Milliseconds(), Summary: summary})
}

// result fills what every end has in common. Appended and Owed are the
// caller's to set: only a proposal or a question leaves anything to persist.
func (r *run) result(end End) Result {
	return Result{
		End: end, Turns: r.turns, Repairs: r.repairs, Nudges: r.nudges,
		Usage: r.usage, Dropped: slices.Clone(r.dropped),
	}
}

func (r *run) proposed(p *proposal.Proposal, owed []Owed) Result {
	r.emit(EventValidation, ValidationEvent{OK: true, Repair: r.repairs, Issues: []proposal.Issue{}})
	r.emit(EventProposal, proposalView(p))
	res := r.result(EndProposed)
	res.Proposal, res.Owed, res.Appended = p, owed, r.appended
	r.emit(EventDone, DoneEvent{End: EndProposed})
	return res
}

func (r *run) asked(question string, owed []Owed) Result {
	r.emit(EventQuestion, QuestionEvent{Text: question})
	res := r.result(EndQuestion)
	res.Question, res.Owed, res.Appended = question, owed, r.appended
	r.emit(EventDone, DoneEvent{End: EndQuestion})
	return res
}

// failWith ends the run in failure. Nothing is appended and the owed results
// stay as the caller passed them: the conversation is as it was before.
func (r *run) failWith(f *Failure) Result {
	r.emit(EventError, ErrorEvent{Code: f.Code, Message: f.Message})
	res := r.result(EndFailed)
	res.Failure, res.Owed = f, slices.Clone(r.in.Owed)
	r.emit(EventDone, DoneEvent{End: EndFailed})
	return res
}

func proposalView(p *proposal.Proposal) ProposalEvent {
	warnings := p.Warnings
	if warnings == nil {
		warnings = []proposal.Warning{}
	}
	return ProposalEvent{
		Name: p.Name, Rule: p.Rule, Description: p.Description, AudienceSummary: p.AudienceSummary,
		Channels: slices.Clone(p.Channels), Language: p.Language,
		SMSBody: p.SMSBody, EmailSubject: p.EmailSubject, EmailBody: p.EmailBody,
		AltLanguage: p.AltLanguage, AltSMSBody: p.AltSMSBody, AltEmailSubject: p.AltEmailSubject, AltEmailBody: p.AltEmailBody,
		Count: CountView{
			Total: p.Count.Total, SMS: p.Count.SMS, Email: p.Count.Email, Both: p.Count.Both,
			MaxFirstNameLen: p.Count.MaxFirstNameLen, NonGSMNames: p.Count.NonGSMNames,
			Languages: slices.Clone(p.Count.Languages),
		},
		WorstCase: p.WorstCase, SMS: p.SMS, Warnings: warnings,
	}
}

// logEnd writes the one line of a run's end. It has the end and the failure
// code, never the failure's issues, which quote Claude's copy.
func (r *run) logEnd(ctx context.Context, res Result) {
	attrs := []any{
		"end", string(res.End),
		"turns", res.Turns, "repairs", res.Repairs, "nudges", res.Nudges,
		"ms", r.e.opts.Clock.Now().Sub(r.began).Milliseconds(),
		"input_tokens", res.Usage.InputTokens, "output_tokens", res.Usage.OutputTokens,
		"cache_read_tokens", res.Usage.CacheReadTokens, "cache_write_tokens", res.Usage.CacheWriteTokens,
		"prompt_version", promptVersion, "model", r.e.opts.Model,
	}
	level := slog.LevelInfo
	if res.Failure != nil {
		attrs = append(attrs, "code", res.Failure.Code)
		level = slog.LevelWarn
	}
	r.e.opts.Log.Log(ctx, level, "composer run ended", attrs...)
}
