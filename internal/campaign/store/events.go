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

// CampaignEventsChannel is the Postgres NOTIFY channel that says "this
// campaign changed"; the payload is the campaign id. The live-status hub
// LISTENs on it and reads the counts itself, so the payload carries no data
// that could go stale.
const CampaignEventsChannel = "campaign_events"

// DeliveryEvent is a provider service's report that a message reached a final
// status: the fields of messaging/contract.CallbackEvent after validation.
type DeliveryEvent struct {
	// EventID is the provider's id for this report. It is deterministic per
	// message and status, so a resend carries the same one.
	EventID, ProviderMessageID, ErrorCode string
	MessageID                             uuid.UUID
	Channel                               domain.Channel
	// Status is StateDelivered or StateUndelivered.
	Status domain.MessageState
	// OccurredAt is when the provider says the message reached Status.
	OccurredAt time.Time
}

// ApplyResult says what ApplyDeliveryEvent did with an event.
type ApplyResult string

// The four answers. All of them are final: none is helped by a retry, so the
// receiver acknowledges each of them.
const (
	// ResultApplied means the message moved to the reported status.
	ResultApplied ApplyResult = "applied"
	// ResultDuplicate means this event was applied or recorded before.
	ResultDuplicate ApplyResult = "duplicate"
	// ResultStale means the message had already finished, so the report was
	// recorded and changed nothing.
	ResultStale ApplyResult = "stale"
	// ResultIgnored means we hold no such message (or not on that channel),
	// so there was nothing to apply the event to; it is not stored.
	ResultIgnored ApplyResult = "ignored"
)

// Outcomes stored in delivery_events.outcome. Only these two are rows:
// duplicate and ignored are answers, never records.
const (
	outcomeApplied = "applied"
	outcomeStale   = "stale"
)

// errAbandon makes InTx roll back without ApplyDeliveryEvent reporting a
// failure: the transaction ended as intended, just not by committing.
var errAbandon = errors.New("abandon transaction")

// applyDeliverySQL is the guarded UPDATE of a delivery report. state =
// ANY($8) is the same forward-only guard TransitionMessage uses, built from
// domain.AllowedFrom, so a finished message can never be touched. The
// provider id and error code only overwrite with a value: an empty one would
// otherwise wipe what the worker recorded at acceptance.
const applyDeliverySQL = `
	UPDATE messages
	   SET state = $3::text,
	       provider_message_id = COALESCE($4::text, provider_message_id),
	       error_code = COALESCE($5::text, error_code),
	       finished_at = $6::timestamptz,
	       updated_at = $7::timestamptz
	 WHERE id = $1 AND channel = $2 AND state = ANY($8::text[])
	RETURNING campaign_id`

// ApplyDeliveryEvent applies a provider's delivery report to the message it
// is about, exactly once, and tells the live dashboard.
//
// Everything happens in one transaction: the guarded move of the message, the
// record of the event, and, when the message moved, a NOTIFY on
// CampaignEventsChannel (delivered only if the transaction commits).
//
// The message moves first so the event's outcome is known when it is stored.
// If the event turns out to be one we already hold (the primary key says so),
// the whole transaction is rolled back, so a duplicate can never repeat the
// effects of the first step, even when two copies arrive at the same moment:
// the second one waits on the first's row lock, then finds the message
// finished and the event stored.
//
// An event about a message we do not have, or have on another channel, is
// ignored and not stored: an authenticated report for something unknown
// cannot be fixed by sending it again.
//
// A database failure is an error; every other outcome is a result.
func (s *Store) ApplyDeliveryEvent(ctx context.Context, ev DeliveryEvent) (ApplyResult, error) {
	if ev.Status != domain.StateDelivered && ev.Status != domain.StateUndelivered {
		return "", fmt.Errorf("apply delivery event %s: status %q is not a delivery status", ev.EventID, ev.Status)
	}
	if !ev.Channel.Valid() {
		return "", fmt.Errorf("apply delivery event %s: unknown channel %q", ev.EventID, ev.Channel)
	}

	var result ApplyResult
	err := s.InTx(ctx, func(tx pgx.Tx) error {
		var err error
		result, err = s.applyDeliveryEvent(ctx, tx, ev)
		if err != nil {
			return err
		}
		if result == ResultDuplicate || result == ResultIgnored {
			return errAbandon
		}
		return nil
	})
	if err != nil && !errors.Is(err, errAbandon) {
		return "", fmt.Errorf("apply delivery event %s: %w", ev.EventID, err)
	}
	return result, nil
}

func (s *Store) applyDeliveryEvent(ctx context.Context, tx pgx.Tx, ev DeliveryEvent) (ApplyResult, error) {
	now := s.clock.Now()
	// A delivery report is good news; an error code on one is noise.
	var errorCode any
	if ev.Status == domain.StateUndelivered {
		errorCode = nullable(ev.ErrorCode)
	}

	allowed := domain.AllowedFrom(ev.Status, domain.ActorCallback)
	from := make([]string, len(allowed))
	for i, st := range allowed {
		from[i] = string(st)
	}
	var campaignID uuid.UUID
	moved := true
	err := tx.QueryRow(ctx, applyDeliverySQL,
		ev.MessageID, string(ev.Channel), string(ev.Status), nullable(ev.ProviderMessageID), errorCode,
		ev.OccurredAt, now, from).Scan(&campaignID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		moved = false
	case err != nil:
		return "", fmt.Errorf("move message %s: %w", ev.MessageID, err)
	}

	outcome := outcomeApplied
	if !moved {
		// The guard refused. Either the message is not ours to move, or it
		// has already finished.
		var held bool
		err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM messages WHERE id = $1 AND channel = $2)`,
			ev.MessageID, string(ev.Channel)).Scan(&held)
		if err != nil {
			return "", fmt.Errorf("look up message %s: %w", ev.MessageID, err)
		}
		if !held {
			return ResultIgnored, nil
		}
		outcome = outcomeStale
	}

	tag, err := tx.Exec(ctx, `
		INSERT INTO delivery_events (event_id, message_id, channel, status, provider_message_id, error_code,
			occurred_at, received_at, outcome)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (event_id) DO NOTHING`,
		ev.EventID, ev.MessageID, string(ev.Channel), string(ev.Status), ev.ProviderMessageID, errorCode,
		ev.OccurredAt, now, outcome)
	if err != nil {
		return "", fmt.Errorf("record event: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ResultDuplicate, nil
	}
	if !moved {
		return ResultStale, nil
	}

	if _, err := tx.Exec(ctx, `SELECT pg_notify($1, $2)`, CampaignEventsChannel, campaignID.String()); err != nil {
		return "", fmt.Errorf("notify campaign %s: %w", campaignID, err)
	}
	return ResultApplied, nil
}

// completeFinishedSQL is the whole sweep as one statement, so it either
// completes campaigns and notifies about them or does neither.
//
// A message in queued, sending or accepted can still change; every other
// state is final, so a campaign with none of the three is finished. The two
// NOT EXISTS name a channel each so that each probe is a point lookup in
// messages_campaign_channel_state (campaign_id, channel, state) however many
// messages the campaign has. status = 'sending' is the guard: only a
// campaign that is sending can complete, and of two sweeps racing on one
// campaign the second finds it already completed and skips it.
const completeFinishedSQL = `
	WITH done AS (
		UPDATE campaigns c
		   SET status = 'completed', completed_at = $1::timestamptz, version = version + 1, updated_at = $1::timestamptz
		 WHERE c.status = 'sending'
		   AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.campaign_id = c.id AND m.channel = 'sms'
		                      AND m.state IN ('queued', 'sending', 'accepted'))
		   AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.campaign_id = c.id AND m.channel = 'email'
		                      AND m.state IN ('queued', 'sending', 'accepted'))
		RETURNING c.id)
	SELECT id, pg_notify($2, id::text)::text FROM done`

// CompleteFinishedCampaigns marks every sending campaign none of whose
// messages can still change as completed, notifies CampaignEventsChannel about
// each, and returns their ids. It is safe to run any number of times and from
// several processes at once: a campaign completes once.
//
// A sending campaign has all its messages (materialisation ends before it
// starts sending), so one with no messages at all has nothing left to do and
// completes too.
func (s *Store) CompleteFinishedCampaigns(ctx context.Context) ([]uuid.UUID, error) {
	rows, err := s.pool.Query(ctx, completeFinishedSQL, s.clock.Now(), CampaignEventsChannel)
	if err != nil {
		return nil, fmt.Errorf("complete finished campaigns: %w", err)
	}
	ids, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (uuid.UUID, error) {
		var id uuid.UUID
		var notified string // pg_notify returns void; the column only forces the call
		err := row.Scan(&id, &notified)
		return id, err
	})
	if err != nil {
		return nil, fmt.Errorf("complete finished campaigns: %w", err)
	}
	return ids, nil
}
