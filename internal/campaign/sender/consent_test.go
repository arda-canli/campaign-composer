package sender_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"go.uber.org/goleak"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/sender"
)

func discardLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// windows hands the batcher timer channels the test fires by hand, so which
// batch flushes when is decided by the test and not by the scheduler. The
// batcher asks for a window when a batch opens, so channel i belongs to the
// i-th batch opened.
type windows struct {
	mu    sync.Mutex
	chans []chan time.Time
}

func (w *windows) after(time.Duration) <-chan time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	ch := make(chan time.Time, 1)
	w.chans = append(w.chans, ch)
	return ch
}

func (w *windows) fire(t *testing.T, i int) {
	t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	if i >= len(w.chans) {
		t.Fatalf("window %d was never opened (%d were)", i, len(w.chans))
	}
	w.chans[i] <- time.Time{}
}

func (w *windows) opened() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.chans)
}

type consentCall struct {
	channel string
	ids     []uuid.UUID
}

// fakeConsent is a ConsentSource that records every call. By default it
// consents to the ids in granted.
type fakeConsent struct {
	mu      sync.Mutex
	calls   []consentCall
	granted map[uuid.UUID]bool
	err     error
	// block, if set, is waited on inside every call (or until the call's
	// context ends), to model a slow crm.
	block chan struct{}
	// afterCancel, if set, holds a call whose context has ended until it is
	// closed: a crm client that takes a moment to wind down.
	afterCancel chan struct{}
	// called receives a value after each call has been recorded.
	called chan struct{}
	// sawLiveCtx records whether each call's context was still live when the
	// call started.
	ctxErrs []error
}

func newFakeConsent() *fakeConsent {
	return &fakeConsent{granted: map[uuid.UUID]bool{}, called: make(chan struct{}, 100)}
}

func (f *fakeConsent) ConsentedIDs(ctx context.Context, channel string, ids []uuid.UUID) ([]uuid.UUID, error) {
	f.mu.Lock()
	f.calls = append(f.calls, consentCall{channel: channel, ids: slices.Clone(ids)})
	f.ctxErrs = append(f.ctxErrs, ctx.Err())
	granted, err, block := f.granted, f.err, f.block
	f.mu.Unlock()
	f.called <- struct{}{}

	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			if f.afterCancel != nil {
				<-f.afterCancel
			}
			return nil, ctx.Err()
		}
	}
	if err != nil {
		return nil, err
	}
	var out []uuid.UUID
	for _, id := range ids {
		if granted[id] {
			out = append(out, id)
		}
	}
	return out, nil
}

func (f *fakeConsent) snapshot() []consentCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// batcherFor builds a batcher whose windows the test controls.
func batcherFor(src sender.ConsentSource, w *windows, maxBatch int) *sender.ConsentBatcher {
	return sender.NewConsentBatcher(src, sender.BatchOptions{MaxBatch: maxBatch, After: w.after}, discardLog(), prometheus.NewRegistry())
}

// waitForPending blocks, yielding the processor, until n callers wait in ch's
// open batch. There is no sleep: the callers are already running, so this
// ends as soon as the scheduler has run them.
func waitForPending(t *testing.T, b *sender.ConsentBatcher, ch domain.Channel, n int) {
	t.Helper()
	for {
		if waiters, _ := b.Pending(ch); waiters >= n {
			return
		}
		if t.Context().Err() != nil {
			t.Fatalf("callers never reached the batch: want %d", n)
		}
		runtime.Gosched()
	}
}

type answer struct {
	ok  bool
	err error
}

func TestConsentBatcher_250CallersMakeThreeCalls(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	src := newFakeConsent()
	ids := make([]uuid.UUID, 250)
	for i := range ids {
		ids[i] = uuid.New()
		src.granted[ids[i]] = i%2 == 0 // every waiter must get its own answer
	}
	w := &windows{}
	b := batcherFor(src, w, 100)
	defer b.Close()

	answers := make([]answer, len(ids))
	var wg sync.WaitGroup
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, err := b.Consented(t.Context(), domain.ChannelSMS, ids[i])
			answers[i] = answer{ok, err}
		}()
	}
	// Two batches fill up to 100 and flush at once. The last 50 wait for
	// their window, which only fires once all of them have joined.
	<-src.called
	<-src.called
	waitForPending(t, b, domain.ChannelSMS, 50)
	w.fire(t, 2)
	wg.Wait()

	calls := src.snapshot()
	var sizes []int
	seen := map[uuid.UUID]bool{}
	for _, c := range calls {
		sizes = append(sizes, len(c.ids))
		if c.channel != "sms" {
			t.Errorf("call for channel %q, want sms", c.channel)
		}
		for _, id := range c.ids {
			if seen[id] {
				t.Errorf("customer %s was asked about twice", id)
			}
			seen[id] = true
		}
	}
	slices.Sort(sizes)
	if !slices.Equal(sizes, []int{50, 100, 100}) {
		t.Errorf("batch sizes = %v, want [50 100 100]", sizes)
	}
	for i, a := range answers {
		if a.err != nil {
			t.Fatalf("waiter %d: %v", i, a.err)
		}
		if want := i%2 == 0; a.ok != want {
			t.Errorf("waiter %d: consented = %v, want %v", i, a.ok, want)
		}
	}
}

func TestConsentBatcher_AFullBatchFlushesWithoutWaitingForItsWindow(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	src := newFakeConsent()
	w := &windows{}
	b := batcherFor(src, w, 3)
	defer b.Close()

	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := b.Consented(t.Context(), domain.ChannelEmail, uuid.New()); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait() // returns only if the third caller triggered the flush; no window was fired

	if got := len(src.snapshot()); got != 1 {
		t.Errorf("source calls = %d, want 1", got)
	}
	if w.opened() != 1 {
		t.Errorf("windows opened = %d, want 1", w.opened())
	}
}

func TestConsentBatcher_TheWindowStartsWithTheFirstCallerAndFlushesAPartialBatch(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	src := newFakeConsent()
	w := &windows{}
	b := batcherFor(src, w, 100)
	defer b.Close()
	id := uuid.New()
	src.granted[id] = true
	if w.opened() != 0 {
		t.Fatal("a window opened before any caller arrived")
	}

	res := make(chan answer, 1)
	go func() {
		ok, err := b.Consented(t.Context(), domain.ChannelSMS, id)
		res <- answer{ok, err}
	}()
	waitForPending(t, b, domain.ChannelSMS, 1)
	if len(src.snapshot()) != 0 {
		t.Fatal("the batch flushed before its window")
	}
	w.fire(t, 0)

	if a := <-res; a.err != nil || !a.ok {
		t.Errorf("answer = %+v, want consented", a)
	}
	if w.opened() != 1 {
		t.Errorf("windows opened = %d, want 1", w.opened())
	}
}

func TestConsentBatcher_ASourceErrorReachesEveryWaiterOfThatBatch(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	src := newFakeConsent()
	boom := errors.New("crm is down")
	src.err = boom
	w := &windows{}
	b := batcherFor(src, w, 100)
	defer b.Close()

	const n = 5
	answers := make(chan answer, n)
	for range n {
		go func() {
			ok, err := b.Consented(t.Context(), domain.ChannelSMS, uuid.New())
			answers <- answer{ok, err}
		}()
	}
	waitForPending(t, b, domain.ChannelSMS, n)
	w.fire(t, 0)

	for range n {
		a := <-answers
		if !errors.Is(a.err, boom) || a.ok {
			t.Errorf("answer = %+v, want the source error and no consent", a)
		}
	}
	if got := len(src.snapshot()); got != 1 {
		t.Errorf("source calls = %d, want 1", got)
	}
}

func TestConsentBatcher_AnErrorInOneBatchDoesNotPoisonTheNext(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	src := newFakeConsent()
	w := &windows{}
	b := batcherFor(src, w, 100)
	defer b.Close()
	id := uuid.New()
	src.granted[id] = true

	src.mu.Lock()
	src.err = errors.New("crm is down")
	src.mu.Unlock()
	first := make(chan answer, 1)
	go func() {
		ok, err := b.Consented(t.Context(), domain.ChannelSMS, id)
		first <- answer{ok, err}
	}()
	waitForPending(t, b, domain.ChannelSMS, 1)
	w.fire(t, 0)
	if a := <-first; a.err == nil {
		t.Fatal("the first batch should have failed")
	}

	src.mu.Lock()
	src.err = nil
	src.mu.Unlock()
	second := make(chan answer, 1)
	go func() {
		ok, err := b.Consented(t.Context(), domain.ChannelSMS, id)
		second <- answer{ok, err}
	}()
	waitForPending(t, b, domain.ChannelSMS, 1)
	w.fire(t, 1)

	if a := <-second; a.err != nil || !a.ok {
		t.Errorf("second batch answer = %+v, want consented", a)
	}
}

func TestConsentBatcher_ACancelledWaiterLeavesAtOnceAndTheBatchStillGoesAhead(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	src := newFakeConsent()
	stay1, stay2, leaver := uuid.New(), uuid.New(), uuid.New()
	src.granted[stay1], src.granted[stay2], src.granted[leaver] = true, false, true
	w := &windows{}
	b := batcherFor(src, w, 100)
	defer b.Close()

	ctx, cancel := context.WithCancel(t.Context())
	answers := map[string]chan answer{"stay1": make(chan answer, 1), "stay2": make(chan answer, 1), "leaver": make(chan answer, 1)}
	call := func(name string, c context.Context, id uuid.UUID) {
		go func() {
			ok, err := b.Consented(c, domain.ChannelSMS, id)
			answers[name] <- answer{ok, err}
		}()
	}
	call("stay1", t.Context(), stay1)
	call("stay2", t.Context(), stay2)
	call("leaver", ctx, leaver)
	waitForPending(t, b, domain.ChannelSMS, 3)

	cancel()
	// The window has not fired, so this answer can only come from the
	// waiter's own context.
	if a := <-answers["leaver"]; !errors.Is(a.err, context.Canceled) || a.ok {
		t.Errorf("leaver = %+v, want context.Canceled", a)
	}
	w.fire(t, 0)

	if a := <-answers["stay1"]; a.err != nil || !a.ok {
		t.Errorf("stay1 = %+v, want consented", a)
	}
	if a := <-answers["stay2"]; a.err != nil || a.ok {
		t.Errorf("stay2 = %+v, want not consented", a)
	}
	calls := src.snapshot()
	if len(calls) != 1 || len(calls[0].ids) != 3 {
		t.Errorf("calls = %+v, want one call that still carries all three customers", calls)
	}
	if err := src.ctxErrs[0]; err != nil {
		t.Errorf("the source call started with a dead context (%v): one waiter leaving must not cancel the batch's call", err)
	}
}

func TestConsentBatcher_ADuplicateCustomerIsSentOnce(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	src := newFakeConsent()
	dup, other := uuid.New(), uuid.New()
	src.granted[dup] = true
	w := &windows{}
	b := batcherFor(src, w, 100)
	defer b.Close()

	answers := make(chan answer, 4)
	for _, id := range []uuid.UUID{dup, dup, dup, other} {
		go func() {
			ok, err := b.Consented(t.Context(), domain.ChannelSMS, id)
			answers <- answer{ok, err}
		}()
	}
	waitForPending(t, b, domain.ChannelSMS, 4)
	if _, distinct := b.Pending(domain.ChannelSMS); distinct != 2 {
		t.Errorf("distinct customers = %d, want 2", distinct)
	}
	w.fire(t, 0)

	granted := 0
	for range 4 {
		a := <-answers
		if a.err != nil {
			t.Fatal(a.err)
		}
		if a.ok {
			granted++
		}
	}
	if granted != 3 {
		t.Errorf("%d waiters consented, want the 3 who asked about the consenting customer", granted)
	}
	if calls := src.snapshot(); len(calls) != 1 || len(calls[0].ids) != 2 {
		t.Errorf("calls = %+v, want one call with two ids", calls)
	}
}

func TestConsentBatcher_DuplicatesDoNotCountTowardsTheBatchLimit(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	src := newFakeConsent()
	w := &windows{}
	b := batcherFor(src, w, 2)
	defer b.Close()
	a, c := uuid.New(), uuid.New()
	src.granted[a], src.granted[c] = true, true

	done := make(chan answer, 3)
	ask := func(id uuid.UUID) {
		go func() {
			ok, err := b.Consented(t.Context(), domain.ChannelSMS, id)
			done <- answer{ok, err}
		}()
	}
	ask(a)
	waitForPending(t, b, domain.ChannelSMS, 1)
	ask(a) // the same customer again: two waiters, one id, so the batch of 2 is not full
	waitForPending(t, b, domain.ChannelSMS, 2)
	if n := len(src.snapshot()); n != 0 {
		t.Fatalf("the batch flushed after one distinct customer (%d calls)", n)
	}
	ask(c) // the second distinct customer fills it

	for range 3 {
		if r := <-done; r.err != nil || !r.ok {
			t.Errorf("answer = %+v, want consented", r)
		}
	}
	if calls := src.snapshot(); len(calls) != 1 || len(calls[0].ids) != 2 {
		t.Errorf("calls = %+v, want one call with two distinct ids", calls)
	}
}

func TestConsentBatcher_ChannelsAreBatchedSeparately(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	src := newFakeConsent()
	smsID, emailID := uuid.New(), uuid.New()
	src.granted[smsID], src.granted[emailID] = true, true
	w := &windows{}
	b := batcherFor(src, w, 100)
	defer b.Close()

	smsRes, emailRes := make(chan answer, 1), make(chan answer, 1)
	go func() {
		ok, err := b.Consented(t.Context(), domain.ChannelSMS, smsID)
		smsRes <- answer{ok, err}
	}()
	waitForPending(t, b, domain.ChannelSMS, 1)
	go func() {
		ok, err := b.Consented(t.Context(), domain.ChannelEmail, emailID)
		emailRes <- answer{ok, err}
	}()
	waitForPending(t, b, domain.ChannelEmail, 1)
	// Windows open in order: 0 is sms, 1 is email. Firing email's alone must
	// not flush sms.
	w.fire(t, 1)
	if a := <-emailRes; a.err != nil || !a.ok {
		t.Fatalf("email answer = %+v", a)
	}
	if calls := src.snapshot(); len(calls) != 1 || calls[0].channel != "email" || len(calls[0].ids) != 1 || calls[0].ids[0] != emailID {
		t.Fatalf("after email's window the calls are %+v, want only email's", calls)
	}
	w.fire(t, 0)

	if a := <-smsRes; a.err != nil || !a.ok {
		t.Fatalf("sms answer = %+v", a)
	}
	if calls := src.snapshot(); len(calls) != 2 || calls[1].channel != "sms" || len(calls[1].ids) != 1 || calls[1].ids[0] != smsID {
		t.Errorf("calls = %+v, want sms's own call second", calls)
	}
}

func TestConsentBatcher_ACustomerTheSourceOmitsIsNotConsented(t *testing.T) {
	// Fail closed: only an id the source returns counts as consent.
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	src := newFakeConsent() // grants nobody
	w := &windows{}
	b := batcherFor(src, w, 1)
	defer b.Close()

	ok, err := b.Consented(t.Context(), domain.ChannelSMS, uuid.New())

	if err != nil || ok {
		t.Errorf("Consented = %v, %v; want false, nil", ok, err)
	}
}

func TestConsentBatcher_CloseReleasesWaitersAndStopsGoroutines(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	src := newFakeConsent()
	w := &windows{}
	b := batcherFor(src, w, 100)

	res := make(chan answer, 2)
	for range 2 {
		go func() {
			ok, err := b.Consented(t.Context(), domain.ChannelSMS, uuid.New())
			res <- answer{ok, err}
		}()
	}
	waitForPending(t, b, domain.ChannelSMS, 2)

	b.Close()

	for range 2 {
		if a := <-res; !errors.Is(a.err, sender.ErrClosed) || a.ok {
			t.Errorf("waiter = %+v, want ErrClosed", a)
		}
	}
	if len(src.snapshot()) != 0 {
		t.Error("Close flushed a batch; it must not start new work")
	}
	if _, err := b.Consented(t.Context(), domain.ChannelSMS, uuid.New()); !errors.Is(err, sender.ErrClosed) {
		t.Errorf("Consented after Close = %v, want ErrClosed", err)
	}
	b.Close() // idempotent
}

func TestConsentBatcher_CloseCancelsACallInFlight(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	src := newFakeConsent()
	src.block = make(chan struct{}) // never released: the call hangs until its context ends
	// An hour, so only Close can end the call in time.
	b := sender.NewConsentBatcher(src, sender.BatchOptions{MaxBatch: 1, CallTimeout: time.Hour}, discardLog(), prometheus.NewRegistry())

	res := make(chan answer, 1)
	go func() {
		ok, err := b.Consented(t.Context(), domain.ChannelSMS, uuid.New())
		res <- answer{ok, err}
	}()
	<-src.called // the call is in flight

	closed := make(chan struct{})
	go func() { b.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("Close did not return: it must cancel the call in flight")
	}

	if a := <-res; !errors.Is(a.err, sender.ErrClosed) || a.ok {
		t.Errorf("waiter = %+v, want ErrClosed", a)
	}
}

func TestConsentBatcher_CloseWaitsForACallInFlightToReturn(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	src := newFakeConsent()
	src.block = make(chan struct{})
	src.afterCancel = make(chan struct{})
	b := sender.NewConsentBatcher(src, sender.BatchOptions{MaxBatch: 1}, discardLog(), prometheus.NewRegistry())
	go func() { _, _ = b.Consented(t.Context(), domain.ChannelSMS, uuid.New()) }()
	<-src.called

	closed := make(chan struct{})
	go func() { b.Close(); close(closed) }()
	// Close cancels the call, which is now winding down and held by the test.
	// If Close returned without waiting for it, it would be done within a few
	// scheduler turns.
	for range 200 {
		runtime.Gosched()
	}
	select {
	case <-closed:
		t.Fatal("Close returned while a crm call was still running")
	default:
	}
	close(src.afterCancel)

	<-closed
}

func TestConsentBatcher_ACallThatHangsEndsAtCallTimeout(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	src := newFakeConsent()
	src.block = make(chan struct{})
	b := sender.NewConsentBatcher(src, sender.BatchOptions{MaxBatch: 1, CallTimeout: 10 * time.Millisecond}, discardLog(), prometheus.NewRegistry())
	defer b.Close()

	ok, err := b.Consented(t.Context(), domain.ChannelSMS, uuid.New())

	if !errors.Is(err, context.DeadlineExceeded) || ok {
		t.Errorf("Consented = %v, %v; want a deadline error", ok, err)
	}
}

func TestConsentBatcher_CallerWithAnAlreadyDeadContextReturnsItsError(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	src := newFakeConsent()
	b := batcherFor(src, &windows{}, 100)
	defer b.Close()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := b.Consented(ctx, domain.ChannelSMS, uuid.New())

	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if w, _ := b.Pending(domain.ChannelSMS); w != 0 {
		t.Errorf("a dead caller joined the batch (%d waiting)", w)
	}
}

func TestConsentBatcher_Metrics(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	src := newFakeConsent()
	reg := prometheus.NewRegistry()
	w := &windows{}
	b := sender.NewConsentBatcher(src, sender.BatchOptions{MaxBatch: 2, After: w.after}, discardLog(), reg)
	defer b.Close()

	// The batch records its metrics before it answers its waiters, so the
	// test waits for both answers; reading the metrics any earlier races the
	// flush on a slow machine.
	var smsDone sync.WaitGroup
	for range 2 { // one full batch of two
		smsDone.Go(func() { _, _ = b.Consented(t.Context(), domain.ChannelSMS, uuid.New()) })
	}
	<-src.called
	smsDone.Wait()
	src.mu.Lock()
	src.err = errors.New("down")
	src.mu.Unlock()
	failed := make(chan struct{})
	go func() {
		_, _ = b.Consented(t.Context(), domain.ChannelEmail, uuid.New())
		close(failed)
	}()
	waitForPending(t, b, domain.ChannelEmail, 1)
	w.fire(t, 1)
	<-failed

	if got := metric(t, reg, "consent_calls_total", map[string]string{"channel": "sms", "result": "ok"}); got != 1 {
		t.Errorf("sms ok calls = %v, want 1", got)
	}
	if got := metric(t, reg, "consent_calls_total", map[string]string{"channel": "email", "result": "error"}); got != 1 {
		t.Errorf("email error calls = %v, want 1", got)
	}
	if got := metric(t, reg, "consent_batch_size", map[string]string{"channel": "sms"}); got != 1 {
		t.Errorf("sms batch observations = %v, want 1", got)
	}
	if got := metricSum(t, reg, "consent_batch_size", map[string]string{"channel": "sms"}); got != 2 {
		t.Errorf("sms batch size sum = %v, want 2", got)
	}
}
