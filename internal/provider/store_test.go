package provider_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres"
	"github.com/arda-canli/campaign-composer/internal/platform/postgres/pgtest"
	"github.com/arda-canli/campaign-composer/internal/provider"
)

func newStore(t *testing.T) (*provider.PostgresStore, *pgxpool.Pool) {
	t.Helper()
	_, pool := pgtest.New(t)
	if err := postgres.Migrate(t.Context(), pool, provider.MigrationsFS, provider.MigrationsDir); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return provider.NewPostgresStore(pool), pool
}

// sampleRecord returns a record with distinct, recognisable values. Times are
// whole microseconds because that is what Postgres keeps.
func sampleRecord(id, key string) provider.Record {
	at := time.Date(2026, 11, 26, 9, 30, 0, 123456000, time.UTC)
	return provider.Record{
		ID:             id,
		Channel:        contract.ChannelSMS,
		IdempotencyKey: key,
		RequestHash:    []byte{1, 2, 3, 4},
		Recipient:      "+905551234567",
		Payload:        json.RawMessage(`{"to":"+905551234567","body":"Merhaba","tags":{"campaign_id":"c1"}}`),
		CampaignRef:    "c1",
		Status:         contract.StatusAccepted,
		Response:       json.RawMessage(`{"id":"` + id + `","status":"accepted","idempotency_key":"` + key + `","accepted_at":"2026-11-26T09:30:00.123456Z"}`),
		AcceptedAt:     at,
		UpdatedAt:      at,
	}
}

// jsonEqual compares JSON documents semantically: jsonb does not keep key
// order or whitespace, so the bytes read back differ from the bytes written.
func jsonEqual(t *testing.T, name string, got, want json.RawMessage) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if diff := cmp.Diff(w, g); diff != "" {
		t.Errorf("%s (-want +got):\n%s", name, diff)
	}
}

func TestStoreInsertCreatesAndReturnsTheRow(t *testing.T) {
	store, _ := newStore(t)
	rec := sampleRecord("sms_a", "key-1")

	stored, created, err := store.Insert(t.Context(), rec)
	if err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Error("created = false for a new key")
	}
	assertSameRecord(t, stored, rec)

	got, err := store.Get(t.Context(), "sms_a")
	if err != nil {
		t.Fatal(err)
	}
	assertSameRecord(t, got, rec)
}

func assertSameRecord(t *testing.T, got, want provider.Record) {
	t.Helper()
	jsonEqual(t, "payload", got.Payload, want.Payload)
	jsonEqual(t, "response", got.Response, want.Response)
	got.Payload, want.Payload, got.Response, want.Response = nil, nil, nil, nil
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("record (-want +got):\n%s", diff)
	}
}

func TestStoreInsertWithAnExistingKeyReturnsTheOriginalRow(t *testing.T) {
	store, pool := newStore(t)
	first := sampleRecord("sms_first", "same-key")
	if _, created, err := store.Insert(t.Context(), first); err != nil || !created {
		t.Fatalf("first insert: created=%v err=%v", created, err)
	}

	second := sampleRecord("sms_second", "same-key")
	second.RequestHash = []byte{9, 9, 9}
	stored, created, err := store.Insert(t.Context(), second)
	if err != nil {
		t.Fatal(err)
	}
	if created {
		t.Error("created = true for a repeated key")
	}
	if stored.ID != "sms_first" || string(stored.RequestHash) != string(first.RequestHash) {
		t.Errorf("stored = %+v, want the first row so the caller can compare request hashes", stored)
	}

	var n int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM provider_messages").Scan(&n); err != nil || n != 1 {
		t.Errorf("rows = %d (err %v), want 1", n, err)
	}
}

func TestStoreKeysAreScopedPerChannel(t *testing.T) {
	store, _ := newStore(t)
	sms := sampleRecord("sms_a", "k")
	email := sampleRecord("email_a", "k")
	email.Channel = contract.ChannelEmail

	for _, rec := range []provider.Record{sms, email} {
		if _, created, err := store.Insert(t.Context(), rec); err != nil || !created {
			t.Fatalf("insert %s: created=%v err=%v", rec.ID, created, err)
		}
	}
}

func TestStoreStoresNullsForEmptyOptionals(t *testing.T) {
	store, pool := newStore(t)
	rec := sampleRecord("sms_a", "k")
	rec.CampaignRef, rec.ErrorCode = "", ""
	if _, _, err := store.Insert(t.Context(), rec); err != nil {
		t.Fatal(err)
	}

	var ref, code *string
	if err := pool.QueryRow(t.Context(), "SELECT campaign_ref, error_code FROM provider_messages").Scan(&ref, &code); err != nil {
		t.Fatal(err)
	}
	if ref != nil || code != nil {
		t.Errorf("campaign_ref = %v, error_code = %v, want NULLs (the partial index skips NULL campaign_ref)", ref, code)
	}
	got, err := store.Get(t.Context(), "sms_a")
	if err != nil || got.CampaignRef != "" || got.ErrorCode != "" {
		t.Errorf("Get = %+v, %v; want empty strings back", got, err)
	}
}

func TestStoreGetUnknownIDIsNotFound(t *testing.T) {
	store, _ := newStore(t)
	if _, err := store.Get(t.Context(), "sms_missing"); !errors.Is(err, provider.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestStoreRejectsAnUnknownChannel(t *testing.T) {
	store, _ := newStore(t)
	rec := sampleRecord("fax_a", "k")
	rec.Channel = "fax"
	if _, _, err := store.Insert(t.Context(), rec); err == nil {
		t.Fatal("the channel check constraint must surface as an error")
	}
}

func TestStoreKeepsThePlannedLifecycle(t *testing.T) {
	store, _ := newStore(t)
	rec := sampleRecord("sms_a", "k")
	rec.PlannedStatus = contract.StatusUndelivered
	rec.PlannedErrorCode = "30003"
	rec.NextTransitionAt = rec.AcceptedAt.Add(1500 * time.Millisecond)

	stored, created, err := store.Insert(t.Context(), rec)
	if err != nil || !created {
		t.Fatalf("Insert: created=%v err=%v", created, err)
	}
	assertSameRecord(t, stored, rec)
	got, err := store.Get(t.Context(), "sms_a")
	if err != nil {
		t.Fatal(err)
	}
	assertSameRecord(t, got, rec)
}

func TestStoreStoresNullsWhenNothingIsPlanned(t *testing.T) {
	store, pool := newStore(t)
	if _, _, err := store.Insert(t.Context(), sampleRecord("sms_a", "k")); err != nil {
		t.Fatal(err)
	}

	var status, code, next *string
	if err := pool.QueryRow(t.Context(),
		"SELECT planned_status, planned_error_code, next_transition_at::text FROM provider_messages").Scan(&status, &code, &next); err != nil {
		t.Fatal(err)
	}
	if status != nil || code != nil || next != nil {
		t.Errorf("planned = %v %v %v, want NULLs (a message without a plan never leaves accepted)", status, code, next)
	}
}
