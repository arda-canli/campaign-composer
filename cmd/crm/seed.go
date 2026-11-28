package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/arda-canli/campaign-composer/internal/crm"
	"github.com/arda-canli/campaign-composer/internal/crm/seed"
	"github.com/arda-canli/campaign-composer/internal/crm/store"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/service"
)

// maxSeedCustomers is how many customers the fictional phone range can hold;
// seed.Options.Validate enforces it, this only gives the flag a clear message
// before any database work.
const maxSeedCustomers = 10_000_000

// seedCmd implements "crm seed": it migrates the database, fills it with
// generated customers and prints what it loaded plus the size of the example
// brief's audience, which is the quick check that the seed is calibrated.
// With --if-empty a database that already has customers is left alone and the
// command succeeds, which is what lets compose run it on every start.
// The clock only supplies the default for --now.
func seedCmd(ctx context.Context, args []string, getenv func(string) string, stdout io.Writer, clk clock.Clock) error {
	fs := flag.NewFlagSet("seed", flag.ContinueOnError)
	fs.SetOutput(stdout)
	customers := fs.Int("customers", 5000, "number of customers to generate")
	seedValue := fs.Int64("seed", 42, "seed of the random generator; the same seed gives the same data")
	reset := fs.Bool("reset", false, "delete existing customers, events and consents first")
	ifEmpty := fs.Bool("if-empty", false, "do nothing and exit 0 when customers already exist (for a one-shot run on every start)")
	nowFlag := fs.String("now", "", "reference date YYYY-MM-DD that events are relative to (default: today, UTC)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil // the flag package has already printed the usage
		}
		return fmt.Errorf("seed: %w", err)
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("seed: unexpected argument %q", fs.Arg(0))
	}
	// --reset wipes what --if-empty exists to protect: refuse the pair before
	// any database work rather than pick a winner.
	if *ifEmpty && *reset {
		return errors.New("seed: --if-empty and --reset contradict each other: one keeps existing customers, the other deletes them")
	}
	if *customers < 1 || *customers > maxSeedCustomers {
		return fmt.Errorf("seed: --customers must be between 1 and %d, got %d", maxSeedCustomers, *customers)
	}
	now := clk.Now()
	if *nowFlag != "" {
		d, err := time.Parse(time.DateOnly, *nowFlag)
		if err != nil {
			return fmt.Errorf("seed: --now must be a date like 2026-11-20, got %q", *nowFlag)
		}
		now = d
	}
	opts := seed.Options{Customers: *customers, Seed: *seedValue, Now: now}
	if err := opts.Validate(); err != nil {
		return err
	}

	cfg, err := loadConfig(getenv)
	if err != nil {
		return err
	}
	rt, err := service.Start(ctx, stdout, service.Spec{
		Service:       "crm",
		Common:        cfg,
		Migrations:    crm.MigrationsFS,
		MigrationsDir: crm.MigrationsDir,
		Attrs:         []slog.Attr{slog.String("command", "seed")},
	})
	if err != nil {
		return err
	}
	defer rt.Close()

	var loadOpts []seed.LoadOption
	if *reset {
		loadOpts = append(loadOpts, seed.WithReset())
	}
	stats, err := seed.Load(ctx, rt.Pool, opts, loadOpts...)
	// Load decides "already seeded" under a table lock, so of two concurrent
	// --if-empty runs exactly one seeds and the other lands here.
	if *ifEmpty && errors.Is(err, seed.ErrAlreadySeeded) {
		n, countErr := store.New(rt.Pool).CustomerCount(ctx)
		if countErr != nil {
			return fmt.Errorf("seed: count the existing customers: %w", countErr)
		}
		_, _ = fmt.Fprintf(stdout, "crm already seeded: %d customers; skipping\n", n)
		return nil
	}
	if err != nil {
		return err
	}

	// The same truncated day the events were generated against.
	day := now.UTC().Truncate(24 * time.Hour)
	audience, err := store.New(rt.Pool).Count(ctx, seed.ExampleRule(), day)
	if err != nil {
		return fmt.Errorf("seed: count the example rule: %w", err)
	}
	_, _ = fmt.Fprintf(stdout, "seeded %d customers, %d events, %d consents (seed %d, as of %s)\n",
		stats.Customers, stats.Events, stats.Consents, opts.Seed, day.Format(time.DateOnly))
	_, _ = fmt.Fprintf(stdout, "example rule (İstanbul, cart_add in 30 days, no purchase in 30 days): %d customers, %d SMS, %d email\n",
		audience.Total, audience.SMS, audience.Email)
	return nil
}
