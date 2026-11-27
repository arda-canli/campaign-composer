## Task T14: Small UI contract additions found while building the screens

**Goal:** four additive fields the FE3b and FE2c implementers needed and couldn't get from the API. Each one stops the UI guessing or making N extra calls.

**Requirements:** F1, F2, F5, D-018.

**Context:**
- `internal/campaign/api/shapes.go` (`summaryView`), `internal/campaign/store/campaign.go` (the list query)
- `internal/composer/events.go`, `internal/composer/run.go` (step events)
- `internal/campaign/live/hub.go` (`Snapshot`), `internal/campaign/pacer/state.go` (T13's `States`)
- `internal/campaign/api/app.go` (`/v1/app`), `cmd/app/catalog.go` (`CustomerCount`)
- `web/src/api/types.ts`: mirror every addition there, with the existing type tests

**Scope:**
- the packages above, plus `cmd/app` wiring
- `web/src/api/types.ts` (types only)

**Out of scope:** screens, new routes, migrations (none needed).

### Additions (all additive; existing keys unchanged)

1. **The campaign list summary** gains:
   - `failure_reason` (string or null)
   - `channels` (the enabled channels, the same rule as `campaignView.channels`)
   - `has_rule` (bool)

   **Select them without the copy texts:** compute the channel booleans and `rule IS NOT NULL` in SQL, so the list stays light.

   *Why:* the list currently can't say why a campaign failed, which channels it uses, or tell a draft without a rule from one with a rule. FE3b had to infer `has_rule` from the audience.
2. **Compose `step` events** gain `seq` (int): a per-run ordinal of the tool call, starting at 1.
   - The `start` and `done`/`error` events of the same call carry the same `seq`.
   - Two calls of the same tool in one turn get different numbers.

   *Why:* the routing slip keys its rows; `turn:tool` collides on parallel calls.
3. **Live `Snapshot`** gains `pacing`: per enabled channel `{paused: bool, paused_until: time or null}`.
   - Read through the pacer package's state reader (T13) on the same tick as the counts, only for `approving`/`sending` campaigns; `null` otherwise.
   - A failed pacer read leaves `pacing` null for that snapshot. The counts still go out.

   *Why:* the live conveyor's jam ("PAUSED · Retry-After") needs a real signal; snapshots had none.
4. **`GET /v1/app`** gains `customers` (int): the catalog cache's customer count, or null if not loaded.

   *Why:* the compose screen's constellation needs the population before any rule is saved; the funnel exists only after.

### Acceptance

Assertion-level red first per row; real Postgres where SQL is involved.

| # | Behaviour |
|---|---|
| 1 | **List summary:** `failure_reason`, `channels` and `has_rule` for a draft without a rule, a draft with a rule and SMS-only copy, a failed campaign, and a completed two-channel campaign. The list query reads no copy text (assert through the query plan or a store test that the selected columns exclude `sms_body`/`email_*`; pick the cleanest). The key-pinning test is updated. |
| 2 | **Step `seq`:** a scripted run with two parallel calls of the same tool in one turn gives distinct `seq`s; start and done share theirs; it is monotonic across turns. |
| 3 | **Snapshot `pacing`:** a sending campaign with a paused channel (pause set in the DB) → `paused: true` + `paused_until`; a pause in the past → `false`; a draft or completed campaign → `null`; a pacer read failure → `null`, with the counts still delivered. |
| 4 | **`/v1/app` `customers`** from the cache; null before the first load. |
| 5 | **TS types** mirror the additions; `make web-test`, `make web-lint` green. |
| 6 | **Gates:** full Go suite with `-race`, lint 0; the smoke test (`make smoke`) still passes. Run it once at the end (`make down` after). Don't touch other Docker projects on this host. |

**Report:**
1. The files.
2. Red and green per row.
3. The commands.
4. Deviations.
5. Open questions.
