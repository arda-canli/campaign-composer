package approval

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/content"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/retry"
)

// MaxPageSize is the CRM's export limit.
const MaxPageSize = 1000

// CodeTooLongAfterRender is the error code of a message that was not sent
// because its rendered text broke a limit. It is the same string the send
// worker records for the same defence in depth.
const CodeTooLongAfterRender = "too_long_after_render"

// WorkerOptions configures NewWorker.
type WorkerOptions struct {
	Options
	// PageSize is how many recipients one job writes, 1000 (the CRM's limit)
	// by default.
	PageSize int
	// Retry is the backoff between failed attempts of a page. A policy
	// without a Base takes the default: 1 s, doubling, capped at 60 s, with
	// equal jitter. Only its Rand is kept then, so a test can inject
	// randomness either way.
	Retry retry.Policy
	// Registerer receives the worker's metrics; a private registry when nil.
	Registerer prometheus.Registerer
}

func (o WorkerOptions) withDefaults() WorkerOptions {
	o.Options = o.Options.withDefaults()
	if o.PageSize == 0 {
		o.PageSize = MaxPageSize
	}
	if o.Retry.Base <= 0 {
		// Equal jitter keeps a floor under the wait: a CRM that is down
		// should not be asked again after a few milliseconds.
		o.Retry = retry.Policy{Base: time.Second, Multiplier: 2, Max: time.Minute, Jitter: retry.EqualJitter, Rand: o.Retry.Rand}
	}
	if o.Registerer == nil {
		o.Registerer = prometheus.NewRegistry()
	}
	return o
}

func (o WorkerOptions) validate() error {
	errs := []error{o.Options.validate()}
	if o.PageSize < 1 || o.PageSize > MaxPageSize {
		errs = append(errs, fmt.Errorf("PageSize must be from 1 to %d, got %d", MaxPageSize, o.PageSize))
	}
	return errors.Join(errs...)
}

// Worker materialises one page of a campaign's audience per job.
//
// An approved campaign is a chain of these jobs per channel: each writes its
// page of recipients as message rows and send jobs in one transaction, and
// queues the next page's job in that same transaction. So no job runs long,
// sending starts as soon as the first page commits, and a crash costs one
// page, which the retry writes again without duplicating anything: a message
// row that exists is left alone and gets no second send job.
type Worker struct {
	river.WorkerDefaults[queue.MaterializeArgs]

	store    Store
	jobs     Inserter
	crm      CRM
	clock    clock.Clock
	log      *slog.Logger
	pageSize int
	retry    retry.Policy
	vars     map[string]content.Var
	limits   content.Limits
	m        *workerMetrics
}

var _ river.Worker[queue.MaterializeArgs] = (*Worker)(nil)

// NewWorker validates o and returns the worker.
func NewWorker(o WorkerOptions) (*Worker, error) {
	o = o.withDefaults()
	if err := o.validate(); err != nil {
		return nil, fmt.Errorf("approval: invalid worker options: %w", err)
	}
	m, err := newWorkerMetrics(o.Registerer)
	if err != nil {
		return nil, fmt.Errorf("approval: %w", err)
	}
	return &Worker{
		store: o.Store, jobs: o.Jobs, crm: o.CRM, clock: o.Clock, log: o.Log,
		pageSize: o.PageSize, retry: o.Retry,
		vars: content.DefaultVars(), limits: content.DefaultLimits(), m: m,
	}, nil
}

// NextRetry implements river.Worker: after a failed attempt the page runs
// again once the backoff for that attempt has passed, measured on the injected
// clock. River's own default (attempt to the fourth, in seconds) would wait
// far too long for a CRM that blinked.
func (w *Worker) NextRetry(job *river.Job[queue.MaterializeArgs]) time.Time {
	return w.clock.Now().Add(w.retry.Delay(job.Attempt))
}

// Work writes one page. The flow:
//
//  1. Load the campaign. One that is no longer approving is done: the job is
//     a late retry or a duplicate, and doing nothing is the idempotent answer.
//     A scheduled campaign's first page starts it (promote); a job whose
//     schedule is over cancels itself.
//  2. Fetch the page from the CRM. A CRM that cannot answer fails the attempt
//     (River retries with backoff); one that rejects the rule fails the
//     campaign, since no retry can fix that.
//  3. In one transaction: lock the campaign row, write the page's messages and
//     send jobs, then either queue the next page or mark the channel done,
//     and when every channel is done start sending.
func (w *Worker) Work(ctx context.Context, job *river.Job[queue.MaterializeArgs]) error {
	args := job.Args
	ch := args.Channel
	log := w.log.With(slog.String("campaign_id", args.CampaignID.String()), slog.String("channel", string(ch)))

	c, err := w.store.GetCampaign(ctx, args.CampaignID)
	if errors.Is(err, store.ErrNotFound) {
		return river.JobCancel(fmt.Errorf("materialise campaign %s: %w", args.CampaignID, err))
	}
	if err != nil {
		return fmt.Errorf("load campaign: %w", err)
	}
	switch {
	case !sameSchedule(c.ScheduleID, args.ScheduleID):
		return w.stale(ctx, log, args, c.Status)
	case c.Status == domain.StatusScheduled && args.After == nil:
		proceed, err := w.promote(ctx, log, job, c)
		if !proceed {
			return err
		}
	case c.Status != domain.StatusApproving:
		return w.stale(ctx, log, args, c.Status)
	}
	tpl, problem := w.templates(c, ch)
	if problem != "" {
		return w.failCampaign(ctx, log, c.ID, args.ScheduleID, ch, problem, errors.New(problem))
	}

	page, next, err := w.crm.Export(ctx, *c.Rule, string(ch), args.After, w.pageSize)
	var invalid *crmclient.InvalidRuleError
	switch {
	case errors.As(err, &invalid):
		return w.failCampaign(ctx, log, c.ID, args.ScheduleID, ch, "the audience rule was rejected: "+ruleProblems(invalid), err)
	case err != nil && job.Attempt >= job.MaxAttempts:
		// The last attempt: River would discard the job and leave the campaign
		// approving for ever, with nobody told.
		return w.failCampaign(ctx, log, c.ID, args.ScheduleID, ch, fmt.Sprintf("the audience could not be loaded after %d attempts: %v", job.Attempt, err), err)
	case err != nil:
		log.WarnContext(ctx, "the crm could not serve a page; it will be retried",
			slog.Int("attempt", job.Attempt), slog.String("error", err.Error()))
		w.m.pages.WithLabelValues(string(ch), pageRetry).Inc()
		return fmt.Errorf("export page of %s recipients: %w", ch, err)
	}

	now := w.clock.Now()
	msgs, queued := w.build(c, ch, page, tpl, now)

	var res pageResult
	err = w.store.InTx(ctx, func(tx pgx.Tx) error {
		// The lock is what makes two channels finishing together safe: each
		// decides "is every channel done?" from the cursor it reads here, and
		// the second one to arrive reads what the first one wrote. It also
		// re-checks the status, so a page that lost a race with the end of the
		// campaign writes nothing.
		cur, err := w.store.GetCampaignForUpdate(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		if cur.Status != domain.StatusApproving || !sameSchedule(cur.ScheduleID, args.ScheduleID) {
			res.stale = true
			return nil
		}
		inserted, err := w.store.InsertMessages(ctx, tx, msgs)
		if err != nil {
			return err
		}
		sends := w.sendJobs(msgs, inserted, queued, ch, &res)
		if len(sends) > 0 {
			if _, err := w.jobs.InsertManyFastTx(ctx, tx, sends); err != nil {
				return fmt.Errorf("queue send jobs: %w", err)
			}
		}
		if next != nil {
			if _, err := w.jobs.InsertTx(ctx, tx, queue.MaterializeArgs{CampaignID: c.ID, Channel: ch, After: next, ScheduleID: args.ScheduleID}, nil); err != nil {
				return fmt.Errorf("queue the next page: %w", err)
			}
			return nil
		}
		return w.finishChannel(ctx, tx, cur, ch, now, &res)
	})
	if err != nil {
		return fmt.Errorf("write page of %s messages: %w", ch, err)
	}

	if res.stale {
		return w.stale(ctx, log, args, "")
	}
	w.m.pages.WithLabelValues(string(ch), pageWritten).Inc()
	w.m.messages.WithLabelValues(string(ch), string(domain.StateQueued)).Add(float64(res.queued))
	w.m.messages.WithLabelValues(string(ch), string(domain.StateFailed)).Add(float64(res.tooLong))
	log.DebugContext(ctx, "materialised a page", slog.Int("recipients", len(page)), slog.Int("queued", res.queued), slog.Int("too_long", res.tooLong))
	if res.final != "" {
		log.InfoContext(ctx, "materialisation finished", slog.String("campaign_status", string(res.final)))
	}
	return nil
}

// pageResult is what one page transaction did, for metrics and logs after the
// commit.
type pageResult struct {
	stale   bool
	queued  int
	tooLong int
	// final is the status the campaign moved to when this page finished its
	// last channel, or "" if it did not.
	final domain.CampaignStatus
}

// copySet is the parsed copy of one channel.
type copySet struct {
	body, subject content.Template
}

// templates are the parsed copy of one channel: the primary set, and the
// alternate-language set when the campaign has a complete one for the channel.
type templates struct {
	primary copySet
	alt     *copySet
}

// parseSet parses the fields of ch from the given texts.
func (w *Worker) parseSet(ch domain.Channel, subject, body string) (copySet, string) {
	var t copySet
	for _, f := range copyFields(ch) {
		text := body
		if f == content.FieldEmailSubject {
			text = subject
		}
		tpl, issues := content.Parse(text, w.vars)
		if len(issues) > 0 {
			return copySet{}, fmt.Sprintf("the campaign's %s does not parse: %s", f, issues[0].Code)
		}
		if f == content.FieldEmailSubject {
			t.subject = tpl
		} else {
			t.body = tpl
		}
	}
	return t, ""
}

// templates parses the copy channel ch needs, once per page. Approval has
// already validated it, so a failure here means the campaign was changed
// behind its back; the returned problem says what is wrong ("" when nothing).
func (w *Worker) templates(c domain.Campaign, ch domain.Channel) (templates, string) {
	if c.Rule == nil || !slices.Contains(enabledChannels(c), ch) {
		return templates{}, fmt.Sprintf("the campaign has no audience rule or no %s copy to materialise", ch)
	}
	primary, problem := w.parseSet(ch, c.EmailSubject, bodyOf(ch, c.SMSBody, c.EmailBody))
	if problem != "" {
		return templates{}, problem
	}
	t := templates{primary: primary}
	// The alternate is parsed only where CopyFor can pick it: the same
	// whole-channel test, so a half-written alternate is never rendered.
	if a := c.AltCopy; a != nil {
		probe := domain.CopyFor(c, a.Language, ch)
		if probe.Language == a.Language && a.Language != c.Language {
			alt, problem := w.parseSet(ch, probe.EmailSubject, bodyOf(ch, probe.SMSBody, probe.EmailBody))
			if problem != "" {
				return templates{}, "alternate copy: " + problem
			}
			t.alt = &alt
		}
	}
	return t, ""
}

// bodyOf is the text a channel's body is: the SMS text, or the email body.
func bodyOf(ch domain.Channel, sms, email string) string {
	if ch == domain.ChannelSMS {
		return sms
	}
	return email
}

// forLanguage is the set a recipient who speaks language gets, decided by
// domain.CopyFor like the sender's choice.
func (t templates) forLanguage(c domain.Campaign, ch domain.Channel, language string) copySet {
	if t.alt != nil && domain.CopyFor(c, language, ch).Language == c.AltCopy.Language {
		return *t.alt
	}
	return t.primary
}

// build turns a page of recipients into message rows. A recipient whose text
// renders over a limit (their name is longer than approval saw) is written as
// failed, never sent; queued holds the ids of the rest.
func (w *Worker) build(c domain.Campaign, ch domain.Channel, page []crmclient.Recipient, tpl templates, now time.Time) ([]domain.Message, map[uuid.UUID]bool) {
	msgs := make([]domain.Message, len(page))
	queued := make(map[uuid.UUID]bool, len(page))
	for i, r := range page {
		vars := map[string]string{"first_name": r.FirstName}
		m := domain.Message{
			ID: domain.MessageID(c.ID, r.ID, ch), CampaignID: c.ID, CustomerID: r.ID, Channel: ch,
			Address: r.Address, Vars: vars, Language: r.Language, State: domain.StateQueued,
		}
		if detail := w.overLimit(ch, tpl.forLanguage(c, ch, r.Language), vars); detail != "" {
			finished := now
			m.State, m.ErrorCode, m.ErrorDetail, m.FinishedAt = domain.StateFailed, CodeTooLongAfterRender, detail, &finished
		} else {
			queued[m.ID] = true
		}
		msgs[i] = m
	}
	return msgs, queued
}

// overLimit renders the copy for one recipient and says which limit it breaks
// (C1), or returns "" if it fits.
func (w *Worker) overLimit(ch domain.Channel, tpl copySet, vars map[string]string) string {
	if ch == domain.ChannelSMS {
		if n := tpl.body.RenderedLen(vars); n > w.limits.SMSBody {
			return fmt.Sprintf("sms body is %d characters, over the limit of %d", n, w.limits.SMSBody)
		}
		return ""
	}
	if n := tpl.subject.RenderedLen(vars); n > w.limits.EmailSubject {
		return fmt.Sprintf("email subject is %d characters, over the limit of %d", n, w.limits.EmailSubject)
	}
	if n := tpl.body.RenderedLen(vars); n > w.limits.EmailBody {
		return fmt.Sprintf("email body is %d characters, over the limit of %d", n, w.limits.EmailBody)
	}
	return ""
}

// sendJobs makes a send job for each message this page really inserted and
// that can be sent, in page order. A message that already existed (a re-run)
// has its job from the first run.
func (w *Worker) sendJobs(msgs []domain.Message, inserted []uuid.UUID, queued map[uuid.UUID]bool, ch domain.Channel, res *pageResult) []river.InsertManyParams {
	isNew := make(map[uuid.UUID]struct{}, len(inserted))
	for _, id := range inserted {
		isNew[id] = struct{}{}
	}
	var sends []river.InsertManyParams
	for _, m := range msgs {
		if _, ok := isNew[m.ID]; !ok {
			continue
		}
		// A recipient listed twice is one message: its job is made once.
		delete(isNew, m.ID)
		if !queued[m.ID] {
			res.tooLong++
			continue
		}
		sends = append(sends, river.InsertManyParams{Args: queue.SendArgs{MessageID: m.ID, Channel: ch}})
	}
	res.queued = len(sends)
	return sends
}

// channelCursor is one channel's entry in the campaign's materialise cursor.
type channelCursor struct {
	Done bool `json:"done"`
}

// finishChannel records that ch has no more pages and, if every channel the
// campaign has is now done, moves the campaign on: to sending, or straight to
// completed when there is nothing left that can be sent. cur is the campaign
// as read under the row lock in this transaction.
func (w *Worker) finishChannel(ctx context.Context, tx pgx.Tx, cur domain.Campaign, ch domain.Channel, now time.Time, res *pageResult) error {
	var cursor map[string]channelCursor
	if err := json.Unmarshal(cur.MaterializeCursor, &cursor); err != nil {
		return fmt.Errorf("read the materialise cursor %s: %w", cur.MaterializeCursor, err)
	}
	if cursor == nil {
		cursor = map[string]channelCursor{}
	}
	cursor[string(ch)] = channelCursor{Done: true}
	patch, err := json.Marshal(map[string]channelCursor{string(ch): {Done: true}})
	if err != nil {
		return fmt.Errorf("encode the materialise cursor: %w", err)
	}
	if err := w.store.MergeMaterializeCursor(ctx, tx, cur.ID, patch); err != nil {
		return err
	}
	for _, other := range enabledChannels(cur) {
		if !cursor[string(other)].Done {
			return nil
		}
	}

	unfinished, err := w.store.HasUnfinishedMessages(ctx, tx, cur.ID)
	if err != nil {
		return err
	}
	to, transition := domain.StatusSending, domain.CampaignPatch{MaterializedAt: &now}
	if !unfinished {
		// Everyone opted out since approval, or every message failed its
		// render guard (or both): no send job exists, so no one would ever
		// complete this campaign.
		to, transition.CompletedAt = domain.StatusCompleted, &now
	}
	if err := w.store.TransitionCampaign(ctx, tx, cur.ID, domain.StatusApproving, to, transition); err != nil {
		return err
	}
	res.final = to
	return nil
}

// ruleProblems lists which parts of the rule the crm rejected and why. It
// leaves out the crm's messages, which can quote what a marketer typed.
func ruleProblems(e *crmclient.InvalidRuleError) string {
	parts := make([]string, len(e.Errors))
	for i, fe := range e.Errors {
		parts[i] = fe.Path + " " + fe.Code
	}
	return strings.Join(parts, "; ")
}

// CodeCampaignFailed is the error code of a message that was failed because
// its campaign failed before the message was sent.
const CodeCampaignFailed = "campaign_failed"

// failCampaign ends the campaign as failed with a reason the marketer can
// read, and cancels the job. The reason carries no recipient data: only what
// the crm or the template said about the rule and the copy.
//
// Pages written before the failure have queued messages and send jobs, and
// sending starts as soon as the first page commits. A failed campaign must not
// go on sending, so in the same transaction every message still queued is
// failed too; the send worker skips a message that is no longer queued.
// Messages already sending or accepted cannot be recalled (the provider has
// them, or may by now) and finish normally.
func (w *Worker) failCampaign(ctx context.Context, log *slog.Logger, id uuid.UUID, scheduleID *uuid.UUID, ch domain.Channel, reason string, cause error) error {
	var stopped int64
	err := w.store.InTx(ctx, func(tx pgx.Tx) error {
		cur, err := w.store.GetCampaignForUpdate(ctx, tx, id)
		if err != nil {
			return err
		}
		if cur.Status != domain.StatusApproving || !sameSchedule(cur.ScheduleID, scheduleID) {
			// Another page got here first, the campaign finished, or this job
			// belongs to a schedule that is over: not its campaign to fail.
			return nil
		}
		if err := w.store.TransitionCampaign(ctx, tx, id, domain.StatusApproving, domain.StatusFailed, domain.CampaignPatch{FailureReason: &reason}); err != nil {
			return err
		}
		stopped, err = w.store.FailQueuedMessages(ctx, tx, id, CodeCampaignFailed)
		return err
	})
	if err != nil {
		return fmt.Errorf("fail campaign %s: %w", id, err)
	}
	log.ErrorContext(ctx, "materialisation failed; the campaign is marked failed", slog.String("reason", reason),
		slog.Int64("queued_messages_failed", stopped))
	w.m.pages.WithLabelValues(string(ch), pageCampaignFailed).Inc()
	return river.JobCancel(cause)
}

// sameSchedule reports whether a campaign and a job are on the same schedule.
// Nil means "sent at once", which is a schedule of its own: a nil never
// matches an id, so a job left over from a schedule cannot work a campaign that
// was unscheduled and sent now, nor the other way round.
func sameSchedule(campaign, job *uuid.UUID) bool {
	if campaign == nil || job == nil {
		return campaign == nil && job == nil
	}
	return *campaign == *job
}

// stale ends a job that has nothing to do. For a send-now job that is the
// idempotent answer it always was. A job of a schedule cancels itself: it is a
// leftover of a schedule that was unscheduled, replaced or already started,
// and River should not retry it.
func (w *Worker) stale(ctx context.Context, log *slog.Logger, args queue.MaterializeArgs, status domain.CampaignStatus) error {
	w.m.pages.WithLabelValues(string(args.Channel), pageStale).Inc()
	if args.ScheduleID == nil {
		log.DebugContext(ctx, "materialise job for a campaign that is not approving; nothing to do", slog.String("status", string(status)))
		return nil
	}
	w.m.stale.Inc()
	log.InfoContext(ctx, "scheduled materialise job is stale; cancelling it", slog.String("campaign_status", string(status)))
	return river.JobCancel(errors.New("the schedule this job belongs to is over"))
}

// Reasons a schedule returns to a draft with (campaign.failure_reason). The UI
// switches on them.
const (
	// ReasonScheduleAudienceEmpty: when the time came nobody could be reached.
	ReasonScheduleAudienceEmpty = "schedule_audience_empty"
	// ReasonScheduleCRMUnavailable: the CRM did not answer through every attempt.
	ReasonScheduleCRMUnavailable = "schedule_crm_unavailable"
	// ReasonScheduleRuleRejected: the CRM no longer accepts the audience rule.
	ReasonScheduleRuleRejected = "schedule_rule_rejected"
)

// promote starts a scheduled campaign from the first page of one channel. It
// reports whether the caller should go on and materialise the page; when it
// should not, the error (nil when the job is simply finished) is the job's
// result.
//
// The audience is counted before the row lock is taken, because the CRM call
// must not run inside the transaction. The decision is then made under the
// lock and only if the campaign is still the scheduling this job was queued
// for, at the version read before counting: an unschedule, or an unschedule and
// a new schedule, that landed meanwhile makes this job stale. The other
// channel's job may have promoted the campaign first; this one then joins it
// instead of writing the audience again.
//
// Only an empty audience stops a start. The copy cannot change while the
// campaign is scheduled, and the render guard of every page covers a name that
// is longer than approval saw, so the copy is not validated again.
func (w *Worker) promote(ctx context.Context, log *slog.Logger, job *river.Job[queue.MaterializeArgs], c domain.Campaign) (bool, error) {
	args := job.Args
	ch := args.Channel
	if c.Rule == nil {
		return false, w.revertSchedule(ctx, log, args, ReasonScheduleRuleRejected, promotionRuleRejected, errors.New("the scheduled campaign has no audience rule"))
	}
	count, err := w.crm.Count(ctx, *c.Rule)
	var invalid *crmclient.InvalidRuleError
	switch {
	case errors.As(err, &invalid):
		return false, w.revertSchedule(ctx, log, args, ReasonScheduleRuleRejected, promotionRuleRejected, err)
	case err != nil && job.Attempt >= job.MaxAttempts:
		// The last attempt: River would discard the job and leave the campaign
		// scheduled for ever, with nobody told.
		return false, w.revertSchedule(ctx, log, args, ReasonScheduleCRMUnavailable, promotionCRMUnavailable, err)
	case err != nil:
		log.WarnContext(ctx, "the crm could not count a scheduled campaign's audience; it will be retried",
			slog.Int("attempt", job.Attempt), slog.String("error", err.Error()))
		w.m.pages.WithLabelValues(string(ch), pageRetry).Inc()
		return false, fmt.Errorf("count the audience of the scheduled campaign: %w", err)
	}

	var result string
	err = w.store.InTx(ctx, func(tx pgx.Tx) error {
		result = ""
		cur, err := w.store.GetCampaignForUpdate(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		switch {
		case !sameSchedule(cur.ScheduleID, args.ScheduleID):
		case cur.Status == domain.StatusScheduled && cur.Version == c.Version:
			if reach(count, enabledChannels(cur)) == 0 {
				result = promotionEmpty
				return w.store.RevertSchedule(ctx, tx, cur.ID, *args.ScheduleID, ReasonScheduleAudienceEmpty)
			}
			audience := audienceOf(count)
			result = promotionPromoted
			return w.store.TransitionCampaign(ctx, tx, cur.ID, domain.StatusScheduled, domain.StatusApproving, domain.CampaignPatch{Audience: &audience})
		case cur.Status == domain.StatusApproving:
			result = promotionJoined
		}
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("start the scheduled campaign: %w", err)
	}
	switch result {
	case "":
		return false, w.stale(ctx, log, args, "")
	case promotionEmpty:
		w.m.promotions.WithLabelValues(result).Inc()
		log.InfoContext(ctx, "scheduled campaign has nobody to send to; it is a draft again")
		return false, nil
	}
	w.m.promotions.WithLabelValues(result).Inc()
	return true, nil
}

// revertSchedule sends a scheduled campaign that cannot start back to a draft
// with a reason, and cancels the job: retrying cannot help. It does nothing to
// a campaign that is no longer on this job's schedule.
func (w *Worker) revertSchedule(ctx context.Context, log *slog.Logger, args queue.MaterializeArgs, reason, result string, cause error) error {
	reverted, failed := false, false
	var stopped int64
	err := w.store.InTx(ctx, func(tx pgx.Tx) error {
		reverted, failed = false, false
		cur, err := w.store.GetCampaignForUpdate(ctx, tx, args.CampaignID)
		if err != nil {
			return err
		}
		if cur.Status == domain.StatusApproving && sameSchedule(cur.ScheduleID, args.ScheduleID) {
			// The other channel promoted the campaign while this job was
			// counting, so this channel will never materialise. Returning to a
			// draft is no longer possible, and a quiet cancel would leave the
			// campaign approving for ever: fail it, as the send-now path does
			// on the same error.
			failed = true
			reason := failureText(cause)
			if err := w.store.TransitionCampaign(ctx, tx, cur.ID, domain.StatusApproving, domain.StatusFailed, domain.CampaignPatch{FailureReason: &reason}); err != nil {
				return err
			}
			stopped, err = w.store.FailQueuedMessages(ctx, tx, cur.ID, CodeCampaignFailed)
			return err
		}
		if cur.Status != domain.StatusScheduled || !sameSchedule(cur.ScheduleID, args.ScheduleID) {
			return nil
		}
		reverted = true
		return w.store.RevertSchedule(ctx, tx, cur.ID, *args.ScheduleID, reason)
	})
	if err != nil {
		return fmt.Errorf("return campaign %s to a draft: %w", args.CampaignID, err)
	}
	if failed {
		w.m.pages.WithLabelValues(string(args.Channel), pageCampaignFailed).Inc()
		log.ErrorContext(ctx, "the other channel started the scheduled campaign and this one could not load its audience; the campaign is marked failed",
			slog.Int64("queued_messages_failed", stopped))
		return river.JobCancel(cause)
	}
	if !reverted {
		return w.stale(ctx, log, args, "")
	}
	w.m.promotions.WithLabelValues(result).Inc()
	log.ErrorContext(ctx, "the scheduled campaign could not start; it is a draft again", slog.String("reason", reason))
	return river.JobCancel(cause)
}

// failureText is the campaign's failure reason for an audience that could not
// be loaded, worded like the export path's.
func failureText(cause error) string {
	var invalid *crmclient.InvalidRuleError
	if errors.As(cause, &invalid) {
		return "the audience rule was rejected: " + ruleProblems(invalid)
	}
	return fmt.Sprintf("the audience could not be loaded: %v", cause)
}
