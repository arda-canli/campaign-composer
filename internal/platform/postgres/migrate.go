package postgres

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"path"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

// migrateLockID is the advisory lock that serialises Migrate callers. It is
// ours rather than goose's default so the two can never collide.
const migrateLockID int64 = 0x63616d706169676e // "campaign" in ASCII

// unlockTimeout bounds closing the lock connection after a cancelled Migrate.
const unlockTimeout = 5 * time.Second

type migrateConfig struct {
	table string
	log   *slog.Logger
}

// MigrateOption customises Migrate.
type MigrateOption func(*migrateConfig)

// WithTableName stores the migration history in table instead of
// goose_db_version, so independent migration sets can share one database.
func WithTableName(table string) MigrateOption {
	return func(c *migrateConfig) { c.table = table }
}

// WithLogger reports each applied migration to log. Without it Migrate is
// silent.
func WithLogger(log *slog.Logger) MigrateOption {
	return func(c *migrateConfig) { c.log = log }
}

// Migrate applies the pending SQL migrations found in dir of fsys, normally
// an embed.FS. It is safe to call from several processes at once (api and
// worker both start with it): callers queue on a Postgres advisory lock, and
// whoever comes second finds nothing left to do.
//
// The lock is session-scoped on a connection taken out of the pool, so it is
// released by the database itself if this process dies mid-migration.
func Migrate(ctx context.Context, pool *pgxpool.Pool, fsys fs.FS, dir string, opts ...MigrateOption) error {
	cfg := migrateConfig{table: goose.DefaultTablename, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for _, opt := range opts {
		opt(&cfg)
	}

	migrations, err := fs.Sub(fsys, dir)
	if err != nil {
		return fmt.Errorf("postgres: migrations dir %q: %w", dir, err)
	}

	return WithMigrationLock(ctx, pool, func(ctx context.Context) error {
		return applyMigrations(ctx, pool, migrations, dir, cfg)
	})
}

// applyMigrations runs goose over migrations. The caller holds the lock.
func applyMigrations(ctx context.Context, pool *pgxpool.Pool, migrations fs.FS, dir string, cfg migrateConfig) error {
	db := stdlib.OpenDBFromPool(pool)
	defer func() { _ = db.Close() }()

	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations,
		goose.WithTableName(cfg.table),
		goose.WithLogger(goose.NopLogger()),
		// Registered Go migrations are process-global; we only use SQL files.
		goose.WithDisableGlobalRegistry(true),
	)
	if err != nil {
		return fmt.Errorf("postgres: prepare migrations from %q: %w", dir, err)
	}

	results, err := provider.Up(ctx)
	for _, r := range results {
		cfg.log.InfoContext(ctx, "migration applied",
			slog.Int64("version", r.Source.Version),
			slog.String("file", path.Base(r.Source.Path)),
			slog.Float64("duration_ms", float64(r.Duration)/float64(time.Millisecond)))
	}
	if err != nil {
		// goose's own text names only the version; the file name is what a
		// person reading the log looks for.
		var partial *goose.PartialError
		if errors.As(err, &partial) && partial.Failed != nil && partial.Failed.Source != nil {
			return fmt.Errorf("postgres: migration %s failed: %w", path.Base(partial.Failed.Source.Path), err)
		}
		return fmt.Errorf("postgres: apply migrations: %w", err)
	}
	return nil
}
