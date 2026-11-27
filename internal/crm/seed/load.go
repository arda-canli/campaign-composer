package seed

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrAlreadySeeded means the database already holds customers and the caller
// did not ask to replace them.
var ErrAlreadySeeded = errors.New("seed: the database already has customers; pass --reset to replace them")

// Stats counts what Load inserted.
type Stats struct{ Customers, Events, Consents int }

// LoadOption customises Load.
type LoadOption func(*loadConfig)

type loadConfig struct{ reset bool }

// WithReset makes Load delete the existing customers, events and consents
// first instead of refusing.
func WithReset() LoadOption { return func(c *loadConfig) { c.reset = true } }

// chunkCustomers is how many customers (with their events and consents) are
// buffered before one COPY per table. It bounds memory, not correctness.
const chunkCustomers = 2000

// rollbackTimeout bounds the cleanup after a failed load.
const rollbackTimeout = 5 * time.Second

var (
	customerColumns = []string{"id", "first_name", "last_name", "email", "phone", "city", "district", "language", "birth_date", "created_at"}
	eventColumns    = []string{"customer_id", "type", "occurred_at", "amount"}
	consentColumns  = []string{"customer_id", "channel", "granted", "source", "updated_at"}
)

// Load generates the population described by o and inserts it in one
// transaction, so a failure leaves the database as it was. It refuses to run
// when customers already exist unless [WithReset] is given.
func Load(ctx context.Context, pool *pgxpool.Pool, o Options, opts ...LoadOption) (Stats, error) {
	var cfg loadConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	if err := o.Validate(); err != nil {
		return Stats{}, err
	}
	o = o.withDefaults()

	tx, err := pool.Begin(ctx)
	if err != nil {
		return Stats{}, fmt.Errorf("seed: begin: %w", err)
	}
	defer func() {
		// The caller's context may be what failed, so the rollback gets its own.
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
		defer cancel()
		_ = tx.Rollback(rbCtx) // a no-op once committed
	}()

	// Two seeders at once would both pass the emptiness check below. Readers
	// are not blocked by this lock.
	if _, err := tx.Exec(ctx, `LOCK TABLE customers IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return Stats{}, fmt.Errorf("seed: lock: %w", err)
	}
	if cfg.reset {
		// All three tables in one statement, as the foreign keys require;
		// RESTART IDENTITY makes event ids start at 1 again, so a reset
		// database is identical to a fresh one.
		if _, err := tx.Exec(ctx, `TRUNCATE customers, customer_events, consents RESTART IDENTITY`); err != nil {
			return Stats{}, fmt.Errorf("seed: reset: %w", err)
		}
	} else {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM customers)`).Scan(&exists); err != nil {
			return Stats{}, fmt.Errorf("seed: check for customers: %w", err)
		}
		if exists {
			return Stats{}, ErrAlreadySeeded
		}
	}

	stats, err := copyPopulation(ctx, tx, o)
	if err != nil {
		return Stats{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Stats{}, fmt.Errorf("seed: commit: %w", err)
	}

	// A bulk load leaves the planner without statistics and the visibility
	// map empty until autovacuum catches up. Without them the first audience
	// counts run on bad plans and index-only scans visit the heap anyway.
	if _, err := pool.Exec(ctx, `VACUUM (ANALYZE) customers, customer_events, consents`); err != nil {
		return stats, fmt.Errorf("seed: vacuum: %w", err)
	}
	return stats, nil
}

// copyPopulation streams the generated customers into the three tables with
// COPY, one chunk at a time. Customers go in before their events and consents
// within every chunk, because those rows reference them.
func copyPopulation(ctx context.Context, tx pgx.Tx, o Options) (Stats, error) {
	var (
		stats                  Stats
		customers, events, cos [][]any
	)
	flush := func() error {
		for _, t := range []struct {
			table string
			cols  []string
			rows  *[][]any
		}{
			{"customers", customerColumns, &customers},
			{"customer_events", eventColumns, &events},
			{"consents", consentColumns, &cos},
		} {
			n, err := tx.CopyFrom(ctx, pgx.Identifier{t.table}, t.cols, pgx.CopyFromRows(*t.rows))
			if err != nil {
				return fmt.Errorf("seed: copy into %s: %w", t.table, err)
			}
			if int(n) != len(*t.rows) {
				return fmt.Errorf("seed: copy into %s: wrote %d of %d rows", t.table, n, len(*t.rows))
			}
			*t.rows = (*t.rows)[:0]
		}
		return nil
	}

	pending := 0
	for c := range Generate(o) {
		customers = append(customers, customerRow(c))
		for _, e := range c.Events {
			events = append(events, eventRow(c, e))
		}
		for _, k := range c.Consents {
			cos = append(cos, []any{[16]byte(c.ID), k.Channel, k.Granted, k.Source, k.UpdatedAt})
		}
		stats.Customers++
		stats.Events += len(c.Events)
		stats.Consents += len(c.Consents)

		if pending++; pending == chunkCustomers {
			if err := flush(); err != nil {
				return Stats{}, err
			}
			pending = 0
		}
	}
	if pending > 0 {
		if err := flush(); err != nil {
			return Stats{}, err
		}
	}
	return stats, nil
}

func customerRow(c Customer) []any {
	var district any // NULL outside the two metros
	if c.District != "" {
		district = c.District
	}
	return []any{[16]byte(c.ID), c.FirstName, c.LastName, c.Email, c.Phone, c.City, district, c.Language,
		c.BirthDate, c.CreatedAt}
}

func eventRow(c Customer, e Event) []any {
	var amount any // NULL except on purchases, as the table's CHECK demands
	if e.Type == "purchase" {
		amount = pgtype.Numeric{Int: big.NewInt(e.AmountKurus), Exp: -2, Valid: true}
	}
	return []any{[16]byte(c.ID), e.Type, e.OccurredAt.In(time.UTC), amount}
}
