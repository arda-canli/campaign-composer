package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
)

// ErrNotFound means no message has the requested id.
var ErrNotFound = errors.New("provider: message not found")

// Record is one stored message.
type Record struct {
	ID             string
	Channel        contract.Channel
	IdempotencyKey string
	// RequestHash is the SHA-256 of the canonical request, used to tell a
	// retry of the same request from a reuse of the key for a different one.
	RequestHash []byte
	Recipient   string
	// Payload is the SendRequest as received.
	Payload json.RawMessage
	// CampaignRef is tags.campaign_id, or "" when the request had none.
	CampaignRef string
	Status      string
	// ErrorCode is "" until a message fails.
	ErrorCode string
	// Response is the SendResponse sent to the caller; replays return it.
	Response   json.RawMessage
	AcceptedAt time.Time
	UpdatedAt  time.Time
	// PlannedStatus and PlannedErrorCode are the final outcome the mock
	// decided on at acceptance; NextTransitionAt is when it takes effect
	// (zero, stored as NULL, when nothing is planned). The advancer applies
	// the plan once NextTransitionAt is due.
	PlannedStatus    string
	PlannedErrorCode string
	NextTransitionAt time.Time
	// AckLost marks a message the mock accepted but whose acknowledgement it
	// deliberately lost: the caller saw a 503. It is set at insert time and
	// never changes, which is what lets the stats tell a replay that recovers
	// from the loss apart from any other replay.
	AckLost bool
}

// Store persists messages. The service defines what it needs of storage;
// PostgresStore is the production implementation.
type Store interface {
	// Insert stores rec unless its (channel, idempotency key) already
	// exists. It returns the row that holds the key afterwards: rec itself
	// with created true, or the pre-existing row with created false. Callers
	// racing on one key therefore all see the same row.
	Insert(ctx context.Context, rec Record) (stored Record, created bool, err error)
	// Get returns the message with the given id, or ErrNotFound.
	Get(ctx context.Context, id string) (Record, error)
	// HasKey reports whether a message with this idempotency key exists on
	// the channel: a cheap point read that lets the mock answer a replay
	// before it spends a rate-limit token.
	HasKey(ctx context.Context, channel contract.Channel, key string) (bool, error)
	// RecordReplay counts one replay of the message with the given id.
	RecordReplay(ctx context.Context, id string) error
	// Stats returns the counters of the channel's stored messages, restricted
	// to one campaign when campaign is not empty.
	Stats(ctx context.Context, channel contract.Channel, campaign string) (StoreStats, error)
}

// StoreStats is what the stored messages say about duplicates and replays.
// Every field is a count over messages that were accepted.
type StoreStats struct {
	// Messages is the number of distinct accepted messages.
	Messages int64
	// Replays is how many times a stored message was answered again to a
	// repeated Idempotency-Key.
	Replays int64
	// AckLost is the number of messages whose acknowledgement the mock lost;
	// AckLostRecovered is how many of those were replayed at least once,
	// which is the caller's retry finding the message it thought was lost.
	AckLost, AckLostRecovered int64
	// DuplicateRecipients is the number of (campaign, recipient) pairs that
	// were accepted more than once, and MaxPerRecipient the largest number of
	// distinct messages any one pair received. Both count messages that carry
	// a campaign_id tag; without one there is nothing to be a duplicate of.
	DuplicateRecipients, MaxPerRecipient int64
	// MaxInAnySecond is the most messages accepted within any one second: the
	// largest count in a sliding window of 1 s over accepted_at, not in
	// aligned calendar seconds. It is what the provider saw of the sender's
	// rate (S1), whatever the sender believes it did.
	MaxInAnySecond int64
}

// querier is the part of a pgx pool or transaction the store uses.
type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// PostgresStore implements Store on the messaging database.
type PostgresStore struct{ db querier }

// NewPostgresStore returns a store backed by db, normally a *pgxpool.Pool.
func NewPostgresStore(db querier) *PostgresStore { return &PostgresStore{db: db} }

const recordColumns = `id, channel, idempotency_key, request_hash, recipient, payload,
	campaign_ref, status, error_code, response, accepted_at, updated_at,
	planned_status, planned_error_code, next_transition_at, ack_lost`

// Insert implements Store. The insert and the conflict check are one
// statement: with ON CONFLICT DO NOTHING a concurrent insert of the same key
// makes this statement wait for it to finish, so exactly one caller creates
// the row and the others read it afterwards. No lock or retry loop is needed.
func (s *PostgresStore) Insert(ctx context.Context, rec Record) (Record, bool, error) {
	const insert = `
		INSERT INTO provider_messages (` + recordColumns + `)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
		ON CONFLICT (channel, idempotency_key) DO NOTHING
		RETURNING ` + recordColumns

	stored, err := scanRecord(s.db.QueryRow(ctx, insert,
		rec.ID, string(rec.Channel), rec.IdempotencyKey, rec.RequestHash, rec.Recipient, []byte(rec.Payload),
		nullable(rec.CampaignRef), rec.Status, nullable(rec.ErrorCode), []byte(rec.Response), rec.AcceptedAt, rec.UpdatedAt,
		nullable(rec.PlannedStatus), nullable(rec.PlannedErrorCode), nullableTime(rec.NextTransitionAt), rec.AckLost,
	))
	switch {
	case err == nil:
		return stored, true, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return Record{}, false, fmt.Errorf("insert message: %w", err)
	}

	// Nothing came back: the key already exists. Read the committed row.
	existing, err := scanRecord(s.db.QueryRow(ctx,
		`SELECT `+recordColumns+` FROM provider_messages WHERE channel = $1 AND idempotency_key = $2`,
		string(rec.Channel), rec.IdempotencyKey))
	if err != nil {
		return Record{}, false, fmt.Errorf("read existing message for key: %w", err)
	}
	return existing, false, nil
}

// Get implements Store.
func (s *PostgresStore) Get(ctx context.Context, id string) (Record, error) {
	rec, err := scanRecord(s.db.QueryRow(ctx, `SELECT `+recordColumns+` FROM provider_messages WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Record{}, ErrNotFound
	}
	if err != nil {
		return Record{}, fmt.Errorf("get message: %w", err)
	}
	return rec, nil
}

func scanRecord(row pgx.Row) (Record, error) {
	var (
		rec                        Record
		channel                    string
		campaignRef, errCode       *string
		plannedStatus, plannedCode *string
		nextTransitionAt           *time.Time
	)
	if err := row.Scan(&rec.ID, &channel, &rec.IdempotencyKey, &rec.RequestHash, &rec.Recipient, &rec.Payload,
		&campaignRef, &rec.Status, &errCode, &rec.Response, &rec.AcceptedAt, &rec.UpdatedAt,
		&plannedStatus, &plannedCode, &nextTransitionAt, &rec.AckLost); err != nil {
		return Record{}, err
	}
	rec.Channel = contract.Channel(channel)
	if campaignRef != nil {
		rec.CampaignRef = *campaignRef
	}
	if errCode != nil {
		rec.ErrorCode = *errCode
	}
	if plannedStatus != nil {
		rec.PlannedStatus = *plannedStatus
	}
	if plannedCode != nil {
		rec.PlannedErrorCode = *plannedCode
	}
	if nextTransitionAt != nil {
		rec.NextTransitionAt = nextTransitionAt.UTC()
	}
	// pgx hands back local-zone times; the rest of the service works in UTC.
	rec.AcceptedAt, rec.UpdatedAt = rec.AcceptedAt.UTC(), rec.UpdatedAt.UTC()
	return rec, nil
}

// nullableTime maps the zero time to SQL NULL.
func nullableTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}

// nullable maps "" to SQL NULL.
func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// HasKey implements Store. It is a point lookup on the unique
// (channel, idempotency_key) index.
func (s *PostgresStore) HasKey(ctx context.Context, channel contract.Channel, key string) (bool, error) {
	var found bool
	err := s.db.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM provider_messages WHERE channel = $1 AND idempotency_key = $2)`,
		string(channel), key).Scan(&found)
	if err != nil {
		return false, fmt.Errorf("look up idempotency key: %w", err)
	}
	return found, nil
}

// RecordReplay implements Store.
func (s *PostgresStore) RecordReplay(ctx context.Context, id string) error {
	tag, err := s.db.Exec(ctx, `UPDATE provider_messages SET replay_count = replay_count + 1 WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("record replay of %s: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// The stats statements are assembled from constants only: the channel and the
// campaign travel as parameters, and the two variants exist so that the
// campaign filter is part of the SQL text. A single statement with
// "($2 = ” OR campaign_ref = $2)" would keep Postgres from using the index
// once it settles on a generic plan.
const (
	statsByChannel  = `channel = $1`
	statsByCampaign = `channel = $1 AND campaign_ref = $2`

	statsMessagesHead = `SELECT count(*) AS messages, COALESCE(sum(replay_count), 0)::bigint AS replays,
		       count(*) FILTER (WHERE ack_lost) AS ack_lost,
		       count(*) FILTER (WHERE ack_lost AND replay_count > 0) AS recovered
		FROM provider_messages WHERE `
	// Duplicates are counted per (campaign, recipient), which the
	// (channel, campaign_ref, recipient) index serves in order.
	statsRecipientsHead = `SELECT count(*) FILTER (WHERE n > 1) AS duplicates, COALESCE(max(n), 0)::bigint AS max_per_recipient
		FROM (SELECT count(*) AS n FROM provider_messages WHERE `
	statsRecipientsTail = ` AND campaign_ref IS NOT NULL GROUP BY campaign_ref, recipient) per_recipient`

	// The busiest second is a sliding window: for each message, how many were
	// accepted from its moment up to but not including one second later (999999
	// microseconds is the widest span of the same second at Postgres's
	// resolution, so a message exactly 1.000000 s later is outside). Calendar
	// buckets would split a burst across two seconds and report half of it, which
	// is exactly the sender's mistake this number is there to catch.
	statsWindowHead = `SELECT COALESCE(max(n), 0)::bigint AS max_in_any_second
		FROM (SELECT count(*) OVER (ORDER BY accepted_at RANGE BETWEEN CURRENT ROW AND INTERVAL '999999 microseconds' FOLLOWING) AS n
		        FROM provider_messages WHERE `
	statsWindowTail = `) windows`

	// One statement, so the numbers come from one snapshot even while a load
	// test is still writing.
	statsSQLByChannel = `WITH m AS (` + statsMessagesHead + statsByChannel + `),
		d AS (` + statsRecipientsHead + statsByChannel + statsRecipientsTail + `),
		w AS (` + statsWindowHead + statsByChannel + statsWindowTail + `)
		SELECT m.messages, m.replays, m.ack_lost, m.recovered, d.duplicates, d.max_per_recipient, w.max_in_any_second FROM m, d, w`
	statsSQLByCampaign = `WITH m AS (` + statsMessagesHead + statsByCampaign + `),
		d AS (` + statsRecipientsHead + statsByCampaign + statsRecipientsTail + `),
		w AS (` + statsWindowHead + statsByCampaign + statsWindowTail + `)
		SELECT m.messages, m.replays, m.ack_lost, m.recovered, d.duplicates, d.max_per_recipient, w.max_in_any_second FROM m, d, w`
)

// Stats implements Store. With a campaign the work is an index range scan on
// provider_messages_campaign_recipient (channel, campaign_ref, recipient),
// proportional to that campaign's messages however large the table is. Without
// one it aggregates the whole channel, which is a scan by nature.
func (s *PostgresStore) Stats(ctx context.Context, channel contract.Channel, campaign string) (StoreStats, error) {
	sql, args := statsSQLByChannel, []any{string(channel)}
	if campaign != "" {
		sql, args = statsSQLByCampaign, append(args, campaign)
	}
	var st StoreStats
	if err := s.db.QueryRow(ctx, sql, args...).Scan(
		&st.Messages, &st.Replays, &st.AckLost, &st.AckLostRecovered, &st.DuplicateRecipients, &st.MaxPerRecipient, &st.MaxInAnySecond,
	); err != nil {
		return StoreStats{}, fmt.Errorf("read stats: %w", err)
	}
	return st, nil
}
