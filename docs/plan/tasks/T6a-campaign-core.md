## Task T6a: Campaign core: schema, state machines, store, River bootstrap

**Goal:** The app's data foundation:
- the campaign and message schema
- pure state machines for both
- deterministic message identity
- a store with forward-only transitions
- River wired into the `campaign` database for the api role (insert-only) and the worker role (runs queues)

Approval and materialisation come in T6c, the HTTP API in T6b, and the send worker in T7a.

**Requirements:**
- S2: identity and forward-only states
- F4: queue
- F5: counts
- D-006: River
- D-008

**Context:**
- `docs/plan/backend-plan.md` §3.1, §3.2, §3.5 and §3.9 (counts)
- `DECISIONS.md` D-006 and D-007
- `internal/platform/*` (postgres, pgtest, service, clock) and `cmd/app` (T2)

**River facts, verified in the v0.51.2 source on 2026-11-26.** Pin that version.
- `river.JobSnooze(d)` does **not** increment the attempt count.
- `Config.RescueStuckJobsAfter` must be ≥ `Config.JobTimeout`; the client refuses otherwise.
- `Client.InsertManyTx` and `InsertManyFastTx` exist.
- A worker may override `NextRetry(job) time.Time`.
- `river.JobCancel(err)` stops retries.

**Scope:**
- `internal/campaign`:
  - `domain` (types, states, ids)
  - `store`
  - migrations: new files; keep T2's init
- `internal/campaign/queue`: River bootstrap, job args types and queue names.
- `cmd/app` wiring: build the River client per role.

**Out of scope:** HTTP handlers, approval logic, materialisation, workers' business logic, callbacks, SSE.

### Schema (`campaign` database), migration `00002_campaigns.sql`

```sql
CREATE TABLE campaigns (
  id                 uuid PRIMARY KEY,                 -- UUIDv7
  name               text NOT NULL,
  brief              text NOT NULL,
  status             text NOT NULL CHECK (status IN ('draft','approving','sending','completed','failed')),
  rule               jsonb,                            -- normalised segment.Rule, null until proposed
  rule_description   text,
  sms_body           text,
  email_subject      text,
  email_body         text,
  audience           jsonb,                            -- last count shown: {total, sms, email, max_first_name_len:{sms,email}}
  approved_by        text,
  approved_at        timestamptz,
  materialize_cursor jsonb NOT NULL DEFAULT '{}',      -- {"sms": "<last customer uuid>", "email": …}, set by T6c
  materialized_at    timestamptz,
  completed_at       timestamptz,
  failure_reason     text,
  version            int NOT NULL DEFAULT 1,           -- optimistic concurrency for draft edits
  created_at         timestamptz NOT NULL,
  updated_at         timestamptz NOT NULL
);
CREATE INDEX campaigns_status ON campaigns (status, created_at DESC);

CREATE TABLE messages (
  id                  uuid PRIMARY KEY,                -- MessageID(campaign, customer, channel): also the Idempotency-Key
  campaign_id         uuid NOT NULL REFERENCES campaigns(id) ON DELETE CASCADE,
  customer_id         uuid NOT NULL,
  channel             text NOT NULL CHECK (channel IN ('sms','email')),
  address             text NOT NULL,                   -- PII: masked in every log line
  vars                jsonb NOT NULL,                  -- {"first_name": "Elif"}
  language            text,
  state               text NOT NULL CHECK (state IN ('queued','sending','accepted','delivered','undelivered','failed','skipped')),
  attempts            int NOT NULL DEFAULT 0,
  provider_message_id text,
  error_code          text,
  error_detail        text,
  queued_at           timestamptz NOT NULL,
  accepted_at         timestamptz,
  finished_at         timestamptz,
  updated_at          timestamptz NOT NULL
);
CREATE INDEX messages_campaign_channel_state ON messages (campaign_id, channel, state);
```

River's own tables are created with River's migrator, `rivermigrate` at the pinned version, run at startup. **Requirements:**
- Run it after goose, under the same cross-process advisory lock T2 uses, so api and worker starting together are safe.
- If that needs a small exported helper in `internal/platform/postgres` (e.g. `WithMigrationLock(ctx, pool, fn)`), add it with tests and say so in the report.

### Domain (`internal/campaign/domain`): pure, no I/O

```go
type CampaignStatus string // draft approving sending completed failed
type MessageState string   // queued sending accepted delivered undelivered failed skipped
type Channel string        // sms email

// Campaign transitions: draft→approving, approving→sending, approving→failed, sending→completed.
func (s CampaignStatus) CanBecome(next CampaignStatus) bool

// Message transitions. Two actors:
//  - ActorWorker:   queued→sending, sending→queued (retry or pause), sending→accepted, sending→failed,
//                   queued→skipped, queued→failed, and the same-state no-op
//  - ActorCallback: accepted|sending|queued → delivered|undelivered (a callback may beat the worker's own update)
// Terminal: delivered undelivered failed skipped. Nothing leaves a terminal state.
type Actor int
func CanTransition(from, to MessageState, by Actor) bool
func (s MessageState) Terminal() bool
func (s MessageState) Rank() int // queued 0, sending 1, accepted 2, terminal 3. Used for forward-only SQL.

// Namespace is a fixed, documented UUID for this project. Changing it would re-key every message.
var Namespace = uuid.MustParse("…")            // pick one, write it in a comment, never change it (read-only)
func MessageID(campaignID, customerID uuid.UUID, ch Channel) uuid.UUID // uuid5(Namespace, campaign+"|"+customer+"|"+channel)
```

### Store (`internal/campaign/store`)

Context-first, pgx, small consumer-defined interfaces where callers need them.

```go
func (s *Store) CreateCampaign(ctx, c domain.Campaign) error
func (s *Store) GetCampaign(ctx, id uuid.UUID) (domain.Campaign, error)                       // ErrNotFound
func (s *Store) ListCampaigns(ctx, limit int, before *uuid.UUID) ([]domain.CampaignSummary, error) // keyset by id (UUIDv7 sorts by time)
func (s *Store) UpdateDraft(ctx, id uuid.UUID, version int, d domain.Draft) (domain.Campaign, error) // only when status=draft and version matches; bumps version. ErrConflict otherwise
func (s *Store) TransitionCampaign(ctx, tx pgx.Tx, id uuid.UUID, from, to domain.CampaignStatus, set domain.CampaignPatch) error // guarded UPDATE … WHERE status=from; ErrConflict on 0 rows
func (s *Store) InTx(ctx, fn func(pgx.Tx) error) error                                         // the one transaction helper (rollback on error/panic)

// Messages
func (s *Store) InsertMessages(ctx, tx pgx.Tx, msgs []domain.Message) (inserted []uuid.UUID, err error)
    // one statement over unnest(...) arrays, ON CONFLICT (id) DO NOTHING RETURNING id: 1,000 rows in one round trip
func (s *Store) GetMessage(ctx, id uuid.UUID) (domain.Message, error)
func (s *Store) TransitionMessage(ctx, id uuid.UUID, to domain.MessageState, by domain.Actor, set domain.MessagePatch) (changed bool, err error)
    // SQL enforces forward-only: … WHERE id=$1 AND <rank(state) < rank($to) OR the worker-only backward edge sending→queued>
    // AND state NOT IN terminal. Returns changed=false (not an error) when the guard rejects it.
func (s *Store) CountsByState(ctx, campaignID uuid.UUID) (domain.Counts, error)                // per channel × state, one GROUP BY on the index
```

`MessagePatch` carries the optional fields: `attempts++`, `provider_message_id`, `error_code`, `error_detail`, `accepted_at`, `finished_at`. Writes are `updated_at = $now`, and the clock is injected.

### Queue (`internal/campaign/queue`)

```go
const (QueueSMS = "send_sms"; QueueEmail = "send_email"; QueueDefault = river.QueueDefault)
type SendArgs struct{ MessageID uuid.UUID `json:"message_id"`; Channel domain.Channel `json:"channel"` } // Kind() "message.send"; InsertOpts(): queue by channel
type MaterializeArgs struct{ CampaignID uuid.UUID `json:"campaign_id"` }                          // Kind() "campaign.materialize"; unique by args
type Options struct{ Role string; SMSWorkers, EmailWorkers int; JobTimeout, RescueAfter time.Duration; Workers *river.Workers }
func NewClient(pool *pgxpool.Pool, o Options, log *slog.Logger) (*river.Client[pgx.Tx], error)
    // api role: insert-only client (no queues). worker role: queues send_sms / send_email / default with the
    // configured MaxWorkers. JobTimeout default 45s, RescueAfter default 60s; validates RescueAfter ≥ JobTimeout.
```

### `cmd/app` wiring

- Config:
  - `SMS_WORKERS` (default 50)
  - `EMAIL_WORKERS` (default 50)
  - `JOB_TIMEOUT` (45s)
  - `RESCUE_STUCK_AFTER` (60s)
- The worker role starts the River client and stops it gracefully on shutdown (`Stop` with a deadline, then `StopAndCancel`).
- The api role builds an insert-only client.
- `/readyz` on the worker adds a `queue` check (the River client is started and healthy).
- Workers are registered as an empty `river.Workers` for now (T6c and T7a add theirs). River refuses to start queues with no workers, so register a minimal `noop` worker for a kind that's never inserted, and say why in a comment.

### Acceptance

| # | Behaviour |
|---|---|
| 1 | **Domain tables:** every allowed and forbidden transition for both actors (exhaustive over all from × to pairs, with a golden list), `Terminal`, `Rank`. |
| 2 | **`MessageID`:** deterministic, different per channel and per customer, matches a precomputed golden UUID, and is version 5. |
| 3 | **Migrations:** goose plus River apply on a `pgtest` DB, and a second run is a no-op. Two concurrent startups (two goroutines running the app's migrate step) both succeed. |
| 4 | **`InsertMessages`:** 1,000 rows in one call. Re-inserting the same 1,000 plus 10 new ones returns only the 10 new IDs. Rows are correct. |
| 5 | **`TransitionMessage` forward-only, table-driven against the DB:** callback `delivered` on a `queued`, `sending` or `accepted` message applies. A later worker `accepted` after `delivered` doesn't apply (`changed=false`). A worker `sending→queued` applies. A callback can't move `delivered→undelivered`. Terminal states are immutable. |
| 6 | **`UpdateDraft`:** optimistic concurrency (a stale version gives `ErrConflict`); only drafts are editable. `TransitionCampaign` is guarded. |
| 7 | **`CountsByState`:** correct per channel × state on a mixed dataset. Show the query plan with `EXPLAIN` in the report (index scan expected). |
| 8 | **Queue:** `NewClient` for the worker role starts and stops cleanly against `pgtest`. An insert-only client inserts `SendArgs` in a transaction, the row is visible after commit and absent after rollback. The worker role rejects `RescueAfter < JobTimeout`. `MaterializeArgs` uniqueness: inserting twice yields one job. |
| 9 | **`cmd/app` `run`** in `worker` and `all` roles starts River, serves `/readyz` including `queue`, and shuts down cleanly. |
| 10 | **Gates:** `make test` and `make lint` green. |

**Constraints:**
- New libraries: `github.com/riverqueue/river` v0.51.2, `…/riverdriver/riverpgxv5` v0.51.2 (and the River modules they pull in), and `github.com/google/uuid` (already present after T4a).
- No `time.Sleep` in tests. River offers test helpers (`rivertest`) if useful.
- Doc comments on exports; comments explain why.

**Report format:**
1. The files.
2. Red and green per package.
3. The final `make test` and `make lint`.
4. `EXPLAIN` for `CountsByState`.
5. Deviations.
6. Open questions.
