// Package sender is the send worker: the River job that sends one message
// exactly once in effect (S2), after re-checking that its recipient still
// consents to the channel (A2).
package sender

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
)

// ConsentSource answers which of ids may still be messaged on a channel. It is
// crm's batch consent check (POST /v1/consents/check); the crm client
// satisfies it.
type ConsentSource interface {
	// ConsentedIDs returns the ids that consent to channel. An id missing from
	// the answer has no consent: it is never assumed.
	ConsentedIDs(ctx context.Context, channel string, ids []uuid.UUID) ([]uuid.UUID, error)
}

// ErrClosed is what a caller gets from a ConsentBatcher that has been closed,
// including one whose batch was still waiting or in flight when Close ran.
var ErrClosed = errors.New("sender: consent batcher is closed")

// BatchOptions tunes a ConsentBatcher. Zero values take the defaults.
type BatchOptions struct {
	// MaxBatch is how many distinct customers one crm call may carry: crm's own
	// limit, 100 by default.
	MaxBatch int
	// Window is how long the first customer of a batch waits for company,
	// 20 ms by default. It adds at most this much to a send, in exchange for
	// one crm call per hundred messages instead of one per message.
	Window time.Duration
	// CallTimeout bounds one crm call, 3 s by default. It does not depend on
	// any waiter's context: a caller that gives up must not cancel the answer
	// everyone else in the batch is waiting for.
	CallTimeout time.Duration
	// After is time.After by default. Tests inject channels they fire by hand.
	After func(time.Duration) <-chan time.Time
}

func (o BatchOptions) withDefaults() BatchOptions {
	if o.MaxBatch <= 0 {
		o.MaxBatch = 100
	}
	if o.Window <= 0 {
		o.Window = 20 * time.Millisecond
	}
	if o.CallTimeout <= 0 {
		o.CallTimeout = 3 * time.Second
	}
	if o.After == nil {
		o.After = time.After
	}
	return o
}

// ConsentBatcher turns many concurrent "does this customer consent?" questions
// into few crm calls. Questions about one channel collect in a batch that
// opens with its first question and flushes when it holds MaxBatch distinct
// customers or its window ends, whichever comes first. One flush is one crm
// call, and its answer, or its error, goes to every waiter of the batch.
//
// It never guesses: if crm cannot be reached, every waiter gets the error and
// the worker retries the job, so nothing is sent without a check (fail closed).
type ConsentBatcher struct {
	src ConsentSource
	o   BatchOptions
	log *slog.Logger
	m   *consentMetrics

	// ctx ends when Close is called; it is the parent of every crm call.
	ctx    context.Context
	cancel context.CancelFunc
	// wg tracks the per-batch goroutines, so Close can wait for them.
	wg sync.WaitGroup

	mu     sync.Mutex
	closed bool
	// open holds, per channel, the batch still accepting customers.
	open map[domain.Channel]*batch
}

// batch is one crm call's worth of questions. ids, order and waiters are
// guarded by ConsentBatcher.mu while the batch is open; once it is detached
// from open nobody writes them, so the flushing goroutine reads them freely.
type batch struct {
	ch    domain.Channel
	ids   map[uuid.UUID]struct{}
	order []uuid.UUID
	// waiters counts the callers attached, duplicates included. Only tests
	// read it (export_test.go): they must know every caller has joined before
	// they end the window, and a caller blocked in a select cannot be
	// observed any other way, short of sleeping.
	waiters int
	// window ends the batch's wait; full is closed by the question that fills
	// it.
	window <-chan time.Time
	full   chan struct{}

	// consented and err are written once, before done is closed.
	done      chan struct{}
	consented map[uuid.UUID]struct{}
	err       error
}

// NewConsentBatcher returns a batcher that asks src. It starts no goroutine
// until the first question. A nil log discards, and a nil reg uses a private
// registry. It panics if reg already has the consent metrics, which is a
// wiring bug.
func NewConsentBatcher(src ConsentSource, o BatchOptions, log *slog.Logger, reg prometheus.Registerer) *ConsentBatcher {
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if reg == nil {
		reg = prometheus.NewRegistry()
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &ConsentBatcher{
		src:    src,
		o:      o.withDefaults(),
		log:    log,
		m:      newConsentMetrics(reg),
		ctx:    ctx,
		cancel: cancel,
		open:   make(map[domain.Channel]*batch, 2),
	}
}

// Consented reports whether customerID consents to ch. It returns ctx's error
// as soon as ctx ends; the batch the caller joined still goes ahead for the
// others. Any error means "unknown", never "no": the caller must not send.
func (b *ConsentBatcher) Consented(ctx context.Context, ch domain.Channel, customerID uuid.UUID) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	bt, err := b.join(ch, customerID)
	if err != nil {
		return false, err
	}
	select {
	case <-bt.done:
		if bt.err != nil {
			return false, bt.err
		}
		_, ok := bt.consented[customerID]
		return ok, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

// join adds the question to ch's open batch, opening one if there is none.
func (b *ConsentBatcher) join(ch domain.Channel, id uuid.UUID) (*batch, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrClosed
	}
	bt := b.open[ch]
	if bt == nil {
		bt = &batch{
			ch:     ch,
			ids:    make(map[uuid.UUID]struct{}, b.o.MaxBatch),
			window: b.o.After(b.o.Window),
			full:   make(chan struct{}),
			done:   make(chan struct{}),
		}
		b.open[ch] = bt
		b.wg.Add(1)
		go b.run(bt)
	}
	bt.waiters++
	if _, dup := bt.ids[id]; !dup {
		bt.ids[id] = struct{}{}
		bt.order = append(bt.order, id)
		if len(bt.order) >= b.o.MaxBatch {
			// Detach now, under the lock, so the next question opens a new batch
			// instead of overflowing this one.
			delete(b.open, ch)
			close(bt.full)
		}
	}
	return bt, nil
}

// run waits for the batch to be full or its window to end, then flushes it.
func (b *ConsentBatcher) run(bt *batch) {
	defer b.wg.Done()
	select {
	case <-bt.full:
	case <-bt.window:
		b.detach(bt)
	case <-b.ctx.Done():
		b.detach(bt)
		bt.err = ErrClosed
		close(bt.done)
		return
	}
	b.flush(bt)
}

// detach stops bt accepting customers. A full batch was detached by the
// question that filled it, so there is nothing to do for it.
func (b *ConsentBatcher) detach(bt *batch) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.open[bt.ch] == bt {
		delete(b.open, bt.ch)
	}
}

// flush makes the batch's one crm call and publishes the answer to its
// waiters.
func (b *ConsentBatcher) flush(bt *batch) {
	defer close(bt.done)
	ctx, cancel := context.WithTimeout(b.ctx, b.o.CallTimeout)
	defer cancel()

	granted, err := b.src.ConsentedIDs(ctx, string(bt.ch), bt.order)

	b.m.batchSize.WithLabelValues(string(bt.ch)).Observe(float64(len(bt.order)))
	switch {
	case err == nil:
		b.m.calls.WithLabelValues(string(bt.ch), "ok").Inc()
		bt.consented = make(map[uuid.UUID]struct{}, len(granted))
		for _, id := range granted {
			bt.consented[id] = struct{}{}
		}
	case b.ctx.Err() != nil:
		// Close cancelled the call: the waiters are told why, not shown a
		// bare "context canceled".
		b.m.calls.WithLabelValues(string(bt.ch), "error").Inc()
		bt.err = ErrClosed
	default:
		b.m.calls.WithLabelValues(string(bt.ch), "error").Inc()
		bt.err = fmt.Errorf("consent check for %d customers on %s: %w", len(bt.order), bt.ch, err)
		b.log.Warn("consent check failed",
			slog.String("channel", string(bt.ch)), slog.Int("customers", len(bt.order)), slog.String("error", err.Error()))
	}
}

// Close ends every pending wait with ErrClosed, cancels any crm call in
// flight and waits for the batcher's goroutines to exit. It starts no new
// work: a batch that has not flushed is not flushed. It is safe to call more
// than once.
func (b *ConsentBatcher) Close() {
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	b.cancel()
	b.wg.Wait()
}
