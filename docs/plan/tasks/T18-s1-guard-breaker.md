## Task T18: The send-time guard and the outage breaker (D-022)

**Goal:** close the two S1 defects the load proof found (`docs/load-testing.md`, D1 and D2), exactly as D-022 decides.
- Our own send starts become bounded by construction: **≤ 94 per channel per sliding second**.
- A provider outage can no longer release a burst, and its retries no longer burn River attempts.

**Requirements:** S1, S2 (the unknown-outcome path unchanged), D-022, D-007, D-020.

**Context:**
- `DECISIONS.md` D-022 (authoritative design), `docs/load-testing.md` (the D1 and D2 evidence)
- `internal/campaign/pacer/*`: `Wait`, the post-sleep re-read and late-slot guard, `Pause`, the metrics, the `reread` seam
- `internal/campaign/sender/{run,worker}.go`: order, `settle`, `rateLimited`, `retryOrGiveUp`, snooze paths, `attemptOf`, metrics
- `internal/providerclient/client.go`: the transport, `net.Dialer{Timeout: 5s}`, error classification
- `cmd/app/worker.go`, `docker-compose.yml` (Postgres command)
- Ledger: T7a/T7b/T7c, T16 (attempt numbering by the message's own counter), T12a

**Scope:** `pacer`, `sender`, `providerclient`, `cmd/app` wiring, compose Postgres flags, `docs/load-testing.md` (one factual fix only: the timeouts are dial 5 s and request 10 s), the pacer metrics label fix. **Out of scope:** re-running the load matrix (the orchestrator dispatches that after review), the UI.

### Changes

1. **The slot handle (pacer).**
   - `Wait` returns, alongside the snooze or error, a handle `{slot time, lateness measured at the post-sleep re-read, local monotonic time of that re-read}`. Change the sender's `Pacer` interface minimally (a consumer-side interface).
   - `handle.Late(now)` = lateness + (now − rereadLocal) > tolerance (30 ms, the same constant as the guard).
   - **No DB query** in `Late`.
2. **The post-commit guard (sender).**
   - Immediately before `Send` (after the mark-sending commit), if `handle.Late(clock.Now())`:
     - call `Wait` again, bounded by the pacer's own re-acquire limit;
     - a fresh slot → send;
     - a snooze → revert to `queued` (the existing write) and `JobSnooze`.
   - Count it in a new metric (`sender_post_commit_late_total{channel}`).
   - The attempt counter has already been incremented at mark-sending. Document in `attemptOf`'s comment that a late slot leaves one counted, unsent attempt (no attempt row: nothing was sent).
3. **The derived bound, in code and the doc.** A pure function `MaxStartsPerWindow(rate, headroom, tolerance, rtt)` = ⌈(1000 ms + tolerance + rtt) / step⌉ + 1. The load harness will assert it; put the function where both can use it (pacer package, exported).
4. **Not-sent classification (providerclient).**
   - Dial timeout **300 ms**.
   - A dial error (`*net.OpError` with Op "dial", or a connect deadline before any byte was written) → a typed `NotSentError`.
   - An error after bytes were written stays the existing unknown-outcome error (the S2 retry path, same key).
5. **The breaker (sender).** On `NotSentError`:
   - `pacer.Pause(ch, d)` with d = 1 s, doubling per consecutive not-sent result to a max of 10 s (in-process state per channel, reset on the first success);
   - revert to `queued`;
   - `JobSnooze` until the pause ends: **no River attempt used** (snoozes don't count, T4a).
   - **Half-open probe:** while a channel is in breaker state, exactly one request per process may try after the pause. The others snooze. One in-process flag per channel.
   - Pauses merge with `GREATEST` (existing), so replicas can't compound them.
   - Record the attempt row with outcome `network` and code `not_sent`, so the attempt log stays truthful: it was tried and not sent.
6. **Hygiene.**
   - Compose Postgres `command`: `max_wal_size=4GB`, `checkpoint_timeout=15min` (keep the existing flags).
   - Fix the `pacer_snoozes_total{reason="paused"}` mislabel: only a real pause is "paused".

### Acceptance

Deterministic tests: injected clock, scripted fakes, goroutines synchronised on channels, **no sleeps**. Assertion-level red per row.

| # | Behaviour |
|---|---|
| 1 | **Handle:** with the re-read seam fabricating lateness 0, advancing the fake clock 30 ms → not late, 31 ms → late; the lateness carried over from the re-read is added. |
| 2 | **Guard:** a fake store whose `TransitionMessage(sending)` advances the clock 135 ms → `Wait` called twice, `Send` once, start − slot ≤ tolerance. Variant: the second `Wait` snoozes → `Send` not called, state back to `queued`, `JobSnooze`, attempts +1 once, no attempt row, counter +1. |
| 3 | **Bound:** a fuzz/property test generates a slot lattice, perturbs each start by any delay in [0, tolerance + rtt], and asserts every sliding 1 s window ≤ `MaxStartsPerWindow`; at defaults it is 94 (pin it). |
| 4 | **Classification:** a fake `DialContext` timing out → `NotSentError`; a failure after the request was written → unknown-outcome (not `NotSent`); a config test pins `Dialer.Timeout == 300ms`. |
| 5 | **Breaker:** a scripted Sender gives not-sent ×3 then success → `Pause` called with 1 s, 2 s, 4 s; no job error; reset after success; River attempt not consumed (the job snoozes); the half-open flag admits exactly one concurrent probe; the other channel is unaffected. |
| 6 | **Existing behaviour unchanged:** the full sender and pacer suites, including `TestRate_TheCapHoldsEndToEndThroughRiver` and the River e2e with faults (T16 row 4: attempt rows == `messages.attempts`, now also with not-sent rows), and the duplicate tests. |
| 7 | **Metrics:** the label fix; the new counters registered and incremented. |
| 8 | **Gates:** full Go suite with `-race` (exit 0), lint 0, `make smoke` passes (`make down` after; the Docker project is yours alone now; don't touch other projects). |

**Report:**
1. The files.
2. Red and green per row.
3. The commands with exit codes.
4. Deviations.
5. Open questions.
