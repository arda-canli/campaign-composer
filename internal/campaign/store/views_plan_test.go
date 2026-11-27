package store_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

// explain returns the plan of sql with args. Statistics are what a settled
// table looks like (see VACUUM ANALYZE in the callers).
func (e env) explain(t *testing.T, sql string, args ...any) string {
	t.Helper()
	rows, err := e.pool.Query(t.Context(), "EXPLAIN (COSTS OFF) "+sql, args...)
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
	return strings.Join(plan, "\n")
}

// planWorld is a table the size of a few campaigns' worth of history: twenty
// campaigns of a thousand messages on both channels, in every state.
func (e env) planWorld(t *testing.T) (target domain.Campaign, others []uuid.UUID) {
	t.Helper()
	const campaigns, perCampaign = 20, 1000
	for c := 1; c <= campaigns; c++ {
		camp := e.createDraft(t, c)
		if c == 7 {
			target = camp
		} else {
			others = append(others, camp.ID)
		}
		batch := make([]domain.Message, perCampaign)
		for i := range batch {
			batch[i] = message(camp.ID, i, domain.ChannelSMS)
			if i%2 == 0 {
				batch[i].Channel = domain.ChannelEmail
				batch[i].ID = domain.MessageID(camp.ID, batch[i].CustomerID, domain.ChannelEmail)
			}
			batch[i].State = domain.AllMessageStates()[i%7]
			if batch[i].State.Terminal() {
				batch[i].FinishedAt = ptr(epoch)
			}
		}
		e.insert(t, batch...)
	}
	if _, err := e.pool.Exec(t.Context(), "VACUUM ANALYZE messages"); err != nil {
		t.Fatal(err)
	}
	return target, others
}

// A page of the campaign list asks for the totals of its rows together; each
// must stay a probe of the (campaign_id, channel, state) index.
func TestTotalsForCampaigns_UsesTheCampaignChannelStateIndex(t *testing.T) {
	e := newEnv(t)
	target, others := e.planWorld(t)
	ids := append([]uuid.UUID{target.ID}, others[:4]...)

	text := e.explain(t, store.TotalsSQL, ids)
	t.Logf("EXPLAIN of TotalsForCampaigns for 5 of 20 campaigns:\n%s", text)

	if !strings.Contains(text, "messages_campaign_channel_state") || strings.Contains(text, "Seq Scan") {
		t.Errorf("TotalsForCampaigns should use messages_campaign_channel_state without a sequential scan:\n%s", text)
	}
}

// The message list is the screen that follows a live campaign, so any page of
// it, however deep, is a short walk of (campaign_id, id) in order: no sort, no
// scan of the other campaigns' rows.
func TestListMessages_PagesWalkTheCampaignIDIndexWithoutSorting(t *testing.T) {
	e := newEnv(t)
	target, _ := e.planWorld(t)
	middle := seqID(500)

	tests := []struct {
		name   string
		before *uuid.UUID
	}{
		{"first page", nil},
		{"a later page", &middle},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sql, args := store.ListMessagesQuery(target.ID, "", "", 51, tt.before)

			text := e.explain(t, sql, args...)
			t.Logf("EXPLAIN of ListMessages (%s), 20 campaigns x 1000 messages:\n%s", tt.name, text)

			if !strings.Contains(text, "messages_campaign_id_id") || strings.Contains(text, "Seq Scan") || strings.Contains(text, "Sort") {
				t.Errorf("ListMessages should walk messages_campaign_id_id in order, with no sort and no sequential scan:\n%s", text)
			}
		})
	}
}

// A filtered list is still bounded by one campaign's index range: it may filter
// as it walks, but it never reads the table.
func TestListMessages_FilteredPagesNeverScanTheTable(t *testing.T) {
	e := newEnv(t)
	target, _ := e.planWorld(t)

	for _, f := range []struct {
		name    string
		channel domain.Channel
		state   domain.MessageState
	}{
		{"by channel", domain.ChannelSMS, ""},
		{"by state", "", domain.StateFailed},
		{"by channel and state", domain.ChannelEmail, domain.StateDelivered},
	} {
		t.Run(f.name, func(t *testing.T) {
			sql, args := store.ListMessagesQuery(target.ID, f.channel, f.state, 51, nil)

			text := e.explain(t, sql, args...)
			t.Logf("EXPLAIN of ListMessages (%s):\n%s", f.name, text)

			if strings.Contains(text, "Seq Scan") || !strings.Contains(text, "messages_campaign_") {
				t.Errorf("a filtered ListMessages should use one of the campaign indexes and never scan the table:\n%s", text)
			}
		})
	}
}

// The detail of one message must not read every delivery report there is.
func TestDeliveryEventsFor_UsesTheMessageIndex(t *testing.T) {
	e := newEnv(t)
	target := uuid.New()
	_, err := e.pool.Exec(t.Context(), `
		INSERT INTO delivery_events (event_id, message_id, channel, status, provider_message_id, occurred_at, received_at, outcome)
		SELECT 'evt_' || g, CASE WHEN g <= 2 THEN $1::uuid ELSE gen_random_uuid() END, 'sms', 'delivered', 'p', now(), now(), 'applied'
		  FROM generate_series(1, 20000) g`, target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(t.Context(), "VACUUM ANALYZE delivery_events"); err != nil {
		t.Fatal(err)
	}

	text := e.explain(t, store.DeliveryEventsForSQL, target)
	t.Logf("EXPLAIN of DeliveryEventsFor with 20,000 stored reports:\n%s", text)

	if !strings.Contains(text, "delivery_events_message_id") || strings.Contains(text, "Seq Scan") {
		t.Errorf("DeliveryEventsFor should use delivery_events_message_id without a sequential scan:\n%s", text)
	}
}
