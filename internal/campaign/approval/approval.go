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
}

func (o Options) withDefaults() Options {
	if o.Clock == nil {
		o.Clock = clock.Real{}
	}
	if o.Log == nil {
		o.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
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
// Errors: store.ErrNotFound for an unknown id; store.ErrConflict when the
// campaign is not a draft at version (including a draft edited, or approved by
// someone else, while this call was counting) or a compose run holds it (a
// *store.LeaseError, reason store.LeaseComposing); *ValidationError when the
// marketer has something to fix; *DependencyError when the CRM cannot answer.
// Whatever the error, nothing was written.
func (s *Service) Approve(ctx context.Context, id uuid.UUID, approver string, version int) (domain.Campaign, error) {
	if strings.TrimSpace(approver) == "" {
		return domain.Campaign{}, errors.New("approve campaign: the approver is required")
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

	audience := domain.Audience{
		Total: count.Total, SMS: count.SMS, Email: count.Email, Both: &count.Both,
		MaxFirstNameLen: domain.ChannelInts{SMS: count.MaxFirstNameLen.SMS, Email: count.MaxFirstNameLen.Email},
		NonGSMNames:     nonGSMNames(count.NonGSMNames),
	}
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
		patch := domain.CampaignPatch{ApprovedBy: &approver, ApprovedAt: &now, Audience: &audience}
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
	s.log.InfoContext(ctx, "campaign approved",
		slog.String("campaign_id", id.String()),
		slog.Int("audience_sms", audience.SMS), slog.Int("audience_email", audience.Email),
		slog.Any("channels", channels))
	return approved, nil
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
	draft := content.Draft{SMSBody: c.SMSBody, EmailSubject: c.EmailSubject, EmailBody: c.EmailBody}
	return content.ValidateChannels(draft, s.vars, s.limits,
		slices.Contains(channels, domain.ChannelSMS), slices.Contains(channels, domain.ChannelEmail),
		count.MaxFirstNameLen.SMS, count.MaxFirstNameLen.Email)
}
