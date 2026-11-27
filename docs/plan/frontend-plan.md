# Frontend plan: the Vue app

Status: plan, 2026-11-27.
- Gate A: D-018. The mockups are approved, and the user asked for more insight and character.
- Gate B: D-019. Vite + TS + Pinia, an nginx `web` container, a three.js landing.
- The approved screens are in `docs/design/final/` (https://claude.ai/artifact/2j814SoH4MKU6rkkYuoF8N). The sign-in screen was added after Gate A and is pending its own approval.

## 1. Layout

```
web/
  package.json            pinned versions; scripts: dev, build, test, lint, typecheck
  vite.config.ts          dev proxy /v1 → http://localhost:8080 (SSE-safe)
  index.html
  src/
    main.ts  App.vue  router.ts
    api/        typed client: fetch wrappers, problem documents, the two SSE readers
    stores/     Pinia: session, app (/v1/app), campaigns, campaign (detail + live), compose
    styles/     system.css ported (tokens, components) + app-level CSS
    motion/     motion.js ported to typed modules (flap, punch, tape, slip, signature, stamp,
                conveyor, circle, constellation, counterGSM, drawer, toast, tabs, reduced)
    components/ Vue wrappers of the design system (Flap, Die/Chip, Tape, Slip, Signature,
                Stamp, Conveyor, Constellation, Circle, Drawer, Toast, Banner, StatusPill, …)
    views/      Landing, SignIn, Campaigns, Compose, Review, Approve, Live, Report, System,
                States (edge-state gallery for dev), NotFound
    landing/    the three.js scene, lazily loaded, with a reduced-motion / no-WebGL fallback
  nginx/nginx.conf
  Dockerfile              node build → nginx:alpine
```

**Ports:** `web` is the one published port (`3000`); `api` becomes internal.

**nginx:**
- `/` serves the SPA with an `index.html` fallback.
- `/v1/` proxies to `api:8080` with HTTP/1.1, `proxy_buffering off`, `proxy_read_timeout 1h` for the SSE routes, and `X-Real-IP`.
- The `/internal/` callbacks are **not** proxied, since the providers call `api` on the backend network.
- `TRUSTED_PROXIES` on `api` names the web container's subnet.

## 2. Screens → API

| Route | Mock | API |
|---|---|---|
| `/` | landing.html | none (static story); "Open the app" → `/app` |
| `/signin` | app-signin.html | `POST/GET/DELETE /v1/session` |
| `/app` (campaigns) | app-campaigns.html | `GET /v1/campaigns`, `GET /v1/app`, `GET /v1/system` (service strip) |
| `/app/new`, `/app/c/:id/compose` | app-compose.html | `POST /v1/campaigns`, `POST /v1/campaigns/{id}/compose` (fetch-streamed SSE), insights below |
| `/app/c/:id/review` | app-review.html | `GET /v1/campaigns/{id}`, `PATCH`, `POST …/check` (debounced), `POST …/compose` (refine) |
| `/app/c/:id/approve` | app-approve.html | `POST …/approve` |
| `/app/c/:id/live` | app-live.html | `GET …/live` (EventSource, cookie), `GET …/messages`, provider-stats |
| `/app/c/:id/m/:mid` (drawer over live/report) | app-message.html | `GET …/messages/{mid}` |
| `/app/c/:id/report` | app-report.html | `GET /v1/campaigns/{id}`, `…/stats`, `…/provider-stats`, `…/messages?state=failed` |
| `/app/system` | app-system.html | `GET /v1/system` (+ queue and pacer state) |

**The two stream readers:**
- **Compose** is a `POST` that answers with SSE, so it can't use `EventSource`. It needs a `fetch` + `ReadableStream` line parser that handles multi-line `data:` and comments.
- **Live** is a `GET`, so `EventSource` works and the cookie rides along same-origin.

## 3. Extras (D-018): insight and character

**Insight.** Each item answers "why?" or "what now?" for the marketer, inside the approved screens:

| Screen | Insight | Backend need |
|---|---|---|
| Compose | **Audience funnel:** customers → after each condition → consented per channel. It shows which condition narrows most and why SMS reaches fewer people (consent, A2). | `POST /v1/campaigns/{id}/funnel` (cumulative-prefix counts via crm) |
| Compose / Review | Claude's stated assumptions next to the plain-language rule; warnings (`brief_city_not_in_rule`, tiny audience, UCS-2) | have it (proposal) |
| Review | Worst-case length per field and *who* sets it (the longest name). SMS encoding, parts and billable segments. A "what changed" diff of Claude's proposal vs your edits. Previews for real sample names. | `GET /v1/campaigns/{id}/sample?limit=5` (masked) |
| Approve | Sending time at the paced rate per channel; billable SMS segments (parts × reach); the consent re-check promise | computed from audience + pacer rate (`/v1/app` exposes the rates) |
| Live | ETA, current rate vs the 100/s cap, 429 pauses, retries so far, duplicates 0 | `GET /v1/campaigns/{id}/stats` (also used by Report); live snapshots |
| Report | Delivery funnel. Failures by reason (error codes in words). Consent skips (A2 evidence). Latency p50/p95 (queued→accepted, accepted→delivered). A per-second send histogram against the cap line (S1 evidence). Retries by cause. Duplicates measured at the provider (S2 evidence). | `…/stats`, `…/provider-stats` |
| Campaigns | Delivered % and "sending now"; the last campaign's headline numbers | list totals (have) |
| System | Queue depth per queue, pacer state (rate, paused until), mock/prod mode, latency | `/v1/system` extension |

**Character:**
- **Microcopy voice:** confident, warm, precise. It says what happened and what to do next, never "Error 500".
- **The press metaphor** runs through the flow: the brief is "the order", Claude "drafts", approval is "sign-off", sending is "the press run".
- **Empty states** invite the first action; edge states say what the system did for you ("We paused SMS for 1 s because the provider asked us to slow down").
- **Turkish** content is shown as Turkish; UI chrome is English, as in the mocks.

## 4. Tasks

| ID | Task | Depends on |
|---|---|---|
| **FE1** | Scaffold: `web/` project, nginx (SSE-safe), Dockerfile, compose `web` service (api internal), `make test` runs web tests in a Node container, typed API client + the two SSE readers, Pinia session/app stores, router with an auth guard, app shell (rail, top bar, env badge, Mock LLM banner) | T10a |
| **FE2** | Design system: port `system.css` and `motion.js` (typed), Vue components, dev gallery route; tests (counterGSM logic, flap formatting, reduced motion) | FE1 |
| **T13** | Insight endpoints: funnel, sample, stats, system extension (backend) | T10a |
| **FE3** | Sign-in (after its mock is approved) + Campaigns + System | FE2 |
| **FE4** | Compose: brief, stream (slip, audience, tape), refine chat, question/answer, failure states, funnel | FE2, T13 |
| **FE5** | Review & edit (+ live check, previews, diff) + Approve (signature, stamp) | FE4 |
| **FE6** | Live (conveyors from snapshots, tallies, ETA, event log) + message inspector | FE5 |
| **FE7** | Report | FE6, T13 |
| **FE8** | Landing with the three.js scene (lazy, fallback) | FE2 |

**Testing:**
- Vitest + @vue/test-utils for stores, the API client and stream parsers, and components (behaviour, not snapshots).
- The Go smoke test (T10b) covers the end-to-end flow through nginx.
- Accessibility: keyboard paths and ARIA as in the mocks, plus reduced motion.
