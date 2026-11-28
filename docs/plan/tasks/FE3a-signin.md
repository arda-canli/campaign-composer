## Task FE3a: The sign-in screen

**Goal:** the approved `app-signin.html` as `/signin`, replacing the placeholder `web/src/views/SignIn.vue`. The user approved the mock on 2026-11-28 and will restyle it later, so build it faithfully but simply.

**Requirements:** D-017 (demo login), D-018, D-019, U10, TE1.

**Context:**
- **The mock:** `docs/design/final/app-signin.html`: a story panel on the left, a form card on the right, and the three state banners. The mock's "States" block is a showcase; in the app each banner appears only in its state.
- **The store:** `web/src/stores/session.ts` (`signIn` throws an `ApiError` with `code` `invalid_credentials` / `too_many_attempts`; `whoami`; `clear`).
- **Redirects:**
  - `web/src/router.ts` guard: a signed-out visit to `/app/...` goes to `signin` with `next`.
  - `web/src/auth/redirect.ts`: a 401 mid-session goes to `signin` with `next`.
- **The API:** `POST /v1/session` returns 200 with the session, 401 `invalid_credentials`, or 429 `too_many_attempts` with `Retry-After` in seconds. Sessions last 12 h (`internal/auth`).
- **Components:** the FE2 set (`DpBanner` etc.), plus `system.css` classes as in the mock.

**Scope:** `web/src/views/SignIn.vue` (+ `web/src/views/signin/*` if needed); `web/src/auth/redirect.ts` (add a reason marker); the API client only if `Retry-After` isn't exposed on `ApiError` yet; tests. **Out of scope:** Go code, other screens, the README.

### Behaviour

- **Layout:** as the mock (two columns, one column under 860 px).
  - The DEMO environment tag comes from `/v1/app` if the app store already has it; otherwise leave it out.
  - Light only.
  - No prefilled password. The username starts empty.
- **Submit:**
  - The button is disabled while a request is in flight; Enter submits.
  - On success, navigate to `next`, else `/app`.
- **`next` must be a same-app path:** it starts with `/`, does not start with `//` or `/\`, has no scheme, and does not point to `/signin`. Anything else → `/app`. **No open redirect.** It's a pure function with a table test.
- **Error states:**
  - **401 `invalid_credentials`** → the "That didn't match" banner (`role="alert"`). Focus moves to the password field, which is cleared.
  - **429 `too_many_attempts`** → the "Too many attempts" banner with a live countdown from `Retry-After`. The button stays disabled until it reaches 0, then the banner goes. Use the injected/fake timers pattern the other views use.
  - **Network or 5xx** → a neutral error banner ("Could not reach the server. Try again."). Don't claim the credentials were wrong.
- **"Your session ended":** shown only when `redirect.ts` sent the visitor after a 401 mid-session. Add `reason=expired` to the query there. A first visit via the guard shows no banner.
- **Already signed in:** a visit to `/signin` with a live session (the store says `in`, or `whoami` answers) goes straight to `next` or `/app`.
- **Accessibility:**
  - labels tied to their inputs
  - `autocomplete` username/current-password
  - error banners announced
  - the story panel's text real and in reading order

### Acceptance

Vitest with stubbed fetch and fake timers. **Assertion-level red per row.**

| # | Behaviour |
|---|---|
| 1 | Success → `next` (or `/app`); the store is `in`. |
| 2 | The `next` sanitiser table: `/app/c/1` ok; `//evil.com`, `/\evil`, `https://x`, `javascript:…`, `/signin?next=…`, empty → `/app`. |
| 3 | 401 → the banner, focus on the password, the field cleared, no navigation. |
| 4 | 429 with `Retry-After: 42` → the countdown 42→0 on fake timers; the button disabled until 0; the banner is gone after. |
| 5 | Network failure → the neutral banner, not "didn't match". |
| 6 | `reason=expired` → the session-ended banner; none without it; `redirect.ts` adds it on a mid-session 401 (its own test). |
| 7 | Already signed in → redirected away from `/signin`. |
| 8 | Double submit → one request. |
| 9 | **Gates:** `make web-test`, `make web-lint`, `make web-build` exit 0 (print `exit $?`). |
| 10 | **Real stack:** `make up`; sign in through the browser (headless Chrome screenshot at 1440 and 400 px, plus the 401 state); `make down`. First check the `campaign-composer` project's `working_dir` label, so you don't recreate someone else's stack. |

**Constraints:**
- No new dependencies.
- Comments explain why.
- Never touch the `supabase_*` containers.
- Never print or log a password. The demo password is in `.env` (`DEMO_PASSWORD`); read it from the env, never into the report.

**Report:**
1. The files.
2. Red and green per row.
3. The commands with exit codes.
4. Mock elements changed, and why.
5. Deviations.
6. Open questions.
7. Screenshot paths.
