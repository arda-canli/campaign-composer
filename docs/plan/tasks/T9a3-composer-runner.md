## Task T9a-3: Compose runs: persistence, the lease and the streaming endpoint

**Goal:** turn `composer.Engine` into a service the browser calls.
- `POST /v1/campaigns/{id}/compose` holds a Postgres lease on the campaign, so there is one run per campaign at a time and a crashed process never strands it.
- It loads and replays the stored conversation byte for byte, or starts a fresh one when the fingerprint changed.
- It runs the engine on a context that outlives the request, streams the engine's events as SSE, and persists the outcome in one transaction: the appended turns, what is owed, the saved proposal, a run record, and the lease release.
- Manual draft edits are refused while a run holds the lease.

**Requirements:** F1, F2, F3 (refine), AI1, U7, D-015 (with its amendment).

**Context:**
- `docs/plan/composer-design.md` §1, §6, §7.
- **T9a-2** `composer.Engine`: `Run`, `RunInput`, `Owed`, `Result`, `Event` types, `Fingerprint`, `System`, `Tools`.
- **T9a-1** `llm.Message` (assistant `Raw` replayed verbatim).
- **T6a** store (`UpdateDraft`, `GetCampaign`, `InTx`).
- **T8a** `store.CampaignEventsChannel`.
- **T6b-1** `auth.UserFrom`.

**Scope:**
- migration `00007_composer.sql`; T6b-2 holds 00006
- new store file `internal/campaign/store/composer.go`, plus a **minimal** change to `UpdateDraft` (the lease guard)
- a new package `internal/composer/runner` (service + SSE handler)

**Additions after T9a-2 (2026-11-27):**
1. **A failed or canceled run appends nothing.** `Result.Appended` is empty and `Owed` is unchanged; that is engine behaviour. `FinishComposeRun` for such a run writes only the run record and releases the lease. The conversation and the draft are untouched.
2. **Promote T9a-2's `checkPlacement`** (in `internal/composer/helpers_test.go`) into `llm.CheckInvariants` as a fifth rule: a `role: system` message must follow a user message and be last or be followed by an assistant message. Add a test for it in `llm/invariants_test.go`. Then the runner's tests and T9b get it for free; T9a-2's test helper can then call `CheckInvariants` alone.

**Out of scope:**
- `cmd/app` wiring and config (T10)
- the Anthropic client (T9b)
- the demo LLM (T9a-4)
- the UI

### Schema (00007)

- **`campaigns` columns:**
  - `compose_run_id uuid`
  - `compose_lease_until timestamptz`
  - `compose_runs int NOT NULL DEFAULT 0`
- **`composer_conversations`:**
  - `campaign_id uuid PRIMARY KEY REFERENCES campaigns ON DELETE CASCADE`
  - `fingerprint text NOT NULL`
  - `last_day date NOT NULL`
  - `owed jsonb NOT NULL DEFAULT '[]'` (the `[]Owed` after the last run)
  - `last_proposal jsonb` (name, sms_body, email_subject, email_body as proposed; used to compute the marketer's edits)
  - `created_at`, `updated_at`
- **`composer_turns`:**
  - `campaign_id`, `seq int`, `PRIMARY KEY (campaign_id, seq)`
  - `role text CHECK IN ('user','assistant','system')`
  - `content jsonb NOT NULL`: the assistant's **raw content array exactly as returned**; for user/system, our blocks
  - `created_at`

  Note on `jsonb`: it re-serialises JSON, and **byte-for-byte replay matters** (preserved thinking). So store `content` as **`bytea` or `text`, never `jsonb`**. Verify with a test that a stored Raw comes back byte-identical, key order and whitespace included.
- **`composer_runs`:**
  - `id uuid PRIMARY KEY`, `campaign_id`, `kind text`, `end_state text`, `failure_code text`
  - `turns int`, `repairs int`
  - `input_tokens`, `output_tokens`, `cache_read_tokens`, `cache_write_tokens`
  - `started_at`, `finished_at`, `user_name text`
  - It is the run history and the cost record.

### Store (new file)

| Method | Behaviour |
|---|---|
| `AcquireComposeLease(ctx, id, runID uuid, until time.Time) error` | One guarded UPDATE: `status='draft' AND (compose_lease_until IS NULL OR compose_lease_until < now) AND compose_runs < 30`. Sets the run id and lease and increments `compose_runs`. A refusal is classified as `ErrNotFound`, `ErrConflict` (reason `composing` / `not_draft` / `run_limit`, via a typed `*LeaseError{Reason}` wrapping `ErrConflict`). |
| `RenewComposeLease(ctx, id, runID, until) (bool, error)` | Only while `compose_run_id = runID`. |
| `LoadConversation(ctx, id) (Conversation, bool, error)` | Fingerprint, `LastDay`, `Owed`, `LastProposal`, and `Messages` in seq order, Raw byte-identical. |
| `FinishComposeRun(ctx, FinishRun) error` | **One transaction:**<br>1. Upsert the conversation (fingerprint, last_day, owed, last_proposal).<br>2. Insert the appended turns (seq continuing).<br>3. **If proposed:** save the draft (normalised rule, description, audience from the fresh count, name, copy; `version+1`), **guarded by `compose_run_id = runID` and `status = 'draft'`**.<br>4. Insert `composer_runs`.<br>5. Clear the lease (`compose_run_id = NULL`, `compose_lease_until = NULL`) only if it is still ours.<br>6. `pg_notify(CampaignEventsChannel, id)`.<br>A lost lease (taken over after expiry) → `ErrConflict`, and nothing is written. |
| `ResetConversation(ctx, tx, id)` | Deletes turns + conversation; used when the fingerprint changed. |

**`UpdateDraft` change:** add `AND (compose_lease_until IS NULL OR compose_lease_until < now)` to its guard. A refusal caused by a live lease is `*LeaseError{Reason:"composing"}`, which T6b-2's handler already maps to 409 through `errors.Is(ErrConflict)`. Keep its existing behaviour and tests otherwise.

### Runner

```go
type Options struct {
    Engine     *composer.Engine
    Store      Store
    Clock      clock.Clock
    NewID      func() uuid.UUID
    MaxRuns    int           // 8 concurrent per process (semaphore)
    Lease      time.Duration // 45s, renewed every 15s while running
    WallClock  time.Duration // the engine's budget; the run's detached ctx gets this plus a margin
    Location   *time.Location // Europe/Istanbul, for "today"
    Model      string        // for the run record and the fingerprint check
    Log        *slog.Logger
    Registerer prometheus.Registerer
}
func New(o Options) (*Runner, error)
func (r *Runner) Handler() http.Handler // POST /v1/campaigns/{id}/compose (mounted behind auth.Require by T10)
const RoutePattern = "POST /v1/campaigns/{id}/compose"
```

**The request:** exactly one of `{"brief"}`, `{"message"}` or `{"answer"}`, with 1–1000 runes. Pre-stream errors:

| Situation | Answer |
|---|---|
| Malformed | 400 |
| Brief on a campaign that already has a conversation, or message/answer without one | 422 |
| Not found | 404 |
| Lease refused | 409 with the reason |
| Semaphore full | 503 + `Retry-After` |

**The flow:**
1. **Acquire the lease**, then load the conversation.
2. **Fingerprint differs** from `Engine.Fingerprint()`, so the model, prompt, effort or tools changed: reset it, then start a **fresh** conversation (`KindBrief`) whose brief text is the original brief plus:

   ```
   The current draft (made earlier, before a system update):
   …name, rule description, copy…
   The marketer now says: <text>
   ```

   Record the fingerprint.
3. **Build `RunInput`:**
   - `History`: the stored messages
   - `Owed`: the stored owed. Fill the `propose_campaign` `Fill` result with `{"status":"saved","draft_version":N,"audience":{"sms":…,"email":…}}` from the **current** campaign.
   - `Edits`: the diff of `last_proposal` vs the current draft fields
   - `Today` / `LastToday` in `Location`
   - `Brief`: the stored brief
   - `CustomerCount` and catalog: from the caller-supplied function (`Options.Catalog func(ctx) (segment.Catalog, int, error)`, with a 5-minute cache)
4. **Start the stream:**
   - SSE headers: `text/event-stream`, `Cache-Control: no-store`, `X-Accel-Buffering: no`.
   - Send `event: run` / `data: {"run_id": …}`.
5. **Run the engine in a goroutine** on `context.WithoutCancel(reqCtx)` with a timeout (`WallClock` + 10 s), renewing the lease every 15 s.
   - Events go through a buffered channel to the stream writer.
   - A client disconnect stops **only the writing**. The run continues and persists, and the UI recovers by polling `GET /v1/campaigns/{id}`.
   - Every write extends the write deadline. A keep-alive comment goes out every 15 s.
6. **On `Result`:** `FinishComposeRun` (the proposal is saved there), **then** forward the final events to the stream. The `proposal` event carries the saved `version`, so the UI can PATCH and approve without a re-read. Close the stream.
7. **Shutdown:** in-flight runs get a cancel after a grace period (`Close(ctx)` waits for them), and they persist `canceled`.

**Metrics:**
- `composer_runner_active` (gauge)
- `composer_runner_rejected_total{reason}`
- `composer_runner_lease_lost_total`

Logs carry campaign ID, run ID and end state only.

### Acceptance

Use `pgtest` + the real store, a real `composer.Engine` over an `llm.Script`, a fake crm, `httptest.Server` (never `ResponseRecorder`), an injected clock and IDs, and no sleeps. **Show assertion-level red for each row**, and **assert `llm.CheckInvariants` over all requests across runs** where conversations continue.

| # | Behaviour |
|---|---|
| 1 | **Brief run:** the stream holds `run`, then the engine's events, then `done`. Afterwards the conversation and turns are stored (the assistant Raw is **byte-identical** when reloaded, including a thinking block with a signature and odd whitespace), the draft is saved with the normalised rule, audience and copy (version+1), the run record holds the usage, the lease is cleared, and one notification is sent. |
| 2 | **Refine run** (`message`) after a manual PATCH between runs: the owed propose result is filled with the current version and audience, and the edits diff is sent. `CheckInvariants` passes over both runs' requests. |
| 3 | **Question then answer:** the first run ends `question` (owed stored). The answer run puts the answer as user text after the owed results (per the engine), and ends `proposed`. |
| 4 | **Lease:** a second compose while one runs → 409 `composing`. A PATCH during a run → 409 (through `UpdateDraft`). After the lease expires (fake clock), a new run can take it, and the old run's finish fails with lease-lost: nothing written, metric incremented. 31st run → 409 `run_limit`. Not draft → 409 `not_draft`. |
| 5 | **Disconnect:** the client closes mid-stream → the run still finishes and persists, and the lease is released. |
| 6 | **Fingerprint change:** a stored conversation with an old fingerprint → reset, and a fresh conversation seeded with the current draft text. The old turns are never replayed (assert the first request has no old Raw). |
| 7 | **Errors before the stream:** malformed, kind/state mismatch, 404, semaphore full (`MaxRuns`=1 + a hanging `Script` step) → 503 with `Retry-After`. |
| 8 | **Failure end:** a script that ends `failed` → the run is persisted with the failure code, no draft change, the lease cleared, and the `error` + `done` events are sent. |
| 9 | **Shutdown:** `Close` cancels a hanging run after the grace period. It persists `canceled` and leaks no goroutines (`goleak`). |
| 10 | **Storage:** `content` isn't `jsonb`, and Raw round-trips byte for byte (unit test on the store). The migration's Down works (pattern from the other migration tests). |
| 11 | **Gates:** the full test command and lint green. |

**Constraints:**
- No new modules.
- `-race`.
- No `time.Sleep`.
- Never log the brief, the copy or customer data.

**Report:**
1. The files.
2. Red and green per row.
3. The final commands.
4. Deviations.
5. Open questions.
