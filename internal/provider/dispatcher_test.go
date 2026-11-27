package provider_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"go.uber.org/goleak"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/platform/retry"
	"github.com/arda-canli/campaign-composer/internal/provider"
	"github.com/arda-canli/campaign-composer/internal/signing"
)

const testCallbackSecret = "callback-secret-0123456789-abcdefghij"

// halfJitterPolicy is the production backoff shape with the randomness fixed
// at one half, so the delay after attempt n is exactly 500ms x 2^(n-1) / 2.
func halfJitterPolicy() retry.Policy {
	return retry.Policy{Base: 500 * time.Millisecond, Max: 30 * time.Second, Multiplier: 2, Jitter: retry.FullJitter, Rand: func() float64 { return 0.5 }}
}

// receiver is a stand-in for the app's callback intake. It verifies the
// signature the way the app will and records every event.
type receiver struct {
	srv      *httptest.Server
	verifier signing.Verifier

	mu      sync.Mutex
	posts   int
	events  []contract.CallbackEvent
	byEvent map[string]int
	badSigs int
	types   []string
	// reply picks the status code of the call-th post (1-based); nil means 200.
	reply func(call int, ev contract.CallbackEvent) int
}

func newReceiver(t testing.TB, clk clock.Clock, reply func(call int, ev contract.CallbackEvent) int) *receiver {
	t.Helper()
	r := &receiver{
		verifier: signing.Verifier{Secrets: [][]byte{[]byte(testCallbackSecret)}, Tolerance: 5 * time.Minute, Clock: clk},
		byEvent:  map[string]int{},
		reply:    reply,
	}
	r.srv = httptest.NewServer(http.HandlerFunc(r.handle))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *receiver) handle(w http.ResponseWriter, req *http.Request) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		http.Error(w, "read", http.StatusBadRequest)
		return
	}
	r.mu.Lock()
	if req.Method != http.MethodPost {
		r.mu.Unlock()
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	r.types = append(r.types, req.Header.Get("Content-Type"))
	if err := r.verifier.Verify(req.Header.Get(signing.Header), body); err != nil {
		r.badSigs++
		r.mu.Unlock()
		http.Error(w, "signature", http.StatusUnauthorized)
		return
	}
	var ev contract.CallbackEvent
	if err := json.Unmarshal(body, &ev); err != nil {
		r.mu.Unlock()
		http.Error(w, "json", http.StatusBadRequest)
		return
	}
	r.posts++
	call := r.posts
	r.events = append(r.events, ev)
	r.byEvent[ev.EventID]++
	reply := r.reply
	r.mu.Unlock()

	status := http.StatusOK
	if reply != nil {
		status = reply(call, ev)
	}
	w.WriteHeader(status)
}

func (r *receiver) postCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.posts
}

func (r *receiver) badSignatures() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.badSigs
}

func (r *receiver) contentTypes() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.types...)
}

// eventCounts returns how often each event_id was posted.
func (r *receiver) eventCounts() map[string]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]int, len(r.byEvent))
	for id, n := range r.byEvent {
		out[id] = n
	}
	return out
}

func (r *receiver) eventsSeen() []contract.CallbackEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]contract.CallbackEvent(nil), r.events...)
}

func (f *lifecycleBase) dispatcher(t testing.TB, store provider.CallbackStore, url string, mutate func(*provider.DispatcherOptions)) *provider.Dispatcher {
	t.Helper()
	o := provider.DispatcherOptions{
		Channel: contract.ChannelSMS, Store: store, Clock: f.clk, URL: url, Secret: config.Secret(testCallbackSecret),
		Policy: halfJitterPolicy(), Workers: 4, Timeout: 2 * time.Second, Lease: 30 * time.Second, MaxAttempts: 3,
		Metrics: f.m, Log: f.log,
	}
	if mutate != nil {
		mutate(&o)
	}
	d, err := provider.NewDispatcher(o)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// advanceAll moves every due message to its final status, as the advancer
// would, so the dispatcher tests start from real pending callbacks.
func (f *lifecycleFixture) advanceAll(t *testing.T, ch contract.Channel) {
	t.Helper()
	if _, err := f.advancer(t, ch, 1000).Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// insertPending adds n messages that are delivered and whose callback is due.
func (f *lifecycleFixture) insertPending(t *testing.T, ch contract.Channel, n int) {
	t.Helper()
	f.insertMany(t, ch, n, 0)
	if _, err := f.pool.Exec(t.Context(), `
		UPDATE provider_messages
		SET status = 'delivered', next_transition_at = NULL, callback_state = 'pending', callback_due_at = $1
		WHERE channel = $2`, f.clk.Now(), string(ch)); err != nil {
		t.Fatal(err)
	}
}

func TestNewDispatcherRejectsBadOptions(t *testing.T) {
	f := newLifecycleBase(contract.ChannelSMS)
	good := provider.DispatcherOptions{
		Channel: contract.ChannelSMS, Store: &fakeCallbacks{}, Clock: f.clk, URL: "http://app:8080/internal/delivery-events/sms",
		Secret: config.Secret(testCallbackSecret), Policy: halfJitterPolicy(), Workers: 4, Timeout: 5 * time.Second,
		Lease: 30 * time.Second, MaxAttempts: 3, Metrics: f.m,
	}
	for name, mutate := range map[string]func(*provider.DispatcherOptions){
		"unknown channel":      func(o *provider.DispatcherOptions) { o.Channel = "fax" },
		"no store":             func(o *provider.DispatcherOptions) { o.Store = nil },
		"no metrics":           func(o *provider.DispatcherOptions) { o.Metrics = nil },
		"no secret":            func(o *provider.DispatcherOptions) { o.Secret = "" },
		"no url":               func(o *provider.DispatcherOptions) { o.URL = "" },
		"relative url":         func(o *provider.DispatcherOptions) { o.URL = "/internal/delivery-events" },
		"ftp url":              func(o *provider.DispatcherOptions) { o.URL = "ftp://app/x" },
		"url without host":     func(o *provider.DispatcherOptions) { o.URL = "http:///x" },
		"no workers":           func(o *provider.DispatcherOptions) { o.Workers = 0 },
		"no timeout":           func(o *provider.DispatcherOptions) { o.Timeout = 0 },
		"no attempts":          func(o *provider.DispatcherOptions) { o.MaxAttempts = 0 },
		"lease below timeout":  func(o *provider.DispatcherOptions) { o.Lease = 5 * time.Second },
		"lease within a queue": func(o *provider.DispatcherOptions) { o.Lease = 10 * time.Second }, // two timeouts deep: the second post of a worker would outlive it
	} {
		o := good
		mutate(&o)
		if _, err := provider.NewDispatcher(o); err == nil {
			t.Errorf("%s: NewDispatcher succeeded", name)
		}
	}
	if _, err := provider.NewDispatcher(good); err != nil {
		t.Errorf("valid options: %v", err)
	}
}

var uuidV5 = regexp.MustCompile(`^evt_[0-9a-f]{8}-[0-9a-f]{4}-5[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestDispatcherPostsEachDueCallbackOnceWithASignedEvent(t *testing.T) {
	f := newLifecycleFixture(t, contract.ChannelSMS)
	f.insert(t, planned{id: "sms_ok", key: "camp:cust-1:sms", status: contract.StatusDelivered, dueAfter: time.Second})
	f.insert(t, planned{id: "sms_bad", key: "camp:cust-2:sms", status: contract.StatusUndelivered, errCode: "30003", dueAfter: time.Second})
	f.insert(t, planned{id: "sms_wait", key: "camp:cust-3:sms", dueAfter: time.Hour}) // not advanced yet: no callback
	f.clk.Advance(2 * time.Second)
	f.advanceAll(t, contract.ChannelSMS)
	rcv := newReceiver(t, f.clk, nil)
	d := f.dispatcher(t, f.store, rcv.srv.URL, nil)

	sent, err := d.Tick(t.Context())
	if err != nil || sent != 2 {
		t.Fatalf("Tick = %d, %v; want 2", sent, err)
	}

	got := map[string]contract.CallbackEvent{}
	for _, ev := range rcv.eventsSeen() {
		got[ev.ProviderMessageID] = ev
	}
	now := f.clk.Now()
	for id, want := range map[string]contract.CallbackEvent{
		"sms_ok":  {MessageID: "camp:cust-1:sms", ProviderMessageID: "sms_ok", Channel: contract.ChannelSMS, Status: contract.StatusDelivered, OccurredAt: now},
		"sms_bad": {MessageID: "camp:cust-2:sms", ProviderMessageID: "sms_bad", Channel: contract.ChannelSMS, Status: contract.StatusUndelivered, ErrorCode: "30003", OccurredAt: now},
	} {
		ev := got[id]
		if !uuidV5.MatchString(ev.EventID) {
			t.Errorf("%s: event_id %q is not evt_ + a version-5 uuid", id, ev.EventID)
		}
		ev.EventID = ""
		if diff := cmp.Diff(want, ev); diff != "" {
			t.Errorf("%s event (-want +got):\n%s", id, diff)
		}
		if row := f.row(t, id); row.CallbackState != "delivered" || row.CallbackDueAt != nil {
			t.Errorf("%s row = %+v, want callback delivered", id, row)
		}
	}
	if got["sms_ok"].EventID == got["sms_bad"].EventID {
		t.Error("two messages share an event id")
	}
	if n := rcv.badSignatures(); n != 0 {
		t.Errorf("%d callbacks failed signature verification", n)
	}
	for _, ct := range rcv.contentTypes() {
		if ct != "application/json" {
			t.Errorf("Content-Type = %q", ct)
		}
	}

	// Delivered callbacks are finished: nothing is posted again.
	f.clk.Advance(time.Hour)
	if sent, err := d.Tick(t.Context()); err != nil || sent != 0 {
		t.Errorf("second Tick = %d, %v; want 0", sent, err)
	}
	if rcv.postCount() != 2 {
		t.Errorf("%d posts, want exactly one per message", rcv.postCount())
	}
	if got := metric(t, f.reg, "provider_callbacks_total", map[string]string{"channel": "sms", "result": "delivered"}); got != 2 {
		t.Errorf("callbacks{delivered} = %v, want 2", got)
	}
	if got := metric(t, f.reg, "provider_callback_duration_seconds", nil); got != 2 {
		t.Errorf("callback duration observations = %v, want 2", got)
	}
	if strings.Contains(f.logs.String(), "5551234567") {
		t.Errorf("a recipient reached the logs:\n%s", f.logs)
	}
}

func TestDispatcherEventIDIsStableAcrossResends(t *testing.T) {
	f := newLifecycleFixture(t, contract.ChannelSMS)
	f.insert(t, planned{id: "sms_a", key: "a", dueAfter: -time.Second})
	f.advanceAll(t, contract.ChannelSMS)
	rcv := newReceiver(t, f.clk, func(call int, _ contract.CallbackEvent) int {
		if call == 1 {
			return http.StatusServiceUnavailable
		}
		return http.StatusOK
	})
	d := f.dispatcher(t, f.store, rcv.srv.URL, nil)

	if _, err := d.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.clk.Advance(time.Minute)
	if _, err := d.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}

	evs := rcv.eventsSeen()
	if len(evs) != 2 || evs[0].EventID != evs[1].EventID {
		t.Fatalf("events = %+v, want two posts carrying one event_id (the app dedupes on it)", evs)
	}
}

func TestDispatcherRetriesWithBackoffThenDelivers(t *testing.T) {
	f := newLifecycleFixture(t, contract.ChannelSMS)
	f.insert(t, planned{id: "sms_a", key: "a", dueAfter: -time.Second})
	f.advanceAll(t, contract.ChannelSMS)
	rcv := newReceiver(t, f.clk, func(call int, _ contract.CallbackEvent) int {
		if call <= 2 {
			return http.StatusServiceUnavailable
		}
		return http.StatusOK
	})
	d := f.dispatcher(t, f.store, rcv.srv.URL, nil)
	start := f.clk.Now()

	// Attempt 1 fails: due again after Delay(1) = 250 ms.
	if sent, err := d.Tick(t.Context()); err != nil || sent != 1 {
		t.Fatalf("tick 1 = %d, %v", sent, err)
	}
	row := f.row(t, "sms_a")
	if row.CallbackState != "pending" || row.CallbackAttempts != 1 || row.CallbackDueAt == nil || !row.CallbackDueAt.Equal(start.Add(250*time.Millisecond)) {
		t.Fatalf("after attempt 1: %+v, want pending, 1 attempt, due start+250ms", row)
	}
	if row.CallbackLastError == nil || *row.CallbackLastError != "http 503" {
		t.Errorf("last error = %v, want a short status description", row.CallbackLastError)
	}
	if sent, _ := d.Tick(t.Context()); sent != 0 {
		t.Fatalf("a retry that is not due was posted (%d)", sent)
	}

	// Attempt 2 fails: due after Delay(2) = 500 ms.
	f.clk.Advance(250 * time.Millisecond)
	if sent, err := d.Tick(t.Context()); err != nil || sent != 1 {
		t.Fatalf("tick 2 = %d, %v", sent, err)
	}
	row = f.row(t, "sms_a")
	if row.CallbackAttempts != 2 || row.CallbackDueAt == nil || !row.CallbackDueAt.Equal(f.clk.Now().Add(500*time.Millisecond)) {
		t.Fatalf("after attempt 2: %+v, want 2 attempts, due now+500ms", row)
	}
	f.clk.Advance(499 * time.Millisecond)
	if sent, _ := d.Tick(t.Context()); sent != 0 {
		t.Fatalf("a retry 1ms early was posted (%d)", sent)
	}

	// Attempt 3 succeeds.
	f.clk.Advance(time.Millisecond)
	if sent, err := d.Tick(t.Context()); err != nil || sent != 1 {
		t.Fatalf("tick 3 = %d, %v", sent, err)
	}
	row = f.row(t, "sms_a")
	if row.CallbackState != "delivered" || row.CallbackAttempts != 3 {
		t.Errorf("final row = %+v, want delivered after 3 attempts", row)
	}
	if rcv.postCount() != 3 {
		t.Errorf("%d posts, want 3", rcv.postCount())
	}
	for result, want := range map[string]float64{"retry": 2, "delivered": 1, "dead": 0} {
		if got := metric(t, f.reg, "provider_callbacks_total", map[string]string{"result": result}); got != want {
			t.Errorf("callbacks{%s} = %v, want %v", result, got, want)
		}
	}
}

func TestDispatcherGivesUpAfterMaxAttempts(t *testing.T) {
	f := newLifecycleFixture(t, contract.ChannelSMS)
	f.insert(t, planned{id: "sms_a", key: "a", dueAfter: -time.Second})
	f.advanceAll(t, contract.ChannelSMS)
	rcv := newReceiver(t, f.clk, func(int, contract.CallbackEvent) int { return http.StatusServiceUnavailable })
	d := f.dispatcher(t, f.store, rcv.srv.URL, nil)

	for range 10 { // far more ticks than attempts: it must stop by itself
		if _, err := d.Tick(t.Context()); err != nil {
			t.Fatal(err)
		}
		f.clk.Advance(time.Minute)
	}

	row := f.row(t, "sms_a")
	if row.CallbackState != "dead" || row.CallbackAttempts != 3 || row.CallbackDueAt != nil {
		t.Errorf("row = %+v, want dead after exactly 3 attempts", row)
	}
	if rcv.postCount() != 3 {
		t.Errorf("%d posts, want 3", rcv.postCount())
	}
	if got := metric(t, f.reg, "provider_callbacks_total", map[string]string{"result": "dead"}); got != 1 {
		t.Errorf("callbacks{dead} = %v, want 1", got)
	}
	if !strings.Contains(f.logs.String(), `"level":"ERROR"`) {
		t.Errorf("giving up must be logged at Error:\n%s", f.logs)
	}
}

func TestDispatcherPermanentRejectionIsDeadAfterOneAttempt(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusBadRequest, http.StatusNotFound, http.StatusFound} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			f := newLifecycleFixture(t, contract.ChannelSMS)
			f.insert(t, planned{id: "sms_a", key: "a", dueAfter: -time.Second})
			f.advanceAll(t, contract.ChannelSMS)
			rcv := newReceiver(t, f.clk, func(int, contract.CallbackEvent) int { return status })
			d := f.dispatcher(t, f.store, rcv.srv.URL, nil)

			for range 3 {
				if _, err := d.Tick(t.Context()); err != nil {
					t.Fatal(err)
				}
				f.clk.Advance(time.Minute)
			}

			row := f.row(t, "sms_a")
			if row.CallbackState != "dead" || row.CallbackAttempts != 1 {
				t.Errorf("row = %+v, want dead after 1 attempt", row)
			}
			if rcv.postCount() != 1 {
				t.Errorf("%d posts, want 1: a permanent rejection is not retried", rcv.postCount())
			}
			var logged bool
			for _, rec := range f.logs.Records(t) {
				if rec["level"] == "ERROR" && fmt.Sprint(rec["status"]) == fmt.Sprint(status) {
					logged = true
				}
			}
			if !logged {
				t.Errorf("no Error log line carrying status %d:\n%s", status, f.logs)
			}
		})
	}
}

func TestDispatcherRetriesTransientFailures(t *testing.T) {
	tests := map[string]int{"request timeout": http.StatusRequestTimeout, "too many requests": http.StatusTooManyRequests, "bad gateway": http.StatusBadGateway}
	for name, status := range tests {
		t.Run(name, func(t *testing.T) {
			f := newLifecycleFixture(t, contract.ChannelSMS)
			f.insert(t, planned{id: "sms_a", key: "a", dueAfter: -time.Second})
			f.advanceAll(t, contract.ChannelSMS)
			rcv := newReceiver(t, f.clk, func(int, contract.CallbackEvent) int { return status })

			if _, err := f.dispatcher(t, f.store, rcv.srv.URL, nil).Tick(t.Context()); err != nil {
				t.Fatal(err)
			}

			if row := f.row(t, "sms_a"); row.CallbackState != "pending" || row.CallbackAttempts != 1 {
				t.Errorf("row = %+v, want pending for another try", row)
			}
		})
	}
}

func TestDispatcherRetriesTimeoutsAndNetworkErrors(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		f := newLifecycleFixture(t, contract.ChannelSMS)
		f.insert(t, planned{id: "sms_a", key: "a", dueAfter: -time.Second})
		f.advanceAll(t, contract.ChannelSMS)
		// The handler never answers. It is released at cleanup so the server
		// can shut down: it cannot rely on the client's disconnect, which the
		// server only notices once the request body has been read.
		release := make(chan struct{})
		hung := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			select {
			case <-r.Context().Done():
			case <-release:
			}
		}))
		t.Cleanup(hung.Close)
		t.Cleanup(func() { close(release) }) // runs before hung.Close
		d := f.dispatcher(t, f.store, hung.URL, func(o *provider.DispatcherOptions) { o.Timeout = 50 * time.Millisecond; o.Lease = time.Minute })

		if _, err := d.Tick(t.Context()); err != nil {
			t.Fatal(err)
		}

		row := f.row(t, "sms_a")
		if row.CallbackState != "pending" || row.CallbackAttempts != 1 || row.CallbackLastError == nil || *row.CallbackLastError != "timeout" {
			t.Errorf("row = %+v (last error %v), want pending after a timeout", row, row.CallbackLastError)
		}
	})
	t.Run("connection refused", func(t *testing.T) {
		f := newLifecycleFixture(t, contract.ChannelSMS)
		f.insert(t, planned{id: "sms_a", key: "a", dueAfter: -time.Second})
		f.advanceAll(t, contract.ChannelSMS)
		gone := httptest.NewServer(http.NotFoundHandler())
		url := gone.URL
		gone.Close()

		if _, err := f.dispatcher(t, f.store, url, nil).Tick(t.Context()); err != nil {
			t.Fatal(err)
		}

		row := f.row(t, "sms_a")
		if row.CallbackState != "pending" || row.CallbackAttempts != 1 || row.CallbackLastError == nil || *row.CallbackLastError == "" {
			t.Errorf("row = %+v, want pending with an error description", row)
		}
		if strings.Contains(*row.CallbackLastError, "http://") {
			t.Errorf("last error %q contains the URL; it should be a short description", *row.CallbackLastError)
		}
	})
}

// failingSettle simulates a dispatcher that crashes after posting but before
// recording the outcome.
type failingSettle struct{ provider.CallbackStore }

func (failingSettle) SettleCallback(context.Context, string, provider.Settlement) (bool, error) {
	return false, errors.New("database went away")
}

func TestDispatcherReclaimsExpiredLeasesAndKeepsLiveOnes(t *testing.T) {
	f := newLifecycleFixture(t, contract.ChannelSMS)
	f.insert(t, planned{id: "sms_a", key: "a", dueAfter: -time.Second})
	f.advanceAll(t, contract.ChannelSMS)
	rcv := newReceiver(t, f.clk, nil)

	// The first dispatcher posts, then dies before settling: the row stays
	// in_flight under a 30 s lease.
	crashing := f.dispatcher(t, failingSettle{f.store}, rcv.srv.URL, nil)
	if sent, err := crashing.Tick(t.Context()); err != nil || sent != 1 {
		t.Fatalf("first Tick = %d, %v", sent, err)
	}
	if row := f.row(t, "sms_a"); row.CallbackState != "in_flight" {
		t.Fatalf("row = %+v, want in_flight", row)
	}

	healthy := f.dispatcher(t, f.store, rcv.srv.URL, nil)
	f.clk.Advance(29 * time.Second)
	if sent, err := healthy.Tick(t.Context()); err != nil || sent != 0 {
		t.Fatalf("Tick with a live lease = %d, %v; another dispatcher owns the row", sent, err)
	}

	f.clk.Advance(time.Second)
	if sent, err := healthy.Tick(t.Context()); err != nil || sent != 1 {
		t.Fatalf("Tick after the lease = %d, %v; want a re-claim", sent, err)
	}
	evs := rcv.eventsSeen()
	if len(evs) != 2 || evs[0].EventID != evs[1].EventID {
		t.Fatalf("events = %+v, want the same event_id twice so the app dedupes", evs)
	}
	if row := f.row(t, "sms_a"); row.CallbackState != "delivered" {
		t.Errorf("row = %+v, want delivered", row)
	}
}

func TestDispatcherOnlyHandlesItsOwnChannel(t *testing.T) {
	f := newLifecycleFixture(t, contract.ChannelSMS)
	f.insert(t, planned{id: "sms_a", key: "a", dueAfter: -time.Second})
	f.insert(t, planned{id: "email_a", key: "a", channel: contract.ChannelEmail, dueAfter: -time.Second})
	f.advanceAll(t, contract.ChannelSMS)
	f.advanceAll(t, contract.ChannelEmail)
	rcv := newReceiver(t, f.clk, nil)

	if sent, err := f.dispatcher(t, f.store, rcv.srv.URL, nil).Tick(t.Context()); err != nil || sent != 1 {
		t.Fatalf("Tick = %d, %v; want only the sms callback", sent, err)
	}
	if row := f.row(t, "email_a"); row.CallbackState != "pending" {
		t.Errorf("sms dispatcher took an email callback: %+v", row)
	}
}

func TestDispatchersRunningTogetherNeverPostTheSameEventTwice(t *testing.T) {
	const rows = 300
	f := newLifecycleFixture(t, contract.ChannelSMS)
	f.insertPending(t, contract.ChannelSMS, rows)
	rcv := newReceiver(t, f.clk, nil)

	var wg sync.WaitGroup
	for range 2 {
		d := f.dispatcher(t, f.store, rcv.srv.URL, func(o *provider.DispatcherOptions) { o.Client = rcv.srv.Client() })
		wg.Go(func() {
			for {
				sent, err := d.Tick(context.WithoutCancel(t.Context()))
				if err != nil {
					t.Errorf("Tick: %v", err)
					return
				}
				if sent == 0 {
					return
				}
			}
		})
	}
	wg.Wait()

	counts := rcv.eventCounts()
	if len(counts) != rows {
		t.Errorf("%d distinct events, want %d", len(counts), rows)
	}
	for id, n := range counts {
		if n != 1 {
			t.Fatalf("event %s was posted %d times within one lease", id, n)
		}
	}
	var delivered int
	if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM provider_messages WHERE callback_state = 'delivered'`).Scan(&delivered); err != nil || delivered != rows {
		t.Errorf("%d callbacks delivered (err %v), want %d", delivered, err, rows)
	}
}

func TestDispatcherPostsConcurrentlyUpToTheWorkerLimit(t *testing.T) {
	const workers = 3
	f := newLifecycleFixture(t, contract.ChannelSMS)
	f.insertPending(t, contract.ChannelSMS, 6)

	var (
		mu       sync.Mutex
		current  int
		peak     int
		reached  = make(chan struct{})
		reachedO sync.Once
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		current++
		peak = max(peak, current)
		if current == workers {
			reachedO.Do(func() { close(reached) })
		}
		mu.Unlock()
		// Hold every request until `workers` of them are in flight at once:
		// with fewer workers than that, this never fills and the test times out.
		select {
		case <-reached:
		case <-r.Context().Done():
		}
		mu.Lock()
		current--
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	d := f.dispatcher(t, f.store, srv.URL, func(o *provider.DispatcherOptions) { o.Workers = workers })
	if sent, err := d.Tick(t.Context()); err != nil || sent != 6 {
		t.Fatalf("Tick = %d, %v; want 6", sent, err)
	}
	if peak != workers {
		t.Errorf("peak concurrency = %d, want exactly the %d workers", peak, workers)
	}
}

// fakeCallbacks is an in-memory CallbackStore for tests of the loop logic.
type fakeCallbacks struct {
	mu       sync.Mutex
	claims   int
	queue    []provider.Callback // handed out by the next claim
	settled  map[string]provider.Settlement
	backlog  int
	counts   int
	onClaim  func(call int)
	onSettle func()
}

func (s *fakeCallbacks) ClaimCallbacks(_ context.Context, _ contract.Channel, _, _ time.Time, limit int) ([]provider.Callback, error) {
	s.mu.Lock()
	s.claims++
	call := s.claims
	n := min(limit, len(s.queue))
	out := s.queue[:n]
	s.queue = s.queue[n:]
	hook := s.onClaim
	s.mu.Unlock()
	if hook != nil {
		hook(call)
	}
	return out, nil
}

func (s *fakeCallbacks) SettleCallback(_ context.Context, id string, st provider.Settlement) (bool, error) {
	s.mu.Lock()
	if s.settled == nil {
		s.settled = map[string]provider.Settlement{}
	}
	s.settled[id] = st
	hook := s.onSettle
	s.mu.Unlock()
	if hook != nil {
		hook()
	}
	return true, nil
}

func (s *fakeCallbacks) CountCallbackBacklog(context.Context, contract.Channel) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.counts++
	return s.backlog, nil
}

func callbacks(n int) []provider.Callback {
	out := make([]provider.Callback, n)
	for i := range out {
		out[i] = provider.Callback{
			ID: fmt.Sprintf("sms_%d", i), IdempotencyKey: fmt.Sprintf("key-%d", i), Channel: contract.ChannelSMS,
			Status: contract.StatusDelivered, UpdatedAt: lifecycleStart,
		}
	}
	return out
}

func TestDispatcherSamplesTheBacklogAtMostEveryFiveSeconds(t *testing.T) {
	f := newLifecycleBase(contract.ChannelSMS)
	store := &fakeCallbacks{backlog: 42}
	d := f.dispatcher(t, store, "http://127.0.0.1:1/unused", nil)

	for _, step := range []struct {
		advance   time.Duration
		wantCount int
	}{{0, 1}, {4999 * time.Millisecond, 1}, {time.Millisecond, 2}, {time.Hour, 3}} {
		f.clk.Advance(step.advance)
		if _, err := d.Tick(t.Context()); err != nil {
			t.Fatal(err)
		}
		if store.counts != step.wantCount {
			t.Fatalf("after +%v: %d backlog queries, want %d", step.advance, store.counts, step.wantCount)
		}
	}
	if got := metric(t, f.reg, "provider_callback_backlog", nil); got != 42 {
		t.Errorf("backlog gauge = %v, want 42", got)
	}
}

func TestDispatcherRunTicksAgainAtOnceWhileBatchesAreFull(t *testing.T) {
	f := newLifecycleBase(contract.ChannelSMS)
	rcv := newReceiver(t, f.clk, nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// Two workers claim 4 per tick (two per worker): 12 callbacks are three
	// full batches, and the fourth claim finds the queue empty.
	store := &fakeCallbacks{queue: callbacks(12)}
	store.onClaim = func(call int) {
		if call == 4 {
			cancel() // the queue is drained; end the test
		}
	}
	d := f.dispatcher(t, store, rcv.srv.URL, func(o *provider.DispatcherOptions) { o.Workers = 2 })

	done := make(chan error, 1)
	go func() { done <- d.Run(ctx, time.Hour) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run = %v, want nil after cancellation", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run waited for the interval although batches were full")
	}
	if rcv.postCount() != 12 || len(store.settled) != 12 {
		t.Errorf("posted %d, settled %d; want 12 and 12", rcv.postCount(), len(store.settled))
	}
}

func TestDispatcherRunWaitsForInFlightPostsOnShutdown(t *testing.T) {
	f := newLifecycleBase(contract.ChannelSMS)
	inFlight, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(inFlight)
		<-release
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	store := &fakeCallbacks{queue: callbacks(1)}
	d := f.dispatcher(t, store, srv.URL, nil)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx, time.Hour) }()

	<-inFlight
	cancel()
	select {
	case err := <-done:
		t.Fatalf("Run returned (%v) while a callback was still being posted", err)
	default:
	}
	close(release)

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run = %v, want nil", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after the in-flight post finished")
	}
	// The outcome of that post was still recorded, although ctx was done.
	if st, ok := store.settled["sms_0"]; !ok || st.State != provider.CallbackDelivered {
		t.Errorf("settled = %+v, want sms_0 delivered", store.settled)
	}
}

func TestDispatcherRunStopsPromptlyAndLeavesNoGoroutines(t *testing.T) {
	defer goleak.VerifyNone(t, goleak.IgnoreCurrent())
	f := newLifecycleBase(contract.ChannelSMS)
	rcv := newReceiver(t, f.clk, nil)
	// Not rcv.srv.Client(): the test owns this client so it can close its idle
	// connections, which would otherwise show up as leaked goroutines.
	client := &http.Client{Transport: &http.Transport{}}
	settled := make(chan struct{}, 5)
	store := &fakeCallbacks{queue: callbacks(5), onSettle: func() { settled <- struct{}{} }}
	d := f.dispatcher(t, store, rcv.srv.URL, func(o *provider.DispatcherOptions) { o.Client = client })

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx, time.Hour) }()
	for range 5 {
		select {
		case <-settled:
		case <-time.After(10 * time.Second):
			t.Fatal("callbacks were not delivered")
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run = %v, want nil", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return")
	}

	client.CloseIdleConnections()
	rcv.srv.Close()
	rcv.srv.Client().CloseIdleConnections()
}

func TestDispatcherRunRejectsANonPositiveInterval(t *testing.T) {
	f := newLifecycleBase(contract.ChannelSMS)
	d := f.dispatcher(t, &fakeCallbacks{}, "http://127.0.0.1:1/x", nil)
	if err := d.Run(t.Context(), 0); err == nil {
		t.Error("Run(0) succeeded")
	}
}

func TestDispatcherDoesNotFollowRedirects(t *testing.T) {
	f := newLifecycleFixture(t, contract.ChannelSMS)
	f.insert(t, planned{id: "sms_a", key: "a", dueAfter: -time.Second})
	f.advanceAll(t, contract.ChannelSMS)
	elsewhere := newReceiver(t, f.clk, nil)
	// 307 would make a following client re-send the signed body, method and
	// all, to a place nobody configured.
	redirector := httptest.NewServer(http.RedirectHandler(elsewhere.srv.URL, http.StatusTemporaryRedirect))
	t.Cleanup(redirector.Close)

	if _, err := f.dispatcher(t, f.store, redirector.URL, nil).Tick(t.Context()); err != nil {
		t.Fatal(err)
	}

	if elsewhere.postCount() != 0 {
		t.Error("the redirect was followed")
	}
	if row := f.row(t, "sms_a"); row.CallbackState != "dead" {
		t.Errorf("row = %+v, want dead (a redirecting URL is misconfigured)", row)
	}
}

func TestDispatcherLastErrorStaysValidUTF8WhenTruncated(t *testing.T) {
	f := newLifecycleFixture(t, contract.ChannelSMS)
	f.insert(t, planned{id: "sms_a", key: "a", dueAfter: -time.Second})
	f.advanceAll(t, contract.ChannelSMS)
	// A transport error with a long message made of multi-byte characters:
	// cutting it at a byte offset would split a character, and Postgres
	// refuses invalid UTF-8.
	long := "x" + strings.Repeat("ğ", 300) // byte 200 falls inside a character
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New(long) })}
	d := f.dispatcher(t, f.store, "http://app.invalid/x", func(o *provider.DispatcherOptions) { o.Client = client })

	if _, err := d.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}

	row := f.row(t, "sms_a")
	if row.CallbackState != "pending" || row.CallbackLastError == nil || len(*row.CallbackLastError) == 0 || len(*row.CallbackLastError) > 200 {
		t.Errorf("row = %+v (last error %v), want it recorded and at most 200 bytes", row, row.CallbackLastError)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
