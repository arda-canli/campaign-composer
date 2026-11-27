package provider_test

import (
	"strings"
	"testing"

	"github.com/arda-canli/campaign-composer/internal/platform/postgres"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres/pgtest"
	"github.com/arda-canli/campaign-composer/internal/provider"
)

func TestMigrations_Apply(t *testing.T) {
	_, pool := pgtest.New(t)

	if err := postgres.Migrate(t.Context(), pool, provider.MigrationsFS, provider.MigrationsDir); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	var owner string
	if err := pool.QueryRow(t.Context(), "SELECT service FROM schema_info").Scan(&owner); err != nil {
		t.Fatalf("schema_info: %v", err)
	}
	if owner != "messaging" {
		t.Errorf("schema_info.service = %q, want %q", owner, "messaging")
	}
}

func TestMigrations_CreateMessagesTableAndIndex(t *testing.T) {
	_, pool := pgtest.New(t)
	if err := postgres.Migrate(t.Context(), pool, provider.MigrationsFS, provider.MigrationsDir); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	var table, index *string
	if err := pool.QueryRow(t.Context(),
		"SELECT to_regclass('provider_messages')::text, to_regclass('provider_messages_campaign_recipient')::text",
	).Scan(&table, &index); err != nil {
		t.Fatal(err)
	}
	if table == nil || index == nil {
		t.Fatalf("table = %v, index = %v; both must exist", table, index)
	}

	insert := func(channel, id, key string) error {
		_, err := pool.Exec(t.Context(), `
			INSERT INTO provider_messages
			  (id, channel, idempotency_key, request_hash, recipient, payload, status, response, accepted_at, updated_at)
			VALUES ($1, $2, $3, '\x00', 'r', '{}', 'accepted', '{}', now(), now())`, id, channel, key)
		return err
	}
	if err := insert("sms", "sms_1", "k"); err != nil {
		t.Fatalf("first insert: %v", err)
	}
	if err := insert("sms", "sms_2", "k"); err == nil {
		t.Error("the same (channel, idempotency_key) must be rejected by the unique constraint")
	}
	if err := insert("email", "email_1", "k"); err != nil {
		t.Errorf("the same key on another channel is a different message: %v", err)
	}
	if err := insert("fax", "fax_1", "k"); err == nil {
		t.Error("an unknown channel must be rejected by the check constraint")
	}
}

func TestMigrations_LifecycleColumnsAndIndexes(t *testing.T) {
	_, pool := pgtest.New(t)
	if err := postgres.Migrate(t.Context(), pool, provider.MigrationsFS, provider.MigrationsDir); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	var due, callbacks *string
	if err := pool.QueryRow(t.Context(),
		"SELECT to_regclass('provider_messages_due')::text, to_regclass('provider_messages_callbacks')::text",
	).Scan(&due, &callbacks); err != nil {
		t.Fatal(err)
	}
	if due == nil || callbacks == nil {
		t.Fatalf("due index = %v, callbacks index = %v; both must exist", due, callbacks)
	}

	// A message inserted the way T4a did (no lifecycle columns) must still be
	// valid, and start with no callback work.
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO provider_messages
		  (id, channel, idempotency_key, request_hash, recipient, payload, status, response, accepted_at, updated_at)
		VALUES ('sms_1', 'sms', 'k', '\x00', 'r', '{}', 'accepted', '{}', now(), now())`); err != nil {
		t.Fatal(err)
	}
	var state string
	var attempts int
	var plannedStatus, nextAt, dueAt *string
	if err := pool.QueryRow(t.Context(), `
		SELECT callback_state, callback_attempts, planned_status, next_transition_at::text, callback_due_at::text
		FROM provider_messages`).Scan(&state, &attempts, &plannedStatus, &nextAt, &dueAt); err != nil {
		t.Fatal(err)
	}
	if state != "none" || attempts != 0 || plannedStatus != nil || nextAt != nil || dueAt != nil {
		t.Errorf("defaults = %q %d %v %v %v, want none 0 and NULLs", state, attempts, plannedStatus, nextAt, dueAt)
	}

	if _, err := pool.Exec(t.Context(), "UPDATE provider_messages SET callback_state = 'bogus'"); err == nil {
		t.Error("an unknown callback_state must be rejected by the check constraint")
	}
	for _, ok := range []string{"none", "pending", "in_flight", "delivered", "dead"} {
		if _, err := pool.Exec(t.Context(), "UPDATE provider_messages SET callback_state = $1", ok); err != nil {
			t.Errorf("callback_state %q rejected: %v", ok, err)
		}
	}
}

func TestMigrations_MockCountersAndRecipientIndex(t *testing.T) {
	_, pool := pgtest.New(t)
	if err := postgres.Migrate(t.Context(), pool, provider.MigrationsFS, provider.MigrationsDir); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	// A row written the way T4a/T4c did (without the new columns) starts as a
	// message nobody lost the acknowledgement of and nobody replayed.
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO provider_messages
		  (id, channel, idempotency_key, request_hash, recipient, payload, status, response, accepted_at, updated_at)
		VALUES ('sms_1', 'sms', 'k', '\x00', 'r', '{}', 'accepted', '{}', now(), now())`); err != nil {
		t.Fatal(err)
	}
	var ackLost bool
	var replays int
	if err := pool.QueryRow(t.Context(), "SELECT ack_lost, replay_count FROM provider_messages").Scan(&ackLost, &replays); err != nil {
		t.Fatalf("ack_lost / replay_count: %v", err)
	}
	if ackLost || replays != 0 {
		t.Errorf("defaults = ack_lost %v, replay_count %d, want false and 0", ackLost, replays)
	}

	// The recipient index leads with the channel: both services share the
	// table, and a duplicate is only a duplicate within one channel.
	var def string
	if err := pool.QueryRow(t.Context(),
		"SELECT indexdef FROM pg_indexes WHERE indexname = 'provider_messages_campaign_recipient'").Scan(&def); err != nil {
		t.Fatalf("recipient index: %v", err)
	}
	if !strings.Contains(def, "(channel, campaign_ref, recipient)") || !strings.Contains(def, "campaign_ref IS NOT NULL") {
		t.Errorf("index definition = %s, want it on (channel, campaign_ref, recipient) where campaign_ref IS NOT NULL", def)
	}
}
