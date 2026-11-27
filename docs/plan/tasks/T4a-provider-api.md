## Task T4a: Provider service: send API, idempotency, contract and client

**Goal:** sms-service and email-service (one binary, `PROVIDER_CHANNEL=sms|email`) accept messages over an authenticated, idempotent HTTP contract and record them. The worker uses a typed Go client to call them. This task is mock mode only. Delivery lifecycle and callbacks come in T4c, faults in T4b, and real providers in T11.

**Requirements:**
- RS3: the mock provider
- U5: our own services with a mock and a prod mode
- U6: secure and efficient
- S2: idempotency
- D-007: the contract

**Context:**
- `docs/plan/backend-plan.md` §3.1 and §3.8
- `DECISIONS.md` D-002, D-003, D-007, D-008
- `docs/architecture/architecture.html` → "App ↔ service contract"
- T1 packages (`internal/platform/*`) and T2 (`postgres`, `pgtest`, `cmd/provider`, `compose.test.yml`). Use them; don't change them. Raise any change you think is needed.

**Scope:**
- Create:
  - `internal/messaging/contract`: wire types shared by the server, the client and (later) the app's callback intake
  - `internal/provider`: service core, store, HTTP handlers
  - `internal/provider/migrations`: replaces T2's init-only migration (keep the file and add a new one)
  - `internal/providerclient`
- Extend `cmd/provider` wiring and `.env.example`.
- Add an option to `internal/platform/httpx.AccessLog` (backward-compatible, e.g. `AccessLogQuiet(routes ...string)` or a variadic option): it logs the probe routes `GET /healthz`, `GET /readyz` and `GET /metrics` at Debug instead of Info, because container probes every 5 s flood the logs. Use it in `internal/platform/service.Handler`, and add tests for it.
- Add one helper to `internal/platform/httpx`: `WriteDecodeError(w, r, err error)`.
  - A `*DecodeError` becomes a problem with its status, its detail and code `invalid_request`.
  - Any other error becomes 400 with code `invalid_request`.
  - Add tests for it.

**Out of scope:**
- Status lifecycle, callbacks, fault injection, magic recipients, the rate limiter, prod drivers, and the app side.
- No River.

### Contract (`internal/messaging/contract`)

```go
const (
    HeaderIdempotencyKey = "Idempotency-Key"
    HeaderReplayed       = "Idempotent-Replayed" // "true" on a replayed response (Stripe's convention)
    HeaderRetryAfter     = "Retry-After"
)
type Channel string // "sms" | "email"
type SendRequest struct {
    To      string            `json:"to"`                 // E.164 for sms (+ and 8–15 digits), RFC 5322 addr-spec for email (net/mail, no display name)
    Body    string            `json:"body,omitempty"`     // sms only, 1..1600 runes (Twilio's max)
    Subject string            `json:"subject,omitempty"`  // email only, 1..200 runes
    Text    string            `json:"text,omitempty"`     // email only, 1..100000 runes
    HTML    string            `json:"html,omitempty"`     // email only, optional, ≤ 500000 bytes
    Tags    map[string]string `json:"tags,omitempty"`     // ≤ 10 entries, key ^[a-z0-9_]{1,40}$, value ≤ 200 runes; e.g. campaign_id
}
type SendResponse struct {
    ID             string  `json:"id"`              // "sms_<uuidv7>" or "email_<uuidv7>"
    Status         string  `json:"status"`          // "accepted"
    IdempotencyKey string  `json:"idempotency_key"`
    AcceptedAt     time.Time `json:"accepted_at"`
}
type Message struct { // GET /v1/messages/{id}
    ID, IdempotencyKey, Channel, Status string; To string /* masked */; ErrorCode string `json:",omitempty"`
    AcceptedAt time.Time; UpdatedAt time.Time
}
// CallbackEvent is posted by the service to the app (used from T4c on; define it now).
type CallbackEvent struct {
    EventID           string    `json:"event_id"`            // deterministic per (message, status), so a resend dedupes
    MessageID         string    `json:"message_id"`          // = the Idempotency-Key the app sent (the app's message id)
    ProviderMessageID string    `json:"provider_message_id"`
    Channel           Channel   `json:"channel"`
    Status            string    `json:"status"`              // "delivered" | "undelivered"
    ErrorCode         string    `json:"error_code,omitempty"`
    OccurredAt        time.Time `json:"occurred_at"`
}
// Error codes in problem documents (httpx.Problem.Code):
// unauthorized, invalid_request, idempotency_key_required, idempotency_key_invalid,
// idempotency_key_reused, invalid_recipient, content_too_long, rate_limited, unavailable
```

### HTTP API (served by `cmd/provider`)

| Endpoint | Behaviour |
|---|---|
| `POST /v1/messages` | Bearer auth (`PROVIDER_API_TOKEN`, plus an optional `PROVIDER_API_TOKEN_NEXT` for rotation). Body limit 1 MiB. Strict JSON decoding. |
| `GET /v1/messages/{id}` | Bearer auth. 200 with `Message`, or 404 problem. |
| `/healthz`, `/readyz`, `/metrics` | As in T2. |

`POST /v1/messages` responses:

| Case | Response |
|---|---|
| New key | **202** `SendResponse` |
| Same key, same request | **202** with the *stored* response and `Idempotent-Replayed: true` |
| Same key, different request | **422** `idempotency_key_reused` |
| Missing key | **400** `idempotency_key_required` |
| Bad key (must match `^[A-Za-z0-9._:-]{1,255}$`) | **400** `idempotency_key_invalid` |
| Wrong fields for the channel (e.g. `body` on email, `subject` on sms) | **422** `invalid_request`, with field errors |
| Invalid `To` | **422** `invalid_recipient` |
| Content over a limit | **422** `content_too_long`, with field errors |

**Request identity.** Two requests are "the same" when the SHA-256 of their canonical encoding is equal: `json.Marshal` of the decoded `SendRequest` (Go sorts map keys).

### Store (`messaging` database)

Migration `00002_messages.sql`:

```sql
CREATE TABLE provider_messages (
  id               text PRIMARY KEY,               -- sms_<uuidv7> / email_<uuidv7>
  channel          text NOT NULL CHECK (channel IN ('sms','email')),
  idempotency_key  text NOT NULL,
  request_hash     bytea NOT NULL,
  recipient        text NOT NULL,
  payload          jsonb NOT NULL,                 -- the SendRequest, for inspection (the mock "logs the record")
  campaign_ref     text,                           -- tags.campaign_id, used by load tests to find duplicates
  status           text NOT NULL,                  -- 'accepted' for now; T4c adds the lifecycle
  error_code       text,
  response         jsonb NOT NULL,                 -- the exact SendResponse returned, replayed verbatim
  accepted_at      timestamptz NOT NULL,
  updated_at       timestamptz NOT NULL,
  UNIQUE (channel, idempotency_key)
);
CREATE INDEX provider_messages_campaign_recipient ON provider_messages (campaign_ref, recipient) WHERE campaign_ref IS NOT NULL;
```

**Idempotency must be race-free.** In one statement, `INSERT … ON CONFLICT (channel, idempotency_key) DO NOTHING RETURNING …`. If nothing comes back, read the existing row and compare `request_hash`. Concurrent identical requests then produce exactly one row, and every caller gets the same `id`.

Store interface (consumer-defined, small):
- `Insert(ctx, rec) (stored Record, created bool, err error)`
- `Get(ctx, id) (Record, error)`, returning `ErrNotFound`

### Client (`internal/providerclient`)

```go
type Client struct{ /* unexported */ }
type Options struct {
    BaseURL string; Token config.Secret; Timeout time.Duration // per request, default 10s
    HTTPClient *http.Client // optional; default tuned for keep-alive: MaxIdleConnsPerHost 128, IdleConnTimeout 90s
}
func New(o Options) (*Client, error)
type Result struct{ ID, Status string; Replayed bool; AcceptedAt time.Time }
func (c *Client) Send(ctx context.Context, idempotencyKey string, req contract.SendRequest) (Result, error)
func (c *Client) Get(ctx context.Context, id string) (contract.Message, error)

// Typed errors. The worker decides what to retry; the client never retries.
type RateLimitedError struct{ RetryAfter time.Duration } // 429. Retry-After as seconds or an HTTP date; missing or invalid → 1s; capped at 60s
type RejectedError   struct{ Status int; Code, Detail string } // other 4xx: permanent
type UnavailableError struct{ Status int; Err error }           // 5xx, timeout, connection error, unreadable body: retryable
```

- Bodies are always drained and closed, so connections are reused.
- Request IDs propagate: when the context carries one (`httpx.RequestIDFrom`), send it as `X-Request-ID`.

### Mains, config, observability

**`cmd/provider`** wires the store, handlers and auth. Config to add, and to put in `.env.example` and the T2 compose skeleton:
- `PROVIDER_API_TOKEN` (required)
- `PROVIDER_API_TOKEN_NEXT` (optional)

**Metrics:**
- `provider_requests_total{channel,mode,code}`
- `provider_idempotent_replays_total{channel}`
- `provider_request_duration_seconds{channel}` (histogram, buckets suited to 1 ms–1 s)

**Logs:** one line per accepted message, with the recipient masked (`logging.Phone` / `logging.Email`), the id and the key. Never log bodies.

### Acceptance

| # | Behaviour |
|---|---|
| 1 | **Contract.** Table tests over `POST /v1/messages` for every row of the response table, for both channels, against a real `pgtest` DB through the full middleware chain. |
| 2 | **Concurrency.** 50 goroutines POST the same key and body at once: exactly one row, every response 202 with the same `id`, 49 marked `Idempotent-Replayed: true`. |
| 3 | **Replay** returns byte-identical JSON to the first response. |
| 4 | **Auth.** A missing or wrong token gets 401 and writes no row. The `_NEXT` token works. |
| 5 | **Validation edges.** E.164 `+905551234567` passes; `05551234567`, `+0…`, 16 digits and letters fail. Email `elif@example.com` passes; `Elif <elif@example.com>`, `elif@`, `@x.com` fail. Body exactly 1600 runes passes; 1601 fails. Turkish characters count as one rune. |
| 6 | **GET** returns the message with the recipient masked; an unknown id gets 404. |
| 7 | **Client against a real server** (`httptest` with the real handler and a `pgtest` DB): `Send` happy path; replay sets `Replayed`; 429 with `Retry-After: 2` → `RateLimitedError{2s}`; 429 with an HTTP-date and with none; 422 → `RejectedError` with its code; 503 and a closed server → `UnavailableError`; a context deadline → `UnavailableError` wrapping `context.DeadlineExceeded`. For the 429 and 503 cases, use a small fake handler. |
| 8 | **Connection reuse.** Verify with `httptrace.GotConnInfo.Reused`: 10 sequential sends reuse one connection. |
| 9 | **`cmd/provider` `run`** starts with the new config, and a POST through the real binary wiring works (an extended T2 test). |
| 10 | **Gates:** `make test` and `make lint` green. |

**Constraints:**
- Libraries: what's already in `go.mod`, plus `github.com/google/uuid` (UUIDv7).
- Each package's own consumer-side interfaces stay small.
- No `time.Sleep` in tests. The clock is injected (`clock.Clock`) for `accepted_at`/`updated_at`.

**Done when:** acceptance passes, `make test` and `make lint` are green, and the report is delivered.

**Report format:**
1. The files.
2. Red and green per package.
3. The final `make test` and `make lint`.
4. Deviations.
5. Open questions.
