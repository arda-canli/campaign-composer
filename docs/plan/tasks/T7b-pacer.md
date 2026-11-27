## Task T7b: Pacer (100/s per channel, global) and the channel-wide pause on 429

**Goal:**
- Every send on a channel takes a slot from one Postgres row per channel, so the whole system, however many worker processes it has, never exceeds the channel's rate (S1).
- A 429 pauses the whole channel for `Retry-After`. Slots reserved before the 429 don't fire into the paused provider.

**Requirements:** S1 (≤100 msg/s per channel, async queue), S2 (honour 429 / `Retry-After`), T1 (metrics).

**Context:**
- `docs/plan/backend-plan.md` §3.3 and §3.4. They are the approved design, including the advisor's fixes: no burned slots, re-read after sleep, sleep as a DB-relative duration.
- **T7a:** `internal/campaign/sender`.
  - The `Pacer` seam: `Wait(ctx, ch) (snooze, err)`, with `NoPacer` as the default.
  - `run.rateLimited` puts the message back to `queued` and snoozes.
  - Everything that can decide *not* to send (dedupe, consent, tries, render) already runs **before** `Wait`.
- **T6a/T8a:** campaign migrations 00001–00003, `pgtest`, `campaigntest`.

**Scope:**
- New package `internal/campaign/pacer`.
- `internal/campaign/migrations/00004_channel_throttle.sql`.
- `internal/campaign/sender`:
  - `Pacer` gains `Pause`
  - `NoPacer.Pause` is a no-op
  - `rateLimited` calls `Pause`
  - a new metric

**Out of scope:**
- Wiring into `cmd/app` (T6b does it).
- `docker-compose.yml` and `.env.example`: report the env vars instead.
- The mock's own limiter (T4b).
- Don't edit `domain`, `queue`, `store`, `approval`, `cmd/*`.

### Schema (00004)

```sql
CREATE TABLE channel_throttle (
    channel      text        PRIMARY KEY CHECK (channel IN ('sms','email')),
    next_slot    timestamptz NOT NULL DEFAULT '-infinity',
    paused_until timestamptz NOT NULL DEFAULT '-infinity'
) WITH (fillfactor = 50);   -- every send updates one of two rows: keep the updates HOT
INSERT INTO channel_throttle (channel) VALUES ('sms'), ('email');
```

Add a Down migration.

### Contract

```go
package pacer

type Options struct {
    Pool       *pgxpool.Pool
    RatePerSec map[domain.Channel]int  // the hard cap per channel (S1); default 100 each; 1..10000
    Headroom   float64                 // default 0.05: target rate = cap × (1 − headroom), see below
    Horizon    time.Duration           // default 500 ms: how far ahead a slot may be reserved
    Sleep      func(ctx context.Context, d time.Duration) error // default: timer + ctx; tests inject
    Rand       func() float64          // jitter source, [0,1); default math/rand/v2
    Log        *slog.Logger
    Registerer prometheus.Registerer
}
func New(o Options) (*Pacer, error)
func (p *Pacer) Wait(ctx context.Context, ch domain.Channel) (snooze time.Duration, err error) // implements sender.Pacer
func (p *Pacer) Pause(ctx context.Context, ch domain.Channel, d time.Duration) error            // implements sender.Pacer
```

**Headroom (why the default target is 95/s).** Slots are spaced exactly `1 s / target`. Send times are slot time plus scheduling delay, and the delays differ, so with a target of exactly 100/s one late send from the previous second can push a sliding 1-second window, as measured at the provider, to 101. A 5% headroom leaves about 50 ms of slack. The **cap** is the requirement and the **target** is how we guarantee it. Put this reasoning in the package doc.

### `Wait`, in order

1. **Acquire** in one statement, as in plan §3.3. `interval = 1s / target` and `horizon` are parameters; time comes from `clock_timestamp()` and never from Go's clock. It returns `slot` (NULL when not granted), `paused_until`, `next_slot` and `db_now`.
2. **Not granted** (the horizon is full, or the channel is paused): return `snooze = max(paused_until, next_slot − horizon) − db_now + jitter`. Jitter is uniform in `[0, min(100 ms, 20% of the wait))`, with a floor of 10 ms, so a pause ending doesn't release a herd.
3. **Granted:** `Sleep(slot − db_now)` when positive. **Durations only**, so host clock skew can't matter. If ctx ends, return `ctx.Err()`; the slot is simply lost.
4. **Re-read** the pause: `SELECT paused_until, clock_timestamp() …` by primary key. If the channel is paused now, return `snooze = paused_until − now + jitter`. A slot reserved before a 429 never fires into a paused provider.
5. Return `(0, nil)`. The caller sends now.

### `Pause`

```sql
UPDATE channel_throttle SET paused_until = GREATEST(paused_until, clock_timestamp() + $d) WHERE channel = $1
```

- A shorter pause never shortens a longer one.
- When the pause ends, `next_slot` resumes from `paused_until` (step 1's `GREATEST`), so there is no burst.

### Sender changes (`internal/campaign/sender`)

- `Pacer` interface: add `Pause(ctx, ch, d) error`. `NoPacer.Pause` returns nil.
- `rateLimited`: **first** `Pause(bookkeeping ctx, channel, retryAfter)`. A failure is logged and not fatal; the job still snoozes. Then requeue and snooze as today.
- Metric `sender_channel_paused_total{channel}`.
- `Timeout(job)` needs no override: 45 s easily covers horizon + consent (3 s) + provider (10 s). Say so in a comment.

### Metrics (pacer)

- `pacer_wait_seconds{channel}` (histogram of the sleep)
- `pacer_snoozes_total{channel,reason}`, where `reason` is `horizon` or `paused`
- `pacer_slots_total{channel}`

### Acceptance

Unit-level tests use real Postgres (`pgtest`) and an injected `Sleep` that records durations and returns at once. Expose the acquire step for tests through `export_test.go` if needed. **Show assertion-level red for each row:** stub first so tests compile, then fail on behaviour.

| # | Behaviour |
|---|---|
| 1 | **Spacing:** 50 sequential acquisitions on one channel get slots exactly `interval` apart (the DB's microseconds), the first at `db_now` or just after. |
| 2 | **Global under concurrency:** 20 goroutines × 25 acquisitions on one channel. Every granted slot is distinct, the sorted gaps are all ≥ `interval`, and **no 1-second window holds more than `floor(target)` slots**. Requests that weren't granted got `snooze > 0`, consistent with `next_slot − horizon`. |
| 3 | **Horizon:** with `next_slot` already `horizon` ahead, the next request isn't granted, and its snooze is within `[wait, wait + jitter bound]`. |
| 4 | **Pause:** `Pause(1s)` → the next request isn't granted, with snooze ≥ the remaining pause. A later `Pause(200ms)` doesn't shorten it. After the pause, the first slot is ≥ `paused_until`, and the next ones are spaced by `interval` (no burst). |
| 5 | **Re-read:** a request is granted, and *during its sleep* (the injected `Sleep` calls `Pause`) the channel is paused → `Wait` returns a snooze ≥ the pause, so the caller doesn't send. |
| 6 | **Channels are independent:** pausing SMS doesn't affect email slots. |
| 7 | **ctx:** a cancelled ctx during the sleep → `ctx.Err()`. |
| 8 | **Sender + real pacer:** a 429 from the fake provider → `Pause` was called with `RetryAfter`, and a second message's job on that channel then snoozes (`snoozed_pacer`) instead of calling the provider. |
| 9 | **Rate, end to end** (real time, the one slow test, about 7 s): a real River client, the sender, the real pacer at cap 100 (target 95), and a fake provider that records arrival times on the real clock. 600 SMS + 600 email messages. **Per channel, no sliding 1-second window over 100 arrivals**, overall throughput ≥ 85/s per channel, and every message `accepted` once. Waiting is on River's event subscription; the test itself never sleeps. |
| 10 | **Options:** defaults, bounds and validation errors (rate out of range, headroom outside [0, 0.5), horizon ≤ 0). |
| 11 | **Gates:** the full test command and `golangci-lint run ./...` green; `-count=5` on #2 and #5. |

**Constraints:**
- No new modules.
- No `time.Sleep` in tests: only the pacer's own sleeper, in #9.
- `-race`.

**Report:**
1. The files.
2. Red and green per row.
3. The final commands.
4. The env vars to add (`SMS_RATE_PER_SEC`, `EMAIL_RATE_PER_SEC`, `PACER_HEADROOM`, `PACER_HORIZON`).
5. Deviations.
6. Open questions.
