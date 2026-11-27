## Task T7a: The send worker (basic, no pacer yet)

**Goal:** a River worker sends one message per job, exactly once in effect:
- dedupe on the message's state
- re-check consent right before sending (micro-batched, fail closed)
- render from the stored variables
- call our SMS or email service with the message ID as the Idempotency-Key
- move the message forward, retrying transient failures with backoff and jitter

**Requirements:** S2 (never twice; retry strategy), A2 (consent re-checked at send time), F4 (queue → service), C1 (defence in depth), T1 (metrics).

**Context:**
- `docs/plan/backend-plan.md` §3.1, §3.2, §3.5 and §3.6. §3.3–3.4 (pacer, channel pause) are **T7b**: leave the seam described below, nothing more.
- **T6a:**
  - `domain`: states, `Actor`, `CanTransition`, `MessageID`
  - `store`: `GetMessage`, `GetCampaign`, `TransitionMessage`, which returns `changed=false` when the guard refuses and `ErrNotFound` for an unknown id
  - `queue`: `SendArgs`, queues `send_sms` and `send_email`
- **T4a:** `providerclient` (`Send` → `Result{ID, Replayed, AcceptedAt}`, plus the typed errors `*RateLimitedError{RetryAfter}`, `*RejectedError{Status, Code, Detail}` and `*UnavailableError`) and `contract.SendRequest`.
- **T3a:** `content.Parse`, `Template.Render` / `RenderedLen`, `DefaultVars`, `DefaultLimits`.
- **T1:** `platform/retry.Policy` (`FullJitter`, injectable `Rand`), `platform/clock`, `platform/logging` (`MaskPhone`, `MaskEmail`), metrics.
- **River v0.51.2.** Verify every name below in the module source before using it:
  - `river.WorkerDefaults[T]`, plus a worker's `NextRetry(job) time.Time` and `Timeout(job)` overrides
  - `river.JobSnooze(d)` (does not use up an attempt) and `river.JobCancel(err)`
  - `job.Attempt` / `job.MaxAttempts`

**Scope:**
- New package `internal/campaign/sender`: the worker, the consent batcher and the template cache.
- `internal/campaign/domain`: add the worker edge **`sending → skipped`**, test-first in the golden list. Why: a retry after a crash can find its message in `sending` with consent since revoked.
- `internal/campaign/queue/args.go`: `SendArgs.InsertOpts` gains `MaxAttempts: 6` (plan §3.5), test-first.
- `internal/platform/service`: `DB_MAX_CONNS` (see below).

**Out of scope:**
- The pacer and the channel pause (T7b).
- Wiring the worker into `cmd/app` (T6c does it after `crmclient` lands).
- `docker-compose.yml` and `.env.example`: **don't edit them**; report the env vars you'd add.
- Callbacks (T8).

### Contracts

```go
package sender

// Consumer-side interfaces. *store.Store, *providerclient.Client and *crmclient.Client (T5b, in progress) satisfy them.
type Store interface {
    GetMessage(ctx context.Context, id uuid.UUID) (domain.Message, error)
    GetCampaign(ctx context.Context, id uuid.UUID) (domain.Campaign, error)
    TransitionMessage(ctx context.Context, id uuid.UUID, to domain.MessageState, by domain.Actor, p domain.MessagePatch) (bool, error)
}
type Sender interface {
    Send(ctx context.Context, idempotencyKey string, req contract.SendRequest) (providerclient.Result, error)
}
type ConsentSource interface {
    ConsentedIDs(ctx context.Context, channel string, ids []uuid.UUID) ([]uuid.UUID, error)
}
// Pacer is the seam T7b fills. Wait blocks until the message may be sent, or says how long to snooze.
// T7a ships NoPacer, which always returns (0, nil).
type Pacer interface {
    Wait(ctx context.Context, ch domain.Channel) (snooze time.Duration, err error)
}

type Options struct {
    Store   Store
    Senders map[domain.Channel]Sender // both channels required
    Consent *ConsentBatcher
    Pacer   Pacer                     // nil = NoPacer
    Clock   clock.Clock
    Retry   retry.Policy              // default: Base 1s, ×2, Max 60s, FullJitter
    MaxTries int                      // provider calls per message across all jobs, default 30 (bounds endless 429s)
    Log     *slog.Logger
    Registerer prometheus.Registerer
}
func NewWorker(o Options) (*Worker, error) // implements river.Worker[queue.SendArgs]
```

### The job, in order

1. **Load** the message.
   - `ErrNotFound` → `river.JobCancel`, logged at error level.
   - **Dedupe:** if the state is `accepted` or terminal, return nil without sending (S2).
2. **Consent** via the batcher.
   - Not consented → `TransitionMessage(skipped)` from `queued` or `sending`, with `error_code=consent_revoked`, and return nil.
   - Batcher error (crm unreachable) → return the error, so River retries with backoff. Never send without a check (fail closed).
3. **Pacer** `Wait`. A snooze > 0 → `river.JobSnooze(snooze)`.
4. **Mark `sending`** with `IncrementAttempts`, from `queued` or `sending` (the same-state no-op is allowed).
   - `changed=false` → re-read. If the message has moved forward (a callback beat us), return nil.
   - If `Attempts` would exceed `MaxTries`, mark it `failed` with `rate_limited_exhausted` (or `too_many_tries`) and return nil.
5. **Render** from the campaign's templates and the message's `Vars`. Cache parsed templates per campaign ID; content is immutable after approval.
   - The cache is bounded (e.g. 256 campaigns), and a miss loads the campaign once even under concurrency.
   - Defence in depth (C1): a rendered SMS over 160 or a subject over 80 → `failed` with `too_long_after_render` and no send.
   - The request:
     - SMS: `{To, Body}`
     - email: `{To, Subject, Text}`
     - `Tags{"campaign_id"}` on both
6. **Send** with `idempotencyKey = message.ID.String()`.

### Outcomes

| Provider result | Message | Job |
|---|---|---|
| 202 (new or `Replayed`) | `sending → accepted`, provider message ID, `accepted_at` from the result. `changed=false` is fine (a callback got there first). | nil |
| `*RateLimitedError` | `sending → queued` | `JobSnooze(RetryAfter + jitter)`, floor 250 ms. A snooze uses up no River attempt; `MaxTries` bounds the loop. |
| `*RejectedError` (4xx) | `sending → failed`, `error_code` = the contract code (or `http_<status>`), detail truncated to 512 bytes | `JobCancel(err)` |
| `*UnavailableError`, timeout, other | `sending → queued` | return the error; River retries at `NextRetry` (the policy's delay for `job.Attempt`, from the injected clock) |
| …the same on the **last** attempt (`job.Attempt >= job.MaxAttempts`) | `sending → failed` with `provider_unavailable` | return the error (River discards it: our DLQ) |

**Known edge, document it in a code comment:**
- If an attempt's outcome was unknown (the ack was lost) and consent was revoked before the retry, the message ends up `skipped` (or `failed`) even though the provider may have accepted it. A late `delivered` callback is then ignored, because terminal states are immutable.
- Nobody is messaged twice, and the first send happened while consent was valid. Only the reported state can be off.
- T8's reconciler addresses this later.

### Consent batcher

```go
type BatchOptions struct {
    MaxBatch    int                                 // default 100 (crm's limit)
    Window      time.Duration                       // default 20ms
    CallTimeout time.Duration                       // default 3s, independent of any one waiter's ctx
    After       func(time.Duration) <-chan time.Time // default time.After; tests inject a channel they control
}
func NewConsentBatcher(src ConsentSource, o BatchOptions, log *slog.Logger, reg prometheus.Registerer) *ConsentBatcher
func (b *ConsentBatcher) Consented(ctx context.Context, ch domain.Channel, customerID uuid.UUID) (bool, error)
func (b *ConsentBatcher) Close() // flushes nothing new; pending waiters get ErrClosed; goroutines exit
```

- **Batching:** one batch per channel.
  - The first ID into an empty batch starts the window.
  - The batch flushes at `MaxBatch` distinct IDs, or when the window fires, whichever comes first.
  - A flush makes **one** `ConsentedIDs` call, and its answer (or its error) goes to every waiter.
- **Waiters:** a waiter whose ctx ends returns `ctx.Err()` at once, and the batch still goes ahead for the others. The same ID twice in one batch is sent once.

### `DB_MAX_CONNS`

- `service.Common` gains `DBMaxConns` from `DB_MAX_CONNS`: default 10, allowed 2..500, a bad value reported with the other config errors. `Start` uses it in place of the constant.
- Why: the app worker runs 50 + 50 send workers plus River's own connections, and a hard 10 starves them.

### Metrics (registered on the injected `Registerer`)

- `sender_jobs_total{channel,outcome}`, where `outcome` is one of `accepted`, `replayed`, `already_done`, `skipped_consent`, `rate_limited`, `rejected`, `unavailable`, `failed_final`, `too_long`, `snoozed_pacer`
- `sender_provider_seconds{channel,result}` (histogram)
- `consent_batch_size{channel}` (histogram)
- `consent_calls_total{channel,result}`

### Logging

One line per outcome, carrying `campaign_id`, `message_id`, `channel`, `attempt` and `job_attempt`. The address is **always masked**: `logging.MaskPhone` for SMS, `MaskEmail` for email.

### Acceptance

Unit-test the worker by calling `Work` directly with a hand-built `*river.Job[queue.SendArgs]` (set `Attempt` and `MaxAttempts`). Use the real store on `pgtest`, plus fake senders and a fake consent source that record every call. No sleeps; the clock and the retry randomness are injected.

| # | Behaviour |
|---|---|
| 1 | **Happy path, both channels:** queued → accepted. The provider was called once with key = message ID, the right rendered text (Elif, and the "Merhaba" fallback when `first_name` is empty) and `campaign_id`. Attempts = 1. |
| 2 | **Dedupe:** a message already `accepted`, `delivered`, `failed` or `skipped` → no provider call, nil. |
| 3 | **Consent revoked:** from `queued` and from `sending` (a crashed earlier attempt) → `skipped` / `consent_revoked`, with no provider call. |
| 4 | **crm down:** the batcher's source errors → the job returns an error, no provider call, and the message stays `queued`. |
| 5 | **Lost ack (S2):** the fake provider *accepts* on call 1 but returns `UnavailableError`. On the next attempt it returns `Replayed=true`. The message ends `accepted`; the provider recorded **one** acceptance for the key across both calls; attempts = 2. |
| 6 | **Crash recovery:** a message left in `sending` with attempts = 1 → the retried job sends with the same key and ends `accepted`. |
| 7 | **429:** → the message goes back to `queued`, and the job returns `JobSnooze` ≥ max(RetryAfter, 250 ms). `Retry-After: 0` still snoozes ≥ 250 ms. |
| 8 | **4xx:** `invalid_recipient` → `failed` with that code, the job is cancelled, and the provider is never called again. |
| 9 | **5xx:** → `queued` plus an error. `NextRetry` equals the policy delay for that attempt (with seeded randomness), and stays within the 60 s cap for attempts 1..6. On the **last** attempt → `failed` / `provider_unavailable`. |
| 10 | **`MaxTries`:** a message that has hit it is `failed` without a call. |
| 11 | **Callback wins the race:** the message is `delivered` before the worker's `accepted` write → no error, and it stays `delivered` (`changed=false` handled). |
| 12 | **Too long after render:** a 200-character name → `failed` / `too_long_after_render`, with no call. |
| 13 | **Batcher:** 250 concurrent `Consented` calls on one channel → 3 source calls (100, 100, 50 on the window), and each waiter gets its own answer. A source error goes to every waiter in that batch. A cancelled waiter returns `ctx.Err()` while the others still get answers. Duplicate IDs are sent once. Two channels are batched separately. `Close` releases waiters. Use `goleak`. |
| 14 | **Real River, end to end:** a River client working `send_sms` and `send_email` with this worker registered, 200 messages + `SendArgs` jobs inserted, a fake provider that returns 503 for 10% of first calls. Every message ends `accepted`, and every key was accepted once. Wait on River's event subscription, never on sleeps. |
| 15 | **`SendArgs`:** `InsertOpts().MaxAttempts == 6`. The domain golden list includes `sending → skipped` for the worker only. `DB_MAX_CONNS` is parsed, bounded and used by `Start`. |
| 16 | **Gates:** the full test command and `golangci-lint run ./...` are green; run `-count=5` on the batcher and on #14. |

**Constraints:**
- No new modules.
- No `time.Sleep` in tests.
- `-race`.
- Never log unmasked addresses (assert it on captured logs in #1 and #8).

**Report format:**
1. The files.
2. Red and green per package.
3. The final test command and lint.
4. The env vars to add to compose and `.env.example`.
5. Deviations.
6. Open questions.
