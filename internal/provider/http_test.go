package provider_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/arda-canli/campaign-composer/internal/messaging/contract"
	"github.com/arda-canli/campaign-composer/internal/platform/config"
	"github.com/arda-canli/campaign-composer/internal/platform/httpx"
	"github.com/arda-canli/campaign-composer/internal/provider"
	"github.com/arda-canli/campaign-composer/internal/provider/providertest"
)

const (
	tokenPrimary = "primary-token-0123456789"
	tokenNext    = "next-token-0123456789"
)

// reply is one HTTP response, fully read.
type reply struct {
	status int
	header http.Header
	body   []byte
}

func (r reply) problem(t *testing.T) httpx.Problem {
	t.Helper()
	if ct := r.header.Get("Content-Type"); ct != "application/problem+json" {
		t.Fatalf("Content-Type = %q, want a problem document (status %d, body %s)", ct, r.status, r.body)
	}
	var p httpx.Problem
	if err := json.Unmarshal(r.body, &p); err != nil {
		t.Fatalf("problem body: %v: %s", err, r.body)
	}
	return p
}

func (r reply) sendResponse(t *testing.T) contract.SendResponse {
	t.Helper()
	var resp contract.SendResponse
	if err := json.Unmarshal(r.body, &resp); err != nil {
		t.Fatalf("SendResponse body: %v: %s", err, r.body)
	}
	return resp
}

// call performs one request against srv. body may be a string (sent as is),
// a []byte, or any value (sent as JSON). mut can adjust the request.
func call(t testing.TB, srv *providertest.Server, method, path string, body any, mut ...func(*http.Request)) reply {
	t.Helper()
	var rd io.Reader = http.NoBody
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	case []byte:
		rd = bytes.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, srv.URL+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+srv.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, m := range mut {
		m(req)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return reply{status: resp.StatusCode, header: resp.Header, body: raw}
}

func post(t testing.TB, srv *providertest.Server, key string, body any, mut ...func(*http.Request)) reply {
	t.Helper()
	if key != "" {
		mut = append([]func(*http.Request){func(r *http.Request) { r.Header.Set(contract.HeaderIdempotencyKey, key) }}, mut...)
	}
	return call(t, srv, http.MethodPost, "/v1/messages", body, mut...)
}

func rowCount(t testing.TB, pool *pgxpool.Pool) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM provider_messages").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func start(t *testing.T, ch contract.Channel) *providertest.Server {
	t.Helper()
	return providertest.Start(t, providertest.Options{Channel: ch, Token: tokenPrimary, TokenNext: tokenNext})
}

// channelCase holds one valid request and one example of each way to be
// invalid, for a channel.
type channelCase struct {
	ch          contract.Channel
	valid       contract.SendRequest
	wrongFields contract.SendRequest
	wrongWant   []httpx.FieldError
	badTo       contract.SendRequest
	tooLong     contract.SendRequest
	tooLongWant []httpx.FieldError
}

func channelCases() []channelCase {
	return []channelCase{
		{
			ch:          contract.ChannelSMS,
			valid:       contract.SendRequest{To: "+905551234567", Body: "Merhaba Elif", Tags: map[string]string{"campaign_id": "camp-1"}},
			wrongFields: contract.SendRequest{To: "+905551234567", Body: "x", Subject: "not for sms"},
			wrongWant:   []httpx.FieldError{{Field: "subject", Code: "not_allowed"}},
			badTo:       contract.SendRequest{To: "05551234567", Body: "x"},
			tooLong:     contract.SendRequest{To: "+905551234567", Body: strings.Repeat("ş", 1601)},
			tooLongWant: []httpx.FieldError{{Field: "body", Code: "too_long"}},
		},
		{
			ch:          contract.ChannelEmail,
			valid:       contract.SendRequest{To: "elif@example.com", Subject: "Merhaba", Text: "Selam Elif", Tags: map[string]string{"campaign_id": "camp-1"}},
			wrongFields: contract.SendRequest{To: "elif@example.com", Subject: "s", Text: "t", Body: "not for email"},
			wrongWant:   []httpx.FieldError{{Field: "body", Code: "not_allowed"}},
			badTo:       contract.SendRequest{To: "Elif <elif@example.com>", Subject: "s", Text: "t"},
			tooLong:     contract.SendRequest{To: "elif@example.com", Subject: strings.Repeat("a", 201), Text: "t"},
			tooLongWant: []httpx.FieldError{{Field: "subject", Code: "too_long"}},
		},
	}
}

func fieldPairs(p httpx.Problem) []httpx.FieldError {
	out := make([]httpx.FieldError, len(p.Errors))
	for i, f := range p.Errors {
		out[i] = httpx.FieldError{Field: f.Field, Code: f.Code}
	}
	return out
}

func TestSendResponses(t *testing.T) {
	for _, cc := range channelCases() {
		t.Run(string(cc.ch), func(t *testing.T) {
			srv := start(t, cc.ch)
			wantAt := srv.Clock.Now().UTC().Truncate(time.Microsecond)

			t.Run("new key is accepted", func(t *testing.T) {
				r := post(t, srv, "key-new", cc.valid)

				if r.status != http.StatusAccepted {
					t.Fatalf("status = %d, body %s", r.status, r.body)
				}
				if ct := r.header.Get("Content-Type"); ct != "application/json" {
					t.Errorf("Content-Type = %q", ct)
				}
				if got := r.header.Get(contract.HeaderReplayed); got != "" {
					t.Errorf("%s = %q on a first request, want it absent", contract.HeaderReplayed, got)
				}
				resp := r.sendResponse(t)
				if !strings.HasPrefix(resp.ID, string(cc.ch)+"_") || len(resp.ID) != len(cc.ch)+1+36 {
					t.Errorf("ID = %q, want %s_<uuid>", resp.ID, cc.ch)
				}
				if resp.Status != "accepted" || resp.IdempotencyKey != "key-new" || !resp.AcceptedAt.Equal(wantAt) {
					t.Errorf("response = %+v, want accepted / key-new / %v", resp, wantAt)
				}
				if r.header.Get("X-Request-ID") == "" {
					t.Error("the middleware chain is not in place: no X-Request-ID")
				}
			})

			t.Run("same key and request replays the stored response byte for byte", func(t *testing.T) {
				first := post(t, srv, "key-replay", cc.valid)
				srv.Clock.Advance(time.Hour) // a new response would carry a later accepted_at
				second := post(t, srv, "key-replay", cc.valid)

				if first.status != http.StatusAccepted || second.status != http.StatusAccepted {
					t.Fatalf("statuses = %d, %d", first.status, second.status)
				}
				if got := second.header.Get(contract.HeaderReplayed); got != "true" {
					t.Errorf("%s = %q, want true", contract.HeaderReplayed, got)
				}
				if !bytes.Equal(first.body, second.body) {
					t.Errorf("replay differs:\nfirst:  %s\nsecond: %s", first.body, second.body)
				}
			})

			t.Run("same key with a different request is rejected", func(t *testing.T) {
				post(t, srv, "key-reuse", cc.valid)
				before := rowCount(t, srv.Pool)

				other := cc.valid
				if cc.ch == contract.ChannelSMS {
					other.Body = "Başka bir mesaj"
				} else {
					other.Subject = "Başka bir konu"
				}
				r := post(t, srv, "key-reuse", other)

				if r.status != http.StatusUnprocessableEntity {
					t.Fatalf("status = %d, body %s", r.status, r.body)
				}
				if p := r.problem(t); p.Code != contract.CodeKeyReused {
					t.Errorf("code = %q", p.Code)
				}
				if rowCount(t, srv.Pool) != before {
					t.Error("a rejected reuse must not write a row")
				}
			})

			t.Run("missing key", func(t *testing.T) {
				r := post(t, srv, "", cc.valid)
				if r.status != http.StatusBadRequest || r.problem(t).Code != contract.CodeKeyRequired {
					t.Errorf("status = %d, body %s", r.status, r.body)
				}
			})

			t.Run("invalid key", func(t *testing.T) {
				for name, key := range map[string]string{"space": "a b", "slash": "a/b", "too long": strings.Repeat("a", 256), "non-ascii": "anahtar-ş"} {
					r := post(t, srv, key, cc.valid)
					if r.status != http.StatusBadRequest || r.problem(t).Code != contract.CodeKeyInvalid {
						t.Errorf("%s: status = %d, body %s", name, r.status, r.body)
					}
				}
				// Two Idempotency-Key headers are ambiguous, so they are invalid too.
				r := post(t, srv, "one", cc.valid, func(req *http.Request) { req.Header.Add(contract.HeaderIdempotencyKey, "two") })
				if r.status != http.StatusBadRequest || r.problem(t).Code != contract.CodeKeyInvalid {
					t.Errorf("duplicate header: status = %d, body %s", r.status, r.body)
				}
			})

			t.Run("fields of the other channel", func(t *testing.T) {
				r := post(t, srv, "key-wrong-fields", cc.wrongFields)
				if r.status != http.StatusUnprocessableEntity {
					t.Fatalf("status = %d, body %s", r.status, r.body)
				}
				p := r.problem(t)
				if p.Code != contract.CodeInvalidRequest {
					t.Errorf("code = %q", p.Code)
				}
				if diff := cmp.Diff(cc.wrongWant, fieldPairs(p)); diff != "" {
					t.Errorf("field errors (-want +got):\n%s", diff)
				}
				if p.Errors[0].Message == "" {
					t.Error("field errors need a message")
				}
			})

			t.Run("invalid recipient", func(t *testing.T) {
				r := post(t, srv, "key-bad-to", cc.badTo)
				if r.status != http.StatusUnprocessableEntity || r.problem(t).Code != contract.CodeInvalidRecipient {
					t.Errorf("status = %d, body %s", r.status, r.body)
				}
			})

			t.Run("content over a limit", func(t *testing.T) {
				r := post(t, srv, "key-too-long", cc.tooLong)
				if r.status != http.StatusUnprocessableEntity {
					t.Fatalf("status = %d, body %s", r.status, r.body)
				}
				p := r.problem(t)
				if p.Code != contract.CodeContentTooLong {
					t.Errorf("code = %q", p.Code)
				}
				if diff := cmp.Diff(cc.tooLongWant, fieldPairs(p)); diff != "" {
					t.Errorf("field errors (-want +got):\n%s", diff)
				}
			})
		})
	}
}

func TestSendRejectsMalformedRequestsWithoutWritingRows(t *testing.T) {
	srv := start(t, contract.ChannelSMS)
	oversized := `{"to":"+905551234567","body":"` + strings.Repeat("a", 1<<20+1024) + `"}`

	tests := []struct {
		name       string
		body       string
		mut        func(*http.Request)
		wantStatus int
	}{
		{name: "malformed json", body: `{"to":`, wantStatus: http.StatusBadRequest},
		{name: "unknown field", body: `{"to":"+905551234567","body":"x","priority":"high"}`, wantStatus: http.StatusBadRequest},
		{name: "wrong type", body: `{"to":"+905551234567","body":42}`, wantStatus: http.StatusBadRequest},
		{name: "two documents", body: `{"to":"+905551234567","body":"x"}{}`, wantStatus: http.StatusBadRequest},
		{name: "empty body", body: ``, wantStatus: http.StatusBadRequest},
		{
			name: "wrong content type", body: `{"to":"+905551234567","body":"x"}`, wantStatus: http.StatusUnsupportedMediaType,
			mut: func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") },
		},
		{name: "body over 1 MiB", body: oversized, wantStatus: http.StatusRequestEntityTooLarge},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var mut []func(*http.Request)
			if tc.mut != nil {
				mut = append(mut, tc.mut)
			}
			r := post(t, srv, "key-"+strings.ReplaceAll(tc.name, " ", "-"), tc.body, mut...)

			if r.status != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", r.status, tc.wantStatus, r.body)
			}
			if p := r.problem(t); p.Code != contract.CodeInvalidRequest {
				t.Errorf("code = %q, want invalid_request", p.Code)
			}
		})
	}
	if n := rowCount(t, srv.Pool); n != 0 {
		t.Errorf("%d rows after only invalid requests, want 0", n)
	}
}

func TestSendConcurrentIdenticalRequestsCreateOneMessage(t *testing.T) {
	for _, cc := range channelCases() {
		t.Run(string(cc.ch), func(t *testing.T) {
			srv := start(t, cc.ch)
			const n = 50

			type result struct {
				status   int
				id       string
				replayed bool
				err      error
			}
			results := make([]result, n)
			var wg sync.WaitGroup
			gate := make(chan struct{}) // releases all goroutines together to maximise contention
			for i := range n {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-gate
					r, err := rawPost(t, srv, "race-key", cc.valid)
					if err != nil {
						results[i].err = err
						return
					}
					var resp contract.SendResponse
					if err := json.Unmarshal(r.body, &resp); err != nil {
						results[i].err = fmt.Errorf("status %d: %s", r.status, r.body)
						return
					}
					results[i] = result{status: r.status, id: resp.ID, replayed: r.header.Get(contract.HeaderReplayed) == "true"}
				}()
			}
			close(gate)
			wg.Wait()

			ids := map[string]int{}
			replays := 0
			for i, r := range results {
				if r.err != nil {
					t.Fatalf("request %d: %v", i, r.err)
				}
				if r.status != http.StatusAccepted {
					t.Errorf("request %d: status %d", i, r.status)
				}
				ids[r.id]++
				if r.replayed {
					replays++
				}
			}
			if len(ids) != 1 {
				t.Errorf("responses carry %d distinct ids, want 1: %v", len(ids), ids)
			}
			if replays != n-1 {
				t.Errorf("%d responses marked replayed, want %d", replays, n-1)
			}
			if rows := rowCount(t, srv.Pool); rows != 1 {
				t.Errorf("%d rows, want exactly 1", rows)
			}
		})
	}
}

// rawPost is post for goroutines: it returns errors instead of failing the
// test, which t.Fatal must not do off the test goroutine.
func rawPost(t *testing.T, srv *providertest.Server, key string, body any) (reply, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return reply{}, err
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/v1/messages", bytes.NewReader(raw))
	if err != nil {
		return reply{}, err
	}
	req.Header.Set("Authorization", "Bearer "+srv.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(contract.HeaderIdempotencyKey, key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return reply{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	return reply{status: resp.StatusCode, header: resp.Header, body: b}, err
}

func TestAuth(t *testing.T) {
	srv := start(t, contract.ChannelSMS)
	valid := channelCases()[0].valid

	tests := []struct {
		name       string
		authHeader string // "-" means no header
		wantStatus int
	}{
		{"no header", "-", http.StatusUnauthorized},
		{"wrong token", "Bearer nope", http.StatusUnauthorized},
		{"empty bearer", "Bearer ", http.StatusUnauthorized},
		{"wrong scheme", "Basic " + tokenPrimary, http.StatusUnauthorized},
		{"token without scheme", tokenPrimary, http.StatusUnauthorized},
		{"primary token", "Bearer " + tokenPrimary, http.StatusAccepted},
		{"rotation token", "Bearer " + tokenNext, http.StatusAccepted},
	}
	accepted := 0
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := post(t, srv, fmt.Sprintf("auth-%d", i), valid, func(req *http.Request) {
				if tc.authHeader == "-" {
					req.Header.Del("Authorization")
				} else {
					req.Header.Set("Authorization", tc.authHeader)
				}
			})
			if r.status != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", r.status, tc.wantStatus, r.body)
			}
			if tc.wantStatus == http.StatusUnauthorized {
				if p := r.problem(t); p.Code != contract.CodeUnauthorized {
					t.Errorf("code = %q", p.Code)
				}
				if r.header.Get("WWW-Authenticate") != "Bearer" {
					t.Errorf("WWW-Authenticate = %q", r.header.Get("WWW-Authenticate"))
				}
			} else {
				accepted++
			}
			if got := rowCount(t, srv.Pool); got != accepted {
				t.Errorf("%d rows, want %d: an unauthenticated request must not write", got, accepted)
			}
		})
	}

	t.Run("GET needs the token too", func(t *testing.T) {
		r := call(t, srv, http.MethodGet, "/v1/messages/sms_x", nil, func(req *http.Request) { req.Header.Del("Authorization") })
		if r.status != http.StatusUnauthorized {
			t.Errorf("status = %d", r.status)
		}
	})
	t.Run("operational endpoints stay open for probes", func(t *testing.T) {
		for _, path := range []string{"/healthz", "/readyz", "/metrics"} {
			r := call(t, srv, http.MethodGet, path, nil, func(req *http.Request) { req.Header.Del("Authorization") })
			if r.status != http.StatusOK {
				t.Errorf("GET %s = %d", path, r.status)
			}
		}
	})
}

func TestGetMessage(t *testing.T) {
	for _, cc := range channelCases() {
		t.Run(string(cc.ch), func(t *testing.T) {
			srv := start(t, cc.ch)
			created := post(t, srv, "get-key", cc.valid).sendResponse(t)

			r := call(t, srv, http.MethodGet, "/v1/messages/"+created.ID, nil)
			if r.status != http.StatusOK {
				t.Fatalf("status = %d: %s", r.status, r.body)
			}
			var got contract.Message
			if err := json.Unmarshal(r.body, &got); err != nil {
				t.Fatal(err)
			}
			wantTo := "+90555*****67"
			if cc.ch == contract.ChannelEmail {
				wantTo = "e***@example.com"
			}
			want := contract.Message{
				ID: created.ID, IdempotencyKey: "get-key", Channel: string(cc.ch), Status: "accepted", To: wantTo,
				AcceptedAt: created.AcceptedAt, UpdatedAt: created.AcceptedAt,
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("message (-want +got):\n%s", diff)
			}
			if strings.Contains(string(r.body), cc.valid.To) {
				t.Errorf("GET leaked the recipient: %s", r.body)
			}

			missing := call(t, srv, http.MethodGet, "/v1/messages/"+string(cc.ch)+"_does-not-exist", nil)
			if missing.status != http.StatusNotFound || missing.problem(t).Code != contract.CodeNotFound {
				t.Errorf("unknown id: status = %d, body %s", missing.status, missing.body)
			}
		})
	}
}

func TestMetrics(t *testing.T) {
	srv := start(t, contract.ChannelSMS)
	valid := channelCases()[0].valid

	post(t, srv, "m1", valid)
	post(t, srv, "m1", valid) // replay
	post(t, srv, "m2", contract.SendRequest{To: "nope", Body: "x"})
	post(t, srv, "m3", valid, func(r *http.Request) { r.Header.Del("Authorization") })
	call(t, srv, http.MethodGet, "/v1/messages/sms_none", nil)

	body := string(call(t, srv, http.MethodGet, "/metrics", nil).body)
	for _, want := range []string{
		`provider_requests_total{channel="sms",code="202",mode="mock"} 2`,
		`provider_requests_total{channel="sms",code="422",mode="mock"} 1`,
		`provider_requests_total{channel="sms",code="401",mode="mock"} 1`,
		`provider_requests_total{channel="sms",code="404",mode="mock"} 1`,
		`provider_idempotent_replays_total{channel="sms"} 1`,
		`provider_request_duration_seconds_bucket{channel="sms",le="0.001"}`,
		`provider_request_duration_seconds_bucket{channel="sms",le="1"}`,
		`provider_request_duration_seconds_count{channel="sms"} 5`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/metrics is missing %s", want)
		}
	}
}

func TestLogsOneMaskedLinePerAcceptedMessageWithTheRequestID(t *testing.T) {
	srv := start(t, contract.ChannelEmail)
	req := contract.SendRequest{To: "elif.kaya@example.com", Subject: "Gizli konu", Text: "Gizli metin"}

	post(t, srv, "log-key", req, func(r *http.Request) { r.Header.Set("X-Request-ID", "req-42") })

	var lines []map[string]any
	for _, rec := range srv.Logs.Records(t) {
		if rec["msg"] == "message accepted" {
			lines = append(lines, rec)
		}
	}
	if len(lines) != 1 {
		t.Fatalf("got %d accepted lines: %s", len(lines), srv.Logs)
	}
	l := lines[0]
	if l["to"] != "e***@example.com" || l["idempotency_key"] != "log-key" || l["request_id"] != "req-42" || l["channel"] != "email" {
		t.Errorf("accepted line = %v", l)
	}
	for _, leak := range []string{"elif.kaya", "Gizli", "bearer", tokenPrimary} {
		if strings.Contains(srv.Logs.String(), leak) {
			t.Errorf("logs leaked %q:\n%s", leak, srv.Logs)
		}
	}
}

func TestStorageFailureIsAnUnavailableProblemNotAnAcceptedMessage(t *testing.T) {
	srv := start(t, contract.ChannelSMS)
	srv.Pool.Close() // every query now fails

	r := post(t, srv, "k", channelCases()[0].valid)

	if r.status != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, body %s", r.status, r.body)
	}
	if p := r.problem(t); p.Code != contract.CodeUnavailable {
		t.Errorf("code = %q", p.Code)
	}
	if strings.Contains(string(r.body), "pool") {
		t.Errorf("internal error text reached the client: %s", r.body)
	}
	g := call(t, srv, http.MethodGet, "/v1/messages/sms_x", nil)
	if g.status != http.StatusServiceUnavailable {
		t.Errorf("GET status = %d, want 503", g.status)
	}
}

func TestNewAPIRejectsMissingParts(t *testing.T) {
	svc, err := provider.NewService(provider.ServiceOptions{Channel: contract.ChannelSMS, Store: newMemStore()})
	if err != nil {
		t.Fatal(err)
	}
	m := provider.NewMetrics(prometheus.NewRegistry(), contract.ChannelSMS, "mock")

	if _, err := provider.NewAPI(provider.APIOptions{Metrics: m}); err == nil {
		t.Error("NewAPI accepted no service")
	}
	if _, err := provider.NewAPI(provider.APIOptions{Service: svc}); err == nil {
		t.Error("NewAPI accepted no metrics")
	}
}

func TestAnAPIWithoutAnyTokenRefusesEverything(t *testing.T) {
	// A missing secret must fail closed.
	svc, err := provider.NewService(provider.ServiceOptions{Channel: contract.ChannelSMS, Store: newMemStore()})
	if err != nil {
		t.Fatal(err)
	}
	api, err := provider.NewAPI(provider.APIOptions{
		Service: svc, Tokens: []config.Secret{"", ""},
		Metrics: provider.NewMetrics(prometheus.NewRegistry(), contract.ChannelSMS, "mock"),
	})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	api.Routes(mux)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/messages", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer ")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", rec.Code)
	}
}

func TestRejectErrorMessage(t *testing.T) {
	err := (&provider.RejectError{Code: contract.CodeKeyReused, Detail: "already used"})
	if got := err.Error(); got != "idempotency_key_reused: already used" {
		t.Errorf("Error() = %q", got)
	}
}
