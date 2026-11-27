## Task FE7: The campaign report: the run's proof

**Goal:** the approved `app-report.html`, on the real stats. It is the page a reviewer reads to check S1, S2, A2 and F5 for one campaign. Every claim on it is a server number with its source named:
- never above the cap
- every message has one final state
- no duplicates
- consent re-checked
- delivery reports verified

**Requirements:** F5, S1, S2, A2, T1, D-018, D-020.

**Context:**
- **Mock:** `docs/design/final/app-report.html`.
- **API:**
  - `GET /v1/campaigns/{id}`
  - `GET …/stats`: per channel `states`, `reasons` (with labels), `attempts`, `retries`, `retries_by_cause`, `replays`, `reports`, `timing`, `latency_ms`, `rate` with `peak_per_second`
  - `GET …/provider-stats` (`max_in_any_second`, `duplicate_recipients`, `max_per_recipient`, replays)
  - `GET …/messages?state=failed|undelivered|skipped`
  - `GET /v1/app` (`pacing`)
  - `GET …/runs` (T15: the compose runs behind this campaign)
- **Components:** FE2b/FE2c, and FE6's chart if it is reusable (move it to `views/shared/` if so, and say so).

**Scope:** `web/src/views/Report.vue`, `web/src/views/report/*`, `web/src/stores/report.ts`, the AppShell placeholder test (move it to the next placeholder, or remove it if none is left). **Out of scope:** Go code.

### The report (`/app/c/:id/report`)

- **Header:** the name; "Approved by … at …"; sending start (`timing.first_accepted`) → last delivery report (`timing.last_finished`); the status.
  - A campaign that hasn't finished → "This campaign is still sending", with a link to Live. Show partial numbers, labelled.
- **The claims strip:** each one green only when its server number proves it, otherwise amber with the number.
  - **Never above the cap:** each channel's `max_in_any_second` ≤ the cap from `/v1/app`. It names the measured busiest second, "measured at the provider, sliding 1 s window".
  - **Every message has one final state:** queued + sending + accepted = 0, and the terminal states sum to the total, per channel.
  - **N duplicates across R retries:** `duplicate_recipients` and `retries`.
  - **Consent re-checked at send:** the skipped count, with its reason.
  - **Delivery reports:** `reports.applied` verified and applied; `stale` arrived late and were ignored.
- **Headline:**
  - delivered of sent, and % per channel
  - **time to drain** per channel (`last_accepted − first_accepted`) and in total
  - **rate:** the provider's peak (`max_in_any_second`) and the average (handled ÷ drain time), labelled
  - retries with their causes
  - duplicates
- **Print run per channel** (the mock's receipt):
  - **The funnel:** queued at approval → skipped (consent) → sent to provider → failed at send (with codes) → accepted → undelivered → delivered, with the delivery rate. The bars are to scale.
  - **Failures by reason:** `reasons` with labels and counts.
  - **Retries by cause:** `retries_by_cause` + `replays`.
  - **Pacing:** time to drain, the average rate, the peak versus the limit.
  - **Latency:** `queue_to_accept` and `accept_to_delivered` p50/p95/max.
- **Rate against the limit:** the per-second chart per channel with the cap and target lines (shared with FE6), plus "Show as table".
- **Not delivered, by reason:** across channels, with the mock's explanations as plain text. A 422 is never retried; skipped messages never reached a provider.
  - Each reason links to the filtered message list in a drawer, with click-through to the inspector.
- **How this campaign was drafted** (D-018, AI verification made visible):
  - From `GET …/runs`: each compose run's kind (brief, refine or answer), end, turns, repairs, tokens (cache reads shown as such), and duration.
  - "Every proposal was validated by the backend before it was saved; N repairs were needed."
  - Empty for a campaign drafted only by hand (say so).

### Carried from the FE6 review (small, test-first)

1. **The inspector's timeline in strict time order.**
   - In the lost-acknowledgement case, the message's `accepted_at` is the provider's original acceptance, during attempt 1, before its 503. Today it is printed after the replay.
   - Sort by time. When `accepted_at` falls inside an attempt that did not answer 202, label it "accepted by the service; its answer was lost", so the receipt reads: attempt 1, accepted (answer lost), 503, attempt 2 with the same key, replayed.
2. **The `unavailable` retry cause** covers 5xx **and** unreadable answers. Label it "5xx or unreadable answer" (Live and the report), not just "5xx".

### Acceptance

Stubbed fetch, injected clock. **Assertion-level red per row.**

| # | Behaviour |
|---|---|
| 1 | **Claims:** each claim green or amber by its server number, each with its number and source; the cap claim per channel. |
| 2 | **Headline figures** from the server; drain, average and peak computed and labelled exactly as specified. |
| 3 | **Print run:** funnel arithmetic per channel equals the states; failures by reason with labels; retries by cause and replays; latency. |
| 4 | **Chart and table** with cap and target lines; bucket labelling. |
| 5 | **Not delivered by reason:** drawer list by state and code → inspector. |
| 6 | **Drafting runs** from `/runs`, including the empty case. |
| 7 | **Unfinished campaign:** the "still sending" state with partial labels and the Live link. |
| 8 | **Carried items:** timeline order and the lost-answer label (a unit test on `views/message/timeline.ts` with the real FE6 case), plus the cause label. |
| 9 | **Gates:** `make web-test`, `make web-lint`, `make web-build` green. |
| 10 | **Against the real stack:** a completed demo campaign's report, screenshots; also a campaign with `MOCK_*` faults raised (e.g. `MOCK_FAULT_429_RATE=0.05` and `MOCK_FAULT_5XX_RATE=0.05` in `.env`; see `.env.example`) so causes and replays show. `make down`. Don't touch other Docker projects. |

**Constraints:**
- No new dependencies.
- Light only.
- The mocks' voice.
- No number the server didn't send, except labelled arithmetic on server numbers.

**Report:**
1. The files.
2. Red and green per row.
3. The commands.
4. Mock elements left out or changed, and why.
5. Deviations.
6. Open questions.
7. Screenshot paths.
