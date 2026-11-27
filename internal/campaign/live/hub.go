// Package live feeds the dashboard (F5): one hub per api process keeps a
// single LISTEN connection on the campaign_events channel and pushes a status
// snapshot of a campaign to every browser watching it, over server-sent
// events.
//
// The database does the telling and the hub does the reading. A change to a
// campaign (a status move, an applied delivery callback, the completion sweep)
// NOTIFYs the campaign's id; the hub only marks that campaign dirty. Once per
// debounce tick it reads each dirty campaign one time, however many browsers
// watch it, and hands the same snapshot to all of them. The send worker's own
// moves are deliberately silent (a NOTIFY per send would serialise commits),
// so the hub also re-reads the campaigns that can still change on a slow
// heartbeat.
package live

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/pacer"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/retry"
)

const (
	// RoutePattern is the route Handler serves; it reads the campaign id from
	// the {id} path value, so mount it under exactly this pattern.
	RoutePattern = "GET /v1/campaigns/{id}/live"

	// DefaultDebounce is the default for Options.Debounce: at most four pushes
	// a second per campaign.
	DefaultDebounce = 250 * time.Millisecond
	// DefaultHeartbeat is the default for Options.Heartbeat.
	DefaultHeartbeat = 2 * time.Second
	// DefaultKeepAlive is the default for Options.KeepAlive.
	DefaultKeepAlive = 15 * time.Second
	// DefaultMaxSubscribers is the default for Options.MaxSubscribers.
	DefaultMaxSubscribers = 1000

	// readTimeout bounds one snapshot read, so a stalled database cannot hold
	// a tick, and with it every other campaign's push, for longer.
	readTimeout = 5 * time.Second
	// maxParallelReads bounds how many campaigns one tick reads at once: a
	// tick with many dirty campaigns finishes within the debounce period
	// without taking every connection of the pool.
	maxParallelReads = 8
	// closeTimeout bounds closing the LISTEN connection, which may be dead.
	closeTimeout = 2 * time.Second
)

// Errors Subscribe returns, to be told apart with errors.Is. An unknown
// campaign is store.ErrNotFound.
var (
	// ErrTooManySubscribers means the process already holds MaxSubscribers
	// streams.
	ErrTooManySubscribers = errors.New("live: too many subscribers")
	// ErrClosed means the hub is shut down.
	ErrClosed = errors.New("live: hub closed")
)

// Store is what the hub reads; *store.Store implements it.
type Store interface {
	GetCampaign(ctx context.Context, id uuid.UUID) (domain.Campaign, error)
	CountsByState(ctx context.Context, id uuid.UUID) (domain.Counts, error)
}

// PacerState reads the throttle of each channel. *pacer.StateReader
// implements it.
type PacerState interface {
	States(ctx context.Context) ([]pacer.State, error)
}

// Options configures NewHub.
type Options struct {
	// Pool is the campaign database. The hub takes one connection from it for
	// LISTEN and keeps it, so count it in the pool's size. Required.
	Pool *pgxpool.Pool
	// Store reads the campaigns. Required.
	Store Store
	// Pacer is where a snapshot reads whether a channel is paused by the
	// provider's 429s. Nil leaves Snapshot.Pacing null.
	Pacer PacerState
	// Clock stamps Snapshot.At; nil means the system clock.
	Clock clock.Clock
	// Debounce is the tick at which dirty campaigns are read and pushed; zero
	// means DefaultDebounce.
	Debounce time.Duration
	// Heartbeat is how often campaigns that can still change are marked dirty
	// without a notification; zero means DefaultHeartbeat.
	Heartbeat time.Duration
	// KeepAlive is how often a stream writes a comment line when it has
	// nothing else to say, so proxies and load balancers keep it open; zero
	// means DefaultKeepAlive.
	KeepAlive time.Duration
	// MaxSubscribers caps the streams of this process; zero means
	// DefaultMaxSubscribers.
	MaxSubscribers int
	// Ticker makes a ticker for a period; tests inject one they fire by hand.
	// Nil uses time.NewTicker.
	Ticker func(d time.Duration) (<-chan time.Time, func())
	// Sleep waits between attempts to re-establish the LISTEN connection;
	// tests inject one that does not really wait. Nil uses retry.Sleep.
	Sleep retry.SleepFunc
	// Log receives campaign ids and errors, never recipient data; nil discards.
	Log *slog.Logger
	// Registerer receives the metrics; nil leaves them unexposed.
	Registerer prometheus.Registerer
}

// Snapshot is a campaign's status at one moment: what the dashboard shows.
//
// A campaign that is sending pushes one on every tick it is dirty, changed or
// not, so At doubles as "the numbers are fresh as of".
type Snapshot struct {
	CampaignID uuid.UUID             `json:"campaign_id"`
	Status     domain.CampaignStatus `json:"status"`
	Version    int                   `json:"version"`
	// Counts is the number of messages per channel and state, every one
	// present (zero when empty).
	Counts domain.Counts `json:"counts"`
	// Totals is the same per state, summed over the channels.
	Totals         map[string]int `json:"totals"`
	MaterializedAt *time.Time     `json:"materialized_at"`
	CompletedAt    *time.Time     `json:"completed_at"`
	FailureReason  string         `json:"failure_reason,omitempty"`
	// Pacing is each enabled channel's throttle, so the dashboard can show a
	// jam ("paused, retry after ...") that the counts alone cannot explain. It
	// is read with the counts, only for a campaign that is approving or
	// sending, and null for any other, and when the throttle could not be read:
	// the counts are worth sending without it.
	Pacing map[domain.Channel]ChannelPacing `json:"pacing"`
	// At is when this snapshot was read.
	At time.Time `json:"at"`
}

// ChannelPacing is one channel's throttle at the time of a snapshot. A pause
// that has already ended is not a pause.
type ChannelPacing struct {
	Paused bool `json:"paused"`
	// PausedUntil is when the pause ends; null unless Paused.
	PausedUntil *time.Time `json:"paused_until"`
}

// Hub fans campaign snapshots out to subscribers. Run it once; Subscribe and
// Handler are safe for concurrent use.
type Hub struct {
	pool      *pgxpool.Pool
	store     Store
	pacer     PacerState
	clock     clock.Clock
	debounce  time.Duration
	heartbeat time.Duration
	keepAlive time.Duration
	maxSubs   int
	ticker    func(time.Duration) (<-chan time.Time, func())
	sleep     retry.SleepFunc
	backoff   retry.Policy
	log       *slog.Logger
	m         *metrics

	mu      sync.Mutex // guards the fields below, and every watch's
	watches map[uuid.UUID]*watch
	subs    int
	running bool
	closed  bool
}

// NewHub validates o and returns a Hub. Nothing runs until Run is called.
func NewHub(o Options) (*Hub, error) {
	if o.Pool == nil {
		return nil, errors.New("live: a pool is required")
	}
	if o.Store == nil {
		return nil, errors.New("live: a store is required")
	}
	for name, d := range map[string]time.Duration{"debounce": o.Debounce, "heartbeat": o.Heartbeat, "keep-alive": o.KeepAlive} {
		if d < 0 {
			return nil, fmt.Errorf("live: the %s period must not be negative (got %v)", name, d)
		}
	}
	if o.MaxSubscribers < 0 {
		return nil, fmt.Errorf("live: the subscriber limit must not be negative (got %d)", o.MaxSubscribers)
	}
	h := &Hub{
		pool: o.Pool, store: o.Store, pacer: o.Pacer, clock: o.Clock,
		debounce: o.Debounce, heartbeat: o.Heartbeat, keepAlive: o.KeepAlive, maxSubs: o.MaxSubscribers,
		ticker: o.Ticker, sleep: o.Sleep, log: o.Log,
		// 100 ms doubling to 5 s: quick enough that a blip costs the dashboard
		// a moment, slow enough that a database that is down is not hammered.
		backoff: retry.Policy{Base: 100 * time.Millisecond, Max: 5 * time.Second, Multiplier: 2, Jitter: retry.EqualJitter},
		watches: make(map[uuid.UUID]*watch),
	}
	if h.clock == nil {
		h.clock = clock.Real{}
	}
	if h.debounce == 0 {
		h.debounce = DefaultDebounce
	}
	if h.heartbeat == 0 {
		h.heartbeat = DefaultHeartbeat
	}
	if h.keepAlive == 0 {
		h.keepAlive = DefaultKeepAlive
	}
	if h.maxSubs == 0 {
		h.maxSubs = DefaultMaxSubscribers
	}
	if h.ticker == nil {
		h.ticker = func(d time.Duration) (<-chan time.Time, func()) {
			t := time.NewTicker(d)
			return t.C, t.Stop
		}
	}
	if h.sleep == nil {
		h.sleep = retry.Sleep
	}
	if h.log == nil {
		h.log = slog.New(slog.DiscardHandler)
	}
	m, err := newMetrics(o.Registerer)
	if err != nil {
		return nil, fmt.Errorf("live: %w", err)
	}
	h.m = m
	return h, nil
}

// watch is one campaign someone is subscribed to.
type watch struct {
	id uuid.UUID
	// readMu serialises the reads of this campaign and the deliveries that
	// follow them, so a subscriber never sees an older snapshot after a newer
	// one.
	readMu sync.Mutex

	// The fields below are guarded by Hub.mu.
	subs   map[*sub]struct{}
	dirty  bool
	status domain.CampaignStatus // as of the last read
}

// sub is one subscriber: a channel of one, which only ever holds the latest
// snapshot.
type sub struct {
	ch chan Snapshot

	mu     sync.Mutex
	closed bool
}

func newSub() *sub { return &sub{ch: make(chan Snapshot, 1)} }

// offer replaces whatever the subscriber has not read yet with snap, and
// reports whether it did. It never blocks: a subscriber that reads slowly
// loses the snapshots it missed, which is right for a status display, and
// cannot hold up anyone else.
func (s *sub) offer(snap Snapshot) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	select {
	case <-s.ch:
	default:
	}
	// Room is guaranteed: the only senders are offers, which are serialised
	// by s.mu, and the buffer was just emptied.
	s.ch <- snap
	return true
}

func (s *sub) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.ch)
	}
}

// Run holds the LISTEN connection and drives the debounce and heartbeat ticks
// until ctx ends, then ends every stream and returns nil. A hub runs once.
func (h *Hub) Run(ctx context.Context) error {
	h.mu.Lock()
	switch {
	case h.closed:
		h.mu.Unlock()
		return ErrClosed
	case h.running:
		h.mu.Unlock()
		return errors.New("live: the hub is already running")
	}
	h.running = true
	h.mu.Unlock()

	debounce, stopDebounce := h.ticker(h.debounce)
	defer stopDebounce()
	heartbeat, stopHeartbeat := h.ticker(h.heartbeat)
	defer stopHeartbeat()

	var listener sync.WaitGroup
	listener.Go(func() { h.listen(ctx) })
	for {
		select {
		case <-ctx.Done():
			// Streams end first: http.Server.Shutdown waits for them, and the
			// listener may take a moment to close its connection.
			h.Close()
			listener.Wait()
			return nil
		case <-heartbeat:
			h.markActiveDirty()
		case <-debounce:
			h.flush(ctx)
		}
	}
}

// Subscribe starts watching a campaign. The first snapshot is already in the
// channel when it returns; later ones replace each other (see sub.offer). The
// returned function stops the subscription and closes the channel; it is safe
// to call more than once. The channel is also closed when the hub is.
//
// An unknown campaign is store.ErrNotFound, and a hub that is full or shut
// down is ErrTooManySubscribers or ErrClosed. ctx bounds the first read only.
func (h *Hub) Subscribe(ctx context.Context, id uuid.UUID) (<-chan Snapshot, func(), error) {
	s := newSub()
	w, err := h.add(id, s)
	if err != nil {
		return nil, nil, err
	}
	var once sync.Once
	unsub := func() { once.Do(func() { h.remove(w, s) }) }
	if err := h.read(ctx, w, s); err != nil {
		unsub()
		return nil, nil, err
	}
	return s.ch, unsub, nil
}

// add registers s as a subscriber of campaign id. The slot is taken before the
// first read, so a burst of requests cannot overshoot the limit and a full hub
// refuses without touching the database.
func (h *Hub) add(id uuid.UUID, s *sub) (*watch, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, ErrClosed
	}
	if h.subs >= h.maxSubs {
		return nil, ErrTooManySubscribers
	}
	w := h.watches[id]
	if w == nil {
		w = &watch{id: id, subs: make(map[*sub]struct{})}
		h.watches[id] = w
	}
	w.subs[s] = struct{}{}
	h.subs++
	h.gauges()
	return w, nil
}

// remove takes s out of w and stops watching the campaign with its last
// subscriber.
func (h *Hub) remove(w *watch, s *sub) {
	h.mu.Lock()
	if _, ok := w.subs[s]; ok {
		delete(w.subs, s)
		h.subs--
		if len(w.subs) == 0 && h.watches[w.id] == w {
			delete(h.watches, w.id)
		}
		h.gauges()
	}
	h.mu.Unlock()
	s.close()
}

// gauges publishes the counts; h.mu must be held.
func (h *Hub) gauges() {
	h.m.subscribers.Set(float64(h.subs))
	h.m.watched.Set(float64(len(h.watches)))
}

// read reads w's campaign and delivers the snapshot to only, or to every
// subscriber of w when only is nil.
func (h *Hub) read(ctx context.Context, w *watch, only *sub) error {
	w.readMu.Lock()
	defer w.readMu.Unlock()
	snap, err := h.snapshot(ctx, w.id)
	if err != nil {
		return err
	}
	h.mu.Lock()
	w.status = snap.Status
	targets := make([]*sub, 0, len(w.subs))
	if only != nil {
		targets = append(targets, only)
	} else {
		for s := range w.subs {
			targets = append(targets, s)
		}
	}
	h.mu.Unlock()
	for _, s := range targets {
		if s.offer(snap) {
			h.m.pushes.Inc()
		}
	}
	return nil
}

// snapshot reads the campaign, then its counts. The order matters: a campaign
// completes only after its last message has finished, so a read that sees
// "completed" and then counts the messages sees them finished too. The other
// order could show a completed campaign with messages still in flight.
func (h *Hub) snapshot(ctx context.Context, id uuid.UUID) (Snapshot, error) {
	h.m.reads.Inc()
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	at := h.clock.Now().UTC()
	c, err := h.store.GetCampaign(ctx, id)
	if err != nil {
		h.readFailed(err)
		return Snapshot{}, fmt.Errorf("live: read campaign: %w", err)
	}
	counts, err := h.store.CountsByState(ctx, id)
	if err != nil {
		h.readFailed(err)
		return Snapshot{}, fmt.Errorf("live: count messages: %w", err)
	}
	totals := make(map[string]int, len(domain.AllMessageStates()))
	for _, st := range domain.AllMessageStates() {
		totals[string(st)] = 0
	}
	for _, byState := range counts {
		for st, n := range byState {
			totals[string(st)] += n
		}
	}
	return Snapshot{
		CampaignID: id, Status: c.Status, Version: c.Version, Counts: counts, Totals: totals,
		MaterializedAt: c.MaterializedAt, CompletedAt: c.CompletedAt, FailureReason: c.FailureReason,
		Pacing: h.pacing(ctx, c), At: at,
	}, nil
}

// pacing reads the throttle of the channels c sends on, while it is approving
// or sending: any other campaign has nothing to throttle, and the answer is nil.
// A throttle that cannot be read is nil too, counted but not logged here: a
// database that is down would write a line per campaign per tick, and the
// campaign and counts reads fail loudly enough on their own.
func (h *Hub) pacing(ctx context.Context, c domain.Campaign) map[domain.Channel]ChannelPacing {
	if h.pacer == nil || (c.Status != domain.StatusApproving && c.Status != domain.StatusSending) {
		return nil
	}
	states, err := h.pacer.States(ctx)
	if err != nil {
		h.m.pacingReadErrors.Inc()
		return nil
	}
	enabled := domain.EnabledChannels(c.SMSBody, c.EmailSubject, c.EmailBody)
	out := make(map[domain.Channel]ChannelPacing, len(enabled))
	for _, st := range states {
		if !slices.Contains(enabled, st.Channel) {
			continue
		}
		cp := ChannelPacing{Paused: st.Paused}
		if st.Paused {
			cp.PausedUntil = st.PausedUntil
		}
		out[st.Channel] = cp
	}
	return out
}

// readFailed counts a failed read, except an unknown campaign: that is a
// caller's mistake, not a database problem.
func (h *Hub) readFailed(err error) {
	if !errors.Is(err, store.ErrNotFound) {
		h.m.readErrors.Inc()
	}
}

// Close ends every stream and refuses new subscribers. It is safe to call more
// than once; Run calls it when its context ends.
func (h *Hub) Close() {
	h.mu.Lock()
	h.closed = true
	var all []*sub
	for _, w := range h.watches {
		for s := range w.subs {
			all = append(all, s)
		}
		clear(w.subs)
	}
	clear(h.watches)
	h.subs = 0
	h.gauges()
	h.mu.Unlock()
	for _, s := range all {
		s.close()
	}
}
