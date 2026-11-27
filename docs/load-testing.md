# Load proof (T12a)

The real `docker compose` stack, driven through nginx at the spec's own limit, with the assertions written as code. The harness is `test/load/` (Go, build tag `load`, never part of `make test`); it exits non-zero when a property is violated, and everything it measured is under `docs/load-testing/`.

**Read this first: the proof is not complete, and it found two defects.**

- **The 100 messages per second per channel cap (S1) is not guaranteed.** Two of the three clean R2 runs (faults off, about 110,000 messages each) crossed it: run 1 had sliding one-second windows of 102 SMS and 101 emails, run 3 one of 101 SMS, measured by the provider's own statistic and by the sender's own request starts; run 2 held with a margin of 2. With the pacer's headroom at 20% a run held with a margin of 13. See section 6, D1.
- **After a provider outage the provider sees a burst above the cap** (141 in one second, SMS service killed and restarted) although the sender's own series stays at 93: requests that hung during the outage are delivered together when it returns. See D2.
- Everything else that was asserted held: nobody was messaged twice, every message ended in one final state, every provider row reconciles with a message of the campaign, and consent withdrawn in the middle of a send was honoured (no message stamped after the withdrawal plus the grace; the largest lag seen was 298 ms in the full-size runs and 517 ms in the small probes, against a grace of 700 ms). The 990 live viewers all got the final snapshot with no 5xx.
- **Not run at full size** (and why): R3 (faults), R5 (chaos) and R6 (viewers) were run only as **small** campaigns (about 1,200 messages per channel) to prove the harness and to look for more defects, because a fix for D1 changes the pacer and the full-size evidence must be taken on the fixed code. They are reported in section 5 as probes, not as proof. Section 9 lists exactly what is left.

## 1. What was run and why

| Run | What it proves | Size | Status |
|---|---|---|---|
| **Controls** | The detectors work: they trip on a deliberate breach, on a duplicate posted by hand, on an untagged row, on the wrong campaign id. | small | done, section 4 |
| **R2 clean** | S1, S2, A2, F4 at the cap, no faults | 59,119 SMS + 51,762 email per run, 3 runs | done: runs 1 and 3 failed S1, run 2 passed (section 5.1) |
| **R2, headroom 20%** | Whether the pacer's headroom setting alone removes the breach (an experiment, not the product's setting) | one run | done |
| **R3 faults** | The same under 3% 503, 1% lost acknowledgement, 0.2% random 429 and a mock limit under the pacer's target | small probe only | harness proven, not full size |
| **R5 chaos** | Crashes of the worker, the SMS service and the api mid-send | small probe only | harness proven, not full size |
| **R6 viewers** | 990 live viewers and 20 concurrent compose runs beside a send | small probe only | harness proven, not full size |
| T12b (R1, R4) | The provider alone and the rates above the cap | | not this task |

Requirements: S1 (the cap), S2 (nobody twice; retries and idempotency), A2 (consent), F4/F5 (send, live status), T1 (metrics), D-020 (what the attempt record costs).

## 2. The setup

**Hardware and Docker.** A MacBook (Apple M1 Pro, 8 cores, 16 GB) running Docker Desktop. The Docker VM has **4 CPUs and 3.8 GB**, and it is shared with another project's containers (`supabase_*`, about 11 of them, which used 15% of one core on average and up to 39% during the runs, recorded for every run) and with the test Postgres of `make test`. Docker 20.10.23, Compose v2.15.1. The host's one-minute load average was 6-13 during the runs (macOS services and the Docker VM itself); it is recorded per run. Everything is in `environment.json` (CPU, memory, VM size, image ids, base-image digests, git commit, Postgres settings); `environment.json` is the latest stack's record, and every stack ran the same images, the overrides of each run are in its `summary.json` under `env`.

**Postgres.** `postgres:18-alpine`, one instance for the four databases (`campaign`, `crm`, `messaging`, River in `campaign`), `max_connections=300`, **`fsync=on`, `synchronous_commit=on`, `shared_buffers=128MB`** (the image defaults). So this is a *durable* Postgres on a virtual disk, not the throwaway one `make test` uses (`fsync=off`).

**The stack.** `docker compose -f docker-compose.yml -f compose.load.yml up -d --wait`: the same seven containers as the demo (postgres, crm, sms-service, email-service, api, worker, web) plus the one-shot `crm-seed`. `compose.load.yml` changes one thing, the seed size (100,000 customers, seed 42), and lets the SMS mock have its own rate limit. Nothing is published but `web` on 127.0.0.1:3000, as in the demo. The harness runs on the host and drives the API through nginx like the smoke test; it reaches the providers' stats, the metrics and the databases with `docker compose exec` into the postgres container (it has `psql` and `wget` and sits on the internal network). The two jobs that must run inside the network (the 990 live viewers, and the CRM consent withdrawals) run in throwaway `docker run --rm` containers on the project's networks, with a small cross-compiled Go binary.

**The audience.** The CRM has 100,000 customers and about 2.2 million events. The campaign's rule is "city is one of İstanbul, Ankara, İzmir, Bursa, Antalya, Adana, Konya": **73,359 customers, 59,119 reachable by SMS and 51,762 by email** (consent is about 80% / 70%), so a little over 50,000 per channel, 110,881 messages. The numbers are the same in every run (the seed is fixed).

**Warm-up.** Each scenario starts with a reset (`down -v`, `up`, seed) and a small warm-up campaign (about 1,200 messages) so the first measured run does not pay for cold pools. R2's three runs share one stack; each R5 kill, each control and the headroom run get a stack of their own.

**Seeds.** CRM seed 42 (`crm seed --customers 100000 --seed 42`); `MOCK_FAULT_SEED=1`; the harness draws nothing at random (the withdrawn customers are ordered by `md5(customer_id || 'k42')`).

## 3. How the assertions measure, and why they cannot pass by accident

**Two S1 series, because they count different things.**

1. **At the provider** (`provider_messages.accepted_at`, stamped by the SMS/email service when it stores a message). It counts *stored messages*: a request refused with 429 or 503 is not in it, and a replay adds no row. The provider's own `GET /v1/stats` reports the busiest 1 s sliding window of it (`max_in_any_second`), and the harness recomputes the same number from the raw rows (a sliding window starting at every message, half-open, microsecond resolution) and requires the two to agree. The mock stamps *after* its latency sleep, so with random latency each stamp carries independent jitter; **R3 therefore uses a constant latency** (a constant shift keeps every window count).
2. **At the sender** (`message_attempts.started_at`, the worker's clock just before the HTTP call). It counts *requests*: 429s, 5xx and replays too, all of which are paced. This is the arrival-side series.

Both must be at or under the cap, and S1 is asserted **per channel** on the whole channel (every campaign, tagged or not), not on one campaign.

**Sliding windows, not calendar seconds.** A burst split across two calendar seconds is two half-bursts in a per-second bucket. The harness counts, for every message, how many started within the next second, and reports "0 of N windows over 100" with the margin.

**Nothing passes vacuously.** Every S1 and S2 assertion also requires that the thing counted is greater than zero; the provider's count for the campaign must equal the rows read, and **every provider row is reconciled with an app message of the campaign** (by recipient): no orphan row, no message the app calls sent without a provider row, no recipient with two rows. The channel-wide stored count must equal the sum over every campaign in the stack (a row posted without the campaign tag is invisible to the duplicate counter, but not to this).

**Consent (A2) is a real test, not a count.** The CRM keeps only the current consent, so the harness builds the test: at 30% of the send it withdraws consent on both channels for about 1% of the audience through the CRM's real `PATCH /v1/customers/{id}/consents`. Half of them are taken from the *front of the send queue* (the messages the workers are about to send, so the withdrawal races the sends); the rest at random from those still waiting. The CRM's own `consents.updated_at` is the time of the withdrawal. Each withdrawn customer must be either `skipped` with `consent_revoked` and **no** provider row, or have a provider row stamped no later than the withdrawal plus **G**. G is the longest a message can legitimately be between its consent check and the provider stamping it: the consent batch window (20 ms) + the pacer's horizon (500 ms) + 30 ms tolerance + about 150 ms for a slow commit or VM = **700 ms** (800 ms in R3, where the mock adds a constant 50 ms). The maximum lag actually observed is reported. The known edge (the provider has the message from before the withdrawal, but an acknowledgement was lost and the retry saw no consent, so the app says `skipped`) is counted, not failed. Every other provider row is joined to the CRM's consent flag: nobody who did not consent is in it (the CRM changes only the withdrawn customers, which is asserted too).

## 4. The detector works (negative controls)

Before a green run means anything, the harness has to be shown to go red when it should. Each control is a small campaign (1,473 customers) on a stack of its own; the data is in `ctl-breach/`, `ctl-dup/` and `controls/` (`make load-controls`). Every control passed: the detector tripped.

| Control | What was done | Must fail | What happened |
|---|---|---|---|
| **A deliberate breach** | The worker's SMS pacing set to 130/s (target about 117) while the harness keeps asserting 100 | `S1.provider.channel.sms`, `S1.provider.recomputed.sms`, `S1.attempts.sms` (and email's S1 must stay green) | Provider's busiest second **122** (its own statistic), recomputed **121**, sender **121**; 1,083 of 1,185 SMS windows over 100. Email, untouched: 92, 0 windows over. Run plainly (`ctl-breach -raw`) the harness prints the failed assertions and **exits 1** (`controls/ctl-breach-raw.log`). |
| **One extra key by hand** | One more `Idempotency-Key` posted to the SMS service for a recipient the campaign had already messaged, with the campaign tag | `S2.duplicates.sms`, `S2.reconcile.sms` | `accepted 1155, duplicate_recipients 1, max_per_recipient 2`; the reconciliation names the recipient (`duplicates 1`); the exact-count check sees 1,155 against the app's 1,154. |
| **A message nobody tagged** | A message posted to the SMS service without the campaign tag | `S2.sum.sms` (and `S2.duplicates.sms` must stay green: the per-campaign duplicate counter cannot see it) | Only the sum check failed: `channel-wide 2340, sum over 2 campaigns 2339`. That is why the channel-wide count is asserted against the sum of the campaigns. |
| **The wrong campaign id** | The provider asked about a campaign id that does not exist: every count is 0 and a bare `duplicates == 0` would pass | the S1/S2 checks of both channels | Every one of them failed (`accepted 0`, `phantoms 1154`, `app 1154, provider 0`), as did the consent checks that depend on provider rows. A zero is never a pass. |

The baseline the controls start from also passed every assertion on the untouched campaign (so the trips are caused by the injections), including a consent withdrawal in the middle of that run.

The harness's own arithmetic (`test/load/measure`: sliding windows, consent verdicts, reconciliation, recovery detection, summaries, charts; `test/load/viewer`: the live-stream client) was written test first and is covered by ordinary tests that run in `make test`. They were also mutation-checked: 22 hand-made faults (an off-by-one in the window, ties not counted, an empty report passing, a violation at exactly G, phantoms not failing, a percentile rounding down, ...); 21 are caught, and the 22nd (skipping SSE comment lines, which are ignored anyway) is equivalent.

## 5. Results

### 5.1 R2, clean: three runs at the cap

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
- **S1 did not hold in two of three runs** (D1, section 6): 102 and 101 in run 1, 101 in run 3, 98 in run 2. The typical busiest window sits at 92-93; the extremes follow the stalls described under D1. The drain rate itself is on target: 89.2-89.7 messages a second on average (the pacer aims at 90), p5 of the per-second series 83-88, 652-656 s for SMS and 571-574 s for email, and 655-660 s from approval to `completed` (the last SMS plus the mock's delivery reports).
- **What it cost.** Postgres used 80-93% of one core on average (up to about 1.6 cores in one sample) with 132-142 connections open; the worker 25-26%; the api 8%; the other project's containers 15-16% (up to 39%) of one core beside them; the host's one-minute load average reached 9.3-12.7. The sender kept up the whole time with up to 58,000 jobs waiting in the queue (it is filled at the approval; `queue.svg`).
- **Charts** (per run, in `r2/runN/`): `throughput.svg` (the provider's accepted messages per second per channel against the 100 line), `attempts.svg` (the same for request starts), `queue.svg` (jobs waiting).

![R2 run 1: accepted per second](load-testing/r2/run1/throughput.svg)

### 5.2 Experiment: the same run with the pacer's headroom at 20%

`PACER_HEADROOM=0.20` (target 80/s) is a configuration, not a code, change; it is not the product's default and the result is not part of the S1 evidence. One run, otherwise identical to R2 (`r2-headroom0.20/run1/`): **every assertion held**; the busiest window was **87** on both channels at the provider and 86 and 87 at the sender (margin 13; against 98-102 at the default), the mean rate was 79.7/s, the drain 737 s for SMS and 645 s for email. The two busiest windows again began within 3 ms of each other (22:13:33.843 and .840): the whole-system stall is still there, a smaller burst on a lower rate. This is the evidence for "more headroom absorbs it", with one run behind it.

### 5.3 What the attempt record costs (D-020)

Measured on the stack after the headroom run, idle (`r2/attempt-cost.json`). A system-level A/B is not possible without changing the product, so the cost is isolated at the statement: the real `transitionMessageSQL` was run under `EXPLAIN (ANALYZE)` with and without its attempt CTE, on the same 100 finished messages, interleaved, three rounds each (300 samples per variant), in transactions that were rolled back.

| | with the attempt row | without |
|---|---|---|
| statement time, median / p95 | 0.251 ms / 0.378 ms | 0.144 ms / 0.262 ms |
| of which the insert into `message_attempts`, median | 0.050 ms (plus 0.026 ms for the foreign-key check) | |

So the attempt row adds about **0.11 ms** to the statement (about 43% of an already small statement) and, at 90 sends a second per channel, about 10 ms of database time per second per channel, around 1% of a core. Storage: **179 bytes per attempt** (116 table + 63 index) against 385 bytes per message row (250 + 134); WAL: about 480 bytes per attempt insert, against about 11 KB per message update (most likely dominated by full-page images, since checkpoints here run back to back). T16's smoke test could not tell the difference (22.7-23.7 s with and without), which is consistent: it is a fraction of a millisecond per message.

### 5.4 R3, R5 and R6 as small probes

The three other runs exist in the harness and were run once each at **small size** (the 1,473-customer Muğla audience: 1,185 SMS and 1,041 emails, about 15 s of sending), on the same stack, with the same assertions. They prove that the harness works end to end (the kills, the withdrawals, the 990 viewers, the 429 pauses) and they were the way to find D2 early. **They are not the evidence that was asked for**: 15 seconds at the cap says nothing about a 10-minute drain, and the recovery assertions need a baseline longer than the probe's (they fail by design on a probe, and are shown as such). Data: `probes/small/`.

| Probe | What it showed |
|---|---|
| **R3, faults** (3% 503, 1% lost acknowledgement, 0.2% random 429, constant 50 ms latency, SMS mock limit 85/s against the pacer's 90/s) | Every assertion held. SMS: 8 real 429 pauses (`sender_channel_paused_total`, rebuilt from the attempt record: 8, sampled: 9), 14 limiter and 5 random 429s, 73 injected 503s and 9 lost acknowledgements at the provider since the stack started, the warm-up included (2 replayed: `after_ack_lost`), 39 attempts `unavailable`, 33 messages needed two attempts and 2 three, throughput while not paused 71/s, busiest window 91 at the provider and 92 at the sender. Email: one message the provider has but the app says `skipped` (the known ack-lost then withdrawal edge, counted, not failed). Consent: max lag after the withdrawal under G = 800 ms. |
| **R5, kill the worker** (SIGKILL at 38%, started again 10 s later) | The campaign completed; 0 failed, 0 `status_unknown`; 171 River jobs rescued; no duplicate; S1 held at both series (93). |
| **R5, kill the sms-service** | **D2** (provider sees 141 in one second; sender 93). 0 failed. |
| **R5, kill the api** (20 viewers on the stream) | Every viewer noticed the end of its stream 0.12 s after the kill (nginx closes it at once), got 66 `502`s while the api was down, reconnected 14.4 to 17.4 s after the kill (the start command had returned at 12.6 s; the viewers retry every 2 s, and nginx caches the api's address for 10 s, which are the likely reasons for the rest), received a first snapshot whose server time is after the kill, and then `completed`. Nothing failed, nothing was duplicated, S1 held (92). An earlier api-kill probe on a shared stack showed no `502` at all in the viewers' counts (the break timing was not recorded then), so the 0.12 s is one observation to confirm at full size. |
| **R6, viewers** (20 concurrent compose runs, then 990 viewers from a container on the VM's network + 1 from the host) | Every assertion held. 990 of 990 viewers established (12 s with a ramp of 100 a second; the api's `live_subscribers` read 991 of its cap of 1,000), all 990 got `completed`, 59,400 snapshots, **server time to receipt p50 14 ms, p95 35 ms, p99 55 ms, max 76 ms**; nginx logged 1,001 requests, all 2xx, no error line (no `worker_connections` exhaustion at ~2,000 connections); api CPU mean 8% and max 16% of one core, RSS 88 MiB, 2,044 goroutines. 20 compose runs: all completed, 12 turned away first with 503 and retried (see the observations). |

Two harness findings from the probes, both fixed in the harness before the real runs: the "nobody else's consent changed" check must remember every customer ever withdrawn on the stack (two probes ran within a minute of each other), and each R5 kill now gets a stack of its own so the provider's lifetime counters start clean.

## 6. Defects found

Two, both against S1. Neither was fixed here (this task changes no product code); each has its evidence in the data directory named.

### D1. The cap is exceeded by a stall of the whole system, in a clean run

**What happened.** R2 run 1 (faults off, no mock limiter, nothing killed, the pacer's default target of 90/s for the cap of 100). Of 58,663 SMS and 51,379 email sliding windows, 2 and 1 held more than 100: **102 SMS and 101 emails** in one second. The three series agree: the provider's own `max_in_any_second` (computed by the product's SQL, not by the harness), the harness's recomputation from the raw rows (they are equal), and the sender's own request start times (`message_attempts.started_at`, 102 and 101). A per-calendar-second count would have read 97 and 94 and called the run clean, which is why the sliding window is the assertion. Evidence: `r2/run1/summary.json`, `r2/run1/defect-evidence.json`.

**Why.** The two windows begin 3 ms apart (21:19:09.972 SMS, 21:19:09.975 email). The provider stored nothing for about 130 ms on both channels at once, and then the next 100 ms held 14 and 13 messages where 9 is normal. The same simultaneous stall of 105-136 ms is in the data at 21:16:47.51, 21:21:14.52 and 21:23:10.0: it is the whole system stopping, not one worker. Postgres is the one thing every step shares (the pacer's slot reservation, the "mark sending" write before the call, the provider's own insert) and its log reports `checkpoints are occurring too frequently` and a WAL-triggered checkpoint writing for the entire run on the VM's virtual disk: the likeliest cause, not a proven one. A stall `s` followed by the release of everything that waited puts about `rate x s` extra messages into one window: 90/s x 0.135 s = 12, and 90 + 12 = 102. The pacer's headroom is 10 a second, so any stall over about 110 ms can put a window over the cap. The pacer already gives up a slot when the worker wakes more than 30 ms after it (it did so 238 and 194 times in the run); what it cannot see is a stall *after* that check, in the mark-sending commit or the call. That is the "remaining unguarded delay" noted when T7c merged.

**How often.** Two of the three R2 runs crossed the cap (about 330,000 messages in all): run 1 SMS 102 (2 windows) and email 101 (1 window); run 3 SMS 101 (1 window), email 99, and email's sender series reached exactly 100; run 2 held with 98 on both channels. The calendar-second peak was 100 in run 3. In the 20%-headroom run nothing came near (87). So with the default target the cap is crossed in most clean drains of this size, by one or two messages, once or twice per run; nearly every other window sits at 92-93.

**What the evidence suggests (the orchestrator decides):**
1. Check the lateness again after the mark-sending write, immediately before the HTTP call, and give the slot up if it is late (closes the unguarded delay at its source).
2. More headroom is a configuration, not a code, change (`PACER_HEADROOM`): a window of `rate x (1 + stall)` stays under 100 for stalls up to 250 ms at a target of 80/s. In the experiment of section 5.2 a target of 80/s gave a busiest window of 87 (margin 13) in one run.
3. The compose Postgres runs with default WAL settings (`max_wal_size` 1 GB); at this write rate it checkpoints back to back. Raising `max_wal_size` and `checkpoint_timeout` may remove the stalls themselves. Not tested here.

### D2. After a provider outage the provider sees a burst the sender never made

**What happened.** The small R5 probe killed the SMS service (SIGKILL) at 34% of a 1,185-message campaign and started it again 10 s later. At the provider **141 messages were stored in one second (46 sliding windows over 100)**, while the sender's own series never exceeded 93 (`S1.attempts.sms` passed: 0 of 1,181 windows over 100). So the sender paced correctly and the provider still saw a burst. Evidence: `probes/small/r5-sms-service/run1/summary.json` and `per_second.csv` (the provider stored 66 messages in second 20, the second it came back, of which only 4 had been *started* in that second).

**Why.** A killed container does not refuse connections: the sender's requests hang in `connect` until the client's 5 s dial timeout (the whole request is bounded at 10 s) (129 `timeout` and 4 `network` attempts, provider call p95 5,000 ms). The ones whose connection attempt was still alive when the service came back were delivered together, on top of the paced stream. This is the same phenomenon as D1 (work held up, then released at once), at the network layer instead of the database.

**What the evidence suggests:** stop starting requests into a provider that is not answering, as already happens for a 429: pause the channel after consecutive timeouts or connection errors (a circuit breaker). That also bounds how many requests are in flight when it returns. Not tested at full size.

**What did *not* go wrong in the same probe.** No message failed: with 5 s per hung connect a 10 s outage uses 2 or 3 of a message's 6 attempts (133 messages needed a second attempt, none a third). An outage much longer than about 30 s would exhaust the retries of the messages being tried at the time; that bound is a property of "6 attempts, a 5 s dial timeout, backoff from 1 s", and it is the number to compare with the outage you want to survive.

### Observations that are not defects

- **`pacer_snoozes_total{reason="paused"}` counts snoozes that are not pauses.** R2 run 1 recorded 73,792 `paused` snoozes for SMS with no pause at all (`sender_channel_paused_total` has no series). `holdBack` compares `PausedUntil`, which the state query clamps to "now" (`GREATEST(paused_until, now)`), with `NextSlot - horizon`, so whenever the horizon has freed up by the time of the re-read the reason is reported as `paused`. A metric label, no effect on S1 or S2; the real pause counter is `sender_channel_paused_total`.
- **The pacer costs about 1.7 River snoozes per message** (102,003 `snoozed_pacer` jobs for 58,901 SMS in run 1): every message is held back about once before its slot is within the 500 ms horizon, and each is a job reschedule in Postgres. Fine at 90/s; it is the first thing T12b should look at above the cap.
- **The api turns away concurrent compose runs beyond 8 with 503 and `Retry-After: 5`** (by design, `runner.defaultMaxRuns`). With 20 started at once, 12 were turned away and retried; all 20 completed, a run takes 4.4 s at the median (the demo LLM's streaming) and 14.2 s at p95 counting the waits.

## 7. The honest limits

- **A shared laptop VM.** Docker's VM has 4 vCPUs and 3.8 GB, shared with another project's containers and the `make test` Postgres, on a host whose one-minute load average was 6-13 during the runs. The services, the database and the harness's own sampler compete for those four cores. These results show the design **holds its guarantees under that contention**; they say little about absolute capacity.
- **Everything is at the cap, not above it.** The spec's limit is 100 messages a second per channel and the pacer aims at 90. Every number here is "at the cap". Nothing in this document claims throughput above 100/s, scaling with worker replicas, or where the system saturates: that is T12b's job (runs 1 and 4), and a 4-core shared VM cannot answer it.
- **Durable, but not a real disk.** Postgres runs with `fsync=on` and `synchronous_commit=on` (unlike the throwaway one of `make test`) on the VM's virtual disk. The cost of durability on real NVMe or a managed Postgres is not measured and is not claimed.
- **One Postgres for everything, and a mock next to it.** The campaign, CRM and messaging databases share one Postgres instance and one connection budget, and the mock providers write their rows into it, so the system under test and the "provider" compete for the same disk and CPU. That is harder on the app than a provider on another host, and easier in that there is no network between them. A real provider would add latency and its own throttle; the arrival-side series (`message_attempts.started_at`) is what a provider that counts requests would see.
- **n = 3 per scenario.** Min, median and max across runs; no confidence intervals. Each run's per-second series has about 600 samples per channel, which supports a 5th percentile; the S1 evidence is stated as "0 of N sliding windows over the cap in 3 runs, margin M", not "never". A cap breach that needs a rarer coincidence than the load average produced here would not show.
- **One worker, one api.** No replicas, no failover. The crash runs show recovery of one process by restart, not high availability.
- **The harness is part of the load.** It samples the campaign database every 1.5 s (a reading took 20-200 ms, recorded per run), reads `docker stats` every 12 s, and polls the campaign every 2 s. The sampler's reading time is in each run's `postgres.sampler_query_ms_max`.
- **Clocks.** Every instant compared with a database time (the withdrawal, the kill, the provider's stamps) is read from the VM's clock; the host-to-VM offset (about 70 ms) is measured and applied where a host reading is used (the kill instant), and the 990 viewers run inside the VM for that reason.
- **G is derived, not measured.** The consent grace is built from the design's own constants. The harness reports the longest lag it saw; if that ever approached G the bound would be questionable.

## 8. How to reproduce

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

## 9. What is left

1. **Fix D1 and D2, then take the full-size evidence on the fixed code**: R2 x3, R3 x2, R5 (worker, SMS service, api) and R6 as specified. The harness is ready and each is one command above. Rough cost: R2 about 40 minutes, R3 about 30, each R5 target about 17, R6 about 15.
2. **What the full-size runs will add** that the probes cannot: recovery time after each kill (the harness measures the first 5 s window back at 80% of the run's own pre-kill median), the rescue lag of `RESCUE_STUCK_AFTER` (60 s) and the reconciliation, the number of messages `failed` after a 10 s provider outage at scale (0 in the probe), the 429 pause time against throughput while not paused, and the api's CPU and memory with 990 viewers through a whole drain.
3. **Not attempted and not claimed here**: throughput above 100/s, replica scaling and the point where the system stops scaling (T12b), the cost of durability on real disks.
