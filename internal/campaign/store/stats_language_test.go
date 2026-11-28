package store_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

// D-024: the stats split each channel by the recipient's language and state,
// in the same snapshot as the rest, and the split adds up to the channel's
// own numbers.
func TestCampaignStats_SplitsEachChannelByLanguageAndState(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	e.insertRows(t, c,
		row{channel: domain.ChannelSMS, state: domain.StateDelivered, attempts: 1, language: "tr", accepted: ms(10), finished: ms(20)},
		row{channel: domain.ChannelSMS, state: domain.StateDelivered, attempts: 1, language: "tr", accepted: ms(10), finished: ms(20)},
		row{channel: domain.ChannelSMS, state: domain.StateFailed, attempts: 1, language: "en", code: "30005", finished: ms(20)},
		row{channel: domain.ChannelSMS, state: domain.StateQueued, language: "en"},
		row{channel: domain.ChannelSMS, state: domain.StateQueued}, // language unknown
		row{channel: domain.ChannelEmail, state: domain.StateAccepted, attempts: 1, language: "en", accepted: ms(10)},
	)

	got, err := e.store.CampaignStats(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}

	states := func(m map[domain.MessageState]int) map[domain.MessageState]int {
		out := map[domain.MessageState]int{}
		for _, s := range domain.AllMessageStates() {
			out[s] = m[s]
		}
		return out
	}
	want := []store.LanguageStats{
		{Language: "", Total: 1, States: states(map[domain.MessageState]int{domain.StateQueued: 1})},
		{Language: "en", Total: 2, States: states(map[domain.MessageState]int{domain.StateFailed: 1, domain.StateQueued: 1})},
		{Language: "tr", Total: 2, States: states(map[domain.MessageState]int{domain.StateDelivered: 2})},
	}
	if diff := cmp.Diff(want, got.Channels[domain.ChannelSMS].Languages); diff != "" {
		t.Errorf("sms languages (-want +got):\n%s", diff)
	}
	wantEmail := []store.LanguageStats{{Language: "en", Total: 1, States: states(map[domain.MessageState]int{domain.StateAccepted: 1})}}
	if diff := cmp.Diff(wantEmail, got.Channels[domain.ChannelEmail].Languages); diff != "" {
		t.Errorf("email languages (-want +got):\n%s", diff)
	}
	for ch, cs := range got.Channels {
		total := 0
		sums := map[domain.MessageState]int{}
		for _, l := range cs.Languages {
			total += l.Total
			for s, n := range l.States {
				sums[s] += n
			}
		}
		if total != cs.Total || !cmp.Equal(sums, cs.States) {
			t.Errorf("%s: languages sum to %d / %v, channel has %d / %v", ch, total, sums, cs.Total, cs.States)
		}
	}
}
