## Task T8b: Live status hub and SSE stream (the dashboard feed)

**Goal:**
- Every api process keeps **one** `LISTEN campaign_events` connection.
- For each campaign someone is watching, it pushes a full status snapshot over SSE: the campaign status plus message counts per channel and state.
- Pushes are debounced to at most 4 a second per campaign. The counts query runs **once per campaign per tick**, however many browsers watch it.

**Requirements:** F5 (live tracking), T1.

**Context:**
- `docs/plan/backend-plan.md` §3.9 and D-005 (NOTIFY-driven SSE, approved).
- **Who notifies `campaign_events`** (`store.CampaignEventsChannel`, payload = campaign id):
  - `TransitionCampaign` on every status change (T6c)
  - an applied delivery callback (T8a)
  - the completion sweep (T8a)
- **The send worker does not notify.** Its `sending` / `accepted` / `failed` / `skipped` moves are deliberately silent: a NOTIFY per send would serialise commits (T8a measured about 17% on callbacks). So the hub also **re-reads active campaigns on a slow heartbeat**.
- **Store:** `GetCampaign(ctx, id)` and `CountsByState(ctx, id)` (index-only; returns every channel and state zero-filled).
- **T1 follow-ups:**
  - SSE handlers must extend the write deadline per write (`http.ResponseController`) and end on server shutdown.
  - `httpx` problem documents for errors before the stream starts.

**Scope:** new package `internal/campaign/live` (the hub and the SSE handler).

**Out of scope:**
- Mounting the route in `cmd/app` (T6b).
- Authentication (Gate B pending; T6b applies it).
- The UI.
- Don't edit `store`, `domain`, `cmd/*`, `docker-compose.yml` or `.env.example`. If you need a store method, report it rather than adding it.

### Contract

```go
package live

type Store interface { // *store.Store satisfies it
    GetCampaign(ctx context.Context, id uuid.UUID) (domain.Campaign, error)
    CountsByState(ctx context.Context, id uuid.UUID) (domain.Counts, error)
}
type Options struct {
    Pool       *pgxpool.Pool   // the hub acquires ONE connection for LISTEN and holds it
    Store      Store
    Clock      clock.Clock
    Debounce   time.Duration   // default 250ms: at most 4 pushes/s per campaign
    Heartbeat  time.Duration   // default 2s: re-read active campaigns even without a notification
    KeepAlive  time.Duration   // default 15s: SSE comment line so proxies keep the stream open
    MaxSubscribers int         // default 1000 per process; beyond it → 503
    Ticker     func(d time.Duration) (<-chan time.Time, func()) // injected for tests; default time.NewTicker
    Log        *slog.Logger
    Registerer prometheus.Registerer
}
func NewHub(o Options) (*Hub, error)
func (h *Hub) Run(ctx context.Context) error            // LISTEN loop + ticker; returns when ctx ends
func (h *Hub) Subscribe(ctx context.Context, id uuid.UUID) (<-chan Snapshot, func(), error)
func (h *Hub) Handler() http.Handler                     // GET /v1/campaigns/{id}/live
func (h *Hub) Close()                                    // ends every stream (shutdown)

type Snapshot struct {
    CampaignID     uuid.UUID            `json:"campaign_id"`
    Status         domain.CampaignStatus `json:"status"`
    Version        int                  `json:"version"`
    Counts         domain.Counts        `json:"counts"`          // channel → state → n
    Totals         map[string]int       `json:"totals"`          // per state across channels
    MaterializedAt *time.Time           `json:"materialized_at"`
    CompletedAt    *time.Time           `json:"completed_at"`
    FailureReason  string               `json:"failure_reason,omitempty"`
    At             time.Time            `json:"at"`              // when this snapshot was read
}
```

### Behaviour

1. **One LISTEN connection.**
   - `Run` acquires a pool connection, runs `LISTEN campaign_events` and loops on `WaitForNotification`.
   - **On error** (the connection was killed, the network dropped), it releases the connection and reconnects with backoff (100 ms ×2, cap 5 s, jitter), then marks **every watched campaign dirty**, because notifications sent while disconnected are lost.
   - Notifications for campaigns nobody watches are ignored.
2. **Debounce and shared reads.**
   - A notification marks the campaign dirty.
   - On each tick (every `Debounce`), every dirty, watched campaign is read **once**: `GetCampaign` + `CountsByState`.
   - The snapshot fans out to all of that campaign's subscribers.
   - A slow subscriber never blocks the others: each has a buffer of 1 that keeps only the latest snapshot.
3. **Heartbeat.** Every `Heartbeat`, each watched campaign whose last-read status is `approving` or `sending` is marked dirty. This covers the worker's silent transitions. Finished campaigns (`completed`, `failed`) are not re-read.
4. **Subscribe** sends the current snapshot at once (one read), then the changes. The unsubscribe function removes the subscriber, and the campaign stops being watched with its last subscriber.
5. **SSE handler:**

   | Case | Response |
   |---|---|
   | id not a UUID | 404 problem, before the stream starts |
   | unknown campaign | 404 problem, before the stream starts |
   | over `MaxSubscribers` | 503 problem, before the stream starts |
   | otherwise | the stream |

   For the stream:
   - Headers: `Content-Type: text/event-stream`, `Cache-Control: no-store`, `X-Accel-Buffering: no`.
   - An initial `retry: 2000`, then `event: status` + `data: <Snapshot JSON>`, flushed per event.
   - A keep-alive comment every `KeepAlive`.
   - **The write deadline is extended before every write** (`http.ResponseController.SetWriteDeadline`), so the server's `WriteTimeout` doesn't kill a long stream.
   - The stream ends cleanly when the client disconnects, when `Close` runs, or when the hub's `Run` ctx ends.
6. **Metrics:**
   - `live_subscribers` (gauge)
   - `live_campaigns_watched` (gauge)
   - `live_reads_total`
   - `live_pushes_total`
   - `live_listen_reconnects_total`
   - `live_notifications_total{watched}`
7. **Logs:** campaign IDs only; nothing about recipients.

### Acceptance

Use the real Postgres (`pgtest` with the campaign migrations, and `campaigntest` fixtures), injected tickers that the test fires by hand, and `httptest.Server` for SSE, never `ResponseRecorder`, so flushing and deadlines are real. Use `goleak`, and **no sleeps**. **Show assertion-level red for each row** (stub first).

| # | Behaviour |
|---|---|
| 1 | **Notify → push:** a subscriber gets the initial snapshot. `pg_notify('campaign_events', id)` + one debounce tick → a new snapshot with the changed counts. |
| 2 | **Debounce:** 50 notifications for one campaign between two ticks → **one** read and one push per subscriber. |
| 3 | **Shared read:** 5 subscribers on one campaign → one read per tick, and all 5 get the same snapshot. |
| 4 | **Heartbeat:** a `sending` campaign whose messages change **without** any notification (update rows directly) → after the heartbeat tick plus a debounce tick, the subscriber sees the new counts. A `completed` campaign is not re-read on heartbeat. |
| 5 | **Reconnect:** kill the hub's LISTEN backend (`pg_terminate_backend`) → `live_listen_reconnects_total` = 1. The watched campaign is re-read without any notification, and later notifications work again. |
| 6 | **Slow subscriber:** a subscriber that never reads doesn't block another's pushes; when it finally reads, it gets the **latest** snapshot. |
| 7 | **SSE end to end:** a real `httptest.Server` with a short `WriteTimeout` (e.g. 300 ms). A client reads the initial event, then events after two notifications, and stays connected **beyond the WriteTimeout** (the deadline is extended). The headers are right, and the keep-alive comment is emitted on its tick. |
| 8 | **SSE errors:** a bad UUID → 404; an unknown campaign → 404; over `MaxSubscribers` (set it to 1) → 503. All are problem documents. |
| 9 | **Cleanup:** client disconnect → the subscriber is removed and the gauge goes back to 0. `Close` → every open stream ends; after `Run`'s ctx ends, goroutines exit (`goleak`). |
| 10 | **Gates:** the full test command and `golangci-lint run ./...` green; `-count=5` on #2, #5 and #7. |

**Constraints:**
- No new modules.
- `-race`.
- No `time.Sleep` in tests: drive time with the injected tickers and wait on channels with deadlines.

**Report:**
1. The files.
2. Red and green per row.
3. The final commands.
4. What T6b must mount and configure.
5. Deviations.
6. Open questions.
