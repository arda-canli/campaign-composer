package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
)

const (
	// DefaultListLimit is the page size when ListCampaigns is given none.
	DefaultListLimit = 50
	// MaxListLimit caps the page size, so one request cannot read the table.
	MaxListLimit = 200
)

const campaignColumns = `id, name, brief, status, rule, rule_description, sms_body, email_subject, email_body,
	audience, approved_by, approved_at, materialize_cursor, materialized_at, completed_at, failure_reason,
	compose_lease_until, send_at, schedule_id, language, alt_copy, scheduled_audience, version, created_at, updated_at`

func scanCampaign(row pgx.Row) (domain.Campaign, error) {
	var (
		c                                                 domain.Campaign
		status                                            string
		ruleDescription, smsBody, emailSubject, emailBody *string
		approvedBy, failureReason, language               *string
	)
	err := row.Scan(&c.ID, &c.Name, &c.Brief, &status, &c.Rule, &ruleDescription, &smsBody, &emailSubject, &emailBody,
		&c.Audience, &approvedBy, &c.ApprovedAt, &c.MaterializeCursor, &c.MaterializedAt, &c.CompletedAt, &failureReason,
		&c.ComposeLeaseUntil, &c.SendAt, &c.ScheduleID, &language, &c.AltCopy, &c.ScheduledAudience, &c.Version, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return domain.Campaign{}, err
	}
	c.Status = domain.CampaignStatus(status)
	c.RuleDescription, c.SMSBody, c.EmailSubject, c.EmailBody = orEmpty(ruleDescription), orEmpty(smsBody), orEmpty(emailSubject), orEmpty(emailBody)
	c.ApprovedBy, c.FailureReason, c.Language = orEmpty(approvedBy), orEmpty(failureReason), orEmpty(language)
	c.ApprovedAt, c.MaterializedAt, c.CompletedAt = utcPtr(c.ApprovedAt), utcPtr(c.MaterializedAt), utcPtr(c.CompletedAt)
	c.ComposeLeaseUntil, c.SendAt = utcPtr(c.ComposeLeaseUntil), utcPtr(c.SendAt)
	c.CreatedAt, c.UpdatedAt = utc(c.CreatedAt), utc(c.UpdatedAt)
	return c, nil
}

// CreateCampaign inserts c as a new draft. The status, version, cursor and
// timestamps are the store's to set: a campaign is always born a draft at
// version 1, stamped with the injected clock.
func (s *Store) CreateCampaign(ctx context.Context, c domain.Campaign) error {
	if c.Status != "" && c.Status != domain.StatusDraft {
		return fmt.Errorf("create campaign %s: a campaign is created as a draft, not %q", c.ID, c.Status)
	}
	now := s.clock.Now()
	_, err := s.pool.Exec(ctx, `
		INSERT INTO campaigns (id, name, brief, status, rule, rule_description, sms_body, email_subject, email_body,
			audience, language, alt_copy, created_at, updated_at)
		VALUES ($1, $2, $3, 'draft', $4, $5, $6, $7, $8, $9, $10, $11, $12, $12)`,
		c.ID, c.Name, c.Brief, c.Rule, nullable(c.RuleDescription), nullable(c.SMSBody), nullable(c.EmailSubject),
		nullable(c.EmailBody), c.Audience, nullable(c.Language), c.AltCopy, now)
	if err != nil {
		return fmt.Errorf("create campaign %s: %w", c.ID, err)
	}
	return nil
}

// GetCampaign returns the campaign with the given id, or ErrNotFound.
func (s *Store) GetCampaign(ctx context.Context, id uuid.UUID) (domain.Campaign, error) {
	c, err := scanCampaign(s.pool.QueryRow(ctx, `SELECT `+campaignColumns+` FROM campaigns WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Campaign{}, fmt.Errorf("campaign %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return domain.Campaign{}, fmt.Errorf("get campaign %s: %w", id, err)
	}
	return c, nil
}

// blankCopy is what strings.TrimSpace removes, as the inside of a regex
// bracket: the detail view decides "has text" with TrimSpace, and the list has
// to agree with it. Spelled out, because a locale's own idea of a space (or
// btrim's, which knows only the plain one) would differ on the no-break and
// the typographic spaces.
const blankCopy = `\t\n\v\f\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000`

// hasText is the SQL test that a copy column holds a character that is not
// blank. A NULL column gives NULL, which the callers read as false.
func hasText(column string) string { return column + ` ~ '[^` + blankCopy + `]'` }

// listCampaignsQuery is the list statement: $1 is the limit and, when paging,
// $2 the cursor. It answers the channels and whether there is a rule as
// booleans, so that no copy text, brief or rule leaves the database for a list.
func listCampaignsQuery(before bool) string {
	query := `SELECT id, name, status, audience, compose_lease_until, failure_reason, send_at,
	       rule IS NOT NULL AS has_rule,
	       coalesce(` + hasText("sms_body") + `, false) AS has_sms,
	       coalesce(` + hasText("email_subject") + ` OR ` + hasText("email_body") + `, false) AS has_email,
	       created_at, updated_at
	  FROM campaigns`
	if before {
		query += ` WHERE id < $2`
	}
	return query + ` ORDER BY id DESC LIMIT $1`
}

// ListCampaigns returns up to limit campaigns, newest first. Pass the last id
// of the previous page as before to get the next one: ids are UUIDv7, so
// ordering by id is ordering by creation time, and a keyset on the primary key
// stays cheap on any page, unlike OFFSET. A limit outside 1..MaxListLimit
// becomes DefaultListLimit or MaxListLimit.
func (s *Store) ListCampaigns(ctx context.Context, limit int, before *uuid.UUID) ([]domain.CampaignSummary, error) {
	switch {
	case limit <= 0:
		limit = DefaultListLimit
	case limit > MaxListLimit:
		limit = MaxListLimit
	}
	args := []any{limit}
	if before != nil {
		args = append(args, *before)
	}

	rows, err := s.pool.Query(ctx, listCampaignsQuery(before != nil), args...)
	if err != nil {
		return nil, fmt.Errorf("list campaigns: %w", err)
	}
	defer rows.Close()

	var out []domain.CampaignSummary
	for rows.Next() {
		var (
			c                domain.CampaignSummary
			status           string
			failureReason    *string
			hasSMS, hasEmail bool
		)
		if err := rows.Scan(&c.ID, &c.Name, &status, &c.Audience, &c.ComposeLeaseUntil, &failureReason, &c.SendAt, &c.HasRule,
			&hasSMS, &hasEmail, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, fmt.Errorf("list campaigns: %w", err)
		}
		c.Status = domain.CampaignStatus(status)
		c.FailureReason = orEmpty(failureReason)
		c.Channels = []domain.Channel{}
		if hasSMS {
			c.Channels = append(c.Channels, domain.ChannelSMS)
		}
		if hasEmail {
			c.Channels = append(c.Channels, domain.ChannelEmail)
		}
		c.ComposeLeaseUntil, c.SendAt = utcPtr(c.ComposeLeaseUntil), utcPtr(c.SendAt)
		c.CreatedAt, c.UpdatedAt = utc(c.CreatedAt), utc(c.UpdatedAt)
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list campaigns: %w", err)
	}
	return out, nil
}

// UpdateDraft replaces the editable fields of a draft and bumps its version,
// returning the new row. It applies only while the campaign is still a draft
// and still at version: an editor working from a stale copy gets ErrConflict
// instead of silently overwriting a newer edit. An unknown id is ErrNotFound.
//
// It is also refused while a compose run holds the campaign's lease (live up
// to and including its deadline), so a proposal never races a manual edit.
// That refusal is a *LeaseError, an ErrConflict, and it is reported even for
// a stale version: no version would be accepted anyway.
//
// d.Brief, when set, replaces the brief, and only while Claude has not drafted
// from it: the check is part of the UPDATE, so a run cannot slip in between a
// caller's look and its write. Otherwise the whole edit is refused with
// ErrBriefLocked.
func (s *Store) UpdateDraft(ctx context.Context, id uuid.UUID, version int, d domain.Draft) (domain.Campaign, error) {
	now := s.clock.Now()
	c, err := scanCampaign(s.pool.QueryRow(ctx, `
		UPDATE campaigns
		   SET name = $3, rule = $4, rule_description = $5, sms_body = $6, email_subject = $7, email_body = $8,
		       audience = $9, language = $12, alt_copy = $13, brief = COALESCE($11::text, brief), version = version + 1, updated_at = $10
		 WHERE id = $1 AND status = 'draft' AND version = $2
		   AND (compose_lease_until IS NULL OR compose_lease_until < $10)
		   AND ($11::text IS NULL OR NOT EXISTS (SELECT 1 FROM composer_conversations WHERE campaign_id = $1))
		RETURNING `+campaignColumns,
		id, version, d.Name, d.Rule, nullable(d.RuleDescription), nullable(d.SMSBody), nullable(d.EmailSubject),
		nullable(d.EmailBody), d.Audience, now, d.Brief, nullable(d.Language), d.AltCopy))
	if errors.Is(err, pgx.ErrNoRows) {
		var composing bool
		if err := s.pool.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM campaigns WHERE id = $1 AND status = 'draft' AND compose_lease_until >= $2)`,
			id, now).Scan(&composing); err != nil {
			return domain.Campaign{}, fmt.Errorf("update draft %s: %w", id, err)
		}
		if composing {
			return domain.Campaign{}, fmt.Errorf("campaign %s is being composed by Claude: %w", id, &LeaseError{Reason: LeaseComposing})
		}
		if d.Brief != nil {
			// A draft at this very version with no run on it can be refused
			// for one more reason: the brief is locked.
			var locked bool
			if err := s.pool.QueryRow(ctx, `
				SELECT EXISTS (SELECT 1 FROM campaigns WHERE id = $1 AND status = 'draft' AND version = $2)
				   AND EXISTS (SELECT 1 FROM composer_conversations WHERE campaign_id = $1)`,
				id, version).Scan(&locked); err != nil {
				return domain.Campaign{}, fmt.Errorf("update draft %s: %w", id, err)
			}
			if locked {
				return domain.Campaign{}, fmt.Errorf("campaign %s: %w", id, ErrBriefLocked)
			}
		}
		return domain.Campaign{}, s.refusal(ctx, s.pool, id, fmt.Sprintf("not a draft at version %d", version))
	}
	if err != nil {
		return domain.Campaign{}, fmt.Errorf("update draft %s: %w", id, err)
	}
	return c, nil
}

// TransitionCampaign moves a campaign from one status to the next inside tx,
// applying patch. The UPDATE is guarded by the status the caller believes the
// campaign is in, so exactly one of several concurrent callers wins and the
// rest get ErrConflict. An edge the state machine does not have is
// ErrInvalidTransition, and an unknown id is ErrNotFound.
//
// Every transition bumps the version, so an editor holding the draft from
// before the transition is turned away even if it were allowed to edit.
//
// A change that takes effect also NOTIFYs CampaignEventsChannel in tx, so the
// live dashboard hears of it when, and only if, the transaction commits.
func (s *Store) TransitionCampaign(ctx context.Context, tx pgx.Tx, id uuid.UUID, from, to domain.CampaignStatus, patch domain.CampaignPatch) error {
	if !from.CanBecome(to) {
		return fmt.Errorf("campaign %s: %s -> %s: %w", id, from, to, ErrInvalidTransition)
	}
	tag, err := tx.Exec(ctx, `
		UPDATE campaigns
		   SET status = $3,
		       approved_by = COALESCE($4::text, approved_by),
		       approved_at = COALESCE($5::timestamptz, approved_at),
		       audience = COALESCE($6::jsonb, audience),
		       materialize_cursor = COALESCE($7::jsonb, materialize_cursor),
		       materialized_at = COALESCE($8::timestamptz, materialized_at),
		       completed_at = COALESCE($9::timestamptz, completed_at),
		       failure_reason = CASE WHEN $10::text IS NULL AND $12::boolean THEN NULL ELSE COALESCE($10::text, failure_reason) END,
		       version = version + 1,
		       updated_at = $11
		 WHERE id = $1 AND status = $2`,
		id, string(from), string(to), patch.ApprovedBy, patch.ApprovedAt, patch.Audience, rawOrNil(patch.MaterializeCursor),
		patch.MaterializedAt, patch.CompletedAt, patch.FailureReason, s.clock.Now(), patch.ClearFailureReason)
	if err != nil {
		return fmt.Errorf("transition campaign %s %s -> %s: %w", id, from, to, err)
	}
	if tag.RowsAffected() == 0 {
		return s.refusal(ctx, tx, id, fmt.Sprintf("not in status %s", from))
	}
	if _, err := tx.Exec(ctx, `SELECT pg_notify($1, $2)`, CampaignEventsChannel, id.String()); err != nil {
		return fmt.Errorf("notify campaign %s: %w", id, err)
	}
	return nil
}

// GetCampaignForUpdate returns the campaign with the given id and keeps its
// row locked until tx ends, or ErrNotFound. Whoever needs "read, decide, then
// write" on a campaign takes this lock first, so two concurrent deciders take
// turns and the second reads what the first wrote.
//
// The lock is FOR NO KEY UPDATE, not FOR UPDATE. Every message_attempts insert
// takes a key-share lock on its campaign row through the foreign key, and FOR
// UPDATE conflicts with it: the send path's bookkeeping would queue behind a
// materialise page for as long as that transaction runs. Nobody who takes this
// lock changes the campaign's key (the id), so the weaker lock loses nothing:
// it still conflicts with itself and with every UPDATE of the row, which is
// what the deciders need, and it lets the key-share lockers through.
func (s *Store) GetCampaignForUpdate(ctx context.Context, tx pgx.Tx, id uuid.UUID) (domain.Campaign, error) {
	c, err := scanCampaign(tx.QueryRow(ctx, `SELECT `+campaignColumns+` FROM campaigns WHERE id = $1 FOR NO KEY UPDATE`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Campaign{}, fmt.Errorf("campaign %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return domain.Campaign{}, fmt.Errorf("get campaign %s for update: %w", id, err)
	}
	return c, nil
}

// MergeMaterializeCursor adds the keys of patch, a JSON object, to the
// campaign's materialise cursor inside tx; a key that is already there is
// replaced as a whole. It applies only while the campaign is approving, which
// is the only time anything materialises: any other status is ErrConflict,
// and an unknown id is ErrNotFound.
//
// It does not bump the version. The version guards draft edits and marks
// status changes, and a page of progress is neither.
func (s *Store) MergeMaterializeCursor(ctx context.Context, tx pgx.Tx, id uuid.UUID, patch json.RawMessage) error {
	// || on anything but two objects would turn the cursor into an array or a
	// scalar, and every later merge would fail with it.
	var object map[string]json.RawMessage
	if err := json.Unmarshal(patch, &object); err != nil || object == nil {
		return fmt.Errorf("merge materialize cursor of campaign %s: the patch must be a JSON object", id)
	}
	tag, err := tx.Exec(ctx, `
		UPDATE campaigns
		   SET materialize_cursor = materialize_cursor || $2::jsonb, updated_at = $3
		 WHERE id = $1 AND status = 'approving'`,
		id, []byte(patch), s.clock.Now())
	if err != nil {
		return fmt.Errorf("merge materialize cursor of campaign %s: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return s.refusal(ctx, tx, id, "not approving")
	}
	return nil
}

// hasUnfinishedSQL asks whether any message of a campaign can still change:
// queued, sending and accepted are the three states that can, every other
// state is final (the same split the completion sweep uses). One probe per
// channel, each a point lookup in messages_campaign_channel_state, so the
// answer costs the same however many messages the campaign has.
const hasUnfinishedSQL = `
	SELECT EXISTS (SELECT 1 FROM messages WHERE campaign_id = $1 AND channel = 'sms'
	                  AND state IN ('queued', 'sending', 'accepted'))
	    OR EXISTS (SELECT 1 FROM messages WHERE campaign_id = $1 AND channel = 'email'
	                  AND state IN ('queued', 'sending', 'accepted'))`

// HasUnfinishedMessages reports whether any message of the campaign is still
// queued, sending or accepted. It reads inside tx, so it sees the rows that
// transaction has just inserted.
func (s *Store) HasUnfinishedMessages(ctx context.Context, tx pgx.Tx, id uuid.UUID) (bool, error) {
	var has bool
	if err := tx.QueryRow(ctx, hasUnfinishedSQL, id).Scan(&has); err != nil {
		return false, fmt.Errorf("check unfinished messages of campaign %s: %w", id, err)
	}
	return has, nil
}

// rawOrNil passes JSON to a jsonb parameter, or NULL when there is none.
func rawOrNil(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	return []byte(raw)
}

type queryRower interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// refusal explains a guarded UPDATE that changed no row: the campaign is
// missing, or it is there but in the wrong state. Both are the caller's to
// handle, and telling them apart lets an API answer 404 or 409.
func (s *Store) refusal(ctx context.Context, q queryRower, id uuid.UUID, what string) error {
	var status string
	var version int
	err := q.QueryRow(ctx, `SELECT status, version FROM campaigns WHERE id = $1`, id).Scan(&status, &version)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("campaign %s: %w", id, ErrNotFound)
	case err != nil:
		return fmt.Errorf("campaign %s: %w", id, err)
	case status == string(domain.StatusScheduled):
		return fmt.Errorf("campaign %s is %s at version %d, %s: %w", id, status, version, what, ErrScheduled)
	default:
		return fmt.Errorf("campaign %s is %s at version %d, %s: %w", id, status, version, what, ErrConflict)
	}
}
