package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/platform/retry"
	"github.com/arda-canli/campaign-composer/internal/platform/service/servicetest"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

// scriptedSchema answers Schema from a script and counts the calls.
type scriptedSchema struct {
	mu     sync.Mutex
	calls  int
	answer func(call int) (crmclient.Schema, error)
}

func (s *scriptedSchema) Schema(context.Context) (crmclient.Schema, error) {
	s.mu.Lock()
	s.calls++
	call, answer := s.calls, s.answer
	s.mu.Unlock()
	return answer(call)
}

func (s *scriptedSchema) called() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func schemaOf(cities []string, customers int) crmclient.Schema {
	return crmclient.Schema{Catalog: segment.DefaultCatalog(cities), Customers: customers, Today: "2026-11-27"}
}

func citiesOf(c segment.Catalog) []string {
	for _, a := range c.Attributes {
		if a.Name == "city" {
			return a.Values
		}
	}
	return nil
}

var errCRMDown = &crmclient.UnavailableError{Status: 503}

// noSleep records the delays it was asked for and returns at once: nothing in
// these tests waits.
type noSleep struct {
	mu     sync.Mutex
	delays []time.Duration
}

func (n *noSleep) sleep(ctx context.Context, d time.Duration) error {
	n.mu.Lock()
	n.delays = append(n.delays, d)
	n.mu.Unlock()
	return ctx.Err()
}

func (n *noSleep) total() (sum time.Duration) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, d := range n.delays {
		sum += d
	}
	return sum
}

// manualTicker is a ticker the test fires by hand.
type manualTicker struct {
	c       chan time.Time
	period  atomic.Int64
	stopped atomic.Bool
}

func newManualTicker() *manualTicker { return &manualTicker{c: make(chan time.Time)} }

func (m *manualTicker) New(d time.Duration) (<-chan time.Time, func()) {
	m.period.Store(int64(d))
	return m.c, func() { m.stopped.Store(true) }
}

// fire delivers one tick; the channel is unbuffered, so it returns once the
// cache's loop has taken it, which also means its previous refresh is over.
func (m *manualTicker) fire(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	select {
	case m.c <- time.Time{}:
	case <-ctx.Done():
		t.Fatal("the cache never took the tick")
	}
}

func testCache(src schemaSource, logs io.Writer, mods ...func(*catalogOptions)) (*catalogCache, *noSleep, *manualTicker) {
	sleeper, ticker := &noSleep{}, newManualTicker()
	o := catalogOptions{
		Source: src, Log: slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Policy: retry.Policy{Base: 250 * time.Millisecond, Max: 5 * time.Second, Multiplier: 2},
		Sleep:  sleeper.sleep, Ticker: ticker.New,
	}
	for _, m := range mods {
		m(&o)
	}
	return newCatalogCache(o), sleeper, ticker
}

// waitFor yields until cond holds, within a deadline: the work is going on in
// another goroutine, and there is no sleep to tune.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	for !cond() {
		if ctx.Err() != nil {
			t.Fatalf("never happened: %s", what)
		}
		runtime.Gosched()
	}
}

// Row 6: the crm may still be starting when the api is, so startup waits for it.
func TestCatalogCache_StartupWaitsForACrmThatIsNotUpYet(t *testing.T) {
	src := &scriptedSchema{answer: func(call int) (crmclient.Schema, error) {
		if call <= 3 {
			return crmclient.Schema{}, errCRMDown
		}
		return schemaOf([]string{"Ankara", "İstanbul"}, 5000), nil
	}}
	logs := &servicetest.Buffer{}
	c, sleeper, _ := testCache(src, logs)
	t.Cleanup(c.Stop)

	if err := c.Start(t.Context()); err != nil {
		t.Fatalf("Start: %v", err)
	}

	if got := src.called(); got != 4 {
		t.Errorf("schema calls = %d, want 3 failures and the success", got)
	}
	if got := citiesOf(c.Catalog()); len(got) != 2 || got[0] != "Ankara" {
		t.Errorf("catalog cities = %v, want the crm's", got)
	}
	if n, err := c.CustomerCount(t.Context()); err != nil || n != 5000 {
		t.Errorf("CustomerCount = %d (err %v), want 5000", n, err)
	}
	// Backoff doubles from 250 ms, without jitter in this policy.
	want := []time.Duration{250 * time.Millisecond, 500 * time.Millisecond, time.Second}
	sleeper.mu.Lock()
	defer sleeper.mu.Unlock()
	if len(sleeper.delays) != len(want) {
		t.Fatalf("delays = %v, want %v", sleeper.delays, want)
	}
	for i := range want {
		if sleeper.delays[i] != want[i] {
			t.Errorf("delays = %v, want %v", sleeper.delays, want)
			break
		}
	}
}

func TestCatalogCache_StartupGivesUpAfterTheBudgetAndSaysWhy(t *testing.T) {
	src := &scriptedSchema{answer: func(int) (crmclient.Schema, error) { return crmclient.Schema{}, errCRMDown }}
	c, sleeper, _ := testCache(src, io.Discard)
	t.Cleanup(c.Stop)

	err := c.Start(t.Context())

	var un *crmclient.UnavailableError
	if err == nil || !errors.As(err, &un) {
		t.Fatalf("Start = %v, want an error that wraps the crm's last one", err)
	}
	if !strings.Contains(err.Error(), "crm") {
		t.Errorf("Start = %v, want it to say that it was the crm", err)
	}
	if total := sleeper.total(); total > time.Minute || total < 50*time.Second {
		t.Errorf("waited %s in all, want just under the 60s budget", total)
	}
	if _, err := c.CustomerCount(t.Context()); err == nil {
		t.Error("CustomerCount answered without any catalog having loaded")
	}
}

// A refused request (a wrong token, say) cannot start working by waiting.
func TestCatalogCache_APermanentRefusalFailsAtOnce(t *testing.T) {
	src := &scriptedSchema{answer: func(int) (crmclient.Schema, error) {
		return crmclient.Schema{}, &crmclient.RequestError{Status: 401, Code: "unauthorized", Detail: "bad token"}
	}}
	c, sleeper, _ := testCache(src, io.Discard)
	t.Cleanup(c.Stop)

	err := c.Start(t.Context())

	var rej *crmclient.RequestError
	if !errors.As(err, &rej) || rej.Status != 401 {
		t.Fatalf("Start = %v, want the 401 refusal", err)
	}
	if src.called() != 1 || sleeper.total() != 0 {
		t.Errorf("%d calls and %s waited, want one call and no waiting", src.called(), sleeper.total())
	}
}

func TestCatalogCache_StartupStopsWhenItsContextEnds(t *testing.T) {
	src := &scriptedSchema{answer: func(int) (crmclient.Schema, error) { return crmclient.Schema{}, errCRMDown }}
	ctx, cancel := context.WithCancel(t.Context())
	c, _, _ := testCache(src, io.Discard, func(o *catalogOptions) {
		o.Sleep = func(ctx context.Context, _ time.Duration) error {
			cancel() // the shutdown signal arrives while the api waits for the crm
			return ctx.Err()
		}
	})
	t.Cleanup(c.Stop)

	err := c.Start(ctx)

	if !errors.Is(err, context.Canceled) {
		t.Errorf("Start = %v, want context.Canceled", err)
	}
}

// A crm that goes away later must not take the catalog with it: the last good
// snapshot keeps serving, and the refresh that fails is logged.
func TestCatalogCache_ARefreshThatFailsKeepsTheOldSnapshot(t *testing.T) {
	var mu sync.Mutex
	next := func() (crmclient.Schema, error) { return schemaOf([]string{"Ankara"}, 100), nil }
	src := &scriptedSchema{answer: func(int) (crmclient.Schema, error) {
		mu.Lock()
		defer mu.Unlock()
		return next()
	}}
	script := func(fn func() (crmclient.Schema, error)) {
		mu.Lock()
		defer mu.Unlock()
		next = fn
	}
	logs := &servicetest.Buffer{}
	c, _, ticker := testCache(src, logs)
	t.Cleanup(c.Stop)
	if err := c.Start(t.Context()); err != nil {
		t.Fatal(err)
	}

	script(func() (crmclient.Schema, error) { return crmclient.Schema{}, errCRMDown })
	ticker.fire(t)
	waitFor(t, "the failed refresh to be logged", func() bool { return strings.Contains(logs.String(), "catalog refresh failed") })

	if got := citiesOf(c.Catalog()); len(got) != 1 || got[0] != "Ankara" {
		t.Errorf("catalog after a failed refresh = %v, want the old snapshot", got)
	}
	if n, err := c.CustomerCount(t.Context()); err != nil || n != 100 {
		t.Errorf("CustomerCount after a failed refresh = %d (err %v), want the old 100", n, err)
	}

	// And it recovers: the next successful refresh is picked up.
	script(func() (crmclient.Schema, error) { return schemaOf([]string{"Ankara", "Bursa"}, 250), nil })
	ticker.fire(t)
	waitFor(t, "the recovered refresh to be visible", func() bool { return len(citiesOf(c.Catalog())) == 2 })
	if n, err := c.CustomerCount(t.Context()); err != nil || n != 250 {
		t.Errorf("CustomerCount after recovery = %d (err %v), want 250", n, err)
	}
}

func TestCatalogCache_TheDefaultRefreshIsEveryFiveMinutes(t *testing.T) {
	src := &scriptedSchema{answer: func(int) (crmclient.Schema, error) { return schemaOf([]string{"Ankara"}, 1), nil }}
	c, _, ticker := testCache(src, io.Discard)
	t.Cleanup(c.Stop)

	if err := c.Start(t.Context()); err != nil {
		t.Fatal(err)
	}

	waitFor(t, "the refresh ticker to be made", func() bool { return ticker.period.Load() != 0 })
	if got := time.Duration(ticker.period.Load()); got != 5*time.Minute {
		t.Errorf("refresh period = %s, want 5m", got)
	}
}

// Readers never wait for a refresh and never see half of one.
func TestCatalogCache_ReadersAndRefreshesDoNotRace(t *testing.T) {
	var gen atomic.Int64
	src := &scriptedSchema{answer: func(int) (crmclient.Schema, error) {
		n := gen.Add(1)
		return schemaOf([]string{fmt.Sprintf("city-%d", n)}, int(n)), nil
	}}
	c, _, ticker := testCache(src, io.Discard)
	t.Cleanup(c.Stop)
	if err := c.Start(t.Context()); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 500 {
				cities := citiesOf(c.Catalog())
				n, err := c.CustomerCount(t.Context())
				if err != nil || len(cities) != 1 || n < 1 {
					t.Errorf("a torn snapshot: cities %v, customers %d (err %v)", cities, n, err)
					return
				}
			}
		})
	}
	for range 20 {
		ticker.fire(t)
	}
	wg.Wait()
}

func TestCatalogCache_StopEndsTheRefreshLoopAndLeavesNothingRunning(t *testing.T) {
	before := goleak.IgnoreCurrent()
	src := &scriptedSchema{answer: func(int) (crmclient.Schema, error) { return schemaOf([]string{"Ankara"}, 1), nil }}
	c, _, ticker := testCache(src, io.Discard)
	if err := c.Start(t.Context()); err != nil {
		t.Fatal(err)
	}

	c.Stop()
	c.Stop() // a second call is harmless

	if !ticker.stopped.Load() {
		t.Error("the refresh ticker was not stopped")
	}
	if got := citiesOf(c.Catalog()); len(got) != 1 {
		t.Errorf("after Stop the last snapshot should still serve, got %v", got)
	}
	if err := goleak.Find(before); err != nil {
		t.Errorf("goroutines left behind: %v", err)
	}
}
