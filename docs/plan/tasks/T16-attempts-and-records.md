## Task T16: Every send attempt recorded (D-020), plus small compose-record fixes

**Goal:**
- Record every send attempt as D-020 decides, and serve it: per message (the inspector's timeline) and per campaign (retries by cause, replays, delivery reports, drain timing).
- Close four small gaps the FE4 and T15 implementers reported.

**Requirements:** S2 (retries and idempotency made visible), T1, F5, D-020, D-015.

**Context:**
- `DECISIONS.md` D-020 (the row; written in the same transaction as the state change).
- **Sender:** `internal/campaign/sender/{run,worker}.go`. Every outcome after a send goes through `store.TransitionMessage(…, domain.MessagePatch)`. `providerclient.Result.Replayed` carries `Idempotent-Replayed`; `settle` gets `took`.
- **Store and API:** `internal/campaign/store/message.go`, `stats.go` (T13), the `messages` table (migration 00002), `delivery_events` (00003); `internal/campaign/api/{messages,stats,shapes,draft,campaigns,compose_records}.go`.
- **Composer:** `internal/campaign/store/composer.go` (`ProposalSnapshot`, `LastProposal`), `internal/composer/runner/{prepare,execute}.go`, `internal/composer/types.go` (`EndQuestion`).
- `docs/plan/backend-plan.md` §3.2–3.3 (the send path and its order).

**Scope:**
- the campaign migrations (00008), `domain`, `store`, `sender`, `api`, `composer/runner`, `cmd/app` wiring
- **no web changes** (the screens add types in FE6/FE7)

### 1. `message_attempts` (D-020)

**Migration 00008:**
```sql
CREATE TABLE message_attempts (
  campaign_id uuid NOT NULL REFERENCES campaigns (id) ON DELETE CASCADE,
  message_id  uuid NOT NULL,
  channel     text NOT NULL CHECK (channel IN ('sms','email')),
  attempt     int  NOT NULL,           -- River's attempt number for this send
  outcome     text NOT NULL CHECK (outcome IN ('accepted','replayed','rate_limited','unavailable','timeout','rejected','network')),
  http_status int,                     -- null when no response arrived
  error_code  text,                    -- the provider's problem code, or ours
  started_at  timestamptz NOT NULL,
  duration_ms int NOT NULL,
  PRIMARY KEY (message_id, attempt)
);
CREATE INDEX message_attempts_campaign ON message_attempts (campaign_id, channel, outcome);
```

**`domain.MessagePatch` gains `Attempt *domain.Attempt`.**
- `TransitionMessage` inserts it **in the same transaction** as the transition.
- **The attempt is a fact, so it is recorded even when the transition is refused.** Example: a delivery report finished the message first, and the retry got a replay.
- The insert is `ON CONFLICT (message_id, attempt) DO NOTHING`: a River re-delivery of the same attempt writes once.

**The sender sets it on every path after `Send` returns:**

| Path | Outcome |
|---|---|
| accepted | `accepted`, or `replayed` when `Result.Replayed` |
| 429 | `rate_limited` |
| 4xx rejection | `rejected` (+ code) |
| 5xx / unavailable | `unavailable` |
| timeout | `timeout` |
| transport failure | `network` |

- Paths **before** a send (dedupe, consent skip, tries cap, render failure, pacer snooze) write **no** attempt row: nothing was sent.
- `started_at` is taken before the HTTP call (the worker's clock); `duration_ms` = `took`.

### 2. Served

1. **`GET /v1/campaigns/{id}/messages/{mid}`** gains `attempts: [{attempt, outcome, http_status, error_code, label, started_at, duration_ms}]` in attempt order.
   - `label` comes from the T13 reasons map, extended for outcomes ("Accepted", "Replayed: the service had already accepted this key", "Rate limited (429): the channel paused", …).
   - The existing `delivery_events` timeline stays.
2. **`GET …/stats`** gains, per channel:
   - **`retries_by_cause`:** counts of non-final attempts by outcome (`rate_limited`, `unavailable`, `timeout`, `network`), plus `replays` (accepted attempts with outcome `replayed`).
   - **`reports`:** `{applied, stale}` from `delivery_events` joined to the campaign's messages.
   - **`timing`:** `{first_queued, first_accepted, last_accepted, last_finished}` (nulls allowed), so the UI can state the time to drain without guessing.
   - All in the same repeatable-read snapshot as the rest of stats.
3. **EXPLAIN** the new stats statements at 100k messages + ~105k attempts (as in T13), and report them.

### 3. Compose-record fixes (from FE4 and T15)

1. **A sticky "Claude's proposal"** (T15, question 1).
   - `composer_conversations.last_proposed jsonb` (migration 00008) is written **only** when a run ends `proposed`. `GET …/proposal` reads it.
   - Fallback for rows from before: `last_proposal` when its name is non-empty.
   - So "Reset to Claude's draft" stays meaningful after a run ends in a question.
2. **The pending question survives a reload** (FE4, question 1).
   - `composer_conversations.pending_question text`: set when a run ends `question`, cleared when the next run starts.
   - `GET /v1/campaigns/{id}` gains `pending_question` (string or null).
   - It is model text, shown only to the signed-in marketer, as the stream already does. It is **not** added to the runs route, which stays text-free.
3. **An editable brief until Claude has drafted from it** (FE4, question 3).
   - `PATCH /v1/campaigns/{id}` accepts `brief` (the same validation as create: 1 to 1,000 characters, not blank) while **no conversation exists** for the campaign.
   - Otherwise it answers 409 `conflict`: "the brief can't change once Claude has drafted from it; start a new campaign".
   - The derived name follows the brief only while the marketer hasn't named the campaign. Keep it simple: re-derive when the name still equals the name derived from the old brief.
4. **Docs:** update `docs/plan/composer-design.md`'s `count_audience` result shape to include `both` (T15, question 4). It's a one-line doc fix.

### Acceptance

Assertion-level red first per row; real Postgres and real River where the send path is involved.

| # | Behaviour |
|---|---|
| 1 | **Migration** up/down; constraints (an outcome outside the set is refused; cascade on campaign delete). |
| 2 | **Same transaction:** a forced failure of the attempt insert rolls the transition back, and vice versa (a store test with a failing trigger or an injected error); a refused transition still records its attempt; a re-delivered attempt is written once. |
| 3 | **Sender paths:** each outcome in the table writes its row with the right outcome, status, code and duration; paths before a send write none. Drive this through the worker tests, with the provider fake producing each answer. |
| 4 | **End to end (real River + mock provider with faults):** 200 messages with 503s, lost acks and a 429 → the sum of attempts per message equals `messages.attempts`; every replay is recorded as `replayed`; the stats' `retries_by_cause` matches a hand count from the rows. |
| 5 | **Message detail** attempts in order with labels; **stats** `retries_by_cause`, `replays`, `reports`, `timing` exact on a crafted campaign. |
| 6 | **Plans** at 100k messages + attempts, reported. |
| 7 | **Sticky proposal:** after a proposed run then a question run (with marketer edits in between), `GET proposal` still returns Claude's proposal; fallback for old rows. |
| 8 | **Pending question:** set on a question end, cleared on the next run start, null otherwise; in the campaign view only. |
| 9 | **Brief PATCH:** allowed before any conversation (the name re-derived when unchanged), 409 after; validation as create. |
| 10 | **Gates:** full Go suite with `-race`, lint 0; `make smoke` passes once at the end (then `make down`; don't touch other Docker projects). Report the smoke run's time against the T10b baseline (about 23 s), as a first look at the attempt write's cost. |

**Report:**
1. The files.
2. Red and green per row.
3. The commands.
4. The plans.
5. Deviations.
6. Open questions.
