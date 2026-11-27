## Task T12a: Load proof end to end: clean, with faults, chaos, and many live viewers

**Goal:** the evidence the user said reviewers care about most. Run the real stack (`docker compose`) at scale and **prove S1 and S2 under load**:
- no 1-second window above 100 sends per channel, measured **at the provider**
- no recipient messaged twice
- every message ends in one final state
- no consent violation

These must hold clean, with injected faults, and through crashes. Measure what it costs. Publish everything a skeptical reviewer would ask for.

**Read §"Amendments after the advisor's review" at the end first: it overrides the table above it.**

**Requirements:** S1, S2, A2, F4, F5, T1; `docs/plan/backend-plan.md` §6, runs 2, 3, 5 and 6 (runs 1 and 4 are T12b); D-020 (the attempt write's cost); the user's emphasis (ledger 2026-11-25).

**Context:**
- `docs/plan/backend-plan.md` §6 (the approved plan; follow it, and report every deviation).
- **The stack:** `docker-compose.yml`, `make up` / `make smoke`, `test/smoke` (how to drive the API through nginx).
- **Observables:**
  - provider `GET /v1/stats?campaign_id=` (`duplicate_recipients`, `max_per_recipient`, `max_in_any_second`, replays)
  - campaign `GET …/stats` (states, `retries_by_cause`, `replays`, `timing`, `rate`)
  - the `message_attempts` rows (T16)
  - Prometheus `/metrics` on each service's internal port: reach it with `docker compose exec` or a throwaway container on the network; **don't publish ports**
- **The mock's knobs:** `.env.example` (`MOCK_FAULTS`, `MOCK_FAULT_*`, `MOCK_RATE_LIMIT`, `MOCK_*`), plus the pacer env (`SMS_RATE_PER_SEC`, `PACER_HEADROOM`).
- **The CRM seed size:** `cmd/crm seed` (check how to seed ≥ 100,000 customers; T4b proved a 100k seed). A big audience can come from a broad rule or the customer condition. Choose, and say how.
- **Environment caveats** (`ledger.md`): Docker VM 4 CPUs / 3.8 GB, shared with another project's containers. Old Compose v2.15.

**Scope:**
- `test/load/` (Go harness, build tag `load`)
- `make load-*` targets
- an optional compose override file for load (`compose.load.yml`: env only, e.g. a bigger seed, faults; no new services unless needed, and say why)
- `docs/load-testing.md` + `docs/load-testing/` (raw data: JSON/CSV, charts as SVG)
- the README summary paragraph (as proposed text in the report; the orchestrator edits the README)

**Out of scope:** product code changes. **If a run finds a defect, stop and report it with the evidence. Do not fix product code in this task.**

### Runs

Each run: reset the stack (`down -v`, `up`), seed, warm up, then run **3 times**. Record:
- the hardware and Docker VM resources
- Postgres settings (`SHOW ALL` subset: `shared_buffers`, `max_connections`, `synchronous_commit`, `fsync`)
- the image digests
- the seeds and the git commit

| Run | What | Assert | Measure |
|---|---|---|---|
| **R2 clean** | 50,000 recipients per channel (100,000 messages), `MOCK_FAULTS=off` | (a) **provider-measured** `max_in_any_second` ≤ 100 per channel, plus our own per-second series from `message_attempts.started_at` (sliding window) ≤ 100; (b) every message terminal, and the states sum to the total; (c) `duplicate_recipients` = 0, `max_per_recipient` = 1; (d) no message sent to a recipient without that channel's consent at send time (join attempts to the CRM's consent state as of the send; say how) | drain time; throughput per channel (mean, p5 of per-second); queue lag (River `available` over time); attempt-insert cost (compare against T16's smoke baseline, and say how it was isolated); Postgres CPU and connections |
| **R3 faults** | R2's size, with 3% 503, 1% ack-lost, 0.2% random 429, **and** `MOCK_RATE_LIMIT` below the pacer target on one channel, so real 429s and channel pauses happen | as R2 | replays by cause (from `message_attempts` and the provider's counters), pause count and total paused time (from `pacer_*` metrics or attempts), throughput while unpaused, retries by cause, attempts per message distribution |
| **R5 chaos** | R2's size; mid-send `docker compose kill -s SIGKILL worker`, restart after 10 s; then the same for `sms-service`; then `api` (a live viewer must reconnect) | as R2, and the campaign completes | recovery time per kill (from kill to the throughput back at ≥ 80% of the target); rescue lag (`RESCUE_STUCK_AFTER`); ghosts (messages left `sending`/`accepted` at the end: must be 0 after the reconciler) |
| **R6 viewers** | 1,000 concurrent SSE clients on `GET …/live` (through nginx) during an R2-sized send; plus 20 concurrent compose runs on the demo LLM before the send | the send's assertions still hold; every viewer gets the final `completed` snapshot; no 5xx from nginx/api | api CPU and memory, the snapshot fan-out latency (server `at` to client receipt, p50/p95), compose p95, nginx errors |

**Harness:**
- **Go, run from the host**, driving the API through nginx like the smoke test.
- **Viewers:** goroutines with a streaming reader. **Client file-descriptor limits:** raise them or say why not.
- **Output:** JSON per run plus one aggregate, CSV series, and SVG charts generated by the harness (per-second sends per channel with the 100/s line; queue depth; for R5 the throughput with the kill marks).
- **The R2/R3 assertions are code:** the harness exits non-zero on a violation.

**Report doc (`docs/load-testing.md`):**
1. What was run and why (the requirement each run proves).
2. The setup.
3. **The results table:** 3 runs each, with min/median/max.
4. Charts.
5. **The honest limits:** a shared laptop VM, a non-durable Postgres if so, what would change on real hardware.
6. Defects found, if any.
7. How to reproduce it (`make load-r2` …).

### Acceptance

| # | Behaviour |
|---|---|
| 1 | The harness builds under `-tags load`; excluded from `make test`; linted. |
| 2 | R2 ×3, R3 ×3, R5 ×1 per kill target, R6 ×1, all with the assertions passing, **or** a defect report with evidence (then stop, as above). |
| 3 | Raw data and charts committed under `docs/load-testing/` (each file reasonably small; sample long series). |
| 4 | `docs/load-testing.md` complete; a README paragraph proposed. |
| 5 | Gates: `make test`, `make lint` still green. The stack is left down (`make down`); other Docker projects are untouched. |

**Constraints:**
- No new Go modules unless essential (justify).
- Don't publish extra ports.
- Never touch other Docker projects on this host.
- Don't prune caches.

**Report:**
1. The files.
2. Run-by-run results (the assertion values).
3. The commands.
4. Deviations from §6, each with its reason.
5. Defects found.
6. Open questions.

### Amendments after the advisor's review (2026-11-27); these override the sections above

The orchestrator verified the code facts below.

1. **What each S1 series measures.**
   - **The provider's `accepted_at`** is stamped *after* the mock's latency sleep (`service.admit` → `mock.pause`, then `newRecord`). With faults on, each stamp carries up to 100 ms of independent jitter, which can hide or invent a breach.
     - In R3, set `MOCK_LATENCY_MIN = MOCK_LATENCY_MAX` (a constant shift keeps every window count).
     - It counts **stored messages**: 429- and 5xx-refused requests excluded, replays adding no row.
   - **`message_attempts.started_at`** (pre-HTTP, the worker's clock) is the arrival-side series. It counts **requests**, including 429s, 5xx and replays, all of which are paced.
   - Both must be ≤ the cap, and the doc says what each counts.
2. **Negative controls: the detector must be shown to work.**
   - Assert provider `accepted` == the app's messages at accepted-or-beyond (exact in R2), and > 0. A wrong `campaign_id` returns zeros, and every assertion would pass vacuously.
   - Run **one deliberate breach** (`SMS_RATE_PER_SEC=130`, with the harness still asserting 100), and **post one extra key by hand** for a seeded recipient with the campaign tag. **Both must trip the harness.**
   - Publish these as "the detector works".
3. **S1 is per channel.**
   - Assert it on the **channel-wide** (unfiltered) `max_in_any_second`: warm-up and R6's compose campaigns share the stack. Use per-campaign stats only for duplicates.
   - Assert channel-wide stored messages == Σ per-campaign (untagged rows would be invisible to the duplicate count).
4. **R2 is truly clean:**
   - `MOCK_RATE_LIMIT=10000` as well as `MOCK_FAULTS=off`. The 120/s limiter (burst 12) can 429 a bunch of paced slots and cause a 1 s pause.
   - Assert `rate_limited.limiter == 0`.
5. **The consent assertion (d) as a real test.** The CRM keeps only the current consent. Instead:
   - Choose a subset K (~1%, consented on both channels).
   - PATCH their consent off at ~30% progress (`PATCH /v1/customers/{id}/consents` on the CRM).
   - Take T_rev from the CRM's `consents.updated_at` (the VM clock).
   - **Assert:** each k ∈ K is either `skipped/consent_revoked` with no provider row, or has a provider row with `accepted_at ≤ T_rev + G`, where G ≈ 20 ms batch window + 500 ms horizon + 30 ms tolerance + latency ≈ 0.6 s (state the G you use). There are zero rows after.
   - Report the max lag.
   - Also join **every** provider row to the CRM's consent flag at approval (the approve-time filter).
   - **Count, don't fail,** the known ack-lost→revoke edge ("skipped in the app, provider row before T_rev"; see `sender/run.go`).
6. **R5: the provider kill vs the retry budget.**
   - The sender has `MaxAttempts` 6, base 1 s × 2, full jitter. Only 429 pauses a channel, so a 10 s provider outage can exhaust some messages' attempts.
   - **Assert that the count of messages `failed` with `provider_unavailable` (or any network/unavailable code) is 0.** If it isn't, that is a **defect**: stop and report it with the numbers. The orchestrator will propose the fix (for example, pause the channel on consecutive connection failures).
7. **R5 definitions:**
   - Trigger each kill at a stats threshold (30% accepted).
   - Snapshot `sending` and River `running` at the kill, and assert > 0 (else the kill is vacuous).
   - **Recovery:** throughput back to ≥ 80% of **the run's own pre-kill median**.
   - **"Completed within D"** subsumes ghosts, with D = drain + the 60 s rescue + 2 min reconcile + slack. Report rescued jobs, `reconcile:*` events, and `status_unknown` = 0.
   - **The api kill:** 502s are expected. Each viewer must reconnect and get a snapshot with `at` after the restart, then `completed`. Count connection errors, not only 5xx.
8. **R6 sits on the hub cap:**
   - `live.DefaultMaxSubscribers = 1000` per process. Use **990 viewers** (the harness's own observer is one more), or raise the limit if an env var exists. Say which.
   - nginx's default `worker_connections` (1024 × workers) and 2 connections per viewer may bind first. Count refused connections, and say what bound.
9. **Statistical honesty:**
   - n = 3, so report min/median/max only across runs; per-second series (~550 samples) support p5.
   - Phrase S1 as "0 of ~N sliding windows over 100 in 3 runs, margin X", not "never".
   - Unsupportable on this host, so don't claim them: absolute throughput above 100/s, replica scaling, the durability cost.
   - Log the load average and the other project's container CPU (`docker stats`) per run.
   - Fix and record `MOCK_FAULT_SEED` and the harness seeds.
10. **Budget and details:**
    - R3's limited channel at L ≈ 85 (not 70: every 429 pauses 1 s, so L = 70 vs a 90 target gives ~23/s), or fewer recipients. State the run time.
    - Report the actual N per channel (consent ≈ 80% SMS / 70% email).
    - Define drain as approve → last `accepted_at` **and** approve → `completed` (the second adds the mock lifecycle and callbacks).
    - Dropping §6's rate floor is a deviation; list it.
    - Log in once and share the cookie (the login throttle is per client).
    - The `at` → receipt latency crosses the host/VM clocks: run the viewers in a container on the network, or measure and subtract the offset.

### Re-run after the fix (T12a-2, 2026-11-28): the full matrix on D-022's code

The first runs found D1 and D2. T18 (D-022) fixed them. Now run **the full matrix**: the negative controls, R2 ×3, R3 ×2, R5 with each target (worker, sms-service, api) at full size, R6 ×1. **Keep the first runs' D1/D2 evidence in the doc as a "before" section.** That history is the story: found, fixed, proven.

New assertions in the harness:
1. **The sender-side bound:** the busiest sliding window of `message_attempts.started_at` per channel ≤ `pacer.MaxStartsPerWindow(rate, headroom, DefaultLateTolerance, rtt)`.
   - Measure rtt: the p99 of the pacer's re-read, from its metrics or a small probe, and report it.
   - The provider's window stays ≤ 100.
2. **The guard did the work:** report `sender_post_commit_late_total` and `pacer_late_slots_total` per run. If stalls happened (any late slot), the counters must be > 0. If none happened, say so: the run then proves the bound, but not the guard.
3. **Postgres:** record whether the server log shows "checkpoints are occurring too frequently". Add `max_wal_size` and `checkpoint_timeout` to the recorded settings in `test/load/env.go`.
4. **R5 sms-service kill (10 s), at full size:**
   - the provider's window ≤ 100
   - `sender_not_sent_total` > 0 and `sender_channel_paused_total` > 0 for SMS
   - 0 failed messages
   - no River job above 2 attempts on SMS
   - the email channel's throughput unaffected (fairness: report its rate during the outage)
   - recovery time from the service's return to ≥ 80% of the pre-kill median
5. **The S1 claim in the doc** uses D-022's honest wording, filled with the measured numbers.

Gates afterwards: `make test`, `make lint` exit 0. The stack down; other projects untouched. Report as before, plus a before/after table for S1.
