package store_test

import (
	"strings"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

// The live dashboard polls CountsByState while messages are being updated, so
// it has to stay an index scan on a table with many campaigns.
func TestCountsByState_UsesTheCampaignChannelStateIndex(t *testing.T) {
	e := newEnv(t)
	const campaigns, perCampaign = 20, 1000
	var target domain.Campaign
	for c := 1; c <= campaigns; c++ {
		camp := e.createDraft(t, c)
		if c == 7 {
			target = camp
		}
		batch := make([]domain.Message, perCampaign)
		for i := range batch {
			batch[i] = message(camp.ID, i, domain.ChannelSMS)
			if i%2 == 0 {
				batch[i].Channel = domain.ChannelEmail
				batch[i].ID = domain.MessageID(camp.ID, batch[i].CustomerID, domain.ChannelEmail)
			}
			batch[i].State = domain.AllMessageStates()[i%7]
		}
		e.insert(t, batch...)
	}
	// Statistics and the visibility map are what a settled table looks like;
	// without them the planner would not pick an index-only scan on a table
	// this young.
	if _, err := e.pool.Exec(t.Context(), "VACUUM ANALYZE messages"); err != nil {
		t.Fatal(err)
	}

	rows, err := e.pool.Query(t.Context(), "EXPLAIN (ANALYZE, BUFFERS, COSTS OFF, TIMING OFF) "+store.CountsQuery, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	text := strings.Join(plan, "\n")
	t.Logf("EXPLAIN of CountsByState with %d campaigns x %d messages:\n%s", campaigns, perCampaign, text)

	if !strings.Contains(text, "messages_campaign_channel_state") || strings.Contains(text, "Seq Scan") {
		t.Errorf("CountsByState should use messages_campaign_channel_state without a sequential scan:\n%s", text)
	}
}
