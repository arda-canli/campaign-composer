## Task T4b: Mock realism (its own rate limit, faults, magic recipients, recipient-level counters)

**Goal:** in mock mode the SMS and email services behave like a real provider under load. They enforce their **own** rate limit (that's where most 429s come from), inject seeded faults (latency, 5xx, a rare random 429, and "accepted but the acknowledgement was lost"), fail known magic recipients in known ways, and count, **at the recipient**, what was really delivered. Load tests can then prove "never the same message twice" (S2) instead of inferring it.

**Requirements:** RS3 (errors, latency, 429 to test retries and rate limits), S2, U5 (mock imitates the real provider), T1.

**Context:**
- `docs/plan/backend-plan.md` §3.8 (approved: own token bucket, default 120/s; random 429 ≤ 0.2% with a short `Retry-After`; magic recipients; counters for load tests; the lifecycle stays in-process, not on River) and §6 (load plan).
- **T4a:** `internal/provider` (`Service.Send`, `API`, validation, idempotency by `(channel, idempotency_key)`, `Metrics` incl. replays), `cmd/provider` config.
- **T4c:** the lifecycle (`Planner` decides a message's fate from (seed, channel, key) and already takes the recipient, unused; `Advancer`; `Dispatcher`).
- **Real-provider behaviour to imitate** (ledger → Domain knowledge):
  - Twilio's 429 carries code `20429`, and `Retry-After` only "if present".
  - Resend answers 429 + `Retry-After`.
  - Twilio's invalid number is `21211`.
  - Undelivered codes are 30003 / 30005; email uses `bounced`.

**Scope:** `internal/provider` (new files for the limiter, faults, magic and stats, plus the planner change) and `cmd/provider` (config).

**Out of scope:**
- Prod drivers (T11).
- The app side (T7a/T7b already handle these signals).
- `docker-compose.yml` / `.env.example`: report the env vars; another task owns those files now.
- Don't edit anything outside `internal/provider` and `cmd/provider`.

### Behaviour, mock mode only (prod mode is untouched)

The order inside `POST /v1/messages`, after auth and the idempotency-key check:

1. **Latency:** sleep a seeded duration in `[MOCK_LATENCY_MIN, MOCK_LATENCY_MAX]` (defaults 20 ms / 120 ms), via an injected sleeper.
2. **Rate limit:** a token bucket per process (= per channel). `MOCK_RATE_LIMIT` per second, default 120; burst = max(1, limit/10).
   - **A replayed key** (one already stored) is answered from the store **without** taking a token. A real provider's idempotency cache also answers before its limiter, and otherwise retries after an ack-loss would be throttled for nothing.
   - **Out of tokens** → **429**:
     - `Retry-After` = whole seconds until the next token, minimum 1.
     - Problem code `rate_limited`, plus a provider-style detail: SMS `"20429 Too Many Requests"`; email in Resend style.
   - The bucket uses an injected clock.
3. **Random faults** (seeded PRNG, `MOCK_FAULT_SEED`), each with a rate (0 disables it):
   - `MOCK_FAULT_429_RATE`, default 0.002 → 429 with `Retry-After: 1`.
   - `MOCK_FAULT_5XX_RATE`, default 0.01 → **503 before storing** (nothing accepted).
   - `MOCK_FAULT_ACK_LOST_RATE`, default 0.005 → **store the message (accepted), then answer 503.** The app retries with the same key and gets the stored 202 as a replay. This is the S2 path the load test must prove.
   - `MOCK_FAULTS=off` turns all three (and latency) off at once, for a clean load run.
4. **Magic recipients,** deterministic and documented in the package doc:

   | Recipient | Result |
   |---|---|
   | SMS `+90500…0000` (reserved prefix; the seed uses +90555) | **400** `invalid_recipient` (detail "21211 invalid 'To' number") at send time, never accepted |
   | SMS `+90500…0001` | Accepted, later **undelivered** `30003` |
   | email `invalid@…` | **400** `invalid_recipient` |
   | email `bounce@…` | Accepted, later **undelivered** `bounced` |

   The planner overrides the random fate for the undelivered pair. The seed (crm) must not generate these by accident; check `internal/crm/seed`'s phone and email patterns and report if they collide.
5. Otherwise: `Service.Send` as today.

### Counters for load tests

- **Per message,** count every acceptance attempt by cause: `first`, `replay`, `ack_lost`. A `replay` that follows an `ack_lost` for the same key is the expected recovery.
- **Per recipient,** "really delivered" = the number of **distinct accepted messages** for (recipient, `campaign_id` tag). Above 1 is a duplicate at the person (S2 broken). Keep it queryable without a full scan: add a column or index as needed in a new provider migration.
- `GET /v1/stats?campaign_id=` (bearer auth, like the rest) returns JSON:
  ```
  {accepted, replays:{idempotent, after_ack_lost}, rejected:{invalid_recipient, …},
   rate_limited:{limiter, random}, faults:{5xx, ack_lost}, duplicate_recipients: n, max_per_recipient: n}
  ```
  The campaign filter is optional. Keep the query indexed and say how.
- Metrics:
  - `provider_faults_injected_total{channel,kind}`, where kind is `latency`, `429`, `5xx` or `ack_lost`
  - `provider_rate_limited_total{channel,source}`, where source is `limiter` or `random`
  - `provider_magic_total{channel,kind}`
  - the existing replay counter stays

### Acceptance

Use the real Postgres (`pgtest`, as T4a/T4c do), an injected clock, PRNG and sleeper, and `httptest`. **Show assertion-level red for each row:** stub first, then fail on behaviour.

| # | Behaviour |
|---|---|
| 1 | **Limiter:** with limit 10/s and a burst of 1, 30 requests at one fake instant → the first ones are accepted, then 429 with `Retry-After ≥ 1`. Advancing the fake clock by 1 s refills about 10 tokens. A **replayed key is answered 202 even with an empty bucket**. |
| 2 | **Fault rates:** over 10,000 seeded decisions, each kind's frequency is within ±25% of its rate (relative). Same seed, same sequence. `MOCK_FAULTS=off` → no faults and no latency. |
| 3 | **Ack-lost:** the first call answers 503 but the message **is stored**. A second call with the same key gets 202 with `Idempotent-Replayed: true`. The counters show `ack_lost` = 1 and `after_ack_lost` = 1. Duplicate recipients = 0. |
| 4 | **5xx:** a 503 before storing → nothing is stored, and a retry with the same key is a **first** acceptance, not a replay. |
| 5 | **Magic:** each magic recipient behaves as in the table. The undelivered ones end undelivered with the right code after the lifecycle runs (planner test plus one end-to-end through the advancer). |
| 6 | **Duplicate detection:** two *different* keys accepted for the same (recipient, `campaign_id`) → `duplicate_recipients` = 1 and `max_per_recipient` = 2. The same key twice → still 0. |
| 7 | **Stats endpoint:** auth, the optional campaign filter, the JSON shape, and an index-backed plan (`EXPLAIN` test, no seq scan on the messages table at 20k rows). |
| 8 | **Config:** every new env var is parsed and bounded (rates 0..1; latency min ≤ max; limit 1..100000). Errors are listed together, and prod mode ignores the mock knobs. |
| 9 | **Gates:** the full test command and `golangci-lint run ./...` green; `-count=5` on #1 and #3. |

**Constraints:**
- No new modules.
- No `time.Sleep` in tests.
- `-race`.
- Never log unmasked recipients.

**Report:**
1. The files.
2. Red and green per row.
3. The final commands.
4. The env vars to add.
5. Any collision with the crm seed.
6. Deviations.
7. Open questions.
