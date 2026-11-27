package api

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// gatedCounter holds every count until the test lets one go, and records how
// many were held at once.
type gatedCounter struct {
	mu       sync.Mutex
	inflight int
	peak     int
	entered  int
	release  chan struct{}
}

func (g *gatedCounter) Count(ctx context.Context, r segment.Rule) (crmclient.Count, error) {
	g.mu.Lock()
	g.inflight++
	g.peak = max(g.peak, g.inflight)
	g.entered++
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		g.inflight--
		g.mu.Unlock()
	}()
	select {
	case <-g.release:
	case <-ctx.Done():
		return crmclient.Count{}, ctx.Err()
	}
	return crmclient.Count{Rule: r, Total: 10, SMS: 5, Email: 5}, nil
}

func (g *gatedCounter) state() (inflight, peak, entered int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.inflight, g.peak, g.entered
}

func rangeRule(n int) segment.Rule {
	var r segment.Rule
	for i := range n {
		r.Conditions = append(r.Conditions, segment.Condition{Type: segment.TypeAttribute, Field: "city", Op: segment.OpIn, Values: []string{"c" + strconv.Itoa(i)}})
	}
	return r
}

// The bound is proven, not sampled: synctest.Wait returns only when every
// goroutine is blocked, so after it exactly four counts are in the crm and the
// fifth is waiting for a slot; one release lets exactly one more in.
func TestComputeFunnel_AtMostFourCountsAreInFlightAndFourReallyRunTogether(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := &gatedCounter{release: make(chan struct{})}
		done := make(chan error, 1)
		go func() {
			_, err := computeFunnel(t.Context(), g, rangeRule(10), 1000)
			done <- err
		}()

		synctest.Wait()
		if in, peak, entered := g.state(); in != 4 || peak != 4 || entered != 4 {
			t.Fatalf("with every count held: %d in flight, peak %d, %d entered; want exactly 4 of each", in, peak, entered)
		}

		g.release <- struct{}{}
		synctest.Wait()
		if in, peak, entered := g.state(); in != 4 || peak != 4 || entered != 5 {
			t.Fatalf("after one release: %d in flight, peak %d, %d entered; want 4, 4 and 5", in, peak, entered)
		}

		close(g.release)
		synctest.Wait()
		if err := <-done; err != nil {
			t.Fatalf("computeFunnel: %v", err)
		}
		if _, peak, entered := g.state(); peak != 4 || entered != 19 {
			t.Errorf("peak %d, %d counts in all; want 4 and 19", peak, entered)
		}
	})
}

// The deadline belongs to the caller's context, and a count in flight is cut
// off by it: no result, an error, and nothing left running afterwards.
func TestComputeFunnel_ADeadlineCutsOffTheCountsAndReturnsAnError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := &gatedCounter{release: make(chan struct{})}
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		started := time.Now()

		res, err := computeFunnel(ctx, g, rangeRule(10), 1000)

		if err == nil || res.steps != nil || res.without != nil {
			t.Errorf("computeFunnel = %+v, %v; want an error and no partial result", res, err)
		}
		if took := time.Since(started); took != 3*time.Second {
			t.Errorf("gave up after %s, want exactly the deadline, 3s", took)
		}
		synctest.Wait()
		if in, _, _ := g.state(); in != 0 {
			t.Errorf("%d counts still in flight after the deadline", in)
		}
	})
}
