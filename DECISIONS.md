# DECISIONS.md

The important decisions in this project and the reasons behind them.

Each entry follows the same shape: context → options → decision → why → consequences.

Entries are numbered in the order they were made.

---

## D-001 — How we work: an orchestrator, implementers, and TDD (2026-11-22)

**Context.** The case encourages AI tools but grades how we verify their output.

**Decision.**
- A planning model (Claude Opus) decides, writes the specs and reviews the work.
- Cheaper models (Claude Sonnet) implement one scoped task at a time, test-first.
- A stronger model (Claude Fable) is consulted as an advisor and never writes code.
- Designs are mocked first and architecture choices are approved by the user before any implementation.

The full process is in `rules.md` §2–§5.

**Why.**
- Separating deciding from doing keeps each task small enough to review.
- Writing the test first turns every claim into something we can check.

**Consequences.**
- Each task gets two review passes: one against the spec, one for code quality.
- The orchestrator re-runs the tests itself instead of trusting a report.

---

## D-002 — SMS and email are our own services with `mock` and `prod` modes (2026-11-22)

**Context.**
- The spec asks for a mock SMS/email provider that we write ourselves (RS3). It must imitate a real service and sometimes return errors, latency and 429.
- The user wants SMS and email to be modular services the app calls (U5).

**Options considered.**
1. A separate fake-provider server that copies Twilio's and Resend's HTTP APIs, with our engines calling it through adapters.
2. Off-the-shelf mocks: WireMock, Mockoon, Prism, or LocalStack.
3. Our own SMS service and email service, each able to run in a mock mode and a prod mode.

**Decision: option 3.** The app calls our sms-service and email-service through one internal contract.
- **Mock mode** simulates the send. It logs the record, returns a realistic response (latency, 5xx, 429 with `Retry-After`), and reports delivery status the way the real provider would.
- **Prod mode** sends through the real provider.

**Why.**
- No existing tool combines 429 + `Retry-After`, random faults and asynchronous delivery callbacks (`docs/research/01-messaging-providers.md` §3). LocalStack now also needs an account token.
- One contract means the app never knows which mode a service is in.
- The real integration lives in the same codebase as the mock.

**Consequences.**
- Mock mode has to imitate real provider behaviour closely enough to exercise our retry and rate-limit logic.
- The same contract tests run against both modes. Prod mode is tested against a fake of the provider's HTTP API, with no network.

---

## D-003 — Real providers: Twilio for SMS, Resend for email (2026-11-22)

**Context.**
- We compared 12 email providers and 10 SMS providers, plus free and self-hosted options.
- The research is in `docs/research/01-messaging-providers.md`, which also records the claims we double-checked.

**Decision.**
- Prod mode uses **Twilio** for SMS and **Resend** for email.
- Mock modes imitate their status lifecycles, error codes and rate-limit signals.

**Why.**
- These are the best-known APIs in each channel.
- Both document their 429 behaviour and sign their webhooks.
- Resend has a usable free tier (100 emails a day, 3,000 a month) and a real `Idempotency-Key`.

**Consequences.**
- Twilio can't reach Turkish numbers without a sender ID registered with company documents. Since 2026-11-18 it blocks unregistered sender IDs on Turkish networks. A launch in Turkey would add a driver for a local SMS provider such as Netgsm.
- Resend without a domain only delivers to the account owner's own inbox.

---

## D-004 — Environments (2026-11-22)

**Decision.**

| Environment | SMS | Email | Real messages |
|---|---|---|---|
| **demo** (`docker compose up`) | mock | mock | none |
| **UAT** | mock | prod (Resend, no domain) | only to the account owner's inbox |
| **test** (`make test`) | mock | mock | none, and a mock LLM; no network, no API keys |

In prod mode the services refuse any recipient that isn't on the allowlist.

**Why.**
- The spec requires that nothing real is sent in the delivered setup (F6).
- The user wants a UAT setup that sends for real, without the cost or paperwork of real SMS.

**Consequences.**
- The Twilio driver never runs outside tests unless a prod environment is added later.
- Delivery status in UAT needs either a tunnel for Resend's webhooks or polling (see the pending list).

---

## D-005 — Architecture approved: three binaries, six containers (2026-11-25)

**Context.** The proposal is in `docs/architecture/architecture.html`. The Fable advisor reviewed it before the user did. On 2026-11-25 the user approved it as updated ("we will use the architecture that has been updated").

**Options considered.**
1. One binary per box, which means five codebases.
2. A modular monolith with no service boundaries.
3. Three binaries.

**Decision: option 3.**
- `app` runs in two roles, `api` and `worker`.
- `provider` runs twice, once as sms-service and once as email-service.
- `crm` is its own binary.
- With the Web UI and one Postgres, that makes six containers.

**Why.**
- Every boundary the case cares about stays visible: CRM, SMS, email, queue and API.
- One Go module, one CI and one image recipe.

**Consequences.**
- The api and the worker scale independently, because they're the same image started with different roles.
- No service reads another service's database.

---

## D-006 — Queue: River on Postgres (2026-11-25)

**Options considered.**
1. River, a job queue that lives in Postgres.
2. NATS JetStream.
3. RabbitMQ.
4. A Postgres outbox plus a separate broker.

**Decision: River.**
- Message rows and their jobs are inserted in **one transaction**, so approval and enqueue can't drift apart and no outbox relay is needed.
- River gives us delayed retries, unique jobs, snoozing and a discarded state (our dead-letter queue).

**Why.**
- The ceiling is 100 messages a second per channel, 200 a second in total. That is light work for Postgres.
- Every alternative adds a second stateful system to run, back up and monitor.

**Consequences.**
- Throughput is bounded by Postgres. The load tests (planned in `docs/plan/backend-plan.md`) measure how far past 200 a second the pipeline goes.
- If we outgrow Postgres, the queue sits behind our own interfaces and can be swapped.

---

## D-007 — App ↔ service contract (2026-11-25)

**Decision.**
- **Sending.** One message per request, over keep-alive connections, to `POST /v1/messages`.
  - Every request carries an `Idempotency-Key`: a uuid5 of campaign × recipient × channel, which is also the message ID.
  - The service answers `202` at once. A repeated key gets the original `202` back and nothing is sent again.
  - The other responses are `429` with `Retry-After`, `5xx` or a timeout (both retried), and `422` (fails with no retry).
- **Status.** Delivery status comes back as signed callbacks to `POST /internal/delivery-events`.
  - The signature is `X-Signature: t=<unix>,v1=<HMAC-SHA256(secret, t + "." + body)>`.
  - Callbacks older than 5 minutes or with a bad signature are rejected.
  - Each `event_id` is applied once. Message states only move forward.
- **Auth.** Calls into a service carry that service's bearer token. mTLS is the production upgrade.
- **Network.** Only the Web UI and the api publish ports.

**Why.**
- Twilio has no batch send.
- Handling idempotency and 429 per message is simpler and easier to test.
- 100 requests a second over keep-alive is cheap.

**Consequences.**
- A 429 pauses the whole channel until `Retry-After`; jobs don't retry one by one.
- The worker re-checks consent in batches of up to 100.

---

## D-008 — Data: one Postgres server, one database per owner (2026-11-25)

**Decision.** One Postgres server with three databases:
- `campaign`: the app and River
- `crm`
- `messaging`: the two provider services

**Why.**
- One container to run.
- Ownership stays enforced: each service connects only to its own database, with its own role.

**Consequences.** Splitting onto separate servers later only changes connection strings.

---

## D-009 — Twilio driver: thin, after the core works (2026-11-25)

**Context.** UAT keeps SMS in mock mode (D-004), so the Twilio driver only ever runs against a fake Twilio in tests. The advisor suggested a stub.

**Decision.** Build the Twilio driver thin, after the core flow works.
- It covers the send call, mapping Twilio's statuses to ours, and verifying `X-Twilio-Signature` on its webhooks.
- Contract tests run it against a fake Twilio.

**Why.**
- The user asked for a prod mode that really calls Twilio.
- Building it after the core flow keeps it off the critical path.

---

## D-010 — Demo without an API key falls back to the mock LLM (2026-11-25)

**Decision.**
- If `ANTHROPIC_API_KEY` is empty, the app uses the scripted mock LLM and the UI shows a visible "mock LLM" banner.
- With a key, it uses the Claude Messages API.

**Why.** `docker compose up` must work for every reviewer (DL2), with or without a key.

---

## D-011 — UAT email status by polling Resend (2026-11-25)

**Decision.** In prod mode, email-service polls Resend for each message's status instead of waiting for webhooks. It then forwards changes to the app through the same signed callback.

**Why.** Resend's webhooks can't reach a laptop without a tunnel.

**Consequences.**
- Webhook verification (Svix signatures) is still built and tested for a deployed prod.
- Polling stays within Resend's rate limit.

---

## D-012 — No Mailpit (2026-11-25)

**Decision.** Mailpit stays out. Mock emails show up in email-service's log and in the dashboard preview.

**Why.** One container fewer, and our own mock already plays out the delivery lifecycle that Mailpit can't.

---

## D-013 — Go libraries (2026-11-25, chosen under D-005–D-012, open to the user's veto)

| Need | Choice | Why |
|---|---|---|
| HTTP routing | standard library `net/http` (Go 1.22+ method patterns) | Stdlib first; no framework needed |
| Postgres | `jackc/pgx/v5` + `pgxpool` | The standard driver, and River requires it |
| Queue | `riverqueue/river` + `riverpgxv5` | D-006 |
| Migrations | `pressly/goose/v3`, SQL files embedded in the binary | Plain SQL, runs at startup, no extra tool |
| Metrics | `prometheus/client_golang` | The de facto standard `/metrics` format |
| IDs | `google/uuid` | uuid5 for idempotency keys, uuid7 for sortable IDs |
| Claude | `anthropics/anthropic-sdk-go` | rules §7 |
| Tests | standard `testing` + `google/go-cmp`; a real Postgres from `compose.test.yml` | No assertion framework to learn; integration tests hit real Postgres |
| Lint | `golangci-lint` v2 | rules §8 |
| Load tests | k6 (run from its Docker image) plus a Go harness for end-to-end runs | Repeatable scripts and HTML-ready summaries |

Logging uses `log/slog` (JSON), and config is read from environment variables by a small typed loader. Neither needs a dependency.

---

## D-014 — Design language: "Daylight Press" (2026-11-25)

**Context.**
- Gate A, round 1: three light design-language mocks (`docs/design/mocks/`, published at https://claude.ai/artifact/R8VxXdKGwLADGP6J1pMd47).
  - A, "Work Order" (neo-brutalist)
  - B, "Instrument" (Swiss minimal)
  - C, "Daylight Signal" (cinematic, spatial)
- The user also set a standing rule: light only (U10).

**Decision (user).**
- The look comes from **C**: daylight palette, condensed display face, a serif italic for the marketer's voice, frosted panels, the point field.
- Motion and visualisation come from **A**: die-cut chips, split-flap counters, receipt-tape printing, routing slip, rubber stamp, ticket conveyor with the 429 jam, circled zero.
- The final mockups cover **the whole app end to end**, not just the landing page.

**Why.** In the user's words, C "looks clean" and A "has better animations and visualizations".

**Consequences.**
- System actions animate mechanically and human actions smoothly. That contrast carries the product's idea: the machine drafts and sends, a person decides.
- Final mockups (`docs/design/final/`) become the spec for the Vue build once approved.

---

## D-015 — Composer: Claude's tool loop, tools and streaming (2026-11-27)

**Context.** LLM integration is a quarter of the grade, and the spec asks for Claude's output to be made reliable (AI1), tested without a key (AI2), and streamed (F2). The full design, v2, revised after the advisor's review, is in `docs/plan/composer-design.md`.

**Decision (user, all four of §11 as recommended; the advisor agreed with each).**
1. **No `get_audience_schema` tool.** The catalog summary, today's date and the customer count go in the conversation's first user message. The top-level `system` prompt stays frozen per prompt version.
2. **An `ask_marketer` tool.** Claude asks only when it cannot reasonably assume. The marketer's reply comes back as that call's `tool_result`.
3. **`POST /v1/campaigns/{id}/compose` answers with the SSE stream itself**, read with fetch streaming. A page reload recovers by polling.
4. **`effort: medium`** (pinned), with these budgets: 120 s, 8 model turns, 2 repairs, 1 nudge, token caps, ≤8 concurrent runs per process. All are config.

**Why.**
- A frozen prefix, append-only history and thinking blocks replayed byte-for-byte are what Opus 5.5's preserved thinking requires. Editing any of them is a 400 on new accounts.
- One round trip less per run.
- A question can be told apart from a forgotten proposal.
- The stream rides the request, so any api replica works.

**Consequences.**
- The proposal arrives through a strict `propose_campaign` tool with `eager_input_streaming`.
- Validation:
  - Go validates everything: a strict decode, the rule (A1), a fresh count, and content after personalisation (C1/C2).
  - At most 2 repairs.
  - Invalid streamed JSON is re-issued, not appended.
- Runs hold a Postgres lease, and draft edits are refused while one does.
- Tests:
  - A scripted mock records requests, so the API's invariants are tested.
  - A recorded cassette and a `live`-tagged mini-eval measure real output.

**Amendment (2026-11-27, after the advisor's prompt review; verified in the claude-api skill).** Two delivery details of decision 2 and §7 changed. The marketer sees the same behaviour.
- **The marketer's answer.** It now arrives as a **user text block after a neutral `ask_marketer` result** (`{"status":"answered"}`), not inside the tool result. The migration guide says user text inside a `tool_result` may be read as untrusted (stated for Sonnet/Haiku 5.5; for Opus 5.5 unverified, and following it costs nothing).
- **The context and the date.** The run's context (date, customer count, catalog summary) and a later day's "Today is …" are `role: system` messages placed **after** the user message. The API requires a mid-conversation system message to follow a user message and be last or be followed by an assistant turn.

**Amendment (2026-11-28, user; found by the first live eval).**
- **The problem:** with all five tools `strict: true`, the API refused every request, on Opus, Sonnet and Haiku 5.5 alike: "The compiled grammar is too large … reduce the number of strict tools". The audience rule's schema appears in three tools.
- **What the live probes found:** `propose_campaign` strict with `find_customer` and `ask_marketer` fits. `count_audience` + `sample_audience` strict fits. The proposal plus either rule tool does not.
- **Decision:** only `propose_campaign`, `find_customer` and `ask_marketer` are strict.
- **Why:** the proposal, which the system acts on, keeps grammar-guaranteed JSON. A rule sent to the count or sample tools was already validated in Go, and an invalid one goes back to Claude as a tool error, so A1 is unchanged.
- **How it's pinned:** `TestTools_StrictOnlyWhereTheGrammarFits`.
- **After the fix:** `make eval` on Haiku 5.5 passed 5 of 5 briefs with every hygiene check green (`docs/evals/2026-11-28-haiku-5-5.txt`).
- **Testing model (user):** live tests use `claude-haiku-5-5`, and Sonnet 5.5 only where semantic judgement is needed. The product default stays `claude-opus-5-5` (`LLM_MODEL`).

---

## D-016 — A `customer` condition in the segment DSL (2026-11-27)

**Context.** `find_customer` lets Claude find a person ("send it to Ayşe"), but the rule language had no condition that reaches one customer. The tool was a dead end (advisor finding).

**Options.**
- (a) Add an identity condition.
- (b) Drop `find_customer` and support audiences only.

**Decision (user): (a).** A `customer` condition with 1 to 10 customer IDs, validated against the catalog bounds and compiled by the crm into parameterised SQL. It is ANDed with the consent filter like every rule.

**Why.** It keeps the user's single-customer example working end to end, at the cost of one small task (T3c).

**Consequences.**
- The strict tool schema gains a variant.
- The crm compiles `id = ANY($n)`.
- Consent still applies: a customer who didn't consent on a channel isn't reached on it.

---

## D-017 — Browser authentication: a simple demo login (2026-11-27)

**Context.** The campaign API had no authentication decision. The mocks show "Signed in as Elif K.", and approval records an approver.

**Options.**
1. No login, localhost only.
2. A simple demo login.
3. A static API token.

**Decision (user): a simple demo login.**
- One demo user from `.env`: username, password and display name, with demo defaults.
- `POST /v1/session` checks the password in constant time, with a small rate limit on failures.
- It sets a **signed, HttpOnly, SameSite=Strict session cookie** (HMAC with `SESSION_SECRET`, with an expiry), and `DELETE /v1/session` logs out.
- State-changing requests also require same-origin.
- The approver is the logged-in user's display name.

**Why.**
- It is closer to a real product than no login, at little cost.
- Cookies ride along on the SSE and fetch streams automatically, which a bearer header on `EventSource` cannot do.

**Consequences.**
- Not production auth: there is no user store, password hashing service or SSO. The README says so.
- The callback route keeps its own HMAC auth and is not behind the session.
- Health and metrics stay open on the internal network.

---

## D-018 — Gate A: final mockups approved, with extras (2026-11-27)

**Context.** The final end-to-end mockups ("Daylight Press", D-014) were published for review: https://claude.ai/artifact/2j814SoH4MKU6rkkYuoF8N, sources in `docs/design/final/`.

**Decision (user).** Approved as the base for the Vue build, with this note: *"they are okay yet they lack some insightful content and character, so you may continue implementing with some extras."*

**How the extras are applied.**
- They stay **inside the approved screens and the approved design language**, so no new screens appear without a mock.
- **Insight:** numbers that explain a decision, not decoration:
  - an audience funnel showing how each condition narrows the reach
  - why a channel reaches fewer people (consent)
  - the copy's worst case and encoding
  - live ETA and rate against the cap
  - delivery-latency percentiles
  - failure reasons and the consent re-check's skips (A2)
  - duplicates measured at the provider (S2)
- **Character:**
  - a consistent voice in the microcopy
  - empty and edge states that say what happens next
  - the press/stamp metaphor carried through the flow

**Consequences.**
- Some insights need small backend additions, such as an audience funnel and campaign delivery stats. They go through the normal task loop.
- A genuinely new screen would still go through a mock first.

---

## D-019 — Frontend stack, serving and the landing scene (2026-11-27)

**Context.** Rules §8 fix Vue 3 with the Composition API and put the rest of the frontend stack through Gate B. The approved design is D-014/D-018.

**Decision (user).**
1. **Stack:**
   - Vite, TypeScript, Vue Router, Pinia
   - Vitest + @vue/test-utils for component and store tests
   - the approved `system.css` as plain CSS, and `motion.js` ported to a typed module
   - no Tailwind, no GSAP
2. **Serving:** a separate **nginx `web` container** serves the built SPA and reverse-proxies `/v1` and the SSE streams to `api`.
3. **Landing:** a **three.js** scene for the scroll story, with the audience as a 3D point cloud, in place of the mock's 2D canvas.

**Why.** Typed API shapes catch contract drift early. nginx is the familiar way to serve a SPA. The landing page should impress, and the user asked for three.js in the first brief.

**Consequences.**
- **nginx for SSE:** `proxy_buffering off`, HTTP/1.1, long read timeouts.
- **Ports:** `web` is the one published port, and `api` becomes internal-only.
- **The login throttle** sees nginx's address for every browser, so `internal/auth` trusts `X-Real-IP` only when the request comes from a configured proxy address (`TRUSTED_PROXIES`).
- **Testing:** `make test` also runs the frontend's unit tests, in a Node container, so no local Node is needed.
- **three.js:**
  - The landing ships it lazily, so the app screens don't load it.
  - It must honour reduced motion.
  - It falls back to the 2D canvas when WebGL is unavailable.

## D-020: A record of every send attempt (2026-11-27)

**Context.**
- The approved live, inspector and report mocks show each send attempt ("503 → retry in 0.8 s → 202 with the same key", "ack lost, replayed") and retries by cause per campaign.
- The backend kept only an attempt **count** per message, plus the provider's own counters, which are process-wide and not per campaign.
- So the S2 story (retries, idempotency) could not be shown per message or per campaign.

**Options.**
1. A `message_attempts` table: one row per attempt, written by the worker.
2. No new table: show a summary only (attempts used, final outcome) and the provider's process-wide counters.

**Decision (user).** Option 1: add a `message_attempts` table.

**Why.**
- It makes the reliability work visible and checkable: every retry, its cause, the key it reused, and replays after a lost acknowledgement.
- The cost is one small insert per attempt, in the same transaction as the attempt's state change.

**Consequences.**
- **The row:** `(campaign_id, message_id, channel, attempt, outcome, http_status, replayed, error_code, started_at, duration_ms)`.
  - `outcome` is a closed set: accepted, replayed, rate_limited, unavailable, timeout, rejected, network.
  - Cascade-deleted with the campaign.
- **The worker** writes it together with the message's state change, so the record and the state never disagree.
- **Stats** gain retries by cause per channel. The message detail gains its attempt timeline.
- **T12** measures the extra write in the send path.

## D-021: UAT with real email is deferred (2026-11-27)

**Context.** U8 asked for a UAT setup: real email through Resend to an allowlisted inbox, with SMS still mocked. It needs a Resend API key and, without a sending domain, can deliver only to the Resend account owner's inbox (D-003). The core flow, the screens and the load proof were not finished yet, and they carry more of the grading weight.

**Options.**
1. Build the Resend driver and `compose.uat.yml` now, tested offline against a fake Resend API, with one real send once a key is supplied.
2. Skip UAT for this submission and document the plan.

**Decision (user).** Option 2: skip UAT, and document it.

**Why.** The remaining time goes to the load, stress and chaos proof, which is the evidence reviewers weigh most (backend reliability, 20%), and to polish. Every service already has a `prod` mode slot behind the same contract (D-002, D-007), so UAT is an additive driver, not a redesign.

**Consequences.**
- **The demo stays fully mocked.** `PROVIDER_MODE=prod` still starts with a warning and behaves like mock.
- **The README** lists UAT under "Not done" with the plan: a Resend driver behind the messaging contract, a `compose.uat.yml` override giving `email-service` egress, an allowlist enforced in the service, signed Resend webhooks mapped to our callbacks.

## D-022: The send-time guard and the outage breaker (2026-11-28)

**Context.** The load proof (T12a) found two S1 breaches, documented in `docs/load-testing.md`.
- **D1:** in 2 of 3 clean runs, both channels stalled ~130 ms at once, after the pacer's late-slot check (in the mark-sending commit), then released a burst. The provider's busiest window was 101–102.
- **D2:** during a 10 s SMS service outage, requests waited in `connect` (5 s dial timeout) and arrived together on its return: 141 in one second.

**Options.**
1. Guard at the send, plus an outage breaker (advisor-refined).
2. More headroom only (pace at 80/s).

**Decision (user).** Option 1.

1. **Send-time guard.**
   - `pacer.Wait` returns a slot handle carrying the lateness measured at its post-sleep re-read and the local time of that re-read.
   - Right before the HTTP call (after the mark-sending commit), the sender computes the lateness with the injected monotonic clock. That is no extra query, and no clock-skew problem.
   - Over 30 ms late → `Wait` again (bounded). If that snoozes → revert to `queued` and `JobSnooze`.
   - Result, by construction: every request starts within 30 ms of a slot on an 11.1 ms lattice, so at most 94 starts per channel in any sliding second (see the 2026-11-28 amendment below on where the local time is read).
2. **Outage breaker.**
   - Dial timeout 300 ms.
   - A dial failure (nothing written) is classified **not sent**: pause the channel through the shared pacer pause (1 s doubling to 10 s, reset on the first success), revert to `queued`, and `JobSnooze`. No River attempt is used up.
   - A half-open probe (one in-process flag) lets a single request test recovery while the others wait.
   - Errors after bytes were written keep the unknown-outcome retry path (S2).
3. **Hygiene, not the fix:** compose Postgres `max_wal_size=4GB`, `checkpoint_timeout=15min`. Headroom stays 0.10. Fix the mislabelled `paused` snooze reason.

**Why.** It bounds what our system controls, with arithmetic, rather than tuning a margin until the test passes. The breaker also stops outage retries from burning attempts.

**Consequences.**
- **The honest S1 claim:** the sender bound is ≤ 94 per channel per sliding second, by construction. Arrival at the provider matches unless network or provider delay varies by more than ~110 ms within a second, and the 10% headroom absorbs that.
- **Amended 2026-11-28 after the load re-run (T12a-2, F1):**
  - **The defect:** as first built, the handle's local time was read when the re-read's answer arrived. The worker's scheduling delay after the database read its clock went uncounted, and a starved worker reached 98 starts in a second.
  - **The fix:** it is now read before the query is issued. The database's reading lies between the two, so the estimate can only err late, and the bound has no round-trip term: `ceil((1 s + 30 ms) / step) + 1` = 94.
  - **Re-measured (T12a-3):** a busiest window of 93 in all 6 runs.
  - **The residual:** the code between the guard's check and the request's first byte, which does no I/O.
- **Breaker pauses have their own metric,** `sender_breaker_pauses_total`. `sender_channel_paused_total` counts 429 pauses only.
- **Attempt counter:** a late slot adds one counted, unsent attempt.
- **Load re-run (T12a, full matrix) asserts:**
  - the sender window ≤ the derived bound
  - the guard counters > 0 when stalls happen
  - R5's provider window ≤ 100 with 0 failed messages

## D-023: Scheduled sending (extra B1) (2026-11-28)

**Context.** The case lists scheduled sending as an optional extra. The core flow is done, so the user asked for the cheap extras.

**Options.**
1. Schedule at approve: build the audience at send time.
2. Build the audience at approval and hold the sends until the time.
3. Skip.

**Decision (user).** Option 1. Option 2 would send to a stale audience with stale consent, which goes against A2's intent. The detailed design was amended after the advisor's review.
- **New status `scheduled`.** Migration 00009 adds `send_at` and `schedule_id`.
- **Scheduling.** Approve takes an optional `send_at`, from 60 s (a configurable minimum) to 30 days ahead. It runs today's checks as an estimate, then moves draft → scheduled with a fresh `schedule_id`, clears the compose lease, and inserts the materialise jobs with `ScheduledAt` and the `ScheduleID`.
- **The `ScheduleID`** is carried on every page's args. It stops a re-schedule from being swallowed by River's unique-by-args. A send-now campaign has no `ScheduleID`.
- **Promotion** happens in the materialise worker's first page, under the row lock:
  - It requires `scheduled`, the same `schedule_id` and an unchanged version.
  - It counts the audience again, and only an empty audience stops it. The copy can't change while scheduled, and the per-recipient render guard already covers new long names.
  - Then scheduled → approving.
  - Other channels' jobs continue only on `approving` with the same id. Everything else is a stale job: cancelled and counted.
- **A schedule that can't start** (an empty audience, or the CRM down through every attempt) goes back to `draft` with a reason, not to the terminal `failed`. The marketer keeps the work and can re-schedule.
- **Unschedule** is its own guarded UPDATE (`status='scheduled' AND version=$v`). It clears `send_at`, `schedule_id` and the approval, and the stale jobs cancel themselves when they fire.

**Why.**
- The audience and consent are judged when the message goes out.
- Cancel vs promotion is decided by one row lock and one version.
- Nothing a scheduled campaign holds can be lost to a CRM blip at send time.

**Consequences.**
- A campaign starts up to about 6 s after `send_at` (River's scheduler runs every 5 s), or later if the worker is down at that moment.
- Scheduled jobs show in queue depth until they fire; they are labelled.
- The count at scheduling is an estimate, refreshed at send time.

## D-024: Copy in each recipient's language (extra B3) (2026-11-28)

**Context.** The CRM already gives every customer a `language` (tr/en), and materialise already stores it on each message. Until now Claude wrote one copy, in the brief's language.

**Options.**
1. Copy per recipient language.
2. Keep one copy and claim the extra as partial.

**Decision (user).** Option 1, amended after the advisor's review.
- **The CRM count** gains `languages: [{language, total, sms, email}]`, counting only consented customers per channel. It appears in the count tool's result and the stored audience.
- **`propose_campaign` gains four flat fields** (flat because the stream scanner and the strict grammar both favour top-level fields):
  - `alt_language`, right after `language`: `""`, `tr` or `en`
  - `alt_sms_body`, `alt_email_subject` and `alt_email_body`, after `email_body`
  - They are empty when unused.
- **Validation:**
  - The alternate copy is checked like the primary (copy-mismatch, C1, C2).
  - An audience with consented customers on an enabled channel whose language isn't the primary one, and no alternate for that language → issue `missing_language_copy`, sent back to Claude in the repair loop.
  - At PATCH and approve it is a warning only. The marketer may clear the alternate, and everyone then gets the primary copy.
- **Storage.** Migration 00010 adds `campaigns.language` (nullable, meaning unknown for older rows) and `alt_copy` jsonb.
- **Selection.** One pure function, `CopyFor(campaign, messageLanguage, channel)`, picks the whole channel copy (never a mix of fields). It is used by both the materialise render guard and the sender. `EnabledChannels` stays primary-only.
- **The report** shows counts by channel, language and state.
- **The grammar limit.** The live strict-grammar probe is a merge gate for the composer change, and the cassette and eval are re-run on Haiku 5.5.

**Why.** It uses data that already exists, keeps every message whole and limit-checked, and AI1's repair loop makes Claude cover every language the audience contains.

**Consequences.**
- The tool and prompt change resets stored conversations (the D-015 fingerprint).
- C1 uses audience-wide longest names for both languages, which is conservative.

## D-025: Extra B2 (A/B variants) not built (2026-11-28)

**Decision (user).** Skip. The mock provider has no opens or clicks, so a variant split could report delivery only. It is listed in the README under "Not done".
- **Amended 2026-11-28 after the first live eval of T22.**
  - **What the eval showed:** for English briefs, Claude (Haiku 5.5) wrote the Turkish copy as the primary and the English as the alternate, because the audience is about 90% Turkish. That matches the user's stated fallback ("falling back to tr") better than the draft's rule (primary = the brief's language).
  - **The rule now:** the copy languages follow the audience.
    - Turkish speakers on a chosen channel → `language` is `tr`, and the English speakers get `alt_*` in `en`.
    - Only English speakers → `en`, with no alternate.
    - Unknown split → the brief's language.
  - The campaign name and summary stay in the brief's language.
  - It is enforced by a new proposal issue `primary_language` (repair loop), so the outcome doesn't depend on the model.

## D-026: Gate A on the business-first redesign: keep the current UI (2026-11-28)

**Context.**
- The user asked for research on a more business-friendly UI.
- UX2 produced a cited research note and 10 app mocks (`docs/design/v2/`, `docs/research/02-business-ui.md`). Their direction: a plain answer first, people before messages, developer evidence behind "How we know" and a "Technical details" switch.

**Decision (user).**
- Keep the current (D-018) UI. Add scheduling (D-023) and copy per language (D-024) to the existing screens, using the v2 mocks' widgets only as a behavioural reference.
- Rename "System" to "Health" in the navigation.
- Of the backend extras the mocks needed, build only "people reached" and "estimated vs actual audience" for scheduled campaigns.

**Consequences.**
- The v2 mocks stay in the repo as a record, marked not adopted.
- Not built: undelivered CSV, message filters, the pause reason, the DEMO badge on sign-in, SMS cost.

## D-027: Turkish UI by default, English on a switch (2026-11-28)

**Context.**
- The user, 2026-11-28: the UI must be Turkish. It was built in English, so add a language option: Turkish by default, English through a switch.

**Options.**
1. `vue-i18n`: the standard library; string keys, runtime lookups, one more dependency.
2. A small typed dictionary module of our own: per-area `defineMessages(en, tr)` files.
3. Replace the English with Turkish outright: no switch, which the user did not ask for.

**Decision (orchestrator, inside the user's direct request).** Option 2.
- `web/src/i18n/`: one reactive locale (`tr` by default, kept in `localStorage`, mirrored to `<html lang>`), `defineMessages`, locale-aware `formatNumber`/`formatPercent`; dates in `utils/time.ts`.
- A `TR | EN` switch in the shell's top bar, the sign-in page and the landing header.

**Why.**
- The type checker proves each Turkish dictionary has the English one's keys and argument lists, which string-keyed lookups cannot.
- No new dependency (rules §6, D-019's stack unchanged) and no bundle growth beyond the strings.
- Dictionaries live next to their screens, so the six screen areas were translated in parallel with no shared file.

**Consequences.**
- Content is not translated: the brief, Claude's output, copy and customer data.
- Server sentences are translated in the UI by their stable `code`; unknown codes, rule validation errors and `failure_reason` show the server's English (README, Not done).
- Every pre-existing web test runs in English (`src/test/setup.ts`) and passed unchanged. The Turkish has its own tests, including a detector for English left in rendered Turkish screens. A headless-Chrome walk of every screen in both languages checked what the tests cannot see (CSS-drawn labels, layout).
- Numbers and dates follow the language (`1.284`, `%30`, `23 Kas`).


## D-028: Typography: Newsreader + Hanken Grotesk, no italics; real names on the landing (2026-11-28, Gate A)

**Context.**
- The user: the italic serif and the display face read as "AI slop"; choose a more unique, elegant typography and apply it consistently.
- The landing showed `{{first_name}}` template chips, which make no sense to a visitor; the user wants it said that names are dynamic, but not like that.

**Options (mock `docs/design/type-v3/index.html`, artifact https://claude.ai/artifact/3Unk2J7N6FBoRCUZSN4wFd).**
- A: Newsreader (display, optical sizes, upright) + Hanken Grotesk (text) + IBM Plex Mono (data).
- B: IBM Plex Serif + Plex Sans + Plex Mono.
- C: Bodoni Moda + Albert Sans + Plex Mono.
- Names: real names marked as the one changing word, cycling with the counter; or one static marked name.

**Decision (user).** A, and one static marked name on the landing.

**Consequences.**
- Bricolage Grotesque, Instrument Sans and Instrument Serif are removed; nothing in the UI is set in italics. The marketer's own words keep a distinct voice through the upright serif and a signal-coloured rule, not through slant.
- The display face has no width axis, so the condensed `font-stretch` styling goes; headings get their character from the optical serif instead.
- Inside the app the `{{first_name}}` chips stay: marketers edit templates there.

## D-029: The demo account is Zeynep, and the demo sign-in is pre-filled (2026-11-28)

**Context.** The user: rename the demo and landing names from Elif to Zeynep (the signature too), and in the demo docker the sign-in should open with the demo account filled in.

**Decision (orchestrator, inside the user's direct request).**
- `DEMO_USERNAME` defaults to `zeynep`, `DEMO_DISPLAY_NAME` to `Zeynep K.`; the landing's example marketer and recipient are Zeynep. The Approve signature uses the session's display name, so it follows.
- A public `GET /v1/session/demo` returns the demo username and password only when `DEMO_SIGNIN_PREFILL=true` (compose's demo default); otherwise the route does not exist (404). The api refuses to start with the flag on and `APP_ENV=uat`.
- The sign-in screen asks once and fills both fields only while they are empty.

**Why.** The sign-in page cannot know the environment before a session exists (`/v1/app` needs one), and baking credentials into the static bundle would ship them in every environment. A runtime flag keeps the web image the same everywhere.

**Consequences.** In the demo, anyone who can reach the page can read the demo password, which the README already publishes; the endpoint exists only there.
