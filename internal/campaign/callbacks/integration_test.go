package callbacks_test

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/campaign/callbacks"
	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/signing"
)

// stored is the handler wired to a real store on a real database, the way
// cmd/app wires it.
type stored struct {
	fixture
	env      campaigntest.Env
	campaign domain.Campaign
	listener *campaigntest.Listener
}

func newStored(t *testing.T) stored {
	t.Helper()
	env := campaigntest.NewEnv(t)
	s := stored{fixture: fixture{t: t, mux: http.NewServeMux(), reg: prometheus.NewRegistry(), clock: env.Clock}, env: env}
	h, err := callbacks.New(callbacks.Options{
		Applier: env.Store, Verifiers: verifiers(), Clock: env.Clock, Registerer: s.reg,
	})
	if err != nil {
		t.Fatal(err)
	}
	h.Routes(s.mux)
	s.campaign = env.SendingCampaign(t, 1)
	s.listener = campaigntest.Listen(t, env.Pool)
	return s
}

// eventFor is the callback the provider service sends for message m.
func eventFor(m domain.Message, status string) contract.CallbackEvent {
	return contract.CallbackEvent{
		EventID:           "evt_" + uuid.NewString(),
		MessageID:         m.ID.String(),
		ProviderMessageID: string(m.Channel) + "_" + uuid.NewString(),
		Channel:           contract.Channel(m.Channel),
		Status:            status,
		OccurredAt:        epoch.Add(-time.Minute),
	}
}

func secretFor(ch domain.Channel) []byte {
	if ch == domain.ChannelEmail {
		return emailSecret
	}
	return smsSecret
}

func (s stored) send(t *testing.T, ch domain.Channel, ev contract.CallbackEvent) string {
	t.Helper()
	rec := s.signed(string(ch), secretFor(ch), encode(t, ev))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	return resultOf(t, rec)
}

func (s stored) message(t *testing.T, id uuid.UUID) domain.Message {
	t.Helper()
	m, err := s.env.Store.GetMessage(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func (s stored) eventRows(t *testing.T) map[string]string {
	t.Helper()
	rows, err := s.env.Pool.Query(t.Context(), `SELECT event_id, outcome FROM delivery_events`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]string{}
	for rows.Next() {
		var id, outcome string
		if err := rows.Scan(&id, &outcome); err != nil {
			t.Fatal(err)
		}
		got[id] = outcome
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestIntegration_DeliveredFromAcceptedMovesTheMessageAndNotifiesOnce(t *testing.T) {
	s := newStored(t)
	m := campaigntest.Message(s.campaign.ID, 1, domain.ChannelSMS, domain.StateAccepted)
	s.env.Insert(t, m)
	ev := eventFor(m, contract.StatusDelivered)

	got := s.send(t, domain.ChannelSMS, ev)

	if got != "applied" {
		t.Fatalf("result = %q, want applied", got)
	}
	msg := s.message(t, m.ID)
	if msg.State != domain.StateDelivered || msg.ProviderMessageID != ev.ProviderMessageID {
		t.Errorf("message = %s / %q, want delivered with the provider id", msg.State, msg.ProviderMessageID)
	}
	if msg.FinishedAt == nil || !msg.FinishedAt.Equal(ev.OccurredAt) {
		t.Errorf("finished_at = %v, want %v", msg.FinishedAt, ev.OccurredAt)
	}
	if diff := cmp.Diff(map[string]string{ev.EventID: "applied"}, s.eventRows(t)); diff != "" {
		t.Errorf("delivery_events (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{s.campaign.ID.String()}, s.listener.Drain(t)); diff != "" {
		t.Errorf("notifications (-want +got):\n%s", diff)
	}
	if n := s.counted("sms", "applied"); n != 1 {
		t.Errorf("callbacks_total{sms,applied} = %v, want 1", n)
	}
}

func TestIntegration_UndeliveredStoresTheErrorCode(t *testing.T) {
	s := newStored(t)
	m := campaigntest.Message(s.campaign.ID, 1, domain.ChannelEmail, domain.StateAccepted)
	s.env.Insert(t, m)
	ev := eventFor(m, contract.StatusUndelivered)
	ev.ErrorCode = "mailbox_full"

	got := s.send(t, domain.ChannelEmail, ev)

	if msg := s.message(t, m.ID); got != "applied" || msg.State != domain.StateUndelivered || msg.ErrorCode != "mailbox_full" {
		t.Errorf("result %q, message %s / %q; want applied, undelivered and mailbox_full", got, msg.State, msg.ErrorCode)
	}
}

func TestIntegration_CallbackBeatingTheWorkerApplies(t *testing.T) {
	for _, from := range []domain.MessageState{domain.StateQueued, domain.StateSending} {
		t.Run(string(from), func(t *testing.T) {
			s := newStored(t)
			m := campaigntest.Message(s.campaign.ID, 1, domain.ChannelSMS, from)
			s.env.Insert(t, m)

			got := s.send(t, domain.ChannelSMS, eventFor(m, contract.StatusDelivered))

			if st := s.message(t, m.ID).State; got != "applied" || st != domain.StateDelivered {
				t.Errorf("result %q, state %s; want applied and delivered", got, st)
			}
		})
	}
}

func TestIntegration_TheSameEventTwiceIsADuplicateWithoutASecondNotification(t *testing.T) {
	s := newStored(t)
	m := campaigntest.Message(s.campaign.ID, 1, domain.ChannelSMS, domain.StateAccepted)
	s.env.Insert(t, m)
	ev := eventFor(m, contract.StatusDelivered)
	s.send(t, domain.ChannelSMS, ev)
	first := s.message(t, m.ID)
	s.clock.Advance(time.Hour)

	second := s.send(t, domain.ChannelSMS, ev)

	if second != "duplicate" {
		t.Fatalf("second result = %q, want duplicate", second)
	}
	if diff := cmp.Diff(first, s.message(t, m.ID)); diff != "" {
		t.Errorf("the message changed (-first +second):\n%s", diff)
	}
	if n := s.listener.Drain(t); len(n) != 1 {
		t.Errorf("%d notifications, want 1: %v", len(n), n)
	}
}

func TestIntegration_AMessageThatAlreadyFinishedMakesTheEventStale(t *testing.T) {
	for _, state := range []domain.MessageState{domain.StateFailed, domain.StateSkipped} {
		t.Run(string(state), func(t *testing.T) {
			s := newStored(t)
			m := campaigntest.Message(s.campaign.ID, 1, domain.ChannelSMS, state)
			s.env.Insert(t, m)
			before := s.message(t, m.ID)
			ev := eventFor(m, contract.StatusDelivered)

			got := s.send(t, domain.ChannelSMS, ev)

			if got != "stale" {
				t.Fatalf("result = %q, want stale", got)
			}
			if diff := cmp.Diff(before, s.message(t, m.ID)); diff != "" {
				t.Errorf("the message changed (-before +after):\n%s", diff)
			}
			if diff := cmp.Diff(map[string]string{ev.EventID: "stale"}, s.eventRows(t)); diff != "" {
				t.Errorf("delivery_events (-want +got):\n%s", diff)
			}
			if n := s.listener.Drain(t); len(n) != 0 {
				t.Errorf("a stale event notified %v", n)
			}
		})
	}
}

func TestIntegration_UnknownMessageOrMismatchedChannelIsIgnoredAndNotStored(t *testing.T) {
	s := newStored(t)
	m := campaigntest.Message(s.campaign.ID, 1, domain.ChannelSMS, domain.StateAccepted)
	s.env.Insert(t, m)
	before := s.message(t, m.ID)

	unknown := eventFor(m, contract.StatusDelivered)
	unknown.MessageID = uuid.NewString()
	// Valid for the email intake, but the message it names is an SMS.
	wrongChannel := eventFor(m, contract.StatusDelivered)
	wrongChannel.Channel = contract.ChannelEmail

	if got := s.send(t, domain.ChannelSMS, unknown); got != "ignored" {
		t.Errorf("unknown message: result = %q, want ignored", got)
	}
	if got := s.send(t, domain.ChannelEmail, wrongChannel); got != "ignored" {
		t.Errorf("mismatched channel: result = %q, want ignored", got)
	}

	if rows := s.eventRows(t); len(rows) != 0 {
		t.Errorf("ignored events were stored: %v", rows)
	}
	if diff := cmp.Diff(before, s.message(t, m.ID)); diff != "" {
		t.Errorf("the message changed (-before +after):\n%s", diff)
	}
	if n := s.listener.Drain(t); len(n) != 0 {
		t.Errorf("ignored events notified %v", n)
	}
}

func TestIntegration_FiftyConcurrentPostsOfOneEventApplyItOnce(t *testing.T) {
	s := newStored(t)
	m := campaigntest.Message(s.campaign.ID, 1, domain.ChannelSMS, domain.StateAccepted)
	s.env.Insert(t, m)
	body := encode(t, eventFor(m, contract.StatusDelivered))
	header := signing.Sign(smsSecret, s.clock.Now(), body)

	const posts = 50
	recs := make([]*httptest.ResponseRecorder, posts)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range posts {
		wg.Go(func() {
			<-start
			recs[i] = s.post("sms", body, header)
		})
	}
	close(start)
	wg.Wait()

	tally := map[string]int{}
	for i, rec := range recs {
		if rec.Code != http.StatusOK {
			t.Fatalf("post %d: status %d: %s", i, rec.Code, rec.Body)
		}
		tally[resultOf(t, rec)]++
	}
	if want := (map[string]int{"applied": 1, "duplicate": posts - 1}); !cmp.Equal(want, tally) {
		t.Errorf("results = %v, want one applied and %d duplicates", tally, posts-1)
	}
	if n := s.listener.Drain(t); len(n) != 1 {
		t.Errorf("%d notifications, want 1: %v", len(n), n)
	}
	if got := s.counted("sms", "applied"); got != 1 {
		t.Errorf("callbacks_total{sms,applied} = %v, want 1", got)
	}
	if got := s.counted("sms", "duplicate"); got != posts-1 {
		t.Errorf("callbacks_total{sms,duplicate} = %v, want %d", got, posts-1)
	}
}
