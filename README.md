# Composer

A marketer writes one sentence. Claude proposes the audience and the SMS and email copy, the marketer reviews and approves, and the messages go out through a paced, idempotent queue to our own SMS and email services, with live delivery status.

> **Status (2026-11-28): the core flow works end to end, and the send path is load-tested at the cap.**
> - **Built:**
>   - **The backend, brief to delivered:** CRM, composer (Claude's tool loop with validation and repair), campaign API, approval, the paced idempotent send worker with a per-attempt record, the mock providers, delivery callbacks, the reconciler and live status.
>   - **The Vue app:** landing, sign-in, campaigns, compose, review and edit, sign-off, live send, message inspector, campaign report and system.
>   - `docker compose up` runs it, and `make smoke` drives a whole campaign through the front door.
> - **Load proof:** 15 full-size runs (about 1.5 million messages) through the real compose stack, with crashes and faults injected; see [Under load](#under-load).
> - **The real Claude client** runs when `ANTHROPIC_API_KEY` is set, and is verified against the live API (`make eval`: 5 of 5 briefs on Haiku 5.5, every hygiene check green). Without a key, the composer uses a scripted demo LLM, and the UI says so.
>
> See [Not done yet](#not-done-yet). This file is updated as each part lands.

---

## Run it

```sh
docker compose up --build      # then open http://localhost:3000
# or in the background, waiting until every service is healthy:
docker compose up --build -d --wait
```

This builds and starts everything:
- Postgres
- the CRM, seeded once with 5,000 fake customers and left alone on later starts
- the SMS and email mock services
- the campaign API and the worker
- the web app behind nginx

Nothing else is needed. `cp .env.example .env` is optional, since every value has a demo default. If port 3000 is taken, set `WEB_PORT` in `.env`.

**Docker needs about 3 GB of memory to build.** The Anthropic Go SDK is one very large package, and compiling it peaks at about 1.5 GB even with the limits the Dockerfile sets. A Docker VM below 3 GB can kill the compiler; raise it in Docker Desktop's Resources settings.

- **Nothing reaches a real person.** Every service runs in mock mode, the recipients are generated fake customers, and emails use the reserved `example.com` domain (F6).
- **No API key is needed.** Without `ANTHROPIC_API_KEY`, the composer uses a scripted demo LLM, and the UI says so with a banner (D-010).
- **With a key,** set `ANTHROPIC_API_KEY` in `.env` and the composer calls Claude. `LLM_MODEL` picks the model: the default is `claude-opus-5-5`, and `claude-haiku-5-5` is a cheap choice for trying it out.
- **Signing in:** open http://localhost:3000/app and use the demo account below.

```sh
make smoke        # starts the stack and runs one campaign from brief to delivered through nginx; leaves the stack running
make down         # stops it (make smoke-clean also deletes its data)
```

`make smoke` checks every step: the stream, the counts, masking, health and per-client login throttling. It ends by checking that the mock providers saw **no recipient twice**. A run takes about 25 s on a laptop: compose ≈ 4 s, then about 1,150 recipients on two channels at 90/s.

| What | Where | Credentials |
|---|---|---|
| The app (nginx, the only published port, loopback only) | http://localhost:3000 | user `zeynep`, password `demo-password` (`DEMO_USERNAME`, `DEMO_PASSWORD`); in the demo the sign-in form comes pre-filled (`DEMO_SIGNIN_PREFILL`) |
| The API | through the app, at `/v1/...` | the session cookie from sign-in |
| `api` :8080, `worker` :8081, `crm` :8070, `sms-service` / `email-service` :8090, Postgres | internal networks only | demo tokens from `.env.example` (demo only) |
| The test database for `make test` | localhost:55432 | `postgres` / `postgres` |

Every service has `/healthz`, `/readyz` and `/metrics`, but on its internal port only. nginx proxies just `/v1/`; `/metrics`, `/readyz` and the `/internal/` delivery callbacks answer 404 on http://localhost:3000. To read the api's metrics from a running stack, go through the web container, which sits on the same network (swap `api:8080` for `worker:8081`, `crm:8070`, `sms-service:8090` or `email-service:8090` for the others):

```sh
docker compose exec -T web wget -qO- http://api:8080/metrics | head
```

## Use it

In the app:
1. Open http://localhost:3000/app. In the demo the sign-in form is already filled in with `zeynep` / `demo-password`: press **Giriş yap** (Sign in).
2. Start a new campaign and paste the spec's brief: *Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun.*
3. Watch Claude's steps. The audience rule and the customer count appear, then the SMS and email copy streams in.
4. Review the copy and the rule. Edit anything you like; the server re-checks the limits as you type.
5. Sign off and approve. The campaign is queued.
6. Watch it on the Live screen, then open the campaign report and any message in the inspector.

The UI is in **Turkish by default**. The **TR | EN** switch in the top bar (also on the sign-in page and the landing header) changes every screen to English at once, with no reload; the choice is kept in the browser (`localStorage`, key `composer.locale`). Only the UI's own words change: the brief, Claude's proposal, the copy and customer data stay as written.

The same flow over the API. State-changing calls need an `Origin` header that matches the app's address:

```sh
B=http://localhost:3000; H='Content-Type: application/json'
BRIEF="Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."

# sign in (the cookie goes to the jar), then create a draft
curl -s -c jar -H "Origin: $B" -H "$H" -d '{"username":"zeynep","password":"demo-password"}' $B/v1/session
ID=$(curl -s -b jar -H "Origin: $B" -H "$H" -d "{\"brief\":\"$BRIEF\"}" $B/v1/campaigns | jq -r .id)

# compose: an SSE stream (audience, draft, validation, proposal, done)
curl -sN -b jar -H "Origin: $B" -H "$H" -d "{\"brief\":\"$BRIEF\"}" $B/v1/campaigns/$ID/compose

# approve the version you reviewed, then poll until "completed"
V=$(curl -s -b jar $B/v1/campaigns/$ID | jq .version)
curl -s -b jar -H "Origin: $B" -H "$H" -d "{\"version\":$V}" $B/v1/campaigns/$ID/approve
curl -s -b jar $B/v1/campaigns/$ID | jq '{status, counts}'
```

`GET /v1/campaigns/$ID/live` streams the status as it changes. Approving an old version answers 409, so an edit made after your review is never sent by accident.

To schedule instead of sending now, add a send time to the approve body (1 minute to 30 days ahead), and cancel it before it starts with `POST /v1/campaigns/$ID/unschedule {"version": N}`:

```sh
AT=2026-12-01T09:00:00+03:00   # any RFC 3339 time from 1 minute to 30 days from now
curl -s -b jar -H "Origin: $B" -H "$H" -d "{\"version\":$V,\"send_at\":\"$AT\"}" $B/v1/campaigns/$ID/approve
```

The copy in each language is on the campaign (`language`, `alt_copy`), the audience's split is `audience.languages`, and after a send `GET /v1/campaigns/$ID/stats` has `people` and a per-channel `languages` split.


## Test it

```sh
make test       # starts a test Postgres in Docker, runs every Go test with the race detector, and the web app's tests
make test-unit  # the same without Docker: the tests that need Postgres skip
make lint       # golangci-lint, eslint and the TypeScript type check
```

What the host needs:
- **Docker**, for `make test` (the test Postgres) and for the web tests when there is no Node 22 on the host.
- **Go 1.27.4** (the `go` line in `go.mod`).
- **Node 22.12 or newer** for the web tests, or nothing: `make web-test` falls back to a `node:22-alpine` container.
- **golangci-lint 2.15** for `make lint`.

The test Postgres listens on localhost:55432. If something else has that port, run `make test TEST_DB_PORT=55433`. There is one test database (compose project `campaign-composer-test`), so a new port moves it rather than starting a second one.

CI (`.github/workflows/ci.yml`) runs on every push and pull request: Go lint and tests against the test Postgres, the web lint, type check, tests and build, and `make smoke`, which builds the whole stack with `docker compose` and drives one campaign through nginx.

`make test` needs no API keys and makes no network calls beyond localhost. Tests use real Postgres, real River, `httptest` servers, injected clocks and seeded randomness. No test sleeps; the one exception, an SSE write-deadline test, is documented in it.

---

## Architecture

```
 browser ──REST/SSE──▶ api ──────────────┐            ┌──▶ sms-service  ──(mock: simulated delivery)──┐
                        │  approve: 1 tx │            │                                               │
                        ▼                ▼            │                                               │
                   Postgres (campaign db + River queue) ◀── worker ──paced, idempotent sends──▶ email-service
                        ▲                             │   (consent re-check via crm)                  │
                        └──── signed delivery callbacks ◀─────────────────────────────────────────────┘
                   crm (own database) ◀── audience count / export / consent check
```

- **Three binaries:** `app` (roles `api` and `worker`), `crm` and `provider` (one image, run as sms-service and as email-service). See D-005.
- **The queue is River on Postgres** (D-006). Rows and the jobs that act on them commit in one transaction.
- **Our SMS and email services** each have a `mock` mode and a `prod` mode behind one contract (D-002, D-007). Prod drivers are on the roadmap: Resend for UAT email, a thin Twilio driver.
- **The CRM is a separate service with its own database** (U4). The app calls it like an external system: the audience DSL, counts, a masked sample, the export, consent checks.

## How the requirements are met

| Requirement | How | Where it is proved |
|---|---|---|
| **A1** — the rule is never run as SQL | Claude's rule is a flat, allow-listed DSL (typed condition variants with catalog enums), validated in Go, then compiled by the CRM into parameterised SQL. It is always ANDed with the channel-consent filter. | `internal/segment`, `internal/crm/segmentsql` tests |
| **A2** — consent per channel | Filtered when the audience is built, **and re-checked by the worker before it waits for its send slot**, micro-batched to ≤100 IDs or 20 ms. If the check can't be made, the message isn't sent. A withdrawal therefore takes effect within about 1.5 s at worst (measured: at most 0.53 s in 9 full-size runs, 0.91 s in one more); İYS allows 3 business days. | `internal/campaign/sender` (consent batcher, worker tests) |
| **C1** — SMS ≤160, subject ≤80, *after personalisation* | Approval checks the copy against the **longest real first name** in the audience. Each recipient's render is checked again while materialising and again before sending. The worst case also accounts for **names with letters outside GSM-7** (ş, ğ, ı, İ), which make a GSM template go out as UCS-2. SMS parts are counted the way a handset bills them. A golden file written by Go is checked by the browser's counter, so the two always agree. | `internal/content`, `approval`, `sender` tests |
| **C2** — variables | An allow-list (`{{first_name}}`, with a fallback). Unknown variables are rejected with their position. | `internal/content` |
| **S1** — ≤100 msg/s per channel | A GCRA pacer on one Postgres row per channel, so it holds across any number of workers. It targets 90/s for the 100/s cap. **A send-time guard** (D-022): right before the HTTP call, the sender checks how late it is against its slot, on its own monotonic clock with no query, and gives up a slot more than 30 ms old. So by construction **at most 94 requests start per channel in any sliding second**, whatever the database or the scheduler does. **An outage breaker:** a connect that fails within 300 ms pauses the channel (1 s doubling to 10 s, then one probe request), so a provider coming back gets no burst, and the retries use no attempts. A 429 pauses the whole channel for `Retry-After`. | `internal/campaign/pacer` (the bound is pinned and property-tested), `sender` (guard and breaker tests), an end-to-end test through River. **Measured end to end** ([Under load](#under-load)): 0 sliding seconds over 100 at the provider in 15 full-size runs; busiest 97. On the final code, the sender's busiest second was 93 against the bound of 94 in all 6 runs. |
| **S2** — never twice | **Message ID** = uuid5(campaign, customer, channel), which is also the `Idempotency-Key`. The provider stores sends by key and answers a repeat with the original response. **Retries:** backoff with jitter. 4xx is final, 429 snoozes, and a lost ack is replayed safely. **Callbacks:** applied exactly once. **Every attempt is recorded** (D-020), in the same statement as the message's state change: its outcome, status, timing and whether the provider replayed it. That record gives the inspector's receipts and the retries by cause. | `sender` (lost-ack, crash-recovery tests), `provider` (replays), `callbacks` (50 concurrent copies of one event, applied once). The mock counts what each *recipient* actually received. |
| **T1** — status, metrics, health | Delivery callbacks are signed (HMAC) and applied forward-only. A Postgres NOTIFY feeds an SSE stream, debounced to 4/s per campaign. A leader-only reconciler asks the provider about messages whose callback never came; a message still unaccounted for after 24 h ends `undelivered` / `status_unknown`, so its campaign can complete. Every service exposes Prometheus metrics and health/readiness. | `internal/campaign/callbacks`, `internal/campaign/live`, `internal/campaign/reconciler` |
| **RS3** — a realistic mock | Its own rate limit (120/s), seeded latency, 5xx errors, random 429s, "accepted but the ack was lost", magic recipients (`+90500…0000` refused, `+90500…0001` undelivered, `invalid@` / `bounce@`), and per-recipient delivery counters (`GET /v1/stats`). | `internal/provider` |
| **AI1** — structured, validated output | Claude proposes only through a strict `propose_campaign` tool. Go decodes its input strictly and validates the rule against the catalog, then re-counts the audience fresh. It checks each channel's copy against that channel's longest real first name, after rendering. Invalid proposals go back to Claude with every issue listed, at most 2 repairs, and invalid JSON has its own budget of 1. Every stop reason (`max_tokens`, `refusal`, …) and every budget (turns, time, tokens) ends the run with a clear reason. | `internal/composer/proposal`, `internal/composer` (engine tests: repair, refusal, cut-off input, budgets) |
| **AI2** — tests without a key | The loop talks to one small `llm.LLM` interface. A scripted mock replays canned turns and records every request, and the tests check the rules the real API enforces: every tool call answered in order, the system prompt and tools frozen, history append-only and replayed byte for byte, system-message placement. A stateless demo LLM lets `docker compose up` compose with no key. | `internal/composer/llm` (`CheckInvariants`), `internal/composer/llm/demo` |
| **F2** — streamed copy | The compose endpoint is SSE. The proposal's string fields stream as Claude writes the tool input, read by an incremental JSON scanner. Validation runs on the final, complete input. | `internal/composer/jsonscan` (fuzzed), `internal/composer/runner`, `test/smoke` |
| **F1, F2, F3** — audience, streamed copy, preview and approve, in the UI | **Compose:** the routing slip, the audience counted before any copy, the copy printing as it is written, and the validated proposal. **Review:** every counter is the server's check (debounced), and edits are saved by version. **Sign-off:** approval is recorded under the signed-in user. Every number on screen is the server's; the few estimates are labelled. | `web/src/views/{Compose,Review,Approve}.vue` and their tests (Vitest), with real-stack screenshots in each task's report |
| **F4, F5** — queue and live status, in the UI | **Live:** one SSE stream per campaign; per-channel conveyors that never show more sent than the server reported (asserted on every frame); throughput against the cap; an event log built only from observed changes. **Inspector:** one message's receipt, attempt by attempt, with the same key. | `web/src/views/{Live,MessageInspector}.vue`, `web/src/motion/conveyor.ts` |
| **DL2** — one command | `docker compose up --build`: a run-once seed, healthchecks and dependency order, nginx as the only published port. | `test/smoke` (brief → delivered through nginx, run with `make smoke`) |
| **B1** (extra) — scheduled sending | Approve takes an optional `send_at`, from 1 minute to 30 days ahead. The campaign waits as `scheduled`, with River jobs set for that time and nothing materialised yet. **When the time comes the audience is counted again and consent is judged then (A2)**, not at sign-off. A schedule can be cancelled until it starts. One that can't start (nobody reachable, the CRM down through every attempt) goes back to a draft with the reason, so the work isn't lost. Cancel and start race on one row lock and one version, so exactly one wins (D-023). | `internal/campaign/approval/schedule_test.go` (multi-page start, audience changed between schedule and start, cancel vs start under a held lock, stale jobs after a re-schedule), `api/schedule_test.go`; the UI in `web/src/views/approve`, `campaigns`, `live` |
| **B3** (extra) — content in the user's language | Every seeded customer has a language (tr/en). The count tool shows Claude the audience's split, and `propose_campaign` carries an alternate copy (`alt_*`). **The copy languages follow the audience:** Turkish is primary whenever Turkish speakers are reached, English is the alternate. The validator sends a proposal back to Claude if a language the audience speaks has no copy, or if the primary is the wrong one. Each message is rendered in its recipient's language, falling back to the primary, and both copies are limit-checked after personalisation (D-024). | `internal/composer/proposal/alt_test.go`; the send path's per-recipient test in `internal/campaign/sender`; live eval 5/5 (`docs/evals/2026-11-28-haiku-5-5-languages.txt`) |
| **B4** (extra) — CI | `.github/workflows/ci.yml`: Go lint and tests against the test Postgres, the web lint, type check, tests and build, and `make smoke` (the whole stack built with `docker compose`, one campaign driven through nginx). | the workflow |

The full list, with each requirement's ID, is in `rules.md` §1. The decisions and their reasons are in [`DECISIONS.md`](DECISIONS.md).

## Under load

[`docs/load-testing.md`](docs/load-testing.md) is the load proof. The harness is `test/load` (`make load-*`, not part of `make test`). It drives the real `docker compose` stack through nginx with a 100,000-customer seed, about 110,000 messages per campaign at the cap. Every assertion is code that exits non-zero, and each detector was shown to trip on a deliberate breach, a hand-posted duplicate and a wrong campaign id.

- **What the first runs found:**
  - Short whole-system stalls pushed **101–102 sends into one second** in 2 of 3 clean runs.
  - A 10 s SMS-service outage released **141 in one second** when it came back.
- **The fix (T18, D-022):** the send-time guard and the outage breaker above.
- **What the re-run then found:** the guard measured lateness from when the database *answered*, so a starved worker could still start 98 requests in a second (F1). It now measures from when it *asked*, so the estimate can only err late.
- **On the fixed code:**
  - **The cap:** 0 sliding seconds over 100 at the provider in any run (busiest 97); the sender's busiest was 93 against its bound of 94.
  - **Duplicates and failures:** 0 duplicates and 0 failed messages in every run. That includes SIGKILL of the worker, the SMS service and the api mid-send. The provider's busiest second after the SMS outage was 93, and email kept its rate meanwhile.
  - **Consent:** withdrawn for 1% of the audience mid-send, and honoured with 0 violations.
  - **Live viewers:** 990 watched one campaign, and every one received the final snapshot (p95 85 ms).
- **The costs:**
  - The guard gives up a few hundred late slots per run, about 2–3% of throughput.
  - The attempt record (D-020) adds about 0.08 ms per message.
- **The limits:** everything ran on one laptop's Docker VM at load average 9–22, and the clean runs number 5, so the result is "0 of N windows", not "never".

**Beyond the cap** (Part C of the same doc; indicative only, on 4 shared vCPUs). The cap is configurable, so we also measured where the design stops scaling:
- **The SMS service on its own** sustains 2,000 requests/s at p99 84 ms, 20× the spec's cap, measured with k6 open-loop and replayed keys mixed in.
- **The send path's first limit is the pacer's single row per channel,** at about **135 messages/s per channel**. Above it throughput collapses rather than levelling off: refused and late slots queue on the same row lock.
- **S1 and S2 held at every step,** including the collapsed ones.
- **What would fix it:** a throwaway prototype of group slot reservation took a 300/s cap from 8% to 89% of target. Behind it are the per-event NOTIFY and Postgres's commit path: about 18 commits per message today, and about 7 of them flush WAL.
- **At 10× and 50×:** what the next steps would be is in the doc. 50× needs the send path partitioned and a job broker; more worker replicas did not help.

## How AI was used, and how its output was verified

- **Roles:**
  - A planning model wrote every spec and reviewed every diff.
  - Implementer models built one task each, test-first. They had to show a failing test before writing code, and mutation-checked the risky behaviours.
  - An advisor model reviewed the plans, the risky designs and the API usage against the documentation.
- **Reviews.** The reviewer re-ran the full suite on the merged tree for every task. Reports were treated as claims, not evidence.
- **Defects found this way:**
  - a stale-snapshot bug in the pacer's SQL
  - a River shutdown case that would have stranded a message
  - a seed/magic-number collision
  - a failed campaign that kept sending
  - River puts the attempt number back on a snooze, which would have dropped attempt rows
  - SMS part counts that differed between Go and the browser
  - an audience overlap that was a lower bound, shown as a count
  - a compile that ran out of memory in the Docker build
  - two breaches of the 100/s cap under load, and then a bound that held only while the worker wasn't starved (the load proof)
- **The advisor's reviews changed designs before any code was written:**
  - **Preserved thinking:** a refine would have returned a 400 once thinking signatures bound the prompt.
  - **SDK behaviour:** the SDK re-escapes JSON and its accumulator silently rewrites cut-off tool input; both would have broken the byte-exact replay.
  - **Load-test assertions:** several could have passed while the property they test was violated. They now have negative controls.
- **The first live run found what offline tests could not.** With all five tools strict, the API refused every request on every model ("the compiled grammar is too large"). Live probes showed which tools fit. Only the proposal tool (and two small ones) stay strict; every rule is still validated in Go. The eval then passed 5 of 5, with a byte-identical stored history and cache reads on every later turn. A real 3-turn stream is recorded as a cassette that the decoder is tested on (`make record-cassette`).
- **Gates are judged by exit code.** Once, the browser tests passed but the runner exited non-zero. That was caught and fixed, and the rule is now in place.
- **Sessions:** every session will be exported to `ai-sessions/` at submission, with API keys and personal data removed (DL6).

## Not done yet

- **A/B variants (extra B2), skipped by decision (D-025).** The mock provider has no opens or clicks, so a variant split could compare delivery only, which says nothing about which copy works better.
- **Scaling past ~135 messages/s per channel** needs group slot reservation in the pacer (prototyped and measured, not merged) and fewer commits per message. See [Under load](#under-load).
- **The live eval ran on Haiku 5.5 only**, to keep test spend low (`docs/evals/2026-11-28-haiku-5-5.txt`: 5 of 5 briefs, $0.007; after the language extra, `docs/evals/2026-11-28-haiku-5-5-languages.txt`: 5 of 5). The product default is `claude-opus-5-5` (`LLM_MODEL`), and it was not evaluated at length.
- **UAT mode, deferred by decision (D-021):** real email through Resend to an allowlisted inbox, with SMS still mocked. The plan:
  - a Resend driver behind the same messaging contract (every service already has a `prod` mode slot)
  - a `compose.uat.yml` override that gives only `email-service` a route out
  - the allowlist enforced inside the service
  - Resend's signed webhooks mapped onto our delivery callbacks
- **One-click unsubscribe** (RFC 8058 `List-Unsubscribe` headers and an opt-out route): Gmail's and Outlook's bulk-sender rules ask for it, and İYS requires an opt-out on the same channel. It is not built.
- **A few server-written sentences stay English in the Turkish UI.** The UI translates the server's messages by their stable code (problem codes, proposal issues and warnings, delivery failure reasons). Sentences it has no Turkish for are shown as the server wrote them: segment-rule validation errors, a failed campaign's `failure_reason`, and any new code. The Go API itself is English-only. The dev-only component gallery is English.
- **Stopping a compose run** works only in the api process that runs it. That holds for the single api process in compose, but a multi-process deployment would need the cancel routed to the lease holder.
- **Known limits, to be documented as they are measured:**
  - **Rare state mismatch.** A lost ack followed by a consent revocation before the retry records the message as skipped, though the provider may already have delivered it. Nobody is messaged twice.
  - **A hard crash of the worker** brings throughput back within about 13 s of the kill. The few jobs that were running when it died (10 at full size) wait one rescue window (`RESCUE_STUCK_AFTER`, 60 s), then complete with no duplicates. A graceful restart costs nothing.
  - **A message hit by a provider outage is retried behind the backlog:** a snoozed job is queued after everything already waiting (about 400 s at full size). That is fine for a campaign, but would not be for latency-sensitive traffic.
  - **Sustained database overload uses up retries.** If Postgres stays saturated, the pacer's state read times out and the message is retried with an attempt used. After 6 attempts it would end `failed` (`pacer_unavailable`) instead of waiting. This was seen only when the cap was raised far above 100/s; at the spec's cap the database is far from saturated.
  - **The mock's own rate limiter** refuses one request after a backward clock step of 100 ms or more. Seen once in a load run, as one 429 per channel; the product handled it as a normal 429.
  - **`delivery_events` has no retention job.**
