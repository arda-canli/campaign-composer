package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
)

// Schedule is what signing a draft off for a later send writes.
type Schedule struct {
	ApprovedBy string
	ApprovedAt time.Time
	// Audience is the count at scheduling: an estimate, replaced by a fresh
	// count when the campaign starts.
	Audience domain.Audience
	SendAt   time.Time
	// ScheduleID is new for every scheduling.
	ScheduleID uuid.UUID
}

// ScheduleCampaign moves the draft at version to scheduled inside tx. Like
// every transition it is one guarded UPDATE, so exactly one of several
// concurrent callers wins; a campaign that is not that draft is ErrConflict
// (ErrScheduled when it already is scheduled) and an unknown id ErrNotFound.
//
// It also clears the compose run's id and deadline. A run whose lease merely
// lapsed still holds its id, and would otherwise be able to write its proposal
// into the draft after an unschedule (FinishComposeRun's guard is that id).
// A failure reason left by an earlier schedule is cleared too: it described
// the attempt that is now being replaced.
func (s *Store) ScheduleCampaign(ctx context.Context, tx pgx.Tx, id uuid.UUID, version int, sc Schedule) error {
	tag, err := tx.Exec(ctx, `
		UPDATE campaigns
		   SET status = 'scheduled', approved_by = $3, approved_at = $4, audience = $5, scheduled_audience = $5, send_at = $6, schedule_id = $7,
		       failure_reason = NULL, compose_run_id = NULL, compose_lease_until = NULL,
		       version = version + 1, updated_at = $8
		 WHERE id = $1 AND status = 'draft' AND version = $2`,
		id, version, sc.ApprovedBy, sc.ApprovedAt, sc.Audience, sc.SendAt, sc.ScheduleID, s.clock.Now())
	if err != nil {
		return fmt.Errorf("schedule campaign %s: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return s.refusal(ctx, tx, id, fmt.Sprintf("not a draft at version %d", version))
	}
	return s.notify(ctx, tx, id)
}

// Unschedule takes a scheduled campaign back to an unapproved draft. It is its
// own guarded UPDATE, status and version in the WHERE, so it races a promotion
// on the row lock and exactly one wins: whoever commits first changes the
// status or the version, and the other finds no row. It is not a
// TransitionCampaign because the transition's patch cannot null a column.
//
// The send time, the schedule id and the approval are cleared: the jobs that
// still carry the id find no campaign to match and cancel themselves when they
// fire. Not scheduled at that version is ErrConflict; an unknown id
// ErrNotFound.
func (s *Store) Unschedule(ctx context.Context, id uuid.UUID, version int) (domain.Campaign, error) {
	var c domain.Campaign
	err := s.InTx(ctx, func(tx pgx.Tx) error {
		got, err := scanCampaign(tx.QueryRow(ctx, `
			UPDATE campaigns
			   SET status = 'draft', send_at = NULL, schedule_id = NULL, approved_by = NULL, approved_at = NULL,
			       scheduled_audience = NULL, version = version + 1, updated_at = $3
			 WHERE id = $1 AND status = 'scheduled' AND version = $2
			RETURNING `+campaignColumns, id, version, s.clock.Now()))
		if errors.Is(err, pgx.ErrNoRows) {
			// Not s.refusal: a scheduled campaign at another version is a stale
			// request, not an "unschedule it first" one.
			var status string
			var current int
			switch err := tx.QueryRow(ctx, `SELECT status, version FROM campaigns WHERE id = $1`, id).Scan(&status, &current); {
			case errors.Is(err, pgx.ErrNoRows):
				return fmt.Errorf("campaign %s: %w", id, ErrNotFound)
			case err != nil:
				return fmt.Errorf("unschedule campaign %s: %w", id, err)
			}
			return fmt.Errorf("campaign %s is %s at version %d, not scheduled at version %d: %w", id, status, current, version, ErrConflict)
		}
		if err != nil {
			return fmt.Errorf("unschedule campaign %s: %w", id, err)
		}
		c = got
		return s.notify(ctx, tx, id)
	})
	if err != nil {
		return domain.Campaign{}, err
	}
	return c, nil
}

// RevertSchedule sends a scheduled campaign back to a draft with a reason,
// inside tx: the schedule could not start (an empty audience, a CRM that did
// not answer), and the marketer keeps the work and can schedule again. It
// applies only to the scheduling scheduleID names; anything else is
// ErrConflict, so a stale job cannot revert a newer schedule.
func (s *Store) RevertSchedule(ctx context.Context, tx pgx.Tx, id, scheduleID uuid.UUID, reason string) error {
	tag, err := tx.Exec(ctx, `
		UPDATE campaigns
		   SET status = 'draft', send_at = NULL, schedule_id = NULL, approved_by = NULL, approved_at = NULL,
		       scheduled_audience = NULL, failure_reason = $3, version = version + 1, updated_at = $4
		 WHERE id = $1 AND status = 'scheduled' AND schedule_id = $2`,
		id, scheduleID, reason, s.clock.Now())
	if err != nil {
		return fmt.Errorf("revert schedule of campaign %s: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return s.refusal(ctx, tx, id, "not scheduled under that schedule")
	}
	return s.notify(ctx, tx, id)
}

func (s *Store) notify(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	if _, err := tx.Exec(ctx, `SELECT pg_notify($1, $2)`, CampaignEventsChannel, id.String()); err != nil {
		return fmt.Errorf("notify campaign %s: %w", id, err)
	}
	return nil
}
