package store

import (
	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
)

// TotalsSQL lets the plan test EXPLAIN the exact statement TotalsForCampaigns
// runs, so the test cannot drift from the code.
const TotalsSQL = totalsSQL

// DeliveryEventsForSQL lets the plan test EXPLAIN the exact statement
// DeliveryEventsFor runs.
const DeliveryEventsForSQL = deliveryEventsForSQL

// ListMessagesQuery lets the plan test EXPLAIN the exact statement
// ListMessages runs for a given set of filters.
func ListMessagesQuery(campaignID uuid.UUID, channel domain.Channel, state domain.MessageState, limit int, before *uuid.UUID) (string, []any) {
	return listMessagesQuery(campaignID, channel, state, limit, before)
}
