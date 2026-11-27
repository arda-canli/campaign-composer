# Composer

A marketer writes one sentence. Claude proposes the audience and the SMS and email copy, the marketer reviews and approves, and the messages go out through a paced, idempotent queue to our own SMS and email services, with live delivery status.

> **Status (2026-11-27): work in progress.**
> - **Built:** the sending backend. That covers the CRM, the queue, approval and materialisation, the paced send worker, the mock providers, delivery callbacks, the completion sweep, the lost-callback reconciler and the live-status feed. All of it is tested.
> - **Not yet built:** the composer (Claude's tool loop), the campaign HTTP API, the Vue frontend, the UAT setup and the load tests.
>
> See [Not done yet](#not-done-yet). This file is updated as each part lands.

---

## Run it

```sh
cp .env.example .env      # optional: every value has a demo default
docker compose up --build
```

- **Nothing reaches a real person.** Every service runs in mock mode, recipients are generated fake customers, and emails use the reserved `example.com` domain (F6).
- **No API key is needed.** Without `ANTHROPIC_API_KEY`, the composer will use a scripted mock LLM, shown with a banner in the UI (D-010).

| Service | Port | What it is |
|---|---|---|
| `api` | 8080 (published) | Campaign API, delivery-callback intake, live status |
| `worker` | 8081 (internal) | Materialise, send, completion jobs (River) |
| `crm` | 8070 (internal) | Our CRM: 5,000 seeded fake customers, audience queries |
| `sms-service` / `email-service` | 8090 (internal) | Our messaging services, in mock mode |
| `postgres` | internal | One server, one database per owner |

Every service has `/healthz`, `/readyz` and `/metrics`.

## Test it

```sh
make test   # starts a test Postgres in Docker, runs every Go test with the race detector
make lint   # golangci-lint
```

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
| **A2** — consent per channel | Filtered when the audience is built, **and re-checked right before every send**, micro-batched to ≤100 IDs or 20 ms. If the check can't be made, the message isn't sent. | `internal/campaign/sender` (consent batcher, worker tests) |
| **C1** — SMS ≤160, subject ≤80, *after personalisation* | Approval checks the copy against the **longest real first name** in the audience. Each recipient's render is checked again while materialising and again before sending. | `internal/content`, `approval`, `sender` tests |
| **C2** — variables | An allow-list (`{{first_name}}`, with a fallback). Unknown variables are rejected with their position. | `internal/content` |
| **S1** — ≤100 msg/s per channel | A GCRA pacer on one Postgres row per channel, so it holds across any number of workers. It targets 90/s for the 100/s cap: measured send jitter needed the 10% headroom. A worker that wakes more than 30 ms after its slot gives the slot up instead of sending late, because late sends are what bunch up at the provider. A 429 pauses the whole channel for `Retry-After`. | `internal/campaign/pacer`; an end-to-end test through River checks that no sliding second at the provider exceeds 100. Measured under three concurrent test suites (load 15–28), the busiest second was 88–100; before the late-slot guard it was up to 106. |
| **S2** — never twice | **Message ID** = uuid5(campaign, customer, channel), which is also the `Idempotency-Key`. The provider stores sends by key and answers a repeat with the original response. **Retries:** backoff with jitter. 4xx is final, 429 snoozes, and a lost ack is replayed safely. **Callbacks:** applied exactly once. | `sender` (lost-ack, crash-recovery tests), `provider` (replays), `callbacks` (50 concurrent copies of one event, applied once). The mock counts what each *recipient* actually received. |
| **T1** — status, metrics, health | Delivery callbacks are signed (HMAC) and applied forward-only. A Postgres NOTIFY feeds an SSE stream, debounced to 4/s per campaign. A leader-only reconciler asks the provider about messages whose callback never came; a message still unaccounted for after 24 h ends `undelivered` / `status_unknown`, so its campaign can complete. Every service exposes Prometheus metrics and health/readiness. | `internal/campaign/callbacks`, `internal/campaign/live`, `internal/campaign/reconciler` |
| **RS3** — a realistic mock | Its own rate limit (120/s), seeded latency, 5xx errors, random 429s, "accepted but the ack was lost", magic recipients (`+90500…0000` refused, `+90500…0001` undelivered, `invalid@` / `bounce@`), and per-recipient delivery counters (`GET /v1/stats`). | `internal/provider` |

The full list, with each requirement's ID, is in `rules.md` §1. The decisions and their reasons are in [`DECISIONS.md`](DECISIONS.md).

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
- **Sessions:** every session will be exported to `ai-sessions/` at submission, with API keys and personal data removed (DL6).

## Not done yet

The core flow is being built in this order. Each item moves up into the sections above when it lands.

- **The composer:** Claude's tool loop, structured proposals, validation and repair, and streaming of the drafts. The design is in `docs/plan/composer-design.md` and awaits approval.
- **The campaign HTTP API:** create, edit, approve, compose and live, plus mounting the callback and live routes.
- **The Vue frontend.** The approved design is "Daylight Press", mocked in `docs/design/final/`.
- **The walking skeleton:** one `docker compose up` that runs brief → delivered with the mock LLM.
- **UAT mode:** real email through Resend to an allowlisted inbox. SMS stays mock.
- **Load, stress and chaos tests and their report** (`docs/plan/backend-plan.md` §6).
- **Known limits, to be documented as they are measured:**
  - **Rare state mismatch.** A lost ack followed by a consent revocation before the retry records the message as skipped, though the provider may already have delivered it. Nobody is messaged twice.
  - **The callback route** shares the published api port (protected by HMAC). Moving it to an internal port is planned.
  - **`delivery_events` has no retention job.**
