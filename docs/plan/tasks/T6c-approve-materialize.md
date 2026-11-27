## Task T6c: Approve a campaign and materialise its messages

**Goal:**
- **Approving a draft** re-validates it against the *current* audience and moves it to `approving`.
- **A chain of short River jobs** then turns the audience into message rows plus send jobs, one page of 1,000 recipients per transaction. Sending starts as soon as the first page commits.

**Requirements:** F3 (approve), F4 (queue), C1 (limits after personalisation), C2, A2 (consented recipients only), S2 (idempotent identity), AI1.

**Context:**
- `docs/plan/backend-plan.md` §3.1, §3.7 (approval and materialisation) and §3.5.
- **T6a:** `domain` (statuses, `MessageID`), `store` (`InTx`, `TransitionCampaign`, `InsertMessages`), `queue` (`MaterializeArgs`, `SendArgs`, the client).
- **T3a:** `content.Validate`, `Parse`, `RenderedLen`, `DefaultVars`, `DefaultLimits`.
- **T5b:** `crmclient` (`Count`, `Export`, typed errors).
- **River v0.51.2:**
  - `InsertTx` and `InsertManyFastTx`
  - `JobCancel`
  - a worker can override `Timeout(job)` and `NextRetry(job)`
  - `RescueStuckJobsAfter ≥ JobTimeout`

**Scope:**
- `internal/campaign/approval`: the service and the materialise worker.
- Register the worker in `cmd/app`'s worker role. Config: `CRM_URL`, `CRM_API_TOKEN`.
- Extend `MaterializeArgs` (T6a) as below. That is a contract change, owned by this task.

**Out of scope:** HTTP handlers (T6b), the send worker (T7a), callbacks (T8).

### Additions after T6a (2026-11-26; these override anything below that disagrees)

1. **A new campaign edge, `approving → completed`** in `domain` (`CampaignStatus.CanBecome`). It is for a campaign that ends up with nothing to send. Add it test-first to the golden list in `domain_test.go`. No other edge changes.
2. **Two store methods** (T6a didn't have them):
   - `GetCampaignForUpdate(ctx, tx pgx.Tx, id uuid.UUID) (domain.Campaign, error)` does `SELECT … FOR UPDATE` and returns `ErrNotFound` for an unknown id.
   - `MergeMaterializeCursor(ctx, tx pgx.Tx, id uuid.UUID, patch json.RawMessage) error` does `materialize_cursor = materialize_cursor || $patch`. It is guarded by `status = 'approving'` (a refusal is `ErrConflict`) and **does not bump `version`**, which belongs to draft editing.
3. **Insert jobs through a consumer-side interface**, not the worker client:
   ```go
   type Inserter interface { // satisfied by *river.Client[pgx.Tx]; verify the signatures in River v0.51.2's source
       InsertTx(ctx context.Context, tx pgx.Tx, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error)
       InsertManyFastTx(ctx context.Context, tx pgx.Tx, params []river.InsertManyParams) (int, error)
   }
   ```
   - Why: a River client with `Workers` set refuses to insert a kind that has no registered worker (`UnknownJobKindError`), and `message.send` may not be registered when this lands.
   - In `cmd/app`, wire `Approve` and the materialise worker to an **insert-only** client (`queue.RoleAPI`, no `Workers`) built on the same pool. The worker-role client only *works* the materialise jobs.
4. **`MaterializeArgs.InsertOpts`:** keep `UniqueOpts{ByArgs: true}`, add `MaxAttempts: 12`, and leave `Queue` as default.
   - River's default unique states include `completed`, so an identical page job is dropped for about a day. That is what we want for idempotency, and it's harmless because `After` differs per page.
5. **Zero-send completion:** when every enabled channel is done and the campaign has **no message that isn't terminal** (zero rows, or every row failed the render guard), transition `approving → completed` with `completed_at`. Otherwise `approving → sending`.
6. **Tests:** build a River client in the test that works **only the default queue**, with the materialise worker registered. Send jobs then stay `available` in `river_job`, and you count them there by kind and queue. Don't use `queue.NewClient`'s worker role in these tests; it also works the send queues.
7. **`SendArgs.MaxAttempts` belongs to T7a,** which runs alongside this task. Don't change `SendArgs`.
8. **`cmd/app` wiring belongs to this task.** In the worker role, register both the materialise worker (this task) and T7a's `sender.Worker` (`internal/campaign/sender`). Build:
   - one `crmclient` (T5b), used for `Export`, `Count` and the consent batcher's `ConsentedIDs`
   - two `providerclient`s (`SMS_SERVICE_URL`/`SMS_SERVICE_TOKEN`, `EMAIL_SERVICE_URL`/`EMAIL_SERVICE_TOKEN`)
   - one `ConsentBatcher`, closed on shutdown after River stops

   Config errors are listed together, as in the other mains.

   **The worker role is finished here.**
   - `queue.Options` gains:
     - `PeriodicJobs []*river.PeriodicJob`
     - `CompletedJobRetention time.Duration` (River's `CompletedJobRetentionPeriod`; default 1 min, because the 2 s periodic sweep would otherwise leave about 43k rows a day)
   - The worker registers `completer.NewWorker` and `completer.PeriodicJob(COMPLETER_INTERVAL)` (T8a; default `completer.DefaultInterval`).
   - `docker-compose.yml`: the worker gets `DB_MAX_CONNS: 150` (T7a) and the SMS/email service URLs and tokens. Postgres gets `command: ["postgres", "-c", "max_connections=300"]`, so the sum of the pools fits. `.env.example` documents the new variables.
   - Shutdown order: stop River (drain, then cancel), then `ConsentBatcher.Close()`, then the pool.
9. **`TransitionCampaign` notifies:** in the same transaction, `SELECT pg_notify('campaign_events', id::text)` on every successful status change. The live dashboard (T8b) wakes on it.
   - Test it with a `LISTEN` connection: one notification per transition, none on a refused one.
   - T8a's store methods already notify for callbacks and completion. Use the same channel name (export the constant from `store`, e.g. `store.CampaignEventsChannel`, if T8a hasn't already).

### Approve

```go
type CRM interface { // consumer-side; satisfied by *crmclient.Client
    Count(ctx context.Context, r segment.Rule) (crmclient.Count, error)
    Export(ctx context.Context, r segment.Rule, channel string, after *uuid.UUID, limit int) ([]crmclient.Recipient, *uuid.UUID, error)
}
type Service struct{ /* store, river client, crm, clock, log */ }
func (s *Service) Approve(ctx context.Context, id uuid.UUID, approver string, version int) (domain.Campaign, error)
// Errors: store.ErrNotFound; store.ErrConflict (not draft, or stale version);
// *ValidationError{Content []content.Issue; Rule []segment.FieldError; Reason string};
// *DependencyError{Err} (crm unavailable). The handler layer maps these to 404/409/422/503.
```

1. Load the campaign.
   - It must be `draft`, and `version` must match.
   - It must have a rule and content for **at least one** channel. A channel is enabled when its content is present: SMS needs `sms_body`; email needs `email_subject` and `email_body`.
2. Call `crm.Count(rule)` with fresh numbers.
   - A `crmclient.InvalidRuleError` becomes a `ValidationError.Rule`.
   - An unavailable crm becomes a `DependencyError`.
   - An audience of zero on every enabled channel is a `ValidationError` with the reason "audience is empty".
3. Validate the content with `content.Validate` using worst-case `MaxLens{"first_name": max(sms, email)}` from that count. That is conservative across the two channels, and acceptable. Any issue becomes a `ValidationError.Content`. This is C1 after personalisation: if the longest real name fits, every recipient fits.
4. Write, in **one transaction**:
   - `SELECT … FOR UPDATE` the campaign.
   - Transition `draft → approving`, setting `approved_by`, `approved_at`, `audience` (the fresh count) and `version + 1`.
   - `InsertTx` **one `MaterializeArgs` per enabled channel**, page 1.
   - Commit.
   - A concurrent second `Approve` gets `ErrConflict`.

### Materialise: a chain of one-page jobs

```go
type MaterializeArgs struct {               // replaces T6a's version
    CampaignID uuid.UUID      `json:"campaign_id"`
    Channel    domain.Channel `json:"channel"`
    After      *uuid.UUID     `json:"after,omitempty"` // keyset cursor into crm's export; nil = first page
}   // Kind "campaign.materialize"; unique by args (all three fields)
```

`Work` handles one page:
1. Load the campaign.
   - If it's not `approving`, return nil. That makes the job idempotent after completion or failure.
2. `crm.Export(rule, channel, After, 1000)` returns `page` and `next`.
   - An unavailable crm → return the error, and River retries with backoff (override `NextRetry`: 1 s ×2, cap 60 s, jitter; `MaxAttempts` 12).
   - An invalid rule → mark the campaign `failed` with `failure_reason` and return `river.JobCancel`.
3. In **one transaction**:
   - Build messages:
     - `id = domain.MessageID(campaign, customer, channel)`
     - `vars = {"first_name": …}`
     - `address`
     - `language`
     - `state = queued`
   - Render each one (`content.Parse` once per page, then `RenderedLen`).
     - A recipient whose rendered SMS is over 160, or whose subject is over 80, is inserted as `failed`, with `error_code = too_long_after_render` and `finished_at` set. That can happen if a name changed since approval; it is never sent.
   - `InsertMessages` returns the IDs actually inserted.
   - `InsertManyFastTx` a `SendArgs` for each inserted `queued` ID (queue by channel).
   - If `next != nil`: `InsertTx` the next page job, `MaterializeArgs{…, After: next}`. Otherwise mark this channel done in `materialize_cursor` (`{"<channel>": {"done": true}}`).
   - When marking a channel done, if **every enabled channel** is done, transition `approving → sending` with `materialized_at = now`. If the campaign has zero messages in total, go straight to `completed` with `completed_at`.
   - Lock the campaign row (`FOR UPDATE`) in this step, so two channels finishing at the same moment can't both miss the "all done" condition.
   - Commit.

Each job does a single page, so no job runs long. River's rescue and timeouts stay simple (JobTimeout 45 s), and a crash costs at most one page, which is retried idempotently.

### Acceptance

Use a fake CRM implementing the interface, plus `pgtest` and a real River client in the worker role. Use `rivertest` helpers or run the client and wait on completion through River's event subscription. No sleeps.

| # | Behaviour |
|---|---|
| 1 | **Approve happy path:** the campaign becomes `approving`, and there is one materialise job per enabled channel. The approver, time, audience snapshot and version bump are stored. |
| 2 | **Approve errors:** an unknown ID, a non-draft, a stale version, no content, and an empty audience each produce the right error. A content issue (a 161-character SMS for the longest name) gives `ValidationError.Content` with `too_long_worst_case`. crm unavailable gives `DependencyError`. In every error case nothing is written (the campaign is still `draft` and there are no jobs). |
| 3 | **Concurrent approvals:** 5 goroutines approve the same draft; exactly one succeeds and the others get `ErrConflict`. Exactly one set of jobs exists. |
| 4 | **Materialise end to end:** 2,500 SMS recipients and 2,000 email recipients from the fake CRM give 3 + 2 page jobs. 4,500 message rows, each exactly once, with the right IDs (spot-check `MessageID`). 4,500 `SendArgs` jobs on the right queues. The campaign ends `sending` with `materialized_at` set. |
| 5 | **Idempotency:** running any page job a second time (insert the same args with uniqueness bypassed, or call `Work` directly) inserts no new messages and no new send jobs. Running the whole chain twice changes nothing. |
| 6 | **Render guard:** a recipient with a 40-character first name makes the SMS 170 characters, so the row is `failed / too_long_after_render` with no send job. The others are queued. |
| 7 | **Failures:** crm unavailable on page 2 → the job errors and the retry resumes at page 2 (the fake CRM returns OK on the second call); totals are still exact. An invalid rule → the campaign is `failed` with a reason and the job is cancelled. |
| 8 | **Zero audience at materialise time** (people opted out since approval): the campaign goes straight to `completed`. |
| 9 | **Two channels finishing together:** run the last SMS page and the last email page concurrently many times (`-count=20` in a loop test); the campaign always ends `sending`, exactly once. |
| 10 | **Gates:** `make test` and `make lint` green. |

**Constraints:**
- Libraries: nothing new.
- The clock is injected.
- Addresses are never logged unmasked.
- No `time.Sleep` in tests.

**Report format:**
1. The files.
2. Red and green.
3. The final `make test` and `make lint`.
4. Deviations.
5. Open questions.
