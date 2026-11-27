package provider

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
)

// MockOptions configures NewMock.
type MockOptions struct {
	// Channel is the one channel this process serves; it only selects the
	// provider whose wording the refusals imitate.
	Channel contract.Channel
	// Clock feeds the rate limiter; nil means the system clock.
	Clock clock.Clock
	// Sleep waits for d or until ctx ends, returning ctx's error then. Nil
	// means a real timer; tests pass a recorder so no test ever sleeps.
	Sleep func(ctx context.Context, d time.Duration) error
	// Seed selects the pseudo-random streams of the latency and (unless
	// Faults is set) the faults.
	Seed uint64
	// LatencyMin and LatencyMax bound the delay added to every request, both
	// inclusive. Both zero means no latency.
	LatencyMin, LatencyMax time.Duration
	// RateLimit is the mock's own limit in requests per second, 1 to 100000;
	// the burst is Burst(RateLimit).
	RateLimit int
	// FaultRates are the probabilities of the random faults. They are
	// ignored when Faults is set.
	FaultRates FaultRates
	// Faults overrides the seeded injector. Tests use it to script a fault
	// sequence; production leaves it nil.
	Faults  Faults
	Metrics *MockMetrics
}

// Mock is the behaviour that makes a mock-mode service act like a real
// provider under load: latency, its own rate limit, random faults, and the
// counters that prove afterwards what happened. Service calls its stages in a
// fixed order (see the package comment). It is safe for concurrent use.
type Mock struct {
	channel contract.Channel
	limit   int
	sleep   func(context.Context, time.Duration) error
	limiter *RateLimiter
	faults  Faults
	metrics *MockMetrics
	counts  mockCounts

	latMin, latMax time.Duration
	latMu          sync.Mutex
	latRng         *rand.Rand
}

// NewMock validates o and returns a Mock.
func NewMock(o MockOptions) (*Mock, error) {
	switch {
	case !o.Channel.Valid():
		return nil, fmt.Errorf("provider: invalid channel %q", o.Channel)
	case o.Metrics == nil:
		return nil, errors.New("provider: a mock needs metrics")
	case o.LatencyMin < 0 || o.LatencyMax < 0:
		return nil, fmt.Errorf("provider: latency must not be negative (got %v..%v)", o.LatencyMin, o.LatencyMax)
	case o.LatencyMin > o.LatencyMax:
		return nil, fmt.Errorf("provider: latency minimum %v exceeds its maximum %v", o.LatencyMin, o.LatencyMax)
	}
	clk := o.Clock
	if clk == nil {
		clk = clock.Real{}
	}
	limiter, err := NewRateLimiter(clk, o.RateLimit)
	if err != nil {
		return nil, err
	}
	faults := o.Faults
	if faults == nil {
		if faults, err = NewFaultInjector(o.Seed, o.FaultRates); err != nil {
			return nil, err
		}
	}
	m := &Mock{
		channel: o.Channel, limit: o.RateLimit, sleep: o.Sleep, limiter: limiter, faults: faults, metrics: o.Metrics,
		latMin: o.LatencyMin, latMax: o.LatencyMax,
		latRng: rand.New(rand.NewPCG(o.Seed, latencyStream)), //nolint:gosec // G404: seeded simulation noise, determinism is the requirement
	}
	if m.sleep == nil {
		m.sleep = sleepContext
	}
	m.counts.rejected = map[string]int64{}
	return m, nil
}

// sleepContext waits for d or until ctx ends.
func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// RateLimitedError is a request the mock refuses with 429. The limiter's own
// refusals and the random ones look the same to the caller, as they do with a
// real provider.
type RateLimitedError struct {
	// RetryAfter is how long until the request could succeed.
	RetryAfter time.Duration
	// Source is "limiter" or "random".
	Source string
	// Detail is the provider-style explanation sent in the problem document.
	Detail string
}

// Error implements error.
func (e *RateLimitedError) Error() string {
	return fmt.Sprintf("rate limited (%s): retry after %v", e.Source, e.RetryAfter)
}

// RetryAfterSeconds is the Retry-After header value: whole seconds, rounded
// up, and at least 1, because the header has no sub-second form and 0 would
// invite an immediate retry into the same refusal.
func (e *RateLimitedError) RetryAfterSeconds() int {
	secs := int((e.RetryAfter + time.Second - 1) / time.Second)
	return max(secs, 1)
}

// FaultError is an injected failure the caller sees as a 503: either nothing
// happened (Fault5xx) or the message was stored but the acknowledgement is
// lost (FaultAckLost). The caller cannot tell which, and must retry with the
// same Idempotency-Key.
type FaultError struct{ Kind Fault }

// Error implements error.
func (e *FaultError) Error() string {
	if e.Kind == FaultAckLost {
		return "injected fault: the message was accepted but the acknowledgement was lost"
	}
	return "injected fault: service unavailable"
}

// pause is stage 1: the latency every request pays, replays and refusals
// included, as with a real provider.
func (m *Mock) pause(ctx context.Context) error {
	d := m.nextLatency()
	if d <= 0 {
		return nil
	}
	m.metrics.faults.WithLabelValues(faultKindLatency).Inc()
	if err := m.sleep(ctx, d); err != nil {
		return fmt.Errorf("mock latency: %w", err)
	}
	return nil
}

func (m *Mock) nextLatency() time.Duration {
	if m.latMax <= 0 {
		return 0
	}
	if m.latMax == m.latMin {
		return m.latMin
	}
	m.latMu.Lock()
	defer m.latMu.Unlock()
	return m.latMin + time.Duration(m.latRng.Int64N(int64(m.latMax-m.latMin)+1))
}

// takeToken is stage 2: the mock's own rate limit.
func (m *Mock) takeToken() error {
	ok, wait := m.limiter.Allow()
	if ok {
		return nil
	}
	m.counts.limiter.Add(1)
	m.metrics.limited.WithLabelValues(sourceLimiter).Inc()
	return &RateLimitedError{RetryAfter: wait, Source: sourceLimiter, Detail: m.limitedDetail()}
}

// injectFault is stage 3: one draw decides whether this request suffers a
// random fault. It returns ackLost = true when the caller should store the
// message and then lose the acknowledgement; the Service reports that with
// ackLostInjected once the message really is stored.
func (m *Mock) injectFault() (ackLost bool, err error) {
	switch m.faults.Next() {
	case Fault429:
		m.counts.random.Add(1)
		m.metrics.faults.WithLabelValues(faultKind429).Inc()
		m.metrics.limited.WithLabelValues(sourceRandom).Inc()
		return false, &RateLimitedError{RetryAfter: time.Second, Source: sourceRandom, Detail: m.limitedDetail()}
	case Fault5xx:
		m.counts.fiveXX.Add(1)
		m.metrics.faults.WithLabelValues(faultKind5xx).Inc()
		return false, &FaultError{Kind: Fault5xx}
	case FaultAckLost:
		return true, nil
	default:
		return false, nil
	}
}

func (m *Mock) ackLostInjected() { m.metrics.faults.WithLabelValues(faultKindAckLost).Inc() }

// limitedDetail words a 429 the way the real provider does: Twilio's error
// 20429, and Resend's message with the limit in it.
func (m *Mock) limitedDetail() string {
	if m.channel == contract.ChannelEmail {
		return fmt.Sprintf("Too many requests. You can only make %d requests per second. See rate limit response headers for more information.", m.limit)
	}
	return "20429 Too Many Requests"
}

// invalidRecipient is the refusal of a magic invalid recipient. It answers 400
// like Twilio's 21211 and Resend's validation error do, where the service's
// own recipient check answers 422.
func (m *Mock) invalidRecipient() *RejectError {
	detail := smsInvalidToDetail
	if m.channel == contract.ChannelEmail {
		detail = emailInvalidToDetail
	}
	m.metrics.magic.WithLabelValues(magicKindInvalid).Inc()
	return &RejectError{
		Code:       contract.CodeInvalidRecipient,
		Detail:     detail,
		Fields:     []httpx.FieldError{{Field: "to", Code: fieldCodeInvalid, Message: detail}},
		HTTPStatus: http.StatusBadRequest,
	}
}

// mockCounts are the process-wide counters of events that never leave a stored
// message behind. They are in memory because writing them to the database
// would load the system under test for every refused request; they reset when
// the process restarts, like the Prometheus counters that mirror them.
type mockCounts struct {
	limiter, random, fiveXX atomic.Int64

	mu       sync.Mutex
	rejected map[string]int64
}

func (c *mockCounts) reject(code string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rejected[code]++
}

func (c *mockCounts) rejectedSnapshot() map[string]int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]int64, len(c.rejected))
	for k, v := range c.rejected {
		out[k] = v
	}
	return out
}
