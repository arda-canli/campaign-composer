## Task T8a: Delivery callbacks applied once, and campaign completion

**Goal:**
- The app receives the SMS and email services' signed delivery callbacks and applies each one exactly once, moving the message forward only. It then notifies Postgres listeners that the campaign changed.
- A leader-only periodic job marks a `sending` campaign `completed` once none of its messages can change any more.

**Requirements:** F5 (live tracking), T1, S2 (callbacks are idempotent), U6 (signed callbacks).

**Context:**
- `docs/plan/backend-plan.md` §3.2 and §3.9; D-007 (contract).
- **T4c:** `contract.CallbackEvent`. `EventID` is deterministic per (message, status). The provider signs with `signing.Sign` using its `CALLBACK_SECRET`, and retries up to 8 times on anything except 2xx.
- **T3a:** `signing.Verifier{Secrets, Tolerance, Clock}` returns `ErrMissing`, `ErrMalformed`, `ErrStale` or `ErrMismatch`.
- **T6a:**
  - `domain.AllowedFrom(to, ActorCallback)`, `domain.Rank`, `Terminal`
  - the store's guarded-UPDATE style (`transitionMessageSQL`)
  - the messages index `(campaign_id, channel, state)`
- **River v0.51.2:** periodic jobs (`river.NewPeriodicJob`, `river.PeriodicInterval`, `Config.PeriodicJobs`). They run only on the elected leader, so one instance does the sweep. Verify the API in the module source.

**Scope (new files only, so this can run in parallel with T7a):**
- `internal/campaign/migrations/00003_delivery_events.sql`
- `internal/campaign/store/events.go`, plus tests: `ApplyDeliveryEvent` and `CompleteFinishedCampaigns`
- `internal/campaign/callbacks`: the HTTP handler and its metrics
- `internal/campaign/completer`: the River worker plus a constructor for its periodic job

**Out of scope:**
- Wiring into `cmd/app`. T6b does it; this task exports what that needs.
- The SSE hub (T8b).
- The reconciler for lost callbacks (T8c).
- Notifying on campaign status changes made by `TransitionCampaign` (T6c).
- Don't edit `domain`, `queue`, `store/store.go`, `store/campaign.go`, `store/message.go`, `docker-compose.yml` or `.env.example`. Report the env vars to add.

### Schema (00003)

```sql
CREATE TABLE delivery_events (
    event_id            text        PRIMARY KEY,          -- the provider's deterministic id
    message_id          uuid        NOT NULL,             -- no FK: an event for an unknown message is never stored
    channel             text        NOT NULL CHECK (channel IN ('sms','email')),
    status              text        NOT NULL CHECK (status IN ('delivered','undelivered')),
    provider_message_id text        NOT NULL,
    error_code          text,
    occurred_at         timestamptz NOT NULL,
    received_at         timestamptz NOT NULL,
    outcome             text        NOT NULL CHECK (outcome IN ('applied','stale'))
);
```

Add a Down migration.

### Store

```go
type DeliveryEvent struct {
    EventID, ProviderMessageID, ErrorCode string
    MessageID  uuid.UUID
    Channel    domain.Channel
    Status     domain.MessageState // StateDelivered or StateUndelivered
    OccurredAt time.Time
}
type ApplyResult string // "applied" | "duplicate" | "stale" | "ignored"
func (s *Store) ApplyDeliveryEvent(ctx context.Context, ev DeliveryEvent) (ApplyResult, error)
func (s *Store) CompleteFinishedCampaigns(ctx context.Context) ([]uuid.UUID, error)
```

`ApplyDeliveryEvent` runs in **one transaction**:
1. Move the message, **guarded** like `transitionMessageSQL`:
   - `WHERE id = $id AND channel = $channel AND state = ANY(AllowedFrom(status, ActorCallback))`
   - set `provider_message_id`, `error_code` (undelivered only), `finished_at = occurred_at` and `updated_at`
   - `RETURNING campaign_id`
2. If no row moved, tell the cases apart:
   - **The message doesn't exist, or its channel differs** → roll back and return `ignored`. Nothing is stored, because an authenticated event about a message we don't have can't be applied by retrying. Log it at warn level.
   - **The message exists but the guard refused** (already terminal) → keep going with outcome `stale`.
3. `INSERT … ON CONFLICT (event_id) DO NOTHING` with the outcome.
   - If the insert hit a conflict, the event is a **duplicate**: roll back the whole transaction, so a duplicate can't re-run step 1's effects, and return `duplicate`.
   - Order matters. Step 1 runs first so the outcome is known, but the rollback on conflict keeps "exactly once" true even under a concurrent duplicate. Prove it with the concurrency test.
4. If `applied`: `SELECT pg_notify('campaign_events', campaign_id::text)` in the same transaction.

`CompleteFinishedCampaigns` is one statement:
- `UPDATE campaigns SET status='completed', completed_at=now, version=version+1, updated_at=now WHERE status='sending' AND NOT EXISTS (a message of it in queued, sending or accepted) RETURNING id`
- plus `pg_notify` for each id, in the same transaction
- "now" comes from the store's injected clock

### Callback handler (`internal/campaign/callbacks`)

```go
type Applier interface { ApplyDeliveryEvent(ctx context.Context, ev store.DeliveryEvent) (store.ApplyResult, error) }
type Options struct {
    Applier   Applier
    Verifiers map[domain.Channel]signing.Verifier // per channel: that service's secret, plus a _NEXT for rotation
    Clock     clock.Clock
    Log       *slog.Logger
    Registerer prometheus.Registerer
}
func New(o Options) (*Handler, error)
func (h *Handler) Routes(mux *http.ServeMux) // POST /internal/delivery-events/{channel}
```

1. **Path channel:** `sms` or `email`. Anything else → 404.
2. **Body:** read the raw body, limited to 64 KiB (413 when larger).
3. **Signature:** verify `X-Signature` with that channel's verifier, **before** decoding.
   - Any failure → 401 problem `invalid_signature`, with the reason (missing, malformed, stale or mismatch) in a metric label only, never in the response.
4. **Decode** strictly into `contract.CallbackEvent` → 400 on failure. Then validate:
   - `event_id` 1..200 characters
   - `message_id` is a UUID
   - `channel` equals the path channel
   - `status` ∈ {delivered, undelivered}
   - `occurred_at` set, and at most 5 minutes in the future by the clock
   - `error_code` ≤ 100

   A failure → 422 `invalid_event` with field errors.
5. **Apply** → 200 `{"result": "<applied|duplicate|stale|ignored>"}`. A store error → 503 problem, so the provider retries.
6. **Metrics:**
   - `callbacks_total{channel,result}`: the results above plus `bad_signature`, `invalid` and `error`
   - `callback_apply_seconds{channel}`
7. **Logs:** never log the body. Log the event ID, message ID, channel, status and result.

### Completer (`internal/campaign/completer`)

```go
type CompleteArgs struct{}               // Kind "campaign.complete"
type Worker struct{ /* store, log, metrics */ }   // river.Worker[CompleteArgs]; calls CompleteFinishedCampaigns
func PeriodicJob(every time.Duration) *river.PeriodicJob // default 2s; RunOnStart; unique by period so runs never pile up
```

Metric: `campaigns_completed_total`.

### Acceptance

Use `pgtest`, a real store and handler tests through `httptest`, signing requests with the real `signing.Sign`. To prove notifications, open a dedicated pgx connection that runs `LISTEN campaign_events` and wait on `WaitForNotification` with a deadline. No sleeps.

| # | Behaviour |
|---|---|
| 1 | **Delivered, from `accepted`** → 200 `applied`. The message is `delivered`, `finished_at = occurred_at`, the provider ID is set, an event row is stored with outcome `applied`, and **one** notification carries the campaign ID. |
| 2 | **Undelivered with `error_code`** → applied, with the code stored. |
| 3 | **The callback beats the worker:** the message is `queued` or `sending` → applied (`delivered`). |
| 4 | **Same event twice** → the second answer is `duplicate`, the message is unchanged, and there is no second notification. |
| 5 | **Message already terminal** (`failed`, `skipped`) → `stale`, the state is unchanged, the event is stored as `stale`, and there is no notification. |
| 6 | **Unknown message, or a channel mismatch** with the message → `ignored`, and nothing is stored. |
| 7 | **Signature:** missing, malformed, stale (6 minutes old), wrong secret, or a body changed after signing → 401, and the store is never called. A `_NEXT` secret is accepted. |
| 8 | **Validation:** bad JSON → 400; unknown status, mismatched channel, a non-UUID `message_id`, an event ID that is too long, or `occurred_at` in the future → 422 with fields. Unknown path channel → 404. A 70 KiB body → 413. |
| 9 | **Store down** (a fake applier errors) → 503. |
| 10 | **Concurrency:** 50 goroutines post the same signed event → exactly one `applied` and 49 `duplicate`, one notification, and the message moved once (`updated_at` changed once). Also: `delivered` and `undelivered` events for one message raced 20 times → exactly one wins, and the other is `stale`. |
| 11 | **Completion:** a `sending` campaign whose messages are all terminal → `completed` with `completed_at`, plus one notification. One `accepted` message left → it stays `sending`. A campaign with zero messages in `sending` → `completed`. Re-running changes nothing, and `draft` and `approving` campaigns are never touched. |
| 12 | **Completer job:** `Work` calls the store and counts completions. `PeriodicJob` has the interval, `RunOnStart` and the unique-by-period option. One test with a real River client (worker role, short `PeriodicJobs` interval, leader election in a test DB) shows the sweep running without anyone inserting a job; wait on River's event subscription. |
| 13 | **Gates:** the full test command and `golangci-lint run ./...` green; `-count=5` on #10. |

**Constraints:**
- No new modules.
- No `time.Sleep` in tests.
- `-race`.
- Never log callback bodies or addresses.

**Report format:**
1. The files.
2. Red and green.
3. The final test command and lint.
4. The env vars to add.
5. Deviations.
6. Open questions.
