# Backend plan

Status: 2026-11-25, revised after the Fable advisor's review (pacer edges, mock lifecycle moved off River, crash semantics, async approval, task re-cut, load-test evidence). It builds on the approved architecture (D-005…D-013) and `docs/architecture/architecture.html`. Requirement IDs refer to `rules.md` §1.

The readers care most about **how the send service works under load**. So the send path (queue → worker → provider services → callbacks) gets the deepest design, the most tests, and a load and stress campaign at the end (T12).

---

## 1. Layout

One Go module: `github.com/arda-canli/campaign-composer`. The path changes in one `sed` if the repo name differs.

```
cmd/
  app/        APP_ROLE=api|worker|all
  provider/   PROVIDER_CHANNEL=sms|email · PROVIDER_MODE=mock|prod
  crm/        crm serve | crm seed
internal/
  platform/   config, logging (+PII masking), httpx (server, middleware, JSON, problem errors),
              metrics, health, postgres (pool, migrations, pgtest), clock, retry
  signing/    HMAC-SHA256 callback signatures (shared by provider and app)
  segment/    rule DSL types + validation (shared by app and crm)          A1
  content/    variables, rendering, limits, GSM-7/UCS-2 counter          C1 C2
  crm/        crm service: store (DSL → parameterized SQL), API, seed     A1 A2 RS2
  crmclient/  typed client used by the app
  provider/   provider service: API, idempotency, mock driver, prod drivers, callbacks   RS3 U5
  providerclient/ typed client used by the worker
  campaign/   domain, state machine, store, approve + enqueue, API, live events   F1 F3 F4 F5
  sender/     River workers: pacer, channel pause, consent batcher, retry policy   S1 S2 A2
  composer/   LLM interface, Anthropic impl, scripted mock, tools, loop, validation/repair   AI1 AI2 F1 F2
migrations live next to their owner: internal/{campaign,crm,provider}/migrations/*.sql (embedded)
deploy/postgres/   init script: databases campaign, crm, messaging + one role each
loadtest/          k6 scripts + Go end-to-end harness
web/               Vue app (after Gate A)
```

---

## 2. Conventions every task follows

- **Testable mains:** `func run(ctx, args, getenv, stdout) error`, so every binary can start inside a test.
- **Config:** environment variables only, through `platform/config`, which collects every problem with `errors.Join`. Secrets use a type that redacts itself in logs.
- **HTTP:**
  - Routing uses stdlib `ServeMux` patterns.
  - Middleware order: request ID → recover → access log → metrics → body limit → auth.
  - JSON decoding is strict: unknown fields are rejected and only one object is allowed.
  - Errors are RFC 9457 `application/problem+json` with field errors.
- **Logs:** slog JSON. `request_id`, `campaign_id` and `message_id` are carried in the context. Phones and emails are always masked. Bodies are never logged.
- **Metrics:** Prometheus. Every service exposes HTTP RED metrics plus domain counters and histograms (§4).
- **Health:** `/healthz` reports liveness. `/readyz` checks dependencies with a timeout and returns 503 if any fail.
- **Tests:**
  - Integration tests use a fresh database per test, created from `TEST_DATABASE_URL`.
  - They skip without it, except under `REQUIRE_DB=1`, which `make test` sets.
  - Time, randomness and IDs are injected.
  - No `time.Sleep` in tests, and always `-race`.

---

## 3. Key designs

### 3.1 Message identity and exactly-once effect (S2)

- **Message ID.** `message_id = uuid5(NS, campaign_id | customer_id | channel)`, which is also the Idempotency-Key.
- **Approve** (details in §3.7). Each page of recipients goes in one transaction: the message rows (PK = message_id, `ON CONFLICT DO NOTHING`), plus River jobs only for the rows actually inserted. Re-running a page, or approving twice, inserts nothing new.
- **Worker.** Before calling the service, the worker sets the message to `sending`. If the message is already past that state, the job completes without sending.
- **Lost acknowledgements.** A crash or timeout after the provider accepted leads to a retry with the same key, and the provider replays its original 202. The mock injects exactly this "ack lost" fault (it accepts, then answers 503 or stalls) so the path is tested.

### 3.2 States (forward-only)

**Campaign states:** `draft → approving → sending → completed`. `approving → failed` happens only if materialisation can't finish. `approving → completed` covers a campaign that ends up with nothing to send (T6c). A leader-only sweep completes a `sending` campaign once none of its messages can change (T8a).

**Message states:**

- Normal path: `queued → sending → accepted → delivered | undelivered`.
- Other terminal states:
  - `failed` (4xx, or the last attempt)
  - `skipped` (consent revoked at send time, A2)
- The worker is the only one that may move `sending → queued` (retry or pause). It may also move `sending → skipped`: a retry after a crash finds its message in `sending`, and consent may have been revoked since (T7a).
- Callbacks and late responses only move a message forward, ranked as: queued < sending < accepted < terminal.

### 3.3 Pacing (S1): global, per channel, in Postgres

A per-process token bucket can't hold "100/s per channel" once two workers run. The pacer is a GCRA reservation on one row per channel. The table uses a low `fillfactor` so updates stay HOT. One statement always returns a result:

```sql
WITH now AS (SELECT clock_timestamp() AS t),
upd AS (
  UPDATE channel_throttle c
     SET next_slot = GREATEST(c.next_slot, c.paused_until, now.t) + $interval      -- 10 ms at 100/s
    FROM now
   WHERE c.channel = $1
     AND GREATEST(c.next_slot, c.paused_until, now.t) < now.t + $horizon
  RETURNING c.next_slot - $interval AS slot)
SELECT (SELECT slot FROM upd) AS slot,            -- NULL = not granted
       c.paused_until, c.next_slot, now.t AS db_now
  FROM channel_throttle c, now WHERE c.channel = $1;
```

- **Waiting.** The worker sleeps `slot − db_now` as a *duration* and never compares against its own clock, so host clock skew can't matter.
- **Not granted** (the horizon is full, or the channel is paused): the job **snoozes** until `max(paused_until, next_slot − horizon)` plus a little jitter, so a pause ending doesn't release a herd. Snoozing doesn't use up an attempt.
- **Order inside a job:**
  1. Dedupe check.
  2. Consent check.
  3. Tries cap and render (C1 defence in depth). Everything that can decide not to send comes before the pacer, so skipped, failed and too-long messages never burn rate (as built in T7a).
  4. Acquire a slot.
  5. Sleep.
  6. **Re-read `paused_until`** (a primary-key read). Slots reserved before a 429 must not fire into a paused provider.
  7. Mark `sending` (attempt counted), then send.
- **Sizing.** `MaxWorkers` per channel queue ≈ rate × (horizon + typical job time). Then a fetched job nearly always gets a slot, and surplus fetches don't turn into snooze churn (a snooze is two River writes plus a refetch).
- `Acquire(ctx, channel, n)` can reserve several slots in one call if the single hot row becomes the bottleneck under stress (measured in T12).

### 3.4 Channel pause on 429

- A 429 with `Retry-After: s` sets `paused_until = GREATEST(paused_until, clock_timestamp() + s)`, moves the message `sending → queued`, and snoozes the job until then, with jitter.
- Every other worker sees the pause through the pacer, or through the re-read before sending, and snoozes as well. Jobs don't retry one by one.
- When the pause ends, `next_slot` resumes from `paused_until`, so there's no burst.

### 3.5 Retries and crash semantics

| Outcome | What happens |
|---|---|
| 5xx, timeout, network error | Retry with exponential backoff and full jitter (base 1 s, ×2, cap 60 s, seeded random), up to `MaxAttempts` (default 6) |
| 4xx other than 429 | Cancel the job; the message becomes `failed`, with the provider's code |
| Last attempt fails | Mark the message `failed` and let River discard the job (the DLQ, visible in metrics) |

- **A retried job that finds its message in `sending` proceeds.** The Idempotency-Key is the guard, so a crashed attempt never stalls until rescue. Only `accepted` or a terminal state completes the job without sending.
- **Timeouts.** `JobTimeout` must be longer than horizon + consent wait + provider timeout. River requires `RescueStuckJobsAfter ≥ JobTimeout`; verify this against the pinned version. Both are set so a crashed worker's jobs come back in about a minute, well below River's 1 h default.

### 3.6 Consent re-check (A2): micro-batched

- The worker's `ConsentChecker` collects the recipient IDs of jobs running at the same time, for up to 100 IDs or 20 ms. It makes one `POST /v1/consents/check` call to crm and answers every waiting job.
- No consent means the message is `skipped`.
- If crm is unreachable, the job retries. We never send without a check (fail closed).

### 3.7 Approval, rendering and C1 after personalization

- **Composing.** The audience count returns `max_first_name_len`, the true maximum over the current audience. A proposal is checked against the worst case: literal text plus the longest real name or the fallback.
- **Approving** first re-runs that worst-case check with fresh numbers. If the longest name fits, every recipient fits. Then, in one transaction, it flips the campaign `draft → approving` (`SELECT … FOR UPDATE`, rolled back if the row isn't `draft`) and inserts one River `materialize` job.
- **The `materialize` jobs:** a chain, one River job per page, where each page job enqueues the next in its own transaction (T6c). No job runs long, so timeouts and rescue stay simple.
  - Pages through crm's export (1,000 recipients a page).
  - For each page, in **one transaction**, it inserts the message rows (`ON CONFLICT DO NOTHING`) and the send jobs for the rows actually inserted.
  - It's resumable and idempotent, so a crash just re-runs it.
  - A recipient whose name changed since the check and now renders too long becomes `failed` (`too_long_after_render`) on its own.
  - When the last page is done the campaign becomes `sending`. Sending starts while later pages are still loading.
- **Rendering.** Only the variables (`first_name`) and the address are stored on the message row. The worker renders from those, so what is sent is what was validated.

### 3.8 Provider service (mock mode)

- **`POST /v1/messages`:**
  1. Check auth.
  2. Validate (E.164 / email, limits).
  3. Fault injection (seeded): latency, 429 + `Retry-After`, 503, ack-lost.
  4. Insert the message with `(channel, idempotency_key)` unique.
     - A repeated key returns the stored 202.
     - The same key with a different body gets `422 idempotency_key_reused`.
  5. Answer 202.
- **Limit.** The mock enforces its own real limit with a token bucket (default 120/s; a load test can set it *below* the pacer to force real 429s). That bucket is where most 429s come from, as with real providers. Random 429s stay at 0.2% or less, with a short `Retry-After`.
- **Magic recipients** that always fail in a known way (invalid number, undeliverable, bounce).
- **Lifecycle.** This runs in-process, *not* on River, so the mock doesn't double the write load of the system under test:
  - The status lives in `messaging`.
  - An in-process timer advances each message (accepted → sent → delivered or undelivered) after a realistic delay.
  - A **sweep** at startup and periodically advances any message stuck in a non-terminal state for longer than X. That is what recovers from `docker kill provider`, and prod-mode Resend polling (D-011) is the same sweep.
- **Callbacks** go through one **outbox table** written in the same transaction as each status change.
  - A dispatcher polls it in batches (`FOR UPDATE SKIP LOCKED`), signs each event, posts it to the app, and retries up to 3 times with backoff before marking it dead.
- **Counters for the load tests.** The mock counts simulated deliveries per recipient and records replays by cause (idempotent replay, ack-lost), so "zero duplicates" is measured at the recipient, not inferred from a unique index.
- **`GET /v1/messages/{id}`** shows status, for debugging and for the dashboard preview.

### 3.9 Callback intake and live status (F5, T1)

`POST /internal/delivery-events/{channel}` handles each callback in one transaction:
1. Verify the HMAC and the 5-minute window.
2. `INSERT event ON CONFLICT (event_id) DO NOTHING`.
3. Move the state forward only.
4. `pg_notify('campaign_events', campaign_id)`.

For the dashboard:
- One `LISTEN` connection per api process fans out to SSE subscribers.
- Status pushes are debounced to at most 4 a second per campaign. The count query runs **once per campaign per tick**, shared by every SSE client watching it.
- The pushed counts come from an indexed `GROUP BY state` query rather than counter rows, so there are no hot rows.
- Under heavy updates the index-only scan degrades (the visibility map lags). A trigger-maintained counter table is the fallback; T12 measures both.

### 3.10 crm and the segment DSL (A1, A2, RS2)

**Seed:**
- Deterministic (seeded): 5,000 customers by default, with a flag for 100k in load tests.
- Turkish names, cities weighted toward İstanbul.
- `cart_add` and `purchase` events over the last 90 days, relative to the seeding time.
- Consent per channel.
- Emails on `example.com`, and phones in a fictional +90 range.

**DSL.** Strict tool schemas can't be recursive and can't express min/max (claude-api skill: structured-output limits). So a rule is a **flat AND-list** of up to 10 typed conditions, and every bound is checked in Go:

```json
{"conditions": [
  {"type": "attribute", "field": "city", "op": "in", "values": ["İstanbul"]},
  {"type": "event", "event": "cart_add", "op": "occurred_within_days", "days": 30},
  {"type": "event", "event": "purchase", "op": "not_occurred_within_days", "days": 30}
]}
```

- Every condition is a **typed variant** (`anyOf`). Its fields, events and ops are `enum`s generated from the allow-list catalog, so Claude can't invent a field, and no shape needs null filler.
- The same catalog feeds Claude's schema tool and the Go validator.
- Go validates the *full* schema and every bound regardless, because `eager_input_streaming` gives up the API-side guarantee.
- Known values are normalised with Turkish-aware case folding, so "istanbul" and "Istanbul" both become "İstanbul".
- **OR can't be expressed**, except as an `in` list on one field. This is documented for the marketer and in Claude's tool description.
- crm compiles a rule to SQL with `$n` parameters only, and always adds the channel-consent filter itself.

**API** (bearer auth):

| Endpoint | Purpose |
|---|---|
| `GET /v1/audience/schema` | The field catalog |
| `POST /v1/audience/count` | Total, per-channel consented, `max_first_name_len` |
| `POST /v1/audience/sample` | ≤10 customers, PII masked, for Claude |
| `GET /v1/customers?query=` | Find a customer, masked |
| `POST /v1/audience/export` | Keyset-paged recipients for one channel, ≤1000 a page |
| `POST /v1/consents/check` | ≤100 IDs |
| `PATCH /v1/customers/{id}/consents` | Opt-out, used to demo A2 |

### 3.11 Composer (AI1, AI2, F1, F2)

- **LLM interface** with two implementations: Anthropic (via the official Go SDK) and a scripted mock (tests, and the no-key demo per D-010).
- **Tools:**
  - `get_audience_schema`
  - `count_audience`
  - `sample_audience`
  - `find_customer`
  - `propose_campaign` (strict, with `eager_input_streaming`)
- **Loop limits:** 8 iterations, a 90 s timeout, and a token budget.
- **Validation and repair:** the final proposal goes through the DSL, C1 and C2 checks. Failures go back as `is_error` tool results for up to 2 repairs, then a clear error.
- **Stop reasons:** every one is handled (`end_turn` without a proposal triggers a nudge, then an error).
- **Streaming:** steps and partial copy go to the UI over SSE, and the final proposal is validated.
- **Chat:** follow-ups ("make the SMS shorter") reuse the same loop, with the conversation stored on the campaign.

---

## 4. Metrics (first cut)

- **HTTP:** `http_requests_total{service,route,code}`, `http_request_duration_seconds{service,route}`.
- **Sender:**
  - `sender_messages_total{channel,result}`
  - `sender_provider_latency_seconds{channel}`
  - `sender_pacer_wait_seconds{channel}`
  - `sender_channel_paused_total{channel}`
  - `sender_retries_total{channel,reason}`
  - `sender_consent_batch_size`
- **Queue:** `queue_jobs{queue,state}` (polled).
- **Provider:**
  - `provider_requests_total{channel,mode,code}`
  - `provider_faults_injected_total{channel,kind}`
  - `provider_idempotent_replays_total`
  - `provider_callbacks_total{result}`
- **Callbacks in:** `callbacks_received_total{channel,result}` (`applied | duplicate | stale | bad_signature`).
- **LLM:** `llm_requests_total{model,stop_reason}`, `llm_tokens_total{kind}`, `composer_iterations`, `composer_repairs_total`.

---

## 5. Tasks

Each task gets a full spec when it is dispatched (rules §4).

**Order.** Thin slices first, so the whole path (compose → approve → send → callback → live status) runs end to end under Docker at T10. The depth work (pacer, faults, the real Claude, prod drivers) lands on a pipeline that already works. Most tasks stay under about 400 changed lines; the rest are split.

| ID | Task | Depends on | Requirements |
|---|---|---|---|
| T1 | Module, Makefile, lint, platform packages (config, logging, httpx, metrics, health, clock, retry) | – | T1, U6 |
| T2 | postgres package (pool, goose migrations, pgtest), `compose.test.yml`, the three mains with health and metrics, Dockerfile, Postgres init (DBs and roles) | T1 | DL3 |
| T3a | `signing` + `content` (templates, limits, GSM-7/UCS-2) | T1 | C1 C2 U6 |
| T3b | `segment`: typed condition variants, catalog, validation and normalisation, strict tool-schema generation, a plain-language description | T1 | A1 AI1 |
| T4a | Provider send API: `POST/GET /v1/messages`, auth, validation, idempotency, the shared `contract` package, `providerclient` | T2, T3a | U5 U6 S2 RS3 |
| T4c | Provider lifecycle: deterministic mock outcomes, an advancer loop (doubles as the recovery sweep), signed callbacks via a lease-claimed dispatcher | T4a | RS3 F5 U6 S2 |
| T5a | crm core: schema, deterministic seed, DSL → SQL compiler, store queries | T2, T3b | A1 A2 RS2 U4 |
| T5b | crm HTTP API + `crmclient` | T5a | A1 A2 U4 U6 F1 |
| T6a | campaign core: schema, state machines, `MessageID`, store with forward-only transitions, River bootstrap | T2 | S2 F4 F5 |
| T6c | Approve (fresh count, worst-case C1, one transaction) + a materialise chain of one-page River jobs | T6a, T5b, T3a | F3 F4 C1 C2 A2 S2 |
| T6b | campaign HTTP API: create, list, get, update draft (validate), approve, counts | T6c | F1 F3 F5 |
| T7a | sender, basic: send job (dedupe, consent micro-batch, render, call, state transitions, retries and backoff, 4xx fail, crash semantics), with no pacer yet | T4a, T6a | S2 A2 F4 |
| T8 | Callback intake (signature, `event_id` once, forward-only) + `NOTIFY` → SSE live status | T4a, T6a | F5 T1 |
| T9a | composer core: LLM interface, scripted mock (tests + the no-key demo), tool loop, validation and repair, SSE streaming of steps and drafts | T3b, T5b, T6b | AI1 AI2 F1 F2 U7 |
| T10 | **Walking skeleton under compose:** `docker-compose.yml` demo wiring, seeding on startup, and a smoke script that goes from brief to delivered with the mock LLM | T4a–T9a | DL2 F6 |
| T7b | Pacer (GCRA) + channel pause on 429 + jittered snooze + metrics | T7a | S1 S2 |
| T4b | Mock realism: its own limiter, random 429/5xx/latency/ack-lost, magic recipients, per-recipient delivery counters | T4a | RS3 S2 |
| T9b | Anthropic implementation (official Go SDK), prompts, `eager_input_streaming`, every stop reason, token and iteration budgets | T9a | U7 AI1 |
| T11 | Prod drivers: Resend (+ polling per D-011, Svix verification), Twilio thin (D-009), allowlist, `compose.uat.yml`; contract tests against fake providers | T4b | U5 U8 D-009 D-011 |
| T12 | Load, stress and chaos tests + report | T7b, T4b, T10 | S1 S2, judging: backend reliability |

**Parallelism.** These groups touch disjoint packages: {T3a, T3b}, {T4a, T5a}, {T4c, T5b, T6a}, {T6c}, {T6b, T7a, T8}, {T9a, T7b, T4b}, {T9b, T11}. They can run in parallel in separate git worktrees once the user authorizes local commits (rules §4). Until then, a group runs in parallel only when its tasks add no dependencies, each in a separate copy of the tree, with the orchestrator merging.

---

## 6. Load and stress plan (T12)

The evidence has to convince a skeptical reviewer, so every run publishes:
- the hardware
- the Postgres settings
- the seeds
- the number of runs
- the raw data

The assertions follow what the requirements actually say.

1. **Provider service alone** (k6, constant arrival rate):
   - The mock's limiter and faults are **off**, so we measure the service and not its simulated 429s.
   - Ramp 100 → 3,000 requests/s.
   - Report p50/p95/p99, the error mix and the saturation point, and show that idempotent replays stay cheap.
2. **End-to-end campaign, clean** (Go harness): 50,000 recipients per channel, no faults. Assert:
   - **No 1-second window over 100 sends per channel** (what S1 demands), and a floor on the rate in windows without a pause.
   - Every message ends in a terminal state.
   - **No recipient received anything twice**, counted by the mock per recipient.
   - No consent violations.

   Record the drain time and the queue lag.
3. **End-to-end with faults:** 3% 503, 1% ack-lost, at most 0.2% random 429, plus a mock limit **set below the pacer rate** so real 429s and channel pauses happen.
   - The same assertions as run 2.
   - Replays reported by cause (ack-lost, crash, 429).
   - Pause count, total paused time, and throughput while unpaused.
4. **Stress:** raise the per-channel rate (500 → 1,000 → 5,000/s) and add worker replicas.
   - Find where throughput stops scaling: the pacer hot row, River fetch, Postgres CPU, or the provider.
   - Show what fixes each limit: batched slot reservation, more workers, Postgres tuning.
5. **Chaos:** `docker kill` a worker and then a provider mid-campaign, then restart them.
   - Assert no recipient gets anything twice and the campaign completes, and measure recovery time.
6. **API:**
   - 1,000 concurrent SSE dashboard clients during a send.
   - Composer endpoints with the mock LLM.

Results go to `docs/load-testing.md` with charts, and a summary goes in the README.
