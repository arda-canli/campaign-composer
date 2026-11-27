package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"sync"
	"time"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/platform/service"
	"github.com/arda-canli/campaign-composer/internal/provider"
)

// minCallbackSecretBytes is the shortest HMAC key accepted: the size of the
// SHA-256 output, below which the key is the weakest part of the signature.
const minCallbackSecretBytes = 32

// lifecycleConfig holds the settings of the mock delivery lifecycle and of
// the signed callbacks that report it.
type lifecycleConfig struct {
	// CallbackURL is where the app receives this channel's delivery events;
	// CallbackSecret signs them. Each channel has its own secret.
	CallbackURL    string
	CallbackSecret config.Secret

	// Seed, DelayMin, DelayMax and UndeliveredRate shape the mock outcomes
	// (provider.Planner).
	Seed            uint64
	DelayMin        time.Duration
	DelayMax        time.Duration
	UndeliveredRate float64

	// Interval is how often both loops look for work; Batch is how many
	// messages the advancer moves per tick.
	Interval time.Duration
	Batch    int

	// Workers, CallbackTimeout, MaxAttempts and Lease tune the dispatcher.
	Workers         int
	CallbackTimeout time.Duration
	MaxAttempts     int
	Lease           time.Duration
}

// loadLifecycle reads the lifecycle settings through l. Problems the loader
// detects are recorded on l; the rest (ranges and relations between values)
// are returned. Pass both to service.ConfigError so one startup failure lists
// everything wrong.
func loadLifecycle(l *config.Loader) (lifecycleConfig, error) {
	c := lifecycleConfig{
		CallbackURL:     l.Required("CALLBACK_URL"),
		CallbackSecret:  l.Secret("CALLBACK_SECRET", true),
		DelayMin:        l.Duration("MOCK_DELAY_MIN", 300*time.Millisecond),
		DelayMax:        l.Duration("MOCK_DELAY_MAX", 3*time.Second),
		UndeliveredRate: l.Float("MOCK_UNDELIVERED_RATE", 0.01),
		Interval:        l.Duration("LIFECYCLE_INTERVAL", 100*time.Millisecond),
		Batch:           l.Int("LIFECYCLE_BATCH", 500),
		Workers:         l.Int("CALLBACK_WORKERS", 16),
		CallbackTimeout: l.Duration("CALLBACK_TIMEOUT", 5*time.Second),
		MaxAttempts:     l.Int("CALLBACK_MAX_ATTEMPTS", 8),
		Lease:           l.Duration("CALLBACK_LEASE", 30*time.Second),
	}

	var errs []error
	bad := func(name string, format string, args ...any) {
		errs = append(errs, fmt.Errorf("%s: %s", name, fmt.Sprintf(format, args...)))
	}

	// An unset URL or secret was already reported as required.
	if c.CallbackURL != "" {
		if err := provider.CheckCallbackURL(c.CallbackURL); err != nil {
			bad("CALLBACK_URL", "%v", err)
		}
	}
	if c.CallbackSecret != "" && len(c.CallbackSecret.Value()) < minCallbackSecretBytes {
		bad("CALLBACK_SECRET", "must be at least %d bytes", minCallbackSecretBytes)
	}

	seed, err := strconv.ParseUint(l.String("MOCK_SEED", "1"), 10, 64)
	if err != nil {
		bad("MOCK_SEED", "must be a non-negative integer")
	}
	c.Seed = seed

	if c.DelayMin < 0 {
		bad("MOCK_DELAY_MIN", "must not be negative (got %v)", c.DelayMin)
	}
	if c.DelayMax < 0 {
		bad("MOCK_DELAY_MAX", "must not be negative (got %v)", c.DelayMax)
	}
	if c.DelayMin > c.DelayMax {
		bad("MOCK_DELAY_MIN", "must not exceed MOCK_DELAY_MAX (%v > %v)", c.DelayMin, c.DelayMax)
	}
	if math.IsNaN(c.UndeliveredRate) || c.UndeliveredRate < 0 || c.UndeliveredRate > 1 {
		bad("MOCK_UNDELIVERED_RATE", "must be between 0 and 1 (got %v)", c.UndeliveredRate)
	}

	positive := func(name string, d time.Duration) {
		if d <= 0 {
			bad(name, "must be positive (got %v)", d)
		}
	}
	atLeastOne := func(name string, n int) {
		if n < 1 {
			bad(name, "must be at least 1 (got %d)", n)
		}
	}
	positive("LIFECYCLE_INTERVAL", c.Interval)
	atLeastOne("LIFECYCLE_BATCH", c.Batch)
	atLeastOne("CALLBACK_WORKERS", c.Workers)
	positive("CALLBACK_TIMEOUT", c.CallbackTimeout)
	atLeastOne("CALLBACK_MAX_ATTEMPTS", c.MaxAttempts)
	positive("CALLBACK_LEASE", c.Lease)
	if c.CallbackTimeout > 0 && c.Lease > 0 {
		if err := provider.CheckCallbackTiming(c.CallbackTimeout, c.Lease); err != nil {
			bad("CALLBACK_LEASE", "%v", err)
		}
	}
	return c, errors.Join(errs...)
}

// lifecycle is the mock's two background loops: the advancer moves messages
// to their final status when it is time, and the dispatcher reports each
// outcome to the app.
type lifecycle struct {
	planner    provider.Planner
	advancer   *provider.Advancer
	dispatcher *provider.Dispatcher
	interval   time.Duration
}

func newLifecycle(cfg providerConfig, rt *service.Runtime) (*lifecycle, error) {
	channel := contract.Channel(cfg.Channel)
	store := provider.NewPostgresStore(rt.Pool)
	metrics := provider.NewLifecycleMetrics(rt.Registry, channel)

	advancer, err := provider.NewAdvancer(provider.AdvancerOptions{
		Channel: channel, Store: store, Batch: cfg.Batch, Metrics: metrics, Log: rt.Log,
	})
	if err != nil {
		return nil, err
	}
	dispatcher, err := provider.NewDispatcher(provider.DispatcherOptions{
		Channel: channel, Store: store, URL: cfg.CallbackURL, Secret: cfg.CallbackSecret,
		Policy: provider.DefaultCallbackPolicy(), Workers: cfg.Workers, Timeout: cfg.CallbackTimeout,
		Lease: cfg.Lease, MaxAttempts: cfg.MaxAttempts, Metrics: metrics, Log: rt.Log,
	})
	if err != nil {
		return nil, err
	}
	return &lifecycle{
		planner:    plannerFor(cfg),
		advancer:   advancer,
		dispatcher: dispatcher,
		interval:   cfg.Interval,
	}, nil
}

// run runs both loops until ctx is done, then waits for them to finish
// (the dispatcher first completes the posts already in flight). If one loop
// fails, the other is stopped too and the errors are returned.
func (l *lifecycle) run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	for _, loop := range []func(context.Context, time.Duration) error{l.advancer.Run, l.dispatcher.Run} {
		wg.Go(func() {
			if err := loop(ctx, l.interval); err != nil {
				cancel()
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}
