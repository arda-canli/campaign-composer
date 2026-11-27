package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/platform/retry"
	"github.com/arda-canli/campaign-composer/internal/signing"
)

// CallbackState is where a message's status callback stands.
type CallbackState string

// The states of the callback_state column. A message starts at none; the
// advancer makes it pending; the dispatcher leases it as in_flight while it
// posts, and ends it delivered or dead. A retry goes back to pending, and a
// lease that runs out turns an in_flight row claimable again.
const (
	CallbackNone      CallbackState = "none"
	CallbackPending   CallbackState = "pending"
	CallbackInFlight  CallbackState = "in_flight"
	CallbackDelivered CallbackState = "delivered"
	CallbackDead      CallbackState = "dead"
)

// Callback is a claimed callback: what the event needs, and how many attempts
// have already failed.
type Callback struct {
	ID             string
	Channel        contract.Channel
	IdempotencyKey string
	Status         string
	ErrorCode      string
	// UpdatedAt is when the message reached Status.
	UpdatedAt time.Time
	Attempts  int
}

// Settlement is what the dispatcher records after an attempt.
type Settlement struct {
	// State is CallbackDelivered, CallbackDead or, to try again,
	// CallbackPending.
	State CallbackState
	// Attempts is how many attempts have now been made.
	Attempts int
	// DueAt is when a pending callback is next tried.
	DueAt time.Time
	// LastError is a short description of the failure; no bodies, no PII.
	// Empty keeps the previous one.
	LastError string
}

// CallbackStore is what the dispatcher needs of storage; PostgresStore is the
// implementation.
type CallbackStore interface {
	// ClaimCallbacks leases up to limit callbacks of channel that are due at
	// now, either pending or in flight under a lease that ran out. The lease
	// lasts until leaseUntil. Concurrent callers get different callbacks.
	ClaimCallbacks(ctx context.Context, channel contract.Channel, now, leaseUntil time.Time, limit int) ([]Callback, error)
	// SettleCallback records the outcome of one attempt, but only while the
	// callback is still in flight. It reports whether it was.
	SettleCallback(ctx context.Context, id string, s Settlement) (bool, error)
	// CountCallbackBacklog returns how many callbacks of channel wait to be
	// delivered, pending or in flight.
	CountCallbackBacklog(ctx context.Context, channel contract.Channel) (int, error)
}

const (
	// claimsPerWorker sizes a claim: with this many callbacks per worker, the
	// last one a worker posts starts after at most claimsPerWorker-1 timeouts,
	// so a lease longer than claimsPerWorker timeouts cannot expire under a
	// callback that is merely waiting its turn.
	claimsPerWorker = 2
	// backlogEvery bounds how often the backlog gauge queries the database.
	backlogEvery = 5 * time.Second
	// settleTimeout bounds recording an outcome after the post has finished.
	settleTimeout = 5 * time.Second
	// lastErrorMax keeps callback_last_error short.
	lastErrorMax = 200
	// drainMax is how much of a response body is read so the connection can
	// be reused; callback answers are tiny, anything bigger is not worth it.
	drainMax = 4 << 10
)

// DefaultCallbackPolicy is the retry backoff for failed callbacks: 500 ms
// doubling to at most 30 s, with full jitter so retries after an app outage
// do not arrive in lockstep.
func DefaultCallbackPolicy() retry.Policy {
	return retry.Policy{Base: 500 * time.Millisecond, Max: 30 * time.Second, Multiplier: 2, Jitter: retry.FullJitter}
}

// DispatcherOptions configures NewDispatcher. Every field except Clock,
// Client and Log is required.
type DispatcherOptions struct {
	// Channel is the one channel this process serves.
	Channel contract.Channel
	Store   CallbackStore
	// Clock supplies "now" for leases, signatures and retry times; nil means
	// the system clock.
	Clock clock.Clock
	// URL is the app's absolute http(s) intake URL for this channel.
	URL string
	// Secret signs every callback (X-Signature).
	Secret config.Secret
	// Client posts the callbacks; nil builds one with keep-alive connections
	// sized to Workers that does not follow redirects.
	Client *http.Client
	// Policy spaces out the retries of a failed callback.
	Policy retry.Policy
	// Workers bounds the posts in flight at once.
	Workers int
	// Timeout bounds one post.
	Timeout time.Duration
	// Lease is how long a claimed callback stays reserved. It must exceed
	// claimsPerWorker timeouts (see claimsPerWorker).
	Lease time.Duration
	// MaxAttempts is how many attempts a callback gets before it is dead.
	MaxAttempts int
	Metrics     *LifecycleMetrics
	// Log receives permanent failures and operational notes; nil discards.
	Log *slog.Logger
}

// Dispatcher posts signed delivery-status callbacks to the app, at least once.
// A callback is claimed under a lease, posted, and then settled; no database
// transaction stays open across the HTTP call, and a dispatcher that crashes
// mid-post leaves a row that becomes claimable when its lease runs out. The
// resend carries the same event_id, so the app can tell a duplicate. It is
// safe for concurrent use, and any number of replicas can run.
type Dispatcher struct {
	channel     contract.Channel
	store       CallbackStore
	clock       clock.Clock
	url         string
	secret      []byte
	client      *http.Client
	policy      retry.Policy
	workers     int
	timeout     time.Duration
	lease       time.Duration
	maxAttempts int
	metrics     *LifecycleMetrics
	log         *slog.Logger

	mu            sync.Mutex
	backlogSample time.Time
}

// NewDispatcher validates o and returns a Dispatcher.
func NewDispatcher(o DispatcherOptions) (*Dispatcher, error) {
	switch {
	case !o.Channel.Valid():
		return nil, fmt.Errorf("provider: invalid channel %q", o.Channel)
	case o.Store == nil:
		return nil, errors.New("provider: a dispatcher needs a store")
	case o.Metrics == nil:
		return nil, errors.New("provider: a dispatcher needs metrics")
	case o.Secret == "":
		return nil, errors.New("provider: a dispatcher needs a secret to sign callbacks")
	case o.Workers < 1:
		return nil, fmt.Errorf("provider: dispatcher workers must be at least 1 (got %d)", o.Workers)
	case o.Timeout <= 0:
		return nil, fmt.Errorf("provider: dispatcher timeout must be positive (got %v)", o.Timeout)
	case o.MaxAttempts < 1:
		return nil, fmt.Errorf("provider: dispatcher max attempts must be at least 1 (got %d)", o.MaxAttempts)
	}
	if err := CheckCallbackTiming(o.Timeout, o.Lease); err != nil {
		return nil, fmt.Errorf("provider: dispatcher: %w", err)
	}
	if err := CheckCallbackURL(o.URL); err != nil {
		return nil, fmt.Errorf("provider: dispatcher: %w", err)
	}
	d := &Dispatcher{
		channel: o.Channel, store: o.Store, clock: o.Clock, url: o.URL, secret: []byte(o.Secret.Value()),
		client: o.Client, policy: o.Policy, workers: o.Workers, timeout: o.Timeout, lease: o.Lease,
		maxAttempts: o.MaxAttempts, metrics: o.Metrics, log: o.Log,
	}
	if d.clock == nil {
		d.clock = clock.Real{}
	}
	if d.log == nil {
		d.log = slog.New(slog.DiscardHandler)
	}
	if d.client == nil {
		d.client = newCallbackClient(d.workers)
	}
	return d, nil
}

// CheckCallbackURL requires raw to be an absolute http or https URL with a
// host. The error never contains raw: a URL may carry a token.
func CheckCallbackURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("callback URL must be an absolute http or https URL")
	}
	return nil
}

// CheckCallbackTiming requires the lease to exceed claimsPerWorker timeouts,
// so that a callback waiting its turn in a claimed batch cannot have its lease
// run out and be claimed a second time.
func CheckCallbackTiming(timeout, lease time.Duration) error {
	if lease <= claimsPerWorker*timeout {
		return fmt.Errorf("the lease (%v) must exceed %d times the timeout (%v), or a callback waiting its turn could be claimed twice", lease, claimsPerWorker, timeout)
	}
	return nil
}

// newCallbackClient keeps one idle connection per worker, so a steady stream
// of callbacks reuses connections instead of opening one each. It returns 3xx
// responses as they are instead of following them: a callback URL that
// redirects is misconfigured, and following it would re-send the signed body
// somewhere nobody chose.
func newCallbackClient(workers int) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:               http.ProxyFromEnvironment,
			DialContext:         (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			MaxIdleConns:        workers,
			MaxIdleConnsPerHost: workers,
			IdleConnTimeout:     90 * time.Second,
			ForceAttemptHTTP2:   true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// batch is how many callbacks one claim takes.
func (d *Dispatcher) batch() int { return d.workers * claimsPerWorker }

// Tick claims one batch of due callbacks, posts them concurrently on at most
// Workers goroutines, records each outcome, and returns how many callbacks it
// claimed. A result equal to the batch size means more may be waiting.
//
// The posts and the settling that follows do not stop when ctx is done: a
// callback that was already claimed is finished (bounded by Timeout), so
// shutting down does not turn delivered callbacks into duplicate resends. Ones
// not yet started are left to be reclaimed when their lease ends.
func (d *Dispatcher) Tick(ctx context.Context) (sent int, err error) {
	now := d.now()
	claimed, err := d.store.ClaimCallbacks(ctx, d.channel, now, now.Add(d.lease), d.batch())
	if err != nil {
		return 0, fmt.Errorf("claim callbacks: %w", err)
	}

	jobs := make(chan Callback)
	var wg sync.WaitGroup
	for range min(d.workers, len(claimed)) {
		wg.Go(func() {
			for cb := range jobs {
				d.deliver(ctx, cb)
			}
		})
	}
feed:
	for _, cb := range claimed {
		select {
		case jobs <- cb:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()

	d.sampleBacklog(ctx, now)
	return len(claimed), nil
}

// Run ticks every interval until ctx is done, and returns nil then; it first
// waits for the posts in flight. A tick that fills its batch is followed by
// another at once. A failing tick does not stop the loop.
func (d *Dispatcher) Run(ctx context.Context, interval time.Duration) error {
	if interval <= 0 {
		return fmt.Errorf("provider: dispatcher interval must be positive (got %v)", interval)
	}
	return runLoop(ctx, interval, d.batch(), d.log, "dispatch", d.Tick)
}

func (d *Dispatcher) now() time.Time { return d.clock.Now().UTC().Truncate(time.Microsecond) }

// verdict is what one post tells the dispatcher to do next.
type verdict int

const (
	verdictDelivered verdict = iota // the app accepted it
	verdictTransient                // worth another try: timeout, network error, 408, 429, 5xx
	verdictPermanent                // retrying cannot help: any other status
)

// outcome is how one post ended.
type outcome struct {
	verdict   verdict
	lastError string
	status    int // HTTP status, 0 when there was no response
}

// deliver posts one callback and records the outcome.
func (d *Dispatcher) deliver(ctx context.Context, cb Callback) {
	// Detached from ctx: see Tick.
	ctx = context.WithoutCancel(ctx)

	started := d.clock.Now()
	out := d.post(ctx, cb)
	took := d.clock.Now().Sub(started)

	attempts := cb.Attempts + 1
	st := Settlement{Attempts: attempts, LastError: out.lastError}
	result := resultDelivered
	switch {
	case out.verdict == verdictDelivered:
		st.State = CallbackDelivered
	case out.verdict == verdictPermanent || attempts >= d.maxAttempts:
		st.State, result = CallbackDead, resultDead
		d.log.ErrorContext(ctx, "callback given up",
			slog.String("id", cb.ID), slog.String("idempotency_key", cb.IdempotencyKey),
			slog.Int("attempts", attempts), slog.Int("status", out.status), slog.String("reason", out.lastError))
	default:
		st.State, result = CallbackPending, resultRetry
		st.DueAt = d.now().Add(d.policy.Delay(attempts))
		d.log.DebugContext(ctx, "callback will be retried",
			slog.String("id", cb.ID), slog.Int("attempts", attempts), slog.String("reason", out.lastError))
	}
	d.metrics.callback(result, took)

	settleCtx, cancel := context.WithTimeout(ctx, settleTimeout)
	defer cancel()
	ok, err := d.store.SettleCallback(settleCtx, cb.ID, st)
	switch {
	case err != nil:
		// The row stays in flight and is re-sent when its lease ends; the
		// same event_id lets the app discard the duplicate.
		d.log.ErrorContext(ctx, "recording callback outcome failed", slog.String("id", cb.ID), slog.Any("error", err))
	case !ok:
		d.log.WarnContext(ctx, "callback was no longer in flight when settled", slog.String("id", cb.ID))
	}
}

// post sends the signed event once.
func (d *Dispatcher) post(ctx context.Context, cb Callback) outcome {
	body, err := json.Marshal(d.event(cb))
	if err != nil {
		// Not reachable with these field types; if it ever happens, resending
		// the same bytes cannot fix it.
		return outcome{verdict: verdictPermanent, lastError: "encode event"}
	}

	ctx, cancel := context.WithTimeout(ctx, d.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.url, bytes.NewReader(body))
	if err != nil {
		return outcome{verdict: verdictPermanent, lastError: "build request"}
	}
	req.Header.Set("Content-Type", "application/json")
	// Signed afresh on every attempt: the timestamp is part of the MAC and the
	// receiver rejects old ones, so a retry minutes later needs a new one.
	req.Header.Set(signing.Header, signing.Sign(d.secret, d.clock.Now(), body))

	resp, err := d.client.Do(req)
	if err != nil {
		return outcome{verdict: verdictTransient, lastError: describeError(err)}
	}
	defer func() { _ = resp.Body.Close() }()
	// Reading the rest lets the connection go back to the pool.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, drainMax))

	code := resp.StatusCode
	out := outcome{status: code, lastError: "http " + strconv.Itoa(code)}
	switch {
	case code >= 200 && code < 300:
		out.verdict = verdictDelivered
	case code == http.StatusRequestTimeout, code == http.StatusTooManyRequests, code >= 500:
		out.verdict = verdictTransient
	default:
		// Other 4xx (a rejected signature, say) and anything unexpected, such
		// as a redirect: the same request would get the same answer.
		out.verdict = verdictPermanent
	}
	return out
}

// describeError turns a transport failure into a short description for
// callback_last_error. It leaves out the URL that net/http puts in its errors.
func describeError(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	msg := err.Error()
	if len(msg) > lastErrorMax {
		// Cutting inside a multi-byte character would make the text invalid
		// UTF-8, which Postgres refuses to store.
		msg = strings.ToValidUTF8(msg[:lastErrorMax], "")
	}
	return msg
}

// event builds the CallbackEvent for cb.
func (d *Dispatcher) event(cb Callback) contract.CallbackEvent {
	return contract.CallbackEvent{
		EventID:           eventID(cb.ID, cb.Status),
		MessageID:         cb.IdempotencyKey,
		ProviderMessageID: cb.ID,
		Channel:           cb.Channel,
		Status:            cb.Status,
		ErrorCode:         cb.ErrorCode,
		OccurredAt:        cb.UpdatedAt.UTC(),
	}
}

// eventID is deterministic per (message, status): a re-sent callback carries
// the same id, so the app applies it once. It is a version-5 UUID, so it needs
// no storage: any process derives the same id from the same message.
func eventID(messageID, status string) string {
	return "evt_" + uuid.NewSHA1(eventNamespace(), []byte(messageID+":"+status)).String()
}

// eventNamespace is the fixed namespace of event ids. It must never change:
// the ids of events already delivered would stop matching a resend.
func eventNamespace() uuid.UUID {
	return uuid.MustParse("6f1d0f0e-4c52-5b0a-9a7e-2c9f1f5d8a31")
}

// sampleBacklog refreshes the backlog gauge, at most once per backlogEvery:
// the count walks the partial index, which is cheap but not free at millions
// of rows.
func (d *Dispatcher) sampleBacklog(ctx context.Context, now time.Time) {
	d.mu.Lock()
	if !d.backlogSample.IsZero() && now.Sub(d.backlogSample) < backlogEvery {
		d.mu.Unlock()
		return
	}
	d.backlogSample = now
	d.mu.Unlock()

	n, err := d.store.CountCallbackBacklog(ctx, d.channel)
	if err != nil {
		if ctx.Err() == nil {
			d.log.WarnContext(ctx, "sampling the callback backlog failed", slog.Any("error", err))
		}
		return
	}
	d.metrics.setBacklog(n)
}
