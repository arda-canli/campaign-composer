## Task T4c: Provider mock lifecycle and signed delivery callbacks

**Goal:** After a message is accepted (T4a), the mock plays out a realistic delivery lifecycle and tells the app the outcome with a signed callback. Both run on the database, so a restart or a `docker kill` loses nothing. One mechanism serves the normal path and the recovery "sweep" (backend-plan §3.8, the advisor's change: no River in the provider).

**Requirements:**
- RS3: a mock that imitates a real provider
- F5: live status needs callbacks
- U6: signed callbacks
- S2: duplicate events are harmless
- D-007

**Context:**
- `docs/plan/backend-plan.md` §3.8 and §3.9.
- `DECISIONS.md` D-007 (callback format, `X-Signature`).
- Code you build on:
  - `internal/messaging/contract`: `CallbackEvent`
  - `internal/provider`: store, `SendRequest` handling
  - `internal/signing`: `Sign`
  - `internal/platform/retry`: `Policy`
  - `clock`, `pgtest`, `service`

**Scope:**
- `internal/provider` gains:
  - a planner (mock outcomes)
  - an advancer loop (lifecycle)
  - a dispatcher loop (callbacks)
  - a new migration
- `cmd/provider` wiring: start both loops with the server and stop them on shutdown.
- `.env.example` and the compose skeleton: new variables.

**Out of scope:**
- Fault injection on the send API, magic recipients, the limiter (T4b).
- Prod drivers (T11).
- The app's intake endpoint (T8). Tests use an `httptest` receiver.

### Outcome planning (mock)

```go
type Plan struct{ Status string /* "delivered" | "undelivered" */; ErrorCode string; Delay time.Duration }
type Planner struct{ Seed uint64; MinDelay, MaxDelay time.Duration; UndeliveredRate float64 } // defaults 300ms, 3s, 0.01
func (p Planner) Plan(channel, idempotencyKey, recipient string) Plan
```

- **Deterministic.** The plan is a pure function of `(Seed, channel, key)`; hash it with FNV-1a 64 or SHA-256. The same message gets the same fate on every run and in every process. Load tests then reproduce exactly, independent of concurrency or ordering.
- **Undelivered codes** mimic the real providers: SMS `30003` "unreachable handset" or `30005` "unknown destination" (Twilio-like); email `bounced` (Resend-like).
- **On accept** (extend T4a's insert, in the same statement), store:
  - `planned_status`
  - `planned_error_code`
  - `next_transition_at = accepted_at + Delay`

### Migration `00003_lifecycle.sql`

```sql
ALTER TABLE provider_messages
  ADD COLUMN planned_status      text,
  ADD COLUMN planned_error_code  text,
  ADD COLUMN next_transition_at  timestamptz,
  ADD COLUMN callback_state      text NOT NULL DEFAULT 'none'
             CHECK (callback_state IN ('none','pending','in_flight','delivered','dead')),
  ADD COLUMN callback_attempts   int NOT NULL DEFAULT 0,
  ADD COLUMN callback_due_at     timestamptz,
  ADD COLUMN callback_last_error text;
CREATE INDEX provider_messages_due ON provider_messages (next_transition_at) WHERE status = 'accepted';
CREATE INDEX provider_messages_callbacks ON provider_messages (callback_due_at) WHERE callback_state IN ('pending','in_flight');
```

Existing rows need no backfill; this is pre-release. Each loop costs about three row writes per message in total: insert, advance, callback done. Keep it that way, because the load tests measure it.

### Advancer (lifecycle and recovery sweep in one)

```go
type Advancer struct{ /* store, clock, batch size, metrics, logger */ }
func (a *Advancer) Tick(ctx context.Context) (advanced int, err error)
func (a *Advancer) Run(ctx context.Context, interval time.Duration) error
```

- **`Tick`** runs **one statement**: pick up to `batch` rows with `status = 'accepted' AND next_transition_at <= $now`, ordered by `next_transition_at`, `FOR UPDATE SKIP LOCKED`, and update them:
  - `status = planned_status`
  - `error_code = planned_error_code`
  - `next_transition_at = NULL`
  - `updated_at = $now`
  - `callback_state = 'pending'`
  - `callback_due_at = $now`
  - `callback_attempts = 0`
- **`Run`** ticks every `interval` (default 100 ms). If a tick filled its batch it ticks again at once, so a backlog drains at full speed.
- **Recovery:** rows that became due while the process was down are just overdue rows, and the first tick picks them up. No separate sweep code.
- **Replicas:** two replicas never advance the same row (`SKIP LOCKED`).

### Dispatcher (signed callbacks, at least once)

```go
type Dispatcher struct{ /* store, http client, clock, URL, secret, policy, workers, lease, max attempts, metrics, logger */ }
func (d *Dispatcher) Tick(ctx context.Context) (sent int, err error)
func (d *Dispatcher) Run(ctx context.Context, interval time.Duration) error
```

**1. Claim.** One statement claims up to `batch` rows where `callback_state IN ('pending','in_flight') AND callback_due_at <= $now`, with `FOR UPDATE SKIP LOCKED`. It sets `callback_state = 'in_flight'` and `callback_due_at = $now + lease` (default 30 s), and returns what the event needs.

Claiming with a lease means no transaction stays open across HTTP. A dispatcher that crashes mid-post leaves `in_flight` rows that become claimable again when the lease expires.

**2. Post** concurrently through a bounded pool (default 16 workers):
- The body is `contract.CallbackEvent`:
  - `EventID = "evt_" + uuid5(ns, id + ":" + status)`, so a re-send carries the **same** id and the app dedupes it
  - `MessageID` = the idempotency key
  - `ProviderMessageID` = id
  - `OccurredAt` = `updated_at`
- The `X-Signature` header is `signing.Sign(secret, now, body)`.
- Content type `application/json`, a per-request timeout (default 5 s), and keep-alive.

**3. Settle** each row with a guarded update: `WHERE id = $1 AND callback_state = 'in_flight'`.

| Outcome | Result |
|---|---|
| 2xx | `callback_state = 'delivered'` |
| 4xx other than 408/429 | `dead`, permanent (e.g. a 401 signature rejection), logged at Error with the status |
| 408, 429, 5xx, timeout, network error | `attempts + 1`; if `attempts >= max` (default 3) then `dead`, otherwise `pending` with `callback_due_at = now + policy.Delay(attempts)` (base 500 ms, ×2, cap 30 s, full jitter) |

Store `callback_last_error`: short, no bodies, no PII.

**4. Shutdown.** `Run` stops claiming when ctx is done and waits for in-flight posts up to their timeout. Rows still `in_flight` are reclaimed after the lease.

### Config (`cmd/provider`)

| Variable | Notes |
|---|---|
| `CALLBACK_URL` | Required; absolute http(s) URL |
| `CALLBACK_SECRET` | Required; at least 32 bytes, otherwise a config error |
| `MOCK_SEED` | Default 1 |
| `MOCK_DELAY_MIN` / `MOCK_DELAY_MAX` | Default 300ms / 3s; MIN ≤ MAX |
| `MOCK_UNDELIVERED_RATE` | Default 0.01; 0..1 |
| `LIFECYCLE_INTERVAL` | Default 100ms |
| `LIFECYCLE_BATCH` | Default 500 |
| `CALLBACK_WORKERS` | Default 16 |
| `CALLBACK_TIMEOUT` | Default 5s |
| `CALLBACK_MAX_ATTEMPTS` | Default 3 |
| `CALLBACK_LEASE` | Default 30s |

- Every value is validated, and every problem is listed at once (as in T2).
- `PROVIDER_MODE=prod` still behaves like mock until T11. Leave it as it is.
- Compose skeleton: `CALLBACK_URL=http://api:8080/internal/delivery-events/<channel>`, with `CALLBACK_SECRET` from `.env`. Each channel has its own secret: `SMS_CALLBACK_SECRET` and `EMAIL_CALLBACK_SECRET`, with demo defaults of at least 32 characters marked demo-only.

### Metrics

- `provider_lifecycle_transitions_total{channel,status}`
- `provider_lifecycle_lag_seconds{channel}` (histogram of `now − next_transition_at` at processing; the honest "how late is the mock")
- `provider_callbacks_total{channel,result}`, where result is `delivered | retry | dead`
- `provider_callback_duration_seconds{channel}`
- `provider_callback_backlog{channel}` (gauge, sampled at most every 5 s with a count over the partial index)

### Acceptance

| # | Behaviour |
|---|---|
| 1 | **Planner determinism.** The same inputs always give the same plan. Over 20,000 keys the undelivered share is within ±0.3 points of the rate and delays stay within [min, max]. A different seed changes outcomes. |
| 2 | **Accept stores the plan.** `next_transition_at = accepted_at + Delay`, using the fake clock. |
| 3 | **Advancer.** With a fake clock, nothing happens before the due time. After advancing past it, one `Tick` moves rows to their planned status and makes callbacks `pending`. The batch limit is respected, and a full batch makes `Run` tick again at once (test `Run` with a short-lived ctx and a counting store, or expose a step hook; no sleeps). |
| 4 | **Recovery.** Rows whose `next_transition_at` is an hour in the past are processed by the first `Tick`. |
| 5 | **No double processing.** Two advancers ticking concurrently on 1,000 due rows transition each row exactly once (count updates via `RETURNING`). |
| 6 | **Dispatcher, happy path.** The `httptest` receiver verifies `X-Signature` with `signing.Verifier` and records events. Each due row is posted once and ends `delivered`. The event JSON matches `contract.CallbackEvent`. `event_id` is stable for the same (id, status). |
| 7 | **Retries.** The receiver returns 503 twice, then 200: three attempts, then `delivered`, with due times following the policy (fake clock plus a fixed `Rand`). Always 503: `dead` after `max` attempts. 401: `dead` after one attempt. |
| 8 | **Lease reclaim.** A row left `in_flight` with an expired lease is re-claimed and re-sent with the same `event_id`. A row with a live lease isn't. |
| 9 | **Concurrent dispatchers** never post the same row twice within one lease (the receiver counts per event; run two dispatchers). |
| 10 | **Shutdown.** Cancelling `Run` returns promptly and leaves no goroutines (use `goleak` if you add it as a test-only dependency, or a simple runtime check). |
| 11 | **`cmd/provider` end to end, in-process.** `run` with a short `MOCK_DELAY` and an `httptest` receiver: POST a message, and the signed callback arrives with status `delivered`. Bring-up and shutdown are clean. |
| 12 | **Gates:** `make test` and `make lint` green. |

**Constraints:**
- Allowed libraries: what's already in `go.mod`, plus optionally `go.uber.org/goleak` as a test-only dependency.
- Time comes from the injected clock in Go and is passed into SQL as a parameter. No SQL `now()` in the lifecycle or dispatch queries, so the tests stay deterministic.
- No `time.Sleep` in tests.
- Each loop owns its goroutines and stops them on ctx.

**Done when:** acceptance passes, `make test` and `make lint` are green, and the report is delivered.

**Report format:**
1. The files.
2. Red and green per package.
3. The final `make test` and `make lint`.
4. Deviations.
5. Open questions.
