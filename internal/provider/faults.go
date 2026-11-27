package provider

import (
	"fmt"
	"math"
	"math/rand/v2"
	"sync"
)

// Fault is what the mock does to a request that passed the rate limiter.
type Fault int

// The faults. They are mutually exclusive: one request suffers at most one.
const (
	// FaultNone lets the request through.
	FaultNone Fault = iota
	// Fault429 answers 429 with Retry-After: 1 although the limiter had room:
	// real providers also throttle for reasons the client cannot see.
	Fault429
	// Fault5xx answers 503 before anything is stored.
	Fault5xx
	// FaultAckLost stores the message and then answers 503: the provider
	// accepted it but the acknowledgement never reached the caller. Retrying
	// with the same Idempotency-Key is what makes this safe (S2).
	FaultAckLost
)

// FaultRates are the probabilities of each fault, each between 0 and 1.
type FaultRates struct {
	TooManyRequests, Unavailable, AckLost float64
}

func (r FaultRates) validate() error {
	for name, v := range map[string]float64{"429": r.TooManyRequests, "5xx": r.Unavailable, "ack-lost": r.AckLost} {
		if math.IsNaN(v) || v < 0 || v > 1 {
			return fmt.Errorf("provider: the %s fault rate must be between 0 and 1 (got %v)", name, v)
		}
	}
	// The kinds are slices of one draw, so their rates must fit in it; above 1
	// the later kinds would silently fire less often than configured.
	if sum := r.TooManyRequests + r.Unavailable + r.AckLost; sum > 1 {
		return fmt.Errorf("provider: the fault rates must sum to at most 1 (got %v)", sum)
	}
	return nil
}

// Faults decides the fate of each request that reaches the fault stage. The
// mock depends on this interface so tests can script a sequence.
type Faults interface {
	Next() Fault
}

// FaultInjector is the seeded Faults. Every request takes one draw from a
// single pseudo-random stream under a mutex, which fixes both properties the
// load tests need:
//
//   - The rates hold however many requests run concurrently: each draw is
//     independent of who makes it, so goroutine scheduling cannot bias them.
//   - A retry of the same key is a new draw, so it fails again only with the
//     fault's own probability. A scheme that derived the fault from the key
//     would make a "persistent" failure out of a transient one and could
//     never let a retry succeed.
//
// The price is that the sequence is reproducible only for a fixed order of
// requests, which is all a single-threaded replay needs; concurrent runs
// reproduce the rates, not the exact assignment of faults to messages.
type FaultInjector struct {
	rates FaultRates

	mu  sync.Mutex
	rng *rand.Rand
}

// NewFaultInjector returns an injector for the given rates, with the stream
// selected by seed.
func NewFaultInjector(seed uint64, r FaultRates) (*FaultInjector, error) {
	if err := r.validate(); err != nil {
		return nil, err
	}
	// A seeded, reproducible stream is the point: this is simulation noise,
	// not a secret.
	rng := rand.New(rand.NewPCG(seed, faultStream)) //nolint:gosec // G404: determinism is the requirement
	return &FaultInjector{rates: r, rng: rng}, nil
}

// Next draws the fate of one request.
func (f *FaultInjector) Next() Fault {
	f.mu.Lock()
	u := f.rng.Float64()
	f.mu.Unlock()

	switch r := f.rates; {
	case u < r.TooManyRequests:
		return Fault429
	case u < r.TooManyRequests+r.Unavailable:
		return Fault5xx
	case u < r.TooManyRequests+r.Unavailable+r.AckLost:
		return FaultAckLost
	default:
		return FaultNone
	}
}

// Stream selectors for the PCG generators: the same seed feeds independent
// streams for faults and for latency, so changing one setting never shifts the
// other's sequence.
const (
	faultStream   = 0x6661756c74 // "fault"
	latencyStream = 0x6c6174656e // "laten"
)
