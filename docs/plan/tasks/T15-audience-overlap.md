## Task T15: The true channel overlap (`both`) end to end, plus Claude's last proposal and the run records as read routes

**Goal:** the audience legend's Both / SMS only / Email only / No consent must be **exact**.
- The browser derived "both" as `max(0, sms + email − total)`. That is only a lower bound, because the CRM's `total` includes people with neither consent.
- The CRM counts the real overlap in the query it already runs, and every layer carries it to the UI.

**Requirements:** F1, A2 (consent per channel shown truthfully), D-018 (insight that is correct).

**Context:**
- **CRM side:**
  - `internal/crm/store/store.go` `countQuery` (the `audience` CTE already has `sms` and `email` booleans per row)
  - `internal/crm/contract` (`Count`), `internal/crm/api`, `internal/crmclient`
- **Campaign side:**
  - `internal/campaign/domain` (`Audience`, stored as jsonb in `campaigns.audience`)
  - `internal/composer` (`AudienceEvent`, `CountView`, the `count_audience` tool result Claude sees)
  - `internal/campaign/api` (the audience in views, `check`, funnel steps)
- **Web side:** `web/src/api/types.ts`, `web/src/motion/constellation.ts` (`audienceDots`), `web/src/components/ds/DpConstellation.vue`

**Scope:** the packages above, plus `internal/campaign/store` and `internal/campaign/api` for the two read routes. **Out of scope:** screens, migrations (`audience` is jsonb), the prompt or the tool schemas (the tool *result* may gain the field; the tool definitions don't change).

### Changes

1. **CRM count:**
   - Add `count(*) FILTER (WHERE sms AND email)` as **`both`**.
   - `contract.Count.Both` (`json:"both"`) through the CRM API and `crmclient`.
   - Contract tests and the parity tests updated.
2. **`domain.Audience.Both *int`** (`json:"both,omitempty"` or null; pick what the shapes convention says).
   - **Nullable:** audiences stored before this change have no `both` and must read as unknown, not 0.
   - Written wherever an audience is stored: compose finish, PATCH or check of a rule, approval's fresh count.
3. **Composer:**
   - `AudienceEvent.Both` and `CountView.Both`.
   - The `count_audience` **tool result** Claude receives may include `both`. Check that the golden tool-result tests and `CheckInvariants` don't break; tool definitions and the prompt stay byte-identical (the prompt golden test must not change).
4. **Funnel steps** (T13): `both` per step where it was counted (null for step 0).
5. **Web:**
   - Types.
   - `audienceDots(…, both?)`: with `both` the legend values are exact (`smsOnly = sms − both`, `emailOnly = email − both`, `noConsent = total − sms − email + both`).
   - **Without `both`:** the legend reports only total / SMS / email / out of the audience, and **no derived bound is shown as a count**.
   - `DpConstellation` takes `both`; the dot split uses it when present.
   - FE2c's tests are updated for the exact path, and a test pins that no bound is displayed without `both`.

6. **`GET /v1/campaigns/{id}/proposal`:** `{"proposal": {name, rule, rule_description, sms_body, email_subject, email_body} | null}`, from `composer_conversations.last_proposal` (the copy Claude last saw).
   - Null when Claude has proposed nothing yet.
   - The review screen uses it for "Reset to Claude's draft" and for its "what changed" diff (D-018). Without it, both would depend on the browser remembering the compose session.
7. **`GET /v1/campaigns/{id}/runs`:** the compose run records, newest first (at most 30, the per-campaign cap).
   - Each: `{kind, end, failure_code, turns, repairs, tokens: {input, output, cache_read, cache_write}, started_at, finished_at, user}`.
   - This makes "how AI output is verified" visible per campaign: repairs, failures, cache reads.
   - **Never** a prompt, a model text or a brief.
   - Both new routes sit behind the session, in `routes()`, and are covered by the cmd/app route walk.

### Acceptance

Assertion-level red per row; real Postgres for the CRM query.

| # | Behaviour |
|---|---|
| 1 | **CRM:** a seeded set with every consent combination (both, SMS-only, email-only, neither) gives exact `total`/`sms`/`email`/`both` (`both ≠ sms + email − total` in the fixture, so the bound is shown to be wrong). |
| 2 | **Through the stack:** `crmclient` → composer `audience` event → stored `Audience` → `GET` campaign → funnel steps all carry the same `both`; an old stored audience without it reads as null. |
| 3 | **Composer:** the prompt and tool definition goldens are unchanged; the tool result includes `both`; `CheckInvariants` holds. |
| 4 | **Web:** exact legend with `both`; no Both/SMS-only/Email-only/No-consent counts without it; dot split proportional to the exact categories. |
| 5 | **Proposal route:** null before any proposal; after a compose run it equals what Claude proposed, and **stays** equal after the marketer PATCHes the draft. 404 for an unknown campaign. |
| 6 | **Runs route:** records in order with every field; a failed run carries its `failure_code`; there is no text field that could hold model or brief text (assert the key set). |
| 7 | **Gates:** full Go suite with `-race`, lint 0, `make web-test`, `make web-lint`; `make smoke` once at the end (`make down` after; don't touch other Docker projects). |

**Report:**
1. The files.
2. Red and green per row.
3. The commands.
4. Deviations.
5. Open questions.
