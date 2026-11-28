// Package approval turns a marketer's approval into sends: Approve re-checks a
// draft against the audience as it is now and starts materialising it, and the
// materialise worker then writes the audience out as message rows and send
// jobs, one page of recipients per transaction.
package approval

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/queue"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/content"
	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// Store is the part of the campaign store approval uses. *store.Store
// satisfies it.
type Store interface {
	InTx(ctx context.Context, fn func(pgx.Tx) error) error
	GetCampaign(ctx context.Context, id uuid.UUID) (domain.Campaign, error)
	GetCampaignForUpdate(ctx context.Context, tx pgx.Tx, id uuid.UUID) (domain.Campaign, error)
	TransitionCampaign(ctx context.Context, tx pgx.Tx, id uuid.UUID, from, to domain.CampaignStatus, patch domain.CampaignPatch) error
	ScheduleCampaign(ctx context.Context, tx pgx.Tx, id uuid.UUID, version int, sc store.Schedule) error
	RevertSchedule(ctx context.Context, tx pgx.Tx, id, scheduleID uuid.UUID, reason string) error
	InsertMessages(ctx context.Context, tx pgx.Tx, msgs []domain.Message) ([]uuid.UUID, error)
	MergeMaterializeCursor(ctx context.Context, tx pgx.Tx, id uuid.UUID, patch json.RawMessage) error
	HasUnfinishedMessages(ctx context.Context, tx pgx.Tx, id uuid.UUID) (bool, error)
	FailQueuedMessages(ctx context.Context, tx pgx.Tx, campaignID uuid.UUID, code string) (int64, error)
}

// CRM is what approval needs of the CRM service. *crmclient.Client satisfies
// it.
type CRM interface {
	Count(ctx context.Context, r segment.Rule) (crmclient.Count, error)
	Export(ctx context.Context, r segment.Rule, channel string, after *uuid.UUID, limit int) ([]crmclient.Recipient, *uuid.UUID, error)
}

// Inserter inserts River jobs inside a transaction. *river.Client[pgx.Tx]
// satisfies it. It is an interface because the client to use is an insert-only
// one: a client that has workers refuses to insert a job whose kind it has no
// worker for, and the send worker is not this package's to register.
type Inserter interface {
	InsertTx(ctx context.Context, tx pgx.Tx, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error)
	InsertManyFastTx(ctx context.Context, tx pgx.Tx, params []river.InsertManyParams) (int, error)
}

// Scheduling bounds (D-023). A send time must be at least MinLead away, so a
// job is never due before the transaction that queued it is visible and the
// marketer can still change their mind, and at most MaxLead, so a forgotten
// schedule cannot sit in the queue for ever.
const (
	DefaultMinLead = time.Minute
	MaxLead        = 30 * 24 * time.Hour
)

// SendAtOutOfRange is the ValidationError code (not named Code*: the label
// test reads those as codes written on messages) of a send time outside
// [now+MinLead, now+MaxLead].
const SendAtOutOfRange = "send_at_out_of_range"

// Options are what the service and the worker both need.
type Options struct {
	Store Store
	Jobs  Inserter
	CRM   CRM
	// Clock defaults to the system clock.
	Clock clock.Clock
	// Log defaults to a logger that discards. Nothing here logs an address,
	// a name or an approver: campaign ids and counts only.
	Log *slog.Logger
	// MinLead is how far ahead a scheduled send time must be; DefaultMinLead
	// when zero. A test lowers it so it need not wait.
	MinLead time.Duration
	// NewID makes the id of a scheduling; uuid.New when nil.
	NewID func() uuid.UUID
}

func (o Options) withDefaults() Options {
	if o.Clock == nil {
		o.Clock = clock.Real{}
	}
	if o.Log == nil {
		o.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if o.MinLead == 0 {
		o.MinLead = DefaultMinLead
	}
	if o.NewID == nil {
		o.NewID = uuid.New
	}
	return o
}

func (o Options) validate() error {
	var errs []error
	if o.Store == nil {
		errs = append(errs, errors.New("a store is required"))
	}
	if o.Jobs == nil {
		errs = append(errs, errors.New("a job inserter is required"))
	}
	if o.CRM == nil {
		errs = append(errs, errors.New("a crm client is required"))
	}
	if o.MinLead < 0 || o.MinLead >= MaxLead {
		errs = append(errs, fmt.Errorf("MinLead must be from 0 up to but not including %s, got %s", MaxLead, o.MinLead))
	}
	return errors.Join(errs...)
}

// ValidationError means the campaign cannot be approved as it stands, and the
// marketer has something to fix. The handler layer answers 422.
type ValidationError struct {
	// Content are the problems found in the copy, checked against the
	// audience as it is now.
	Content []content.Issue
	// Rule are the CRM's reasons for refusing the audience rule.
	Rule []segment.FieldError
	// Reason explains the rest: no rule, no copy, an empty audience.
	Reason string
	// Code is set when the problem is one the API names on its own: today only
	// SendAtOutOfRange.
	Code string
}

// Error implements error. It lists fields and codes, never the issues'
// messages, which can quote what the marketer typed.
func (e *ValidationError) Error() string {
	var parts []string
	if e.Reason != "" {
		parts = append(parts, e.Reason)
	}
	for _, i := range e.Content {
		parts = append(parts, i.Field+" "+i.Code)
	}
	for _, fe := range e.Rule {
		parts = append(parts, "rule "+fe.Path+" "+fe.Code)
	}
	return "campaign cannot be approved: " + strings.Join(parts, "; ")
}

// DependencyError means approval could not be decided because the CRM could
// not answer. The marketer cannot fix that; they can try again. The handler
// layer answers 503.
type DependencyError struct{ Err error }

// Error implements error.
func (e *DependencyError) Error() string { return "campaign cannot be approved now: " + e.Err.Error() }

// Unwrap returns the CRM's error.
func (e *DependencyError) Unwrap() error { return e.Err }

// Service approves campaigns.
type Service struct {
	store  Store
	jobs   Inserter
	crm    CRM
	clock  clock.Clock
	log    *slog.Logger
	vars   map[string]content.Var
	limits content.Limits

	minLead time.Duration
	newID   func() uuid.UUID
}

// NewService validates o and returns the service.
func NewService(o Options) (*Service, error) {
	o = o.withDefaults()
	if err := o.validate(); err != nil {
		return nil, fmt.Errorf("approval: invalid options: %w", err)
	}
	return &Service{
		store: o.Store, jobs: o.Jobs, crm: o.CRM, clock: o.Clock, log: o.Log,
		vars: content.DefaultVars(), limits: content.DefaultLimits(),
		minLead: o.MinLead, newID: o.NewID,
	}, nil
}

// Approve checks that the draft can be sent to the audience as it is now and
// starts materialising it. It returns the campaign as it stands, approving,
// once the work is queued: sending begins as soon as the first page of
// recipients is written, which is the workers' business, not the caller's.
//
// The checks use fresh numbers: the audience is counted again and the copy is
// validated against the longest first name among the people it will reach
// (C1), so that if the longest name fits, every recipient's message does.
//
// With sendAt the campaign is not materialised now but scheduled: it moves to
// scheduled, and its materialise jobs are queued to fire at sendAt, which must
// be from MinLead to MaxLead ahead (SendAtOutOfRange). Everything checked
// here is then an estimate: the audience is counted again when the time comes
// (A2), and only an empty one stops the campaign (D-023). The copy cannot
// change while scheduled, so it is not checked again.
//
// Errors: store.ErrNotFound for an unknown id; store.ErrConflict when the
// campaign is not a draft at version (including a draft edited, or approved by
// someone else, while this call was counting) or a compose run holds it (a
// *store.LeaseError, reason store.LeaseComposing); *ValidationError when the
// marketer has something to fix; *DependencyError when the CRM cannot answer.
// Whatever the error, nothing was written.
func (s *Service) Approve(ctx context.Context, id uuid.UUID, approver string, version int, sendAt *time.Time) (domain.Campaign, error) {
	if strings.TrimSpace(approver) == "" {
		return domain.Campaign{}, errors.New("approve campaign: the approver is required")
	}
	if sendAt != nil {
		now := s.clock.Now()
		if sendAt.Before(now.Add(s.minLead)) || sendAt.After(now.Add(MaxLead)) {
			return domain.Campaign{}, &ValidationError{
				Code:   SendAtOutOfRange,
				Reason: fmt.Sprintf("the send time must be from %s to %s from now", s.minLead, MaxLead),
			}
		}
	}
	c, err := s.store.GetCampaign(ctx, id)
	if err != nil {
		return domain.Campaign{}, err
	}
	if err := checkDraft(c, version); err != nil {
		return domain.Campaign{}, err
	}
	// Before the draft is judged: one Claude has not finished writing is not
	// one the marketer has something to fix in. The same check is made again
	// under the row lock below, which is the one that decides.
	if err := checkNotComposing(c, s.clock.Now()); err != nil {
		return domain.Campaign{}, err
	}
	if c.Rule == nil {
		return domain.Campaign{}, &ValidationError{Reason: "the campaign has no audience rule"}
	}
	channels := enabledChannels(c)
	if len(channels) == 0 {
		return domain.Campaign{}, &ValidationError{Reason: "the campaign has no message content"}
	}

	count, err := s.crm.Count(ctx, *c.Rule)
	var invalid *crmclient.InvalidRuleError
	switch {
	case errors.As(err, &invalid):
		return domain.Campaign{}, &ValidationError{Rule: invalid.Errors}
	case err != nil:
		return domain.Campaign{}, &DependencyError{Err: fmt.Errorf("count audience: %w", err)}
	}
	if reach(count, channels) == 0 {
		return domain.Campaign{}, &ValidationError{Reason: "audience is empty"}
	}
	if issues := s.validateContent(c, count, channels); len(issues) > 0 {
		return domain.Campaign{}, &ValidationError{Content: issues}
	}

	audience := audienceOf(count)
	var approved domain.Campaign
	err = s.store.InTx(ctx, func(tx pgx.Tx) error {
		// Re-check under the row lock: what was validated above is the draft
		// at this version, so any edit or competing approval since makes it
		// stale.
		cur, err := s.store.GetCampaignForUpdate(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := checkDraft(cur, version); err != nil {
			return err
		}
		now := s.clock.Now()
		// Claude is still writing this draft: what the marketer reviewed is
		// about to change, and a run that finishes later would find the
		// campaign approved. The lease is read under the row lock, so a run
		// that began while the audience was being counted is caught too.
		if err := checkNotComposing(cur, now); err != nil {
			return err
		}
		if sendAt != nil {
			if err := s.schedule(ctx, tx, id, version, approver, now, *sendAt, audience, channels); err != nil {
				return err
			}
			var err error
			approved, err = s.store.GetCampaignForUpdate(ctx, tx, id)
			return err
		}
		// ClearFailureReason: a reason left by a schedule that could not start
		// described that attempt, not this one.
		patch := domain.CampaignPatch{ApprovedBy: &approver, ApprovedAt: &now, Audience: &audience, ClearFailureReason: true}
		if err := s.store.TransitionCampaign(ctx, tx, id, domain.StatusDraft, domain.StatusApproving, patch); err != nil {
			return err
		}
		for _, ch := range channels {
			if _, err := s.jobs.InsertTx(ctx, tx, queue.MaterializeArgs{CampaignID: id, Channel: ch}, nil); err != nil {
				return fmt.Errorf("queue materialisation of %s: %w", ch, err)
			}
		}
		approved, err = s.store.GetCampaignForUpdate(ctx, tx, id)
		return err
	})
	if err != nil {
		return domain.Campaign{}, err
	}
	msg := "campaign approved"
	if sendAt != nil {
		msg = "campaign scheduled"
	}
	s.log.InfoContext(ctx, msg,
		slog.String("campaign_id", id.String()),
		slog.Int("audience_sms", audience.SMS), slog.Int("audience_email", audience.Email),
		slog.Any("channels", channels))
	return approved, nil
}

// schedule is the scheduling half of the approval transaction: the campaign
// moves to scheduled and one materialise job per channel is queued for sendAt,
// carrying the new schedule's id.
func (s *Service) schedule(ctx context.Context, tx pgx.Tx, id uuid.UUID, version int, approver string, now, sendAt time.Time, audience domain.Audience, channels []domain.Channel) error {
	scheduleID := s.newID()
	sc := store.Schedule{ApprovedBy: approver, ApprovedAt: now, Audience: audience, SendAt: sendAt, ScheduleID: scheduleID}
	if err := s.store.ScheduleCampaign(ctx, tx, id, version, sc); err != nil {
		return err
	}
	for _, ch := range channels {
		res, err := s.jobs.InsertTx(ctx, tx, queue.MaterializeArgs{CampaignID: id, Channel: ch, ScheduleID: &scheduleID},
			&river.InsertOpts{ScheduledAt: sendAt})
		if err != nil {
			return fmt.Errorf("queue the scheduled materialisation of %s: %w", ch, err)
		}
		// A dropped duplicate would leave a scheduled campaign nothing to start
		// it. The schedule id is new, so this means River's keys collided.
		if res.UniqueSkippedAsDuplicate {
			return fmt.Errorf("queue the scheduled materialisation of %s: River dropped the job as a duplicate", ch)
		}
	}
	return nil
}

// audienceOf is the audience the campaign stores for a count.
func audienceOf(count crmclient.Count) domain.Audience {
	return domain.Audience{
		Total: count.Total, SMS: count.SMS, Email: count.Email, Both: &count.Both,
		MaxFirstNameLen: domain.ChannelInts{SMS: count.MaxFirstNameLen.SMS, Email: count.MaxFirstNameLen.Email},
		NonGSMNames:     nonGSMNames(count.NonGSMNames),
		Languages:       languages(count.Languages),
	}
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

// nonGSMNames is the count's non_gsm_names as the audience stores it: a copy,
// and nil where the CRM did not report it, because unknown is not zero.
func nonGSMNames(c *crmclient.ChannelInts) *domain.ChannelInts {
	if c == nil {
		return nil
	}
	return &domain.ChannelInts{SMS: c.SMS, Email: c.Email}
}

// checkDraft refuses a campaign that is not a draft at the expected version.
func checkDraft(c domain.Campaign, version int) error {
	if c.Status == domain.StatusScheduled {
		return fmt.Errorf("campaign %s is scheduled; unschedule it first: %w", c.ID, store.ErrScheduled)
	}
	if c.Status != domain.StatusDraft || c.Version != version {
		return fmt.Errorf("campaign %s is %s at version %d, not a draft at version %d: %w",
			c.ID, c.Status, c.Version, version, store.ErrConflict)
	}
	return nil
}

// checkNotComposing refuses a campaign that a compose run holds at now.
func checkNotComposing(c domain.Campaign, now time.Time) error {
	if c.Composing(now) {
		return fmt.Errorf("campaign %s is being composed by Claude: %w", c.ID, &store.LeaseError{Reason: store.LeaseComposing})
	}
	return nil
}

// reach is how many people the campaign's channels can reach in total.
func reach(count crmclient.Count, channels []domain.Channel) int {
	n := 0
	for _, ch := range channels {
		if ch == domain.ChannelSMS {
			n += count.SMS
		} else {
			n += count.Email
		}
	}
	return n
}

// validateContent checks the copy of the enabled channels, each against the
// longest first name of its own audience. It is the same function the composer
// validates a proposal with, so the composer never proposes copy that approval
// refuses here.
func (s *Service) validateContent(c domain.Campaign, count crmclient.Count, channels []domain.Channel) []content.Issue {
	sms, email := slices.Contains(channels, domain.ChannelSMS), slices.Contains(channels, domain.ChannelEmail)
	draft := content.Draft{SMSBody: c.SMSBody, EmailSubject: c.EmailSubject, EmailBody: c.EmailBody}
	issues := content.ValidateChannels(draft, s.vars, s.limits, sms, email, count.MaxFirstNameLen.SMS, count.MaxFirstNameLen.Email)
	if a := c.AltCopy; a != nil {
		// Both languages are sized by the audience-wide longest names, which is
		// conservative (D-024). A language nobody wrote for is not an issue here:
		// the marketer may clear the alternate, and everyone then gets the primary.
		alt := content.Alt{Language: a.Language, SMSBody: a.SMSBody, EmailSubject: a.EmailSubject, EmailBody: a.EmailBody}
		issues = append(issues, content.ValidateAlt(alt, c.Language, s.vars, s.limits, sms, email, count.MaxFirstNameLen.SMS, count.MaxFirstNameLen.Email)...)
	}
	return issues
}
