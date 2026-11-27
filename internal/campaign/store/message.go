package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
)

const messageColumns = `id, campaign_id, customer_id, channel, address, vars, language, state, attempts,
	provider_message_id, error_code, error_detail, queued_at, accepted_at, finished_at, updated_at`

// InsertMessages inserts msgs inside tx in one statement (arrays unnested
// server-side), so a page of 1,000 recipients costs one round trip. A message
// whose id already exists is left untouched, which makes re-running a page
// harmless: the returned ids are only those actually inserted, in no
// particular order, and they are what the caller enqueues send jobs for.
//
// Each message's id must be MessageID(campaign, customer, channel). Checking it
// here, where every message enters the system, keeps the exactly-once
// guarantee (S2) from depending on every caller remembering to derive it.
// QueuedAt defaults to now; updated_at is always now.
func (s *Store) InsertMessages(ctx context.Context, tx pgx.Tx, msgs []domain.Message) ([]uuid.UUID, error) {
	if len(msgs) == 0 {
		return nil, nil
	}
	now := s.clock.Now()
	cols, err := newColumns(msgs, now)
	if err != nil {
		return nil, fmt.Errorf("insert messages: %w", err)
	}

	rows, err := tx.Query(ctx, `
		INSERT INTO messages (id, campaign_id, customer_id, channel, address, vars, language, state,
			error_code, error_detail, queued_at, finished_at, updated_at)
		SELECT id, campaign_id, customer_id, channel, address, vars::jsonb, language, state,
			error_code, error_detail, queued_at, finished_at, $13::timestamptz
		  FROM unnest($1::uuid[], $2::uuid[], $3::uuid[], $4::text[], $5::text[], $6::text[], $7::text[], $8::text[],
			$9::text[], $10::text[], $11::timestamptz[], $12::timestamptz[])
		    AS t(id, campaign_id, customer_id, channel, address, vars, language, state,
			error_code, error_detail, queued_at, finished_at)
		ON CONFLICT (id) DO NOTHING
		RETURNING id`,
		cols.ids, cols.campaigns, cols.customers, cols.channels, cols.addresses, cols.vars, cols.languages, cols.states,
		cols.errorCodes, cols.errorDetails, cols.queuedAts, cols.finishedAts, now)
	if err != nil {
		return nil, fmt.Errorf("insert messages: %w", err)
	}
	inserted, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, fmt.Errorf("insert messages: %w", err)
	}
	return inserted, nil
}

// columns lays a page of messages out as one array per column, the shape
// unnest takes. Vars travel as JSON text and are cast to jsonb in SQL.
type columns struct {
	ids, campaigns, customers           []uuid.UUID
	channels, addresses, vars, states   []string
	languages, errorCodes, errorDetails []*string
	queuedAts                           []time.Time
	finishedAts                         []*time.Time
}

func newColumns(msgs []domain.Message, now time.Time) (columns, error) {
	var c columns
	for i, m := range msgs {
		if want := domain.MessageID(m.CampaignID, m.CustomerID, m.Channel); m.ID != want {
			return columns{}, fmt.Errorf("message %d has id %s, want MessageID(campaign, customer, channel) = %s", i, m.ID, want)
		}
		vars := m.Vars
		if vars == nil {
			vars = map[string]string{}
		}
		encoded, err := json.Marshal(vars)
		if err != nil {
			return columns{}, fmt.Errorf("encode vars of message %d: %w", i, err)
		}
		queuedAt := m.QueuedAt
		if queuedAt.IsZero() {
			queuedAt = now
		}
		c.ids, c.campaigns, c.customers = append(c.ids, m.ID), append(c.campaigns, m.CampaignID), append(c.customers, m.CustomerID)
		c.channels, c.addresses = append(c.channels, string(m.Channel)), append(c.addresses, m.Address)
		c.vars, c.states = append(c.vars, string(encoded)), append(c.states, string(m.State))
		c.languages, c.errorCodes = append(c.languages, textPtr(m.Language)), append(c.errorCodes, textPtr(m.ErrorCode))
		c.errorDetails = append(c.errorDetails, textPtr(m.ErrorDetail))
		c.queuedAts, c.finishedAts = append(c.queuedAts, queuedAt), append(c.finishedAts, m.FinishedAt)
	}
	return c, nil
}

// textPtr maps "" to SQL NULL.
func textPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// GetMessage returns the message with the given id, or ErrNotFound.
func (s *Store) GetMessage(ctx context.Context, id uuid.UUID) (domain.Message, error) {
	var (
		m                                                   domain.Message
		channel, state                                      string
		language, providerMessageID, errorCode, errorDetail *string
	)
	err := s.pool.QueryRow(ctx, `SELECT `+messageColumns+` FROM messages WHERE id = $1`, id).Scan(
		&m.ID, &m.CampaignID, &m.CustomerID, &channel, &m.Address, &m.Vars, &language, &state, &m.Attempts,
		&providerMessageID, &errorCode, &errorDetail, &m.QueuedAt, &m.AcceptedAt, &m.FinishedAt, &m.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Message{}, fmt.Errorf("message %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return domain.Message{}, fmt.Errorf("get message %s: %w", id, err)
	}
	m.Channel, m.State = domain.Channel(channel), domain.MessageState(state)
	m.Language, m.ProviderMessageID, m.ErrorCode, m.ErrorDetail = orEmpty(language), orEmpty(providerMessageID), orEmpty(errorCode), orEmpty(errorDetail)
	m.QueuedAt, m.UpdatedAt = utc(m.QueuedAt), utc(m.UpdatedAt)
	m.AcceptedAt, m.FinishedAt = utcPtr(m.AcceptedAt), utcPtr(m.FinishedAt)
	return m, nil
}

// transitionMessageSQL is one statement that both applies the transition and
// reports what happened. state = ANY($10) is the forward-only guard: the
// caller passes domain.AllowedFrom(to, actor), so the database enforces the
// same table as domain.CanTransition. Under READ COMMITTED a competing update
// makes Postgres re-check that guard against the newest row, so of a callback
// and a worker racing on one message, each sees the other's result.
//
// target tells "no such message" from "guard refused" (the final SELECT returns
// (found, updated)) and carries the campaign and channel an attempt row needs.
//
// att records the provider call the transition settles (D-020) in this same
// statement, so the attempt and the state change commit or roll back together
// with no transaction to open: a statement is atomic, and the send path keeps
// its one round trip. It is inserted whether or not the guard let the state
// change through, because the call happened either way, and ON CONFLICT makes
// a job that River hands out again after a crash write it once. A data-modifying
// CTE runs to completion although nothing reads it. With no attempt ($12 is
// NULL) it inserts nothing; for an unknown message, target is empty and so is
// the insert.
//
// accepted_at and finished_at take the patch's value first, then the stored
// one, and only then the transition time, so a no-op repeat never overwrites
// an earlier timestamp.
const transitionMessageSQL = `
	WITH target AS (SELECT campaign_id, channel FROM messages WHERE id = $1),
	att AS (
		INSERT INTO message_attempts (campaign_id, message_id, channel, attempt, outcome, http_status, error_code, started_at, duration_ms)
		SELECT campaign_id, $1, channel, $12::int, $13::text, $14::int, $15::text, $16::timestamptz, $17::int
		  FROM target
		 WHERE $12::int IS NOT NULL
		ON CONFLICT (message_id, attempt) DO NOTHING
		RETURNING 1),
	upd AS (
		UPDATE messages
		   SET state = $2::text,
		       attempts = attempts + $3::int,
		       provider_message_id = COALESCE($4::text, provider_message_id),
		       error_code = COALESCE($5::text, error_code),
		       error_detail = COALESCE($6::text, error_detail),
		       accepted_at = COALESCE($7::timestamptz, accepted_at, CASE WHEN $2::text = 'accepted' THEN $9::timestamptz END),
		       finished_at = COALESCE($8::timestamptz, finished_at, CASE WHEN $11::bool THEN $9::timestamptz END),
		       updated_at = $9::timestamptz
		 WHERE id = $1 AND state = ANY($10::text[])
		RETURNING 1)
	SELECT (SELECT count(*) FROM target), (SELECT count(*) FROM upd)`

// TransitionMessage moves a message to a new state if, and only if, the state
// machine lets by do it from the message's current state, and records patch
// with it. changed is false, with no error, when the guard refuses: a late
// worker response after a delivery report, a repeated callback, anything
// aimed at a message that already finished. The patch is ignored then.
//
// A transition to accepted stamps accepted_at, and to a terminal state stamps
// finished_at, unless the patch carries its own. An unknown id is ErrNotFound
// rather than a quiet false, so a worker cannot mistake a missing message for
// one that is already past sending, and an unknown actor is an error rather
// than a refusal for the same reason.
//
// patch.Attempt, when set, is recorded with the transition and also when the
// guard refuses it (see transitionMessageSQL). An attempt the database would
// refuse is an error and applies nothing.
func (s *Store) TransitionMessage(ctx context.Context, id uuid.UUID, to domain.MessageState, by domain.Actor, patch domain.MessagePatch) (changed bool, err error) {
	if !by.Valid() {
		return false, fmt.Errorf("transition message %s to %s: unknown actor %d", id, to, by)
	}
	allowed := domain.AllowedFrom(to, by)
	from := make([]string, len(allowed))
	for i, st := range allowed {
		from[i] = string(st)
	}
	attempts := 0
	if patch.IncrementAttempts {
		attempts = 1
	}
	if patch.Attempt != nil {
		if err := validateAttempt(patch.Attempt); err != nil {
			return false, fmt.Errorf("transition message %s to %s: %w", id, to, err)
		}
	}
	att := newAttemptArgs(patch.Attempt)

	var found, updated int64
	err = s.pool.QueryRow(ctx, transitionMessageSQL,
		id, string(to), attempts, patch.ProviderMessageID, patch.ErrorCode, patch.ErrorDetail,
		patch.AcceptedAt, patch.FinishedAt, s.clock.Now(), from, to.Terminal(),
		att.number, att.outcome, att.httpStatus, att.errorCode, att.startedAt, att.durationMS).Scan(&found, &updated)
	if err != nil {
		return false, fmt.Errorf("transition message %s to %s: %w", id, to, err)
	}
	if found == 0 {
		return false, fmt.Errorf("message %s: %w", id, ErrNotFound)
	}
	return updated == 1, nil
}

// countsQuery is the live-status query. It reads only columns of
// messages_campaign_channel_state, so it can be answered from that index
// alone.
const countsQuery = `SELECT channel, state, count(*) FROM messages WHERE campaign_id = $1 GROUP BY channel, state`

// CountsByState returns how many of a campaign's messages are in each state,
// per channel. Every channel and state is present, zero when empty.
func (s *Store) CountsByState(ctx context.Context, campaignID uuid.UUID) (domain.Counts, error) {
	rows, err := s.pool.Query(ctx, countsQuery, campaignID)
	if err != nil {
		return nil, fmt.Errorf("count messages of campaign %s: %w", campaignID, err)
	}
	defer rows.Close()

	counts := domain.NewCounts()
	for rows.Next() {
		var channel, state string
		var n int
		if err := rows.Scan(&channel, &state, &n); err != nil {
			return nil, fmt.Errorf("count messages of campaign %s: %w", campaignID, err)
		}
		counts[domain.Channel(channel)][domain.MessageState(state)] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("count messages of campaign %s: %w", campaignID, err)
	}
	return counts, nil
}

// failQueuedSQL fails the messages of campaign $1 that have not started. The
// guard is the message state machine's own edge, queued to failed (the
// worker's), written as a bulk statement: under READ COMMITTED a message the
// worker has just moved to sending is re-checked against its new state when
// the update reaches it, so the two cannot both win.
const failQueuedSQL = `
	UPDATE messages
	   SET state = 'failed', error_code = $2, finished_at = $3, updated_at = $3
	 WHERE campaign_id = $1 AND state = 'queued'`

// FailQueuedMessages fails, inside tx, every message of the campaign that is
// still queued, recording code as the reason, and returns how many it failed.
// It is what makes a campaign that failed stop sending: the send worker skips
// a message that is no longer queued.
//
// Messages already sending or accepted cannot be recalled, the provider has
// them or may by now, so they are left alone and finish normally; so are the
// ones that have finished. Rows of other campaigns are never touched.
func (s *Store) FailQueuedMessages(ctx context.Context, tx pgx.Tx, campaignID uuid.UUID, code string) (int64, error) {
	if code == "" {
		return 0, fmt.Errorf("fail queued messages of campaign %s: an error code is required", campaignID)
	}
	tag, err := tx.Exec(ctx, failQueuedSQL, campaignID, code, s.clock.Now())
	if err != nil {
		return 0, fmt.Errorf("fail queued messages of campaign %s: %w", campaignID, err)
	}
	return tag.RowsAffected(), nil
}
