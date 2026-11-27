## Task FE3b: The Campaigns home and the System screen

**Goal:** build the first two real screens from the approved mocks, `app-campaigns.html` and `app-system.html`, on the FE1 client and the FE2b components.
- Every number shown comes from the API.
- **Where the mock shows a number the API doesn't provide, the tile is left out, not faked.** The report lists each omission.

**Requirements:** F5, T1, U5, U8 (the environment shown truthfully), D-018 (insight and character), U10.

**Context:**
- **Mocks:** `docs/design/final/app-campaigns.html` and `app-system.html`. They are the spec for structure, copy tone and states, with their example data replaced by real data.
- **API:** `web/src/api/routes.ts` and `types.ts` (FE1), plus the new T13 routes. Add their types and functions here.
  - `GET /v1/system` now has `services` (api, postgres, worker, crm, sms-service, email-service, each with mode, status and latency_ms), `queues` and `pacer`.
  - `GET /v1/campaigns/{id}/stats` and `/provider-stats`.
  - Read the Go shapes: `internal/campaign/api/{system,stats,shapes}.go`, `internal/messaging/contract/contract.go`.
- **Components:** `web/src/components/ds/` (FE2b) and the dev gallery. **Stream readers:** `liveStream` (FE1).
- `docs/plan/frontend-plan.md` §3 (the extras for these two screens).

**Scope:**
- `web/src/views/{Campaigns,System}.vue`, with sub-components under `web/src/views/campaigns/` and `web/src/views/system/`
- the stores `web/src/stores/{campaigns,system}.ts`
- the API additions (types + route functions for the T13 routes: funnel, sample, stats, system's new parts)

**Out of scope:**
- sign-in (FE3a, waiting for Gate A)
- the compose, review, approve, live and report screens
- Go code

### Campaigns (`/app`)

- **The list:** `GET /v1/campaigns` with cursor paging ("Show more" loads `next`).
  - **Row:**
    - the name
    - a one-line context: the audience size, plus a status-specific phrase (examples below)
    - a `DpStatusPill`
    - progress per channel for `approving`/`sending`
    - sent / delivered / delivered %, from the row's `totals`
    - the updated time (relative, with the absolute time in a `title`)
  - **Status phrases**, in the press voice: "ready for your signature", "Claude's proposal is ready to review", "composing…" (`composing` true), "stopped: <failure_reason in words>".
  - **Row click goes by status:**
    - draft without a rule → compose
    - draft with a rule → review
    - approving or sending → live
    - completed or failed → report

    These routes exist as placeholders until FE4–FE7.
- **Live rows:**
  - For rows in `approving`/`sending` (**at most 3**), open `liveStream` and update that row from its snapshots: per-channel counts give the "SMS 683 / 1,102" progress.
  - Streams close when the row leaves the view or the page unmounts.
  - More than 3 → the rest refresh with the list every 10 s.
- **Filters:** All · Sending · Needs you (draft with a rule, or approving) · Completed · Failed, with counts over the loaded rows. Plus a search box that filters the loaded rows by name.
  - **No "Scheduled"** tab: B1 isn't built.
  - The filter state lives in the URL query.
- **Headline tiles** (the mock's four), only what the API supports:
  - "Sending now": count and name.
  - "Waiting for you": drafts with a rule + approving.
  - "Sent, last 7 days": the sum of sent over campaigns created in the last 7 days. Fetch pages until older than 7 days or 200 campaigns, and say "of the last 200" if capped.
  - "Duplicates": from `provider-stats` of **the most recent completed campaign** (one call), worded as such ("0 on the last completed campaign"). Not "every campaign", which would need one call per campaign.
- **Services strip:** from `GET /v1/system` (once on load and every 15 s while visible): crm, sms-service and email-service up/mode, plus queue depth (available + running across the queues), with a link to System.
- **Empty state** (the mock's secondary frame): "No campaigns yet", a New campaign button and the three example briefs.
  - Clicking one goes to `/app/new?brief=<text>`; FE4 reads it.
  - The examples are a constant, the same three as the mock.
- **Errors:** a failed load shows a `DpBanner` that says what happened and offers Retry; a 401 is handled by FE1.

### System (`/app/system`)

- **Stations,** the mock's layout. Show only numbers the API provides:
  - **web:** "you're here", plus `/v1/app` version.
  - **api:** health, mode = environment.
  - **postgres:** health and latency.
  - **worker:** health and latency (or "not reported" when absent).
  - **crm:** health and latency.
  - **sms-service / email-service:** health, mode and latency, plus the pacer state for that channel: target rate, and "PAUSED until hh:mm:ss.mmm" when paused (the mock's paused tag).
  - **Claude station:** from `/v1/app`'s `llm`. Mode `demo` → "Demo LLM (scripted); nothing leaves the machine"; `anthropic` → the model name and "the only call that leaves the machine".
  - **Twilio / Resend:** "not used: mock mode" unless that service's mode is `prod`.
- **Queue panel:** per River queue, available / running / retryable / scheduled.
- **Environment indicator:**
  - The mock's demo / UAT / prod control becomes a **read-only** indicator. The current environment comes from `/v1/app`, the others are shown dimmed, and each says how it is started (demo: `docker compose up`; UAT: the UAT compose file, T11; prod: not set up).
  - Do not offer a switch: the environment cannot change at runtime.
- **Polling:** `GET /v1/system` every **3 s while the page is visible** (`document.visibilityState`). It stops when hidden or unmounted and resumes on return. A failed poll marks the data stale (a "last checked hh:mm:ss" line) and keeps the last values.
- **Flow diagram:**
  - The mock's topology, as an inline SVG with health colours.
  - The dashed "flows" animate only while any send queue has running jobs; otherwise static.
  - Reduced motion → never animated.

### Character (D-018)

- **Microcopy** follows the mock's voice: plain, warm, precise. It says what the system did and what to do next.
- **No "Error 500":** problems are rendered from the problem document's `detail`.
- **Numbers** use `DpFlap` where the mock uses split-flap counters, with tabular numerals elsewhere.

### Acceptance

Vitest + @vue/test-utils with stubbed fetch/EventSource (FE1 helpers) and an injected clock and visibility. **Assertion-level red per row.**

| # | Behaviour |
|---|---|
| 1 | **List:** rows render name, context phrase per status (each status), pill, sent/delivered/% from totals; "Show more" uses `next`; row click routes by status (the table above). |
| 2 | **Live rows:** ≤ 3 streams opened for approving/sending rows; snapshots update per-channel progress; streams closed on unmount and when the row is filtered out. |
| 3 | **Filters and search:** counts over loaded rows; URL query round-trip; no Scheduled tab. |
| 4 | **Headline tiles:** "Sent, last 7 days" paging stops at 7 days or 200 (and says "of the last 200"); duplicates from the last completed campaign only (one call), with the right wording; no tile shows a number the API didn't give. |
| 5 | **Empty state:** shown for zero campaigns; the examples link to `/app/new?brief=…`. |
| 6 | **System stations:** every field from `/v1/system` and `/v1/app` mapped; a paused pacer shows the PAUSED tag; worker absent → "not reported"; the Claude station per LLM mode; Twilio/Resend per service mode. |
| 7 | **Polling:** 3 s while visible, stops when hidden or unmounted, resumes; a failed poll keeps the values and shows "last checked". |
| 8 | **Environment indicator:** read-only, current from `/v1/app`; no control changes anything. |
| 9 | **Errors:** a problem document renders its `detail` with Retry; no raw status text. |
| 10 | **Gates:** `make web-test`, `make web-lint`, `make web-build` green. |

**Constraints:**
- No new dependencies.
- Components from FE2b, or a new one in `ds/` if one is missing (say which).
- Light only.
- Comments explain why.

**Report:**
1. The files.
2. Red and green per row.
3. The final commands.
4. **Every mock element left out or changed, and why.**
5. Deviations.
6. Open questions.
7. Screenshots (headless Chrome) of both screens against the running stack (`make up`, sign in through `POST /v1/session` with curl and set the cookie) next to the mocks. Use `make down` afterwards. Don't touch other Docker projects on this host.
