package callbacks_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/campaign/callbacks"
	"github.com/arda-canli/campaign-composer/internal/campaign/campaigntest"
	"github.com/arda-canli/campaign-composer/internal/campaign/domain"
	"github.com/arda-canli/campaign-composer/internal/campaign/store"
	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/clock"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
	"github.com/arda-canli/campaign-composer/internal/signing"
)

var (
	epoch = campaigntest.Epoch

	smsSecret, smsNextSecret, emailSecret = []byte("sms-secret"), []byte("sms-next-secret"), []byte("email-secret")
)

// fakeApplier records what the handler hands to the store.
type fakeApplier struct {
	mu     sync.Mutex
	events []store.DeliveryEvent
	result store.ApplyResult
	err    error
}

func (f *fakeApplier) ApplyDeliveryEvent(_ context.Context, ev store.DeliveryEvent) (store.ApplyResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, ev)
	return f.result, f.err
}

func (f *fakeApplier) calls() []store.DeliveryEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]store.DeliveryEvent(nil), f.events...)
}

type fixture struct {
	t     *testing.T
	mux   *http.ServeMux
	reg   *prometheus.Registry
	clock *clock.Fake
	logs  *bytes.Buffer
}

func verifiers() map[domain.Channel]signing.Verifier {
	return map[domain.Channel]signing.Verifier{
		domain.ChannelSMS:   {Secrets: [][]byte{smsSecret, smsNextSecret}, Tolerance: 5 * time.Minute},
		domain.ChannelEmail: {Secrets: [][]byte{emailSecret}, Tolerance: 5 * time.Minute},
	}
}

func newFixture(t *testing.T, applier callbacks.Applier) fixture {
	t.Helper()
	f := fixture{t: t, mux: http.NewServeMux(), reg: prometheus.NewRegistry(), clock: clock.NewFake(epoch), logs: &bytes.Buffer{}}
	h, err := callbacks.New(callbacks.Options{
		Applier:    applier,
		Verifiers:  verifiers(),
		Clock:      f.clock,
		Log:        slog.New(slog.NewTextHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Registerer: f.reg,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	h.Routes(f.mux)
	return f
}

// validEvent is a well-formed event for channel ch.
func validEvent(ch contract.Channel) contract.CallbackEvent {
	return contract.CallbackEvent{
		EventID:           "evt_" + uuid.NewString(),
		MessageID:         uuid.NewString(),
		ProviderMessageID: string(ch) + "_" + uuid.NewString(),
		Channel:           ch,
		Status:            contract.StatusDelivered,
		OccurredAt:        epoch.Add(-time.Minute),
	}
}

func encode(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// post sends body to the intake of channel, signed with secret at the
// fixture's now (or with header as given when it is non-empty).
func (f fixture) post(channel string, body []byte, header string) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(f.t.Context(), http.MethodPost, "/internal/delivery-events/"+channel, bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if header != "" {
		r.Header.Set(signing.Header, header)
	}
	rec := httptest.NewRecorder()
	f.mux.ServeHTTP(rec, r)
	return rec
}

func (f fixture) signed(channel string, secret []byte, body []byte) *httptest.ResponseRecorder {
	return f.post(channel, body, signing.Sign(secret, f.clock.Now(), body))
}

type problem struct {
	Status int                `json:"status"`
	Code   string             `json:"code"`
	Detail string             `json:"detail"`
	Errors []httpx.FieldError `json:"errors"`
}

func decodeProblem(t *testing.T, rec *httptest.ResponseRecorder) problem {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("Content-Type = %q, want application/problem+json", ct)
	}
	var p problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatalf("response is not a problem document: %v\n%s", err, rec.Body)
	}
	return p
}

func resultOf(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var out struct {
		Result string `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not a result: %v\n%s", err, rec.Body)
	}
	return out.Result
}

func (f fixture) counted(channel, result string) float64 {
	return f.metric("callbacks_total", map[string]string{"channel": channel, "result": result})
}

func (f fixture) metric(name string, labels map[string]string) float64 {
	f.t.Helper()
	return campaigntest.Metric(f.t, f.reg, name, labels)
}

func TestHandler_AppliesAValidEventAndAnswersWithTheStoresResult(t *testing.T) {
	for _, result := range []store.ApplyResult{store.ResultApplied, store.ResultDuplicate, store.ResultStale, store.ResultIgnored} {
		t.Run(string(result), func(t *testing.T) {
			applier := &fakeApplier{result: result}
			f := newFixture(t, applier)
			ev := validEvent(contract.ChannelEmail)
			ev.Status = contract.StatusUndelivered
			ev.ErrorCode = "mailbox_full"

			rec := f.signed("email", emailSecret, encode(t, ev))

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
			}
			if got := resultOf(t, rec); got != string(result) {
				t.Errorf("result = %q, want %q", got, result)
			}
			want := []store.DeliveryEvent{{
				EventID: ev.EventID, ProviderMessageID: ev.ProviderMessageID, ErrorCode: "mailbox_full",
				MessageID: uuid.MustParse(ev.MessageID), Channel: domain.ChannelEmail, Status: domain.StateUndelivered,
				OccurredAt: ev.OccurredAt,
			}}
			if diff := cmp.Diff(want, applier.calls()); diff != "" {
				t.Errorf("event handed to the store (-want +got):\n%s", diff)
			}
			if got := f.counted("email", string(result)); got != 1 {
				t.Errorf("callbacks_total{email,%s} = %v, want 1", result, got)
			}
			if got := f.metric("callback_apply_seconds", map[string]string{"channel": "email"}); got != 1 {
				t.Errorf("callback_apply_seconds observations = %v, want 1", got)
			}
		})
	}
}

func TestHandler_RoutesEachChannelToItsOwnVerifier(t *testing.T) {
	applier := &fakeApplier{result: store.ResultApplied}
	f := newFixture(t, applier)

	sms := f.signed("sms", smsSecret, encode(t, validEvent(contract.ChannelSMS)))
	// The email service's secret must not authenticate SMS callbacks, or one
	// compromised service could report on the other's messages.
	crossed := f.signed("sms", emailSecret, encode(t, validEvent(contract.ChannelSMS)))

	if sms.Code != http.StatusOK || crossed.Code != http.StatusUnauthorized {
		t.Errorf("statuses = %d and %d, want 200 and 401", sms.Code, crossed.Code)
	}
}

func TestHandler_SignatureFailuresAreRejectedBeforeAnythingIsDecoded(t *testing.T) {
	body := encode(t, validEvent(contract.ChannelSMS))
	now := epoch
	tests := []struct {
		name, reason string
		header       func(f fixture) string
		body         []byte
	}{
		{"missing", "missing", func(fixture) string { return "" }, body},
		{"malformed", "malformed", func(fixture) string { return "garbage" }, body},
		{"stale", "stale", func(fixture) string { return signing.Sign(smsSecret, now.Add(-6*time.Minute), body) }, body},
		{"wrong secret", "mismatch", func(fixture) string { return signing.Sign([]byte("other"), now, body) }, body},
		{"body changed after signing", "mismatch", func(fixture) string { return signing.Sign(smsSecret, now, body) },
			append(bytes.Clone(body), ' ')},
		// Undecodable and unsigned: it must be the signature that is refused,
		// so a caller cannot probe the parser without a valid signature.
		{"garbage body", "missing", func(fixture) string { return "" }, []byte("{not json")},
	}
	var bodies []string
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			applier := &fakeApplier{result: store.ResultApplied}
			f := newFixture(t, applier)

			rec := f.post("sms", tc.body, tc.header(f))

			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401: %s", rec.Code, rec.Body)
			}
			if p := decodeProblem(t, rec); p.Code != "invalid_signature" {
				t.Errorf("code = %q, want invalid_signature", p.Code)
			}
			if n := len(applier.calls()); n != 0 {
				t.Errorf("the store was called %d times", n)
			}
			if got := f.counted("sms", "bad_signature"); got != 1 {
				t.Errorf("callbacks_total{sms,bad_signature} = %v, want 1", got)
			}
			if got := f.metric("callback_signature_failures_total", map[string]string{"channel": "sms", "reason": tc.reason}); got != 1 {
				t.Errorf("callback_signature_failures_total{sms,%s} = %v, want 1", tc.reason, got)
			}
			bodies = append(bodies, rec.Body.String())
		})
	}
	// The reason is for operators. If the answer differed, a forger could tell
	// "right secret, wrong time" from "wrong secret".
	for _, b := range bodies {
		if b != bodies[0] {
			t.Errorf("the 401 answers differ:\n%s\n%s", bodies[0], b)
		}
	}
}

func TestHandler_ARotatedSecretIsAccepted(t *testing.T) {
	applier := &fakeApplier{result: store.ResultApplied}
	f := newFixture(t, applier)

	rec := f.signed("sms", smsNextSecret, encode(t, validEvent(contract.ChannelSMS)))

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 for the next secret", rec.Code)
	}
}

func TestHandler_UndecodableBodiesAreBadRequests(t *testing.T) {
	good := validEvent(contract.ChannelSMS)
	withUnknown := map[string]any{"event_id": "e", "extra": 1}
	tests := map[string][]byte{
		"not json":      []byte("{nope"),
		"empty":         nil,
		"truncated":     []byte(`{"event_id": "e"`),
		"unknown field": encode(t, withUnknown),
		"wrong type":    []byte(`{"event_id": 5}`),
		"two values":    append(encode(t, good), encode(t, good)...),
		"not an object": []byte(`[1]`),
	}
	for name, body := range tests {
		t.Run(name, func(t *testing.T) {
			applier := &fakeApplier{result: store.ResultApplied}
			f := newFixture(t, applier)

			rec := f.signed("sms", smsSecret, body)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body)
			}
			if n := len(applier.calls()); n != 0 {
				t.Errorf("the store was called %d times", n)
			}
			if got := f.counted("sms", "invalid"); got != 1 {
				t.Errorf("callbacks_total{sms,invalid} = %v, want 1", got)
			}
		})
	}
}

func TestHandler_ANonJSONContentTypeIsRefused(t *testing.T) {
	applier := &fakeApplier{result: store.ResultApplied}
	f := newFixture(t, applier)
	body := encode(t, validEvent(contract.ChannelSMS))
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/internal/delivery-events/sms", bytes.NewReader(body))
	r.Header.Set("Content-Type", "text/plain")
	r.Header.Set(signing.Header, signing.Sign(smsSecret, epoch, body))
	rec := httptest.NewRecorder()

	f.mux.ServeHTTP(rec, r)

	if rec.Code != http.StatusUnsupportedMediaType || len(applier.calls()) != 0 {
		t.Errorf("status = %d with %d store calls, want 415 and none", rec.Code, len(applier.calls()))
	}
}

func TestHandler_InvalidFieldsAre422WithEveryFieldNamed(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(e *contract.CallbackEvent)
		fields []string
	}{
		{"unknown status", func(e *contract.CallbackEvent) { e.Status = "bounced" }, []string{"status"}},
		{"a non-final status", func(e *contract.CallbackEvent) { e.Status = contract.StatusAccepted }, []string{"status"}},
		{"empty status", func(e *contract.CallbackEvent) { e.Status = "" }, []string{"status"}},
		{"channel differs from the path", func(e *contract.CallbackEvent) { e.Channel = contract.ChannelEmail }, []string{"channel"}},
		{"unknown channel", func(e *contract.CallbackEvent) { e.Channel = "push" }, []string{"channel"}},
		{"message id is not a uuid", func(e *contract.CallbackEvent) { e.MessageID = "msg-1" }, []string{"message_id"}},
		{"message id in a non-canonical form", func(e *contract.CallbackEvent) { e.MessageID = "{" + uuid.NewString() + "}" }, []string{"message_id"}},
		{"empty message id", func(e *contract.CallbackEvent) { e.MessageID = "" }, []string{"message_id"}},
		{"empty event id", func(e *contract.CallbackEvent) { e.EventID = "" }, []string{"event_id"}},
		{"event id too long", func(e *contract.CallbackEvent) { e.EventID = strings.Repeat("e", 201) }, []string{"event_id"}},
		{"provider id too long", func(e *contract.CallbackEvent) { e.ProviderMessageID = strings.Repeat("p", 201) }, []string{"provider_message_id"}},
		{"error code too long", func(e *contract.CallbackEvent) { e.ErrorCode = strings.Repeat("c", 101) }, []string{"error_code"}},
		{"no occurred_at", func(e *contract.CallbackEvent) { e.OccurredAt = time.Time{} }, []string{"occurred_at"}},
		{"occurred_at in the future", func(e *contract.CallbackEvent) { e.OccurredAt = epoch.Add(5*time.Minute + time.Second) }, []string{"occurred_at"}},
		{"several at once", func(e *contract.CallbackEvent) { e.Status, e.MessageID, e.EventID = "x", "y", "" },
			[]string{"event_id", "message_id", "status"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			applier := &fakeApplier{result: store.ResultApplied}
			f := newFixture(t, applier)
			ev := validEvent(contract.ChannelSMS)
			tc.mutate(&ev)

			rec := f.signed("sms", smsSecret, encode(t, ev))

			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422: %s", rec.Code, rec.Body)
			}
			p := decodeProblem(t, rec)
			if p.Code != "invalid_event" {
				t.Errorf("code = %q, want invalid_event", p.Code)
			}
			var fields []string
			for _, fe := range p.Errors {
				fields = append(fields, fe.Field)
			}
			if diff := cmp.Diff(tc.fields, fields); diff != "" {
				t.Errorf("fields (-want +got):\n%s", diff)
			}
			if n := len(applier.calls()); n != 0 {
				t.Errorf("the store was called %d times", n)
			}
			if got := f.counted("sms", "invalid"); got != 1 {
				t.Errorf("callbacks_total{sms,invalid} = %v, want 1", got)
			}
		})
	}
}

func TestHandler_BoundaryValuesAreAccepted(t *testing.T) {
	tests := map[string]func(e *contract.CallbackEvent){
		"event id of 200 characters":      func(e *contract.CallbackEvent) { e.EventID = strings.Repeat("é", 200) },
		"error code of 100 characters":    func(e *contract.CallbackEvent) { e.ErrorCode = strings.Repeat("c", 100) },
		"occurred_at exactly 5 min ahead": func(e *contract.CallbackEvent) { e.OccurredAt = epoch.Add(5 * time.Minute) },
		"occurred_at long ago":            func(e *contract.CallbackEvent) { e.OccurredAt = epoch.AddDate(-1, 0, 0) },
		"undelivered":                     func(e *contract.CallbackEvent) { e.Status = contract.StatusUndelivered },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			applier := &fakeApplier{result: store.ResultApplied}
			f := newFixture(t, applier)
			ev := validEvent(contract.ChannelSMS)
			mutate(&ev)

			rec := f.signed("sms", smsSecret, encode(t, ev))

			if rec.Code != http.StatusOK {
				t.Errorf("status = %d, want 200: %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestHandler_UnknownChannelInThePathIs404(t *testing.T) {
	applier := &fakeApplier{result: store.ResultApplied}
	f := newFixture(t, applier)
	body := encode(t, validEvent(contract.ChannelSMS))

	for _, ch := range []string{"push", "SMS", "whatsapp"} {
		rec := f.post(ch, body, signing.Sign(smsSecret, epoch, body))
		if rec.Code != http.StatusNotFound {
			t.Errorf("channel %q: status = %d, want 404", ch, rec.Code)
		}
		if p := decodeProblem(t, rec); p.Code != "not_found" {
			t.Errorf("channel %q: code = %q, want not_found", ch, p.Code)
		}
	}
	if n := len(applier.calls()); n != 0 {
		t.Errorf("the store was called %d times", n)
	}
}

func TestHandler_OnlyPostIsRouted(t *testing.T) {
	f := newFixture(t, &fakeApplier{})
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/internal/delivery-events/sms", nil)
	rec := httptest.NewRecorder()

	f.mux.ServeHTTP(rec, r)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want 405", rec.Code)
	}
}

func TestHandler_BodyLimitIs64KiB(t *testing.T) {
	const limit = 64 << 10
	pad := func(body []byte, size int) []byte {
		return append(bytes.Clone(body), bytes.Repeat([]byte(" "), size-len(body))...)
	}
	valid := encode(t, validEvent(contract.ChannelSMS))

	t.Run("exactly the limit is accepted", func(t *testing.T) {
		f := newFixture(t, &fakeApplier{result: store.ResultApplied})
		if rec := f.signed("sms", smsSecret, pad(valid, limit)); rec.Code != http.StatusOK {
			t.Errorf("status = %d, want 200: %.200s", rec.Code, rec.Body)
		}
	})
	for name, size := range map[string]int{"one byte over": limit + 1, "70 KiB": 70 << 10} {
		t.Run(name, func(t *testing.T) {
			applier := &fakeApplier{result: store.ResultApplied}
			f := newFixture(t, applier)

			rec := f.signed("sms", smsSecret, pad(valid, size))

			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("status = %d, want 413", rec.Code)
			}
			if n := len(applier.calls()); n != 0 {
				t.Errorf("the store was called %d times", n)
			}
			if got := f.counted("sms", "invalid"); got != 1 {
				t.Errorf("callbacks_total{sms,invalid} = %v, want 1", got)
			}
		})
	}
	// Size comes before the signature: the whole body is needed to check it,
	// so an oversized one must be refused without being read to the end.
	t.Run("oversized and unsigned is still 413", func(t *testing.T) {
		f := newFixture(t, &fakeApplier{})
		if rec := f.post("sms", pad(valid, 70<<10), ""); rec.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("status = %d, want 413", rec.Code)
		}
	})
}

func TestHandler_StoreFailureIs503SoTheProviderRetries(t *testing.T) {
	applier := &fakeApplier{err: errors.New("connection refused: postgres://user:s3cret@db/campaign")}
	f := newFixture(t, applier)

	rec := f.signed("sms", smsSecret, encode(t, validEvent(contract.ChannelSMS)))

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if p := decodeProblem(t, rec); p.Code != "unavailable" {
		t.Errorf("code = %q, want unavailable", p.Code)
	}
	if strings.Contains(rec.Body.String(), "s3cret") {
		t.Errorf("the response leaks the store's error: %s", rec.Body)
	}
	if got := f.counted("sms", "error"); got != 1 {
		t.Errorf("callbacks_total{sms,error} = %v, want 1", got)
	}
	if got := f.metric("callback_apply_seconds", map[string]string{"channel": "sms"}); got != 1 {
		t.Errorf("callback_apply_seconds observations = %v, want 1 (failures are timed too)", got)
	}
}

func TestHandler_LogsTheEventButNeverTheBody(t *testing.T) {
	applier := &fakeApplier{result: store.ResultApplied}
	f := newFixture(t, applier)
	ev := validEvent(contract.ChannelSMS)
	ev.ProviderMessageID = "PROVIDER-ID-MUST-NOT-BE-LOGGED"
	ev.ErrorCode = "CODE-MUST-NOT-BE-LOGGED"
	ev.Status = contract.StatusUndelivered
	body := encode(t, ev)

	f.signed("sms", smsSecret, body)
	// A forged body gets the same treatment: nothing of it reaches the log.
	forged := bytes.Replace(body, []byte("undelivered"), []byte("FORGED-BODY-TEXT"), 1)
	f.post("sms", forged, signing.Sign(smsSecret, epoch, body))

	logs := f.logs.String()
	for _, want := range []string{ev.EventID, ev.MessageID, "sms", "undelivered", "applied"} {
		if !strings.Contains(logs, want) {
			t.Errorf("the log lacks %q:\n%s", want, logs)
		}
	}
	for _, secret := range []string{"PROVIDER-ID-MUST-NOT-BE-LOGGED", "CODE-MUST-NOT-BE-LOGGED", "FORGED-BODY-TEXT", string(body)} {
		if strings.Contains(logs, secret) {
			t.Errorf("the log contains %q:\n%s", secret, logs)
		}
	}
}

func TestHandler_ResultsAreLoggedAtTheirOwnLevels(t *testing.T) {
	tests := []struct {
		result store.ApplyResult
		err    error
		level  string
	}{
		{store.ResultApplied, nil, "DEBUG"},
		{store.ResultDuplicate, nil, "DEBUG"},
		{store.ResultStale, nil, "DEBUG"},
		// An authenticated report about a message we do not hold is odd: a
		// provider that knows a message we have not stored.
		{store.ResultIgnored, nil, "WARN"},
		{"", errors.New("boom"), "ERROR"},
	}
	for _, tc := range tests {
		f := newFixture(t, &fakeApplier{result: tc.result, err: tc.err})

		f.signed("sms", smsSecret, encode(t, validEvent(contract.ChannelSMS)))

		if !strings.Contains(f.logs.String(), "level="+tc.level) {
			t.Errorf("result %q: want a %s record in\n%s", tc.result, tc.level, f.logs)
		}
	}
}

func TestNew_RefusesAnIncompleteConfiguration(t *testing.T) {
	good := func() callbacks.Options {
		return callbacks.Options{Applier: &fakeApplier{}, Verifiers: verifiers(), Clock: clock.NewFake(epoch)}
	}
	tests := map[string]func(o *callbacks.Options){
		"no applier": func(o *callbacks.Options) { o.Applier = nil },
		"no sms verifier": func(o *callbacks.Options) {
			delete(o.Verifiers, domain.ChannelSMS)
		},
		"no email secrets": func(o *callbacks.Options) {
			o.Verifiers[domain.ChannelEmail] = signing.Verifier{Tolerance: time.Minute}
		},
		"only an empty secret": func(o *callbacks.Options) {
			o.Verifiers[domain.ChannelEmail] = signing.Verifier{Secrets: [][]byte{{}}, Tolerance: time.Minute}
		},
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			o := good()
			mutate(&o)
			if _, err := callbacks.New(o); err == nil {
				t.Error("New accepted it")
			}
		})
	}
	if _, err := callbacks.New(good()); err != nil {
		t.Errorf("the good configuration was refused: %v", err)
	}
}

func TestNew_RegistersItsMetricsOnceAndReportsAClashAsAnError(t *testing.T) {
	reg := prometheus.NewRegistry()
	o := callbacks.Options{Applier: &fakeApplier{}, Verifiers: verifiers(), Clock: clock.NewFake(epoch), Registerer: reg}
	if _, err := callbacks.New(o); err != nil {
		t.Fatal(err)
	}

	if _, err := callbacks.New(o); err == nil {
		t.Error("registering the same metrics twice did not fail")
	}
}

func TestNew_DefaultsAreEnoughToServe(t *testing.T) {
	applier := &fakeApplier{result: store.ResultApplied}
	h, err := callbacks.New(callbacks.Options{
		Applier: applier, Clock: clock.NewFake(epoch),
		Verifiers: map[domain.Channel]signing.Verifier{
			domain.ChannelSMS:   {Secrets: [][]byte{smsSecret}},
			domain.ChannelEmail: {Secrets: [][]byte{emailSecret}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	h.Routes(mux)
	body := encode(t, validEvent(contract.ChannelSMS))
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/internal/delivery-events/sms", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set(signing.Header, signing.Sign(smsSecret, epoch.Add(-4*time.Minute), body))
	rec := httptest.NewRecorder()

	mux.ServeHTTP(rec, r)

	// No Tolerance, Log or Registerer given: the window defaults to 5 minutes,
	// and a handler with no logger and no registry still works.
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
}
