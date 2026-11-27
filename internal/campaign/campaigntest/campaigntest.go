// Package campaigntest holds what the integration tests of the campaign
// packages share: a migrated database with a store on a fake clock, campaign
// and message fixtures, a LISTEN connection that can say what was notified,
// and a reader for Prometheus metrics. It is imported by tests only.
package campaigntest

import (
	"context"
	"encoding/binary"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/campaign"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres/pgtest"
)

// Epoch is where the fake clock starts, fixed so timestamps in assertions are
// literal values rather than whatever the test happened to run at.
var Epoch = time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

// listenTimeout bounds every wait on the database; nothing in a healthy run
// comes near it.
const listenTimeout = 15 * time.Second

// Env is a freshly migrated campaign database and a store on a fake clock.
type Env struct {
	Pool  *pgxpool.Pool
	Clock *clock.Fake
	Store *store.Store
}

// NewEnv creates the database (see pgtest.New) and applies the campaign
// migrations. River's own tables are not created: tests that run River call
// queue.Migrate.
func NewEnv(t testing.TB) Env {
	t.Helper()
	_, pool := pgtest.New(t)
	if err := postgres.Migrate(t.Context(), pool, campaign.MigrationsFS, campaign.MigrationsDir); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	clk := clock.NewFake(Epoch)
	return Env{Pool: pool, Clock: clk, Store: store.New(pool, clk)}
}

// SeqID is a deterministic UUIDv7-shaped id that sorts by n: n fills the
// 48-bit timestamp field.
func SeqID(n uint) uuid.UUID {
	var id uuid.UUID
	binary.BigEndian.PutUint64(id[:8], uint64(n)<<16)
	id[6] = 0x70 // version 7
	id[8] = 0x80 // RFC 4122 variant
	return id
}

// SendingCampaign creates campaign n and moves it draft, approving, sending,
// the way approval and materialisation leave it.
func (e Env) SendingCampaign(t testing.TB, n uint) domain.Campaign {
	t.Helper()
	c := domain.Campaign{ID: SeqID(n), Name: "campaign", Brief: "a brief"}
	if err := e.Store.CreateCampaign(t.Context(), c); err != nil {
		t.Fatalf("CreateCampaign: %v", err)
	}
	for _, step := range [][2]domain.CampaignStatus{
		{domain.StatusDraft, domain.StatusApproving},
		{domain.StatusApproving, domain.StatusSending},
	} {
		err := e.Store.InTx(t.Context(), func(tx pgx.Tx) error {
			return e.Store.TransitionCampaign(t.Context(), tx, c.ID, step[0], step[1], domain.CampaignPatch{})
		})
		if err != nil {
			t.Fatalf("transition campaign to %s: %v", step[1], err)
		}
	}
	got, err := e.Store.GetCampaign(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// Message builds the message for customer n on ch in the given state.
func Message(campaignID uuid.UUID, n uint, ch domain.Channel, state domain.MessageState) domain.Message {
	customer := SeqID(1_000_000 + n)
	m := domain.Message{
		ID:         domain.MessageID(campaignID, customer, ch),
		CampaignID: campaignID,
		CustomerID: customer,
		Channel:    ch,
		Address:    "+905550000000",
		Vars:       map[string]string{"first_name": "Elif"},
		State:      state,
		QueuedAt:   Epoch,
	}
	if state.Terminal() {
		finished := Epoch
		m.FinishedAt = &finished
	}
	return m
}

// Insert stores msgs in one transaction.
func (e Env) Insert(t testing.TB, msgs ...domain.Message) {
	t.Helper()
	err := e.Store.InTx(t.Context(), func(tx pgx.Tx) error {
		_, err := e.Store.InsertMessages(t.Context(), tx, msgs)
		return err
	})
	if err != nil {
		t.Fatalf("InsertMessages: %v", err)
	}
}

// Accept inserts m, which must be queued, and moves it to accepted the way the
// send worker does: sending, then accepted at the given time under the
// provider's id.
func (e Env) Accept(t testing.TB, m domain.Message, providerID string, at time.Time) {
	t.Helper()
	e.Insert(t, m)
	for _, step := range []struct {
		to    domain.MessageState
		patch domain.MessagePatch
	}{
		{domain.StateSending, domain.MessagePatch{}},
		{domain.StateAccepted, domain.MessagePatch{ProviderMessageID: &providerID, AcceptedAt: &at}},
	} {
		changed, err := e.Store.TransitionMessage(t.Context(), m.ID, step.to, domain.ActorWorker, step.patch)
		if err != nil || !changed {
			t.Fatalf("move message %s to %s: changed = %v, err = %v", m.ID, step.to, changed, err)
		}
	}
}

// Listener is a dedicated connection that has run LISTEN on
// store.CampaignEventsChannel.
type Listener struct {
	conn *pgx.Conn
	pool *pgxpool.Pool
}

// Listen opens a connection to the database behind pool and starts listening.
// Notifications are queued from this moment on.
func Listen(t testing.TB, pool *pgxpool.Pool) *Listener {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), listenTimeout)
	defer cancel()
	conn, err := pgx.Connect(ctx, pool.Config().ConnString())
	if err != nil {
		t.Fatalf("listen: connect: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(context.WithoutCancel(t.Context())) })
	if _, err := conn.Exec(ctx, "LISTEN "+store.CampaignEventsChannel); err != nil {
		t.Fatalf("listen: %v", err)
	}
	return &Listener{conn: conn, pool: pool}
}

// Drain returns the payloads of every notification committed so far, oldest
// first. It cannot sleep to be sure nothing more is coming, so it sends a
// marker of its own and reads up to it: Postgres delivers notifications in
// commit order, so anything committed before Drain was called arrives before
// the marker.
func (l *Listener) Drain(t testing.TB) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), listenTimeout)
	defer cancel()
	marker := "marker-" + uuid.NewString()
	if _, err := l.pool.Exec(ctx, "SELECT pg_notify($1, $2)", store.CampaignEventsChannel, marker); err != nil {
		t.Fatalf("drain: send marker: %v", err)
	}
	var got []string
	for {
		n, err := l.conn.WaitForNotification(ctx)
		if err != nil {
			t.Fatalf("drain: waiting for the marker (got %v so far): %v", got, err)
		}
		if n.Payload == marker {
			return got
		}
		got = append(got, n.Payload)
	}
}

// WaitFor blocks until a notification carrying payload arrives, discarding
// the ones before it. It is for tests whose subject acts on its own schedule
// (a sweep, a worker): the notification says when, so the test never sleeps.
func (l *Listener) WaitFor(t testing.TB, payload string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	for {
		n, err := l.conn.WaitForNotification(ctx)
		if err != nil {
			t.Fatalf("waiting for a notification with payload %q: %v", payload, err)
		}
		if n.Payload == payload {
			return
		}
	}
}

// Metric returns the value of the sample of name whose labels include want: a
// counter's or gauge's value, or a histogram's observation count. A metric
// with no such sample reads as 0.
func Metric(t testing.TB, reg *prometheus.Registry, name string, want map[string]string) float64 {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, fam := range families {
		if fam.GetName() != name {
			continue
		}
	samples:
		for _, m := range fam.GetMetric() {
			have := map[string]string{}
			for _, l := range m.GetLabel() {
				have[l.GetName()] = l.GetValue()
			}
			for k, v := range want {
				if have[k] != v {
					continue samples
				}
			}
			switch {
			case m.GetCounter() != nil:
				return m.GetCounter().GetValue()
			case m.GetGauge() != nil:
				return m.GetGauge().GetValue()
			case m.GetHistogram() != nil:
				return float64(m.GetHistogram().GetSampleCount())
			}
		}
	}
	return 0
}
