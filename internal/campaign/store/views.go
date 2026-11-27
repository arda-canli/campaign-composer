package store

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
)

// MaxMessageListLimit caps one page of ListMessages, so one request cannot
// read a campaign's messages in one go.
const MaxMessageListLimit = 1000

// totalsSQL counts the messages of several campaigns in one statement. It
// reads only columns of messages_campaign_channel_state, like the single
// campaign's countsQuery, so the index can answer it without touching the
// table.
const totalsSQL = `
	SELECT campaign_id, channel, state, count(*)
	  FROM messages
	 WHERE campaign_id = ANY($1::uuid[])
	 GROUP BY campaign_id, channel, state`

// TotalsForCampaigns returns the message counts of each of the given
// campaigns, per channel and state, in one query: the campaign list shows a
// total per campaign, and one query per row would grow with the page. Every
// requested campaign is present with every channel and state, zero when it has
// no messages; campaigns that were not asked about never appear.
func (s *Store) TotalsForCampaigns(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]domain.Counts, error) {
	out := make(map[uuid.UUID]domain.Counts, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	for _, id := range ids {
		out[id] = domain.NewCounts()
	}
	rows, err := s.pool.Query(ctx, totalsSQL, ids)
	if err != nil {
		return nil, fmt.Errorf("count messages of %d campaigns: %w", len(ids), err)
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var channel, state string
		var n int
		if err := rows.Scan(&id, &channel, &state, &n); err != nil {
			return nil, fmt.Errorf("count messages of %d campaigns: %w", len(ids), err)
		}
		out[id][domain.Channel(channel)][domain.MessageState(state)] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("count messages of %d campaigns: %w", len(ids), err)
	}
	return out, nil
}

// listMessagesQuery builds the statement of ListMessages with only the
// predicates that were asked for. One statement with every predicate optional
// (each written as "unset OR condition") would let the planner settle on a
// generic plan that suits none of the shapes, and each must stay a short index
// walk.
func listMessagesQuery(campaignID uuid.UUID, channel domain.Channel, state domain.MessageState, limit int, before *uuid.UUID) (string, []any) {
	query := `SELECT ` + messageColumns + ` FROM messages WHERE campaign_id = $1`
	args := []any{campaignID}
	add := func(predicate string, arg any) {
		args = append(args, arg)
		query += fmt.Sprintf(" AND "+predicate, len(args))
	}
	if channel != "" {
		add("channel = $%d", string(channel))
	}
	if state != "" {
		add("state = $%d", string(state))
	}
	if before != nil {
		add("id < $%d", *before)
	}
	args = append(args, limit)
	query += fmt.Sprintf(" ORDER BY id DESC LIMIT $%d", len(args))
	return query, args
}

// ListMessages returns up to limit messages of a campaign, highest id first,
// optionally only those on one channel and/or in one state (empty means any).
// Pass the last id of the previous page as before for the next one: a keyset on
// (campaign_id, id), so a deep page costs the same as the first.
//
// Message ids are hashes (see MessageID), so this order is stable but says
// nothing about time. A limit outside 1..MaxMessageListLimit becomes
// DefaultListLimit or MaxMessageListLimit.
func (s *Store) ListMessages(ctx context.Context, campaignID uuid.UUID, channel domain.Channel, state domain.MessageState, limit int, before *uuid.UUID) ([]domain.Message, error) {
	switch {
	case limit <= 0:
		limit = DefaultListLimit
	case limit > MaxMessageListLimit:
		limit = MaxMessageListLimit
	}
	query, args := listMessagesQuery(campaignID, channel, state, limit, before)
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list messages of campaign %s: %w", campaignID, err)
	}
	out, err := pgx.CollectRows(rows, scanMessageRow)
	if err != nil {
		return nil, fmt.Errorf("list messages of campaign %s: %w", campaignID, err)
	}
	return out, nil
}

// scanMessageRow reads one row of messageColumns the way GetMessage does:
// absent text is "" and times are UTC.
func scanMessageRow(row pgx.CollectableRow) (domain.Message, error) {
	var (
		m                                                   domain.Message
		channel, state                                      string
		language, providerMessageID, errorCode, errorDetail *string
	)
	err := row.Scan(&m.ID, &m.CampaignID, &m.CustomerID, &channel, &m.Address, &m.Vars, &language, &state, &m.Attempts,
		&providerMessageID, &errorCode, &errorDetail, &m.QueuedAt, &m.AcceptedAt, &m.FinishedAt, &m.UpdatedAt)
	if err != nil {
		return domain.Message{}, err
	}
	m.Channel, m.State = domain.Channel(channel), domain.MessageState(state)
	m.Language, m.ProviderMessageID, m.ErrorCode, m.ErrorDetail = orEmpty(language), orEmpty(providerMessageID), orEmpty(errorCode), orEmpty(errorDetail)
	m.QueuedAt, m.UpdatedAt = utc(m.QueuedAt), utc(m.UpdatedAt)
	m.AcceptedAt, m.FinishedAt = utcPtr(m.AcceptedAt), utcPtr(m.FinishedAt)
	return m, nil
}

// DeliveryEventRecord is a delivery report as stored: what a message's detail
// shows of it.
type DeliveryEventRecord struct {
	EventID string
	// Status is what the provider reported: delivered or undelivered.
	Status domain.MessageState
	// Outcome is applied (the report moved the message) or stale (it arrived
	// after the message had already finished).
	Outcome    string
	OccurredAt time.Time
	ReceivedAt time.Time
}

// deliveryEventsForSQL is oldest first by when the provider says it happened;
// the later columns only make the order total, so equal moments come out the
// same way every time.
const deliveryEventsForSQL = `
	SELECT event_id, status, outcome, occurred_at, received_at
	  FROM delivery_events
	 WHERE message_id = $1
	 ORDER BY occurred_at, received_at, event_id`

// DeliveryEventsFor returns the delivery reports stored for a message, oldest
// first by when they happened. A message with none, or an unknown one, has an
// empty list: the callers look the message up themselves.
func (s *Store) DeliveryEventsFor(ctx context.Context, messageID uuid.UUID) ([]DeliveryEventRecord, error) {
	rows, err := s.pool.Query(ctx, deliveryEventsForSQL, messageID)
	if err != nil {
		return nil, fmt.Errorf("list delivery events of message %s: %w", messageID, err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (DeliveryEventRecord, error) {
		var r DeliveryEventRecord
		var status string
		if err := row.Scan(&r.EventID, &status, &r.Outcome, &r.OccurredAt, &r.ReceivedAt); err != nil {
			return DeliveryEventRecord{}, err
		}
		r.Status = domain.MessageState(status)
		r.OccurredAt, r.ReceivedAt = utc(r.OccurredAt), utc(r.ReceivedAt)
		return r, nil
	})
	if err != nil {
		return nil, fmt.Errorf("list delivery events of message %s: %w", messageID, err)
	}
	return out, nil
}
