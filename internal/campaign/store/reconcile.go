package store

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
)

// StuckMessage is an accepted message whose delivery report is overdue.
type StuckMessage struct {
	ID, CampaignID uuid.UUID
	// ProviderMessageID is what the provider service knows the message by.
	ProviderMessageID string
	AcceptedAt        time.Time
}

// stuckAcceptedSQL reads the partial index messages_accepted_by_channel
// (migration 00005): its predicate is the literal state = 'accepted', so the
// statement must repeat it exactly for the planner to use that index. Within
// one channel the index is already in accepted_at order, so the ORDER BY needs
// no sort and LIMIT stops the walk early. The provider id and the time of the
// last question are not in the index and only filter: a message accepted
// without a provider id cannot be asked about, and one asked about since the
// cutoff has had its turn.
const stuckAcceptedSQL = `
	SELECT id, campaign_id, provider_message_id, accepted_at
	  FROM messages
	 WHERE channel = $1 AND state = 'accepted' AND accepted_at < $2::timestamptz AND provider_message_id <> ''
	   AND (reconcile_checked_at IS NULL OR reconcile_checked_at < $2::timestamptz)
	 ORDER BY accepted_at
	 LIMIT $3`

// StuckAccepted returns up to limit messages of ch that have been accepted
// since before acceptedBefore, with no delivery report yet, oldest first. They
// are the candidates of the reconciler: the provider accepted them long enough
// ago that their report should have arrived.
//
// Messages that need no question are never returned: those in any other
// state, those accepted at or after acceptedBefore, and those with no provider
// id recorded (there is nothing to ask the provider about). Nor are those the
// reconciler has asked about, and left accepted, since acceptedBefore (see
// MarkReconcileChecked): the same cutoff that says how long a message must
// have waited says how long to leave it alone after a question, so the
// messages the provider cannot resolve do not crowd out the newer ones.
func (s *Store) StuckAccepted(ctx context.Context, ch domain.Channel, acceptedBefore time.Time, limit int) ([]StuckMessage, error) {
	if !ch.Valid() {
		return nil, fmt.Errorf("stuck accepted messages: unknown channel %q", ch)
	}
	if limit < 1 {
		return nil, fmt.Errorf("stuck accepted messages: limit must be positive (got %d)", limit)
	}
	rows, err := s.pool.Query(ctx, stuckAcceptedSQL, string(ch), acceptedBefore, limit)
	if err != nil {
		return nil, fmt.Errorf("stuck accepted messages on %s: %w", ch, err)
	}
	stuck, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (StuckMessage, error) {
		var m StuckMessage
		err := row.Scan(&m.ID, &m.CampaignID, &m.ProviderMessageID, &m.AcceptedAt)
		m.AcceptedAt = utc(m.AcceptedAt)
		return m, err
	})
	if err != nil {
		return nil, fmt.Errorf("stuck accepted messages on %s: %w", ch, err)
	}
	return stuck, nil
}

// markCheckedSQL stamps only messages that are still accepted: a message that
// finished meanwhile has left the reconciler's reach and needs no stamp. The
// stamp is in no index, so the update can stay on the page (HOT), and it does
// not touch updated_at: nothing about the message's state changed.
const markCheckedSQL = `
	UPDATE messages SET reconcile_checked_at = $2::timestamptz
	 WHERE id = ANY($1::uuid[]) AND state = 'accepted'`

// MarkReconcileChecked records, in one statement, that the reconciler asked
// the provider about each of the messages at checkedAt and left them
// accepted, so StuckAccepted passes them over until a later cutoff. Messages
// that are no longer accepted are left alone, and so is updated_at: this is
// bookkeeping, not a state change, and the live dashboard is not told.
func (s *Store) MarkReconcileChecked(ctx context.Context, ids []uuid.UUID, checkedAt time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	if _, err := s.pool.Exec(ctx, markCheckedSQL, ids, checkedAt); err != nil {
		return fmt.Errorf("mark %d messages reconcile-checked: %w", len(ids), err)
	}
	return nil
}
