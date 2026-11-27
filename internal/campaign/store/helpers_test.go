package store_test

import (
	"encoding/binary"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arda-canli/campaign-composer/internal/campaign"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres/pgtest"
)

// epoch is the fake clock's start; fixed so timestamps in assertions are
// literal values rather than whatever the test happened to run at.
var epoch = time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

type env struct {
	store *store.Store
	pool  *pgxpool.Pool
	clock *clock.Fake
	// url is the test database's connection URL, for a test that needs a
	// connection configured differently from the pool's.
	url string
}

// newEnv returns a store on a freshly migrated database and a fake clock.
func newEnv(t *testing.T) env {
	t.Helper()
	url, pool := pgtest.New(t)
	if err := postgres.Migrate(t.Context(), pool, campaign.MigrationsFS, campaign.MigrationsDir); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	clk := clock.NewFake(epoch)
	return env{store: store.New(pool, clk), pool: pool, clock: clk, url: url}
}

// seqID is a deterministic UUIDv7-shaped id that sorts by n, standing in for
// time-ordered ids: n fills the 48-bit timestamp field.
func seqID(n int) uuid.UUID {
	var id uuid.UUID
	binary.BigEndian.PutUint64(id[:8], uint64(n)<<16)
	id[6] = 0x70 // version 7
	id[8] = 0x80 // RFC 4122 variant
	return id
}

func (e env) createDraft(t *testing.T, n int) domain.Campaign {
	t.Helper()
	c := domain.Campaign{ID: seqID(n), Name: "campaign", Brief: "a brief"}
	if err := e.store.CreateCampaign(t.Context(), c); err != nil {
		t.Fatalf("CreateCampaign: %v", err)
	}
	got, err := e.store.GetCampaign(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// message builds the message for customer n on ch, in the queued state.
func message(campaignID uuid.UUID, n int, ch domain.Channel) domain.Message {
	customer := seqID(1_000_000 + n)
	return domain.Message{
		ID:         domain.MessageID(campaignID, customer, ch),
		CampaignID: campaignID,
		CustomerID: customer,
		Channel:    ch,
		Address:    "+905550000000",
		Vars:       map[string]string{"first_name": "Elif"},
		State:      domain.StateQueued,
		QueuedAt:   epoch,
	}
}

func (e env) insert(t *testing.T, msgs ...domain.Message) {
	t.Helper()
	err := e.store.InTx(t.Context(), func(tx pgx.Tx) error {
		_, err := e.store.InsertMessages(t.Context(), tx, msgs)
		return err
	})
	if err != nil {
		t.Fatalf("InsertMessages: %v", err)
	}
}
