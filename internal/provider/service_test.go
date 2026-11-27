package provider_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
	"github.com/arda-canli/campaign-composer/internal/platform/logging"
	"github.com/arda-canli/campaign-composer/internal/platform/service/servicetest"
	"github.com/arda-canli/campaign-composer/internal/provider"
)

// memStore is an in-memory Store with the same conflict semantics as the
// Postgres one, so the service logic can be tested without a database.
type memStore struct {
	mu      sync.Mutex
	byKey   map[string]provider.Record
	byID    map[string]provider.Record
	inserts int
	failErr error
	// replays counts RecordReplay calls by message id.
	replays map[string]int
	// hidden lists keys HasKey denies although they are stored, which is how
	// a test plays a request that checked before another one inserted.
	hidden map[string]bool
}

func (m *memStore) hideKeyFromHasKey(key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hidden[key] = true
}

func newMemStore() *memStore {
	return &memStore{byKey: map[string]provider.Record{}, byID: map[string]provider.Record{}, replays: map[string]int{}, hidden: map[string]bool{}}
}

func (m *memStore) Insert(_ context.Context, rec provider.Record) (provider.Record, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.inserts++
	if m.failErr != nil {
		return provider.Record{}, false, m.failErr
	}
	k := string(rec.Channel) + "/" + rec.IdempotencyKey
	if existing, ok := m.byKey[k]; ok {
		return existing, false, nil
	}
	m.byKey[k], m.byID[rec.ID] = rec, rec
	return rec, true, nil
}

func (m *memStore) Get(_ context.Context, id string) (provider.Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failErr != nil {
		return provider.Record{}, m.failErr
	}
	rec, ok := m.byID[id]
	if !ok {
		return provider.Record{}, provider.ErrNotFound
	}
	return rec, nil
}

func (m *memStore) HasKey(_ context.Context, ch contract.Channel, key string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failErr != nil {
		return false, m.failErr
	}
	_, ok := m.byKey[string(ch)+"/"+key]
	return ok && !m.hidden[key], nil
}

func (m *memStore) RecordReplay(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failErr != nil {
		return m.failErr
	}
	m.replays[id]++
	return nil
}

// Stats is not needed by the tests that use memStore; the Postgres store's
// counters are tested against a real database.
func (m *memStore) Stats(context.Context, contract.Channel, string) (provider.StoreStats, error) {
	return provider.StoreStats{}, errors.New("memStore: Stats is not implemented")
}

type serviceFixture struct {
	svc   *provider.Service
	store *memStore
	clk   *clock.Fake
	logs  *servicetest.Buffer
}

// sequentialUUIDs returns a generator of recognisable v7-shaped UUIDs.
func sequentialUUIDs() func() (uuid.UUID, error) {
	var n byte
	var mu sync.Mutex
	return func() (uuid.UUID, error) {
		mu.Lock()
		defer mu.Unlock()
		n++
		return uuid.UUID{6: 0x70, 8: 0x80, 15: n}, nil
	}
}

func newService(t *testing.T, ch contract.Channel) *serviceFixture {
	t.Helper()
	return newServiceWith(t, ch)
}

// newServiceWith is newService with a chance to adjust the options (to add a
// mock or a planner) after the fixture's clock and store are in place.
func newServiceWith(t *testing.T, ch contract.Channel, adjust ...func(*provider.ServiceOptions)) *serviceFixture {
	t.Helper()
	f := &serviceFixture{
		store: newMemStore(),
		clk:   clock.NewFake(time.Date(2026, 11, 26, 9, 30, 0, 123456789, time.UTC)),
		logs:  &servicetest.Buffer{},
	}
	o := provider.ServiceOptions{
		Channel: ch,
		Store:   f.store,
		Clock:   f.clk,
		NewUUID: sequentialUUIDs(),
		Log:     logging.New(f.logs, logging.Options{Level: slog.LevelDebug, Format: "json"}),
	}
	for _, a := range adjust {
		a(&o)
	}
	svc, err := provider.NewService(o)
	if err != nil {
		t.Fatal(err)
	}
	f.svc = svc
	return f
}

var smsReq = contract.SendRequest{To: "+905551234567", Body: "Merhaba Elif", Tags: map[string]string{"campaign_id": "camp-1"}}

func TestNewServiceRejectsBadOptions(t *testing.T) {
	for name, o := range map[string]provider.ServiceOptions{
		"no channel":      {Store: newMemStore()},
		"unknown channel": {Channel: "fax", Store: newMemStore()},
		"no store":        {Channel: contract.ChannelSMS},
	} {
		if _, err := provider.NewService(o); err == nil {
			t.Errorf("%s: NewService succeeded", name)
		}
	}
}

func TestServiceSendStoresTheMessage(t *testing.T) {
	f := newService(t, contract.ChannelSMS)

	res, err := f.svc.Send(t.Context(), "key-1", smsReq)
	if err != nil {
		t.Fatal(err)
	}

	wantID := "sms_00000000-0000-7000-8000-000000000001"
	want := contract.SendResponse{
		ID: wantID, Status: "accepted", IdempotencyKey: "key-1",
		AcceptedAt: time.Date(2026, 11, 26, 9, 30, 0, 123456000, time.UTC), // Postgres keeps microseconds
	}
	if res.Replayed {
		t.Error("Replayed = true on the first request")
	}
	if diff := cmp.Diff(want, res.Response); diff != "" {
		t.Errorf("response (-want +got):\n%s", diff)
	}

	rec, err := f.store.Get(t.Context(), wantID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Channel != contract.ChannelSMS || rec.Recipient != "+905551234567" || rec.CampaignRef != "camp-1" || rec.Status != "accepted" {
		t.Errorf("record = %+v", rec)
	}
	if !rec.AcceptedAt.Equal(want.AcceptedAt) || !rec.UpdatedAt.Equal(want.AcceptedAt) {
		t.Errorf("times = %v / %v, want the injected clock at microsecond precision", rec.AcceptedAt, rec.UpdatedAt)
	}
	var payload contract.SendRequest
	if err := json.Unmarshal(rec.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(smsReq, payload); diff != "" {
		t.Errorf("payload (-want +got):\n%s", diff)
	}
	var stored contract.SendResponse
	if err := json.Unmarshal(rec.Response, &stored); err != nil || stored != want {
		t.Errorf("stored response = %+v (err %v), want %+v", stored, err, want)
	}
}

func TestServiceSendEmailGetsAnEmailPrefixedID(t *testing.T) {
	f := newService(t, contract.ChannelEmail)
	res, err := f.svc.Send(t.Context(), "k", contract.SendRequest{To: "elif@example.com", Subject: "Hi", Text: "Body"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "email_00000000-0000-7000-8000-000000000001"; res.Response.ID != want {
		t.Errorf("ID = %q, want %q", res.Response.ID, want)
	}
}

func TestServiceSendIsIdempotent(t *testing.T) {
	f := newService(t, contract.ChannelSMS)
	first, err := f.svc.Send(t.Context(), "key-1", smsReq)
	if err != nil {
		t.Fatal(err)
	}

	f.clk.Advance(time.Hour)
	again, err := f.svc.Send(t.Context(), "key-1", smsReq)
	if err != nil {
		t.Fatal(err)
	}

	if !again.Replayed {
		t.Error("Replayed = false for a repeated request")
	}
	if diff := cmp.Diff(first.Response, again.Response); diff != "" {
		t.Errorf("the replay must return the stored response, not a new one (-first +again):\n%s", diff)
	}
	if len(f.store.byID) != 1 {
		t.Errorf("%d rows, want 1", len(f.store.byID))
	}
}

func TestServiceSendTreatsEqualRequestsAsTheSameWhateverTheTagOrder(t *testing.T) {
	f := newService(t, contract.ChannelSMS)
	a := contract.SendRequest{To: "+905551234567", Body: "x", Tags: map[string]string{"a": "1", "campaign_id": "c", "b": "2"}}
	b := contract.SendRequest{To: "+905551234567", Body: "x", Tags: map[string]string{"b": "2", "campaign_id": "c", "a": "1"}}

	for range 20 { // map iteration order is random; repeat to make an unstable hash visible
		if _, err := f.svc.Send(t.Context(), "k", a); err != nil {
			t.Fatal(err)
		}
		if _, err := f.svc.Send(t.Context(), "k", b); err != nil {
			t.Fatalf("an equivalent request must replay, not be rejected: %v", err)
		}
	}
}

func TestServiceSendRejectsKeyReuseWithADifferentRequest(t *testing.T) {
	f := newService(t, contract.ChannelSMS)
	if _, err := f.svc.Send(t.Context(), "key-1", smsReq); err != nil {
		t.Fatal(err)
	}

	changed := smsReq
	changed.Body = "Başka bir metin"
	_, err := f.svc.Send(t.Context(), "key-1", changed)

	wantReject(t, err, contract.CodeKeyReused)
	if len(f.store.byID) != 1 {
		t.Errorf("%d rows, want 1", len(f.store.byID))
	}
}

func TestServiceSendDoesNotTouchTheStoreForInvalidInput(t *testing.T) {
	f := newService(t, contract.ChannelSMS)

	_, err := f.svc.Send(t.Context(), "", smsReq)
	wantReject(t, err, contract.CodeKeyRequired)

	_, err = f.svc.Send(t.Context(), "bad key", smsReq)
	wantReject(t, err, contract.CodeKeyInvalid)

	_, err = f.svc.Send(t.Context(), "k", contract.SendRequest{To: "nope", Body: "x"})
	wantReject(t, err, contract.CodeInvalidRecipient, httpx.FieldError{Field: "to", Code: "invalid"})

	if f.store.inserts != 0 {
		t.Errorf("store was called %d times", f.store.inserts)
	}
}

func TestServiceSendReportsStoreFailuresAsPlainErrors(t *testing.T) {
	f := newService(t, contract.ChannelSMS)
	boom := errors.New("connection refused")
	f.store.failErr = boom

	_, err := f.svc.Send(t.Context(), "k", smsReq)

	var rej *provider.RejectError
	if !errors.Is(err, boom) || errors.As(err, &rej) {
		t.Fatalf("err = %v, want the store error wrapped, and not a RejectError", err)
	}
}

func TestServiceSendFailsWhenNoIDCanBeGenerated(t *testing.T) {
	f := newService(t, contract.ChannelSMS)
	svc, err := provider.NewService(provider.ServiceOptions{
		Channel: contract.ChannelSMS, Store: f.store, Clock: f.clk,
		NewUUID: func() (uuid.UUID, error) { return uuid.Nil, errors.New("entropy exhausted") },
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Send(t.Context(), "k", smsReq); err == nil {
		t.Fatal("Send succeeded without an id")
	}
}

func TestServiceDefaultsToRealUUIDv7AndClock(t *testing.T) {
	svc, err := provider.NewService(provider.ServiceOptions{Channel: contract.ChannelSMS, Store: newMemStore()})
	if err != nil {
		t.Fatal(err)
	}
	res, err := svc.Send(t.Context(), "k", smsReq)
	if err != nil {
		t.Fatal(err)
	}
	id, err := uuid.Parse(res.Response.ID[len("sms_"):])
	if err != nil || id.Version() != 7 {
		t.Errorf("ID %q: parse err %v, version %d; want a UUIDv7", res.Response.ID, err, id.Version())
	}
	if time.Since(res.Response.AcceptedAt) > time.Minute {
		t.Errorf("AcceptedAt = %v, want about now", res.Response.AcceptedAt)
	}
}

func TestServiceGet(t *testing.T) {
	f := newService(t, contract.ChannelSMS)
	res, err := f.svc.Send(t.Context(), "key-1", smsReq)
	if err != nil {
		t.Fatal(err)
	}

	got, err := f.svc.Get(t.Context(), res.Response.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := contract.Message{
		ID: res.Response.ID, IdempotencyKey: "key-1", Channel: "sms", Status: "accepted",
		To: "+90555*****67", AcceptedAt: res.Response.AcceptedAt, UpdatedAt: res.Response.AcceptedAt,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("message (-want +got):\n%s", diff)
	}
}

func TestServiceGetMasksEmailAddresses(t *testing.T) {
	f := newService(t, contract.ChannelEmail)
	res, err := f.svc.Send(t.Context(), "k", contract.SendRequest{To: "elif.kaya@example.com", Subject: "s", Text: "t"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.svc.Get(t.Context(), res.Response.ID)
	if err != nil || got.To != "e***@example.com" {
		t.Errorf("Get = %+v, %v; want the address masked", got, err)
	}
}

func TestServiceGetDoesNotReturnTheOtherChannelsMessages(t *testing.T) {
	// Both services share one table; an sms-service must not reveal an
	// email message just because it was handed its id.
	store := newMemStore()
	mk := func(ch contract.Channel) *provider.Service {
		svc, err := provider.NewService(provider.ServiceOptions{Channel: ch, Store: store, NewUUID: sequentialUUIDs()})
		if err != nil {
			t.Fatal(err)
		}
		return svc
	}
	smsSvc, emailSvc := mk(contract.ChannelSMS), mk(contract.ChannelEmail)
	res, err := emailSvc.Send(t.Context(), "k", contract.SendRequest{To: "elif@example.com", Subject: "s", Text: "t"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := smsSvc.Get(t.Context(), res.Response.ID); !errors.Is(err, provider.ErrNotFound) {
		t.Errorf("sms-service Get(email id) = %v, want ErrNotFound", err)
	}
	if _, err := emailSvc.Get(t.Context(), res.Response.ID); err != nil {
		t.Errorf("email-service Get(own id) = %v", err)
	}
}

func TestServiceGetUnknownAndStoreFailure(t *testing.T) {
	f := newService(t, contract.ChannelSMS)
	if _, err := f.svc.Get(t.Context(), "sms_nope"); !errors.Is(err, provider.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
	f.store.failErr = errors.New("down")
	if _, err := f.svc.Get(t.Context(), "sms_nope"); err == nil || errors.Is(err, provider.ErrNotFound) {
		t.Errorf("err = %v, want a store error that is not ErrNotFound", err)
	}
}

func TestServiceLogsOneMaskedLinePerAcceptedMessage(t *testing.T) {
	f := newService(t, contract.ChannelSMS)
	req := contract.SendRequest{To: "+905551234567", Body: "gizli kampanya metni 12345"}

	res, err := f.svc.Send(t.Context(), "key-1", req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Send(t.Context(), "key-1", req); err != nil { // a replay
		t.Fatal(err)
	}

	var accepted, other []map[string]any
	for _, rec := range f.logs.Records(t) {
		if rec["msg"] == "message accepted" {
			accepted = append(accepted, rec)
		} else {
			other = append(other, rec)
		}
	}
	if len(accepted) != 1 {
		t.Fatalf("got %d accepted lines, want 1 (a replay is not a new message): %s", len(accepted), f.logs)
	}
	line := accepted[0]
	if line["level"] != "INFO" || line["id"] != res.Response.ID || line["idempotency_key"] != "key-1" ||
		line["channel"] != "sms" || line["to"] != "+90555*****67" {
		t.Errorf("accepted line = %v", line)
	}
	for _, rec := range other {
		if rec["level"] != "DEBUG" {
			t.Errorf("unexpected non-debug line %v", rec)
		}
	}
	for _, leak := range []string{"gizli", "905551234567"} {
		if strings.Contains(f.logs.String(), leak) {
			t.Errorf("logs leaked %q:\n%s", leak, f.logs)
		}
	}
}

func TestServiceSendStoresThePlanOnAccept(t *testing.T) {
	f := newService(t, contract.ChannelSMS)
	planner := provider.Planner{Seed: 5, MinDelay: 500 * time.Millisecond, MaxDelay: 500 * time.Millisecond, UndeliveredRate: 1}
	svc, err := provider.NewService(provider.ServiceOptions{
		Channel: contract.ChannelSMS, Store: f.store, Clock: f.clk, NewUUID: sequentialUUIDs(), Planner: &planner,
	})
	if err != nil {
		t.Fatal(err)
	}

	res, err := svc.Send(t.Context(), "key-1", smsReq)
	if err != nil {
		t.Fatal(err)
	}

	rec, err := f.store.Get(t.Context(), res.Response.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := planner.Plan(contract.ChannelSMS, "key-1", smsReq.To)
	if rec.PlannedStatus != want.Status || rec.PlannedErrorCode != want.ErrorCode || want.Status != contract.StatusUndelivered {
		t.Errorf("planned = %q/%q, want %q/%q", rec.PlannedStatus, rec.PlannedErrorCode, want.Status, want.ErrorCode)
	}
	if wantAt := res.Response.AcceptedAt.Add(500 * time.Millisecond); !rec.NextTransitionAt.Equal(wantAt) {
		t.Errorf("NextTransitionAt = %v, want accepted_at + delay = %v", rec.NextTransitionAt, wantAt)
	}
	if rec.Status != contract.StatusAccepted {
		t.Errorf("Status = %q: accepting must not move the message on", rec.Status)
	}
}

func TestServiceSendWithoutAPlannerLeavesTheMessageUnplanned(t *testing.T) {
	f := newService(t, contract.ChannelSMS)
	res, err := f.svc.Send(t.Context(), "key-1", smsReq)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := f.store.Get(t.Context(), res.Response.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.PlannedStatus != "" || !rec.NextTransitionAt.IsZero() {
		t.Errorf("record = %+v, want no plan", rec)
	}
}

func TestServiceSendKeepsTheFirstPlanOnAReplay(t *testing.T) {
	f := newService(t, contract.ChannelSMS)
	planner := provider.Planner{Seed: 5, MinDelay: time.Second, MaxDelay: time.Second}
	svc, err := provider.NewService(provider.ServiceOptions{
		Channel: contract.ChannelSMS, Store: f.store, Clock: f.clk, NewUUID: sequentialUUIDs(), Planner: &planner,
	})
	if err != nil {
		t.Fatal(err)
	}
	first, err := svc.Send(t.Context(), "key-1", smsReq)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := f.store.Get(t.Context(), first.Response.ID)

	f.clk.Advance(time.Hour)
	if _, err := svc.Send(t.Context(), "key-1", smsReq); err != nil {
		t.Fatal(err)
	}

	after, _ := f.store.Get(t.Context(), first.Response.ID)
	if !after.NextTransitionAt.Equal(before.NextTransitionAt) {
		t.Errorf("a replay moved NextTransitionAt from %v to %v", before.NextTransitionAt, after.NextTransitionAt)
	}
}
