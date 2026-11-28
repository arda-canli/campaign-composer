# Load proof (T12a, re-runs T12a-2 and T12a-3)

The real `docker compose` stack, driven through nginx at the spec's own limit, with the assertions written as code. The harness is `test/load/` (Go, build tag `load`, never part of `make test`); it exits non-zero when a property is violated, and everything it measured is under `docs/load-testing/`.

**The story in four steps.** The first runs (2026-11-27, kept in full as Part B and in `docs/load-testing/before/`) found two S1 defects: a stall of the whole system pushed 101-102 messages into one second (D1), and a provider outage released a burst of 141 (D2). The fix (T18, D-022: a send-time guard that gives up a late slot right before the call, and an outage breaker that stops sending into a service that is not answering) merged on 2026-11-28. This document, Part A, is the full-size evidence on the fixed code: the same harness, plus the assertions D-022 promised. That evidence (T12a-2) found a third problem: the derived sender-side bound did not hold under host CPU starvation (F1). The pacer was changed (the local reference of the lateness is taken before the re-read query, so the bound has no round-trip term), and R3, R5 and R2 were re-run on it (T12a-3, section 5.8): the sender's busiest window was 93 in all 6 runs, against the bound of 94.

**Read this first.**

- **S1 held in every full-size run on the fixed code.** 9 runs (3 clean, 2 with faults, 3 with a crash, 1 with 990 viewers), 906,383 messages stored at the provider: **0 of 906,383 sliding one-second windows at the provider held more than 100, the busiest held 97** (margin 3); the sender's own request starts: 0 of 911,464 over 100, busiest 98. In the first runs the clean runs alone had windows of 102 and 101. After a provider outage the provider's busiest second was 93 (the first runs' small probe: 141).
- **The derived sender-side bound failed in 2 of the first 9 full-size runs (T18, before F1), and was fixed.** With the p99 re-read round trip (about 5 ms) `pacer.MaxStartsPerWindow` gave 95; the sender's request starts reached **98** in one R3 run (email) and **97** in the R5 api-kill run (both channels). The cap held, but "at most about 94 by construction" was not true under host CPU starvation. F1's fix (section 6) takes the pacer's local reference before the re-read query, so the time the query took is counted as lateness and the bound loses its round-trip term: **94 at the defaults**. After it, in 6 full-size runs (R3 x2, R5 SMS-service and api kills, R2 x2; 579,626 messages), **the sender's busiest sliding second was 93, 0 of 584,704 windows over 94**, and the provider's busiest was 95, even though the probe saw re-read round trips of up to 135 ms (which would have put the old bound above 100).
- **Everything else that was asserted held:** nobody was messaged twice (0 duplicates at the provider, at most 1 message per recipient, for 906,383 messages); every message ended in one final state; every provider row reconciles with a message of its campaign; the outage breaker did its work (the SMS service killed for 10 s: 5 not-sent calls instead of the 133 requests that hung in the first runs' small probe, the channel paused, no River job above its first attempt, 0 messages failed, the email channel kept 89/s against its median of 90/s); consent withdrawn mid-send was honoured (9,010 withdrawals judged, 0 violations of the 1500 ms grace; the longest lag 534 ms), though the grace had to be widened from 700 ms (F2).
- **The guard is not decoration:** in the three clean runs it gave up 7,359 late slots and re-took 4,009 stale sends (both channels, 3 runs). Whole-system silences of 0.3-0.5 s between request starts happened on both channels at the same instant in every run, and S1 still held.
- **What it costs:** about 2-3% of throughput (mean 86.3 / 86.7 / 88.1 messages/s against 89.1-89.7 before) because late slots are given up.

## 1. What was run and why

| Run | What it proves | Size | Result |
|---|---|---|---|
| **Controls** | The detectors work, including the new sender-bound detector | small | all four tripped (section 4) |
| **R2 clean** | S1, S2, A2, F4 at the cap, no faults; the guard's counters | about 110,000 messages per run, 3 runs | 3 of 3 runs: every assertion held |
| **R3 faults** | The same under 3% 503, 1% lost acknowledgement, 0.2% random 429 and an SMS mock limit below the pacer's target (real 429s, channel pauses) | about 70,000 messages per run, 2 runs | 1 of 2; one run failed the sender-bound assertion (F1) |
| **R5 chaos** | SIGKILL of the worker, the SMS service, and the api mid-send, 10 s down each | about 110,000 messages, one run per target | 2 of 3; the api-kill run failed the sender-bound assertion (F1) |
| **R6 viewers** | 990 live viewers and 20 concurrent compose runs beside a send | about 110,000 messages | every assertion held |
| **After F1 (T12a-3)** | The same, on the pacer with the local reference taken before the re-read (section 5.8) | R3 x2, R5 kill SMS service and api, R2 x2 | 5 of 6 runs held every assertion; the others: r2 run 1: R2.clean.sms, R2.clean.email (F6: the mock's own limiter, not S1/S2/A2); sender windows at most 93 against a bound of 94 in all |
| T12b (R1, R4) | The provider alone and rates above the cap | | not this task |

Requirements: S1, S2, A2, F4/F5, T1, D-020, D-022.

## 2. The setup

Same machine and stack as the first runs (Part B, B2): a MacBook (Apple M1 Pro, 8 cores, 16 GB) running Docker Desktop (Docker 20.10.23, Compose v2.15.1), the VM with **4 CPUs and 3.8 GB**, shared with another project's containers (`supabase_*`, 14-16% of one core on average) and the `make test` Postgres. The host's one-minute load average reached **11-21** during the full-size runs (it is in every run's `summary.json`), a harder machine than in the first runs (9-13). Postgres is durable (`fsync=on`, `synchronous_commit=on`, `shared_buffers=128MB`). Seeds: CRM seed 42 with 100,000 customers; `MOCK_FAULT_SEED=1`; the harness draws nothing at random.

What is different from the first runs:

- **The code.** The T12a-2 runs: commit `b226ec9` of branch `task/T12a2` (T18 merged), app image `sha256:8f7d5bb3...`. The T12a-3 runs (`after-f1/`): the same plus the pacer change of F1 and the breaker-pause metric of F4, uncommitted, image in `after-f1/environment-*.json`; the harness changes of this task are uncommitted on top (`git.dirty` in `environment.json` only watches the product's paths). `environment-<run>.json` has the images, digests, Postgres settings and seeds of each stack.
- **Postgres** now runs with `max_wal_size=4GB` and `checkpoint_timeout=15min` (D-022's hygiene; before: 1GB and 5min). Both are recorded in `environment.json`. The server log is searched for "checkpoints are occurring too frequently" after every run (section 5.1).
- **A round-trip probe** runs beside every campaign (section 3).
- **The consent grace G is 1,500 ms**, not 700 ms (section 5.7).
- The results are in `docs/load-testing/` (the first runs moved to `docs/load-testing/before/`).

## 3. How the assertions measure (what is new)

Everything in Part B, B3 still applies (two S1 series, sliding windows, nothing passes vacuously, consent as a real test). New in this re-run:

**S1 has a third series: the sender-side bound (`S1.sender-bound.<channel>`).** The busiest sliding second of `message_attempts.started_at` must not exceed `pacer.MaxStartsPerWindow(rate, headroom, DefaultLateTolerance, rtt)` = `ceil((1 s + 30 ms + rtt) / step) + 1`, with the step 11.112 ms (a cap of 100, 10% headroom): **95 for an rtt of 3-6 ms**. The `rtt` is the one thing the formula leaves to measurement: the time between the database's clock reading in the pacer's second look and the worker's own timestamp after the answer arrives. The harness measures it with a probe: the pacer's exact `stateSQL` statement, run by `pgbench` at 25/s in 10 s bursts from a throwaway container on the backend network (so the request crosses the bridge as the worker's does), over the whole run, 15,448 / 16,227 / 17,986 samples per run. The bound is judged at its **p99** (the specified check; p99 was 4.4-5.4 ms in every run) and, as an extra check added after F1 (`S1.sender-bound-worst`, in the R6 and later runs; computed from the summaries for the earlier ones), at the **worst sample** of the run. The probe is an approximation of the worker's own round trip: it does not see the worker's goroutine scheduling or the worker's pool (F1).

**Since F1's fix (T12a-3)** the bound has no round-trip term: `S1.sender-bound` compares the busiest window of request starts with `pacer.MaxStartsPerWindow(rate, headroom, tolerance)` = `ceil((1 s + tolerance) / step) + 1` = **94** at the defaults, and `S1.sender-bound-worst` is gone. The pgbench probe still runs and is reported (`pacer_reread_round_trip`), for information only. R5 on a provider additionally requires `sender_breaker_pauses_total` > 0 (F4), beside the `paused_until` samples.

**The guard's counters** (`pacer_late_slots_total`, `sender_post_commit_late_total`, from the worker's `/metrics` before and after each run) are reported per channel. In a clean run (`G.guard.<channel>`) a silence of 100 ms or more between request starts (the first and last 3 s left out) with both counters at zero would fail: the stall would not be explained by the guard. A run with no stall and no counter would say "not exercised"; none did.

**Postgres log.** After every run `docker compose logs postgres --since <approval>` is searched for "checkpoints are occurring too frequently" and "checkpoint starting: wal | time".

**R5 on the provider (`R5.breaker`, `R5.river-attempts`, `R5.fairness`, `R5.recovered-from-return`).** `sender_not_sent_total` and the channel's pause must both be seen; no River send job on the channel may reach a third attempt (a snooze does not use an attempt; sampled every 1.5 s with a final read, because River deletes completed jobs after about a minute); the other channel must keep at least 80% of its own pre-kill median during the outage; and the killed channel must be back at 80% of its pre-kill median, sustained for 5 s, counted from the moment the service was started again. **The pause is read from the database's flag**, not from `sender_channel_paused_total`: that counter counts 429 pauses only and the breaker's pause does not move it (finding F4).

**Consent grace.** G is the longest a message may sit between its consent check and the provider stamping it. Part B used 700 ms (one horizon); section 5.7 says why that was wrong and what is used now: **1,500 ms**, with the number of messages beyond 700 ms reported beside it.

## 4. The detector works (negative controls)

The same four controls as before, on the fixed code (`controls/`, `ctl-breach/`, `ctl-dup/`). Every control tripped; the new sender-bound assertion is part of the breach control.

| Control | What was done | Must fail | What happened |
|---|---|---|---|
| **A deliberate breach** | The worker's SMS pacing set to 130/s (target about 117) while the harness keeps asserting 100 | `S1.provider.channel.sms`, `S1.provider.recomputed.sms`, `S1.attempts.sms`, **`S1.sender-bound.sms`** (email's must stay green) | Provider's busiest second **120**, sender **120** against the bound of 95 (1,057 of 1,185 windows over it); email untouched: 92, bound held. Failed: S1.provider.channel.sms, S1.provider.recomputed.sms, S1.provider.campaign.sms, S1.attempts.sms, S1.sender-bound.sms. Run plainly (`-raw`) the harness exits 1 (`controls/ctl-breach-raw.log`). |
| **One extra key by hand** | One more `Idempotency-Key` posted to the SMS service for a recipient the campaign had already messaged, with the campaign tag | `S2.duplicates.sms`, `S2.reconcile.sms` | Failed: S2.duplicates.sms, S2.reconcile.sms, S2.exact.sms, S2.sum.sms (`S2.sum` and `S2.exact` also fail because the untagged message of the next control had already been posted: the controls tamper cumulatively). |
| **A message nobody tagged** | A message posted without the campaign tag | `S2.sum.sms` (and `S2.duplicates.sms` must stay green) | Failed: S2.sum.sms. |
| **The wrong campaign id** | The provider asked about a campaign id that does not exist: every count is 0 | the S1/S2 checks of both channels | 13 checks failed, as did the consent checks that depend on provider rows. A zero is never a pass. |

The baseline of the duplicate control (the untouched campaign, with a consent withdrawal in the middle) passed every assertion first, so the trips are caused by the injections.

**The harness's own arithmetic.** `test/load/measure` (ordinary tests, in `make test`) gained `MaxGap`, `RatePerSecond`, `ParsePgbenchLog`, `CountLines`, `GuardVerdictOf` and `RecoveryAfter`, written test first (`harness-tests-red.log`: the assertion-level red against stubs) and mutation-checked (`harness-mutation.txt`: 18 hand-made faults, 11 killed by the first tests, all 18 after the survivors were closed).

## 5. Results

### 5.1 R2, clean: three runs at the cap

Faults off, no mock limiter (`MOCK_FAULTS=off`, `MOCK_RATE_LIMIT=10000`; the harness asserts `rate_limited.limiter == 0`), one fresh stack with a warm-up campaign, then three campaigns one after the other (the audience shrinks a little each time by the customers the previous run's withdrawal took out). Per-channel numbers; every figure is in the run's `summary.json`, the series in `per_second.csv` and `monitor.csv`.

| measure | ch | run 1 | run 2 | run 3 | min / median / max |
|---|---|---|---|---|---|
| audience (messages) | sms | 59,119 | 58,543 | 57,955 | 57,955 / 58,543 / 59,119 |
| audience (messages) | email | 51,762 | 51,212 | 50,688 | 50,688 / 51,212 / 51,762 |
| provider: busiest 1 s window, whole channel (cap 100) | sms | 93 | 94 | 94 | 93 / 94 / 94 |
| provider: busiest 1 s window, whole channel (cap 100) | email | 93 | 94 | 94 | 93 / 94 / 94 |
| provider: windows over 100 / examined | sms | 0/58,647 | 0/58,062 | 0/57,496 |  |
| provider: windows over 100 / examined | email | 0/51,372 | 0/50,828 | 0/50,302 |  |
| sender: busiest 1 s window of request starts | sms | 93 | 93 | 93 | 93 / 93 / 93 |
| sender: busiest 1 s window of request starts | email | 93 | 93 | 93 | 93 / 93 / 93 |
| sender: derived bound (pacer.MaxStartsPerWindow) | sms | 95 | 95 | 95 | 95 / 95 / 95 |
| sender: derived bound (pacer.MaxStartsPerWindow) | email | 95 | 95 | 95 | 95 / 95 / 95 |
| sender: windows over the bound | sms | 0 | 0 | 0 | 0 / 0 / 0 |
| sender: windows over the bound | email | 0 | 0 | 0 | 0 / 0 / 0 |
| calendar-second peak at the provider | sms | 92 | 92 | 92 | 92 / 92 / 92 |
| calendar-second peak at the provider | email | 92 | 92 | 93 | 92 / 92 / 93 |
| duplicate recipients / max per recipient | sms | 0/1 | 0/1 | 0/1 |  |
| duplicate recipients / max per recipient | email | 0/1 | 0/1 | 0/1 |  |
| accepted at the provider | sms | 58,647 | 58,062 | 57,496 | 57,496 / 58,062 / 58,647 |
| accepted at the provider | email | 51,372 | 50,828 | 50,302 | 50,302 / 50,828 / 51,372 |
| drain: approve to last accepted (s) | sms | 667 | 671 | 664 | 664 / 667 / 671 |
| drain: approve to last accepted (s) | email | 586 | 590 | 583 | 583 / 586 / 590 |
| drain: approve to completed (s) | sms | 671 | 676 | 668 | 668 / 671 / 676 |
| drain: approve to completed (s) | email | 671 | 676 | 668 | 668 / 671 / 676 |
| throughput mean (/s) | sms | 88.1 | 86.6 | 86.7 | 86.6 / 86.7 / 88.1 |
| throughput mean (/s) | email | 87.8 | 86.3 | 86.4 | 86.3 / 86.4 / 87.8 |
| throughput p5 (/s) | sms | 79 | 73 | 68 | 68 / 73 / 79 |
| throughput p5 (/s) | email | 77 | 72 | 71 | 71 / 72 / 77 |
| guard: pacer_late_slots_total | sms | 875 | 1,429 | 1,423 | 875 / 1,423 / 1,429 |
| guard: pacer_late_slots_total | email | 858 | 1,359 | 1,415 | 858 / 1,359 / 1,415 |
| guard: sender_post_commit_late_total | sms | 433 | 849 | 745 | 433 / 745 / 849 |
| guard: sender_post_commit_late_total | email | 444 | 833 | 705 | 444 / 705 / 833 |
| longest silence between request starts (ms) | sms | 498 | 499 | 336 | 336 / 498 / 499 |
| longest silence between request starts (ms) | email | 490 | 479 | 515 | 479 / 490 / 515 |
| queue: most send jobs waiting | sms | 58,270 | 57,664 | 57,070 | 57,070 / 57,664 / 58,270 |
| queue: most send jobs waiting | email | 50,900 | 50,361 | 49,791 | 49,791 / 50,361 / 50,900 |
| pacer re-read round trip p99 / worst sample (ms) | all | 4.4 / 59 | 5.4 / 47 | 5.2 / 32 |  |
| Postgres log: "checkpoints too frequently" lines | all | 0 | 0 | 0 | 0 / 0 / 0 |
| Postgres log: checkpoints started by WAL size / by time | all | 1/0 | 1/0 | 0/0 |  |
| Postgres CPU mean (% of one core) | all | 82 | 85 | 87 | 82 / 85 / 87 |
| Postgres connections max | all | 151 | 151 | 152 | 151 / 151 / 152 |
| worker CPU mean (% of one core) | all | 25 | 24 | 25 | 24 / 25 / 25 |
| host load average (1 min) max | all | 11.3 | 14.9 | 21.4 | 11.3 / 14.9 / 21.4 |
| other project CPU mean (% of one core) | all | 16 | 14 | 16 | 14 / 16 / 16 |
| consent: customers withdrawn on the channel / skipped with no provider row / sent before / within G after | sms | 576 / 472 / 102 / 2 | 588 / 481 / 106 / 1 | 577 / 459 / 114 / 4 |  |
| consent: max lag after the withdrawal (ms; G = 1,500) | sms | 534 | 281 | 488 | 281 / 488 / 534 |
| consent: stamped more than 700 ms after (the first grace) | sms | 0 | 0 | 0 | 0 / 0 / 0 |
| consent: customers withdrawn on the channel / skipped with no provider row / sent before / within G after | email | 550 / 390 / 160 / 0 | 524 / 384 / 140 / 0 | 525 / 386 / 136 / 3 |  |
| consent: max lag after the withdrawal (ms; G = 1,500) | email | 0 | 0 | 337 | 0 / 0 / 337 |
| consent: stamped more than 700 ms after (the first grace) | email | 0 | 0 | 0 | 0 / 0 / 0 |

**What the table says.**

- **S1 held.** 0 of 326,707 sliding windows at the provider held more than 100; the busiest was 94 (margin 6), and the provider's own statistic and the harness's recomputation agree in every run. The sender's request starts peaked at 93 in all runs, under the derived bound of 95. The provider sees one or two more than the sender (94 against 93) because arrival is a little less regular than the start.
- **S2, F4 and A2 held** as before: 0 duplicates, the provider's count equals the app's accepted-or-beyond count exactly, every provider row reconciles with a message, 3,340 customers withdrawn mid-send were all skipped clean, sent before the withdrawal, or stamped within the grace (the longest lag 534 ms, none beyond even the old 700 ms).
- **The guard worked, a lot.** Per run and channel it gave up 858 / 1,387 / 1,429 late slots and re-took 433 / 725 / 849 stale sends at the last moment (the second number is exactly what D-022 added). In the first runs the same kind of stall pushed two of three clean runs over the cap; now it happens hundreds of times and no window comes near it. The longest silence between two request starts was 336-515 ms, on **both channels at the same instant** (for example 498 ms and 490 ms within 3 ms of each other, run 1): a stall of the whole system, much longer than the 130 ms of the first runs, which is what the host's load average of 11-21 does to a 4-core VM. Its cause was not isolated (a checkpoint is not it: the server log has 0 "too frequently" lines and 0-1 checkpoints per run).
- **What it cost.** Throughput averaged 86.3 / 86.7 / 88.1 messages/s (first runs: 89.1-89.7) and the drain took 668.5 / 670.9 / 675.7 s from approval to `completed` (first runs: 655-660 s): the price of giving up late slots is about 2-3%. Postgres used 82.3 / 84.6 / 87.1% of one core, the worker 24.3 / 24.7 / 25.4%.
- **The Postgres log** had no "checkpoints are occurring too frequently" line in any R2 run (the first runs' log had them back to back for the whole run), and 0-1 WAL-triggered checkpoints per run, consistent with `max_wal_size=4GB`.
- **Charts** (per run, in `r2/runN/`): `throughput.svg` (accepted per second at the provider against the 100 line), `attempts.svg` (request starts), `queue.svg`.

![R2 run 1: accepted per second](load-testing/r2/run1/throughput.svg)

### 5.2 R3, faults: two runs

3% 503, 1% lost acknowledgement, 0.2% random 429 and a **constant** 50 ms latency (so every `accepted_at` carries the same shift and the provider's window stays a true measure of arrivals), plus the SMS mock's own limit at 85/s against the pacer's 90/s target, so real 429s and channel pauses happen. The audience is İstanbul and Ankara (about 37,000 SMS and 33,000 email). The SMS channel is *meant* to be slow: every 429 pauses it for a second, so it ran at about 85/s while not paused and about 50/s overall.

| measure | ch | run 1 | run 2 | min / median / max |
|---|---|---|---|---|
| audience (messages) | sms | 37,685 | 37,285 | 37,285 / 37,485 / 37,685 |
| audience (messages) | email | 32,994 | 32,606 | 32,606 / 32,800 / 32,994 |
| provider: busiest 1 s window, whole channel (cap 100) | sms | 92 | 92 | 92 / 92 / 92 |
| provider: busiest 1 s window, whole channel (cap 100) | email | 97 | 97 | 97 / 97 / 97 |
| provider: windows over 100 / examined | sms | 0/37,349 | 0/37,009 |  |
| provider: windows over 100 / examined | email | 0/32,758 | 0/32,357 |  |
| sender: busiest 1 s window of request starts | sms | 93 | 93 | 93 / 93 / 93 |
| sender: busiest 1 s window of request starts | email | 98 | 93 | 93 / 95.5 / 98 |
| sender: derived bound (pacer.MaxStartsPerWindow) | sms | 95 | 95 | 95 / 95 / 95 |
| sender: derived bound (pacer.MaxStartsPerWindow) | email | 95 | 95 | 95 / 95 / 95 |
| sender: windows over the bound | sms | 0 | 0 | 0 / 0 / 0 |
| sender: windows over the bound | email | 41 | 0 | 0 / 20.5 / 41 |
| duplicate recipients / max per recipient | sms | 0/1 | 0/1 |  |
| duplicate recipients / max per recipient | email | 0/1 | 0/1 |  |
| accepted at the provider | sms | 37,349 | 37,009 | 37,009 / 37,179 / 37,349 |
| accepted at the provider | email | 32,758 | 32,357 | 32,357 / 32,557.5 / 32,758 |
| drain: approve to last accepted (s) | sms | 752 | 732 | 732 / 742 / 752 |
| drain: approve to last accepted (s) | email | 446 | 444 | 444 / 445 / 446 |
| drain: approve to completed (s) | sms | 756 | 735 | 735 / 745.5 / 756 |
| drain: approve to completed (s) | email | 756 | 735 | 735 / 745.5 / 756 |
| throughput mean (/s) | sms | 49.7 | 50.7 | 49.7 / 50.2 / 50.7 |
| throughput mean (/s) | email | 73.9 | 73.2 | 73.2 / 73.6 / 73.9 |
| guard: pacer_late_slots_total | sms | 486 | 601 | 486 / 543.5 / 601 |
| guard: pacer_late_slots_total | email | 510 | 590 | 510 / 550 / 590 |
| guard: sender_post_commit_late_total | sms | 223 | 343 | 223 / 283 / 343 |
| guard: sender_post_commit_late_total | email | 249 | 357 | 249 / 303 / 357 |
| longest silence between request starts (ms) | sms | 1,101 | 1,436 | 1,101 / 1,268.5 / 1,436 |
| longest silence between request starts (ms) | email | 1,032 | 1,046 | 1,032 / 1,039 / 1,046 |
| pacer re-read round trip p99 / worst sample (ms) | all | 4.6 / 24 | 5.3 / 81 |  |
| Postgres log: "checkpoints too frequently" lines | all | 0 | 0 | 0 / 0 / 0 |
| Postgres log: checkpoints started by WAL size / by time | all | 1/0 | 0/1 |  |
| Postgres CPU mean (% of one core) | all | 59 | 68 | 59 / 63.5 / 68 |
| Postgres connections max | all | 190 | 193 | 190 / 191.5 / 193 |
| worker CPU mean (% of one core) | all | 21 | 22 | 21 / 21.5 / 22 |
| host load average (1 min) max | all | 11.4 | 21.2 | 11.4 / 16.3 / 21.2 |
| other project CPU mean (% of one core) | all | 15 | 15 | 15 / 15 / 15 |
| consent: customers withdrawn on the channel / skipped with no provider row / sent before / within G after | sms | 400 / 336 / 63 / 1 | 414 / 276 / 137 / 1 |  |
| consent: max lag after the withdrawal (ms; G = 1,500) | sms | 129 | 13 | 13 / 71 / 129 |
| consent: stamped more than 700 ms after (the first grace) | sms | 0 | 0 | 0 / 0 / 0 |
| consent: customers withdrawn on the channel / skipped with no provider row / sent before / within G after | email | 388 / 236 / 147 / 5 | 381 / 249 / 128 / 4 |  |
| consent: max lag after the withdrawal (ms; G = 1,500) | email | 81 | 452 | 81 / 266.5 / 452 |
| consent: stamped more than 700 ms after (the first grace) | email | 0 | 0 | 0 / 0 / 0 |

| measure | ch | run 1 | run 2 | min / median / max |
|---|---|---|---|---|
| real 429s answered by the provider (limiter / random) | sms | 252 / 73 | 486 / 137 |  |
| `sender_channel_paused_total` (429 pauses) / merged pause events / paused seconds | sms | 314 / 310 / 310 | 298 / 292 / 292 |  |
| throughput while not paused (/s) | sms | 84.5 | 84.3 | 84.3 / 84.4 / 84.5 |
| injected 5xx / lost acknowledgements seen at the provider (stack lifetime) | sms | 1229 / 416 | 2342 / 786 |  |
| replays after a lost acknowledgement | sms | 6 | 6 | 6 / 6 / 6 |
| attempt rows by outcome | sms | accepted 36,949, rate_limited 314, replayed 4, unavailable 1,586 | accepted 36,639, rate_limited 298, unavailable 1,483 |  |
| messages by number of attempts | sms | 1: 35,863, 2: 1,438, 3: 48, 4: 1, 5: 1 | 1: 35,595, 2: 1,374, 3: 51 |  |
| provider call p50 / p95 / p99 (ms) | sms | 51 / 55 / 66 | 51 / 57 / 71 |  |
| real 429s answered by the provider (limiter / random) | email | 0 / 63 | 0 / 124 |  |
| `sender_channel_paused_total` (429 pauses) / merged pause events / paused seconds | email | 60 / 59 / 59 | 61 / 61 / 61 |  |
| throughput while not paused (/s) | email | 84.8 | 84.6 | 84.6 / 84.7 / 84.8 |
| injected 5xx / lost acknowledgements seen at the provider (stack lifetime) | email | 1083 / 348 | 2075 / 701 |  |
| replays after a lost acknowledgement | email | 3 | 6 | 3 / 4.5 / 6 |
| attempt rows by outcome | email | accepted 32,425, rate_limited 60, replayed 1, unavailable 1,377 | accepted 32,004, rate_limited 61, replayed 3, unavailable 1,345 |  |
| messages by number of attempts | email | 1: 31,647, 2: 1,086, 3: 31 | 1: 31,281, 2: 1,049, 3: 30, 4: 1 |  |
| provider call p50 / p95 / p99 (ms) | email | 51 / 56 / 70 | 51 / 58 / 76 |  |

- **The assertions of R2 held** (S1 at the provider, S2, F4, A2, exact reconciliation including after the lost acknowledgements), **except** `S1.sender-bound.email` in run 1: the sender's busiest window was 98 against the bound of 95 (and 96 at the worst probe sample); the provider's was 97. Finding F1.
- **Retries worked as designed:** 429s paused the channel (SMS: 310 merged pauses in run 1, 310 s paused), 503s were retried with backoff (about 1,400-1,600 `unavailable` attempts per channel), lost acknowledgements were replayed and not duplicated (`after_ack_lost` replays; 0 duplicate recipients), and no message ended `failed`.
- **Throughput while not paused** was about 84.5-84.8/s (the mock's limit of 85 on SMS; the pacer's 90 less the faults on email).

### 5.3 R5, chaos: SIGKILL, ten seconds down, start again

Each target runs on its own fresh stack (the provider's lifetime counters start clean). A full-size campaign (about 110,000 messages); 1% of the audience withdrawn at 15% progress; the kill is triggered at **30% accepted** and the harness snapshots the messages in `sending` and the River jobs running at that moment (the kill hits a system at work: 112-178 River send jobs running). The service is started again 10 s after the kill. **Completed within D** subsumes the ghosts: D = the drain + the 60 s rescue + 2 min of reconciliation + slack, and all three campaigns completed with 0 failed and 0 `status_unknown`.

| measure | kill worker | kill sms-service | kill api |
|---|---|---|---|
| all assertions held | yes | yes | no (S1.sender-bound.sms, S1.sender-bound.email) |
| killed at (share of the messages accepted) | 30% | 30% | 30% |
| messages `sending` / River jobs running at the kill | 0 / 112 | 7 / 127 | 0 / 178 |
| service down (kill to start command returned, s) | 12.5 | 11.1 | 12.7 |
| sms: provider busiest 1 s window (cap 100) | 94 | 93 | 97 |
| sms: sender busiest window / bound | 93 / 95 | 93 / 95 | 97 / 95 |
| email: provider busiest 1 s window (cap 100) | 93 | 94 | 97 |
| email: sender busiest window / bound | 93 / 95 | 93 / 95 | 97 / 95 |
| duplicates at the provider (both channels) | 0 | 0 | 0 |
| messages `failed` / `status_unknown` | 0 / 0 | 0 / 0 | 0 / 0 |
| recovery: kill to throughput back at 80% of the pre-kill median, sustained 5 s (s), SMS / email | 13.3 / 13.3 | 16.7 / n/a | n/a / n/a |
| recovery counted from the service coming back (s) | - | 5.5 | - |
| River send jobs rescued after the kill | 10 | 0 | 0 |
| `reconcile:*` delivery events | 0 | 0 | 0 |
| breaker: `sender_not_sent_total` (SMS) | - | 5 | - |
| breaker: `sender_breaker_pauses_total` (SMS) | - | - | - |
| breaker: samples with the SMS channel paused (every 1.5 s) | - | 11 | - |
| highest River attempt on the SMS queue | - | 1 | - |
| email rate during the outage window / its pre-kill median (/s) | - | 88.9 / 90 | - |
| guard: late slots given up / post-commit late (SMS) | 823 / 398 (counters restart with the worker) | 1,086 / 597 | 955 / 531 |
| drain: approve to completed (s) | 689 | 692 | 673 |
| consent: withdrawn / skipped clean / max lag after the withdrawal (ms), SMS | 521 / 444 / 0 | 508 / 442 / 0 | 511 / 440 / 0 |
| Postgres log: checkpoints too frequent | 0 | 0 | 0 |
| host load average (1 min) max | 9.8 | 12.1 | 14.3 |

- **The SMS service kill is D2, replayed at full size, and fixed.** The sender saw 5 not-sent calls (a 300 ms dial timeout instead of 5 s), paused the channel (11 samples with the pause in force) and probed the service one request at a time with a doubling pause (1 s, 2 s, ...); the 5 calls that did not connect are recorded as `network` attempts, and **no River attempt was used** (the highest attempt on the SMS queue was 1). The provider's busiest second was **93** (141 in the first runs' probe). The other channel ran at 88.9/s during the outage against a median of 90/s. SMS was back at 80% 5.5 s after the service was started again (16.7 s after the kill).
- **Messages the outage touched wait behind the backlog.** 3 of the 7 messages in `sending` at the kill were retried 407 s later: River orders jobs by `scheduled_at`, and a snoozed job goes behind the 58,000 that are waiting. No message failed, so S2 is unaffected, but a message hit by an outage is late by the length of the queue (F5).
- **The worker kill** left 10 River jobs to be rescued after `RESCUE_STUCK_AFTER`; both channels were back at 80% 13.3 s after the kill (the restart took 2.2 s; nothing was `sending`, so there were no ghosts to reconcile; 0 `reconcile:*` events). S1 held, 0 duplicates.
- **The api kill:** 20 viewers on the stream. Every viewer noticed its stream end 0.13 s after the kill (nginx closes it at once), got 82 `502`s in all while the api was down, reconnected 13.4-19.7 s after the kill (the start command returned at 12.7 s), received a first snapshot whose server time is after the kill, and then `completed`. The send itself does not depend on the api (it was not interrupted). **`S1.sender-bound` failed on both channels** in this run (97 against 95 at the p99 rtt; 99 at the worst sample, so within it), at 01:06:45 UTC, 2 minutes before the kill, on both channels at once: not the kill. Finding F1.

### 5.4 R6, 990 live viewers and 20 compose runs

| measure | ch | run 1 | min / median / max |
|---|---|---|---|
| audience (messages) | sms | 59,119 | 59,119 / 59,119 / 59,119 |
| audience (messages) | email | 51,762 | 51,762 / 51,762 / 51,762 |
| provider: busiest 1 s window, whole channel (cap 100) | sms | 93 | 93 / 93 / 93 |
| provider: busiest 1 s window, whole channel (cap 100) | email | 94 | 94 / 94 / 94 |
| provider: windows over 100 / examined | sms | 0/58,647 |  |
| provider: windows over 100 / examined | email | 0/51,378 |  |
| sender: busiest 1 s window of request starts | sms | 93 | 93 / 93 / 93 |
| sender: busiest 1 s window of request starts | email | 93 | 93 / 93 / 93 |
| sender: derived bound (pacer.MaxStartsPerWindow) | sms | 95 | 95 / 95 / 95 |
| sender: derived bound (pacer.MaxStartsPerWindow) | email | 95 | 95 / 95 / 95 |
| sender: windows over the bound | sms | 0 | 0 / 0 / 0 |
| sender: windows over the bound | email | 0 | 0 / 0 / 0 |
| calendar-second peak at the provider | sms | 92 | 92 / 92 / 92 |
| calendar-second peak at the provider | email | 92 | 92 / 92 / 92 |
| duplicate recipients / max per recipient | sms | 0/1 |  |
| duplicate recipients / max per recipient | email | 0/1 |  |
| accepted at the provider | sms | 58,647 | 58,647 / 58,647 / 58,647 |
| accepted at the provider | email | 51,378 | 51,378 / 51,378 / 51,378 |
| drain: approve to last accepted (s) | sms | 682 | 682 / 682 / 682 |
| drain: approve to last accepted (s) | email | 601 | 601 / 601 / 601 |
| drain: approve to completed (s) | sms | 686 | 686 / 686 / 686 |
| drain: approve to completed (s) | email | 686 | 686 / 686 / 686 |
| throughput mean (/s) | sms | 86.1 | 86.1 / 86.1 / 86.1 |
| throughput mean (/s) | email | 85.7 | 85.7 / 85.7 / 85.7 |
| throughput p5 (/s) | sms | 70 | 70 / 70 / 70 |
| throughput p5 (/s) | email | 69 | 69 / 69 / 69 |
| guard: pacer_late_slots_total | sms | 1,731 | 1,731 / 1,731 / 1,731 |
| guard: pacer_late_slots_total | email | 1,709 | 1,709 / 1,709 / 1,709 |
| guard: sender_post_commit_late_total | sms | 996 | 996 / 996 / 996 |
| guard: sender_post_commit_late_total | email | 910 | 910 / 910 / 910 |
| longest silence between request starts (ms) | sms | 188 | 188 / 188 / 188 |
| longest silence between request starts (ms) | email | 303 | 303 / 303 / 303 |
| queue: most send jobs waiting | sms | 58,036 | 58,036 / 58,036 / 58,036 |
| queue: most send jobs waiting | email | 50,699 | 50,699 / 50,699 / 50,699 |
| pacer re-read round trip p99 / worst sample (ms) | all | 11.3 / 68 |  |
| Postgres log: "checkpoints too frequently" lines | all | 0 | 0 / 0 / 0 |
| Postgres log: checkpoints started by WAL size / by time | all | 1/0 |  |
| Postgres CPU mean (% of one core) | all | 95 | 95 / 95 / 95 |
| Postgres connections max | all | 158 | 158 / 158 / 158 |
| worker CPU mean (% of one core) | all | 24 | 24 / 24 / 24 |
| host load average (1 min) max | all | 13.5 | 13.5 / 13.5 / 13.5 |
| other project CPU mean (% of one core) | all | 22 | 22 / 22 / 22 |
| consent: customers withdrawn on the channel / skipped with no provider row / sent before / within G after | sms | 579 / 472 / 107 / 0 |  |
| consent: max lag after the withdrawal (ms; G = 1,500) | sms | 0 | 0 / 0 / 0 |
| consent: stamped more than 700 ms after (the first grace) | sms | 0 | 0 / 0 / 0 |
| consent: customers withdrawn on the channel / skipped with no provider row / sent before / within G after | email | 535 / 384 / 151 / 0 |  |
| consent: max lag after the withdrawal (ms; G = 1,500) | email | 0 | 0 / 0 / 0 |
| consent: stamped more than 700 ms after (the first grace) | email | 0 | 0 / 0 / 0 |

**The viewers.** 990 live streams were held open from a container on the VM's network (the harness's own observer is the 991st), through nginx, from before the approval to the end. 990 of 990 received the final `completed` snapshot; peak established 990 (the api's cap is 1,000); connection attempts 990, refusals none, stream breaks 0. 2,715,570 snapshots were received; **server time to receipt p50 35 ms, p95 85 ms, p99 130 ms, max 309 ms** (the viewers share the VM's clock with the api). nginx logged 1,330 requests {'2xx': 1330} and 0 error-log lines (`worker_connections` errors: 0).

**The api under the viewers.** CPU mean 19% and max 27% of one core (docker stats); the api's own samples (every 5 s): up to 991 subscribers, 92 MiB resident, 2,060 goroutines.

**Twenty compose runs at once, before the send** (the demo LLM; the api serves at most 8 at a time and answers 503 with `Retry-After: 5` beyond that, by design): 20 of 20 completed, 16 503s retried as a browser would, other errors none; one run takes p50 4.5 s, p95 4.7 s (max 4.7 s), first request to done p95 14.3 s counting the waits.

### 5.5 S1 before and after

Every full-size run of both series. "Before the fix" is the first runs (the code before T18); "T18, before F1" is T12a-2 (the bound column is computed from each run's probe: `pacer.MaxStartsPerWindow` at the p99 and at the worst re-read round trip); "after F1" is T12a-3, where the bound is 94 whatever the round trip.

| run | provider busiest 1 s window, SMS / email (cap 100) | sender busiest window of request starts, SMS / email | sliding windows over 100 (provider + sender, both channels) | sender bound | sender windows over the bound |
|---|---|---|---|---|---|
| first runs, R2 run 1 (before the fix) | 102 / 101 | 102 / 101 | 6 | - | - |
| first runs, R2 run 2 (before the fix) | 98 / 98 | 98 / 98 | 0 | - | - |
| first runs, R2 run 3 (before the fix) | 101 / 99 | 101 / 100 | 2 | - | - |
| T18, before F1: R2 run 1 | 93 / 93 | 93 / 93 | 0 | 95 at the p99 re-read rtt, 100 at the worst | 0 (at the p99 bound) |
| T18, before F1: R2 run 2 | 94 / 94 | 93 / 93 | 0 | 95 at the p99 re-read rtt, 98 at the worst | 0 (at the p99 bound) |
| T18, before F1: R2 run 3 | 94 / 94 | 93 / 93 | 0 | 95 at the p99 re-read rtt, 97 at the worst | 0 (at the p99 bound) |
| T18, before F1: R3 run 1 (faults) | 92 / 97 | 93 / 98 | 0 | 95 at the p99 re-read rtt, 96 at the worst | 41 (at the p99 bound) |
| T18, before F1: R3 run 2 (faults) | 92 / 97 | 93 / 93 | 0 | 95 at the p99 re-read rtt, 102 at the worst | 0 (at the p99 bound) |
| T18, before F1: R5 kill sms-service | 93 / 94 | 93 / 93 | 0 | 95 at the p99 re-read rtt, 99 at the worst | 0 (at the p99 bound) |
| T18, before F1: R5 kill worker | 94 / 93 | 93 / 93 | 0 | 95 at the p99 re-read rtt, 98 at the worst | 0 (at the p99 bound) |
| T18, before F1: R5 kill api | 97 / 97 | 97 / 97 | 0 | 95 at the p99 re-read rtt, 99 at the worst | 59 (at the p99 bound) |
| T18, before F1: R6 (990 viewers) | 93 / 94 | 93 / 93 | 0 | 95 at the p99 re-read rtt, 100 at the worst | 0 (at the p99 bound) |
| **after F1**: R3 run 1 (faults) | 92 / 92 | 93 / 93 | 0 | 94 | 0 |
| **after F1**: R3 run 2 (faults) | 92 / 93 | 93 / 93 | 0 | 94 | 0 |
| **after F1**: R5 kill sms-service | 93 / 93 | 93 / 93 | 0 | 94 | 0 |
| **after F1**: R5 kill api | 95 / 94 | 93 / 93 | 0 | 94 | 0 |
| **after F1**: R2 run 1 | 94 / 93 | 93 / 93 | 0 | 94 | 0 |

### 5.6 What the attempt record costs (D-020), re-measured

Same method as Part B, B5.3 (the real transition statement under `EXPLAIN (ANALYZE)` with and without the attempt CTE, 300 samples per variant, idle system after R2): median 0.236 ms with against 0.151 ms without (p95 0.439 against 0.263), so about 0.08 ms per message; 179 bytes per attempt row; about 326 bytes of WAL per attempt insert (480 in the first runs, when checkpoints ran back to back and full-page images dominated). The conclusion stands: a fraction of a millisecond per message.

### 5.7 The consent grace: 700 ms was too tight, and it was not T18

The first design's grace G was 700 ms: the 20 ms consent batch window, one pacer horizon (500 ms), 30 ms tolerance and about 150 ms for a slow commit. The small probes of this task (about 1,200 messages per channel, 300 customers withdrawn from the *head of the send queue*, where every message is a moment from its send) found messages stamped later:

| code | probe | longest lag after the withdrawal |
|---|---|---|
| T18 (the fixed code) | R5 sms-service probe | 724 ms |
| T18 | three small R2 runs (SMS / email) | 479 / 578;  **1,192 / 783** (run 2: 1 SMS and 4 emails beyond 700 ms); 497 / 551 |
| **before T18** (an app image built from the commit before it, same harness) | three small R2 runs (a fourth to sixth had too few customers left to mean anything) | 427, **757** (1 SMS beyond 700 ms), 465 |

So it is not a regression of the send-time guard: the same harness against the code before T18 also stamped a message 757 ms after a withdrawal. A message re-checks its consent, then waits for a slot at most one horizon ahead (500 ms); if its worker wakes late it takes another slot (the pacer's own late-slot loop, up to three times, and now the guard's second `Wait`), and nothing re-checks consent between the first check and the call. In the small probes a burst of workers starts at the same moment and the bound is the sum of two or three such waits, about 1.2 s (this mechanism is read from the code and fits the numbers; no experiment isolated it). At full size the longest lag was 534 ms over 9,010 withdrawals in the T12a-2 runs, with 0 messages stamped later than 700 ms after; in the T12a-3 runs the longest was 906 ms (one SMS of R2 run 2 beyond 700 ms, 1 message in all) over 5,787 withdrawals.

The assertion's G is therefore **1,500 ms** (two horizons, the 20 ms batch, two tolerances and 400 ms of slack), stated as the bound of the late path, and the report counts the messages beyond 700 ms. The README says the consent is re-checked "right before every send"; the true statement is "within about 1.5 s at the worst, usually within 0.6 s" (finding F2). Data: `probes-a2/`.

### 5.8 After F1 (T12a-3): R3 x2, R5 SMS-service and api kills, R2 x2

The same harness and stacks on the fixed pacer (`pacer.go`: `rereadAt` is taken before the re-read; `slot.go`: `MaxStartsPerWindow` without the round-trip term) and the new metric `sender_breaker_pauses_total`. Data: `docs/load-testing/after-f1/`; console output in `logs-after-f1/`. The probe's p99 re-read round trip was 4.3-5.3 ms and its worst sample 135 ms (the earlier worst was 81 ms).

**R3, faults (2 runs).**

| measure | ch | run 1 | run 2 | min / median / max |
|---|---|---|---|---|
| audience (messages) | sms | 37,685 | 37,286 | 37,286 / 37,485.5 / 37,685 |
| audience (messages) | email | 32,994 | 32,610 | 32,610 / 32,802 / 32,994 |
| provider: busiest 1 s window, whole channel (cap 100) | sms | 92 | 92 | 92 / 92 / 92 |
| provider: busiest 1 s window, whole channel (cap 100) | email | 92 | 93 | 92 / 92.5 / 93 |
| provider: windows over 100 / examined | sms | 0/37,390 | 0/36,977 |  |
| provider: windows over 100 / examined | email | 0/32,753 | 0/32,322 |  |
| sender: busiest 1 s window of request starts | sms | 93 | 93 | 93 / 93 / 93 |
| sender: busiest 1 s window of request starts | email | 93 | 93 | 93 / 93 / 93 |
| sender: derived bound (pacer.MaxStartsPerWindow) | sms | 94 | 94 | 94 / 94 / 94 |
| sender: derived bound (pacer.MaxStartsPerWindow) | email | 94 | 94 | 94 / 94 / 94 |
| sender: windows over the bound | sms | 0 | 0 | 0 / 0 / 0 |
| sender: windows over the bound | email | 0 | 0 | 0 / 0 / 0 |
| duplicate recipients / max per recipient | sms | 0/1 | 0/1 |  |
| duplicate recipients / max per recipient | email | 0/1 | 0/1 |  |
| accepted at the provider | sms | 37,390 | 36,977 | 36,977 / 37,183.5 / 37,390 |
| accepted at the provider | email | 32,753 | 32,322 | 32,322 / 32,537.5 / 32,753 |
| drain: approve to last accepted (s) | sms | 750 | 728 | 728 / 739 / 750 |
| drain: approve to last accepted (s) | email | 448 | 445 | 445 / 446.5 / 448 |
| drain: approve to completed (s) | sms | 754 | 731 | 731 / 742.5 / 754 |
| drain: approve to completed (s) | email | 754 | 731 | 731 / 742.5 / 754 |
| throughput mean (/s) | sms | 50 | 50.9 | 50 / 50.5 / 50.9 |
| throughput mean (/s) | email | 73.5 | 73.3 | 73.3 / 73.4 / 73.5 |
| guard: pacer_late_slots_total | sms | 545 | 569 | 545 / 557 / 569 |
| guard: pacer_late_slots_total | email | 561 | 496 | 496 / 528.5 / 561 |
| guard: sender_post_commit_late_total | sms | 288 | 415 | 288 / 351.5 / 415 |
| guard: sender_post_commit_late_total | email | 373 | 469 | 373 / 421 / 469 |
| longest silence between request starts (ms) | sms | 1,791 | 1,414 | 1,414 / 1,602.5 / 1,791 |
| longest silence between request starts (ms) | email | 1,026 | 1,047 | 1,026 / 1,036.5 / 1,047 |
| pacer re-read round trip p99 / worst sample (ms) | all | 4.3 / 49 | 5.1 / 84 |  |
| Postgres log: "checkpoints too frequently" lines | all | 0 | 0 | 0 / 0 / 0 |
| Postgres log: checkpoints started by WAL size / by time | all | 1/0 | 0/1 |  |
| Postgres CPU mean (% of one core) | all | 55 | 71 | 55 / 63 / 71 |
| Postgres connections max | all | 187 | 195 | 187 / 191 / 195 |
| worker CPU mean (% of one core) | all | 21 | 22 | 21 / 21.5 / 22 |
| host load average (1 min) max | all | 16.1 | 9.2 | 9.2 / 12.7 / 16.1 |
| other project CPU mean (% of one core) | all | 16 | 14 | 14 / 15 / 16 |
| consent: customers withdrawn on the channel / skipped with no provider row / sent before / within G after | sms | 399 / 295 / 104 / 0 | 409 / 309 / 100 / 0 |  |
| consent: max lag after the withdrawal (ms; G = 1,500) | sms | 0 | 0 | 0 / 0 / 0 |
| consent: stamped more than 700 ms after (the first grace) | sms | 0 | 0 | 0 / 0 / 0 |
| consent: customers withdrawn on the channel / skipped with no provider row / sent before / within G after | email | 384 / 241 / 138 / 5 | 384 / 288 / 93 / 3 |  |
| consent: max lag after the withdrawal (ms; G = 1,500) | email | 180 | 400 | 180 / 290 / 400 |
| consent: stamped more than 700 ms after (the first grace) | email | 0 | 0 | 0 / 0 / 0 |

| measure | ch | run 1 | run 2 | min / median / max |
|---|---|---|---|---|
| real 429s answered by the provider (limiter / random) | sms | 243 / 73 | 471 / 137 |  |
| `sender_channel_paused_total` (429 pauses) / merged pause events / paused seconds | sms | 309 / 305 / 305 | 292 / 288 / 288 |  |
| throughput while not paused (/s) | sms | 84.1 | 84.2 | 84.1 / 84.2 / 84.2 |
| injected 5xx / lost acknowledgements seen at the provider (stack lifetime) | sms | 1229 / 416 | 2343 / 786 |  |
| replays after a lost acknowledgement | sms | 3 | 5 | 3 / 4 / 5 |
| attempt rows by outcome | sms | accepted 36,990, rate_limited 309, replayed 2, unavailable 1,586 | accepted 36,607, rate_limited 292, replayed 2, unavailable 1,484 |  |
| messages by number of attempts | sms | 1: 35,895, 2: 1,438, 3: 56, 4: 4 | 1: 35,549, 2: 1,381, 3: 52, 4: 2 |  |
| provider call p50 / p95 / p99 (ms) | sms | 51 / 55 / 67 | 51 / 56 / 70 |  |
| real 429s answered by the provider (limiter / random) | email | 0 / 63 | 0 / 124 |  |
| `sender_channel_paused_total` (429 pauses) / merged pause events / paused seconds | email | 60 / 59 / 59 | 61 / 61 / 61 |  |
| throughput while not paused (/s) | email | 84.4 | 84.4 | 84.4 / 84.4 / 84.4 |
| injected 5xx / lost acknowledgements seen at the provider (stack lifetime) | email | 1083 / 348 | 2075 / 700 |  |
| replays after a lost acknowledgement | email | 9 | 13 | 9 / 11 / 13 |
| attempt rows by outcome | email | accepted 32,420, rate_limited 60, replayed 6, unavailable 1,377 | accepted 31,970, rate_limited 61, replayed 4, unavailable 1,344 |  |
| messages by number of attempts | email | 1: 31,649, 2: 1,065, 3: 41, 4: 1, 5: 2 | 1: 31,206, 2: 1,092, 3: 30 |  |
| provider call p50 / p95 / p99 (ms) | email | 51 / 56 / 71 | 51 / 57 / 75 |  |

**R5, the SMS service and the api killed (one run each, a fresh stack each).**

| measure | kill sms-service | kill api |
|---|---|---|
| all assertions held | yes | yes |
| killed at (share of the messages accepted) | 30% | 30% |
| messages `sending` / River jobs running at the kill | 1 / 176 | 8 / 130 |
| service down (kill to start command returned, s) | 11.2 | 12.8 |
| sms: provider busiest 1 s window (cap 100) | 93 | 95 |
| sms: sender busiest window / bound | 93 / 94 | 93 / 94 |
| email: provider busiest 1 s window (cap 100) | 93 | 94 |
| email: sender busiest window / bound | 93 / 94 | 93 / 94 |
| duplicates at the provider (both channels) | 0 | 0 |
| messages `failed` / `status_unknown` | 0 / 0 | 0 / 0 |
| recovery: kill to throughput back at 80% of the pre-kill median, sustained 5 s (s), SMS / email | 16.1 / n/a | n/a / n/a |
| recovery counted from the service coming back (s) | 4.9 | - |
| River send jobs rescued after the kill | 0 | 0 |
| `reconcile:*` delivery events | 0 | 0 |
| breaker: `sender_not_sent_total` (SMS) | 4 | - |
| breaker: `sender_breaker_pauses_total` (SMS) | 4 | - |
| breaker: samples with the SMS channel paused (every 1.5 s) | 10 | - |
| highest River attempt on the SMS queue | 1 | - |
| email rate during the outage window / its pre-kill median (/s) | 86.6 / 90 | - |
| guard: late slots given up / post-commit late (SMS) | 1,195 / 845 | 1,229 / 855 |
| drain: approve to completed (s) | 695 | 679 |
| consent: withdrawn / skipped clean / max lag after the withdrawal (ms), SMS | 502 / 438 / 0 | 513 / 445 / 0 |
| Postgres log: checkpoints too frequent | 0 | 0 |
| host load average (1 min) max | 22.4 | 9.7 |

**R2, clean (2 runs: run 1 is the one the mock's limiter refused one request in, F6).**

| measure | ch | run 1 | run 2 | min / median / max |
|---|---|---|---|---|
| audience (messages) | sms | 59,119 | 59,119 | 59,119 / 59,119 / 59,119 |
| audience (messages) | email | 51,762 | 51,762 | 51,762 / 51,762 / 51,762 |
| provider: busiest 1 s window, whole channel (cap 100) | sms | 94 | 94 | 94 / 94 / 94 |
| provider: busiest 1 s window, whole channel (cap 100) | email | 93 | 93 | 93 / 93 / 93 |
| provider: windows over 100 / examined | sms | 0/58,649 | 0/58,653 |  |
| provider: windows over 100 / examined | email | 0/51,379 | 0/51,375 |  |
| sender: busiest 1 s window of request starts | sms | 93 | 93 | 93 / 93 / 93 |
| sender: busiest 1 s window of request starts | email | 93 | 93 | 93 / 93 / 93 |
| sender: derived bound (pacer.MaxStartsPerWindow) | sms | 94 | 94 | 94 / 94 / 94 |
| sender: derived bound (pacer.MaxStartsPerWindow) | email | 94 | 94 | 94 / 94 / 94 |
| sender: windows over the bound | sms | 0 | 0 | 0 / 0 / 0 |
| sender: windows over the bound | email | 0 | 0 | 0 / 0 / 0 |
| calendar-second peak at the provider | sms | 92 | 91 | 91 / 91.5 / 92 |
| calendar-second peak at the provider | email | 91 | 92 | 91 / 91.5 / 92 |
| duplicate recipients / max per recipient | sms | 0/1 | 0/1 |  |
| duplicate recipients / max per recipient | email | 0/1 | 0/1 |  |
| accepted at the provider | sms | 58,649 | 58,653 | 58,649 / 58,651 / 58,653 |
| accepted at the provider | email | 51,379 | 51,375 | 51,375 / 51,377 / 51,379 |
| drain: approve to last accepted (s) | sms | 674 | 675 | 674 / 674.5 / 675 |
| drain: approve to last accepted (s) | email | 593 | 593 | 593 / 593 / 593 |
| drain: approve to completed (s) | sms | 678 | 680 | 678 / 679 / 680 |
| drain: approve to completed (s) | email | 678 | 680 | 678 / 679 / 680 |
| throughput mean (/s) | sms | 87.1 | 87.1 | 87.1 / 87.1 / 87.1 |
| throughput mean (/s) | email | 86.8 | 86.8 | 86.8 / 86.8 / 86.8 |
| throughput p5 (/s) | sms | 75 | 74 | 74 / 74.5 / 75 |
| throughput p5 (/s) | email | 73 | 74 | 73 / 73.5 / 74 |
| guard: pacer_late_slots_total | sms | 1,145 | 1,178 | 1,145 / 1,161.5 / 1,178 |
| guard: pacer_late_slots_total | email | 1,116 | 1,135 | 1,116 / 1,125.5 / 1,135 |
| guard: sender_post_commit_late_total | sms | 781 | 823 | 781 / 802 / 823 |
| guard: sender_post_commit_late_total | email | 733 | 797 | 733 / 765 / 797 |
| longest silence between request starts (ms) | sms | 865 | 240 | 240 / 552.5 / 865 |
| longest silence between request starts (ms) | email | 864 | 205 | 205 / 534.5 / 864 |
| queue: most send jobs waiting | sms | 58,145 | 58,167 | 58,145 / 58,156 / 58,167 |
| queue: most send jobs waiting | email | 50,887 | 50,796 | 50,796 / 50,841.5 / 50,887 |
| pacer re-read round trip p99 / worst sample (ms) | all | 4.6 / 40 | 5.2 / 59 |  |
| Postgres log: "checkpoints too frequently" lines | all | 0 | 0 | 0 / 0 / 0 |
| Postgres log: checkpoints started by WAL size / by time | all | 1/0 | 1/0 |  |
| Postgres CPU mean (% of one core) | all | 83 | 88 | 83 / 85.5 / 88 |
| Postgres connections max | all | 179 | 154 | 154 / 166.5 / 179 |
| worker CPU mean (% of one core) | all | 25 | 25 | 25 / 25 / 25 |
| host load average (1 min) max | all | 11.4 | 12.7 | 11.4 / 12.1 / 12.7 |
| other project CPU mean (% of one core) | all | 17 | 16 | 16 / 16.5 / 17 |
| consent: customers withdrawn on the channel / skipped with no provider row / sent before / within G after | sms | 581 / 470 / 111 / 0 | 580 / 466 / 111 / 3 |  |
| consent: max lag after the withdrawal (ms; G = 1,500) | sms | 0 | 906 | 0 / 453 / 906 |
| consent: stamped more than 700 ms after (the first grace) | sms | 0 | 1 | 0 / 0.5 / 1 |
| consent: customers withdrawn on the channel / skipped with no provider row / sent before / within G after | email | 542 / 383 / 159 / 0 | 539 / 387 / 150 / 2 |  |
| consent: max lag after the withdrawal (ms; G = 1,500) | email | 0 | 108 | 0 / 54 / 108 |
| consent: stamped more than 700 ms after (the first grace) | email | 0 | 0 | 0 / 0 / 0 |

What the runs say:

- **The bound held in every run: the sender's busiest window was 93, the bound 94, 0 windows over it** (584,704 windows examined). The provider's busiest window was 95; 0 windows over 100 at either side. Before F1 the same two scenarios gave 98 (R3 run 1, email) and 97 (R5 api, both channels).
- **It held with the round trip at its worst**: the probe saw re-read round trips of 135 ms (R5 api) and 84 ms (R3 run 2); the T12a-2 formula would have allowed 102-106 for them. That is what the fix is for: the time the question took is now counted as lateness instead of assumed away.
- **The guard still did the work** (4,574 late slots given up and 3,134 stale sends re-taken in the R2 run), at the same cost (R2 mean throughput 86.8 / 86.9 / 87.1/s).
- **S2, F4 and A2 held** (5,787 withdrawals judged, 0 violations of the 1,500 ms grace, the longest lag 906 ms; 1 message stamped later than 700 ms after the withdrawal: one SMS of R2 run 2, 906 ms, against none in the nine T12a-2 runs, where the longest was 534 ms; one case cannot say whether F1's stricter guard, which re-takes slots more often, widens the tail, so it is reported here as it is); 0 duplicates; 0 failed; the R5 outage assertions held (the breaker saw the outage: `sender_breaker_pauses_total` is in the R5 table).
- **One run was not "clean": r2 run 1: R2.clean.sms, R2.clean.email.** In R2 run 1 each mock answered exactly one `429` of its own limiter (limit 10,000/s) at the same instant (`03:14:46.336` SMS, `.339` email), which paused both channels for the 1 s `Retry-After`: that is the 865 ms silence between request starts. Everything else in the run held, including the sender bound (93 against 94). F6 says what the limiter does; R2 run 2 is the clean one.
- **The provider-side windows are lower too** (R3 email 92-93 against 97 before): fewer late sends means fewer bunches.

## 6. Findings

The T12a-2 runs found no violation of S1 at the provider, S2 or A2 at full size. They found one claim that did not hold (F1, now fixed and re-proven) and four things the documents should say; the T12a-3 re-run found a fifth, small one in the mock (F6).

- **F1. The derived sender-side bound (95; "about 94 by construction", D-022) did not hold under host CPU starvation. FIXED (T12a-3), and re-proven.** Evidence before the fix (T12a-2): R3 run 1 email, busiest window **98** (41 windows over 95; the provider's busiest 97); R5 api-kill run, **97** on both channels (28 and 31 windows over 95; the provider's 97); both with the probe's p99 at 4.6-5.0 ms. In the R5 run the window began at 01:06:45.0825 (SMS) and .0805 (email): both channels at once. **Why:** `Slot.Late` adds `now - rereadAt` to the lateness measured by the *database's* clock, and `rereadAt` was taken when the answer had arrived, so everything between the database reading its clock and the worker timestamping the answer (the network, the worker's scheduler under load average 11-21, GC) was not counted: the formula's `rtt` was an unbounded term. **The fix** (`pacer.go`, `slot.go`): `rereadAt` is taken from the pacer's clock *before* the re-read query is issued. The database's reading lies between that moment and the answer, so `lateness + (now - rereadAt)` can only overestimate, never underestimate; the time the query took counts as lateness. `MaxStartsPerWindow` lost its `rtt` parameter and `DefaultRereadRTT` was removed: the bound is `ceil((1 s + tolerance) / step) + 1` = 94 at the defaults. The one residual is the code between the guard's check and the first byte of the request, which does no I/O. **Test first:** `TestWait_TheTimeTheRereadTookCountsAsLateness` (a re-read seam that advances the fake clock by 50 ms: three of six cases failed on their assertions before the change; the red and green output is in `red-green-t12a3.log`) and the pinned numbers and the perturbation property test of `MaxStartsPerWindow` rewritten without the round trip. **Evidence after the fix** (section 5.8): 6 full-size runs, the sender's busiest window **93**, 0 of 584,704 windows over 94, with the probe's worst re-read round trip up to 135 ms. The cap itself held in every run (provider at most 97).
- **F2. The consent grace** (section 5.7): **consent is re-checked before the wait for a slot: within about 1.5 s of the request at worst (1.19 s seen in small probes; at full size 0.53 s in the T12a-2 runs and 906 ms in the T12a-3 runs, where one SMS of R2 run 2 was stamped that long after the withdrawal); İYS allows 3 business days.** No product change (the same before T18); the README should say 'within about 1.5 s' and not 'right before'.
- **F3. Whole-system silences of 0.3-0.5 s** on both channels at once happen in every full-size run at load average 11-21; the guard absorbs them (hundreds of late slots per run) at a cost of 2-3% throughput. Their source was not isolated; it is not the Postgres checkpointer (0 "too frequently" lines, 0-1 checkpoints per run).
- **F4. `sender_channel_paused_total` counts 429 pauses only. FIXED (T12a-3):** `sender_breaker_pauses_total{channel}` counts the pauses the outage breaker records (not the ones the pacer could not record), exists at zero, and was tested first (`TestWork_TheBreakerCountsEveryPauseItRecords`, `TestWork_AnUnrecordedBreakerPauseIsNotCounted`, the exists-at-zero test). In the R5 SMS-service kill it read 4 (with `sender_not_sent_total` 4, and `sender_channel_paused_total` still 0); the harness asserts it and keeps the `paused_until` samples as a second signal.
- **F5. A message hit by an outage is retried behind the whole backlog** (+400 s in the SMS kill run), because a snoozed River job is rescheduled after the jobs already waiting. Fine for a campaign; it would matter for latency-sensitive traffic.
- **F6. The mock's rate limiter refuses one request after the clock steps back by more than its burst window (T12a-3, R2 run 1).** Both mocks answered one limiter `429` at the same instant (limit 10,000/s, 90 requests/s offered), which cannot happen with a steady clock: `RateLimiter.Allow` caps `emptyAt` at `now + window` after a backward step and then charges the request one more interval, so the first request after a step back of 100 ms or more is refused (`internal/provider/limiter.go`; reproduced with the fake clock in a throwaway test: a 50 ms step is harmless, 150 ms and 300 ms refuse exactly one request, the next one passes). A step of the VM's clock at that instant would explain the simultaneous refusal in two processes; the harness did not record the clock, so the step itself is not proven. Effects: `R2.clean` fails (the run is not clean by its own definition) and the app pauses the channel for the 1 s `Retry-After` (an 865 ms silence); nothing else. It is the mock, not the product; no change was made. The run is kept (`after-f1/r2/run1`) and R2 run 2 on the same code is the clean one.

## 7. The honest S1 claim

*Measured, on this host:* across the 9 full-size runs of T12a-2 (906,383 messages at the provider) and the 6 of T12a-3 (579,626), **0 sliding one-second windows held more than 100 messages per channel at the provider; the busiest held 97 (margin 3)**: clean, with 3% 503s and real 429 pauses, and after killing the worker, the SMS service and the api mid-send. The first runs' fault (101-102 in a clean run) did not recur in 5 clean runs, with the guard giving up hundreds of late slots in each.

*By construction:* the sender starts at most **94** requests per channel in any sliding second, `ceil((1 s + 30 ms) / 11.1 ms) + 1`, with no assumption about the database's or the network's speed: the pacer counts the time its own clock check took as lateness (F1). **Measured on the fixed pacer: the busiest window of request starts was 93 in all 6 runs, 0 of 584,704 windows over 94**, with the host at a peak load average of 9-22 and the probe's worst re-read round trip up to 135 ms. (Before the fix the same two scenarios gave 98 and 97 against a bound of 95.) Arrival at the provider matches the sender's series unless the network or the provider's own delay varies by more than the headroom's 11 slots (about 110 ms) within a second; the largest difference between the provider's and the sender's busiest window was 2 in the T12a-3 runs.

*What is not guaranteed:* the code between the guard's check and the first byte of the request (no I/O, but a garbage collection or a starved scheduler can still stretch it) is the one delay the bound does not cover; the margin to the bound was 1 in every run. Everything after the first byte (the network, the provider's queue) is the headroom's job. The spec's 100 per second held in every run with a margin of at least 3.

## 8. The honest limits

Part B, B7 applies in full (a shared laptop VM, everything at the cap and not above it, durable but not a real disk, one Postgres and a mock beside it, n = 3, one worker and one api, the harness is part of the load, clocks). Additionally:

- **The load average was 11-21**, higher than in the first runs; whole-system silences of up to half a second are a property of that host (F3), not a measured property of the product.
- **The round-trip probe is information only** since F1's fix: a separate process, the same statement, the same network path, no shared Go scheduler or pool. It no longer enters any assertion.
- **n = 3 for R2 (2 after F1, one of them not clean), 2 for R3, 1 for each R5 target and R6.** The after-F1 evidence is 6 runs: R3 x2, R5 SMS-service and api, R2 x2; the worker kill, R6 and a third R2 run were not repeated on the fixed pacer. "0 of N windows" is the statement, not "never"; the R5 and R6 numbers are single runs.
- **R6's `at` to receipt latency** is only valid because the viewers share the VM's clock with the api.
- **The runs were taken on uncommitted changes:** T12a-2 on commit `b226ec9` plus this task's harness changes (the check `S1.sender-bound-worst` exists only in its R6 run and the raw control); T12a-3 on commit `6ff68d5` plus the pacer change, the breaker metric and the harness change, all uncommitted.
- **Unsupportable here, and not claimed:** throughput above 100/s, replica scaling, the durability cost, the real provider's behaviour.

## 9. How to reproduce

Needs Docker (Compose v2.15 or newer), Go, about 4 GB for the Docker VM. Nothing here is part of `make test`. Every target resets the stack (`docker compose down -v`, then up with the 100,000-customer seed), so stop your own copy first; `make load-down` removes it afterwards.

```sh
make load-controls     # the detectors must trip (about 5 minutes)
make load-r2           # 3 x ~12 minutes at the cap, then the attempt-record cost
make load-r3           # faults and real 429 pauses, 2 runs (about 27 minutes)
make load-r5           # kill the worker, then the api, mid-send
make load-r5-provider  # kill the SMS service
go run -tags load ./test/load r5 -targets sms-service,worker,api   # the three in one go
make load-r6           # 990 viewers and 20 compose runs
# T12a-3 (after F1), written to docs/load-testing/after-f1:
go run -tags load ./test/load r3 -continue -out docs/load-testing/after-f1
go run -tags load ./test/load r5 -targets sms-service,api -out docs/load-testing/after-f1
go run -tags load ./test/load r2 -runs 1 -out docs/load-testing/after-f1
go run -tags load ./test/load r2 -runs 1 -first-run 2 -out docs/load-testing/after-f1   # run 1 had F6
go run -tags load ./test/load aggregate                    # rebuild the min/median/max files
```

The console output of every step is in `docs/load-testing/logs/` (`r2.log`, `r3.log`, `r5.log`, `r6.log`, the controls, `matrix.status` with the start and end times), with two extracts used above: `r2-longest-silences.txt` (the longest gaps between request starts per campaign and channel, taken from the database after R2) and `r3-run1-email-window-98.txt` (every request start of R3 run 1's email channel around the window of 98).

Flags: `-small` (a 15-second audience, for trying the harness), `-runs N`, `-first-run N`, `-continue`, `-reset=false`, `-cap 100`, `-out DIR`. A run exits non-zero when an assertion fails and prints each assertion with its numbers; the same assertions are in each run's `summary.json` under `checks`. The unit tests of the harness's arithmetic (`test/load/measure`, `test/load/viewer`) run in `make test`.

## 10. What is left

1. **Take the README wording** for S1 (section 7) and F2 ("within about 1.5 s", not "right before"); F1 and F4 are done.
2. **Not repeated on the fixed pacer:** the worker kill, R6 and a third R2 run. Their T18 results stand (S1 held at the provider in all), but their sender-bound rows are "before F1".
3. Not attempted and not claimed: throughput above 100/s, replica scaling, the cost of durability on real disks (T12b).

---

# Part B. The first runs (before the fix), kept as found

What follows is the report of the first runs of 2026-11-27, unchanged except that its links point to `load-testing/before/` and that the headings are one level deeper. D1 and D2 below were fixed by T18 (D-022); Part A is the proof on the fixed code.

## Load proof (T12a)

The real `docker compose` stack, driven through nginx at the spec's own limit, with the assertions written as code. The harness is `test/load/` (Go, build tag `load`, never part of `make test`); it exits non-zero when a property is violated, and everything it measured is under `docs/load-testing/before/`.

**Read this first: the proof is not complete, and it found two defects.**

- **The 100 messages per second per channel cap (S1) is not guaranteed.** Two of the three clean R2 runs (faults off, about 110,000 messages each) crossed it: run 1 had sliding one-second windows of 102 SMS and 101 emails, run 3 one of 101 SMS, measured by the provider's own statistic and by the sender's own request starts; run 2 held with a margin of 2. With the pacer's headroom at 20% a run held with a margin of 13. See section B6, D1.
- **After a provider outage the provider sees a burst above the cap** (141 in one second, SMS service killed and restarted) although the sender's own series stays at 93: requests that hung during the outage are delivered together when it returns. See D2.
- Everything else that was asserted held: nobody was messaged twice, every message ended in one final state, every provider row reconciles with a message of the campaign, and consent withdrawn in the middle of a send was honoured (no message stamped after the withdrawal plus the grace; the largest lag seen was 298 ms in the full-size runs and 517 ms in the small probes, against a grace of 700 ms). The 990 live viewers all got the final snapshot with no 5xx.
- **Not run at full size** (and why): R3 (faults), R5 (chaos) and R6 (viewers) were run only as **small** campaigns (about 1,200 messages per channel) to prove the harness and to look for more defects, because a fix for D1 changes the pacer and the full-size evidence must be taken on the fixed code. They are reported in section B5 as probes, not as proof. Section B9 lists exactly what is left.

### B1. What was run and why

| Run | What it proves | Size | Status |
|---|---|---|---|
| **Controls** | The detectors work: they trip on a deliberate breach, on a duplicate posted by hand, on an untagged row, on the wrong campaign id. | small | done, section B4 |
| **R2 clean** | S1, S2, A2, F4 at the cap, no faults | 59,119 SMS + 51,762 email per run, 3 runs | done: runs 1 and 3 failed S1, run 2 passed (section B5.1) |
| **R2, headroom 20%** | Whether the pacer's headroom setting alone removes the breach (an experiment, not the product's setting) | one run | done |
| **R3 faults** | The same under 3% 503, 1% lost acknowledgement, 0.2% random 429 and a mock limit under the pacer's target | small probe only | harness proven, not full size |
| **R5 chaos** | Crashes of the worker, the SMS service and the api mid-send | small probe only | harness proven, not full size |
| **R6 viewers** | 990 live viewers and 20 concurrent compose runs beside a send | small probe only | harness proven, not full size |
| T12b (R1, R4) | The provider alone and the rates above the cap | | not this task |

Requirements: S1 (the cap), S2 (nobody twice; retries and idempotency), A2 (consent), F4/F5 (send, live status), T1 (metrics), D-020 (what the attempt record costs).

### B2. The setup

**Hardware and Docker.** A MacBook (Apple M1 Pro, 8 cores, 16 GB) running Docker Desktop. The Docker VM has **4 CPUs and 3.8 GB**, and it is shared with another project's containers (`supabase_*`, about 11 of them, which used 15% of one core on average and up to 39% during the runs, recorded for every run) and with the test Postgres of `make test`. Docker 20.10.23, Compose v2.15.1. The host's one-minute load average was 6-13 during the runs (macOS services and the Docker VM itself); it is recorded per run. Everything is in `environment.json` (CPU, memory, VM size, image ids, base-image digests, git commit, Postgres settings); `environment.json` is the latest stack's record, and every stack ran the same images, the overrides of each run are in its `summary.json` under `env`.

**Postgres.** `postgres:18-alpine`, one instance for the four databases (`campaign`, `crm`, `messaging`, River in `campaign`), `max_connections=300`, **`fsync=on`, `synchronous_commit=on`, `shared_buffers=128MB`** (the image defaults). So this is a *durable* Postgres on a virtual disk, not the throwaway one `make test` uses (`fsync=off`).

**The stack.** `docker compose -f docker-compose.yml -f compose.load.yml up -d --wait`: the same seven containers as the demo (postgres, crm, sms-service, email-service, api, worker, web) plus the one-shot `crm-seed`. `compose.load.yml` changes one thing, the seed size (100,000 customers, seed 42), and lets the SMS mock have its own rate limit. Nothing is published but `web` on 127.0.0.1:3000, as in the demo. The harness runs on the host and drives the API through nginx like the smoke test; it reaches the providers' stats, the metrics and the databases with `docker compose exec` into the postgres container (it has `psql` and `wget` and sits on the internal network). The two jobs that must run inside the network (the 990 live viewers, and the CRM consent withdrawals) run in throwaway `docker run --rm` containers on the project's networks, with a small cross-compiled Go binary.

**The audience.** The CRM has 100,000 customers and about 2.2 million events. The campaign's rule is "city is one of İstanbul, Ankara, İzmir, Bursa, Antalya, Adana, Konya": **73,359 customers, 59,119 reachable by SMS and 51,762 by email** (consent is about 80% / 70%), so a little over 50,000 per channel, 110,881 messages. The numbers are the same in every run (the seed is fixed).

**Warm-up.** Each scenario starts with a reset (`down -v`, `up`, seed) and a small warm-up campaign (about 1,200 messages) so the first measured run does not pay for cold pools. R2's three runs share one stack; each R5 kill, each control and the headroom run get a stack of their own.

**Seeds.** CRM seed 42 (`crm seed --customers 100000 --seed 42`); `MOCK_FAULT_SEED=1`; the harness draws nothing at random (the withdrawn customers are ordered by `md5(customer_id || 'k42')`).

### B3. How the assertions measure, and why they cannot pass by accident

**Two S1 series, because they count different things.**

1. **At the provider** (`provider_messages.accepted_at`, stamped by the SMS/email service when it stores a message). It counts *stored messages*: a request refused with 429 or 503 is not in it, and a replay adds no row. The provider's own `GET /v1/stats` reports the busiest 1 s sliding window of it (`max_in_any_second`), and the harness recomputes the same number from the raw rows (a sliding window starting at every message, half-open, microsecond resolution) and requires the two to agree. The mock stamps *after* its latency sleep, so with random latency each stamp carries independent jitter; **R3 therefore uses a constant latency** (a constant shift keeps every window count).
2. **At the sender** (`message_attempts.started_at`, the worker's clock just before the HTTP call). It counts *requests*: 429s, 5xx and replays too, all of which are paced. This is the arrival-side series.

Both must be at or under the cap, and S1 is asserted **per channel** on the whole channel (every campaign, tagged or not), not on one campaign.

**Sliding windows, not calendar seconds.** A burst split across two calendar seconds is two half-bursts in a per-second bucket. The harness counts, for every message, how many started within the next second, and reports "0 of N windows over 100" with the margin.

**Nothing passes vacuously.** Every S1 and S2 assertion also requires that the thing counted is greater than zero; the provider's count for the campaign must equal the rows read, and **every provider row is reconciled with an app message of the campaign** (by recipient): no orphan row, no message the app calls sent without a provider row, no recipient with two rows. The channel-wide stored count must equal the sum over every campaign in the stack (a row posted without the campaign tag is invisible to the duplicate counter, but not to this).

**Consent (A2) is a real test, not a count.** The CRM keeps only the current consent, so the harness builds the test: at 30% of the send it withdraws consent on both channels for about 1% of the audience through the CRM's real `PATCH /v1/customers/{id}/consents`. Half of them are taken from the *front of the send queue* (the messages the workers are about to send, so the withdrawal races the sends); the rest at random from those still waiting. The CRM's own `consents.updated_at` is the time of the withdrawal. Each withdrawn customer must be either `skipped` with `consent_revoked` and **no** provider row, or have a provider row stamped no later than the withdrawal plus **G**. G is the longest a message can legitimately be between its consent check and the provider stamping it: the consent batch window (20 ms) + the pacer's horizon (500 ms) + 30 ms tolerance + about 150 ms for a slow commit or VM = **700 ms** (800 ms in R3, where the mock adds a constant 50 ms). The maximum lag actually observed is reported. The known edge (the provider has the message from before the withdrawal, but an acknowledgement was lost and the retry saw no consent, so the app says `skipped`) is counted, not failed. Every other provider row is joined to the CRM's consent flag: nobody who did not consent is in it (the CRM changes only the withdrawn customers, which is asserted too).

### B4. The detector works (negative controls)

Before a green run means anything, the harness has to be shown to go red when it should. Each control is a small campaign (1,473 customers) on a stack of its own; the data is in `ctl-breach/`, `ctl-dup/` and `controls/` (`make load-controls`). Every control passed: the detector tripped.

| Control | What was done | Must fail | What happened |
|---|---|---|---|
| **A deliberate breach** | The worker's SMS pacing set to 130/s (target about 117) while the harness keeps asserting 100 | `S1.provider.channel.sms`, `S1.provider.recomputed.sms`, `S1.attempts.sms` (and email's S1 must stay green) | Provider's busiest second **122** (its own statistic), recomputed **121**, sender **121**; 1,083 of 1,185 SMS windows over 100. Email, untouched: 92, 0 windows over. Run plainly (`ctl-breach -raw`) the harness prints the failed assertions and **exits 1** (`controls/ctl-breach-raw.log`). |
| **One extra key by hand** | One more `Idempotency-Key` posted to the SMS service for a recipient the campaign had already messaged, with the campaign tag | `S2.duplicates.sms`, `S2.reconcile.sms` | `accepted 1155, duplicate_recipients 1, max_per_recipient 2`; the reconciliation names the recipient (`duplicates 1`); the exact-count check sees 1,155 against the app's 1,154. |
| **A message nobody tagged** | A message posted to the SMS service without the campaign tag | `S2.sum.sms` (and `S2.duplicates.sms` must stay green: the per-campaign duplicate counter cannot see it) | Only the sum check failed: `channel-wide 2340, sum over 2 campaigns 2339`. That is why the channel-wide count is asserted against the sum of the campaigns. |
| **The wrong campaign id** | The provider asked about a campaign id that does not exist: every count is 0 and a bare `duplicates == 0` would pass | the S1/S2 checks of both channels | Every one of them failed (`accepted 0`, `phantoms 1154`, `app 1154, provider 0`), as did the consent checks that depend on provider rows. A zero is never a pass. |

The baseline the controls start from also passed every assertion on the untouched campaign (so the trips are caused by the injections), including a consent withdrawal in the middle of that run.

The harness's own arithmetic (`test/load/measure`: sliding windows, consent verdicts, reconciliation, recovery detection, summaries, charts; `test/load/viewer`: the live-stream client) was written test first and is covered by ordinary tests that run in `make test`. They were also mutation-checked: 22 hand-made faults (an off-by-one in the window, ties not counted, an empty report passing, a violation at exactly G, phantoms not failing, a percentile rounding down, ...); 21 are caught, and the 22nd (skipping SSE comment lines, which are ignored anyway) is equivalent.

### B5. Results

#### B5.1. R2, clean: three runs at the cap

Faults off, no mock limiter (`MOCK_FAULTS=off`, `MOCK_RATE_LIMIT=10000`, and the harness asserts `rate_limited.limiter == 0`), a fresh stack, a warm-up campaign, then three campaigns one after the other on the same stack. The three campaigns are the same rule, so the audience shrinks a little each time by the customers the previous run's withdrawal took out (run 3: 58,540 SMS and 51,214 email). Per run: 110,881 messages at the start, about 11 minutes. Per-channel numbers; every figure is in the run's `summary.json`.

| measure | ch | run 1 | run 2 | run 3 | min / median / max |
|---|---|---|---|---|---|
| audience (messages) | sms | 59,119 | 59,119 | 58,540 | 58,540 / 59,119 / 59,119 |
| audience (messages) | email | 51,762 | 51,762 | 51,214 | 51,214 / 51,762 / 51,762 |
| provider: busiest 1 s window, whole channel (cap 100) | sms | 102 | 98 | 101 | 98 / 101 / 102 |
| provider: busiest 1 s window, whole channel (cap 100) | email | 101 | 98 | 99 | 98 / 99 / 101 |
| provider: windows over 100 / windows examined | sms | 2/58,663 | 0/58,668 | 1/58,073 |  |
| provider: windows over 100 / windows examined | email | 1/51,379 | 0/51,373 | 0/50,830 |  |
| provider: its own max_in_any_second for the campaign | sms | 102 | 98 | 101 | 98 / 101 / 102 |
| provider: its own max_in_any_second for the campaign | email | 101 | 98 | 99 | 98 / 99 / 101 |
| sender: busiest 1 s window of request starts | sms | 102 | 98 | 101 | 98 / 101 / 102 |
| sender: busiest 1 s window of request starts | email | 101 | 98 | 100 | 98 / 100 / 101 |
| sender: windows over 100 | sms | 2 | 0 | 1 | 0 / 1 / 2 |
| sender: windows over 100 | email | 1 | 0 | 0 | 0 / 0 / 1 |
| busiest calendar second at the provider | sms | 97 | 92 | 100 | 92 / 97 / 100 |
| busiest calendar second at the provider | email | 94 | 92 | 99 | 92 / 94 / 99 |
| duplicate recipients / max per recipient | sms | 0/1 | 0/1 | 0/1 |  |
| duplicate recipients / max per recipient | email | 0/1 | 0/1 | 0/1 |  |
| accepted at the provider | sms | 58,663 | 58,668 | 58,073 | 58,073 / 58,663 / 58,668 |
| accepted at the provider | email | 51,379 | 51,373 | 50,830 | 50,830 / 51,373 / 51,379 |
| drain: approve to last accepted (s) | sms | 655 | 656 | 652 | 652 / 655 / 656 |
| drain: approve to last accepted (s) | email | 574 | 574 | 571 | 571 / 574 / 574 |
| drain: approve to completed (s) | sms | 659 | 660 | 655 | 655 / 659 / 660 |
| drain: approve to completed (s) | email | 659 | 660 | 655 | 655 / 659 / 660 |
| throughput mean (/s) | sms | 89.6 | 89.6 | 89.2 | 89.2 / 89.6 / 89.6 |
| throughput mean (/s) | email | 89.7 | 89.6 | 89.1 | 89.1 / 89.6 / 89.7 |
| throughput p5 (/s) | sms | 87 | 88 | 83 | 83 / 87 / 88 |
| throughput p5 (/s) | email | 88 | 88 | 83 | 83 / 88 / 88 |
| queue: most send jobs waiting | sms | 58,016 | 58,144 | 57,637 | 57,637 / 58,016 / 58,144 |
| queue: most send jobs waiting | email | 50,803 | 50,815 | 50,307 | 50,307 / 50,803 / 50,815 |
| Postgres CPU mean (% of one core) | all | 84 | 80 | 93 | 80 / 84 / 93 |
| Postgres connections max | all | 132 | 136 | 142 | 132 / 136 / 142 |
| worker CPU mean (% of one core) | all | 26 | 25 | 26 | 25 / 26 / 26 |
| host load average (1 min) max | all | 9.3 | 12.7 | 12.5 | 9.3 / 12.5 / 12.7 |
| other project CPU mean (% of one core) | all | 16 | 15 | 16 | 15 / 16 / 16 |
| consent: max lag after the withdrawal (ms, G=700) | sms | 0 | 0 | 298 | 0 / 0 / 298 |
| consent: verdicts | sms | sent before 126, skipped 456 | sent before 128, skipped 451 | sent before 104, in flight, within G 1, skipped 467 | |
| consent: max lag after the withdrawal (ms, G=700) | email | 0 | 0 | 0 | 0 / 0 / 0 |
| consent: verdicts | email | sent before 163, skipped 383 | sent before 159, skipped 389 | sent before 139, skipped 384 | |

**What the table says.**

- **S2 and F4 held in all three runs.** No recipient was messaged twice (0 duplicates, at most 1 message per recipient, at the provider, for every one of the ~330,000 messages); every message ended in one final state (the states add up to the audience, nothing queued, sending or accepted); every provider row reconciles with a message of the campaign (0 orphans, 0 phantoms) and the provider's count equals the app's accepted-or-beyond count exactly; the channel-wide count equals the sum over all campaigns of the stack. Every message has exactly one attempt row in the attempt record (58,663 rows for 58,663 accepted SMS in run 1), and none needed a second.
- **A2 held in all three runs.** About 610 customers per run were withdrawn in the middle of the send (300 from the front of the queue, the rest at random): 380-470 per channel were skipped with no provider row, 104-163 had already been sent, and in run 3 one SMS was in flight at the moment of the withdrawal and was stamped **298 ms** after it, inside the 700 ms grace. 0 violations; no provider row for anyone who had not consented; no other consent changed.
- **Assertions that failed:** run 1, S1 on both channels (provider channel, provider recomputed, sender); run 2, none; run 3, S1 on SMS (provider channel, campaign, recomputed, sender). Every other assertion passed in every run.
- **S1 did not hold in two of three runs** (D1, section B6): 102 and 101 in run 1, 101 in run 3, 98 in run 2. The typical busiest window sits at 92-93; the extremes follow the stalls described under D1. The drain rate itself is on target: 89.2-89.7 messages a second on average (the pacer aims at 90), p5 of the per-second series 83-88, 652-656 s for SMS and 571-574 s for email, and 655-660 s from approval to `completed` (the last SMS plus the mock's delivery reports).
- **What it cost.** Postgres used 80-93% of one core on average (up to about 1.6 cores in one sample) with 132-142 connections open; the worker 25-26%; the api 8%; the other project's containers 15-16% (up to 39%) of one core beside them; the host's one-minute load average reached 9.3-12.7. The sender kept up the whole time with up to 58,000 jobs waiting in the queue (it is filled at the approval; `queue.svg`).
- **Charts** (per run, in `r2/runN/`): `throughput.svg` (the provider's accepted messages per second per channel against the 100 line), `attempts.svg` (the same for request starts), `queue.svg` (jobs waiting).

![R2 run 1: accepted per second](load-testing/before/r2/run1/throughput.svg)

#### B5.2. Experiment: the same run with the pacer's headroom at 20%

`PACER_HEADROOM=0.20` (target 80/s) is a configuration, not a code, change; it is not the product's default and the result is not part of the S1 evidence. One run, otherwise identical to R2 (`r2-headroom0.20/run1/`): **every assertion held**; the busiest window was **87** on both channels at the provider and 86 and 87 at the sender (margin 13; against 98-102 at the default), the mean rate was 79.7/s, the drain 737 s for SMS and 645 s for email. The two busiest windows again began within 3 ms of each other (22:13:33.843 and .840): the whole-system stall is still there, a smaller burst on a lower rate. This is the evidence for "more headroom absorbs it", with one run behind it.

#### B5.3. What the attempt record costs (D-020)

Measured on the stack after the headroom run, idle (`r2/attempt-cost.json`). A system-level A/B is not possible without changing the product, so the cost is isolated at the statement: the real `transitionMessageSQL` was run under `EXPLAIN (ANALYZE)` with and without its attempt CTE, on the same 100 finished messages, interleaved, three rounds each (300 samples per variant), in transactions that were rolled back.

| | with the attempt row | without |
|---|---|---|
| statement time, median / p95 | 0.251 ms / 0.378 ms | 0.144 ms / 0.262 ms |
| of which the insert into `message_attempts`, median | 0.050 ms (plus 0.026 ms for the foreign-key check) | |

So the attempt row adds about **0.11 ms** to the statement (about 43% of an already small statement) and, at 90 sends a second per channel, about 10 ms of database time per second per channel, around 1% of a core. Storage: **179 bytes per attempt** (116 table + 63 index) against 385 bytes per message row (250 + 134); WAL: about 480 bytes per attempt insert, against about 11 KB per message update (most likely dominated by full-page images, since checkpoints here run back to back). T16's smoke test could not tell the difference (22.7-23.7 s with and without), which is consistent: it is a fraction of a millisecond per message.

#### B5.4. R3, R5 and R6 as small probes

The three other runs exist in the harness and were run once each at **small size** (the 1,473-customer Muğla audience: 1,185 SMS and 1,041 emails, about 15 s of sending), on the same stack, with the same assertions. They prove that the harness works end to end (the kills, the withdrawals, the 990 viewers, the 429 pauses) and they were the way to find D2 early. **They are not the evidence that was asked for**: 15 seconds at the cap says nothing about a 10-minute drain, and the recovery assertions need a baseline longer than the probe's (they fail by design on a probe, and are shown as such). Data: `probes/small/`.

| Probe | What it showed |
|---|---|
| **R3, faults** (3% 503, 1% lost acknowledgement, 0.2% random 429, constant 50 ms latency, SMS mock limit 85/s against the pacer's 90/s) | Every assertion held. SMS: 8 real 429 pauses (`sender_channel_paused_total`, rebuilt from the attempt record: 8, sampled: 9), 14 limiter and 5 random 429s, 73 injected 503s and 9 lost acknowledgements at the provider since the stack started, the warm-up included (2 replayed: `after_ack_lost`), 39 attempts `unavailable`, 33 messages needed two attempts and 2 three, throughput while not paused 71/s, busiest window 91 at the provider and 92 at the sender. Email: one message the provider has but the app says `skipped` (the known ack-lost then withdrawal edge, counted, not failed). Consent: max lag after the withdrawal under G = 800 ms. |
| **R5, kill the worker** (SIGKILL at 38%, started again 10 s later) | The campaign completed; 0 failed, 0 `status_unknown`; 171 River jobs rescued; no duplicate; S1 held at both series (93). |
| **R5, kill the sms-service** | **D2** (provider sees 141 in one second; sender 93). 0 failed. |
| **R5, kill the api** (20 viewers on the stream) | Every viewer noticed the end of its stream 0.12 s after the kill (nginx closes it at once), got 66 `502`s while the api was down, reconnected 14.4 to 17.4 s after the kill (the start command had returned at 12.6 s; the viewers retry every 2 s, and nginx caches the api's address for 10 s, which are the likely reasons for the rest), received a first snapshot whose server time is after the kill, and then `completed`. Nothing failed, nothing was duplicated, S1 held (92). An earlier api-kill probe on a shared stack showed no `502` at all in the viewers' counts (the break timing was not recorded then), so the 0.12 s is one observation to confirm at full size. |
| **R6, viewers** (20 concurrent compose runs, then 990 viewers from a container on the VM's network + 1 from the host) | Every assertion held. 990 of 990 viewers established (12 s with a ramp of 100 a second; the api's `live_subscribers` read 991 of its cap of 1,000), all 990 got `completed`, 59,400 snapshots, **server time to receipt p50 14 ms, p95 35 ms, p99 55 ms, max 76 ms**; nginx logged 1,001 requests, all 2xx, no error line (no `worker_connections` exhaustion at ~2,000 connections); api CPU mean 8% and max 16% of one core, RSS 88 MiB, 2,044 goroutines. 20 compose runs: all completed, 12 turned away first with 503 and retried (see the observations). |

Two harness findings from the probes, both fixed in the harness before the real runs: the "nobody else's consent changed" check must remember every customer ever withdrawn on the stack (two probes ran within a minute of each other), and each R5 kill now gets a stack of its own so the provider's lifetime counters start clean.

### B6. Defects found

Two, both against S1. Neither was fixed here (this task changes no product code); each has its evidence in the data directory named.

#### D1. The cap is exceeded by a stall of the whole system, in a clean run

**What happened.** R2 run 1 (faults off, no mock limiter, nothing killed, the pacer's default target of 90/s for the cap of 100). Of 58,663 SMS and 51,379 email sliding windows, 2 and 1 held more than 100: **102 SMS and 101 emails** in one second. The three series agree: the provider's own `max_in_any_second` (computed by the product's SQL, not by the harness), the harness's recomputation from the raw rows (they are equal), and the sender's own request start times (`message_attempts.started_at`, 102 and 101). A per-calendar-second count would have read 97 and 94 and called the run clean, which is why the sliding window is the assertion. Evidence: `r2/run1/summary.json`, `r2/run1/defect-evidence.json`.

**Why.** The two windows begin 3 ms apart (21:19:09.972 SMS, 21:19:09.975 email). The provider stored nothing for about 130 ms on both channels at once, and then the next 100 ms held 14 and 13 messages where 9 is normal. The same simultaneous stall of 105-136 ms is in the data at 21:16:47.51, 21:21:14.52 and 21:23:10.0: it is the whole system stopping, not one worker. Postgres is the one thing every step shares (the pacer's slot reservation, the "mark sending" write before the call, the provider's own insert) and its log reports `checkpoints are occurring too frequently` and a WAL-triggered checkpoint writing for the entire run on the VM's virtual disk: the likeliest cause, not a proven one. A stall `s` followed by the release of everything that waited puts about `rate x s` extra messages into one window: 90/s x 0.135 s = 12, and 90 + 12 = 102. The pacer's headroom is 10 a second, so any stall over about 110 ms can put a window over the cap. The pacer already gives up a slot when the worker wakes more than 30 ms after it (it did so 238 and 194 times in the run); what it cannot see is a stall *after* that check, in the mark-sending commit or the call. That is the "remaining unguarded delay" noted when T7c merged.

**How often.** Two of the three R2 runs crossed the cap (about 330,000 messages in all): run 1 SMS 102 (2 windows) and email 101 (1 window); run 3 SMS 101 (1 window), email 99, and email's sender series reached exactly 100; run 2 held with 98 on both channels. The calendar-second peak was 100 in run 3. In the 20%-headroom run nothing came near (87). So with the default target the cap is crossed in most clean drains of this size, by one or two messages, once or twice per run; nearly every other window sits at 92-93.

**What the evidence suggests (the orchestrator decides):**
1. Check the lateness again after the mark-sending write, immediately before the HTTP call, and give the slot up if it is late (closes the unguarded delay at its source).
2. More headroom is a configuration, not a code, change (`PACER_HEADROOM`): a window of `rate x (1 + stall)` stays under 100 for stalls up to 250 ms at a target of 80/s. In the experiment of section B5.2 a target of 80/s gave a busiest window of 87 (margin 13) in one run.
3. The compose Postgres runs with default WAL settings (`max_wal_size` 1 GB); at this write rate it checkpoints back to back. Raising `max_wal_size` and `checkpoint_timeout` may remove the stalls themselves. Not tested here.

#### D2. After a provider outage the provider sees a burst the sender never made

**What happened.** The small R5 probe killed the SMS service (SIGKILL) at 34% of a 1,185-message campaign and started it again 10 s later. At the provider **141 messages were stored in one second (46 sliding windows over 100)**, while the sender's own series never exceeded 93 (`S1.attempts.sms` passed: 0 of 1,181 windows over 100). So the sender paced correctly and the provider still saw a burst. Evidence: `probes/small/r5-sms-service/run1/summary.json` and `per_second.csv` (the provider stored 66 messages in second 20, the second it came back, of which only 4 had been *started* in that second).

**Why.** A killed container does not refuse connections: the sender's requests hang in `connect` until the client's 5 s dial timeout (the whole request is bounded at 10 s) (129 `timeout` and 4 `network` attempts, provider call p95 5,000 ms). The ones whose connection attempt was still alive when the service came back were delivered together, on top of the paced stream. This is the same phenomenon as D1 (work held up, then released at once), at the network layer instead of the database.

**What the evidence suggests:** stop starting requests into a provider that is not answering, as already happens for a 429: pause the channel after consecutive timeouts or connection errors (a circuit breaker). That also bounds how many requests are in flight when it returns. Not tested at full size.

**What did *not* go wrong in the same probe.** No message failed: with 5 s per hung connect a 10 s outage uses 2 or 3 of a message's 6 attempts (133 messages needed a second attempt, none a third). An outage much longer than about 30 s would exhaust the retries of the messages being tried at the time; that bound is a property of "6 attempts, a 5 s dial timeout, backoff from 1 s", and it is the number to compare with the outage you want to survive.

#### Observations that are not defects

- **`pacer_snoozes_total{reason="paused"}` counts snoozes that are not pauses.** R2 run 1 recorded 73,792 `paused` snoozes for SMS with no pause at all (`sender_channel_paused_total` has no series). `holdBack` compares `PausedUntil`, which the state query clamps to "now" (`GREATEST(paused_until, now)`), with `NextSlot - horizon`, so whenever the horizon has freed up by the time of the re-read the reason is reported as `paused`. A metric label, no effect on S1 or S2; the real pause counter is `sender_channel_paused_total`.
- **The pacer costs about 1.7 River snoozes per message** (102,003 `snoozed_pacer` jobs for 58,901 SMS in run 1): every message is held back about once before its slot is within the 500 ms horizon, and each is a job reschedule in Postgres. Fine at 90/s; it is the first thing T12b should look at above the cap.
- **The api turns away concurrent compose runs beyond 8 with 503 and `Retry-After: 5`** (by design, `runner.defaultMaxRuns`). With 20 started at once, 12 were turned away and retried; all 20 completed, a run takes 4.4 s at the median (the demo LLM's streaming) and 14.2 s at p95 counting the waits.

### B7. The honest limits

- **A shared laptop VM.** Docker's VM has 4 vCPUs and 3.8 GB, shared with another project's containers and the `make test` Postgres, on a host whose one-minute load average was 6-13 during the runs. The services, the database and the harness's own sampler compete for those four cores. These results show the design **holds its guarantees under that contention**; they say little about absolute capacity.
- **Everything is at the cap, not above it.** The spec's limit is 100 messages a second per channel and the pacer aims at 90. Every number here is "at the cap". Nothing in this document claims throughput above 100/s, scaling with worker replicas, or where the system saturates: that is T12b's job (runs 1 and 4), and a 4-core shared VM cannot answer it.
- **Durable, but not a real disk.** Postgres runs with `fsync=on` and `synchronous_commit=on` (unlike the throwaway one of `make test`) on the VM's virtual disk. The cost of durability on real NVMe or a managed Postgres is not measured and is not claimed.
- **One Postgres for everything, and a mock next to it.** The campaign, CRM and messaging databases share one Postgres instance and one connection budget, and the mock providers write their rows into it, so the system under test and the "provider" compete for the same disk and CPU. That is harder on the app than a provider on another host, and easier in that there is no network between them. A real provider would add latency and its own throttle; the arrival-side series (`message_attempts.started_at`) is what a provider that counts requests would see.
- **n = 3 per scenario.** Min, median and max across runs; no confidence intervals. Each run's per-second series has about 600 samples per channel, which supports a 5th percentile; the S1 evidence is stated as "0 of N sliding windows over the cap in 3 runs, margin M", not "never". A cap breach that needs a rarer coincidence than the load average produced here would not show.
- **One worker, one api.** No replicas, no failover. The crash runs show recovery of one process by restart, not high availability.
- **The harness is part of the load.** It samples the campaign database every 1.5 s (a reading took 20-200 ms, recorded per run), reads `docker stats` every 12 s, and polls the campaign every 2 s. The sampler's reading time is in each run's `postgres.sampler_query_ms_max`.
- **Clocks.** Every instant compared with a database time (the withdrawal, the kill, the provider's stamps) is read from the VM's clock; the host-to-VM offset (about 70 ms) is measured and applied where a host reading is used (the kill instant), and the 990 viewers run inside the VM for that reason.
- **G is derived, not measured.** The consent grace is built from the design's own constants. The harness reports the longest lag it saw; if that ever approached G the bound would be questionable.

### B8. How to reproduce

Needs Docker (Compose v2.15 or newer), Go, and about 4 GB of memory for the Docker VM. Nothing here is part of `make test`, which stays offline. Every target resets the stack (`docker compose down -v`, then up with the 100,000-customer seed), so it takes the project's compose stack down: stop your own copy first. `make load-down` removes it afterwards.

```sh
make load-controls     # the detectors must trip (about 8 minutes)
make load-r2           # 3 x ~11 minutes at the cap, then the attempt-log cost
make load-r3           # faults and real 429 pauses, 2 runs
make load-r5           # kill the worker, then the api, mid-send
make load-r5-provider  # kill the SMS service (kept apart: where D2 is)
make load-r6           # 990 viewers and 20 compose runs
go run -tags load ./test/load r2 -headroom 0.20 -runs 1   # the headroom experiment
go run -tags load ./test/load aggregate                    # rebuild the min/median/max files
```

Useful flags: `-small` (a 15-second audience, for trying the harness), `-runs N`, `-first-run N` (add runs to a series), `-continue` (do not stop at the first failing run), `-reset=false` (use the stack that is up), `-cap 100` (the cap the assertions enforce). A run exits non-zero when any assertion fails and prints each assertion with its numbers; the same assertions are in each run's `summary.json` under `checks`. The unit tests of the harness's arithmetic (`test/load/measure`, `test/load/viewer`) are ordinary tests and run in `make test`.

### B9. What is left

1. **Fix D1 and D2, then take the full-size evidence on the fixed code**: R2 x3, R3 x2, R5 (worker, SMS service, api) and R6 as specified. The harness is ready and each is one command above. Rough cost: R2 about 40 minutes, R3 about 30, each R5 target about 17, R6 about 15.
2. **What the full-size runs will add** that the probes cannot: recovery time after each kill (the harness measures the first 5 s window back at 80% of the run's own pre-kill median), the rescue lag of `RESCUE_STUCK_AFTER` (60 s) and the reconciliation, the number of messages `failed` after a 10 s provider outage at scale (0 in the probe), the 429 pause time against throughput while not paused, and the api's CPU and memory with 990 viewers through a whole drain.
3. **Not attempted and not claimed here**: throughput above 100/s, replica scaling and the point where the system stops scaling (T12b), the cost of durability on real disks.

---

# Part C. Beyond the cap: the provider alone and the send path at 1.5x to 50x (T12b)

Parts A and B are unchanged. This part answers "what happens at 10x or 50x" with measurements, and it says as plainly what it could **not** measure. Everything below is under `docs/load-testing/scaling/`; the harness is `test/load/` (`r1.go`, `r4.go`, `pgsample.go`, `dockerstats.go`, `tables.go`, `k6/r1.js`, `measure/scaling.go`), the stack override is `compose.scaling.yml`, the targets are `make load-r1` and `make load-r4`.

## C0. Read this first

- **Honesty about the machine.** One Docker VM with **4 shared vCPUs and 3.8 GB** on a laptop, Docker Desktop's virtual disk, another project's containers using 16-24% of a core, a host load average of 5-20. **Every absolute number above 100/s in this part is indicative of this machine, not of a server**, and the replica results (C5.4) say more about the VM than about replicas. Each configuration was run **once** (the one repeat, `knee-cap200-repeat`, agrees with its first run to within 5 points). Nothing here is a benchmark.
- **S1 and S2 held in every step of every run, including the runs that collapsed.** In all 12 completed R4 runs the provider's busiest second was at or under the configured cap and the sender's busiest second at or under `pacer.MaxStartsPerWindow` at that cap (for example 265 and 265 against 300 and 280 in the step that delivered 8% of its target), with 0 duplicates and every provider row reconciled. The cap check is the one that matters for the project, and no step broke it. (A defect would have stopped that line; none was found.)
- **The provider alone (R1) is not the first limit.** The SMS service sustained **2,000 requests/s** at p99 84 ms and 0 errors (3,000 with a pool of 40 connections instead of 10): **20x the spec's cap**, with 10% and 50% replayed keys costing only a little (C3).
- **The send path is.** Its first limit is **the pacer's one hot row**, at about **135 messages/s per channel (1.35x the spec's cap of 100, 1.5x its target)**, and the way it fails is not a plateau: above the knee throughput **falls** (74% of target at a cap of 200, 8% at 300, under 1% at 1,000 and 5,000), because every refused or late slot is another lock wait on the same row (C4). The expectation in the spec ("one autocommit UPDATE per slot, serialised by the row lock") is **confirmed**, with a sharper mechanism than expected: it is not the slots that saturate the row, it is the 2.5 refused attempts per message on top of them, and what turns the knee into a collapse is a stale clock (G2).
- **Prototyped fix (throwaway, not merged): group slot reservation** (one UPDATE books a block of slots for every request that arrived within 1 ms). Same VM, same step: a cap of 300 went from **8% to 89% of target** (240 messages/s per channel, the row's lock waiters from 132 to 0, 83,265 acquire statements to 1,643). It is a recommendation, with its diff in `scaling/prototype/`; the product code is untouched.
- **Behind it there are at least two more limits, and the VM cannot show which is last:** per-event NOTIFY (a database-wide lock at commit, G3) and the shared Postgres commit path (WAL flush waits; **18 commits per message as-is and 13.6 on the pacer prototype, not 3**, of which about 7 flush WAL, G7). With the pacer prototype and the NOTIFY gate, 300 messages/s per channel completed; 500 reached 25-55% of target, 1,000 reached 11-35%; with `synchronous_commit=off` (non-durable, labelled) the same steps reached 74-78% and 40-46% (about 1.9x the messages in all).
- **What I did not get:** the 50,000-message audience per channel at any rate above 100/s (the runs that completed used 7,396 SMS and 6,405 email; the 59,119/51,762 attempts did not finish above 500/s), the 5,000/s step, and any gain from worker replicas (2 and 4 replicas did not finish). C8 lists every cut.

## C1. What was run

| Run | What | Size | Result |
|---|---|---|---|
| **R1 provider alone** | SMS service only, faults off, limiter 100,000/s, no delivery status moving. Open-loop ramp 100, 200, 400, 700, 1,000, 1,500, 2,000, 3,000 req/s, 30 s a step; **unique keys, then 10% and 50% repeated keys** from the earlier phase. k6 0.58.0 in a container on the compose network. | 3 phases x 8 steps, about 4.5 min each | all assertions held; saturation between 2,000 and 3,000 req/s (pool 10) |
| R1, pool 40 | the same, `DB_MAX_CONNS` 40 on the service, steps 2,000-5,000, unique and 50% repeats | 2 phases x 4 steps | 3,000 sustained, 4,000 breaks |
| **R4 knee** | the whole send path, cap 100, 150, 200, 300 per channel, workers/pool/horizon/Postgres sized together, İzmir audience (7,396 SMS, 6,405 email), `MOCK_FAULTS=off`, mock limiter off | 5 runs | S1/S2/A2/F4 held in all; throughput 99%, 95%, 74-79%, 9% of target |
| R4, `synchronous_commit=off` | cap 200, the same | 1 run | 99% of target (non-durable) |
| R4, as-is above the knee | cap 500, 1,000, 5,000, Muğla audience (1,185 SMS, 1,041 email) | 3 runs | 500 finished at 17% of target; 1,000 and 5,000 did not finish in 4 minutes (evidence kept) |
| **R4, prototype** | cap 300, 500, 1,000, 5,000 on the pacer prototype (and the NOTIFY gate from the second variant), sync on and off, two audience sizes; replicas 2 and 4 | 13 runs, 5 completed | C5 |

Requirements: S1 (the design above the cap), S2, T1, D-020 (the attempt log is in every run's cost), and the spec's runs 1 and 4. Assertions per R4 run are the Part A ones (`F4.completed`, `F4.terminal`, `S1.*` at the configured cap, `S1.sender-bound` at the bound for that cap, `S2.*`, `A2.approval`, `R2.clean`: the mock's limiter and faults never fired, `G.guard`); consent withdrawal mid-send was not repeated here (A2 at scale was Part A's).

**The generator (R1).** k6 was available (`docker pull grafana/k6:0.58.0` took 8 s, digest `sha256:6a4eabc3...`), so k6 is the generator, as the spec asked. It is **open-loop** (`constant-arrival-rate`: arrivals are started on a schedule whatever the service answers, so a slow answer cannot slow the offered load down); a request that finds no free virtual user is counted as **dropped**, which a step reports as a generator limit. It runs in a container on `campaign-composer_backend`, not through a forwarded port; the keep-alive pool is the virtual users (at least the concurrency the SLO needs, 1,200 at most because the VM has 3.8 GB); replay keys come from the earlier phase (a repeat carries the same body and the same tags, byte for byte; the script counts a repeat that found no key, there were none); and `docker stats` is read once a second for every container, including the generator's. Its CPU is in every table row: **at 2,000/s k6 used 58% of a core against 70% for Postgres and 60% for the service; at 3,000/s 72%, 79%, 66%.** The generator is not free, and above 3,000/s it and the service share the same 4 vCPUs (the 4,000 and 5,000 steps with pool 40 are bounded by both, and are reported as such).

**The SLO of R1** (stated before running, `r1SLO` in `test/load/r1.go`): p99 <= 250 ms, errors <= 0.1% of started requests, at least 95% of the offered rate served, and dropped arrivals under the same 0.1%. The first step that misses it is "the saturation point"; the step before is "sustained". After the first R1 run, the rule for dropped arrivals was changed from "any" to "more than 0.1%" (38 dropped of 60,000 arrivals at 2,000/s with 50% repeats had broken a step that served every request it started), test first (`harness-tests-red.log`); the tables below apply the final rule to the recorded numbers.

**The coherent configuration of R4** (amendment 1): per step, the cap, the workers per queue, `PACER_HORIZON`, `DB_MAX_CONNS` and Postgres's `max_connections` move together, by a function with tests (`measure.Size`, mutation-checked: `harness-mutation.txt`, 22 of 22 killed):

```
workers per queue (total) = ceil(cap x (horizon + job time) x 1.3)      job time assumed 50 ms; 30% for the jobs that snooze and come back
pool per replica          = min(300, ceil(2.5 x workers per queue per replica))
max_connections           = ceil((replicas x pool + 40 api + 2 x 10 messaging pools + 10 crm + 40 harness) / 50) x 50, at least 300
```

At 1,000/s and above the horizon is shortened (250 ms, then 100 ms) so the worker count stays inside the connection budget (3.8 GB cannot hold 700 Postgres backends). Postgres runs with `pg_stat_statements`, `track_io_timing`, `track_wal_io_timing` and `synchronous_commit` set by `PG_SYNC_COMMIT` (`compose.scaling.yml`; `on` unless a run says otherwise). Every run's environment is in `r4/environment-<run>.json`. 

## C2. How R4 measures (what is new)

- **Target and attainment.** The pacer's target at a cap is `1 / SlotInterval(cap, 10%)` (90, 135, 180, 270, 450, 899, 4,500). `sustained` is the rate between the 10th and 90th percentile of the provider's `accepted_at` (`measure.SustainedRate`): the plateau without the ramp at either end, because these sends last 20-120 s, not 11 minutes.
- **The cap check at every step** is Part A's, at the configured cap: the provider's busiest sliding second (the service's own number and the harness's recomputation) <= cap, and the sender's busiest sliding second of request starts <= `pacer.MaxStartsPerWindow(cap, headroom, tolerance)` (94 at 100; 141, 187, 280, 465, 928 at the other caps). A breach is a stop-and-report defect and not a knob; there was none.
- **The pacer's late slots** (`pacer_late_slots_total`, `sender_post_commit_late_total`) are reported per step beside the pacer's slots: the share of given-up slots is a limit in its own right (C4).
- **Evidence of the limiting resource** per run (`r4.json`): the River send jobs running against the configured workers; the Postgres backends on `channel_throttle` and how many wait for a lock (a 1 Hz sample of `pg_stat_activity`); the wait-event profile; `pg_stat_statements` for the pacer's reservation, the state change with its attempt row (D-020) and the provider's insert; WAL fsyncs per second and their mean (`pg_stat_io`); commits per message; the CPU of every container in the sending window; the pacer's wait and lateness histograms (upper bounds from the buckets).
- A run that does not finish within its deadline has no summary (its assertions need a finished campaign); `partial.json` keeps where the messages stood, the wait profile, the slowest statements and the pacer's counters.

## C3. R1: the SMS service alone

Full tables: `scaling/r1/<phase>/steps.csv` (and `.json`, `latency.svg`, `throughput.svg`, `cpu.svg`, `pg_stat_statements.csv`). The SMS service's pool is 10 connections, as in the product's compose. Each row is a 30 s step on one stack, **indicative** (4 shared vCPUs).

**Unique keys, pool 10**

| offered /s | served /s | errors | dropped | p50 ms | p95 ms | p99 ms | Postgres CPU % | service CPU % | k6 CPU % | commits /s | WAL fsync /s (mean ms) | SLO |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| 100 | 100 | 0 | 0 | 1.0 | 1.8 | 3.0 | 6 | 7 | 10 | 220 | 100 (0.26) | met |
| 200 | 200 | 0 | 0 | 0.8 | 1.5 | 3.0 | 9 | 11 | 12 | 418 | 198 (0.24) | met |
| 400 | 400 | 0 | 0 | 0.8 | 1.7 | 5.6 | 16 | 20 | 20 | 816 | 395 (0.24) | met |
| 700 | 700 | 0 | 0 | 0.8 | 3.2 | 10.1 | 26 | 33 | 31 | 1,406 | 675 (0.26) | met |
| 1,000 | 1,000 | 0 | 0 | 0.9 | 3.9 | 12.2 | 37 | 40 | 37 | 1,999 | 945 (0.27) | met |
| 1,500 | 1,500 | 0 | 0 | 1.0 | 11.4 | 58.5 | 52 | 55 | 47 | 2,993 | 1,341 (0.28) | met |
| **2,000** | 2,000 | 0 | 0 | 2.0 | 53.3 | **84.2** | 70 | 60 | 58 | 3,989 | 1,398 (0.41) | **met (highest sustained)** |
| **3,000** | 2,735 | 0 | 7,959 of 90,003 | 293.8 | 498.5 | **564.5** | 79 | 66 | 72 | 5,430 | 1,002 (0.72) | **broken: p99, achieved 91%, dropped** |

**50% repeated keys, pool 10** (the replay-heavy phase; the 10% phase is in `r1/replay10/` and sits between the two)

| offered /s | served /s | p50 / p95 / p99 ms | first-send p99 | replay p50 / p99 | commits per request | Postgres CPU % | SLO |
|---|---|---|---|---|---|---|---|
| 100 | 100 | 1.2 / 2.5 / 4.2 | 3.1 | 1.4 / 4.7 | 3.2 | 8 | met |
| 1,000 | 1,000 | 1.1 / 8.9 / 46.3 | 42.4 | 1.2 / 49.5 | 3.0 | 53 | met |
| 1,500 | 1,500 | 1.1 / 8.2 / 32.0 | 27.1 | 1.3 / 36.7 | 3.1 | 64 | met |
| **2,000** | 1,999 | 2.0 / 60.4 / 145.4 | 113.0 | 2.2 / 213.3 | 3.0 | 86 | met (38 of 60,001 arrivals dropped, 0.06%) |
| **3,000** | 2,477 | 334.3 / 760.3 / 829.8 | 484.9 | 581.4 / 866.8 | 3.0 | 94 | **broken** |

**Pool 40** (`r1-pool40/`): 2,000 and **3,000 sustained** (p99 67.7 and 82.3 ms; Postgres CPU 66% and 84%), 4,000 broken (p99 165 ms but 2,054 of 120,004 arrivals dropped: the generator at 67% of a core on a shared VM can no longer start them), 5,000 broken (p99 446 ms, 3,862/s served, 34,138 dropped). With 50% repeats, 3,000 broke (p99 288 ms, 1,540 dropped) and 2,000 held.

What this says:

- **Saturation point: between 2,000 and 3,000 requests/s per service, 20x to 30x the spec's 100.** At 2,000/s, p99 is 84 ms for new keys and 145 ms with half the requests repeated; the error count is 0 in every step of every phase (no 429, no 5xx, no connection failure), and the mock's own limiter and faults never fired (`R1.clean`).
- **What limits it is the service's pool of 10 connections, not CPU.** The same 3,000/s step is sustained with a pool of 40 (p99 82 ms) at the same CPU (Postgres 84% against 79%, service 64% against 66%). With 10 connections, each request holding one for two round trips and a WAL flush (an estimated 3.5 ms at the rate where it broke, of which the WAL flush was 0.72 ms), the ceiling is 10 / 3.5 ms = about 2,850/s; it broke at 2,735. A pool of 40 moves the limit to roughly where Postgres reaches 100% of a core (4,000/s), next to the generator's own limit.
- **A replay is not cheaper than a first send, it is dearer.** A first send is two statements (the key lookup and the insert: 2.0 commits per request); a replay is four (lookup, an insert that finds the key and does nothing, a read of the stored row, an update of the replay count). Measured: 3.0 commits per request at 50% repeats, and a replay's p50 is 1.0-1.5 ms against 0.8-1.0 for the unique-key phase at the same rates, with a longer tail (p99 49.5 against 12.2 ms at 1,000/s). The mock's own comment says a real provider answers a replay before its limiter; ours answers it with more database work than a first send, which is the right order for S2 and the wrong one for cost (G9: a replay could be served from one read).
- **Postgres is far from saturated by the provider alone** (37% of a core at 1,000/s, 70% at 2,000/s); the WAL flush stays at 0.24-0.41 ms up to about 1,400 fsyncs a second and doubles at 3,000/s.
- **R4 is capped by this.** "Cap R4 at about 70% of R1's saturation point" gives 1,400 requests/s per channel here (2,000 x 0.7); both services also share one Postgres, so the R1 numbers are an upper bound for R4's. The R4 steps at 500 and 1,000 are inside it; **the 5,000/s step is not, and above 1,400 the provider is the bottleneck by definition** (it was not reached anyway).

## C4. R4, first limit: the pacer's hot row

Per-run numbers are in `r4/<run>/run1/r4.json` (and `summary.json`, `per_second.csv`, `throughput.svg`, `attempts.svg`, `queue.svg`, `pg_stat_statements` inside `r4.json`). Audience: İzmir (7,396 SMS, 6,405 email) unless the row says otherwise. Both channels are driven at the same cap at the same time; one value per channel is shown for SMS / email.

| run | cap | workers per queue | pool | target /s | sustained SMS / email /s | share of target | provider busiest second (cap) | sender busiest (bound) | late slots given up | refused attempts per message | pacer-row acquires: per channel /s, mean ms | backends waiting on the pacer row, mean / max | Postgres CPU % |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| knee-cap100 | 100 | 72 | 180 | 90 | 89 / 89 | 99% / 99% | 93 / 93 (100) | 93 / 93 (94) | 0.9% / 1.5% | 2.6 | 298, 8.7 | 2.9 / 30 | 85 |
| knee-cap150 | 150 | 108 | 270 | 135 | 127 / 129 | 94% / 96% | 139 / 138 (150) | 138 / 138 (141) | 4.9% / 3.8% | 2.6 | 419, 17.7 | 18.1 / 67 | 123 |
| knee-cap200 | 200 | 143 | 300 | 180 | 133 / 131 | 74% / 73% | 182 / 178 (200) | 182 / 178 (187) | 22% / 24% | 2.5 | 465, 41.4 | 36.2 / 159 | 156 |
| knee-cap200-repeat | 200 | 143 | 300 | 180 | 142 / 138 | 79% / 77% | 185 / 182 (200) | 185 / 181 (187) | 18% / 21% | 2.5 | 481, 36.4 | 31.5 / 128 | 157 |
| **knee-cap300** | 300 | 215 | 300 | 270 | **23 / 26** | **8% / 10%** | 265 / 225 (300) | 265 / 226 (280) | 58% / 61% | 2.9 | 139, 382 | 132 / 298 | 69 |
| asis-cap500-small (Muğla: 1,185 / 1,041) | 500 | 358 | 300 | 450 | 76 / 73 | 17% / 16% | 267 / 194 (500) | 267 / 194 (465) | 79% / 79% | 3.1 | 22,486 statements, 209 ms mean | 200 / 294 | 224 |
| asis-cap1000-small, asis-cap5000-small (same audience) | 1,000 / 5,000 | 390 / 975 | 300 | 899 / 4,500 | **did not finish in 4 minutes** (1,185 SMS: 88 delivered of 1,185 at 1,000/s after 230 s) | - | - | - | 99% (1,000/s: 77,908 of 78,850 slots) | - | acquire mean 300 ms | 166 mean (`Lock:tuple`) | 127 |

(`asis-cap5000-small` has `snapshot-by-hand.txt`: 93,054 of 94,778 SMS slots given up as late, 243 backends in `Lock:tuple`, acquires at a mean of 285 ms, workers logging `pacer: read the state of email: context deadline exceeded`.)

**What the evidence says**

1. **The hot row is the first limit and it is where the spec expected.** Waiters on the pacer's statements: 2.9 on average at a cap of 100, 18 at 150, 36 at 200, 132 at 300 (298 at the worst moment): `pg_stat_activity` wait `Lock:tuple` and `Lock:transactionid` on the `UPDATE channel_throttle`. The row's service rate is **about 420-570 reservations a second per channel (2.1-2.4 ms each: the statement, the commit's WAL flush, the next waiter's wake-up)**; Little's law agrees with the measured wait (36 waiters across 2 rows at 465/s per row = 39 ms; measured 41 ms). Postgres is **not** CPU-bound while this happens (85-156% of 400%, 69% at the collapse), the workers are not (29-39% of a core), the provider is not (call p99 10-43 ms until the collapse).
2. **The ceiling is not the slots, it is the refusals.** The pacer books 1 slot per message but makes **3.6 to 3.9 reservation statements per message at and below the knee (6.0 at a cap of 300)**: `pacer_snoozes_total{reason="horizon"}` is 2.5 per message at every cap from 100 (2.6) to 300 (2.9). Each refused attempt waits in the same lock queue (its `WHERE` is true on the snapshot it started from and false on the row it waits for) and then costs a River snooze and a refetch. Messages per second per channel are therefore about (reservations per second) / (statements per message), within 10%: 298 / 3.6 = 82 at a cap of 100 (measured 89), 481 / 3.9 = 123 at 200 (measured 138-142). **The system's real per-channel ceiling is about 135 messages/s, 1.35x the spec's cap, and the spec's own 100 leaves 35% of room.**
3. **Past the knee it collapses, because the statement's clock goes stale** (G2). `acquireSQL` reads `clock_timestamp()` once at its start; a request that then waits 40-400 ms for the row lock books its slot from that old reading. The slot comes back in the past, the guard (D-022) correctly gives it up as late, and the worker asks again: more lock traffic. **22% of slots were given up at a cap of 200, 58% at 300, 98-99% at 1,000 and 5,000.** The guard did exactly what it should (S1 held with margin in all of these: provider busiest second 265 against 300), at the price of the throughput: each given-up slot is an interval nobody used.
4. **`synchronous_commit=off` lifts the knee, the row is not only disk** (`knee-cap200-syncoff`, non-durable): 178 / 177 of 180 (99%), against 133 / 131 (74%) and 142 / 138 (79%) with it on; 571 reservations a second per channel at 1.75 ms each, against 465 at 2.15 ms; 6 WAL fsyncs a second against 1,387. About a fifth of the row's hold time is the flush, and the rest of the gain comes from the other commits each message makes (G7). It is a diagnosis, not an option (a crash can lose the last commits, and S2's dedupe rests on committed state).
5. **Confirmed or refuted from the spec.** "One autocommit UPDATE per slot, serialised by the row lock": confirmed, and worse (3.6 per message). "~3 commits per message": **refuted**: `pg_stat_database.xact_commit` per message accepted by the provider is **18.3** at a cap of 100 (read-only autocommit statements count; WAL-writing ones cause about 7 fsync-worthy flushes a message, `fsync/s` 1,252 for 176 messages/s), 13.6 with the pacer prototype and 7.6-9.8 with the prototype and `synchronous_commit=off` (17.2 with `synchronous_commit=off` alone at a cap of 200). D-020's attempt row is not the cost: `message.transition+attempt` runs 2 times per message at 0.23 ms (cap 100) to 0.69 ms (prototype, cap 300); the same statement is 5.8-17 ms once the commit path queues (C5).
6. **S1 survived because the guard exists.** Without D-022's give-up rule, the stale slots of the runs at 300 and above would have been sent late and in bunches. They are not: 265 in the busiest second at a cap of 300, never above.

## C5. R4, the next limits (on a throwaway prototype, not merged)

The prototype is `scaling/prototype/batched-slots-and-notify-gate.diff` (about 120 lines on a scratch copy of `internal/campaign/pacer` and `internal/campaign/store/events.go`; the worktree's product code is unchanged: `git status` shows only harness, compose override and docs). **Group slot reservation:** requests that arrive within 1 ms (at most 512) share one UPDATE that books a block of consecutive slots (as many as fit in the horizon, `RETURNING old.next_slot, new.next_slot` of Postgres 18) and hands them out; the rest are refused as before. S1's arithmetic is unchanged (slots stay one interval apart). **NOTIFY gate:** at most one `pg_notify` per campaign per 250 ms from the api (G3).

| run | cap | audience (SMS / email) | sync | sustained SMS / email /s | share of target | provider busiest (cap) | sender busiest (bound) | acquire statements, mean ms | transition+attempt mean ms | commits per message | WAL fsync /s (mean ms) | Postgres CPU % | first limit seen |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| **proto-cap300** | 300 | 7,396 / 6,405 | on | **240 / 236** | **89% / 87%** | 278 / 276 (300) | 277 / 276 (280) | **1,643, 0.5** | 0.69 | 13.6 | 1,089 (0.57) | 154 | `Lock:object` 4.4, `LWLock:WALWrite` 4.3 |
| proto2-cap500-izmir | 500 | 7,396 / 6,405 | on | 111 / 247 | 25% / 55% | 414 / 405 (500) | 416 / 375 (465) | 2,104, 2.6 | 7.24 | 12.5 | **150 (1.51)** | 56 | `LWLock:WALWrite` 6.1 + 2.4 (campaign + messaging) |
| proto2-cap500-izmir-syncoff | 500 | 7,396 / 6,405 | **off** | 351 / 331 | 78% / 74% | 444 / 425 (500) | 441 / 425 (465) | 1,520, 2.1 | 5.76 | 9.8 | 7 (4.42) | 178 | CPU 9.5, `LWLock:BufferContent` 4.4 |
| proto2-cap1000-izmir | 1,000 | 7,396 / 6,405 | on | 96 / 312 | 11% / 35% | 671 / 640 (1,000) | 618 / 726 (928) | 1,301, 3.4 | 14.30 | 10.7 | 170 (1.58) | 63 | `LWLock:WALWrite` 8.7 + 4.1 |
| proto2-cap1000-izmir-syncoff | 1,000 | 7,396 / 6,405 | **off** | 411 / 359 | 46% / 40% | 757 / 750 (1,000) | 819 / 740 (928) | 1,123, 3.0 | 16.87 | 7.6 | 7 (10.7) | 178 | `LWLock:BufferContent` 10.2, CPU 10.9 |

All of these held every assertion (S1 at the cap and the bound, S2, A2, F4, clean mock).

1. **The pacer row is gone as a limit** (acquire statements from 53,841 to 1,123-2,104 for the same messages; waiters 0.0 in every run; mean 0.5-3.4 ms), and the cap of 300 that delivered 8% of its target delivers 89%: 240 messages/s per channel, **1.8x the as-is ceiling** on this VM. The lateness that remains (5% of slots given up at 300) is the guard doing its job.
2. **The next limit is the Postgres commit path of the whole system.** Between 300 and 500 per channel the number of commits the system makes per message (10-14, of which about 7 flush the WAL) times the rate reaches what this VM's disk can flush: with `synchronous_commit` on, the `LWLock:WALWrite` waits become the largest wait of the system (6-9 backends waiting at any moment), `fsync` takes **1.5-1.6 ms against 0.26-0.57 ms before**, and every statement of the send path gets slower together (`message.transition+attempt` 0.69 -> 7.2 -> 14.3 ms; the provider's insert 0.31 -> 1.7 -> 3.7 ms) while **Postgres CPU falls to 56-63%** and the workers idle. It is the same single WAL that the campaign database, the messaging database and River share. **With `synchronous_commit=off` the same steps deliver about 1.9x as many messages in all** (500: 25/55% -> 78/74% of target, 358 -> 682 messages/s over both channels; 1,000: 11/35% -> 46/40%, 408 -> 770), and what remains is CPU (178% of a core) and `LWLock:BufferContent` (10 backends on one buffer at 1,000/s: a hot page, probably the campaign row's key-share locks from the attempt rows' foreign key or a hot index page; **not isolated**).
3. **Per-event NOTIFY is a third, separate limit (G3).** In the prototype's first, big-audience attempts (59,119 / 51,762 messages, `proto-cap500`, `proto-cap1000`), `pg_locks` showed `AccessExclusiveLock` on the **database object** (class 1262) held by sessions in `commit`: a `NOTIFY` takes a database-wide lock at commit, serialising every commit of the campaign database. `ApplyDeliveryEvent` sends one per delivered report (the live hub's own comment says a NOTIFY per send would serialise commits; per report is the same). `Lock:object` was 3.8-7.6 backends on average in those runs and 4.4 in `proto-cap300`. The gate removed it from the wait profile of `proto2-*` (`Lock:object` is absent there); it did not by itself make the big audience finish.
4. **The big-audience attempts did not finish** (`proto-cap500`, `proto-cap1000`, `proto2-cap500`, `proto2-cap1000`, `proto2-cap1000-syncoff`; `partial.json` in each): after 5 minutes at a cap of 500, 12,000 of 59,119 SMS had been accepted (38/s), `message.transition+attempt` took 8-16 ms, `river` statements 24-400 ms, `LWLock:WALWrite` 13-20 backends, Postgres CPU 40-56%, and the api could not answer its own status request (the harness read an empty status for minutes). What differs from the completed 7,396-message runs is the size of the queue (110,000 jobs waiting, each rescheduled 1-2.5 times, with autovacuum on `river_job` running during the send) on top of the commit path; **the run does not separate the two**, so what is claimed is only that **at 500/s per channel and above, with the full-size audience, this VM did not complete a send in 5 minutes with any of the three variants.**
5. **Worker replicas made it worse, not better** (`proto2-cap500-izmir-x2`, `-x4`: the workers split, 200 and 120 pool connections each): neither finished in 3 minutes (x2: 2,918 of 7,396 SMS delivered, fsync 91/s at 2.2 ms, `WALWrite` 7.4; x4: 878, fsync 32/s at 3.9 ms, 37 backends on CPU and `WALWrite` 10.7). More processes add more concurrent committers to the same WAL and the same row of contention, not more capacity: replicas scale the part of the system that was not the limit (the workers used 2-13% of a core). **No gain from replicas was measured, and with the VM's 4 vCPUs none could be.** This is the clearest "do not add workers" result of the task, and the weakest evidence in it (one run each, single pass).
6. **5,000/s: not reached.** As-is it collapsed (above); on the prototype with the Muğla-sized and İzmir-sized audience (`proto2-cap5000-izmir`) the campaign did not finish in 3 minutes (`partial.json`: WAL fsync 33/s at 5.3 ms, 614 commits/s, `WALWrite` 14 backends, workers logging `pacer: read the state ... context deadline exceeded`).

## C6. Overload behaviour worth knowing (not asked for, found on the way)

- **G4. A saturated system burns retry attempts.** In the runs above the cap, workers log `will retry the message ... pacer: read the state of email: context deadline exceeded`: the pacer's second look times out in the pool queue, and the message goes back to River with one attempt used. With `MaxAttempts` of 6 on a send job (`queue/args.go`), a send that stays overloaded long enough turns messages into permanent `failed` (`pacer_unavailable`) instead of waiting. In the runs here no message failed before the harness gave up (it stopped at 3-4 minutes); the risk is read from the logs, not measured to the end.
- **G5. The API cannot answer while the database is saturated.** `GET /v1/campaigns/{id}` returned nothing for minutes in the runs that did not finish (the status stays "unknown" to the dashboard exactly when it is most needed). The api's pool is 40 and its queries wait behind the same commit queue.
- **G6. River's job rescuer logged a deadlock** (`maintenance.JobRescuer: Error rescuing jobs ... deadlock detected (SQLSTATE 40P01)`) once, at 358 workers per queue and a cap of 500 (the first, discarded smoke run). One occurrence, not reproduced; recorded.

## C7. What limits us, and what we would do at 10x and 50x

"Per channel", the spec's cap being 100/s. The estimates are read from the data above and marked as such; the only fixes that were measured are the two prototypes.

| level | first limit (evidence) | what to do | effect (measured or estimated) |
|---|---|---|---|
| **Today, 100/s** | none: 99% of target, the pacer row at 3 waiters | nothing; know that the ceiling is **about 135/s** (C4) | measured |
| **1.5x to 3x (150-300/s)** | **the pacer's hot row**: 2.5 refused attempts per message each wait for one lock; 420-570 reservations/s per channel; slots go stale in the queue and are given up | **group slot reservation** (prototyped), and send fewer refused attempts: size the workers to what the horizon can hold (about cap x horizon, not x 1.3), or let a worker that is early keep waiting in process instead of snoozing back to River | measured on the prototype: 8% -> 89% of target at 300/s per channel; reservations 83,265 -> 1,643 |
| **3x to 5x (300-500/s)** | **the Postgres commit path**: 13.6-18 commits per message (about 7 WAL flushes) through one WAL; fsync 0.3 -> 1.5 ms under 400+ writers; `WALWrite` waits; delivery NOTIFY lock | cut the commits per message (the pacer's second look is a SELECT, the mark-sending and the accepted are two commits, the River snooze and complete are more: merge the mark-sending write and the first look; make delivery reports batch their transaction); a NOTIFY gate; a disk with real fsync latency (a server's NVMe is 10-50x faster than this VM's); WAL on its own volume | measured: `synchronous_commit=off` gives 2-3x at 500 and 1,000/s (a diagnosis, non-durable); the NOTIFY gate removed `Lock:object` from the waits; the rest estimated |
| **10x (1,000/s per channel, 2,000/s overall)** | the commit path again, then **Postgres CPU and a hot buffer** (`LWLock:BufferContent`, CPU 178% of 400%) and the **messaging service's pool of 10** (R1: its ceiling is 2,850/s) | everything above, the messaging pool at 40 (R1), a `message_attempts`/River design that writes less (one write per attempt, not per transition), River on its own database, and measured on a machine with real cores and disk: **this VM could not complete 1,000/s per channel with any variant**; the best (prototype + sync off) reached 40-46% of target | estimated: at 8 commits per message and 2,000 messages/s that is 16,000 commits/s: it needs server-class fsync and 8+ cores on one primary |
| **50x (5,000/s per channel)** | not reachable on one Postgres commit path: 10,000 messages/s x 8 commits = 80,000 commits/s, and R1 says the provider alone saturates at 2,000-3,000/s per service | **partition the send path**: a shard of pacer + queue + attempt log per channel and per customer range (the pacer's `channel_throttle` row is already per channel; make it per shard with a share of the cap), an outbox batch to the provider (one request per N messages, which the contract's 202-and-callback shape allows), dedicated databases for the messaging services, a queue that does not write a row per snooze (a stream or SQS-class broker for the jobs, Postgres only for state) | estimated; nothing here was run at that size |

What does **not** help, on the evidence: **more worker replicas** (C5.5: slower, not faster; the workers were at 2-13% of a core), **more workers per replica** (the worker formula's 30% slack is the refusals: C4.2), **a bigger pool** (the pool was not the limit of the send path; it is of the SMS service, R1).

## C8. Deviations and what was cut

1. **Audience.** The spec asked for 50,000 per channel. Completed R4 runs used **İzmir: 7,396 SMS and 6,405 email** (a send of 20-120 s); the first limit, its collapse and the prototype's gain are measured on that, not at 50,000. The full audience (59,119 / 51,762) was attempted for five prototype runs at 500 and 1,000/s and **none finished** (C5.4). The as-is steps above the knee used Muğla (1,185 / 1,041) because they collapse to 1-3 messages/s and a 50,000 send would take hours.
2. **Cut: the 5,000/s step** (never completed, as-is or on the prototype), **replica scaling 1 -> 2 -> 4 as a gain** (2 and 4 did not finish; no scaling measured), and **the `synchronous_commit=off` variant at 5,000** (none finished). The order of cuts followed the spec's priority: R1 complete, then the R4 caps on one worker, then the sync-off variant, then replicas, then 5,000/s.
3. **Cap 100 on the full audience** was not re-run (Part A's R2 is the reference: 87-88/s of 90 on 51,000-59,000 per channel); `knee-cap100` (İzmir) is the control under the scaling configuration and agrees: 89/s (99%).
4. **One run per configuration.** The repeat of cap 200 (79% / 77% against 74% / 73%) is the only check of that; the two `synchronous_commit` pairs differ by far more than that. The host load average during the runs was 5-20 (`summary.json` of each run), with the other project at 16-24% of a core.
5. **R1 is the accept path only:** the mock's delivery delay was set to 24 h so no status moves and no callback is sent during R1, and the limiter and faults are off. R4 runs the real lifecycle (delivery callbacks to the api) with faults and limiter off.
6. **The pool and sizing** follow the formula of C1; at 5,000/s the horizon was shortened to 100 ms to stay in the VM's connection budget, and replicas were given smaller pools (200 and 120) for the same reason; these are changes of the configuration the formula would give.
7. **The sustained rate** is the 10th-90th percentile plateau; for the 20-50 s sends here it is the better number and the drain mean (in each `r4.json`) is lower.
8. **`-small` audiences and the warm-up:** R4 runs skip the warm-up campaign (`-skip-warmup`): at a collapsed step it alone took minutes. The first measured campaign of each stack therefore pays for cold pools, in the first seconds, which the plateau rate leaves out.
9. **The prototypes** run only from a scratch copy built as `campaign-composer/app:proto` and `:proto2` (no change in the repository's product code, the images are local); they are evidence for a recommendation, not a proposal that is tested (the repository's pacer tests were not run on them).

## C9. Findings of this part

- **G1.** The pacer's single row per channel limits the send path at about 135 messages/s per channel (C4). Fix: group slot reservation.
- **G2.** The reservation statement's clock is read once at its start; under a lock queue a slot is booked from a stale reading, comes back late, and is given up: congestion feeds itself. The fix of G1 removes the queue; reading `clock_timestamp()` inside the update (after the lock is held) removes the staleness at its source.
- **G3.** One `NOTIFY` per applied delivery report takes a database-wide lock at commit (`Lock:object`, class 1262) and serialises the campaign database's commits above about 300 messages/s per channel. Fix: rate-limit the notify per campaign (prototyped) or notify from the hub's tick.
- **G4-G6.** Overload burns River attempts (risk of permanent `failed`), the api cannot answer while the database is saturated, one River rescuer deadlock (C6).
- **G7.** The send path commits **18 times a message today** (13.6 with the pacer fix), not 3; the budget at scale is the commit path, not CPU.
- **G8.** More worker replicas did not help and made the runs on this VM fail to finish (C5.5).
- **G9.** The SMS service answers a repeated key with more work than a first send (4 statements against 2); correct for S2, wasteful at a replay-heavy load.
- **No S1, S2, A2 or F4 violation was found at any step, including the collapsed ones.**

## C10. How to reproduce

```sh
make load-build
make load-r1                                  # R1: the ramp, three phases, about 15 minutes; docs/load-testing/scaling/r1
go run -tags load ./test/load r1 -out docs/load-testing/scaling -r1-name r1-pool40 -r1-pool 40 -r1-steps 2000,3000,4000,5000 -r1-phases unique,replay50
make load-r4 CAP=200 R4_ARGS="-r4-cities İzmir -skip-warmup -r4-name knee-cap200"          # one R4 configuration on a fresh stack
make load-r4 CAP=200 SYNC=off R4_ARGS="-r4-cities İzmir -skip-warmup -r4-name knee-cap200-syncoff"
make load-r4 CAP=1000 R4_ARGS="-r4-horizon 250ms -r4-cities İzmir -r4-deadline 3m -r4-name x"   # workers, pool and max_connections follow measure.Size
go run -tags load ./test/load tables -out docs/load-testing/scaling      # the tables of this part, from the evidence files
make load-down
```

The prototype runs add `-r4-worker-image campaign-composer/app:proto2 -r4-api-image campaign-composer/app:proto2`, with the images built from a copy of the repository to which `scaling/prototype/*.diff` has been applied (`docker build --target app -t campaign-composer/app:proto2 .`). Console logs of every run are in `scaling/logs/`. `scaling/harness-tests-red.log` is the assertion-level red of the new arithmetic (`measure/scaling.go`), `scaling/harness-mutation.txt` its mutation check (22 of 22 killed).
