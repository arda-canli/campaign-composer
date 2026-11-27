// Package campaign owns the campaign database's schema. Its migrations are embedded so
// the binary migrates its own database at startup; no extra tool or image is
// needed.
package campaign

import "embed"

// MigrationsDir is the directory inside MigrationsFS that holds the SQL files.
const MigrationsDir = "migrations"

// MigrationsFS holds the goose SQL migrations for the campaign database.
// It is an embed.FS, which is read-only, so exporting it adds no mutable
// state.
//
//go:embed migrations/*.sql
var MigrationsFS embed.FS
