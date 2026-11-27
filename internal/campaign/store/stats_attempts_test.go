package store_test

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

// addAttempts records the attempts of message id in order, the first as attempt
// 1, written the way the worker leaves them. Only the outcome matters to the
// stats; the rest is filled in.
func (e env) addAttempts(t *testing.T, id uuid.UUID, outcomes ...domain.AttemptOutcome) {
	t.Helper()
	e.addAttemptsFrom(t, id, 1, outcomes...)
}

// addAttemptsFrom is addAttempts numbering the first one first.
func (e env) addAttemptsFrom(t *testing.T, id uuid.UUID, first int, outcomes ...domain.AttemptOutcome) {
	t.Helper()
	for i, o := range outcomes {
		_, err := e.pool.Exec(t.Context(), `
			INSERT INTO message_attempts (campaign_id, message_id, channel, attempt, outcome, started_at, duration_ms)
			SELECT campaign_id, id, channel, $2, $3, $4, 5 FROM messages WHERE id = $1`,
			id, first+i, string(o), epoch.Add(time.Duration(first+i)*time.Second))
		if err != nil {
			t.Fatalf("record attempt %d (%s) of %s: %v", first+i, o, id, err)
		}
	}
}

// addReport stores a delivery report about message id, as the callback handler
// leaves it.
func (e env) addReport(t *testing.T, id uuid.UUID, channel domain.Channel, eventID, status, outcome string) {
	t.Helper()
	if _, err := e.pool.Exec(t.Context(), `
		INSERT INTO delivery_events (event_id, message_id, channel, status, provider_message_id, occurred_at, received_at, outcome)
		VALUES ($1, $2, $3, $4, 'p', $5, $5, $6)`, eventID, id, string(channel), status, epoch, outcome); err != nil {
		t.Fatalf("record report %s: %v", eventID, err)
	}
}

const (
	oAccepted    = domain.AttemptAccepted
	oReplayed    = domain.AttemptReplayed
	oRateLimited = domain.AttemptRateLimited
	oUnavailable = domain.AttemptUnavailable
	oTimeout     = domain.AttemptTimeout
	oRejected    = domain.AttemptRejected
	oNetwork     = domain.AttemptNetwork
)

// Row 5: a campaign whose attempts and reports are known by hand gives exact
// retries by cause, replays and report counts. A retry is an attempt that
// another attempt followed: the last attempt of a message settles it and is not
// one, and an attempt whose retry has not happened yet is not counted either.
func TestCampaignStats_RetriesByCauseRepliesAndReportsAreExactOnACraftedCampaign(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	other := e.createDraft(t, 2)
	ids := e.insertRows(t, c,
		// SMS
		row{channel: domain.ChannelSMS, state: domain.StateDelivered, attempts: 3, queued: *ms(0), accepted: ms(500), finished: ms(900)},
		row{channel: domain.ChannelSMS, state: domain.StateAccepted, attempts: 4, queued: *ms(100), accepted: ms(1500)},
		row{channel: domain.ChannelSMS, state: domain.StateDelivered, attempts: 1, queued: *ms(200), accepted: ms(600), finished: ms(2500)},
		row{channel: domain.ChannelSMS, state: domain.StateFailed, attempts: 6, code: "provider_unavailable", queued: *ms(300), finished: ms(1200)},
		row{channel: domain.ChannelSMS, state: domain.StateFailed, attempts: 1, code: "invalid_recipient", queued: *ms(400), finished: ms(700)},
		row{channel: domain.ChannelSMS, state: domain.StateAccepted, attempts: 1, queued: *ms(500), accepted: ms(800)},
		row{channel: domain.ChannelSMS, state: domain.StateQueued, attempts: 1, queued: *ms(600)},
		// Email
		row{channel: domain.ChannelEmail, state: domain.StateAccepted, attempts: 2, queued: *ms(50), accepted: ms(300)},
		row{channel: domain.ChannelEmail, state: domain.StateDelivered, attempts: 1, queued: *ms(150), accepted: ms(400), finished: ms(1100)},
	)
	otherIDs := e.insertRows(t, other, row{channel: domain.ChannelSMS, state: domain.StateAccepted, attempts: 2, accepted: ms(10)})
	e.addAttempts(t, ids[0], oUnavailable, oRateLimited, oAccepted)                                              // two retries
	e.addAttempts(t, ids[1], oTimeout, oNetwork, oUnavailable, oReplayed)                                        // three retries and a replay
	e.addAttempts(t, ids[2], oAccepted)                                                                          // none
	e.addAttempts(t, ids[3], oUnavailable, oUnavailable, oUnavailable, oUnavailable, oUnavailable, oUnavailable) // five retries, then given up
	e.addAttempts(t, ids[4], oRejected)                                                                          // final, not a retry
	e.addAttempts(t, ids[5], oReplayed)                                                                          // a replay with no failure before it
	e.addAttempts(t, ids[6], oRateLimited)                                                                       // the retry has not happened yet
	e.addAttempts(t, ids[7], oRateLimited, oAccepted)
	e.addAttempts(t, ids[8], oAccepted)
	e.addAttempts(t, otherIDs[0], oUnavailable, oRateLimited, oReplayed) // another campaign's
	// Reports: two applied and two stale on SMS, one applied on email.
	e.addReport(t, ids[0], domain.ChannelSMS, "evt-1", "delivered", "applied")
	e.addReport(t, ids[2], domain.ChannelSMS, "evt-2", "delivered", "applied")
	e.addReport(t, ids[2], domain.ChannelSMS, "evt-3", "undelivered", "stale")
	e.addReport(t, ids[3], domain.ChannelSMS, "evt-4", "delivered", "stale")
	e.addReport(t, ids[8], domain.ChannelEmail, "evt-5", "delivered", "applied")
	e.addReport(t, otherIDs[0], domain.ChannelSMS, "evt-6", "delivered", "applied") // another campaign's

	got, err := e.store.CampaignStats(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}

	sms, email := got.Channels[domain.ChannelSMS], got.Channels[domain.ChannelEmail]
	if sms == nil || email == nil {
		t.Fatalf("channels = %v, want both", got.Channels)
	}
	// rate_limited: ids[0] 1 (ids[6] is still waiting for its retry).
	// unavailable: ids[0] 1, ids[1] 1, ids[3] 5. timeout: ids[1]. network: ids[1].
	// replays: ids[1] and ids[5].
	wantSMS := store.RetriesByCause{RateLimited: 1, Unavailable: 7, Timeout: 1, Network: 1, Replays: 2}
	if diff := cmp.Diff(wantSMS, sms.RetriesByCause); diff != "" {
		t.Errorf("sms retries (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(store.RetriesByCause{RateLimited: 1}, email.RetriesByCause); diff != "" {
		t.Errorf("email retries (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(store.Reports{Applied: 2, Stale: 2}, sms.Reports); diff != "" {
		t.Errorf("sms reports (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(store.Reports{Applied: 1}, email.Reports); diff != "" {
		t.Errorf("email reports (-want +got):\n%s", diff)
	}
	wantTiming := store.Timing{FirstQueued: ms(0), FirstAccepted: ms(500), LastAccepted: ms(1500), LastFinished: ms(2500)}
	if diff := cmp.Diff(wantTiming, sms.Timing); diff != "" {
		t.Errorf("sms timing (-want +got):\n%s", diff)
	}
	wantEmailTiming := store.Timing{FirstQueued: ms(50), FirstAccepted: ms(300), LastAccepted: ms(400), LastFinished: ms(1100)}
	if diff := cmp.Diff(wantEmailTiming, email.Timing); diff != "" {
		t.Errorf("email timing (-want +got):\n%s", diff)
	}
}

// Nothing accepted or finished yet: the timing says so with nulls, never a
// made-up instant.
func TestCampaignStats_TimingHasNullsUntilItHappens(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	e.insertRows(t, c, row{channel: domain.ChannelSMS, state: domain.StateQueued, queued: *ms(250)})

	got, err := e.store.CampaignStats(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}

	sms := got.Channels[domain.ChannelSMS]
	if sms == nil {
		t.Fatal("no sms stats")
	}
	if diff := cmp.Diff(store.Timing{FirstQueued: ms(250)}, sms.Timing); diff != "" {
		t.Errorf("timing (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(store.RetriesByCause{}, sms.RetriesByCause); diff != "" {
		t.Errorf("retries (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(store.Reports{}, sms.Reports); diff != "" {
		t.Errorf("reports (-want +got):\n%s", diff)
	}
}

// The attempts and reports are read in the same snapshot as everything else: an
// attempt that arrives after the stats have started is in none of the numbers.
func TestCampaignStats_AnAttemptThatArrivesMidwayIsInNoneOfTheNumbers(t *testing.T) {
	e := newEnv(t)
	c := e.createDraft(t, 1)
	ids := e.insertRows(t, c, row{channel: domain.ChannelSMS, state: domain.StateAccepted, attempts: 2, accepted: ms(10)})
	e.addAttempts(t, ids[0], oUnavailable, oAccepted)
	tracer := &afterFirstQuery{hook: func() {
		e.insertRows(t, c, row{channel: domain.ChannelSMS, state: domain.StateAccepted, attempts: 2, accepted: ms(20)})
		e.addAttemptsFrom(t, ids[0], 3, oRateLimited, oAccepted) // attempts 3 and 4 are new
		e.addReport(t, ids[0], domain.ChannelSMS, "late", "delivered", "applied")
	}}
	traced := tracedStore(t, e, tracer)

	got, err := traced.CampaignStats(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}

	sms := got.Channels[domain.ChannelSMS]
	if sms == nil {
		t.Fatal("no sms stats")
	}
	if sms.Total != 1 || sms.RetriesByCause.Unavailable != 1 || sms.RetriesByCause.RateLimited != 0 || sms.Reports.Applied != 0 {
		t.Errorf("total %d, retries %+v, reports %+v; want the state as it was when the read began: 1 message, one unavailable, nothing else", sms.Total, sms.RetriesByCause, sms.Reports)
	}
}
