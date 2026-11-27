## Task FE1: The Vue app scaffold: build, nginx, typed API client, stream readers, session, shell

**Goal:** a `web/` project the next tasks build screens in.
- Vite + Vue 3 (Composition API) + TypeScript + Pinia + Vue Router + Vitest (D-019).
- A typed API client for the whole backend contract, plus the two SSE readers.
- A session store and an auth guard.
- The approved app shell (rail, top bar, environment badge, LLM badge), with placeholder views.
- An nginx config and a Dockerfile ready for the `web` container, and Makefile targets so `make test` and `make lint` include the frontend.

**Requirements:** TE1, DL3, D-017, D-019, F5 (the live stream), F2 (the compose stream).

**Context:**
- `docs/plan/frontend-plan.md` (approved stack, layout, screens → API).
- Mocks: `docs/design/final/` (`app-campaigns.html` for the shell; `system.css`; `gallery.html` §04 App shell).
- API shapes, which **are the contract; mirror them exactly in TS types**:
  - `docs/plan/tasks/T6b2-campaign-api.md` §"Routes and shapes"
  - `docs/plan/tasks/T9a3-composer-runner.md` (compose request, `run` event, problem codes)
  - `internal/composer/events.go` (the step/audience/draft/validation/proposal/question/error/done event JSON)
  - `internal/campaign/live/hub.go` (`Snapshot`)
  - `internal/auth` (session JSON, problem codes)
  - `docs/plan/tasks/T10a-api-wiring.md` §4 (`/v1/app`), §5 (provider-stats)
  - the problem document shape in `internal/platform/httpx/problem.go`

**Scope:** `web/` (new) and the `Makefile` (new `web-*` targets; `test` and `lint` include them). **Out of scope:**
- `docker-compose.yml` (T10b adds the `web` service)
- the design-system motion port and components (FE2)
- real screens (FE3+)
- three.js (FE8)

### Requirements

1. **Project:** `web/package.json` with **exact pinned versions** of current stable releases (check them with `npm view <pkg> version`).
   - Libraries: vue, vue-router, pinia, vite, @vitejs/plugin-vue, typescript, vue-tsc, vitest, @vue/test-utils, jsdom, eslint (flat config) with eslint-plugin-vue and typescript-eslint.
   - **Fonts:** self-hosted through `@fontsource` packages for Bricolage Grotesque, Instrument Sans, Instrument Serif and IBM Plex Mono. There are no external font requests, so `docker compose up` works offline.
   - `npm ci` reproducible (commit `package-lock.json`).
   - Scripts: `dev`, `build`, `preview`, `test` (`vitest run`), `lint` (eslint), `typecheck` (`vue-tsc --noEmit`).
2. **Styles:** copy the approved `docs/design/final/system.css` into `web/src/styles/system.css` **unchanged**, except for swapping the font source to the self-hosted faces. FE2 adds the motion layer.
3. **API client** (`src/api/`):
   - **Types** for `Campaign`, `CampaignSummary`, `Check`, `MessageRow`, `MessageDetail`, `ProviderStats`, `AppInfo`, `SystemStatus`, `Session`, the compose events (a discriminated union on `type`), the live `Snapshot`, and `Problem` (`status`, `code`, `detail`, `errors?`, plus the issue arrays on 422s).
   - **`request<T>()`:**
     - `credentials: 'same-origin'`, JSON in and out
     - non-2xx → a thrown `ApiError` carrying the problem
     - 401 → the session store is cleared and the router goes to `/signin?next=…`
   - **One function per route** in the plan's table: campaigns CRUD, check, approve, messages, message detail, provider-stats, app, system, session.
   - **`composeStream(id, body, signal)`:** an async iterator of typed compose events over `fetch` + `ReadableStream`.
     - The parser handles chunk boundaries anywhere, `\n` and `\r\n`, multi-line `data:`, `event:` and `id:`, `retry:`, and `:` comments.
     - A non-SSE error response (409/422/503) throws `ApiError` **before** iteration.
     - Abort ends iteration cleanly.
   - **`liveStream(id, onSnapshot)`:** `EventSource` on the live route, typed `status` events.
     - Reconnect is left to the browser, but after 3 consecutive errors it surfaces a "connection lost" state.
     - A `close()` is returned.
4. **Stores** (Pinia):
   - `session`: `whoami()` via `GET /v1/session`, `signIn`, `signOut`, `user`, `status`.
   - `app`: loads `/v1/app` once; exposes `environment` and `llm`.
5. **Router:** the routes from the plan; every route except `/`, `/signin` and the 404 is under `/app`.
   - **Guard:** the first navigation into `/app` calls `whoami()` once; no session → `/signin?next=<path>`.
   - Unknown paths → NotFound.
6. **Shell** (`AppShell.vue`), the same structure, classes and ARIA as the mock's `.dp-shell`:
   - **Rail:** Campaigns, New campaign, System, with the brand.
   - **Top bar:** breadcrumbs; the `dp-env` badge (DEMO/UAT from `/v1/app`); the `dp-llm` badge (the model, or "mock LLM", with the `--mock` variant); the avatar with the display-name initials and a sign-out menu.
   - A `dp-banner--mock` under the top bar when the LLM mode is `demo` ("Mock LLM: a scripted stand-in drafts proposals; validation, sending and tracking are real.").
   - The rail collapses as in the mock's container queries.
   - Placeholder views say which task builds them ("Built in FE4").
7. **nginx** (`web/nginx/nginx.conf`):
   - The SPA with an `index.html` fallback; long cache for hashed assets and `no-cache` for `index.html`.
   - `/v1/` → `http://api:8080`, with `proxy_http_version 1.1`, `proxy_buffering off`, `proxy_cache off`, `proxy_read_timeout 3600s` and `X-Real-IP $remote_addr`.
   - `/internal/` → 404. Callbacks never go through web.
   - Security headers: `X-Content-Type-Options`, `Referrer-Policy`, and a CSP that allows self, the fonts and `blob:` for workers.
   - A `/healthz` location returning 200.
8. **Dockerfile** (`web/Dockerfile`): `node:22-alpine` build stage (`npm ci && npm run build`) → `nginx:1.27-alpine`, copying `dist` and the conf, with a healthcheck.
   - **Docker image pulls hang on this host** (`ledger.md`, Environment). If you can't pull, still write the Dockerfile and check it by reading. Report that it is unverified; T10b verifies it.
9. **Makefile:**
   - `web-install`, `web-test`, `web-lint` (eslint + typecheck), `web-build`.
   - These use the local `npm` when present, else `docker run --rm node:22-alpine …`.
   - `make test` = the existing Go tests **and** `web-test`; `make lint` = Go lint **and** `web-lint`.

### Acceptance

Use Vitest with jsdom and **no network**: stub `fetch` and `EventSource`. **Show assertion-level red for each row.**

| # | Behaviour |
|---|---|
| 1 | **The SSE parser:** a fixed byte stream split at every possible position (including inside `\r\n` and inside a multi-byte UTF-8 character) gives the same events. Multi-line data, comments and `retry:` are handled. |
| 2 | **`composeStream`:** typed events in order; a 409 problem throws `ApiError` with `code: "composing"` before the first event; abort ends cleanly; a stream that ends without `done` surfaces an error. |
| 3 | **`liveStream`:** typed snapshots; three consecutive errors → "connection lost"; `close()` closes. |
| 4 | **`request`:** problem parsing (422 with issues), 401 → session cleared + redirect, network failure → `ApiError` with status 0. |
| 5 | **The session store and guard:** signed out → redirect to `/signin?next=/app/c/123/live`; signed in → `whoami` called once across navigations; sign-out clears it. |
| 6 | **The shell:** renders the env badge from `/v1/app`, the mock banner only in demo mode, the avatar initials ("Elif K." → "EK"), and nav links with `aria-current` on the active route. |
| 7 | **The builds pass:** `npm run build`, `npm run lint` and `npm run typecheck` are green. `make test` and `make lint` run both Go and web. |
| 8 | **Gates:** the full Go suite unaffected and green; web tests green. |

**Constraints:**
- Exact-pinned dependencies; nothing that needs a network at runtime.
- No Tailwind, no GSAP, no UI kit.
- Light theme only (U10).
- Comments explain why.

**Report:**
1. The files (key ones).
2. Red and green per row.
3. The final commands (npm and make).
4. The pinned versions.
5. Whether the Docker build was verified.
6. Deviations.
7. Open questions.
