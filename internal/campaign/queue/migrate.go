package queue

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

	"github.com/arda-canli/campaign-composer/internal/platform/postgres"
)

// Migrate brings River's own tables up to the pinned River version. Run it
// after the goose migrations at startup.
//
// It holds the same advisory lock as postgres.Migrate, so the api and worker
// processes starting together queue up instead of running DDL at once, and
// the second one finds nothing left to do.
func Migrate(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger) error {
	return postgres.WithMigrationLock(ctx, pool, func(ctx context.Context) error {
		migrator, err := rivermigrate.New(riverpgxv5.New(pool), &rivermigrate.Config{Logger: log})
		if err != nil {
			return fmt.Errorf("queue: prepare river migrations: %w", err)
		}
		// River's migrator logs each version it applies through the logger above.
		if _, err := migrator.Migrate(ctx, rivermigrate.DirectionUp, &rivermigrate.MigrateOpts{}); err != nil {
			return fmt.Errorf("queue: apply river migrations: %w", err)
		}
		return nil
	})
}
