package api_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/campaign/api"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
)

// fakeStats is a messaging service's stats endpoint.
type fakeStats struct {
	mu        sync.Mutex
	campaigns []string
	answer    func(ctx context.Context, campaignID string) (contract.Stats, error)
}

func (s *fakeStats) Stats(ctx context.Context, campaignID string) (contract.Stats, error) {
	s.mu.Lock()
	s.campaigns = append(s.campaigns, campaignID)
	answer := s.answer
	s.mu.Unlock()
	return answer(ctx, campaignID)
}

func (s *fakeStats) asked() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.campaigns...)
}

func answers(st contract.Stats) *fakeStats {
	return &fakeStats{answer: func(context.Context, string) (contract.Stats, error) { return st, nil }}
}

func withStats(sms, email api.StatsSource) func(*fixtureOptions) {
	return func(o *fixtureOptions) {
		o.stats = map[domain.Channel]api.StatsSource{}
		if sms != nil {
			o.stats[domain.ChannelSMS] = sms
		}
		if email != nil {
			o.stats[domain.ChannelEmail] = email
		}
		o.statsTimeout = 20 * time.Millisecond
	}
}

type providerStatsJSON struct {
	SMS       *contract.Stats `json:"sms"`
	Email     *contract.Stats `json:"email"`
	CheckedAt string          `json:"checked_at"`
}

// S2 measured at the provider: the report screen shows "duplicates: 0" from
// what the two services themselves counted.
func TestProviderStats_ReportsWhatEachServiceCountedOfTheCampaign(t *testing.T) {
	sms := answers(contract.Stats{Accepted: 120, DuplicateRecipients: 0, MaxPerRecipient: 1, MaxInAnySecond: 93, Replays: contract.ReplayStats{Idempotent: 3}})
	email := answers(contract.Stats{Accepted: 100, DuplicateRecipients: 0, MaxPerRecipient: 1, Faults: contract.FaultStats{AckLost: 2}})
	f := newFixture(t, withStats(sms, email))
	c := f.seed(1, nil)

	rec := f.do(http.MethodGet, "/v1/campaigns/"+c.ID.String()+"/provider-stats", nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
	}
	if diff := cmp.Diff(sorted("sms", "email", "checked_at"), keysOf(t, rec.Body.Bytes())); diff != "" {
		t.Errorf("keys (-want +got):\n%s", diff)
	}
	got := decode[providerStatsJSON](t, rec)
	if got.SMS == nil || got.SMS.Accepted != 120 || got.SMS.Replays.Idempotent != 3 || got.SMS.MaxPerRecipient != 1 {
		t.Errorf("sms = %+v, want what the sms service counted", got.SMS)
	}
	// S1 as the provider saw it travels untouched: the report sets it against
	// the cap.
	if !strings.Contains(rec.Body.String(), `"max_in_any_second":93`) || got.SMS.MaxInAnySecond != 93 {
		t.Errorf("max_in_any_second was not passed through: %s", rec.Body)
	}
	if got.Email == nil || got.Email.Accepted != 100 || got.Email.Faults.AckLost != 2 {
		t.Errorf("email = %+v, want what the email service counted", got.Email)
	}
	if got.CheckedAt != rfc3339(epoch) {
		t.Errorf("checked_at = %q, want the clock's %q", got.CheckedAt, rfc3339(epoch))
	}
	for name, src := range map[string]*fakeStats{"sms": sms, "email": email} {
		if diff := cmp.Diff([]string{c.ID.String()}, src.asked()); diff != "" {
			t.Errorf("%s was asked about (-want +got): the campaign's own id, once\n%s", name, diff)
		}
	}
}

func TestProviderStats_AFailedChannelIsNullAndItsErrorStaysInTheLogs(t *testing.T) {
	sms := answers(contract.Stats{Accepted: 5})
	email := &fakeStats{answer: func(context.Context, string) (contract.Stats, error) {
		return contract.Stats{}, errors.New("dial tcp 10.9.8.7:8090: connect: connection refused")
	}}
	f := newFixture(t, withStats(sms, email))
	c := f.seed(1, nil)

	rec := f.do(http.MethodGet, "/v1/campaigns/"+c.ID.String()+"/provider-stats", nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", rec.Code, rec.Body)
	}
	got := decode[providerStatsJSON](t, rec)
	if got.SMS == nil || got.SMS.Accepted != 5 {
		t.Errorf("sms = %+v, want the healthy channel's numbers", got.SMS)
	}
	if got.Email != nil {
		t.Errorf("email = %+v, want null for the channel that failed", got.Email)
	}
	if !strings.Contains(rec.Body.String(), `"email":null`) {
		t.Errorf("body = %s, want an explicit null for email", rec.Body)
	}
	if strings.Contains(rec.Body.String(), "10.9.8.7") || strings.Contains(rec.Body.String(), "refused") {
		t.Errorf("the error reached the response: %s", rec.Body)
	}
	if logs := f.logs.String(); !strings.Contains(logs, "provider stats") || !strings.Contains(logs, "email") {
		t.Errorf("the failure was not logged with its channel:\n%s", logs)
	}
}

func TestProviderStats_ChannelsWithoutAServiceAreNull(t *testing.T) {
	f := newFixture(t, withStats(answers(contract.Stats{Accepted: 1}), nil))
	c := f.seed(1, nil)

	got := decode[providerStatsJSON](t, f.do(http.MethodGet, "/v1/campaigns/"+c.ID.String()+"/provider-stats", nil))

	if got.SMS == nil || got.Email != nil {
		t.Errorf("sms = %+v, email = %+v, want the one configured channel only", got.SMS, got.Email)
	}
}

// Both calls are made at once: each waits for the other to have started, so
// one after the other the first would wait out its deadline and come back null.
func TestProviderStats_TheTwoServicesAreAskedAtTheSameTime(t *testing.T) {
	aStarted, bStarted := make(chan struct{}), make(chan struct{})
	rendezvous := func(mine, other chan struct{}) *fakeStats {
		return &fakeStats{answer: func(ctx context.Context, _ string) (contract.Stats, error) {
			close(mine)
			select {
			case <-other:
				return contract.Stats{Accepted: 1}, nil
			case <-ctx.Done():
				return contract.Stats{}, ctx.Err()
			}
		}}
	}
	f := newFixture(t, withStats(rendezvous(aStarted, bStarted), rendezvous(bStarted, aStarted)), func(o *fixtureOptions) { o.statsTimeout = 10 * time.Second })
	c := f.seed(1, nil)

	got := decode[providerStatsJSON](t, f.do(http.MethodGet, "/v1/campaigns/"+c.ID.String()+"/provider-stats", nil))

	if got.SMS == nil || got.Email == nil {
		t.Errorf("sms = %+v, email = %+v, want both (they only meet if they run together)", got.SMS, got.Email)
	}
}

// A service that never answers costs the report its deadline and no more, and
// is reported null, even if it ignores its context.
func TestProviderStats_ASlowServiceIsNullAtTheDeadline(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	stuck := &fakeStats{answer: func(context.Context, string) (contract.Stats, error) {
		<-release // deliberately ignores ctx
		return contract.Stats{}, nil
	}}
	f := newFixture(t, withStats(answers(contract.Stats{Accepted: 7}), stuck))
	c := f.seed(1, nil)

	rec := f.do(http.MethodGet, "/v1/campaigns/"+c.ID.String()+"/provider-stats", nil)

	got := decode[providerStatsJSON](t, rec)
	if got.SMS == nil || got.SMS.Accepted != 7 || got.Email != nil {
		t.Errorf("sms = %+v, email = %+v, want the quick one's numbers and null for the stuck one", got.SMS, got.Email)
	}
}

func TestProviderStats_TheDefaultDeadlineIsTwoSeconds(t *testing.T) {
	var remaining time.Duration
	probe := &fakeStats{answer: func(ctx context.Context, _ string) (contract.Stats, error) {
		deadline, ok := ctx.Deadline()
		if !ok {
			return contract.Stats{}, errors.New("no deadline")
		}
		remaining = time.Until(deadline)
		return contract.Stats{Accepted: 1}, nil
	}}
	f := newFixture(t, withStats(probe, nil), func(o *fixtureOptions) { o.statsTimeout = 0 })
	c := f.seed(1, nil)

	got := decode[providerStatsJSON](t, f.do(http.MethodGet, "/v1/campaigns/"+c.ID.String()+"/provider-stats", nil))

	if got.SMS == nil {
		t.Fatal("the source saw no deadline")
	}
	if api.DefaultStatsTimeout != 2*time.Second || remaining <= time.Second || remaining > 2*time.Second {
		t.Errorf("default %s and %s left on the call's context; want a deadline just under 2s away", api.DefaultStatsTimeout, remaining)
	}
}

func TestProviderStats_AnUnknownCampaignIs404AndNoServiceIsAsked(t *testing.T) {
	sms := answers(contract.Stats{})
	f := newFixture(t, withStats(sms, nil))

	for _, id := range []string{uuid.NewString(), "not-a-uuid"} {
		wantProblem(t, f.do(http.MethodGet, "/v1/campaigns/"+id+"/provider-stats", nil), http.StatusNotFound, "not_found")
	}

	if asked := sms.asked(); len(asked) != 0 {
		t.Errorf("the sms service was asked about %v for a campaign that does not exist", asked)
	}
}
