package provider_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/provider"
)

// scriptedFaults plays a fixed sequence of faults, then FaultNone, and counts
// how often it was asked: the tests of the stage order need to know whether a
// request reached the fault stage at all.
type scriptedFaults struct {
	mu    sync.Mutex
	seq   []provider.Fault
	calls int
}

func (s *scriptedFaults) Next() provider.Fault {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if len(s.seq) == 0 {
		return provider.FaultNone
	}
	f := s.seq[0]
	s.seq = s.seq[1:]
	return f
}

func (s *scriptedFaults) asked() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// sleeper records the pauses the mock asked for instead of waiting them out.
type sleeper struct {
	mu    sync.Mutex
	slept []time.Duration
	err   error
}

func (s *sleeper) Sleep(_ context.Context, d time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.slept = append(s.slept, d)
	return s.err
}

func (s *sleeper) all() []time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]time.Duration(nil), s.slept...)
}

// mockSetup is what a test says about its mock. The defaults are quiet: no
// latency, a limit nobody reaches and no faults, so a test turns on only what
// it is about.
type mockSetup struct {
	rateLimit              int
	latencyMin, latencyMax time.Duration
	seed                   uint64
	faults                 []provider.Fault
	sleepErr               error
}

type mockFixture struct {
	t *testing.T
	*serviceFixture
	reg    *prometheus.Registry
	sleeps *sleeper
	faults *scriptedFaults
}

func newMockService(t *testing.T, ch contract.Channel, ms mockSetup) *mockFixture {
	t.Helper()
	mf := &mockFixture{t: t, reg: prometheus.NewRegistry(), sleeps: &sleeper{err: ms.sleepErr}, faults: &scriptedFaults{seq: ms.faults}}
	mf.serviceFixture = newServiceWith(t, ch, func(o *provider.ServiceOptions) {
		limit := ms.rateLimit
		if limit == 0 {
			limit = 100000
		}
		m, err := provider.NewMock(provider.MockOptions{
			Channel: ch, Clock: o.Clock, Sleep: mf.sleeps.Sleep, Seed: ms.seed,
			LatencyMin: ms.latencyMin, LatencyMax: ms.latencyMax, RateLimit: limit,
			Faults: mf.faults, Metrics: provider.NewMockMetrics(mf.reg, ch),
		})
		if err != nil {
			t.Fatal(err)
		}
		o.Mock = m
	})
	return mf
}

var emailReq = contract.SendRequest{To: "elif@example.com", Subject: "Merhaba", Text: "Selam", Tags: map[string]string{"campaign_id": "camp-1"}}

func (f *serviceFixture) sendKey(t *testing.T, key string) (provider.SendResult, error) {
	t.Helper()
	return f.svc.Send(t.Context(), key, smsReq)
}

func asRateLimited(t *testing.T, err error) *provider.RateLimitedError {
	t.Helper()
	var rl *provider.RateLimitedError
	if !errors.As(err, &rl) {
		t.Fatalf("err = %v (%T), want *RateLimitedError", err, err)
	}
	return rl
}

func asFault(t *testing.T, err error) *provider.FaultError {
	t.Helper()
	var fe *provider.FaultError
	if !errors.As(err, &fe) {
		t.Fatalf("err = %v (%T), want *FaultError", err, err)
	}
	return fe
}

func (f *mockFixture) metric(name string, labels map[string]string) float64 {
	return metric(f.t, f.reg, name, labels)
}

func TestNewMockRejectsBadOptions(t *testing.T) {
	ok := provider.MockOptions{Channel: contract.ChannelSMS, RateLimit: 120, Metrics: provider.NewMockMetrics(prometheus.NewRegistry(), contract.ChannelSMS)}
	for name, mutate := range map[string]func(*provider.MockOptions){
		"unknown channel":    func(o *provider.MockOptions) { o.Channel = "fax" },
		"no metrics":         func(o *provider.MockOptions) { o.Metrics = nil },
		"limit zero":         func(o *provider.MockOptions) { o.RateLimit = 0 },
		"limit too high":     func(o *provider.MockOptions) { o.RateLimit = 100001 },
		"latency min > max":  func(o *provider.MockOptions) { o.LatencyMin, o.LatencyMax = time.Second, time.Millisecond },
		"negative latency":   func(o *provider.MockOptions) { o.LatencyMin = -time.Millisecond },
		"fault rate above 1": func(o *provider.MockOptions) { o.FaultRates.AckLost = 2 },
	} {
		o := ok
		o.Metrics = provider.NewMockMetrics(prometheus.NewRegistry(), contract.ChannelSMS)
		mutate(&o)
		if _, err := provider.NewMock(o); err == nil {
			t.Errorf("%s: NewMock succeeded", name)
		}
	}
	if _, err := provider.NewMock(ok); err != nil {
		t.Errorf("valid options: %v", err)
	}
}

func TestMockLimiterRefusesBeyondTheBurstWithRetryAfter(t *testing.T) {
	f := newMockService(t, contract.ChannelSMS, mockSetup{rateLimit: 10}) // burst 1

	var accepted, limited int
	for i := range 30 {
		_, err := f.sendKey(t, fmt.Sprintf("key-%d", i))
		if err == nil {
			accepted++
			continue
		}
		rl := asRateLimited(t, err)
		limited++
		if rl.RetryAfterSeconds() < 1 || rl.Source != "limiter" {
			t.Errorf("refusal = %+v (Retry-After %ds), want source limiter and at least 1s", rl, rl.RetryAfterSeconds())
		}
	}

	if accepted != 1 || limited != 29 {
		t.Errorf("accepted %d, limited %d of 30 at one instant with limit 10/s, want 1 and 29", accepted, limited)
	}
	if f.store.inserts != 1 {
		t.Errorf("%d messages stored, want only the accepted one: a refused request stores nothing", f.store.inserts)
	}
	f.clk.Advance(time.Second)
	if _, err := f.sendKey(t, "after-a-second"); err != nil {
		t.Errorf("a request one second later: %v", err)
	}
	if got := f.metric("provider_rate_limited_total", map[string]string{"source": "limiter"}); got != 29 {
		t.Errorf("provider_rate_limited_total{source=limiter} = %v, want 29", got)
	}
}

func TestMockReplayedKeyIsAnsweredWithAnEmptyBucketAndTakesNoToken(t *testing.T) {
	f := newMockService(t, contract.ChannelSMS, mockSetup{rateLimit: 100}) // burst 10

	// Spend half the burst on five messages...
	for i := range 5 {
		if _, err := f.sendKey(t, fmt.Sprintf("key-%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	// ...replay them far more often than the burst: a replay must not take
	// a token, or retries after a lost acknowledgement would be throttled for
	// something the provider already did.
	for round := range 20 {
		for i := range 5 {
			res, err := f.sendKey(t, fmt.Sprintf("key-%d", i))
			if err != nil || !res.Replayed {
				t.Fatalf("round %d replay of key-%d: replayed=%v err=%v", round, i, res.Replayed, err)
			}
		}
	}
	// The other five tokens are still there, and only five.
	for i := range 5 {
		if _, err := f.sendKey(t, fmt.Sprintf("new-%d", i)); err != nil {
			t.Fatalf("new key %d after the replays: %v (the replays took tokens)", i, err)
		}
	}
	_ = asRateLimited(t, errOf(f.sendKey(t, "new-5")))

	// And a replay is still answered when the bucket is empty.
	if res, err := f.sendKey(t, "key-0"); err != nil || !res.Replayed {
		t.Errorf("replay with an empty bucket: replayed=%v err=%v, want a 202 replay", res.Replayed, err)
	}
}

func errOf(_ provider.SendResult, err error) error { return err }

func TestMockConcurrentFirstRequestsForOneKeyStoreOneMessage(t *testing.T) {
	f := newMockService(t, contract.ChannelSMS, mockSetup{rateLimit: 100}) // burst 10

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		created int
	)
	for range 60 {
		wg.Go(func() {
			res, err := f.sendKey(t, "same-key")
			mu.Lock()
			defer mu.Unlock()
			if err == nil && !res.Replayed {
				created++
			}
		})
	}
	wg.Wait()

	// Two first requests can both pass the key check before either stores;
	// each then pays a token, which costs the bucket at most one token more
	// than necessary but can never store the message twice.
	if created != 1 || f.store.inserts < 1 {
		t.Errorf("created %d times, want exactly 1", created)
	}
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	if len(f.store.byID) != 1 {
		t.Errorf("%d messages stored for one key, want 1", len(f.store.byID))
	}
}

func TestMockStagesRunInOrderLatencyLimiterFaultsValidation(t *testing.T) {
	f := newMockService(t, contract.ChannelSMS, mockSetup{
		rateLimit: 10, latencyMin: 40 * time.Millisecond, latencyMax: 40 * time.Millisecond,
		faults: []provider.Fault{provider.Fault5xx, provider.Fault5xx},
	})
	if _, err := f.sendKey(t, "first"); err == nil {
		t.Fatal("the scripted 5xx did not fire") // also takes the only token
	}

	// The bucket is empty, so this invalid request meets the limiter before
	// validation: a provider's edge refuses by rate before it reads a body.
	_, err := f.svc.Send(t.Context(), "second", contract.SendRequest{To: "not-a-phone", Body: "x"})
	_ = asRateLimited(t, err)

	if got := f.faults.asked(); got != 1 {
		t.Errorf("the fault stage was asked %d times, want 1: a request the limiter refuses never reaches it", got)
	}
	if got := f.sleeps.all(); len(got) != 2 || got[0] != 40*time.Millisecond || got[1] != 40*time.Millisecond {
		t.Errorf("sleeps = %v, want latency before the limiter on both requests", got)
	}

	// Once the limiter lets it through, the fault stage runs before
	// validation too: the second scripted 5xx fires for an invalid request.
	f.clk.Advance(time.Second)
	_, err = f.svc.Send(t.Context(), "third", contract.SendRequest{To: "not-a-phone", Body: "x"})
	if fe := asFault(t, err); fe.Kind != provider.Fault5xx {
		t.Errorf("kind = %v, want 5xx", fe.Kind)
	}
	var rej *provider.RejectError
	f.clk.Advance(time.Second)
	if _, err := f.svc.Send(t.Context(), "fourth", contract.SendRequest{To: "not-a-phone", Body: "x"}); !errors.As(err, &rej) || rej.Code != contract.CodeInvalidRecipient || rej.Status() != http.StatusUnprocessableEntity {
		t.Errorf("with the script exhausted an invalid recipient gives %v, want the ordinary 422 invalid_recipient", err)
	}
}

func TestMockInvalidKeyIsRefusedBeforeAnyMockStage(t *testing.T) {
	f := newMockService(t, contract.ChannelSMS, mockSetup{rateLimit: 10, latencyMin: time.Millisecond, latencyMax: time.Millisecond})

	_, err := f.svc.Send(t.Context(), "bad key!", smsReq)

	var rej *provider.RejectError
	if !errors.As(err, &rej) || rej.Code != contract.CodeKeyInvalid {
		t.Fatalf("err = %v, want idempotency_key_invalid", err)
	}
	if len(f.sleeps.all()) != 0 || f.faults.asked() != 0 {
		t.Error("a request without a usable key reached the mock stages")
	}
	if _, err := f.sendKey(t, "k"); err != nil {
		t.Errorf("the bad-key request used up the only token: %v", err)
	}
}

func TestMockRandom429CarriesRetryAfterOneAndStoresNothing(t *testing.T) {
	f := newMockService(t, contract.ChannelSMS, mockSetup{faults: []provider.Fault{provider.Fault429}})

	_, err := f.sendKey(t, "k")

	rl := asRateLimited(t, err)
	if rl.Source != "random" || rl.RetryAfterSeconds() != 1 {
		t.Errorf("fault 429 = %+v (Retry-After %ds), want source random and Retry-After 1", rl, rl.RetryAfterSeconds())
	}
	if f.store.inserts != 0 {
		t.Errorf("%d inserts, want 0: a refused request stores nothing", f.store.inserts)
	}
	if got := f.metric("provider_rate_limited_total", map[string]string{"source": "random"}); got != 1 {
		t.Errorf("rate_limited{random} = %v, want 1", got)
	}
	if got := f.metric("provider_faults_injected_total", map[string]string{"kind": "429"}); got != 1 {
		t.Errorf("faults_injected{429} = %v, want 1", got)
	}
	if res, err := f.sendKey(t, "k"); err != nil || res.Replayed {
		t.Errorf("the retry = replayed %v, err %v, want a first acceptance", res.Replayed, err)
	}
}

// Row 4: a 5xx happens before anything is stored, so the retry is not a replay.
func TestMock5xxStoresNothingAndTheRetryIsAFirstAcceptance(t *testing.T) {
	f := newMockService(t, contract.ChannelSMS, mockSetup{faults: []provider.Fault{provider.Fault5xx}})

	_, err := f.sendKey(t, "k")

	if fe := asFault(t, err); fe.Kind != provider.Fault5xx {
		t.Errorf("kind = %v, want 5xx", fe.Kind)
	}
	if f.store.inserts != 0 {
		t.Fatalf("%d inserts after a 5xx, want 0", f.store.inserts)
	}
	res, err := f.sendKey(t, "k")
	if err != nil {
		t.Fatal(err)
	}
	if res.Replayed {
		t.Error("the retry after a 5xx was a replay, want a first acceptance: nothing had been stored")
	}
	if got := f.metric("provider_faults_injected_total", map[string]string{"kind": "5xx"}); got != 1 {
		t.Errorf("faults_injected{5xx} = %v, want 1", got)
	}
}

// Row 3: the message is accepted and stored, the caller is told it failed.
func TestMockAckLostStoresTheMessageThenFailsAndTheRetryIsAReplay(t *testing.T) {
	f := newMockService(t, contract.ChannelSMS, mockSetup{faults: []provider.Fault{provider.FaultAckLost}})

	_, err := f.sendKey(t, "k")

	if fe := asFault(t, err); fe.Kind != provider.FaultAckLost {
		t.Errorf("kind = %v, want ack_lost", fe.Kind)
	}
	f.store.mu.Lock()
	var stored provider.Record
	for _, r := range f.store.byID {
		stored = r
	}
	n := len(f.store.byID)
	f.store.mu.Unlock()
	if n != 1 || !stored.AckLost {
		t.Fatalf("stored %d messages, last %+v; want one, marked AckLost", n, stored)
	}

	res, err := f.sendKey(t, "k")
	if err != nil || !res.Replayed || res.Response.ID != stored.ID {
		t.Fatalf("the retry = %+v, %v; want a replay of %s", res, err, stored.ID)
	}
	if f.store.replays[stored.ID] != 1 {
		t.Errorf("replay recorded %d times, want 1", f.store.replays[stored.ID])
	}
	if got := f.metric("provider_faults_injected_total", map[string]string{"kind": "ack_lost"}); got != 1 {
		t.Errorf("faults_injected{ack_lost} = %v, want 1", got)
	}
}

func TestMockFaultsDoNotApplyToReplays(t *testing.T) {
	f := newMockService(t, contract.ChannelSMS, mockSetup{})
	if _, err := f.sendKey(t, "k"); err != nil {
		t.Fatal(err)
	}
	asked := f.faults.asked()
	f.faults.mu.Lock()
	f.faults.seq = []provider.Fault{provider.Fault5xx, provider.Fault429, provider.FaultAckLost}
	f.faults.mu.Unlock()

	for range 3 {
		if res, err := f.sendKey(t, "k"); err != nil || !res.Replayed {
			t.Fatalf("replay = %+v, %v; want a clean replay: the idempotency cache answers before faults", res, err)
		}
	}
	if got := f.faults.asked(); got != asked {
		t.Errorf("%d fault draws for 3 replays, want none", got-asked)
	}
}

func TestMockAckLostFlagIsNotSetWhenAnotherRequestStoredTheKeyFirst(t *testing.T) {
	f := newMockService(t, contract.ChannelSMS, mockSetup{})
	if _, err := f.sendKey(t, "k"); err != nil {
		t.Fatal(err)
	}
	// This request decides to lose its acknowledgement, but it will find the
	// key already stored (it slipped past the key check before the first
	// insert landed). It created nothing, so there is nothing to lose.
	f.store.hideKeyFromHasKey("k")
	f.faults.mu.Lock()
	f.faults.seq = []provider.Fault{provider.FaultAckLost}
	f.faults.mu.Unlock()

	res, err := f.sendKey(t, "k")

	if err != nil || !res.Replayed {
		t.Fatalf("send = %+v, %v; want a plain replay", res, err)
	}
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	for _, r := range f.store.byID {
		if r.AckLost {
			t.Error("the stored message was marked AckLost by a request that did not create it")
		}
	}
	if got := f.metric("provider_faults_injected_total", map[string]string{"kind": "ack_lost"}); got != 0 {
		t.Errorf("faults_injected{ack_lost} = %v, want 0", got)
	}
}

func TestMockLatencyIsSeededAndWithinTheRange(t *testing.T) {
	run := func(seed uint64) []time.Duration {
		f := newMockService(t, contract.ChannelSMS, mockSetup{seed: seed, latencyMin: 20 * time.Millisecond, latencyMax: 120 * time.Millisecond})
		for i := range 200 {
			if _, err := f.sendKey(t, fmt.Sprintf("k%d", i)); err != nil {
				t.Fatal(err)
			}
		}
		return f.sleeps.all()
	}

	a, b, c := run(1), run(1), run(2)

	if len(a) != 200 {
		t.Fatalf("%d sleeps for 200 requests, want one each", len(a))
	}
	var lo, hi = time.Hour, time.Duration(0)
	for i, d := range a {
		if d < 20*time.Millisecond || d > 120*time.Millisecond {
			t.Fatalf("sleep %d = %v, outside [20ms, 120ms]", i, d)
		}
		lo, hi = min(lo, d), max(hi, d)
		if b[i] != d {
			t.Fatalf("the same seed gave %v and %v for request %d", d, b[i], i)
		}
	}
	if hi-lo < 60*time.Millisecond {
		t.Errorf("latencies span only %v..%v, want them spread over the range", lo, hi)
	}
	var differs bool
	for i := range a {
		differs = differs || a[i] != c[i]
	}
	if !differs {
		t.Error("seeds 1 and 2 gave the same latencies")
	}
}

func TestMockWithNoLatencyNeverSleeps(t *testing.T) {
	f := newMockService(t, contract.ChannelSMS, mockSetup{})
	for i := range 20 {
		if _, err := f.sendKey(t, fmt.Sprintf("k%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if got := f.sleeps.all(); len(got) != 0 {
		t.Errorf("slept %v with latency 0, want no sleeps", got)
	}
	if got := f.metric("provider_faults_injected_total", map[string]string{"kind": "latency"}); got != 0 {
		t.Errorf("faults_injected{latency} = %v, want 0", got)
	}
}

func TestMockReplaysPayTheLatencyToo(t *testing.T) {
	f := newMockService(t, contract.ChannelSMS, mockSetup{latencyMin: 5 * time.Millisecond, latencyMax: 5 * time.Millisecond})
	for range 3 {
		if _, err := f.sendKey(t, "k"); err != nil {
			t.Fatal(err)
		}
	}
	if got := f.sleeps.all(); len(got) != 3 {
		t.Errorf("%d sleeps for 3 requests (one of them first), want 3", len(got))
	}
	if got := f.metric("provider_faults_injected_total", map[string]string{"kind": "latency"}); got != 3 {
		t.Errorf("faults_injected{latency} = %v, want 3", got)
	}
}

func TestMockSleepFailureAbortsTheRequestBeforeStoring(t *testing.T) {
	f := newMockService(t, contract.ChannelSMS, mockSetup{
		latencyMin: time.Millisecond, latencyMax: time.Millisecond, sleepErr: context.Canceled,
	})

	_, err := f.sendKey(t, "k")

	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want it to wrap context.Canceled", err)
	}
	if f.store.inserts != 0 {
		t.Errorf("%d inserts, want 0 for a request cancelled while it waited", f.store.inserts)
	}
}

func TestMockMagicInvalidRecipientsAreRefusedWith400AndNeverStored(t *testing.T) {
	tests := []struct {
		name   string
		ch     contract.Channel
		req    contract.SendRequest
		detail string
	}{
		{"sms +90500 ending 0000", contract.ChannelSMS, contract.SendRequest{To: "+905001230000", Body: "Merhaba"}, "21211 invalid 'To' number"},
		{"email invalid@", contract.ChannelEmail, contract.SendRequest{To: "invalid@example.com", Subject: "S", Text: "T"}, "Invalid `to` field."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newMockService(t, tc.ch, mockSetup{})

			_, err := f.svc.Send(t.Context(), "k", tc.req)

			var rej *provider.RejectError
			if !errors.As(err, &rej) {
				t.Fatalf("err = %v, want *RejectError", err)
			}
			if rej.Code != contract.CodeInvalidRecipient || rej.Status() != http.StatusBadRequest || !strings.HasPrefix(rej.Detail, tc.detail) {
				t.Errorf("rejection = %q %d %q, want invalid_recipient 400 %q...", rej.Code, rej.Status(), rej.Detail, tc.detail)
			}
			if len(rej.Fields) != 1 || rej.Fields[0].Field != "to" {
				t.Errorf("fields = %+v, want one error on \"to\"", rej.Fields)
			}
			if f.store.inserts != 0 {
				t.Errorf("%d inserts, want 0: a magic invalid recipient is never accepted", f.store.inserts)
			}
			if got := f.metric("provider_magic_total", map[string]string{"kind": "invalid_recipient"}); got != 1 {
				t.Errorf("provider_magic_total{invalid_recipient} = %v, want 1", got)
			}
		})
	}
}

func TestMockMagicUndeliverableRecipientsAreAcceptedAndCounted(t *testing.T) {
	for _, tc := range []struct {
		ch  contract.Channel
		req contract.SendRequest
	}{
		{contract.ChannelSMS, contract.SendRequest{To: "+905001230001", Body: "Merhaba"}},
		{contract.ChannelEmail, contract.SendRequest{To: "bounce@example.com", Subject: "S", Text: "T"}},
	} {
		t.Run(string(tc.ch), func(t *testing.T) {
			f := newMockService(t, tc.ch, mockSetup{})

			res, err := f.svc.Send(t.Context(), "k", tc.req)
			if err != nil || res.Replayed {
				t.Fatalf("send = %+v, %v; want a normal acceptance", res, err)
			}
			if _, err := f.svc.Send(t.Context(), "k", tc.req); err != nil {
				t.Fatal(err)
			}
			if got := f.metric("provider_magic_total", map[string]string{"kind": "undeliverable"}); got != 1 {
				t.Errorf("provider_magic_total{undeliverable} = %v, want 1 (the replay is not a new message)", got)
			}
		})
	}
}

func TestMockMagicLooksAtTheRecipientOnlyAfterTheFormatIsValid(t *testing.T) {
	f := newMockService(t, contract.ChannelSMS, mockSetup{})
	// Not E.164 (no "+"), but it has the reserved digits and ends in 0000.
	_, err := f.svc.Send(t.Context(), "k", contract.SendRequest{To: "905001230000", Body: "x"})
	var rej *provider.RejectError
	if !errors.As(err, &rej) || rej.Status() != http.StatusUnprocessableEntity {
		t.Errorf("err = %v, want the ordinary 422 for a malformed number", err)
	}
	if got := f.metric("provider_magic_total", map[string]string{"kind": "invalid_recipient"}); got != 0 {
		t.Errorf("a malformed number counted as magic: %v", got)
	}
}

func TestServiceWithoutAMockBehavesAsBefore(t *testing.T) {
	f := newService(t, contract.ChannelSMS) // prod mode: no mock
	// A "magic" number is an ordinary number to the plain service.
	if res, err := f.svc.Send(t.Context(), "k", contract.SendRequest{To: "+905001230000", Body: "x"}); err != nil || res.Replayed {
		t.Errorf("send to a reserved +90500...0000 number = %+v, %v; want it accepted", res, err)
	}
	for range 50 {
		if res, err := f.svc.Send(t.Context(), "k", smsReq); err != nil && res.Replayed {
			t.Fatal(err)
		}
	}
	if len(f.store.replays) != 0 {
		t.Errorf("replays were counted without a mock: %v", f.store.replays)
	}
}

func TestMockKeyReuseWithADifferentRequestIsNotCountedAsAReplay(t *testing.T) {
	f := newMockService(t, contract.ChannelSMS, mockSetup{})
	first, err := f.sendKey(t, "k")
	if err != nil {
		t.Fatal(err)
	}

	other := smsReq
	other.Body = "something else"
	_, err = f.svc.Send(t.Context(), "k", other)

	var rej *provider.RejectError
	if !errors.As(err, &rej) || rej.Code != contract.CodeKeyReused {
		t.Fatalf("err = %v, want idempotency_key_reused", err)
	}
	if f.store.replays[first.Response.ID] != 0 {
		t.Error("a rejected reuse of the key was counted as a replay")
	}
	if _, err := f.sendKey(t, "k"); err != nil {
		t.Fatal(err)
	}
	if f.store.replays[first.Response.ID] != 1 {
		t.Errorf("replays = %d, want 1 for the one real replay", f.store.replays[first.Response.ID])
	}
}

func TestMockSurfacesStoreFailuresOfTheKeyLookup(t *testing.T) {
	f := newMockService(t, contract.ChannelSMS, mockSetup{})
	f.store.failErr = errors.New("db down")
	if _, err := f.sendKey(t, "k"); err == nil {
		t.Fatal("a failing store must fail the request, not be mistaken for 'key not stored'")
	}
}

func TestMockEmailRateLimitDetailIsInResendStyleAndSMSInTwilioStyle(t *testing.T) {
	for _, tc := range []struct {
		ch   contract.Channel
		req  contract.SendRequest
		want string
	}{
		{contract.ChannelSMS, smsReq, "20429 Too Many Requests"},
		{contract.ChannelEmail, emailReq, "Too many requests. You can only make 10 requests per second."},
	} {
		t.Run(string(tc.ch), func(t *testing.T) {
			f := newMockService(t, tc.ch, mockSetup{rateLimit: 10})
			if _, err := f.svc.Send(t.Context(), "a", tc.req); err != nil {
				t.Fatal(err)
			}
			_, err := f.svc.Send(t.Context(), "b", tc.req)
			if rl := asRateLimited(t, err); !strings.HasPrefix(rl.Detail, tc.want) {
				t.Errorf("detail = %q, want it to start with %q", rl.Detail, tc.want)
			}
		})
	}
}

func TestRateLimitedErrorRetryAfterIsWholeSecondsRoundedUpWithAMinimumOfOne(t *testing.T) {
	for _, tc := range []struct {
		wait time.Duration
		want int
	}{
		{0, 1},
		{time.Millisecond, 1},
		{999 * time.Millisecond, 1},
		{time.Second, 1},
		{time.Second + time.Millisecond, 2},
		{1500 * time.Millisecond, 2},
		{2 * time.Second, 2},
		{59*time.Second + time.Nanosecond, 60},
	} {
		if got := (&provider.RateLimitedError{RetryAfter: tc.wait}).RetryAfterSeconds(); got != tc.want {
			t.Errorf("RetryAfterSeconds(%v) = %d, want %d", tc.wait, got, tc.want)
		}
	}
}

func TestMockSMSMagicAppliesOnlyUnderTheReservedPrefix(t *testing.T) {
	tests := []struct {
		to          string
		wantInvalid bool
		wantMagic   float64 // provider_magic_total{undeliverable}
	}{
		{"+905001230000", true, 0},
		{"+905001230001", false, 1},
		{"+905001230002", false, 0},
		// +90555 is the crm seed's range: the same endings are ordinary there.
		{"+905551230000", false, 0},
		{"+905551230001", false, 0},
		{"+905011230000", false, 0},
		{"+441234560000", false, 0},
	}
	for _, tc := range tests {
		t.Run(tc.to, func(t *testing.T) {
			f := newMockService(t, contract.ChannelSMS, mockSetup{})

			_, err := f.svc.Send(t.Context(), "k", contract.SendRequest{To: tc.to, Body: "x"})

			var rej *provider.RejectError
			if gotInvalid := errors.As(err, &rej); gotInvalid != tc.wantInvalid || (!gotInvalid && err != nil) {
				t.Fatalf("Send to %s = %v; want refused=%v", tc.to, err, tc.wantInvalid)
			}
			if got := f.metric("provider_magic_total", map[string]string{"kind": "undeliverable"}); got != tc.wantMagic {
				t.Errorf("provider_magic_total{undeliverable} = %v, want %v", got, tc.wantMagic)
			}
		})
	}
}
