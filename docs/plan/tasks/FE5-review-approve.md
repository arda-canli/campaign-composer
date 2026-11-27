## Task FE5: Review and edit, then sign off

**Goal:** the approved `app-review.html` and `app-approve.html`, on the real draft API.
- The marketer previews each message as real recipients will get it, edits it with **the server's** live counters (`POST …/check`, debounced), saves (`PATCH`, versioned), and signs off (`POST …/approve`).
- Every number is the server's.
- Nothing is queued until the signature.

**Requirements:** F3, C1, C2, A1, A2 (the consent explanation), S1 (the pacing estimate), F4 (approval starts the send), D-017 (the approver is the signed-in user), D-018.

**Context:**
- **Mocks:** `docs/design/final/app-review.html`, `app-approve.html`; edge frame 04 of `app-states.html` ("Edit the SMS" lands here with the counter on the worst case).
- **API:**
  - `GET /v1/campaigns/{id}`
  - `PATCH /v1/campaigns/{id}` and `POST …/check` with body `{version?, name?, rule?, sms_body?, email_subject?, email_body?}` (`internal/campaign/api/draft.go`: `checkView` gives `ok`, `issues`, `warnings`, `audience`, `rule_description`, `worst_case`, `sms`)
  - `POST …/approve {version}` (`approve.go`: 202; 409 `composing`/`conflict`; 422 with the approval problems)
  - `GET …/sample` (preview recipients), `GET …/proposal` (Claude's last proposal, from T15), `GET /v1/app` (`pacing`)
  - Problems: `internal/campaign/api/problems.go`
- **Variables:** `content.DefaultVars()` allows **`{{first_name}}` only**. The mock's `{{city}}` insert button is left out. An unknown variable is flagged by the server's check (C2).
- **Components:** `DpField`, `DpSmsCounter` (instant feedback while typing, **always overridden by the server's check result** once it arrives), `DpPhone`, `DpMail`, `DpDieSet` (rule chips, remove → check → save), `DpSignature`, `DpStamp`, `DpFlap`, `DpBanner`, `DpButton`.
- FE4 routes here with `?drop=<index>` (remove that rule condition) and `?focus=sms_body` (frame 04).

**Scope:** `web/src/views/{Review,Approve}.vue`, `web/src/views/review/*`, `web/src/views/approve/*`, `web/src/stores/draft.ts`, API additions. **Out of scope:** the extra items B1 (schedule) and B2 (A/B variants), which are left out of both screens; Go code.

### Review and edit (`/app/c/:id/review`)

- **Preview as:** a chooser of up to 5 sample recipients (`GET …/sample`; first name + last initial).
  - The phone and inbox previews render the **current** copy for the chosen person.
  - The worst case is stated from the server: "The longest first name in this audience has N letters; limits are checked against it." The API gives the length, not the person; don't name anyone.
- **Editors:** the SMS text, the email subject and the email body (name editable in the header).
  - Each edit runs `POST …/check` debounced (300 ms, latest wins, earlier requests aborted).
  - Counters per field from `check`: for the sample recipient, and the **worst case** from `worst_case`, plus encoding, the non-GSM characters, parts, and **segments to send ≈ parts × SMS reach** (D-018; labelled as an estimate, because shorter names may need fewer parts).
  - `issues` are shown on their field with the server's message. `warnings` are shown as quiet notes.
- **Rule:** chips from the current rule with "remove" → `check` with the rule minus that condition → shows the new audience and counts → **Save** commits it with `PATCH`. A `?drop=` arrival starts in that pending state.
- **Save:** `PATCH` with `version`.
  - 409 `conflict` (someone saved first) → "This draft changed since you opened it", with Reload (keep your text visible to copy).
  - 409 `composing` → "Claude is drafting this campaign right now"; editing is disabled until the lease ends (poll `GET` every 3 s while composing).
  - Saving is explicit; autosave is out.
- **What changed** (D-018): when `GET …/proposal` returns Claude's proposal, show a per-field diff (word level, with insertions and deletions marked accessibly) against the current text.
  - "Reset to Claude's draft" restores that text into the editor; it is saved only when the marketer saves.
- **Consent note:** for a sample recipient without email (or SMS) consent, the mock's explanation: "X has not agreed to email, so they get the SMS only…".
- **Checks bar:** from the latest `check`: SMS ≤ 160 for every name (worst), subject ≤ 80 (worst), variables known, consent filter on, all checks pass.
  - **Continue to approval** is enabled only when the latest check is `ok` **and** saved (no unsaved edits).

### Approve (`/app/c/:id/approve`)

- **The sign-off sheet** from `GET campaign` (+ the last `check`):
  - audience (count and rule description)
  - SMS and email recipients
  - worst cases
  - variables
  - the consent re-check promise
  - **pacing:** per channel, recipients ÷ the target rate from `/v1/app` `pacing` ("≈ 13 s at 90/s, capped at 100/s"). Labelled an estimate: 429 pauses add time.
  - delivery (an idempotency key per recipient and channel)
  - mode (demo: providers mocked)
- **Signature:** `DpSignature`: draw on the line, or press "Sign and approve" to sign as the signed-in user's display name.
  - Then `POST …/approve {version}`.
  - On 202: `DpStamp` plays "Approved <name> · <time>"; the press starts (the mock's two meters fed by **the live stream** of this campaign, not simulated); then "Opening live send in 3 s" with Stay here / Go to live send.
  - Reduced motion: no countdown animation, and the button is focused.
- **Problems:**
  - 422 (the approval problems: copy invalid, audience empty, …) → "The copy has a problem", listing each, with Back to review.
  - 409 `composing` / `conflict` → in words, with Reload.
  - A failure after 202 (the campaign `failed` while materialising) is shown on Live.
- **Already approved** (status ≠ draft) → redirect to live/report by status.

### Acceptance

Vitest with stubbed fetch/EventSource and an injected clock. **Assertion-level red per row.**

| # | Behaviour |
|---|---|
| 1 | **Check loop:** debounce, latest-wins, abort of earlier requests; server counters replace local ones; issues placed on their fields; warnings as notes. |
| 2 | **Preview:** sample recipients; rendering for the chosen one; worst-case wording with no name. |
| 3 | **Counters:** worst case, encoding and non-GSM characters, parts, segments-to-send estimate (labelled). |
| 4 | **Rule chips:** remove → check → new audience → save; `?drop=` arrival; undo before save. |
| 5 | **Save:** PATCH with version; 409 conflict keeps the text; 409 composing disables editing and polls; unsaved-changes guard on navigation. |
| 6 | **Diff and reset:** a word diff against the proposal; reset restores without saving; no diff UI when the proposal is null. |
| 7 | **Continue gate:** enabled only when ok and saved. |
| 8 | **Approve sheet:** every value from the API; the pacing estimate from `/v1/app`; the mode line. |
| 9 | **Sign and approve:** the request carries the version; the stamp shows the server's approver and time; the meters follow the live stream (stub snapshots); the countdown; reduced motion. |
| 10 | **Approve problems:** 422 list → back to review; 409s in words; a non-draft redirect. |
| 11 | **Gates:** `make web-test`, `make web-lint`, `make web-build` green. |
| 12 | **Against the real stack:** `make up`; compose with the demo LLM (through the API or the FE4 screen if merged); review, edit the SMS past 160 (see the error), fix, save, sign and approve; the live meters move. Screenshots. `make down`. Don't touch other Docker projects. |

**Constraints:**
- No new dependencies.
- Light only.
- The mocks' voice.
- No number the server didn't send, except clearly labelled estimates computed from server numbers (segments, pacing time).
- Comments explain why.

**Report:**
1. The files.
2. Red and green per row.
3. The commands.
4. Every mock element left out or changed, and why.
5. Deviations.
6. Open questions.
7. Screenshot paths.
