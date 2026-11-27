package providerclient_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
	"github.com/arda-canli/campaign-composer/internal/provider"
	"github.com/arda-canli/campaign-composer/internal/provider/providertest"
	"github.com/arda-canli/campaign-composer/internal/providerclient"
)

const token = "client-test-token-0123456789"

var (
	smsReq   = contract.SendRequest{To: "+905551234567", Body: "Merhaba Elif", Tags: map[string]string{"campaign_id": "camp-1"}}
	emailReq = contract.SendRequest{To: "elif@example.com", Subject: "Merhaba", Text: "Selam Elif"}
)

func newClient(t *testing.T, baseURL string, mutate ...func(*providerclient.Options)) *providerclient.Client {
	t.Helper()
	o := providerclient.Options{BaseURL: baseURL, Token: config.Secret(token)}
	for _, m := range mutate {
		m(&o)
	}
	c, err := providerclient.New(o)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// fake serves canned responses and counts calls, for the cases a healthy real
// server never produces (429, 503, garbage).
type fake struct {
	*httptest.Server
	calls atomic.Int64
	last  atomic.Pointer[http.Request]
}

func newFake(t *testing.T, h http.HandlerFunc) *fake {
	t.Helper()
	f := &fake{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		f.last.Store(r.Clone(context.WithoutCancel(r.Context())))
		h(w, r)
	}))
	t.Cleanup(f.Close)
	return f
}

func respond(status int, header http.Header, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		for k, v := range header {
			w.Header()[k] = v
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func TestNewValidatesOptions(t *testing.T) {
	tests := map[string]providerclient.Options{
		"no base url":   {Token: token},
		"no scheme":     {BaseURL: "sms-service:8090", Token: token},
		"wrong scheme":  {BaseURL: "ftp://sms-service", Token: token},
		"no host":       {BaseURL: "http://", Token: token},
		"unparseable":   {BaseURL: "http://%zz", Token: token},
		"no token":      {BaseURL: "http://sms-service:8090"},
		"negative time": {BaseURL: "http://sms-service:8090", Token: token, Timeout: -time.Second},
	}
	for name, o := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := providerclient.New(o); err == nil {
				t.Fatal("New accepted invalid options")
			}
		})
	}
}

func TestNewErrorDoesNotEchoTheToken(t *testing.T) {
	_, err := providerclient.New(providerclient.Options{BaseURL: "nope", Token: "super-secret-token"})
	if err == nil || strings.Contains(err.Error(), "super-secret-token") {
		t.Fatalf("err = %v", err)
	}
}

func TestSendAgainstTheRealService(t *testing.T) {
	for _, tc := range []struct {
		ch  contract.Channel
		req contract.SendRequest
	}{{contract.ChannelSMS, smsReq}, {contract.ChannelEmail, emailReq}} {
		t.Run(string(tc.ch), func(t *testing.T) {
			srv := providertest.Start(t, providertest.Options{Channel: tc.ch, Token: token})
			c := newClient(t, srv.URL)

			first, err := c.Send(t.Context(), "msg-1", tc.req)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(first.ID, string(tc.ch)+"_") || first.Status != "accepted" || first.Replayed || first.AcceptedAt.IsZero() {
				t.Errorf("first = %+v", first)
			}

			again, err := c.Send(t.Context(), "msg-1", tc.req)
			if err != nil {
				t.Fatal(err)
			}
			if !again.Replayed || again.ID != first.ID || !again.AcceptedAt.Equal(first.AcceptedAt) {
				t.Errorf("replay = %+v, want Replayed with the first id and time (%+v)", again, first)
			}

			msg, err := c.Get(t.Context(), first.ID)
			if err != nil {
				t.Fatal(err)
			}
			if msg.ID != first.ID || msg.IdempotencyKey != "msg-1" || msg.Channel != string(tc.ch) || msg.Status != "accepted" {
				t.Errorf("Get = %+v", msg)
			}
			if strings.Contains(msg.To, tc.req.To) {
				t.Errorf("Get returned the unmasked recipient %q", msg.To)
			}
		})
	}
}

// The worker records the status of every attempt, the accepted ones too.
func TestSendReportsTheStatusOfTheAnswer(t *testing.T) {
	for _, status := range []int{http.StatusAccepted, http.StatusOK} {
		srv := newFake(t, respond(status, nil, `{"id":"sms_1","status":"accepted"}`))

		res, err := newClient(t, srv.URL).Send(t.Context(), "k", smsReq)

		if err != nil || res.HTTPStatus != status {
			t.Errorf("answer %d: Send = %+v, %v; want HTTPStatus %d", status, res, err, status)
		}
	}
}

func TestSendRejectionsAgainstTheRealService(t *testing.T) {
	srv := providertest.Start(t, providertest.Options{Token: token})
	c := newClient(t, srv.URL)
	if _, err := c.Send(t.Context(), "msg-1", smsReq); err != nil {
		t.Fatal(err)
	}

	changed := smsReq
	changed.Body = "Başka"
	tests := []struct {
		name       string
		key        string
		req        contract.SendRequest
		wantStatus int
		wantCode   string
	}{
		{"invalid recipient", "k2", contract.SendRequest{To: "05551234567", Body: "x"}, 422, contract.CodeInvalidRecipient},
		{"key reuse", "msg-1", changed, 422, contract.CodeKeyReused},
		{"bad key", "bad key", smsReq, 400, contract.CodeKeyInvalid},
		{"missing key", "", smsReq, 400, contract.CodeKeyRequired},
		{"wrong fields", "k3", contract.SendRequest{To: "+905551234567", Body: "x", Subject: "s"}, 422, contract.CodeInvalidRequest},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := c.Send(t.Context(), tc.key, tc.req)

			var rej *providerclient.RejectedError
			if !errors.As(err, &rej) {
				t.Fatalf("err = %v, want *RejectedError", err)
			}
			if rej.Status != tc.wantStatus || rej.Code != tc.wantCode || rej.Detail == "" {
				t.Errorf("rejected = %+v, want status %d code %s and a detail", rej, tc.wantStatus, tc.wantCode)
			}
		})
	}

	t.Run("wrong token", func(t *testing.T) {
		bad := newClient(t, srv.URL, func(o *providerclient.Options) { o.Token = "wrong" })
		_, err := bad.Send(t.Context(), "k9", smsReq)
		var rej *providerclient.RejectedError
		if !errors.As(err, &rej) || rej.Status != 401 || rej.Code != contract.CodeUnauthorized {
			t.Fatalf("err = %v, want a 401 unauthorized rejection", err)
		}
	})

	t.Run("get of an unknown message", func(t *testing.T) {
		_, err := c.Get(t.Context(), "sms_nope")
		var rej *providerclient.RejectedError
		if !errors.As(err, &rej) || rej.Status != 404 || rej.Code != contract.CodeNotFound {
			t.Fatalf("err = %v, want a 404 not_found rejection", err)
		}
	})
}

func TestSendRateLimited(t *testing.T) {
	httpDate := time.Now().Add(30 * time.Second).UTC().Format(http.TimeFormat)

	tests := []struct {
		name       string
		retryAfter string // "-" = header absent
		min, max   time.Duration
	}{
		{"seconds", "2", 2 * time.Second, 2 * time.Second},
		{"zero", "0", 0, 0},
		{"missing", "-", time.Second, time.Second},
		{"garbage", "soon", time.Second, time.Second},
		{"over the cap", "3600", time.Minute, time.Minute},
		// The date has one-second resolution and the clock moves between
		// building it and parsing it, so assert a window, not a value.
		{"http date", httpDate, 25 * time.Second, 30 * time.Second},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := http.Header{}
			if tc.retryAfter != "-" {
				h.Set("Retry-After", tc.retryAfter)
			}
			f := newFake(t, respond(http.StatusTooManyRequests, h, `{"title":"Too Many Requests","status":429,"code":"rate_limited"}`))
			c := newClient(t, f.URL)

			_, err := c.Send(t.Context(), "k", smsReq)

			var rl *providerclient.RateLimitedError
			if !errors.As(err, &rl) {
				t.Fatalf("err = %v, want *RateLimitedError", err)
			}
			if rl.RetryAfter < tc.min || rl.RetryAfter > tc.max {
				t.Errorf("RetryAfter = %v, want within [%v, %v]", rl.RetryAfter, tc.min, tc.max)
			}
			if got := f.calls.Load(); got != 1 {
				t.Errorf("server saw %d calls: the client must never retry", got)
			}
		})
	}
}

func TestSendUnavailable(t *testing.T) {
	t.Run("5xx and 408", func(t *testing.T) {
		// 408 is the server giving up on a slow request: the send may simply be
		// retried, so it is "unavailable", not a permanent rejection.
		for _, status := range []int{http.StatusServiceUnavailable, http.StatusInternalServerError, http.StatusBadGateway, http.StatusRequestTimeout} {
			f := newFake(t, respond(status, nil, `{"code":"unavailable"}`))
			_, err := newClient(t, f.URL).Send(t.Context(), "k", smsReq)

			var un *providerclient.UnavailableError
			if !errors.As(err, &un) || un.Status != status {
				t.Errorf("status %d: err = %v, want *UnavailableError{Status: %d}", status, err, status)
			}
			if got := f.calls.Load(); got != 1 {
				t.Errorf("status %d: server saw %d calls, want 1 (no retries in the client)", status, got)
			}
		}
	})

	t.Run("connection refused", func(t *testing.T) {
		f := newFake(t, respond(http.StatusAccepted, nil, `{}`))
		c := newClient(t, f.URL)
		f.Close()

		_, err := c.Send(t.Context(), "k", smsReq)

		// Nothing was connected, so nothing was sent: the outcome is known.
		var ns *providerclient.NotSentError
		if !errors.As(err, &ns) || ns.Err == nil {
			t.Fatalf("err = %v, want *NotSentError wrapping the dial error", err)
		}
	})

	t.Run("already expired deadline", func(t *testing.T) {
		f := newFake(t, respond(http.StatusAccepted, nil, `{}`))
		ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
		defer cancel()

		_, err := newClient(t, f.URL).Send(ctx, "k", smsReq)

		var un *providerclient.UnavailableError
		if !errors.As(err, &un) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want *UnavailableError wrapping context.DeadlineExceeded", err)
		}
	})

	t.Run("per-request timeout", func(t *testing.T) {
		release := make(chan struct{})
		f := newFake(t, func(_ http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		})
		t.Cleanup(func() { close(release) })
		c := newClient(t, f.URL, func(o *providerclient.Options) { o.Timeout = 20 * time.Millisecond })

		_, err := c.Send(t.Context(), "k", smsReq)

		var un *providerclient.UnavailableError
		if !errors.As(err, &un) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want *UnavailableError wrapping context.DeadlineExceeded", err)
		}
	})

	t.Run("caller cancels", func(t *testing.T) {
		f := newFake(t, respond(http.StatusAccepted, nil, `{}`))
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		_, err := newClient(t, f.URL).Send(ctx, "k", smsReq)

		var un *providerclient.UnavailableError
		if !errors.As(err, &un) || !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want *UnavailableError wrapping context.Canceled", err)
		}
	})

	t.Run("an accepted response nobody can read", func(t *testing.T) {
		for name, body := range map[string]string{"not json": "<html>", "empty": "", "no id": `{"status":"accepted"}`} {
			f := newFake(t, respond(http.StatusAccepted, nil, body))
			_, err := newClient(t, f.URL).Send(t.Context(), "k", smsReq)

			// The provider may have accepted the message, so the caller
			// must retry with the same key; that is what "unavailable" means.
			var un *providerclient.UnavailableError
			if !errors.As(err, &un) || un.Status != http.StatusAccepted || un.Err == nil {
				t.Errorf("%s: err = %v, want *UnavailableError{Status: 202, Err: ...}", name, err)
			}
		}
	})

	t.Run("unexpected redirect is not followed", func(t *testing.T) {
		f := newFake(t, respond(http.StatusTemporaryRedirect, http.Header{"Location": {"http://elsewhere.invalid/"}}, ``))
		_, err := newClient(t, f.URL).Send(t.Context(), "k", smsReq)

		var un *providerclient.UnavailableError
		if !errors.As(err, &un) || un.Status != http.StatusTemporaryRedirect {
			t.Fatalf("err = %v, want *UnavailableError{Status: 307}", err)
		}
	})
}

func TestSendRejectedWithoutAProblemBody(t *testing.T) {
	f := newFake(t, respond(http.StatusBadRequest, http.Header{"Content-Type": {"text/html"}}, "<html>bad gateway page with secrets</html>"))

	_, err := newClient(t, f.URL).Send(t.Context(), "k", smsReq)

	var rej *providerclient.RejectedError
	if !errors.As(err, &rej) || rej.Status != 400 || rej.Code != "" {
		t.Fatalf("err = %v, want *RejectedError{Status: 400} with no code", err)
	}
	if strings.Contains(rej.Detail, "secrets") || rej.Detail == "" {
		t.Errorf("Detail = %q, want the status text, not the page", rej.Detail)
	}
}

func TestSendRequestShape(t *testing.T) {
	f := newFake(t, respond(http.StatusAccepted, nil, `{"id":"sms_1","status":"accepted","idempotency_key":"k","accepted_at":"2026-11-26T09:30:00Z"}`))
	c := newClient(t, f.URL+"/") // a trailing slash must not double up

	if _, err := c.Send(t.Context(), "key-123", smsReq); err != nil {
		t.Fatal(err)
	}

	r := f.last.Load()
	if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" {
		t.Errorf("request = %s %s", r.Method, r.URL.Path)
	}
	for k, want := range map[string]string{
		"Authorization":               "Bearer " + token,
		contract.HeaderIdempotencyKey: "key-123",
		"Content-Type":                "application/json",
		"Accept":                      "application/json",
	} {
		if got := r.Header.Get(k); got != want {
			t.Errorf("header %s = %q, want %q", k, got, want)
		}
	}
	if got := r.Header.Get("X-Request-ID"); got != "" {
		t.Errorf("X-Request-ID = %q with no id in the context, want none", got)
	}
}

func TestSendBodyIsTheJSONRequest(t *testing.T) {
	var got contract.SendRequest
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		respond(http.StatusAccepted, nil, `{"id":"sms_1","status":"accepted","idempotency_key":"k","accepted_at":"2026-11-26T09:30:00Z"}`)(w, r)
	})
	if _, err := newClient(t, f.URL).Send(t.Context(), "k", smsReq); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(smsReq, got); diff != "" {
		t.Errorf("body (-want +got):\n%s", diff)
	}
}

func TestSendForwardsTheRequestID(t *testing.T) {
	f := newFake(t, respond(http.StatusAccepted, nil, `{"id":"sms_1","status":"accepted","idempotency_key":"k","accepted_at":"2026-11-26T09:30:00Z"}`))
	c := newClient(t, f.URL)

	// httpx.RequestID is the only thing that puts an id into a context, so
	// drive the client from inside a handler wrapped by it.
	h := httpx.Chain(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if _, err := c.Send(r.Context(), "k", smsReq); err != nil {
			t.Error(err)
		}
	}), httpx.RequestID())
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody)
	req.Header.Set("X-Request-ID", "req-from-the-api")
	h.ServeHTTP(httptest.NewRecorder(), req)

	if got := f.last.Load().Header.Get("X-Request-ID"); got != "req-from-the-api" {
		t.Errorf("X-Request-ID = %q, want the caller's id forwarded", got)
	}
}

func TestGetEscapesTheID(t *testing.T) {
	f := newFake(t, respond(http.StatusNotFound, nil, `{"code":"not_found"}`))
	_, _ = newClient(t, f.URL).Get(t.Context(), "sms_a/b?c=d")

	if got := f.last.Load().URL.EscapedPath(); got != "/v1/messages/sms_a%2Fb%3Fc=d" {
		t.Errorf("path = %q, want the id as one escaped segment", got)
	}
	if _, err := newClient(t, f.URL).Get(t.Context(), ""); err == nil {
		t.Error("Get accepted an empty id")
	}
}

func TestConnectionsAreReused(t *testing.T) {
	// Every outcome must leave the connection reusable, which means the body
	// is always read to the end and closed: success, rejection and 429 alike.
	tests := map[string]http.HandlerFunc{
		"accepted": respond(http.StatusAccepted, nil, `{"id":"sms_1","status":"accepted","idempotency_key":"k","accepted_at":"2026-11-26T09:30:00Z"}`),
		"429":      respond(http.StatusTooManyRequests, http.Header{"Retry-After": {"1"}}, `{"code":"rate_limited"}`),
		"422":      respond(http.StatusUnprocessableEntity, nil, strings.Repeat("x", 4096)),
		"503":      respond(http.StatusServiceUnavailable, nil, `{"code":"unavailable"}`),
	}
	for name, h := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFake(t, h)
			c := newClient(t, f.URL)

			reused := 0
			for range 10 {
				ctx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{
					GotConn: func(info httptrace.GotConnInfo) {
						if info.Reused {
							reused++
						}
					},
				})
				_, _ = c.Send(ctx, "k", smsReq)
			}
			if reused != 9 {
				t.Errorf("%d of 10 sends reused a connection, want 9 (all but the first)", reused)
			}
		})
	}
}

func TestConnectionsAreReusedAgainstTheRealService(t *testing.T) {
	srv := providertest.Start(t, providertest.Options{Token: token})
	c := newClient(t, srv.URL)

	var reused, total int
	for i := range 10 {
		ctx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{
			GotConn: func(info httptrace.GotConnInfo) {
				total++
				if info.Reused {
					reused++
				}
			},
		})
		if _, err := c.Send(ctx, fmt.Sprintf("key-%d", i), smsReq); err != nil {
			t.Fatal(err)
		}
	}
	if total != 10 || reused != 9 {
		t.Errorf("reused %d of %d connections, want 9 of 10", reused, total)
	}
}

func TestErrorMessagesAreSafeToLog(t *testing.T) {
	errs := []error{
		&providerclient.RateLimitedError{RetryAfter: 2 * time.Second},
		&providerclient.RejectedError{Status: 422, Code: "invalid_recipient", Detail: "to must be an E.164 phone number"},
		&providerclient.UnavailableError{Status: 503},
		&providerclient.UnavailableError{Err: context.DeadlineExceeded},
	}
	for _, err := range errs {
		if msg := err.Error(); msg == "" || strings.Contains(msg, token) {
			t.Errorf("%T message = %q", err, msg)
		}
	}
	if !errors.Is(errs[3], context.DeadlineExceeded) {
		t.Error("UnavailableError must unwrap to its cause")
	}
}

// The campaign's provider-side numbers, read from the real service: the app
// shows "duplicates: 0, measured at the provider" from them (S2).
func TestStatsAgainstTheRealService(t *testing.T) {
	srv := providertest.Start(t, providertest.Options{Token: token, Mock: &provider.MockOptions{RateLimit: 100000}})
	c := newClient(t, srv.URL)
	sendAs := func(key, to, campaign string) {
		t.Helper()
		req := contract.SendRequest{To: to, Body: "Merhaba", Tags: map[string]string{"campaign_id": campaign}}
		if _, err := c.Send(t.Context(), key, req); err != nil {
			t.Fatalf("send %s: %v", key, err)
		}
	}
	sendAs("k1", "+905551110001", "camp-1")
	sendAs("k2", "+905551110002", "camp-1")
	sendAs("k1", "+905551110001", "camp-1") // a replay: the same message again
	sendAs("k3", "+905551110003", "camp-2")

	got, err := c.Stats(t.Context(), "camp-1")
	if err != nil {
		t.Fatal(err)
	}

	if got.Accepted != 2 || got.DuplicateRecipients != 0 || got.MaxPerRecipient != 1 || got.Replays.Idempotent != 1 {
		t.Errorf("stats of camp-1 = %+v, want 2 accepted, 1 replay, no duplicate recipients and at most 1 message per recipient", got)
	}
	// The campaign filter is honoured: camp-2's message is not camp-1's.
	if other, err := c.Stats(t.Context(), "camp-2"); err != nil || other.Accepted != 1 {
		t.Errorf("stats of camp-2 = %+v (err %v), want 1 accepted", other, err)
	}
}

func TestStatsSendsTheCampaignAndTheToken(t *testing.T) {
	f := newFake(t, respond(http.StatusOK, nil, `{"accepted":3,"duplicate_recipients":0,"max_per_recipient":1}`))

	got, err := newClient(t, f.URL).Stats(t.Context(), "0190-camp & more")

	if err != nil {
		t.Fatal(err)
	}
	if got.Accepted != 3 || got.MaxPerRecipient != 1 {
		t.Errorf("stats = %+v, want what the service said", got)
	}
	last := f.last.Load()
	if last.Method != http.MethodGet || last.URL.Path != "/v1/stats" || last.URL.Query().Get("campaign_id") != "0190-camp & more" {
		t.Errorf("request = %s %s, want GET /v1/stats with the campaign id as one escaped query value", last.Method, last.URL)
	}
	if last.Header.Get("Authorization") != "Bearer "+token {
		t.Errorf("Authorization = %q, want the bearer token", last.Header.Get("Authorization"))
	}
}

func TestStatsClassifiesEveryFailureLikeSend(t *testing.T) {
	t.Run("an unfiltered scan is not offered", func(t *testing.T) {
		f := newFake(t, respond(http.StatusOK, nil, `{}`))

		_, err := newClient(t, f.URL).Stats(t.Context(), "")

		if err == nil || f.calls.Load() != 0 {
			t.Errorf("err = %v after %d calls, want an error before any request", err, f.calls.Load())
		}
	})
	t.Run("a prod-mode service has no stats", func(t *testing.T) {
		f := newFake(t, respond(http.StatusNotFound, nil, `{"title":"Not Found","status":404,"code":"not_found"}`))

		_, err := newClient(t, f.URL).Stats(t.Context(), "camp-1")

		var rej *providerclient.RejectedError
		if !errors.As(err, &rej) || rej.Status != 404 {
			t.Errorf("err = %v, want a 404 *RejectedError", err)
		}
	})
	t.Run("429 carries Retry-After", func(t *testing.T) {
		f := newFake(t, respond(http.StatusTooManyRequests, http.Header{"Retry-After": {"3"}}, `{}`))

		_, err := newClient(t, f.URL).Stats(t.Context(), "camp-1")

		var rl *providerclient.RateLimitedError
		if !errors.As(err, &rl) || rl.RetryAfter != 3*time.Second {
			t.Errorf("err = %v, want *RateLimitedError after 3s", err)
		}
	})
	t.Run("5xx and unreadable bodies are unavailable", func(t *testing.T) {
		for name, h := range map[string]http.HandlerFunc{
			"503":     respond(http.StatusServiceUnavailable, nil, `{"code":"unavailable"}`),
			"garbage": respond(http.StatusOK, nil, `<html>proxy error</html>`),
		} {
			f := newFake(t, h)

			_, err := newClient(t, f.URL).Stats(t.Context(), "camp-1")

			var un *providerclient.UnavailableError
			if !errors.As(err, &un) {
				t.Errorf("%s: err = %v, want *UnavailableError", name, err)
			}
			if f.calls.Load() != 1 {
				t.Errorf("%s: %d calls, want 1: the client never retries", name, f.calls.Load())
			}
		}
	})
}
