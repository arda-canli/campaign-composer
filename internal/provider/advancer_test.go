package provider_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/provider"
)

func (f *lifecycleFixture) advancer(t *testing.T, ch contract.Channel, batch int) *provider.Advancer {
	t.Helper()
	a, err := provider.NewAdvancer(provider.AdvancerOptions{
		Channel: ch, Store: f.store, Clock: f.clk, Batch: batch, Metrics: f.m, Log: f.log,
	})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestNewAdvancerRejectsBadOptions(t *testing.T) {
	f := newLifecycleFixture(t, contract.ChannelSMS)
	ok := provider.AdvancerOptions{Channel: contract.ChannelSMS, Store: f.store, Clock: f.clk, Batch: 10, Metrics: f.m}
	for name, mutate := range map[string]func(*provider.AdvancerOptions){
		"unknown channel": func(o *provider.AdvancerOptions) { o.Channel = "fax" },
		"no store":        func(o *provider.AdvancerOptions) { o.Store = nil },
		"no metrics":      func(o *provider.AdvancerOptions) { o.Metrics = nil },
		"zero batch":      func(o *provider.AdvancerOptions) { o.Batch = 0 },
	} {
		o := ok
		mutate(&o)
		if _, err := provider.NewAdvancer(o); err == nil {
			t.Errorf("%s: NewAdvancer succeeded", name)
		}
	}
	if _, err := provider.NewAdvancer(ok); err != nil {
		t.Errorf("valid options: %v", err)
	}
}

func TestAdvancerTickDoesNothingBeforeTheDueTime(t *testing.T) {
	f := newLifecycleFixture(t, contract.ChannelSMS)
	f.insert(t, planned{id: "sms_a", key: "a", dueAfter: time.Second})
	a := f.advancer(t, contract.ChannelSMS, 10)

	n, err := a.Tick(t.Context())
	if err != nil || n != 0 {
		t.Fatalf("Tick before due = %d, %v; want 0", n, err)
	}
	f.clk.Advance(999 * time.Millisecond)
	if n, err := a.Tick(t.Context()); err != nil || n != 0 {
		t.Fatalf("Tick 1ms early = %d, %v; want 0", n, err)
	}
	if got := f.row(t, "sms_a"); got.Status != contract.StatusAccepted || got.CallbackState != "none" {
		t.Errorf("row = %+v, want it untouched", got)
	}
}

func TestAdvancerTickMovesDueRowsToTheirPlannedStatus(t *testing.T) {
	f := newLifecycleFixture(t, contract.ChannelSMS)
	f.insert(t, planned{id: "sms_ok", key: "ok", status: contract.StatusDelivered, dueAfter: time.Second})
	f.insert(t, planned{id: "sms_bad", key: "bad", status: contract.StatusUndelivered, errCode: "30003", dueAfter: 2 * time.Second})
	f.insert(t, planned{id: "sms_later", key: "later", dueAfter: time.Hour})
	a := f.advancer(t, contract.ChannelSMS, 10)

	f.clk.Advance(2 * time.Second)
	n, err := a.Tick(t.Context())
	if err != nil || n != 2 {
		t.Fatalf("Tick = %d, %v; want 2", n, err)
	}

	now := f.clk.Now()
	ok := f.row(t, "sms_ok")
	if ok.Status != contract.StatusDelivered || ok.ErrorCode != "" || ok.NextTransitionAt != nil ||
		!ok.UpdatedAt.Equal(now) || ok.CallbackState != "pending" || ok.CallbackAttempts != 0 ||
		ok.CallbackDueAt == nil || !ok.CallbackDueAt.Equal(now) {
		t.Errorf("delivered row = %+v, want delivered, callback pending and due now (%v)", ok, now)
	}
	bad := f.row(t, "sms_bad")
	if bad.Status != contract.StatusUndelivered || bad.ErrorCode != "30003" || bad.CallbackState != "pending" {
		t.Errorf("undelivered row = %+v", bad)
	}
	if later := f.row(t, "sms_later"); later.Status != contract.StatusAccepted || later.NextTransitionAt == nil {
		t.Errorf("a row that is not due moved: %+v", later)
	}

	// The message API now reports the new status.
	rec, err := f.store.Get(t.Context(), "sms_bad")
	if err != nil || rec.Status != contract.StatusUndelivered || rec.ErrorCode != "30003" || !rec.UpdatedAt.Equal(now) {
		t.Errorf("Get = %+v, %v", rec, err)
	}

	if again, err := a.Tick(t.Context()); err != nil || again != 0 {
		t.Errorf("a second Tick advanced %d rows, %v; a row moves once", again, err)
	}
}

func TestAdvancerTickRespectsTheBatchLimitOldestFirst(t *testing.T) {
	f := newLifecycleFixture(t, contract.ChannelSMS)
	// Insertion order differs from due order on purpose: sms_1 is the most
	// overdue and sms_5 the least.
	overdue := map[string]time.Duration{"sms_3": 7, "sms_1": 9, "sms_2": 8, "sms_5": 5, "sms_4": 6}
	for _, id := range []string{"sms_3", "sms_1", "sms_2", "sms_5", "sms_4"} {
		f.insert(t, planned{id: id, key: id, dueAfter: -overdue[id] * time.Minute})
	}
	rs := &recordingStore{TransitionStore: f.store}
	a, err := provider.NewAdvancer(provider.AdvancerOptions{Channel: contract.ChannelSMS, Store: rs, Clock: f.clk, Batch: 2, Metrics: f.m})
	if err != nil {
		t.Fatal(err)
	}

	var sizes []int
	for {
		n, err := a.Tick(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
		sizes = append(sizes, n)
	}

	if want := []int{2, 2, 1}; !slices.Equal(sizes, want) {
		t.Errorf("batch sizes = %v, want %v", sizes, want)
	}
	if want := []string{"sms_1", "sms_2", "sms_3", "sms_4", "sms_5"}; !slices.Equal(rs.ids, want) {
		t.Errorf("advanced in order %v, want most overdue first: %v", rs.ids, want)
	}
}

func TestAdvancerFirstTickRecoversRowsThatFellDueWhileDown(t *testing.T) {
	f := newLifecycleFixture(t, contract.ChannelSMS)
	f.insert(t, planned{id: "sms_old", key: "old", dueAfter: -time.Hour})
	f.insert(t, planned{id: "sms_older", key: "older", dueAfter: -26 * time.Hour})
	a := f.advancer(t, contract.ChannelSMS, 10)

	if n, err := a.Tick(t.Context()); err != nil || n != 2 {
		t.Fatalf("first Tick = %d, %v; want both overdue rows", n, err)
	}
	for _, id := range []string{"sms_old", "sms_older"} {
		if got := f.row(t, id); got.Status != contract.StatusDelivered || got.CallbackState != "pending" {
			t.Errorf("%s = %+v", id, got)
		}
	}
	// "How late is the mock" is on record: 1 h and 26 h overdue.
	if got, want := histogramSum(t, f.reg, "provider_lifecycle_lag_seconds"), float64(27*3600); got != want {
		t.Errorf("lag sum = %v s, want %v s", got, want)
	}
}

func TestAdvancerOnlyTouchesItsOwnChannel(t *testing.T) {
	f := newLifecycleFixture(t, contract.ChannelSMS)
	f.insert(t, planned{id: "sms_a", key: "a", dueAfter: -time.Second})
	f.insert(t, planned{id: "email_a", key: "a", channel: contract.ChannelEmail, dueAfter: -time.Second})
	a := f.advancer(t, contract.ChannelSMS, 10)

	if n, err := a.Tick(t.Context()); err != nil || n != 1 {
		t.Fatalf("Tick = %d, %v; want only the sms row", n, err)
	}
	if got := f.row(t, "email_a"); got.Status != contract.StatusAccepted {
		t.Errorf("sms advancer moved an email message: %+v", got)
	}
}

func TestAdvancerIgnoresRowsWithoutAPlan(t *testing.T) {
	f := newLifecycleFixture(t, contract.ChannelSMS)
	// What T4a stored before there was a lifecycle: accepted, no plan.
	if _, _, err := f.store.Insert(t.Context(), sampleRecord("sms_noplan", "k")); err != nil {
		t.Fatal(err)
	}
	f.clk.Advance(24 * time.Hour)

	if n, err := f.advancer(t, contract.ChannelSMS, 10).Tick(t.Context()); err != nil || n != 0 {
		t.Fatalf("Tick = %d, %v; want 0", n, err)
	}
}

func TestAdvancerCountsTransitionsAndLag(t *testing.T) {
	f := newLifecycleFixture(t, contract.ChannelSMS)
	f.insert(t, planned{id: "sms_1", key: "1", status: contract.StatusDelivered, dueAfter: time.Second})
	f.insert(t, planned{id: "sms_2", key: "2", status: contract.StatusDelivered, dueAfter: time.Second})
	f.insert(t, planned{id: "sms_3", key: "3", status: contract.StatusUndelivered, errCode: "30005", dueAfter: time.Second})
	a := f.advancer(t, contract.ChannelSMS, 10)

	f.clk.Advance(3 * time.Second)
	if _, err := a.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}

	for status, want := range map[string]float64{contract.StatusDelivered: 2, contract.StatusUndelivered: 1} {
		got := metric(t, f.reg, "provider_lifecycle_transitions_total", map[string]string{"channel": "sms", "status": status})
		if got != want {
			t.Errorf("transitions{status=%s} = %v, want %v", status, got, want)
		}
	}
	if got := metric(t, f.reg, "provider_lifecycle_lag_seconds", map[string]string{"channel": "sms"}); got != 3 {
		t.Errorf("lag observations = %v, want 3", got)
	}
	if got := histogramSum(t, f.reg, "provider_lifecycle_lag_seconds"); got != 6 {
		t.Errorf("lag sum = %v s, want 3 rows x 2 s", got)
	}
}

func TestAdvancersRunningTogetherMoveEachRowExactlyOnce(t *testing.T) {
	const rows = 1000
	f := newLifecycleFixture(t, contract.ChannelSMS)
	f.insertMany(t, contract.ChannelSMS, rows, -time.Minute)
	rs := &recordingStore{TransitionStore: f.store}

	var wg sync.WaitGroup
	for range 2 {
		a, err := provider.NewAdvancer(provider.AdvancerOptions{Channel: contract.ChannelSMS, Store: rs, Clock: f.clk, Batch: 70, Metrics: f.m})
		if err != nil {
			t.Fatal(err)
		}
		wg.Go(func() {
			for {
				n, err := a.Tick(context.WithoutCancel(t.Context()))
				if err != nil {
					t.Errorf("Tick: %v", err)
					return
				}
				if n == 0 {
					return
				}
			}
		})
	}
	wg.Wait()

	if len(rs.ids) != rows {
		t.Fatalf("%d updates, want %d: rows were skipped or advanced twice", len(rs.ids), rows)
	}
	seen := map[string]bool{}
	for _, id := range rs.ids {
		if seen[id] {
			t.Fatalf("%s was advanced twice", id)
		}
		seen[id] = true
	}
	var pending int
	if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM provider_messages WHERE status = 'delivered' AND callback_state = 'pending'`).Scan(&pending); err != nil || pending != rows {
		t.Errorf("%d rows delivered with a pending callback (err %v), want %d", pending, err, rows)
	}
}

// fakeTransitions is a TransitionStore that counts calls and answers from a
// script, so Run's loop logic is tested without a database.
type fakeTransitions struct {
	mu    sync.Mutex
	calls int
	// answer is called with the 1-based call number.
	answer func(call int) ([]provider.Transition, error)
}

func (s *fakeTransitions) Advance(context.Context, contract.Channel, time.Time, int) ([]provider.Transition, error) {
	s.mu.Lock()
	s.calls++
	call := s.calls
	s.mu.Unlock()
	return s.answer(call)
}

func (s *fakeTransitions) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func transitions(n int) []provider.Transition {
	out := make([]provider.Transition, n)
	for i := range out {
		out[i] = provider.Transition{ID: "x", Status: contract.StatusDelivered}
	}
	return out
}

// runAdvancer runs a.Run on a goroutine and returns what it returned once
// done, failing the test if it does not return in time.
func runAdvancer(ctx context.Context, t *testing.T, a *provider.Advancer, interval time.Duration) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx, interval) }()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return")
		return nil
	}
}

func TestAdvancerRunTicksAgainAtOnceWhileBatchesAreFull(t *testing.T) {
	f := newLifecycleBase(contract.ChannelSMS)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	const batch = 5
	store := &fakeTransitions{}
	store.answer = func(call int) ([]provider.Transition, error) {
		if call == 4 {
			cancel() // the backlog is drained; end the test
			return nil, nil
		}
		return transitions(batch), nil // a full batch: more is waiting
	}
	a, err := provider.NewAdvancer(provider.AdvancerOptions{Channel: contract.ChannelSMS, Store: store, Clock: f.clk, Batch: batch, Metrics: f.m})
	if err != nil {
		t.Fatal(err)
	}

	// An hour between ticks: if Run waited for the interval after a full
	// batch, it would never reach the 4th call.
	if err := runAdvancer(ctx, t, a, time.Hour); err != nil {
		t.Fatalf("Run = %v, want nil after cancellation", err)
	}
	if got := store.count(); got != 4 {
		t.Errorf("Advance called %d times, want 4", got)
	}
}

func TestAdvancerRunWaitsForTheIntervalWhenTheBatchIsNotFull(t *testing.T) {
	f := newLifecycleBase(contract.ChannelSMS)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	firstTick := make(chan struct{})
	var once sync.Once
	store := &fakeTransitions{answer: func(int) ([]provider.Transition, error) {
		once.Do(func() { close(firstTick) })
		return transitions(1), nil // fewer than the batch of 5: nothing more is waiting
	}}
	a, err := provider.NewAdvancer(provider.AdvancerOptions{Channel: contract.ChannelSMS, Store: store, Clock: f.clk, Batch: 5, Metrics: f.m})
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- a.Run(ctx, time.Hour) }()
	<-firstTick // the first tick runs at once, without waiting for the interval
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := store.count(); got != 1 {
		t.Errorf("Advance called %d times, want 1: a short batch waits for the interval", got)
	}
}

func TestAdvancerRunSurvivesTickErrorsAndLogsOnlyTheChange(t *testing.T) {
	f := newLifecycleBase(contract.ChannelSMS)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	store := &fakeTransitions{}
	store.answer = func(call int) ([]provider.Transition, error) {
		switch {
		case call <= 3:
			return nil, errors.New("connection refused")
		case call == 4:
			return nil, nil
		default:
			cancel()
			return nil, nil
		}
	}
	a, err := provider.NewAdvancer(provider.AdvancerOptions{Channel: contract.ChannelSMS, Store: store, Clock: f.clk, Batch: 5, Metrics: f.m, Log: f.log})
	if err != nil {
		t.Fatal(err)
	}

	if err := runAdvancer(ctx, t, a, time.Millisecond); err != nil {
		t.Fatalf("Run = %v: a failing tick must not stop the loop", err)
	}

	var failures, recoveries int
	for _, rec := range f.logs.Records(t) {
		switch msg := fmt.Sprint(rec["msg"]); {
		case rec["level"] == "ERROR" && strings.Contains(msg, "advance"):
			failures++
		case strings.Contains(msg, "recovered"):
			recoveries++
		}
	}
	if failures != 1 || recoveries != 1 {
		t.Errorf("logged %d failures and %d recoveries, want 1 and 1 (not one line per tick)\n%s", failures, recoveries, f.logs)
	}
}

func TestAdvancerRunRejectsANonPositiveInterval(t *testing.T) {
	f := newLifecycleFixture(t, contract.ChannelSMS)
	a := f.advancer(t, contract.ChannelSMS, 5)
	if err := a.Run(t.Context(), 0); err == nil {
		t.Error("Run(0) succeeded")
	}
}

func TestAdvancerRunStopsOnCancellationAndLeavesNoGoroutines(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	f := newLifecycleBase(contract.ChannelSMS)
	store := &fakeTransitions{answer: func(int) ([]provider.Transition, error) { return nil, nil }}
	a, err := provider.NewAdvancer(provider.AdvancerOptions{Channel: contract.ChannelSMS, Store: store, Clock: f.clk, Batch: 5, Metrics: f.m})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := runAdvancer(ctx, t, a, time.Hour); err != nil {
		t.Errorf("Run = %v, want nil", err)
	}
}
