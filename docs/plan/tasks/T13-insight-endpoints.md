## Task T13: Insight endpoints: the audience funnel, sample recipients, delivery stats, system state

**Goal:** the read-only endpoints behind the D-018 insight panels (`docs/plan/frontend-plan.md` §3). Each one answers a marketer's "why?" or "what now?" with numbers the server computes. They also put the S1 and S2 evidence on screen: the send rate measured at the provider against the cap, and duplicates measured at the provider.

**Requirements:** F1 (audience), F5 and T1 (status, metrics), S1 (rate evidence), S2 (retries, duplicates), A2 (consent skips), D-018.

**Context:**
- `docs/plan/frontend-plan.md` §2–§3.
- `internal/campaign/api` (routes list in `api.go`, shapes in `shapes.go`, problems in `problems.go`, `provider_stats.go` as the model for a fan-out with a timeout).
- `internal/campaign/store` (`CountsByState`, the messages table in migration 00002).
- `internal/campaign/queue` (owns River), `internal/campaign/pacer` (owns `channel_throttle`).
- `internal/provider` (`stats.go`, the store's stats query, `provider_messages.accepted_at`, `campaign_ref`).
- `internal/messaging/contract` (`Stats`).
- `cmd/app/api.go` (wiring; `catalogCache.CustomerCount`).
- Error codes in `messages.error_code`:
  - from the sender: `internal/campaign/sender/worker.go` consts
  - from the reconciler: `status_unknown`
  - provider rejections: the problem code, e.g. `invalid_recipient`
  - delivery reports: `30003`, `30005`, `bounced` (see `internal/provider/planner.go`)

**Scope:**
- `internal/campaign/api`, `internal/campaign/store`, `internal/campaign/queue`, `internal/campaign/pacer`
- `internal/provider` + `internal/messaging/contract` (one new stats field)
- `cmd/app` wiring

**Out of scope:**
- `docker-compose.yml`, `.env.example` and `Makefile` (another task is editing them; list the env lines you need in your report)
- the frontend
- new migrations, unless a measured query plan needs one (then say so and why)

### 1. `GET /v1/campaigns/{id}/funnel`: where the audience narrows

The rule is a flat AND-list (≤ 10 conditions). For the campaign's **stored** rule, answer two things.

**`steps`:** cumulative prefixes, in the rule's order.
- Step 0 is every customer (`total` from the catalog cache's customer count; `sms` and `email` are null, since the CRM can't count an empty rule).
- Step *i* is `Count(conditions[0:i])` → `{total, sms, email}`.
- The last step is the full audience.
- Each step carries the condition's plain-language text: export `segment.describeCondition` (it already produces the parts of `rule_description`) as `DescribeCondition`, with a test.

**`without`:** leave-one-out, one entry per condition: `Count(rule minus condition i)` → `{index, total, sms, email}`.
- This is order-independent ("without *city = İstanbul* you would reach 9,812"). The compose screen shows it as the count a chip's removal would give, before the marketer commits.
- For a one-condition rule, `without[0]` is every customer, as in step 0.

**Shape:**
```json
{ "rule_version": 3,
  "customers": 5000,
  "steps":   [ {"label": "All customers", "total": 5000, "sms": null, "email": null},
               {"label": "City is İstanbul", "total": 1612, "sms": 1210, "email": 1388}, … ],
  "without": [ {"index": 0, "label": "City is İstanbul", "total": 9812, "sms": …, "email": …}, … ],
  "narrowest": 1 }
```
- `narrowest` is the index of the condition whose step removes the largest share of the previous step's total. Ties go to the earliest; null with < 1 step.
- `rule_version` is the campaign version, so the UI can tell a stale funnel from a fresh one.

**Calls:**
- 2n−1 distinct counts (the full rule is both the last step and the base). Run them concurrently with **at most 4 in flight**, under one timeout (default 3 s, an option).
- Any count failing → 503 `unavailable`. No partial funnel: a funnel with holes misleads.
- A campaign without a rule → 409 `conflict` with a detail saying there is no audience yet.
- Unknown id → 404.

**Metrics:** a histogram of funnel latency, plus crm calls counted by the existing metrics if the client has them.

### 2. `GET /v1/campaigns/{id}/sample?limit=5`: who these people are

- Takes the stored rule; `limit` is 1..10, default 5.
- Calls the crm's sample with **seed = the campaign id plus its version**. The previews stay put across reloads and change when the rule changes.
- Returns the crm's masked `Customer` as `{first_name, last_initial, city, district, sms_consent, email_consent, email (masked), phone (masked)}`.
- **No ids:** the browser has no use for them.
- No rule → 409; crm failure → 503; unknown id → 404.
- A privacy test asserts no unmasked address appears in the answer (the crm masks it; this pins that the api doesn't unmask or add anything).

### 3. `GET /v1/campaigns/{id}/stats`: how the run went

Built from our database (one store method, at most a few queries), per channel that has any messages; a channel with none is `null`:

```json
{ "generated_at": "…",
  "channels": { "sms": {
      "total": 1210,
      "states":  {"queued":0, "sending":0, "accepted":0, "delivered":1180, "undelivered":12, "failed":6, "skipped":12},
      "reasons": [ {"state":"skipped", "code":"consent_revoked", "label":"Consent withdrawn before sending", "count":12}, … ],
      "attempts": [ {"attempts":1, "count":1170}, {"attempts":2, "count":38}, {"attempts":3, "count":2} ],
      "retries": 42,
      "latency_ms": {
        "queue_to_accept":     {"n":1198, "p50":6200, "p95":12800, "max":13400},
        "accept_to_delivered": {"n":1180, "p50":140,  "p95":610,   "max":1900} },
      "rate": { "bucket_seconds": 1, "peak_per_second": 90,
                "series": [ {"t":"2026-…:05Z", "n":88}, … ] } },
    "email": … } }
```

- **`reasons`:**
  - Grouped by (state, code) for failed, undelivered and skipped; sorted by count desc, then code.
  - `label` comes from **one Go map in the api package** covering every code the system writes (the sender's, the reconciler's, the provider problem codes, `30003`, `30005`, `bounced`). An unknown code's label is the code itself.
  - A test walks the known code constants (export them where needed, or test from inside the packages) and fails if one lacks a label.
  - Labels say what happened in plain English, e.g. `too_many_tries` → "Gave up after the retry limit". No jargon in the labels.
- **`attempts`:** messages by attempts used (attempts ≥ 1 only); `retries` = Σ(attempts − 1).
- **`latency_ms`:** `percentile_cont` in SQL.
  - `queue_to_accept` = accepted_at − queued_at, over messages that have accepted_at.
  - `accept_to_delivered` = finished_at − accepted_at, over delivered messages.
  - Integers in ms; null fields when n = 0.
- **`rate`:**
  - Accepted messages per time bucket, from `accepted_at`.
  - `bucket_seconds` is 1, widening to 2, 5, 10, 30, 60 so the series has **≤ 900 points**.
  - Empty buckets inside the range are present with n = 0, so the chart's x-axis is true time.
  - `peak_per_second` is always at 1-second resolution (max over aligned 1 s buckets), whatever `bucket_seconds` is.
- Works on any status; for a draft every channel is null.
- **Plans:** `EXPLAIN` the queries on a seeded campaign of **100,000 messages**. Report the plans and timings. Say if an index is needed (`(campaign_id, channel, state)` exists; the time-series query may want `(campaign_id, accepted_at)`; measure, don't guess).

### 4. Provider side: the rate measured where it matters (S1 evidence)

- Add **`max_in_any_second`** to `contract.Stats` and the provider's stats.
- It is the largest number of messages of the campaign the provider accepted within **any** 1-second window: a **sliding** window, not aligned buckets.
- SQL: a window function with `RANGE BETWEEN CURRENT ROW AND '999999 microseconds' FOLLOWING` over `accepted_at`, or equivalent.
- This is what the provider saw, independent of our pacer's own bookkeeping. The report shows it against the 100/s cap.
- **Tests (provider store):** crafted timestamps where aligned buckets say 60 but a sliding window says 100; an exact boundary (t and t + 1.000000 s are **not** in the same window); empty → 0.
- Extend the parity test; the provider-stats route passes it through untouched.

### 5. `GET /v1/system`: extended

Keep the current `services` and `checked_at`; add:
- **Two probes, in this order with the existing ones:**
  - `postgres`: the api pool's ping.
  - `worker`: `WORKER_URL` + `/readyz`. **Optional:** when `WORKER_URL` is unset, the worker isn't listed. Compose will set `http://worker:8081`.
  - Final order: api (always up, since it answered; mode = environment), postgres, worker, crm, sms-service, email-service.
- **`queues`:** `[{name, available, running, retryable, scheduled}]` for `send_sms`, `send_email` and `default`.
  - Counted by the `queue` package with one SQL over River's job table (it owns River; nothing else touches `river_job`).
  - Every queue is listed even when empty.
- **`pacer`:** `[{channel, target_per_sec, paused, paused_until, reserved_ahead_ms}]`.
  - Read by the `pacer` package from `channel_throttle` with the **database clock**: `paused` = paused_until > now(); `paused_until` is null unless paused.
  - `reserved_ahead_ms` = max(0, next_slot − now) in ms.
  - `target_per_sec` comes from the app's pacing settings.
- The three parts are fetched concurrently under the existing probe timeout. A part that fails is reported as **null with the others intact**; `/v1/system` must still answer when the database is down.

### Common rules

- **Routes:**
  - All new routes are added to `routes()`, so they're behind the session and in `Patterns()`.
  - `Cache-Control: no-store` as for the rest.
  - Bad id → 404 as for the existing routes.
- **Interfaces:** new consumer-side interfaces in `api` (`Sampler`, a `Stats` store method, `QueueDepth`, `PacerState`), each implemented by the owning package. `api.Options` gains them. **Nil means the route answers 503 `unavailable`** (or the system part is null), so tests that don't need them stay small.
- **Logs:** nothing logged contains names, addresses or copy.

### Acceptance

Assertion-level red first for each row. Database tests use the shared test Postgres (`REQUIRE_DB=1`).

| # | Behaviour |
|---|---|
| 1 | **Funnel math:** a fake counter with a known table gives the exact steps, `without`, labels and `narrowest` (ties → earliest); 1-condition and 10-condition rules; ≤ 4 calls in flight (instrumented fake); the timeout and any failing count → 503 with no partial body; no rule → 409; 404. |
| 2 | **Sample:** seed = campaign id + version (a fake records it); limit bounds 1..10 → 422 outside; ids absent from the JSON; masked fields untouched; 409 / 503 / 404. |
| 3 | **Stats (store, real Postgres):** a crafted campaign covering every state, codes, attempts 1..3, and known timestamps gives exact reasons, attempts, retries, percentiles (match a hand computation within 1 ms) and series (with gaps filled). Bucket widening at 901+ seconds; `peak_per_second` at 1 s resolution under widening. Draft → channels null. |
| 4 | **Labels:** every known code has a non-empty label; an unknown code falls back to itself. |
| 5 | **Provider `max_in_any_second`:** sliding vs aligned case, the 1.000000 s boundary, empty → 0; contract parity; it passes through provider-stats. |
| 6 | **System:** order and presence of probes (worker omitted without `WORKER_URL`); queues counted from real River rows in each state; pacer `paused` and `reserved_ahead_ms` from the DB clock (with a pause set in the past → not paused); a failing part → null with the others intact; DB down → still answers. |
| 7 | **Routes:** the T10a route-walk test (`cmd/app`) covers the new routes automatically. Confirm: 401 without a session; none answers 404/405 with one. |
| 8 | **Wiring:** `cmd/app` passes the crm sampler, the customer count, the stats store, queue depth, pacer state and `WORKER_URL`. Extend the walking skeleton to call funnel, sample, stats and system once after completion, and assert the basics: the funnel's last step equals the audience; stats `delivered` equals counts; `max_in_any_second` ≤ the provider's limit. |
| 9 | **Plans:** EXPLAIN (ANALYZE) of the stats queries at 100,000 messages, reported with timings; an index added only if a plan shows the need. |
| 10 | **Gates:** full Go suite with `-race`, `golangci-lint` 0, `go vet`, `gofmt`; `make web-test` untouched. |

**Constraints:**
- No new Go modules. `golang.org/x/sync/errgroup` is already in the graph and may become direct.
- Comments explain why.
- No `time.Sleep` in tests.

**Report:**
1. The files.
2. Red and green per row.
3. The final commands.
4. The EXPLAIN plans and timings.
5. The env lines for compose and `.env.example`.
6. Deviations.
7. Open questions.
