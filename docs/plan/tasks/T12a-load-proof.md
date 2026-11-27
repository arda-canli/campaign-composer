## Task T12a: Load proof end to end: clean, with faults, chaos, and many live viewers

**Goal:** the evidence the user said reviewers care about most. Run the real stack (`docker compose`) at scale and **prove S1 and S2 under load**:
- no 1-second window above 100 sends per channel, measured **at the provider**
- no recipient messaged twice
- every message ends in one final state
- no consent violation

These must hold clean, with injected faults, and through crashes. Measure what it costs. Publish everything a skeptical reviewer would ask for.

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
