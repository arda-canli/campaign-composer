## Task T7c: The pacer refuses to send on a slot it is late for

**Goal:** a send never goes out more than `LateTolerance` (default 30 ms) after the slot it was paced for.
- A worker that wakes up late, because the pool was busy, the CPU was starved or a GC pause hit, re-acquires a fresh slot instead of firing late.
- Firing late is what lets a late send land in the same second as later on-time sends, and pushes the arrival count at the provider over the cap.
- With the guard, any two sends' delays differ by at most the tolerance, plus the small fixed time between the pacer's check and the HTTP write.

**Requirements:** S1 (≤100/s per channel, measured at the provider).

**Context:**
- T7b `internal/campaign/pacer`:
  - `Wait` acquires, sleeps `slot − db_now`, then **re-reads the pause** with `stateSQL`, which returns the DB's `clock_timestamp()`.
  - The package doc explains headroom: target 90 for a cap of 100.
- During T3c's run the end-to-end test (`sender/rate_test.go`) saw 102 arrivals in one second, at a machine load average of about 19. It passed when rerun.

**Scope:** `internal/campaign/pacer` only. The `Wait` contract is unchanged (a snooze or 0), so the sender is untouched.

### Behaviour

- New option `LateTolerance time.Duration`: default 30 ms, must be > 0 and < 1 s.
- In `Wait`, after the post-sleep re-read:
  - **Paused** → snooze, as today.
  - Otherwise compute `late = db_now − slot`. If `late > LateTolerance`:
    1. Count `pacer_late_slots_total{channel}`.
    2. Go back to **acquire**: a fresh slot, sleep and re-read, up to `maxReacquire = 3` times in this call.
    3. If still late after that → return a short jittered snooze (10–50 ms).
  - The lost slot is simply skipped, a gap of one interval, which is harmless.
- `pacer_wait_seconds` still observes each sleep.
- Add a metric `pacer_late_seconds{channel}` (a histogram of `late` on every granted slot, including the ones within tolerance). It is the evidence for the README and T12.
- Update the package doc:
  - why lateness, not the slot schedule, is what breaks the cap at the provider
  - how the guard bounds it
  - that the remaining unguarded delay is only the mark-sending write and the HTTP call

### Testability

Lateness is measured on the DB clock. Don't sleep to create it: add a seam (an unexported field set through `export_test.go`) that lets a test substitute the state read after the sleep, returning a fabricated `db_now = slot + 80ms`.

### Acceptance

Show assertion-level red for each row.

| # | Behaviour |
|---|---|
| 1 | **On time:** `late` ≤ tolerance → `Wait` returns 0, and `pacer_late_seconds` observed it. |
| 2 | **Late once:** the first re-read says 80 ms late, the second on time → `Wait` returns 0 after **two** acquisitions. `pacer_late_slots_total` = 1, and two slots were consumed in `channel_throttle`. |
| 3 | **Always late:** late on every re-read → after 1 + 3 acquisitions `Wait` returns a snooze in [10 ms, 50 ms], and the late counter = 4. |
| 4 | **Paused wins:** paused at the re-read → a snooze until the pause ends (existing behaviour), and lateness isn't evaluated. |
| 5 | **Options:** the default is 30 ms, and 0, negative and ≥1 s are errors. |
| 6 | **Rate end to end** (the existing `sender/rate_test.go`, unchanged): run `-count=10` while the rest of the suite runs in parallel (e.g. `go test ./... &` beside it). Report the busiest second per run, and the late-slot counts if you can read them. |
| 7 | **Gates:** the full test command and lint green; `-count=5` on the pacer package. |

**Constraints:**
- No new modules.
- No `time.Sleep` in tests (row 6 is the existing real-time test).
- `-race`.

**Report:**
1. The files.
2. Red and green per row.
3. The row-6 measurements.
4. The final commands.
5. Deviations.
6. Open questions.
