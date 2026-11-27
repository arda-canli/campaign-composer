package provider

import (
	"context"
	"fmt"
	"time"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
)

// Advance implements TransitionStore. It is one statement: the CTE picks the
// due rows and locks them with SKIP LOCKED, so concurrent advancers (other
// replicas, or the next tick overlapping a slow one) each get different rows,
// and the UPDATE applies the plan to exactly those rows. The queue of
// callbacks needs no separate write: the callback_* columns of the same row
// are set here.
//
// planned_status IS NOT NULL keeps a row with no plan (one stored before the
// lifecycle existed) from failing the whole batch on the NOT NULL status
// column.
func (s *PostgresStore) Advance(ctx context.Context, channel contract.Channel, now time.Time, limit int) ([]Transition, error) {
	const advance = `
		WITH due AS (
			SELECT id, next_transition_at
			FROM provider_messages
			WHERE channel = $1
			  AND status = 'accepted'
			  AND planned_status IS NOT NULL
			  AND next_transition_at <= $2
			ORDER BY next_transition_at
			LIMIT $3
			FOR UPDATE SKIP LOCKED
		)
		UPDATE provider_messages AS m
		SET status = m.planned_status,
		    error_code = m.planned_error_code,
		    next_transition_at = NULL,
		    updated_at = $2,
		    callback_state = 'pending',
		    callback_due_at = $2,
		    callback_attempts = 0
		FROM due
		WHERE m.id = due.id
		RETURNING m.id, m.status, due.next_transition_at`

	rows, err := s.db.Query(ctx, advance, string(channel), now, limit)
	if err != nil {
		return nil, fmt.Errorf("advance messages: %w", err)
	}
	defer rows.Close()

	var moved []Transition
	for rows.Next() {
		var (
			t   Transition
			due time.Time
		)
		if err := rows.Scan(&t.ID, &t.Status, &due); err != nil {
			return nil, fmt.Errorf("scan advanced message: %w", err)
		}
		t.Lag = now.Sub(due)
		moved = append(moved, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("advance messages: %w", err)
	}
	return moved, nil
}

// ClaimCallbacks implements CallbackStore. Like Advance it is one statement
// with SKIP LOCKED. Claiming sets the lease (callback_due_at moves to
// leaseUntil), so no transaction stays open across the HTTP post, and a
// claimer that dies leaves a row that becomes due again when the lease ends:
// "pending" and "in_flight with an expired lease" are claimed alike.
func (s *PostgresStore) ClaimCallbacks(ctx context.Context, channel contract.Channel, now, leaseUntil time.Time, limit int) ([]Callback, error) {
	const claim = `
		WITH due AS (
			SELECT id
			FROM provider_messages
			WHERE channel = $1
			  AND callback_state IN ('pending', 'in_flight')
			  AND callback_due_at <= $2
			ORDER BY callback_due_at
			LIMIT $3
			FOR UPDATE SKIP LOCKED
		)
		UPDATE provider_messages AS m
		SET callback_state = 'in_flight',
		    callback_due_at = $4
		FROM due
		WHERE m.id = due.id
		RETURNING m.id, m.channel, m.idempotency_key, m.status, m.error_code, m.updated_at, m.callback_attempts`

	rows, err := s.db.Query(ctx, claim, string(channel), now, limit, leaseUntil)
	if err != nil {
		return nil, fmt.Errorf("claim callbacks: %w", err)
	}
	defer rows.Close()

	var claimed []Callback
	for rows.Next() {
		var (
			cb      Callback
			ch      string
			errCode *string
		)
		if err := rows.Scan(&cb.ID, &ch, &cb.IdempotencyKey, &cb.Status, &errCode, &cb.UpdatedAt, &cb.Attempts); err != nil {
			return nil, fmt.Errorf("scan claimed callback: %w", err)
		}
		cb.Channel = contract.Channel(ch)
		if errCode != nil {
			cb.ErrorCode = *errCode
		}
		cb.UpdatedAt = cb.UpdatedAt.UTC()
		claimed = append(claimed, cb)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("claim callbacks: %w", err)
	}
	return claimed, nil
}

// SettleCallback implements CallbackStore. The in_flight guard means a
// dispatcher that was too slow cannot overwrite what another one has since
// recorded. An empty LastError keeps the previous value, so a callback that
// finally got through still shows what it had failed with.
func (s *PostgresStore) SettleCallback(ctx context.Context, id string, st Settlement) (bool, error) {
	tag, err := s.db.Exec(ctx, `
		UPDATE provider_messages
		SET callback_state = $2,
		    callback_attempts = $3,
		    callback_due_at = $4,
		    callback_last_error = COALESCE($5, callback_last_error)
		WHERE id = $1 AND callback_state = 'in_flight'`,
		id, string(st.State), st.Attempts, nullableTime(st.DueAt), nullable(st.LastError))
	if err != nil {
		return false, fmt.Errorf("settle callback %s: %w", id, err)
	}
	return tag.RowsAffected() == 1, nil
}

// CountCallbackBacklog implements CallbackStore.
func (s *PostgresStore) CountCallbackBacklog(ctx context.Context, channel contract.Channel) (int, error) {
	var n int
	err := s.db.QueryRow(ctx,
		`SELECT count(*) FROM provider_messages WHERE channel = $1 AND callback_state IN ('pending', 'in_flight')`,
		string(channel)).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count callback backlog: %w", err)
	}
	return n, nil
}
