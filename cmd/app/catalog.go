package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/arda-canli/campaign-composer/internal/crmclient"
	"github.com/arda-canli/campaign-composer/internal/platform/retry"
	"github.com/arda-canli/campaign-composer/internal/segment"
)

const (
	// defaultCatalogRefresh is how often the catalog is read again: cities
	// and their spelling change when customers are imported, which is rare.
	defaultCatalogRefresh = 5 * time.Minute
	// defaultCatalogStartupBudget is how long the api waits for a crm that is
	// still starting (compose starts the two together, and the crm seeds
	// before it answers).
	defaultCatalogStartupBudget = 60 * time.Second
)

// schemaSource is what the cache needs of the crm. *crmclient.Client
// satisfies it.
type schemaSource interface {
	Schema(ctx context.Context) (crmclient.Schema, error)
}

type catalogOptions struct {
	Source schemaSource
	// Log defaults to a logger that discards.
	Log *slog.Logger
	// RefreshEvery defaults to 5 minutes and StartupBudget to 60 seconds.
	RefreshEvery  time.Duration
	StartupBudget time.Duration
	// Policy is the backoff between startup attempts; with no Base it is 250 ms
	// doubling to 5 s with jitter.
	Policy retry.Policy
	// Sleep waits between startup attempts; tests inject one that does not.
	Sleep retry.SleepFunc
	// Ticker makes the refresh ticker; tests inject one they fire by hand.
	Ticker func(d time.Duration) (<-chan time.Time, func())
}

// catalogSnapshot is one reading of the crm's schema. It is never modified
// after it is published, so readers need no lock.
type catalogSnapshot struct {
	catalog   segment.Catalog
	customers int
}

// catalogCache serves the crm's catalog and customer count to the api and the
// composer without a request to the crm on each use. The crm may still be
// starting when the api is, so Start waits for the first reading; afterwards
// a background loop reads again, and a reading that fails leaves the last good
// one in place. It is safe for concurrent use.
type catalogCache struct {
	o    catalogOptions
	snap atomic.Pointer[catalogSnapshot]

	mu     sync.Mutex
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func newCatalogCache(o catalogOptions) *catalogCache {
	if o.Log == nil {
		o.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if o.RefreshEvery == 0 {
		o.RefreshEvery = defaultCatalogRefresh
	}
	if o.StartupBudget == 0 {
		o.StartupBudget = defaultCatalogStartupBudget
	}
	if o.Policy.Base == 0 {
		o.Policy = retry.Policy{Base: 250 * time.Millisecond, Max: 5 * time.Second, Multiplier: 2, Jitter: retry.EqualJitter}
	}
	if o.Sleep == nil {
		o.Sleep = retry.Sleep
	}
	if o.Ticker == nil {
		o.Ticker = func(d time.Duration) (<-chan time.Time, func()) {
			t := time.NewTicker(d)
			return t.C, t.Stop
		}
	}
	return &catalogCache{o: o}
}

// Start reads the schema, retrying with backoff while the crm is unavailable
// for up to the startup budget, and then starts the background refresh. A
// refusal (a wrong token, a wrong URL) cannot be cured by waiting and ends the
// wait at once. The refresh runs until Stop, or until ctx ends.
func (c *catalogCache) Start(ctx context.Context) error {
	if err := c.waitForFirstReading(ctx); err != nil {
		return err
	}
	loopCtx, cancel := context.WithCancel(ctx)
	c.mu.Lock()
	c.cancel = cancel
	c.mu.Unlock()
	ticks, stopTicker := c.o.Ticker(c.o.RefreshEvery)
	c.wg.Go(func() {
		defer stopTicker()
		for {
			select {
			case <-loopCtx.Done():
				return
			case <-ticks:
				if err := c.read(loopCtx); err != nil && loopCtx.Err() == nil {
					c.o.Log.WarnContext(loopCtx, "catalog refresh failed; keeping the last one", slog.Any("error", err))
				}
			}
		}
	})
	return nil
}

func (c *catalogCache) waitForFirstReading(ctx context.Context) error {
	// The budget counts the time spent waiting between attempts, not the
	// attempts themselves, so that it holds with an injected sleep.
	var waited time.Duration
	for attempt := 1; ; attempt++ {
		err := c.read(ctx)
		if err == nil {
			c.o.Log.InfoContext(ctx, "catalog loaded", slog.Int("attempts", attempt))
			return nil
		}
		if ctx.Err() != nil {
			return fmt.Errorf("waiting for the crm's catalog: %w", ctx.Err())
		}
		var un *crmclient.UnavailableError
		if !errors.As(err, &un) {
			return fmt.Errorf("the crm refused to give its catalog: %w", err)
		}
		delay := c.o.Policy.Delay(attempt)
		if waited+delay > c.o.StartupBudget {
			return fmt.Errorf("the crm did not give its catalog within %s: %w", c.o.StartupBudget, err)
		}
		if attempt == 1 {
			c.o.Log.WarnContext(ctx, "the crm is not answering yet; waiting for it", slog.Duration("budget", c.o.StartupBudget))
		}
		if serr := c.o.Sleep(ctx, delay); serr != nil {
			return fmt.Errorf("waiting for the crm's catalog: %w", serr)
		}
		waited += delay
	}
}

// read fetches the schema and, only if that worked, publishes it.
func (c *catalogCache) read(ctx context.Context) error {
	schema, err := c.o.Source.Schema(ctx)
	if err != nil {
		return err
	}
	c.snap.Store(&catalogSnapshot{catalog: schema.Catalog, customers: schema.Customers})
	return nil
}

// Stop ends the refresh loop and waits for it. It is safe to call more than
// once, and the last snapshot keeps serving afterwards.
func (c *catalogCache) Stop() {
	c.mu.Lock()
	cancel := c.cancel
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	c.wg.Wait()
}

// Catalog is the last catalog read, to be treated as read-only. It is empty
// until Start has succeeded.
func (c *catalogCache) Catalog() segment.Catalog {
	if s := c.snap.Load(); s != nil {
		return s.catalog
	}
	return segment.Catalog{}
}

// CustomerCount is the number of customers at the last reading. It has the
// shape the composer's context wants, a call that can fail, but it never asks
// the crm: it fails only before the first reading.
func (c *catalogCache) CustomerCount(context.Context) (int, error) {
	s := c.snap.Load()
	if s == nil {
		return 0, errors.New("the crm's catalog has not been read yet")
	}
	return s.customers, nil
}
