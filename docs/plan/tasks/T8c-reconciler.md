## Task T8c: Reconcile messages whose delivery callback never arrived

**Goal:**
- A leader-only periodic job finds messages stuck in `accepted` (their final callback is lost: the dispatcher gave up after 8 tries, or the api was down), asks the provider for their status, and applies the answer exactly like a callback.
- Without it, a single lost callback keeps a campaign `sending` forever, because the completion sweep waits on every message.

**Requirements:** F5 (live tracking is complete and correct), S2 (exactly-once application), T1.

**Context:**
- `docs/plan/backend-plan.md` §3.9.
- **T8a:**
  - `store.ApplyDeliveryEvent(ctx, DeliveryEvent)` is exactly-once: guarded move, event row, NOTIFY.
  - `completer` is the model for a periodic job (unique by period, `RunOnStart`).
- **T4a:** `providerclient.Get(ctx, providerMessageID) (contract.Message, error)`; `contract.Message.Status` is `accepted|delivered|undelivered`, plus `ErrorCode` and `UpdatedAt`.
- **T6c/T6d:** `cmd/app` worker wiring: `registerWorkers`, `queueOptions(...).PeriodicJobs`, config loading, errors listed together.

**Scope:**
- `internal/campaign/migrations/00005_accepted_index.sql`
- `internal/campaign/store/reconcile.go` + tests
- New package `internal/campaign/reconciler`
- Wiring in `cmd/app` (worker role) and `docker-compose.yml` / `.env.example` (the new env vars only)

**Out of scope:**
- The live hub.
- The provider.
- The approval/materialise code.

### Store

- **Migration 00005:** a partial index `messages (channel, accepted_at) WHERE state = 'accepted'`, so the stuck query never scans the table.
- `StuckAccepted(ctx, ch domain.Channel, acceptedBefore time.Time, limit int) ([]StuckMessage, error)`:
  - returns `{ID, CampaignID, ProviderMessageID, AcceptedAt}`
  - for messages in `accepted` with `accepted_at < acceptedBefore` and a non-empty provider ID
  - oldest first, at most `limit`
  - An `EXPLAIN` test (20k rows, a few stuck) shows the partial index and no seq scan.

### Reconciler

```go
type Provider interface { Get(ctx context.Context, id string) (contract.Message, error) } // *providerclient.Client
type Options struct {
    Store      Store                                   // StuckAccepted + ApplyDeliveryEvent
    Providers  map[domain.Channel]Provider             // both required
    Clock      clock.Clock
    StuckAfter time.Duration                           // default 2m: well past the mock's max delivery delay (3s) + the dispatcher's retries (~2 min total)
    Batch      int                                     // default 200 per channel per run
    Parallel   int                                     // default 4 concurrent GETs per run
    Log        *slog.Logger
    Registerer prometheus.Registerer
}
func NewWorker(o Options) (*Worker, error)              // river.Worker[ReconcileArgs], Kind "message.reconcile"
func PeriodicJob(every time.Duration) *river.PeriodicJob // default 30s, RunOnStart, unique by period (floor 1s)
```

For each channel, on each run:
1. `StuckAccepted(ch, now − StuckAfter, Batch)`.
2. For each message, `Get` its provider ID, with at most `Parallel` in flight. The outcomes:
   - **`delivered` / `undelivered`:** `ApplyDeliveryEvent` with:
     - `EventID = "reconcile:" + messageID + ":" + status`
     - `ProviderMessageID`, the `ErrorCode` (undelivered only)
     - `OccurredAt = UpdatedAt`

     Count the result (`applied` / `stale` / `duplicate`). A real callback that arrives later carries a different event ID, finds the message terminal, and is `stale`: still exactly one effect.
   - **Still `accepted`:** leave it. Metric `still_accepted`.
   - **404 / `RejectedError`:** log a warning with the IDs only. Metric `missing`.
   - **`UnavailableError`:** stop this channel's run, because the provider is down; the next run retries. Metric `unavailable`.
3. A store error fails the run with `river.JobCancel` (the next tick retries, as in `completer`).
4. **Metrics:**
   - `reconcile_checked_total{channel,result}`
   - `reconcile_stuck{channel}` (gauge: how many were found in the last run)

### Wiring (`cmd/app`, worker role)

- Register the worker and `PeriodicJob(RECONCILE_INTERVAL)`.
- Reuse the two `providerclient`s already built for the sender.
- Config: `RECONCILE_INTERVAL` (default 30s, ≥ 1s) and `RECONCILE_STUCK_AFTER` (default 2m, ≥ 10s), validated with the rest.
- Compose passes both through (blank = default), and `.env.example` documents them.

### Acceptance

Use the real Postgres (`pgtest`, `campaigntest`), fake providers, an injected clock, River for the periodic test, and no sleeps. **Show assertion-level red for each row** (stub first).

| # | Behaviour |
|---|---|
| 1 | **Store:** only `accepted` messages older than the cutoff with a provider ID come back, oldest first, limited. Other states, newer messages and other channels are excluded. The `EXPLAIN` test uses the partial index. |
| 2 | **Delivered:** a stuck message the provider reports `delivered` → applied. The message is `delivered`, an event row `reconcile:…` exists, and one notification is sent. |
| 3 | **Undelivered:** the provider's error code is stored. |
| 4 | **Late real callback:** after reconciling, a real callback (different event ID) for the same message is `stale`, and the message is unchanged. Run the reconcile twice → the second run is `duplicate` or finds nothing. |
| 5 | **Still accepted / 404 / unavailable:** handled as specified. Unavailable stops that channel, but the other channel still runs. |
| 6 | **Bounds:** with 500 stuck messages, one run checks `Batch` (200) per channel, with at most `Parallel` (4) concurrent GETs; observe the peak in-flight count in the fake. |
| 7 | **The campaign completes:** a `sending` campaign whose last message was stuck → after reconcile + the completion sweep → `completed` (an integration test using the real `completer.Worker.Work`). |
| 8 | **Periodic job:** the interval, `RunOnStart`, uniqueness. The worker-role wiring registers it (config + wiring test, as T6c/T6d did). Config errors are listed together. |
| 9 | **Gates:** the full test command, lint and `docker compose config -q` green. |

**Constraints:**
- No new modules.
- No `time.Sleep` in tests.
- `-race`.
- Never log addresses.

**Report:**
1. The files.
2. Red and green per row.
3. The final commands.
4. Deviations.
5. Open questions.
