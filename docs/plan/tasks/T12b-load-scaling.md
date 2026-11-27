## Task T12b: The provider alone, and where throughput stops scaling

**Goal:** `docs/plan/backend-plan.md` §6, runs 1 and 4.
- **Run 1:** measure the messaging service on its own (latency, saturation, the cost of idempotent replays).
- **Run 4:** stress the whole send path above the spec's 100/s, to find **what limits it first and what would fix it**.

This is the engineering answer to "what happens at 10× or 50×".

**Requirements:** S1 (the cap is configurable; the design must not collapse above it), T1, §6 runs 1 and 4; follows T12a (reuse its harness, output format and doc).

**Context:**
- T12a's harness (`test/load/`) and `docs/load-testing.md`.
- `internal/provider` (the limiter, faults, store), `internal/campaign/pacer` (the GCRA hot row), `internal/campaign/sender`, River settings in `cmd/app` (workers per queue, `DB_MAX_CONNS`), compose sizing.

**Scope:** `test/load/` additions, `make load-*` targets, `docs/load-testing.md` sections and data. **Out of scope:** product changes. A fix that a limit suggests is **described and, where cheap, prototyped on a branch-local copy and measured**, then reported as a recommendation. It is not merged here.

### Runs

| Run | What | Measure |
|---|---|---|
| **R1 provider alone** | The sms-service only, `MOCK_FAULTS=off` and its limiter off (or raised far above). Constant arrival rate ramping 100 → 3,000 req/s, in steps. Unique keys, then a replay mix (10% and 50% repeated keys). Use k6 in a container if `grafana/k6` pulls within 2 minutes on this host, else a Go open-model generator; say which. | p50/p95/p99 per step, the error mix, the saturation point (where p99 or errors break a stated SLO, say 250 ms / 0.1%), replay latency vs first send, Postgres CPU |
| **R4 stress** | Per-channel cap raised to 500 → 1,000 → 5,000/s (`*_RATE_PER_SEC`, the mock limit raised to match), then worker replicas 1 → 2 → 4 (`docker compose up --scale worker=N`). 50,000 per channel. | achieved throughput vs target per step; the **first limiting resource** with evidence: pacer row contention (lock waits from `pg_stat_activity` / `pg_locks`, `pacer_late_slots_total`), River fetch latency, the Postgres CPU, the provider p99, the connection pool waits. The S1-style cap check at each target (sends per sliding second ≤ the configured cap). |

**For each limit found:**
1. The evidence.
2. The fix the design allows. For example:
   - batched slot reservation (reserve k slots per row update)
   - per-channel pacer sharding
   - more River workers or connections
   - Postgres tuning
   - an outbox batch to the provider
3. Its estimated or prototyped effect.

### Acceptance

| # | Behaviour |
|---|---|
| 1 | R1 ramp with the replay mix: data, charts, the saturation point stated. |
| 2 | R4 grid: data, charts, the first limit at each step, with evidence; the cap never exceeded at any configured rate (or a defect report). |
| 3 | `docs/load-testing.md` gains the sections, including "what limits us and what we'd do at 10×/50×". |
| 4 | Gates green; the stack left down; other Docker projects untouched. |

**Report:**
1. The files.
2. The results.
3. The commands.
4. Deviations.
5. The limits and recommended fixes.
6. Open questions.
