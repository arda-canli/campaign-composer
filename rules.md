# rules.md — Composer

How we build this project. Every session follows these rules, whether it's the main session or a subagent. If a rule blocks progress or looks wrong, stop and raise it with the user instead of quietly bending it. Changes to this file need the user's approval.

Companion files:
- `ledger.md` holds what we know and have learned (facts, gotchas, open questions, log), plus the status of every requirement below.
- `DECISIONS.md` holds the approved decisions and the reasons behind them.

---

## 1. Requirements (source of truth)

This is the Composer case "Composer" for the project. Composer customers send millions of SMS and emails a day, and preparing a campaign means:
- defining the audience
- writing copy for each channel
- staying within character limits

We build a tool where:
1. The marketer writes only what they want.
2. Claude proposes the rest: the audience and the SMS and email copy.
3. A human makes the final decision.

**Sources:**
- The spec page (the user's copy: (link removed)).
- The project notes.
- Both were read on 2026-11-22.

Requirement IDs are cited in task specs and tests. Turkish quotes are the spec's own wording.

### 1.1 Case requirements

**User flow**

| ID | Requirement | How we meet it |
|---|---|---|
| F1 | **Audience.** Claude turns the brief into a segment rule, and the UI shows how many people it reaches. | Composer tool loop plus an audience count from the CRM, shown before approval. |
| F2 | **Messages.** SMS and email copy streams onto the screen. | Streamed from the backend to the UI. |
| F3 | **Approval.** The marketer previews, edits if needed, and approves. | Edits are validated again (C1, C2) before approval. |
| F4 | **Send.** Messages go through a queue to the mock provider. | Queue, then send workers, then our SMS/email services (U5). |
| F5 | **Live tracking.** A dashboard shows the send status. | Delivery status flows back from the services and is pushed to the UI. |
| F6 | **Nothing reaches a real person.** Recipients are fake users we create, and sending goes to a mock provider we write ("Gerçek kimseye mesaj gitmez"). | Demo and tests run only mock modes. UAT allows only allowlisted recipients (U8). |

**Functional requirements**

| ID | Requirement | How we meet it |
|---|---|---|
| A1 | Claude's segment rule is validated in the backend. LLM output is never run directly as SQL ("LLM çıktısı doğrudan SQL olarak çalıştırılmaz"). | An allow-listed rule DSL, compiled to parameterized SQL. |
| A2 | No message goes out on a channel unless the user has consented to that channel. | Filter when the audience is built, and re-check right before sending. |
| C1 | SMS is at most 160 characters; email subject is at most 80 characters. | Enforced in the backend *after* personalization, not only in the prompt. |
| C2 | Personalization variables such as `{{first_name}}` are supported. | An allow-list of variables; unknown variables are rejected. |
| S1 | Sending uses an asynchronous queue, at most 100 messages/second per channel. | A per-channel rate limiter in the send path. |
| S2 | The same message never reaches the same person twice. We design the retry strategy. | An idempotency key per campaign × recipient × channel; bounded retries with backoff and jitter; honour 429 / `Retry-After`. |
| T1 | Live send status, plus metrics and health-check endpoints. | Every service exposes metrics and health. |

**AI requirements.** The spec calls this the most important part ("Case'in en önemli kısmı"): calling Claude isn't enough, its output has to be made reliable.

| ID | Requirement | How we meet it |
|---|---|---|
| AI1 | Claude's output is structured (JSON) and validated in the backend. | Schema and business-rule validation, with a bounded repair loop. |
| AI2 | Tests run without a real API key, using a mock LLM. | The LLM sits behind an interface; tests script it. |

**Resources we prepare ourselves**

| ID | Requirement | How we meet it |
|---|---|---|
| RS1 | The app reads the key from `ANTHROPIC_API_KEY` in `.env`, and the repo includes `.env.example`. Development may use a mock LLM. | |
| RS2 | A seed of a few thousand fake users. We choose the fields, e.g. name, email, phone, city, purchase history, channel consents. | Seeded into the CRM service's database (U4). |
| RS3 | A mock SMS/email provider: a simple service that imitates a real one. To really test retry and rate-limit logic, it sometimes returns errors, latency and **429**. | The mock mode of our SMS and email services (U5). |

**Technology**

| ID | Requirement |
|---|---|
| TE1 | Vue.js frontend. Go or PHP backend; we use Go. The database, queue and libraries are our choice. |

### 1.2 Deliverables (all must exist at submission)
- [ ] **DL1** A GitHub or GitLab repository.
- [ ] **DL2** `docker compose up` sets everything up with one command, including the seed data and the mock provider.
- [ ] **DL3** `make test` runs the tests.
- [ ] **DL4** `README.md` covers setup and a short architecture summary, and lists anything not done.
- [ ] **DL5** `DECISIONS.md` lists the important decisions and their reasons.
- [ ] **DL6** `ai-sessions/` contains exports of *all* Claude sessions (Claude Code `/export`, or a claude.ai share link), with API keys and personal data removed.

**Submission:** reply to the project notes with the repo link. The same reply goes to the project notes for questions or extra time.

### 1.3 Extra (optional, only after the core works)
- **B1** Scheduled sending
- **B2** A/B variants
- **B3** Content in the user's language
- **B4** CI pipeline

### 1.4 Priorities

| Area | Weight |
|---|---|
| LLM integration | 25% |
| Architecture & decisions | 20% |
| Backend reliability | 20% |
| Frontend | 20% |
| Tests & code quality | 15% |

- **Scope:** they prefer a solid core flow over doing everything. List anything unfinished in the README.
- **AI tools** are allowed and expected. What counts is that we understand and own the generated code. They grade *how we approach the problem and how we verify AI output*, not how much AI we use.
- **Next step:** if the submission is positive, a 30-minute walkthrough to discuss the solution and our decisions.

### 1.5 Our own requirements (from the user)

| ID | Requirement |
|---|---|
| U1 | The backend is Go. |
| U2 | Process: subagent-driven development and TDD (§2, §4, §5). |
| U3 | Designs are mock-first, and architecture is recommended, then approved (§3). |
| U4 | The CRM is a separate service with its own seeded database. The app calls it like an external system, so a real CRM can replace it later. |
| U5 | SMS and email are **our own services**, and each runs in one of two modes. **mock** simulates sending the way the real provider would: it logs the record, returns a realistic response (including latency, errors and 429), and reports delivery status. **prod** sends through the real provider: Twilio for SMS, Resend for email. The app uses the same contract in both modes. |
| U6 | Communication between the app and our services follows best practices for **security and efficiency**. |
| U7 | Claude is used through the Messages API, for tool calling and for chat. Example: understand the brief, query the CRM, analyse the result, call more tools, then write the final messages. |
| U8 | Two compose setups. **demo**: everything mock. **UAT**: real email through Resend (no domain, so only the account owner's inbox); SMS stays mock. UAT sends only to allowlisted recipients. |
| U9 | Free options first, with a documented plan for scale (`docs/research/01-messaging-providers.md`). |
| U10 | **Light theme only.** The app has no dark theme, no theme toggle and no dark design direction. Every screen, mock and landing page is a single light look (user, 2026-11-25). |

---

## 2. Roles

| Role | Who | Does | Never |
|---|---|---|---|
| **User** | Product owner | Approves designs (Gate A) and architecture (Gate B); has the final say | n/a |
| **Orchestrator** | Claude Opus, the main session | Plans the work, splits it into tasks, writes task specs and acceptance tests, reviews and verifies results, integrates, keeps the docs current | Writes feature code (see exceptions below) |
| **Implementer** | Claude Sonnet subagent (`model: "sonnet"`) | Does one scoped task with TDD and reports back | Changes contracts or architecture on its own; expands scope |
| **Advisor** | Claude Fable (`/advisor`, or an Agent call with `model: "fable"`) | Gives a second opinion on hard decisions, plans, prompts and reviews | Writes or edits project files; implements anything |

The orchestrator may write docs (rules, ledger, DECISIONS, README, specs, design mocks), task specs and test plans, and trivial fixes found during review (a few lines). Anything bigger goes back to an implementer.

Consult the advisor on decisions that are expensive to reverse: service topology, LLM tool and output design, and reliability design (queue, retries, idempotency).

---

## 3. Approval gates

### Gate A: Designs (UI/UX). Mock first, implement after approval.
- For every new screen or significant UI change, build a mock first (a static HTML page or an ASCII wireframe). Show it and wait for explicit approval.
- Iterate on the mock, not on Vue code. The approved mock becomes the implementer's spec.
- Every design is light-only (U10): no dark theme, no theme toggle, no dark direction.

### Gate B: Architecture. Recommend, then wait.
- **Scope:** service topology, frameworks and major libraries, datastores, the queue, external providers, API contracts between services, the data model and seed schema, LLM tool and output schemas, and the compose/environment layout.
- **What to present:** 2–4 options with trade-offs, a recommendation, and what the recommendation commits us to.
- Wait for explicit approval, then record the decision in `DECISIONS.md` (context → options → decision → why → consequences).
- Silence is not approval. If a later finding contradicts an approved decision, raise it instead of deviating quietly.

These don't need a gate: implementation details inside an approved design, test structure, and internal refactors that keep the contracts unchanged.

---

## 4. Task loop (subagent-driven development)

1. **Spec.** The orchestrator writes the task spec using the template below. One task is one reviewable unit: one package or feature, typically under ~400 changed lines.
2. **Dispatch.** Start a fresh implementer subagent for each task and paste the full spec in, so it doesn't have to hunt for context. If anything is unclear, the implementer asks before writing code.
3. **Implement with TDD** (§5). The implementer reports back:
   - the files changed
   - the test commands run, with both red and green output
   - any deviations from the spec
   - open questions
4. **Review.** Do two passes, and both are required:
   - **Spec compliance:** the code does exactly what the spec says, with nothing missing and nothing extra.
   - **Code quality:** correctness, error handling, concurrency, security, readability, idiomatic Go/Vue, and the quality of the tests.

   The orchestrator reads the diff and re-runs the tests itself. A report is a claim, not evidence.
5. **Fix loop.** Findings go back to an implementer, then get re-reviewed. Repeat until both passes are clean.
6. **Close.**
   - Update `ledger.md` with lessons, gotchas and requirement status.
   - Update `DECISIONS.md` if a decision was made.
   - Commit only if the user has authorized commits.

**Parallelism.** Run tasks sequentially by default. Run them in parallel only when they touch disjoint files, each in its own git worktree; the orchestrator does the merge.

**Research tasks.** Implementers gather facts and must cite a source for each one, marking anything unconfirmed as unverified. The orchestrator spot-checks the claims a decision depends on before recommending anything.

**Task spec template**
```
## Task <id>: <title>
Goal:        one sentence
Requirements: IDs from §1 this task serves (e.g. S1, S2)
Context:     links to rules/ledger sections, approved decisions, approved mocks
Scope:       files/packages to create or change · Out of scope: …
Contracts:   interfaces, types, endpoints (exact signatures)
Acceptance:  behaviours as test cases (Given/When/Then or table rows)
Constraints: allowed libraries, performance, security notes
Done when:   acceptance tests pass, `make test` green, lint clean, report delivered
```

---

## 5. Test-driven development

- **No production code without a failing test first.** The cycle is:
  1. Write the test and confirm it fails for the expected reason (red).
  2. Write the minimal code that makes it pass (green).
  3. Refactor while the tests stay green.

  Code written before its test gets deleted and redone test-first.
- **Test levels:**
  - *Unit:* pure logic, such as segment-rule validation and compilation, content limits, personalization rendering, retry/backoff policy, the rate limiter, and idempotency.
  - *Integration:* real Postgres and queue running in containers; HTTP handlers tested with `httptest`.
  - *Contract:* the same suite runs against each SMS/email service in mock mode and in prod mode. Prod mode runs against a fake of the provider's HTTP API, with no network.
  - *LLM:* a scripted mock LLM with no key and no network. It covers tool-call sequences, malformed or invalid JSON, refusals, and `max_tokens` cut-offs.
  - *Frontend:* component and store tests.
  - *Smoke/e2e:* `docker compose up` plus a scripted happy path.
- **`make test` passes from a clean clone with no API keys** and makes no calls to external services. Tests that hit real providers or the real Claude API are opt-in (for example a `live` build tag) and never part of `make test`.
- **Determinism:** inject the clock, randomness (seeded) and ID generators. No `time.Sleep` in tests. Run Go tests with `-race`.

---

## 6. Architecture principles

The approved parts are listed in `DECISIONS.md`. Anything not there still goes through Gate B.

- **Stack:** Go backend, Vue.js frontend.
- **Services.** Our app (the campaign API and the send workers) talks to three services of ours over HTTP contracts:
  - the **CRM service** (U4)
  - the **SMS service** (U5)
  - the **email service** (U5)

  No service reads another service's database.
- **mock / prod modes.** Each SMS/email service runs in `mock` or `prod` mode, chosen by configuration. The app sees the same contract either way.
  - In mock mode the service imitates its real provider's behaviour (Twilio for SMS, Resend for email): status lifecycle, error codes and rate-limit signals.
  - In prod mode it calls that provider and verifies the provider's signed webhooks.
- **Environments:**
  - *demo* (`docker compose up`): everything mock.
  - *UAT*: email in prod mode, SMS in mock mode.
  - *test* (`make test`): mock LLM and mock modes, no network.
  - *prod*: later.
- **UAT safety.** In prod mode a service refuses any recipient that isn't on its allowlist. Seed emails use reserved, undeliverable domains (`example.com`, RFC 2606).
- **App ↔ service communication** must be secure and efficient (U6). We start from the proposal in `docs/architecture/architecture.html`:
  - authenticated, signed requests
  - an idempotency key on every send
  - batched sends that return `202` and report status asynchronously
  - signed status callbacks
  - services reachable only on the internal network
- **Configuration and secrets.** Config comes from environment variables (twelve-factor). No secrets in code, images or logs.
- **Every service** exposes health and metrics endpoints. Logs are structured (JSON) and carry request and campaign correlation IDs. Phone numbers and emails are masked in logs.

---

## 7. LLM integration rules

These cover the Claude the product calls at runtime, not the dev-time agents.

- **SDK.** Use the Claude Messages API through the official Go SDK (`github.com/anthropics/anthropic-sdk-go`). Before writing or changing Claude API code, load the `claude-api` skill and read its Go docs. Never guess SDK names or API shapes.
- **We own the tool-use loop.** The loop goes:
  1. Claude reads the brief and picks tools (e.g. CRM schema, audience count, audience sample, customer lookup).
  2. The backend validates and executes them.
  3. The results go back to Claude.
  4. Steps 1–3 repeat until Claude returns a structured proposal.

  Every step is logged and bounded (max iterations, timeouts, token budget). Multi-turn chat (the marketer refining the result) uses the same loop.
- **Narrow tools.** Claude never touches data directly. Tools are narrow, typed, read-only where possible, and use strict JSON schemas. A tool failure goes back to Claude as an error result; it doesn't crash the loop.
- **Validate everything the system acts on (AI1).** All such output is structured JSON validated in Go, against the schema and the business rules. On a validation failure, feed the errors back for a bounded number of repair attempts, then fail with a clear message.
- **Stop reasons.** Handle every stop reason explicitly: `end_turn`, `tool_use`, `max_tokens`, `refusal`, and so on.
- **Config.** Model ID, effort and limits come from config. The default model is `claude-opus-5-5`, and changing it is the user's decision.
- **Testability (AI2).** The LLM sits behind a Go interface, and tests use a scripted mock LLM. Prompts and tool schemas are versioned in the repo and reviewed like code.
- **Streaming (F2).** Generated SMS/email content is streamed to the UI. Validation runs on the final assembled output.

---

## 8. Code conventions

- **Go:** the latest stable toolchain, pinned in `go.mod` and the Dockerfiles. Code is clean under `gofmt`, `go vet` and `golangci-lint`.
  - Prefer the standard library first, and log with `log/slog`.
  - `context.Context` is the first parameter on I/O calls. Wrap errors with `%w`.
  - Inject dependencies through constructors, with no package-level mutable state. Keep interfaces small and define them on the consumer side.
- **Vue:** Vue 3 with the Composition API. The rest of the frontend stack goes through Gate B.
- **Style:** comments explain *why*, not *what*. Match the style of the surrounding code. No dead code, and no TODO without a matching ledger entry.

---

## 9. Docs, sessions and hygiene

- **`ledger.md`:** read at the start of every session. Update it at the end of every task, and date each entry (YYYY-MM-DD).
- **`DECISIONS.md`:** one entry per approved Gate B decision.
- **`README.md`:** covers setup, the architecture summary, how to run demo, UAT and tests, and what isn't done.
- **`ai-sessions/`:** export every Claude session (Claude Code `/export`, or a claude.ai share link) as `YYYY-MM-DD-<topic>.md`. Before committing, scrub API keys, tokens, real emails and phone numbers, and any other personal data.
- **Secrets** live only in `.env`, which is gitignored. Never paste keys into prompts, logs or docs.
- **Git:** commit and push only with the user's approval.

---

## 10. Scope and priorities

1. **Core flow (F1–F6), end to end and solid:**
   - brief → validated audience with a count
   - streamed SMS and email copy
   - preview, edit and approve
   - queued, rate-limited, idempotent sending with retries
   - live status, metrics and health
2. **Then quality:** tests, failure handling, docs.
3. **Then extras.**
   - UAT with real email (U8) comes after the core flow works in demo.
   - The spec's extra items (B1–B4) come only after the core flow is done.
4. **README.** Everything not finished goes under "Not done / next steps".
