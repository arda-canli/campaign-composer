package callbacks_test

import (
	"context"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/provider"
)

// memCallbacks is the provider's callback queue reduced to memory: it hands
// out what it is given, once, and remembers how each attempt was settled.
type memCallbacks struct {
	mu      sync.Mutex
	pending []provider.Callback
	settled map[string]provider.Settlement
}

func (m *memCallbacks) ClaimCallbacks(_ context.Context, _ contract.Channel, _, _ time.Time, limit int) ([]provider.Callback, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := min(limit, len(m.pending))
	claimed := m.pending[:n]
	m.pending = m.pending[n:]
	return claimed, nil
}

func (m *memCallbacks) SettleCallback(_ context.Context, id string, s provider.Settlement) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.settled[id] = s
	return true, nil
}

func (m *memCallbacks) CountCallbackBacklog(context.Context, contract.Channel) (int, error) {
	return 0, nil
}

// The unit tests build events by hand; this one lets the provider's own
// dispatcher produce, sign and post them, so the two services are proven to
// agree on the wire format (field names, timestamp format, signature header,
// content type) and not only on what each believes it sends.
func TestInterop_TheProvidersDispatcherIsUnderstoodByTheIntake(t *testing.T) {
	s := newStored(t)
	delivered := campaigntest.Message(s.campaign.ID, 1, domain.ChannelSMS, domain.StateAccepted)
	failed := campaigntest.Message(s.campaign.ID, 2, domain.ChannelSMS, domain.StateAccepted)
	s.env.Insert(t, delivered, failed)
	updated := epoch.Add(-90 * time.Second).Add(123456 * time.Microsecond) // sub-second, as Postgres timestamps are

	callback := func(providerID string, key uuid.UUID, status, code string) provider.Callback {
		return provider.Callback{
			ID: providerID, Channel: contract.ChannelSMS, IdempotencyKey: key.String(), Status: status,
			ErrorCode: code, UpdatedAt: updated,
		}
	}
	callbacks := []provider.Callback{
		callback("sms_1", delivered.ID, contract.StatusDelivered, ""),
		callback("sms_2", failed.ID, contract.StatusUndelivered, "carrier_rejected"),
		callback("sms_3", uuid.New(), contract.StatusDelivered, ""), // a message we never sent
	}
	queue := &memCallbacks{pending: append([]provider.Callback(nil), callbacks...), settled: map[string]provider.Settlement{}}

	srv := httptest.NewServer(s.mux)
	t.Cleanup(srv.Close)
	d, err := provider.NewDispatcher(provider.DispatcherOptions{
		Channel: contract.ChannelSMS, Store: queue, Clock: s.clock, URL: srv.URL + "/internal/delivery-events/sms",
		Secret: config.Secret(smsSecret), Policy: provider.DefaultCallbackPolicy(), Workers: 2, Timeout: 5 * time.Second,
		Lease: 30 * time.Second, MaxAttempts: 3, Metrics: provider.NewLifecycleMetrics(prometheus.NewRegistry(), contract.ChannelSMS),
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := d.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}

	for id, st := range queue.settled {
		if st.State != provider.CallbackDelivered {
			t.Errorf("callback %s settled as %q, want delivered (the intake must answer 2xx)", id, st.State)
		}
	}
	if len(queue.settled) != len(callbacks) {
		t.Fatalf("%d callbacks settled, want %d", len(queue.settled), len(callbacks))
	}
	if got := s.message(t, delivered.ID); got.State != domain.StateDelivered || got.ProviderMessageID != "sms_1" ||
		got.FinishedAt == nil || !got.FinishedAt.Equal(updated) {
		t.Errorf("delivered message = %s / %q / %v, want delivered by sms_1 at %v", got.State, got.ProviderMessageID, got.FinishedAt, updated)
	}
	if got := s.message(t, failed.ID); got.State != domain.StateUndelivered || got.ErrorCode != "carrier_rejected" {
		t.Errorf("failed message = %s / %q, want undelivered with carrier_rejected", got.State, got.ErrorCode)
	}

	// The provider resends after a lost answer; the same events come again.
	queue.pending = append(queue.pending, callbacks[:2]...)
	if _, err := d.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := s.counted("sms", "duplicate"); n != 2 {
		t.Errorf("callbacks_total{sms,duplicate} = %v after the resend, want 2", n)
	}
	if n := s.counted("sms", "applied"); n != 2 {
		t.Errorf("callbacks_total{sms,applied} = %v, want 2", n)
	}
}
