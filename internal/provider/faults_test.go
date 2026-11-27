package provider_test

import (
	"math"
	"sync"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/provider"
)

// defaultRates are the documented defaults of MOCK_FAULT_*_RATE.
var defaultRates = provider.FaultRates{TooManyRequests: 0.002, Unavailable: 0.01, AckLost: 0.005}

func tally(f provider.Faults, n int) map[provider.Fault]int {
	out := map[provider.Fault]int{}
	for range n {
		out[f.Next()]++
	}
	return out
}

// within reports whether got is within tol (relative) of want.
func within(got, want int, tol float64) bool {
	return math.Abs(float64(got)-float64(want)) <= tol*float64(want)
}

// The spec's tolerance is +-25% over 10,000 decisions. For the 0.2% rate that
// is about one standard deviation (expected 20, sigma 4.5), so passing is a
// property of this fixed seed rather than a statistical guarantee; the
// large-sample test below is the real check that the rates are right.
func TestFaultInjectorFrequenciesMatchTheRatesOver10000Decisions(t *testing.T) {
	f, err := provider.NewFaultInjector(1, defaultRates)
	if err != nil {
		t.Fatal(err)
	}

	got := tally(f, 10000)

	for kind, rate := range map[provider.Fault]float64{
		provider.Fault429: 0.002, provider.Fault5xx: 0.01, provider.FaultAckLost: 0.005,
	} {
		want := int(math.Round(rate * 10000))
		if !within(got[kind], want, 0.25) {
			t.Errorf("fault %d: %d in 10000, want %d +-25%%", kind, got[kind], want)
		}
	}
}

func TestFaultInjectorFrequenciesAreStatisticallyRightOverALargeSample(t *testing.T) {
	const n = 400000
	// Expected counts are 800, 4000 and 2000: sigma is 3.5%, 1.6% and 2.2%,
	// so +-12% is 3.4 sigma or more for every kind and every seed tried.
	for _, seed := range []uint64{0, 1, 42, 1 << 40} {
		f, err := provider.NewFaultInjector(seed, defaultRates)
		if err != nil {
			t.Fatal(err)
		}
		got := tally(f, n)
		for kind, rate := range map[provider.Fault]float64{
			provider.Fault429: 0.002, provider.Fault5xx: 0.01, provider.FaultAckLost: 0.005,
		} {
			if want := int(math.Round(rate * n)); !within(got[kind], want, 0.12) {
				t.Errorf("seed %d, fault %d: %d in %d, want %d +-12%%", seed, kind, got[kind], n, want)
			}
		}
	}
}

func TestFaultInjectorSameSeedSameSequence(t *testing.T) {
	a, _ := provider.NewFaultInjector(7, provider.FaultRates{TooManyRequests: 0.2, Unavailable: 0.2, AckLost: 0.2})
	b, _ := provider.NewFaultInjector(7, provider.FaultRates{TooManyRequests: 0.2, Unavailable: 0.2, AckLost: 0.2})
	c, _ := provider.NewFaultInjector(8, provider.FaultRates{TooManyRequests: 0.2, Unavailable: 0.2, AckLost: 0.2})

	var differs bool
	for i := range 2000 {
		x, y, z := a.Next(), b.Next(), c.Next()
		if x != y {
			t.Fatalf("decision %d: the same seed gave %d and %d", i, x, y)
		}
		differs = differs || x != z
	}
	if !differs {
		t.Error("seeds 7 and 8 produced the same 2000 decisions")
	}
}

func TestFaultInjectorWithZeroRatesNeverFires(t *testing.T) {
	f, err := provider.NewFaultInjector(1, provider.FaultRates{})
	if err != nil {
		t.Fatal(err)
	}
	if got := tally(f, 100000); got[provider.FaultNone] != 100000 {
		t.Errorf("tally with all rates 0 = %v, want only FaultNone", got)
	}
}

func TestFaultInjectorKindsAreMutuallyExclusiveAndCertainAtRateOne(t *testing.T) {
	// Rates that fill the whole range leave no room for "none".
	f, _ := provider.NewFaultInjector(3, provider.FaultRates{TooManyRequests: 0.25, Unavailable: 0.25, AckLost: 0.5})
	got := tally(f, 20000)
	if got[provider.FaultNone] != 0 {
		t.Errorf("rates summing to 1 still produced %d clean requests", got[provider.FaultNone])
	}
	for kind, want := range map[provider.Fault]int{provider.Fault429: 5000, provider.Fault5xx: 5000, provider.FaultAckLost: 10000} {
		if !within(got[kind], want, 0.05) {
			t.Errorf("fault %d: %d of 20000, want %d +-5%%", kind, got[kind], want)
		}
	}

	always, _ := provider.NewFaultInjector(3, provider.FaultRates{AckLost: 1})
	if got := tally(always, 1000); got[provider.FaultAckLost] != 1000 {
		t.Errorf("ack-lost rate 1 gave %v", got)
	}
}

func TestNewFaultInjectorRejectsBadRates(t *testing.T) {
	for name, r := range map[string]provider.FaultRates{
		"negative":      {TooManyRequests: -0.1},
		"above one":     {Unavailable: 1.1},
		"NaN":           {AckLost: math.NaN()},
		"infinite":      {AckLost: math.Inf(1)},
		"sum above one": {TooManyRequests: 0.6, Unavailable: 0.6},
	} {
		if _, err := provider.NewFaultInjector(1, r); err == nil {
			t.Errorf("%s: NewFaultInjector(%+v) succeeded", name, r)
		}
	}
}

func TestFaultInjectorIsSafeForConcurrentUseAndKeepsItsRates(t *testing.T) {
	f, _ := provider.NewFaultInjector(5, provider.FaultRates{Unavailable: 0.1})
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		total = map[provider.Fault]int{}
	)
	for range 8 {
		wg.Go(func() {
			local := tally(f, 25000)
			mu.Lock()
			defer mu.Unlock()
			for k, v := range local {
				total[k] += v
			}
		})
	}
	wg.Wait()

	// 200000 decisions in all: 20000 expected, sigma 1.5%.
	if !within(total[provider.Fault5xx], 20000, 0.06) {
		t.Errorf("5xx = %d of 200000 under concurrency, want 20000 +-6%%", total[provider.Fault5xx])
	}
}
