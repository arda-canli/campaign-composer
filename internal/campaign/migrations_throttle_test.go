package campaign_test

import (
	"errors"
	"io/fs"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/arda-canli/campaign-composer/internal/campaign"
)

func TestMigrations_ChannelThrottleStartsWithOneOpenRowPerChannel(t *testing.T) {
	pool := migrated(t)

	rows, err := pool.Query(t.Context(), `SELECT channel, next_slot = '-infinity', paused_until = '-infinity' FROM channel_throttle ORDER BY channel`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var channels []string
	for rows.Next() {
		var ch string
		var openSlot, unpaused bool
		if err := rows.Scan(&ch, &openSlot, &unpaused); err != nil {
			t.Fatal(err)
		}
		if !openSlot || !unpaused {
			t.Errorf("%s: next_slot and paused_until start at -infinity = %v, %v; want true, true", ch, openSlot, unpaused)
		}
		channels = append(channels, ch)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(channels, []string{"email", "sms"}) {
		t.Errorf("channels = %v, want [email sms]", channels)
	}
}

func TestMigrations_ChannelThrottleRejectsAnUnknownChannelAndAThirdRow(t *testing.T) {
	pool := migrated(t)

	// The SQLSTATE says why the row was refused: a missing table would refuse
	// it too, and prove nothing.
	for _, tc := range []struct{ channel, wantCode string }{
		{"push", "23514"},
		{"sms", "23505"},
	} {
		_, err := pool.Exec(t.Context(), `INSERT INTO channel_throttle (channel) VALUES ($1)`, tc.channel)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != tc.wantCode {
			t.Errorf("insert %q: err = %v, want SQLSTATE %s", tc.channel, err, tc.wantCode)
		}
	}
}

// Every send updates one of the two rows, so the page needs room for the new
// version to stay on it (a HOT update); that is what the fillfactor is for.
func TestMigrations_ChannelThrottleLeavesRoomForHotUpdates(t *testing.T) {
	pool := migrated(t)

	var opts []string
	if err := pool.QueryRow(t.Context(), `SELECT coalesce(reloptions, '{}') FROM pg_class WHERE oid = 'channel_throttle'::regclass`).Scan(&opts); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(opts, "fillfactor=50") {
		t.Errorf("reloptions = %v, want fillfactor=50", opts)
	}
}

func TestMigrations_DownFromTheThrottleRemovesOnlyItsTable(t *testing.T) {
	pool := migrated(t)
	sub, err := fs.Sub(campaign.MigrationsFS, campaign.MigrationsDir)
	if err != nil {
		t.Fatal(err)
	}
	db := stdlib.OpenDBFromPool(pool)
	defer func() { _ = db.Close() }()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, sub, goose.WithDisableGlobalRegistry(true))
	if err != nil {
		t.Fatal(err)
	}

	var before bool
	if err := pool.QueryRow(t.Context(), `SELECT to_regclass('channel_throttle') IS NOT NULL`).Scan(&before); err != nil || !before {
		t.Fatalf("channel_throttle exists before going down = %v (err %v), want true", before, err)
	}

	if _, err := provider.DownTo(t.Context(), deliveryEventsVersion); err != nil {
		t.Fatalf("DownTo: %v", err)
	}

	var throttle, events bool
	if err := pool.QueryRow(t.Context(), `SELECT to_regclass('channel_throttle') IS NOT NULL, to_regclass('delivery_events') IS NOT NULL`).Scan(&throttle, &events); err != nil {
		t.Fatal(err)
	}
	if throttle || !events {
		t.Errorf("after going down: channel_throttle present = %v, delivery_events present = %v; want false and true", throttle, events)
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatalf("Up after Down: %v", err)
	}
}

// deliveryEventsVersion is the migration just before channel_throttle.
const deliveryEventsVersion = 3
