package main

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/provider"
)

// Bounds of MOCK_RATE_LIMIT, in requests per second.
const (
	minMockRateLimit = 1
	maxMockRateLimit = 100000
)

// mockConfig holds the settings of the mock's realism: latency, its own rate
// limit and the random faults. They exist only in mock mode; in prod mode they
// are neither read nor validated, so a deployment that carries a leftover
// MOCK_* variable still starts.
type mockConfig struct {
	// LatencyMin and LatencyMax bound the delay added to each request.
	LatencyMin, LatencyMax time.Duration
	// RateLimit is the mock's own limit per second, the source of most 429s.
	RateLimit int
	// FaultSeed selects the pseudo-random latency and fault streams.
	FaultSeed uint64
	// FaultRates are the probabilities of a random 429, a 503 before storing
	// and an acknowledgement lost after storing.
	FaultRates provider.FaultRates
}

// loadMock reads the mock settings through l when mode is "mock". Problems the
// loader detects are recorded on l; the rest (ranges and relations between
// values) are returned. Pass both to service.ConfigError so one startup
// failure lists everything wrong.
func loadMock(l *config.Loader, mode string) (mockConfig, error) {
	if mode != "mock" {
		return mockConfig{}, nil
	}
	c := mockConfig{
		LatencyMin: l.Duration("MOCK_LATENCY_MIN", 20*time.Millisecond),
		LatencyMax: l.Duration("MOCK_LATENCY_MAX", 120*time.Millisecond),
		RateLimit:  l.Int("MOCK_RATE_LIMIT", 120),
		FaultRates: provider.FaultRates{
			TooManyRequests: l.Float("MOCK_FAULT_429_RATE", 0.002),
			Unavailable:     l.Float("MOCK_FAULT_5XX_RATE", 0.01),
			AckLost:         l.Float("MOCK_FAULT_ACK_LOST_RATE", 0.005),
		},
	}
	// "off" is for a clean load run: it takes latency and all three faults
	// away at once, but leaves the rate limit, which a clean run raises on
	// its own when it wants to measure the service rather than the limiter.
	faultsOff := l.OneOf("MOCK_FAULTS", "on", "on", "off") == "off"

	var errs []error
	bad := func(name string, format string, args ...any) {
		errs = append(errs, fmt.Errorf("%s: %s", name, fmt.Sprintf(format, args...)))
	}

	seed, err := strconv.ParseUint(l.String("MOCK_FAULT_SEED", "1"), 10, 64)
	if err != nil {
		bad("MOCK_FAULT_SEED", "must be a non-negative integer")
	}
	c.FaultSeed = seed

	if c.LatencyMin < 0 {
		bad("MOCK_LATENCY_MIN", "must not be negative (got %v)", c.LatencyMin)
	}
	if c.LatencyMax < 0 {
		bad("MOCK_LATENCY_MAX", "must not be negative (got %v)", c.LatencyMax)
	}
	if c.LatencyMin > c.LatencyMax {
		bad("MOCK_LATENCY_MIN", "must not exceed MOCK_LATENCY_MAX (%v > %v)", c.LatencyMin, c.LatencyMax)
	}
	if c.RateLimit < minMockRateLimit || c.RateLimit > maxMockRateLimit {
		bad("MOCK_RATE_LIMIT", "must be between %d and %d per second (got %d)", minMockRateLimit, maxMockRateLimit, c.RateLimit)
	}
	rateOK := true
	for name, v := range map[string]float64{
		"MOCK_FAULT_429_RATE": c.FaultRates.TooManyRequests, "MOCK_FAULT_5XX_RATE": c.FaultRates.Unavailable,
		"MOCK_FAULT_ACK_LOST_RATE": c.FaultRates.AckLost,
	} {
		if math.IsNaN(v) || v < 0 || v > 1 {
			bad(name, "must be between 0 and 1 (got %v)", v)
			rateOK = false
		}
	}
	// The three kinds are slices of one draw, so together they cannot exceed it.
	if sum := c.FaultRates.TooManyRequests + c.FaultRates.Unavailable + c.FaultRates.AckLost; rateOK && sum > 1 {
		bad("MOCK_FAULT_ACK_LOST_RATE", "the three MOCK_FAULT_*_RATE values must sum to at most 1 (got %v)", sum)
	}

	if faultsOff {
		c.LatencyMin, c.LatencyMax, c.FaultRates = 0, 0, provider.FaultRates{}
	}
	return c, errors.Join(errs...)
}

// newMock builds the mock for mock mode, or returns nil in prod mode, where
// the service must behave as the plain one.
func newMock(cfg providerConfig, reg prometheus.Registerer) (*provider.Mock, error) {
	if cfg.Mode != "mock" {
		return nil, nil
	}
	channel := contract.Channel(cfg.Channel)
	return provider.NewMock(provider.MockOptions{
		Channel:    channel,
		Seed:       cfg.FaultSeed,
		LatencyMin: cfg.LatencyMin, LatencyMax: cfg.LatencyMax,
		RateLimit:  cfg.RateLimit,
		FaultRates: cfg.FaultRates,
		Metrics:    provider.NewMockMetrics(reg, channel),
	})
}

// plannerFor builds the delivery-outcome planner. The magic recipients belong
// to the mock, so prod mode leaves them off.
func plannerFor(cfg providerConfig) provider.Planner {
	return provider.Planner{
		Seed: cfg.Seed, MinDelay: cfg.DelayMin, MaxDelay: cfg.DelayMax, UndeliveredRate: cfg.UndeliveredRate,
		Magic: cfg.Mode == "mock",
	}
}
