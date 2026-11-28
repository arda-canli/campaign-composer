## Task FE4: The Compose screen, with Claude drafting live

**Goal:** the approved `app-compose.html` plus the compose frames of `app-states.html` (01–06), built on the real compose stream. The marketer:
1. writes a brief
2. watches Claude work through the routing slip
3. sees the audience counted before any copy is written
4. sees the SMS and email print as Claude writes them
5. gets a validated proposal, then refines it by chat or answers Claude's question

Every failure says what happened, what was kept and what to do next. This screen is where the example's "LLM integration" weight becomes visible, so it must show **what the backend verified**, not what the model claimed.

**Requirements:** F1, F2, F3 (entry to review), AI1 (validation and repair made visible), AI2 (the mock LLM made unmistakable), U7, A1 and A2 (the rule and consent shown), C1 and C2 (live counters), D-015, D-018.

**Context:**
- **Mocks:** `docs/design/final/app-compose.html`, and `app-states.html` frames 01 to 06. They are the spec for structure, voice and states. Their example data is replaced by real data.
- **Stream:** `composeStream(id, body, signal)` (FE1) over `POST /v1/campaigns/{id}/compose`.
  - The body is exactly one of `{brief}`, `{message}` (refine) or `{answer}` (to Claude's question).
  - Events: `run`, `step` (with `seq` after T14), `audience`, `draft` (the whole field text so far), `validation` (`ok`, `repair`, `issues`), `proposal`, `question`, `error` (`code`, `message`), `done` (`end`: `proposed` | `question` | `failed` | `canceled`).
  - Go sources: `internal/composer/events.go`, `internal/composer/run.go` (step phases, error codes), `internal/composer/runner/handler.go` (409 `composing`, 422, 503 problems).
- **Stop:** `POST /v1/campaigns/{id}/compose/cancel` (T14 row 7) → the stream ends with `done{end: "canceled"}`.
- **Other API:**
  - `POST /v1/campaigns {brief}` (the name is derived server-side)
  - `GET /v1/campaigns/{id}`
  - `GET …/funnel` and `GET …/sample` (T13)
  - `GET /v1/app` (`llm`, `customers` after T14)
- **Components** (FE2b/FE2c): `DpRoutingSlip` (follow, keyed by `seq`), `DpTape` (stream), `DpConstellation` (follow, `population` = `/v1/app` `customers`), `DpDieSet`/`DpDie` (rule chips), `DpSmsCounter`, `DpFlap`, `DpBanner`, `DpButton`, `DpField`, `DpTable`.
- `docs/plan/frontend-plan.md` §3 (Compose extras: the audience funnel, assumptions and warnings).

**Scope:**
- `web/src/views/Compose.vue` and `web/src/views/compose/*`
- `web/src/stores/compose.ts`: a reducer from events to screen state, kept pure and unit-tested
- the API additions (types for the funnel/sample if they are missing)

**Out of scope:** the review/edit screen (FE5; "Review proposal" routes there), Go code, new components unless one is missing (say which).

### Behaviour

1. **Brief** (`/app/new`, also prefilled from `?brief=`):
   - a textarea with a 1,000-character limit and counter, plus the mock's three examples
   - **Draft it** → `POST /v1/campaigns` → `router.replace('/app/c/:id/compose')` → `POST …/compose {brief}`
   - The mock's English "gloss" line is **left out**: no endpoint translates the brief, and it must not be invented.
2. **The run, live** (reducer-driven; each event updates one slice of state):
   - **Routing slip:** a row per tool call keyed by `seq`.
     - `start` → running; `done` → done with ms; `error` → error (with its summary).
     - A header "n of max 8 calls".
     - A tool error is shown on its row, not as a page error, because the loop continues.
   - **Audience:** from the `audience` events.
     - Constellation and legend: total, SMS, email, and "not in audience" = population − total.
     - **The legend shows only exact numbers.** Both / SMS-only / email-only appear only when the event carries the true overlap (`both`, coming in T15). Until then: "Reachable by channel: SMS n · Email n".
   - **Drafts:** the `draft` events feed one `DpTape` per field (`sms_body`, `email_subject`, `email_body`), with variables rendered for a sample recipient.
     - The sample is the first customer from `GET …/sample` once a rule exists. Until then, a neutral placeholder name, labelled as such ("for a sample customer").
   - **Validation:**
     - `validation{ok: false}` → the mock's quiet repair note ("Draft 1 didn't pass: SMS 171/160 for the longest name. Claude is repairing it (1 of 2)."), from the issues.
     - `ok: true` after repairs → "Repaired once" / "Repaired twice", next to the proposal.
   - **Proposal:**
     - The final proposal panel: rule chips from the normalised rule (with the description), counters from **the proposal's `worst_case` and `sms` info** (the server's numbers, not recomputed), warnings (`brief_city_not_in_rule`, tiny audience, UCS-2, multipart) in plain words.
     - Claude's `audience_summary` as Claude's message.
     - The checks list (schema valid, rule allow-listed, SMS ≤ 160 for every name with the worst value, subject ≤ 80, variables known, consent filter on), each **derived from what the proposal event carries**.
     - **Review proposal** → `/app/c/:id/review`.
   - **Audience funnel** (D-018 extra), after the proposal (a rule now exists):
     - `GET …/funnel` → the steps as a compact funnel under the constellation, with `narrowest` highlighted ("City narrows it most: 5,000 → 1,685").
     - **Chips show their "without" count** on hover and focus ("Without this: 3,456").
     - Removing a chip is **not** a save here. It opens the review screen with the chip removed (query `?drop=<index>`), where the edit is validated and saved (FE5).
   - **Sample table** (the mock's): `GET …/sample`, masked, after the proposal.
3. **Refine and answer:**
   - The chat box sends `{message}`.
   - A `question` event shows Claude's question as a Claude bubble with an answer box, which sends `{answer}`.
   - Each continuation streams like the first run, with the slip continuing.
   - The conversation column keeps this session's turns (the brief, Claude's messages, refinements).
   - A reload shows the brief and the latest saved proposal from `GET campaign` (past slips aren't replayed).
4. **Stop** (frame 01): while a run streams, a Stop button calls the cancel route.
   - `done{end: "canceled"}` → "Stopped. Your brief is kept; nothing was saved."
   - The draft stays at its previous version.
5. **Failure states** (frames 02 to 05), each with what happened, what was kept and the next action:
   - **Refusal** (`error` code for refusal, `done{failed}`): the calm cobalt "Claude declined this brief", with the stated reason (`message`), and Edit the brief. **No alarm red, no retry.**
   - **Invalid after 2 repairs:** which field, by how much, for whom (the worst-case length); the audience and the valid parts are kept. Actions: "Edit the SMS" (→ review, focused on that field) and "Ask again" (re-runs `{message: "…"}` with a prefilled request).
   - **crm unavailable:** "crm isn't answering. Claude won't write copy for people it can't count. Your brief is kept."
     - A Retry now button; watch `GET /v1/system` every 5 s while this state is shown.
     - When crm is up, **offer** Retry (highlighted). Do **not** re-run automatically: a re-run spends model tokens.
     - *(This deviates from the mock's "tries again on its own"; say so in the report.)*
   - **LLM unavailable / auth / budget** (`error` codes from `run.go`): each in words, with the next step (retry later, or check the key).
   - **409 `composing`** on start (another tab or run holds the lease): "Claude is already drafting this campaign", with a link to follow it. Since there is no attach route, offer **Stop** (cancel) or wait and reload.
   - **A stream cut without `done`** (FE1 surfaces it): "The connection dropped. The draft may still finish." Plus Reload, which reads `GET campaign`.
6. **Mock LLM** (frame 06): when `/v1/app` `llm.mode` is `demo`, the slip is titled "Mock LLM · routing slip", with a one-line note: "A scripted stand-in is drafting; the tools, the audience count and the validation are real." The shell's banner already shows. Nothing may say "Claude" where the demo LLM wrote it: Claude's bubble is labelled "Mock LLM".

### Acceptance

Vitest with scripted event streams through the FE1 stream reader stubs, an injected clock, and FE2c's scripted player where useful. **Assertion-level red per row.**

| # | Behaviour |
|---|---|
| 1 | **Reducer:** each event type updates exactly its slice; slip rows keyed by `seq` (two parallel calls of one tool stay two rows); `draft` restarts after a failed validation; the `done` end values map to the states above. Pure tests over event arrays. |
| 2 | **Brief → run:** create, route replace, stream start; examples and `?brief=` prefill; the 1,000-character limit. |
| 3 | **Live rendering:** the slip, the audience (exact legend only), the tapes per field, the repair note and "Repaired once"; Claude's text never shown as a server-verified fact. |
| 4 | **Proposal panel:** chips and description, server counters (from `worst_case`/`sms`), warnings in words, a checks list derived from the event, Review proposal routing. |
| 5 | **Funnel and sample:** fetched after the proposal; narrowest highlighted; "without" counts on chip hover/focus; chip removal routes to review with `?drop=`. |
| 6 | **Refine and answer:** `{message}` and `{answer}` bodies; the continuation streams; the question bubble. |
| 7 | **Stop:** cancel called; the canceled state shown; nothing claims a save. |
| 8 | **Failures:** refusal (cobalt, no retry), invalid after repairs (field, amount, whom; both actions), crm down (5 s health watch, an offered retry, never an automatic one), LLM errors, 409 composing, a cut stream. |
| 9 | **Mock LLM labelling:** demo mode → "Mock LLM" everywhere Claude would appear. |
| 10 | **Gates:** `make web-test`, `make web-lint`, `make web-build` green. |
| 11 | **Against the real stack:** `make up`, a whole compose with the demo LLM through the UI in headless Chrome, with screenshots: brief, mid-stream, proposal, a refine. Also force a refusal-like failure if the demo LLM can produce one; otherwise say so. `make down` afterwards. Don't touch other Docker projects. |

**Constraints:**
- No new dependencies.
- Light only.
- Microcopy in the mocks' voice.
- No number on screen that the server didn't send.
- Comments explain why.

**Report:**
1. The files.
2. Red and green per row.
3. The commands.
4. Every mock element left out or changed, and why.
5. Deviations.
6. Open questions.
7. Screenshot paths.
