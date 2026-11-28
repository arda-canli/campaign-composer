package live_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/live"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
)

// Row 1: a notification and one tick make a new snapshot.
func TestHub_ANotificationAndATickPushANewSnapshot(t *testing.T) {
	leakCheck(t)
	e := newEnv(t)
	c := e.campaignWith(1, sms, sms, email)
	e.start()
	e.listening()

	ch, _ := e.subscribe(c.ID)
	first := recv(t, ch)
	if first.CampaignID != c.ID || first.Status != domain.StatusSending || first.Version != c.Version {
		t.Errorf("initial snapshot = %+v, want campaign %s sending at version %d", first, c.ID, c.Version)
	}
	if got, want := count(first, sms, domain.StateQueued), 2; got != want {
		t.Errorf("initial sms queued = %d, want %d", got, want)
	}
	if got, want := count(first, email, domain.StateQueued), 1; got != want {
		t.Errorf("initial email queued = %d, want %d", got, want)
	}
	if !first.At.Equal(campaigntest.Epoch) {
		t.Errorf("At = %v, want the injected clock's %v", first.At, campaigntest.Epoch)
	}
	if first.Totals["queued"] != 3 || first.Totals["accepted"] != 0 {
		t.Errorf("initial totals = %v, want 3 queued and 0 accepted", first.Totals)
	}
	for _, st := range domain.AllMessageStates() {
		if _, ok := first.Totals[string(st)]; !ok {
			t.Errorf("totals lack the state %q: the JSON shape must be stable", st)
		}
	}

	e.move(c.ID, 1, sms, domain.StateAccepted)
	e.Clock.Advance(time.Second)
	e.notify(c.ID)
	e.waitMetric("live_notifications_total", map[string]string{"watched": "true"}, 1)
	e.Tick.settle(t)

	second := recv(t, ch)
	if got, want := count(second, sms, domain.StateAccepted), 1; got != want {
		t.Errorf("sms accepted after the notification = %d, want %d", got, want)
	}
	if got, want := count(second, sms, domain.StateQueued), 1; got != want {
		t.Errorf("sms queued after the notification = %d, want %d", got, want)
	}
	if second.Totals["accepted"] != 1 || second.Totals["queued"] != 2 {
		t.Errorf("totals = %v, want 1 accepted and 2 queued", second.Totals)
	}
	if !second.At.Equal(campaigntest.Epoch.Add(time.Second)) {
		t.Errorf("At = %v, want it read at the advanced time", second.At)
	}
	requireQuiet(t, ch)
}

// A finished campaign's snapshot carries its timestamps and failure reason.
func TestHub_TheSnapshotCarriesTheCampaignsOwnFields(t *testing.T) {
	leakCheck(t)
	e := newEnv(t)
	c := e.campaignIn(1, domain.StatusFailed)
	e.start()
	e.listening()

	ch, _ := e.subscribe(c.ID)
	got := recv(t, ch)

	if got.Status != domain.StatusFailed || got.FailureReason != "audience export failed" {
		t.Errorf("snapshot = %+v, want failed with its reason", got)
	}
	if got.CompletedAt != nil || got.MaterializedAt != nil {
		t.Errorf("timestamps = %v and %v, want both null for a campaign that never finished or materialised",
			got.CompletedAt, got.MaterializedAt)
	}
	if got.Version != 3 {
		t.Errorf("version = %d, want 3 (created, approving, failed)", got.Version)
	}
}

// Row 2: the debounce collapses a burst into one read and one push.
func TestHub_FiftyNotificationsBetweenTicksMakeOneReadAndOnePush(t *testing.T) {
	leakCheck(t)
	e := newEnv(t)
	c := e.campaignWith(1, sms, sms)
	e.start()
	e.listening()
	a, _ := e.subscribe(c.ID)
	b, _ := e.subscribe(c.ID)
	recv(t, a)
	recv(t, b)
	readsBefore := e.Reads.reads(t)
	pushesBefore := e.metric("live_pushes_total", nil)
	readsMetricBefore := e.metric("live_reads_total", nil)

	e.move(c.ID, 1, sms, domain.StateAccepted)
	// Fifty separate transactions: Postgres folds duplicates inside one.
	for range 50 {
		e.notify(c.ID)
	}
	e.waitMetric("live_notifications_total", map[string]string{"watched": "true"}, 50)
	e.Tick.settle(t)

	if got := e.Reads.reads(t) - readsBefore; got != 1 {
		t.Errorf("snapshots read for 50 notifications = %d, want 1", got)
	}
	if got := e.metric("live_reads_total", nil) - readsMetricBefore; got != 1 {
		t.Errorf("live_reads_total rose by %v, want 1", got)
	}
	for name, ch := range map[string]<-chan live.Snapshot{"a": a, "b": b} {
		if got := count(recv(t, ch), sms, domain.StateAccepted); got != 1 {
			t.Errorf("subscriber %s: accepted = %d, want 1", name, got)
		}
		requireQuiet(t, ch)
	}
	if got := e.metric("live_pushes_total", nil) - pushesBefore; got != 2 {
		t.Errorf("live_pushes_total rose by %v, want 2 (one per subscriber)", got)
	}
	if got := e.metric("live_notifications_total", map[string]string{"watched": "true"}); got != 50 {
		t.Errorf("watched notifications = %v, want 50", got)
	}
}

// Row 3: however many watch a campaign, a tick reads it once.
func TestHub_FiveSubscribersShareOneReadPerTick(t *testing.T) {
	leakCheck(t)
	e := newEnv(t)
	c := e.campaignWith(1, sms, email)
	e.start()
	e.listening()
	var subs []<-chan live.Snapshot
	for range 5 {
		ch, _ := e.subscribe(c.ID)
		recv(t, ch)
		subs = append(subs, ch)
	}
	readsBefore := e.Reads.reads(t)

	e.move(c.ID, 1, sms, domain.StateAccepted)
	e.notify(c.ID)
	e.waitMetric("live_notifications_total", map[string]string{"watched": "true"}, 1)
	e.Tick.settle(t)

	if got := e.Reads.reads(t) - readsBefore; got != 1 {
		t.Errorf("snapshots read for 5 subscribers = %d, want 1", got)
	}
	first := recv(t, subs[0])
	if count(first, sms, domain.StateAccepted) != 1 {
		t.Fatalf("snapshot = %+v, want 1 sms accepted", first)
	}
	for i, ch := range subs[1:] {
		if diff := cmp.Diff(first, recv(t, ch)); diff != "" {
			t.Errorf("subscriber %d got a different snapshot (-first +this):\n%s", i+1, diff)
		}
	}
	if got := e.metric("live_subscribers", nil); got != 5 {
		t.Errorf("live_subscribers = %v, want 5", got)
	}
	if got := e.metric("live_campaigns_watched", nil); got != 1 {
		t.Errorf("live_campaigns_watched = %v, want 1", got)
	}
}

// Row 4: the heartbeat covers the changes nobody notifies about.
func TestHub_TheHeartbeatRereadsACampaignWhoseMessagesChangedSilently(t *testing.T) {
	leakCheck(t)
	e := newEnv(t)
	c := e.campaignWith(1, sms, sms)
	e.start()
	e.listening()
	ch, _ := e.subscribe(c.ID)
	recv(t, ch)

	// What the send worker does: moves messages and tells nobody.
	e.move(c.ID, 1, sms, domain.StateAccepted)
	e.Tick.settle(t)
	requireQuiet(t, ch) // nothing is dirty, so a debounce tick alone reads nothing

	e.Tick.fire(t, heartbeat)
	e.Tick.settle(t)

	got := recv(t, ch)
	if count(got, sms, domain.StateAccepted) != 1 || count(got, sms, domain.StateQueued) != 1 {
		t.Errorf("counts after the heartbeat = %v, want 1 accepted and 1 queued", got.Counts[sms])
	}
	if n := e.metric("live_notifications_total", map[string]string{"watched": "true"}); n != 0 {
		t.Errorf("watched notifications = %v: the change must have been found without one", n)
	}
}

func TestHub_TheHeartbeatRereadsOnlyCampaignsThatCanStillChange(t *testing.T) {
	leakCheck(t)
	e := newEnv(t)
	cases := []struct {
		status domain.CampaignStatus
		reread bool
	}{
		{domain.StatusDraft, false},
		// Scheduled (D-023): nothing about it can change silently; the
		// promotion is announced by a notification of its own.
		{domain.StatusScheduled, false},
		{domain.StatusApproving, true},
		{domain.StatusSending, true},
		{domain.StatusCompleted, false},
		{domain.StatusFailed, false},
	}
	// Every campaign exists, and every transition has been notified, before the
	// hub listens, so no stray notification can mark one dirty.
	ids := make([]uuid.UUID, len(cases))
	for i, tc := range cases {
		ids[i] = e.campaignIn(uint(i+1), tc.status).ID
		e.move(ids[i], 1, sms, domain.StateAccepted)
	}
	e.start()
	e.listening()
	subs := make([]<-chan live.Snapshot, len(cases))
	for i, tc := range cases {
		subs[i], _ = e.subscribe(ids[i])
		if got := recv(t, subs[i]); got.Status != tc.status || count(got, sms, domain.StateAccepted) != 1 {
			t.Fatalf("initial snapshot of the %s campaign = %+v", tc.status, got)
		}
		// Changed after the read, silently.
		e.move(ids[i], 1, sms, domain.StateQueued)
	}
	readsBefore := e.Reads.reads(t)

	e.Tick.fire(t, heartbeat)
	e.Tick.settle(t)

	want := int64(0)
	for i, tc := range cases {
		if !tc.reread {
			requireQuiet(t, subs[i])
			continue
		}
		want++
		if got := recv(t, subs[i]); count(got, sms, domain.StateQueued) != 1 {
			t.Errorf("the %s campaign was not re-read on the heartbeat: %v", tc.status, got.Counts[sms])
		}
	}
	if got := e.Reads.reads(t) - readsBefore; got != want {
		t.Errorf("snapshots read on the heartbeat = %d, want %d (approving and sending only)", got, want)
	}
}

// The gap between the first read and the LISTEN is covered too.
func TestHub_AChangeBeforeTheListenIsNotMissed(t *testing.T) {
	leakCheck(t)
	e := newEnv(t)
	c := e.campaignWith(1, sms, sms)
	ch, _ := e.subscribe(c.ID) // before Run: nobody listens yet
	recv(t, ch)
	e.move(c.ID, 1, sms, domain.StateAccepted)
	e.notify(c.ID) // lost: no session is listening

	e.start()
	e.listening()
	e.Tick.settle(t)

	if got := count(recv(t, ch), sms, domain.StateAccepted); got != 1 {
		t.Errorf("sms accepted = %d, want the change made before the LISTEN", got)
	}
	if n := e.metric("live_notifications_total", map[string]string{"watched": "true"}); n != 0 {
		t.Errorf("watched notifications = %v, want 0: the change was found without one", n)
	}
}

// Row 5: a lost LISTEN connection is replaced, and nothing is missed.
func TestHub_ReconnectsAfterTheListenConnectionIsKilled(t *testing.T) {
	leakCheck(t)
	e := newEnv(t)
	c := e.campaignWith(1, sms, sms)
	e.start()
	e.listening()
	ch, _ := e.subscribe(c.ID)
	recv(t, ch)
	readsBefore := e.Reads.reads(t)

	var pid int
	err := e.Pool.QueryRow(t.Context(), `
		SELECT pid FROM pg_stat_activity
		 WHERE datname = current_database() AND pid <> pg_backend_pid() AND query ILIKE 'LISTEN%'`).Scan(&pid)
	if err != nil {
		t.Fatalf("finding the hub's LISTEN backend: %v", err)
	}
	var killed bool
	if err := e.Pool.QueryRow(t.Context(), `SELECT pg_terminate_backend($1)`, pid).Scan(&killed); err != nil || !killed {
		t.Fatalf("terminate backend %d: killed=%v err=%v", pid, killed, err)
	}

	// The hub notices, gives up its connection and waits before trying again.
	e.waitGauge("live_listening", 0)
	first := e.Gate.asking(t)
	if first < 50*time.Millisecond || first > 100*time.Millisecond {
		t.Errorf("first backoff = %v, want 100ms with equal jitter (50ms to 100ms)", first)
	}
	// This change and its notification happen while nobody is listening: the
	// notification is lost for good.
	e.move(c.ID, 1, sms, domain.StateAccepted)
	e.notify(c.ID)
	if got := e.metric("live_listen_reconnects_total", nil); got != 0 {
		t.Fatalf("reconnects = %v before the backoff ended", got)
	}

	e.Gate.let(t)
	e.waitMetric("live_listen_reconnects_total", nil, 1)
	e.Tick.settle(t)

	got := recv(t, ch)
	if count(got, sms, domain.StateAccepted) != 1 {
		t.Errorf("counts after the reconnect = %v, want the change made while disconnected", got.Counts[sms])
	}
	if n := e.metric("live_notifications_total", map[string]string{"watched": "true"}); n != 0 {
		t.Errorf("watched notifications = %v: the change must have been found by the re-read, not a notification", n)
	}
	if n := e.Reads.reads(t) - readsBefore; n != 1 {
		t.Errorf("snapshots read after the reconnect = %d, want 1", n)
	}

	// The new connection works.
	e.move(c.ID, 2, sms, domain.StateAccepted)
	e.notify(c.ID)
	e.waitMetric("live_notifications_total", map[string]string{"watched": "true"}, 1)
	e.Tick.settle(t)
	if got := count(recv(t, ch), sms, domain.StateAccepted); got != 2 {
		t.Errorf("sms accepted after a notification on the new connection = %d, want 2", got)
	}
	if got := e.metric("live_listen_reconnects_total", nil); got != 1 {
		t.Errorf("reconnects = %v, want exactly 1", got)
	}
}

// Row 6: a subscriber that does not read never holds anyone up.
func TestHub_ASlowSubscriberNeitherBlocksOthersNorMissesTheLatest(t *testing.T) {
	leakCheck(t)
	e := newEnv(t)
	c := e.campaignWith(1, sms, sms, sms)
	e.start()
	e.listening()
	slow, _ := e.subscribe(c.ID)
	fast, _ := e.subscribe(c.ID)
	recv(t, fast) // the slow one leaves its initial snapshot unread too

	for round := uint(1); round <= 3; round++ {
		e.move(c.ID, round, sms, domain.StateAccepted)
		e.notify(c.ID)
		e.waitMetric("live_notifications_total", map[string]string{"watched": "true"}, float64(round))
		e.Tick.settle(t)
		if got := count(recv(t, fast), sms, domain.StateAccepted); got != int(round) {
			t.Fatalf("round %d: the fast subscriber saw %d accepted, want %d", round, got, round)
		}
	}

	if got := count(recv(t, slow), sms, domain.StateAccepted); got != 3 {
		t.Errorf("the slow subscriber's first read saw %d accepted, want the latest (3)", got)
	}
	requireQuiet(t, slow) // the older snapshots were replaced, not queued
}

// Row 9: leaving cleans up after itself.
func TestHub_UnsubscribingRemovesTheSubscriberAndStopsWatching(t *testing.T) {
	leakCheck(t)
	e := newEnv(t)
	c := e.campaignWith(1, sms)
	e.start()
	e.listening()
	a, unsubA := e.subscribe(c.ID)
	_, unsubB := e.subscribe(c.ID)
	recv(t, a)

	unsubA()
	unsubA() // safe to call twice
	if got := e.metric("live_subscribers", nil); got != 1 {
		t.Errorf("live_subscribers = %v after one of two left, want 1", got)
	}
	if got := e.metric("live_campaigns_watched", nil); got != 1 {
		t.Errorf("live_campaigns_watched = %v with one subscriber left, want 1", got)
	}
	if _, ok := <-a; ok {
		t.Error("the unsubscribed channel is still open")
	}

	unsubB()
	if got := e.metric("live_subscribers", nil); got != 0 {
		t.Errorf("live_subscribers = %v, want 0", got)
	}
	if got := e.metric("live_campaigns_watched", nil); got != 0 {
		t.Errorf("live_campaigns_watched = %v after the last subscriber left, want 0", got)
	}

	// Nobody watches it now: a notification is ignored, and no read follows.
	readsBefore := e.Reads.reads(t)
	e.notify(c.ID)
	e.waitMetric("live_notifications_total", map[string]string{"watched": "false"}, 1)
	e.Tick.settle(t)
	if got := e.Reads.reads(t) - readsBefore; got != 0 {
		t.Errorf("snapshots read for an unwatched campaign = %d, want 0", got)
	}
	if got := e.metric("live_notifications_total", map[string]string{"watched": "true"}); got != 0 {
		t.Errorf("watched notifications = %v, want 0", got)
	}
}

func TestHub_CloseEndsEverySubscriptionAndRefusesNewOnes(t *testing.T) {
	leakCheck(t)
	e := newEnv(t)
	c := e.campaignWith(1, sms)
	e.start()
	a, _ := e.subscribe(c.ID)
	b, _ := e.subscribe(c.ID)

	e.Hub.Close()

	for name, ch := range map[string]<-chan live.Snapshot{"a": a, "b": b} {
		waitClosed(t, name, ch)
	}
	if _, _, err := e.Hub.Subscribe(t.Context(), c.ID); !errors.Is(err, live.ErrClosed) {
		t.Errorf("Subscribe after Close = %v, want live.ErrClosed", err)
	}
	e.Hub.Close() // idempotent
}

func TestHub_WhenRunsContextEndsEverySubscriptionEnds(t *testing.T) {
	leakCheck(t)
	e := newEnv(t)
	c := e.campaignWith(1, sms)
	cancel := e.start()
	e.listening()
	a, _ := e.subscribe(c.ID)

	cancel()

	waitClosed(t, "a", a)
	if _, _, err := e.Hub.Subscribe(t.Context(), c.ID); !errors.Is(err, live.ErrClosed) {
		t.Errorf("Subscribe after Run ended = %v, want live.ErrClosed", err)
	}
}

// waitClosed drains ch until it is closed.
func waitClosed(t *testing.T, name string, ch <-chan live.Snapshot) {
	t.Helper()
	ctx := deadline(t)
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return
			}
		case <-ctx.Done():
			t.Fatalf("subscription %s did not end", name)
		}
	}
}

func TestHub_SubscribeErrors(t *testing.T) {
	leakCheck(t)
	e := newEnv(t, func(o *live.Options) { o.MaxSubscribers = 1 })
	c := e.campaignWith(1, sms)
	e.start()

	if _, _, err := e.Hub.Subscribe(t.Context(), uuid.New()); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Subscribe to an unknown campaign = %v, want store.ErrNotFound", err)
	}
	// The failed attempt must not keep its place.
	_, unsub, err := e.Hub.Subscribe(t.Context(), c.ID)
	if err != nil {
		t.Fatalf("Subscribe after a failed one: %v (the slot leaked)", err)
	}
	if _, _, err := e.Hub.Subscribe(t.Context(), c.ID); !errors.Is(err, live.ErrTooManySubscribers) {
		t.Errorf("Subscribe over the limit = %v, want live.ErrTooManySubscribers", err)
	}
	unsub()
	if _, unsub, err := e.Hub.Subscribe(t.Context(), c.ID); err != nil {
		t.Errorf("Subscribe after one left: %v", err)
	} else {
		unsub()
	}
}

func TestNewHub_RefusesAnUnusableConfiguration(t *testing.T) {
	e := newEnv(t)
	for name, tweak := range map[string]func(*live.Options){
		"no pool":            func(o *live.Options) { o.Pool = nil },
		"no store":           func(o *live.Options) { o.Store = nil },
		"negative debounce":  func(o *live.Options) { o.Debounce = -1 },
		"negative heartbeat": func(o *live.Options) { o.Heartbeat = -1 },
		"negative keepalive": func(o *live.Options) { o.KeepAlive = -1 },
		"negative max":       func(o *live.Options) { o.MaxSubscribers = -1 },
	} {
		o := e.opts
		o.Registerer = prometheus.NewRegistry()
		tweak(&o)
		if _, err := live.NewHub(o); err == nil {
			t.Errorf("%s: NewHub succeeded", name)
		}
	}
	// Metric names are taken once per registry; the failure leaves it as it was.
	if _, err := live.NewHub(e.opts); err == nil {
		t.Error("a second hub on the same registry succeeded")
	}
	// Zero values are the defaults.
	if _, err := live.NewHub(live.Options{Pool: e.Pool, Store: e.Store}); err != nil {
		t.Errorf("NewHub with defaults: %v", err)
	}
}

// The hub runs once, and a closed hub does not run at all.
func TestHub_RunRefusesASecondRunAndAClosedHub(t *testing.T) {
	leakCheck(t)
	e := newEnv(t)
	e.start()
	e.listening()
	// Already over, so that a Run that did start would return rather than wait.
	over, end := context.WithCancel(t.Context())
	end()

	if err := e.Hub.Run(over); err == nil {
		t.Error("a second Run on a running hub succeeded")
	}

	e.Hub.Close()
	if err := e.Hub.Run(over); !errors.Is(err, live.ErrClosed) {
		t.Errorf("Run on a closed hub = %v, want live.ErrClosed", err)
	}
}

// A payload that is not a campaign id (the campaigntest listener sends such
// markers on the same channel) is counted as nobody's and changes nothing.
func TestHub_IgnoresANotificationThatIsNotACampaignID(t *testing.T) {
	leakCheck(t)
	e := newEnv(t)
	c := e.campaignWith(1, sms)
	e.start()
	e.listening()
	ch, _ := e.subscribe(c.ID)
	recv(t, ch)
	readsBefore := e.Reads.reads(t)

	if _, err := e.Pool.Exec(t.Context(), `SELECT pg_notify($1, $2)`, store.CampaignEventsChannel, "marker-not-a-uuid"); err != nil {
		t.Fatal(err)
	}
	e.waitMetric("live_notifications_total", map[string]string{"watched": "false"}, 1)
	e.Tick.settle(t)

	requireQuiet(t, ch)
	if got := e.Reads.reads(t) - readsBefore; got != 0 {
		t.Errorf("snapshots read for a notification that names no campaign = %d, want 0", got)
	}
}

// With no way to connect, the hub keeps trying with a growing wait, and says
// so: it is not listening, and it has not "reconnected".
func TestHub_BacksOffWhileItCannotConnect(t *testing.T) {
	leakCheck(t)
	e := newEnv(t)
	e.Pool.Close() // every attempt to acquire a connection now fails
	e.start()

	for attempt, window := range [][2]time.Duration{
		{50 * time.Millisecond, 100 * time.Millisecond},
		{100 * time.Millisecond, 200 * time.Millisecond},
		{200 * time.Millisecond, 400 * time.Millisecond},
	} {
		d := e.Gate.asking(t)
		if d < window[0] || d > window[1] {
			t.Errorf("wait before attempt %d = %v, want %v to %v (100ms doubling, equal jitter)", attempt+2, d, window[0], window[1])
		}
		e.Gate.let(t)
	}
	if got := e.metric("live_listening", nil); got != 0 {
		t.Errorf("live_listening = %v with no connection, want 0", got)
	}
	if got := e.metric("live_listen_reconnects_total", nil); got != 0 {
		t.Errorf("reconnects = %v, want 0: it never connected", got)
	}
}

// A read that fails is logged by campaign id alone, counted, and tried again
// on the next tick.
func TestHub_AFailedReadIsLoggedAndRetriedOnTheNextTick(t *testing.T) {
	leakCheck(t)
	var logs lockedBuffer
	e := newEnv(t, func(o *live.Options) {
		o.Log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	c := e.campaignWith(1, sms)
	e.start()
	e.listening()
	ch, _ := e.subscribe(c.ID)
	recv(t, ch)

	e.Reads.failNext(1)
	e.move(c.ID, 1, sms, domain.StateAccepted)
	e.notify(c.ID)
	e.waitMetric("live_notifications_total", map[string]string{"watched": "true"}, 1)
	e.Tick.fire(t, debounce)
	e.waitMetric("live_read_errors_total", nil, 1)
	requireQuiet(t, ch)

	e.Tick.fire(t, debounce) // returns once the failed tick is over, and retries
	if got := count(recv(t, ch), sms, domain.StateAccepted); got != 1 {
		t.Errorf("sms accepted after the retry = %d, want 1", got)
	}

	out := logs.String()
	if !strings.Contains(out, c.ID.String()) || !strings.Contains(out, "level=WARN") {
		t.Errorf("the failed read was not logged as a warning naming the campaign:\n%s", out)
	}
	for _, secret := range []string{"+905550000000", "Elif"} {
		if strings.Contains(out, secret) {
			t.Errorf("the log contains %q:\n%s", secret, out)
		}
	}
}

// lockedBuffer is a buffer the hub's goroutines and the test can share.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
