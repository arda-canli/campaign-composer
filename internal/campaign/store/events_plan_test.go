package store_test

import (
	"strings"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

// The completion sweep runs every couple of seconds for as long as the app
// is up, with campaigns of any size in flight. Each sending campaign must cost
// a few index probes, not a scan of its messages.
func TestCompleteFinishedCampaigns_ProbesTheMessagesIndexInsteadOfScanning(t *testing.T) {
	e := newEnv(t)
	// Most campaigns are not sending (drafts, finished ones): the sweep only
	// ever has a few in flight, against a table full of other campaigns' rows.
	const campaigns, sendingCampaigns, perCampaign = 20, 2, 1000
	for c := 1; c <= campaigns; c++ {
		var camp domain.Campaign
		if c <= sendingCampaigns {
			camp = e.sending(t, c)
		} else {
			camp = e.createDraft(t, c)
		}
		batch := make([]domain.Message, perCampaign)
		for i := range batch {
			batch[i] = message(camp.ID, i, domain.ChannelSMS)
			if i%2 == 0 {
				batch[i].Channel = domain.ChannelEmail
				batch[i].ID = domain.MessageID(camp.ID, batch[i].CustomerID, domain.ChannelEmail)
			}
			// Every campaign still has one accepted message, so the sweep has
			// to look and completes none.
			batch[i].State = domain.StateDelivered
			if i == 0 {
				batch[i].State = domain.StateAccepted
			}
		}
		e.insert(t, batch...)
	}
	// Statistics and the visibility map are what a settled table looks like.
	if _, err := e.pool.Exec(t.Context(), "VACUUM ANALYZE messages, campaigns"); err != nil {
		t.Fatal(err)
	}

	rows, err := e.pool.Query(t.Context(), "EXPLAIN (COSTS OFF) "+store.CompleteFinishedSQL, e.clock.Now(), store.CampaignEventsChannel)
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
	t.Logf("EXPLAIN of the completion sweep with %d of %d campaigns sending, %d messages each:\n%s", sendingCampaigns, campaigns, perCampaign, text)

	if !strings.Contains(text, "messages_campaign_channel_state") || !strings.Contains(text, "campaign_id = c.id") ||
		strings.Contains(text, "Seq Scan on messages") {
		t.Errorf("the sweep should probe messages_campaign_channel_state by campaign and never scan messages:\n%s", text)
	}
}
