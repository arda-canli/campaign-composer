## Task FE6: The live send, and the message inspector

**Goal:** the approved `app-live.html` and `app-message.html` (plus frame 07 of `app-states.html`: consent withdrawn), on the real live stream and the per-message record.
- The marketer watches the press run: tickets through the per-channel gate, every state counted, the throughput against the cap, retries and duplicates measured.
- They can open any message to see its whole receipt: every attempt with the same key, the delivery report, the consent outcome.

**Requirements:** F4, F5, S1, S2, A2, T1, D-018, D-020.

**Context:**
- **Mocks:** `docs/design/final/app-live.html`, `app-message.html`, and `app-states.html` frame 07.
- **API:**
  - `GET /v1/campaigns/{id}`
  - `GET …/live` (SSE `Snapshot`: `counts` per channel and state, `totals`, `pacing` per channel (T14), status and times)
  - `GET …/stats` (T13 + T16: `rate` series with `peak_per_second`, `retries`, `retries_by_cause`, `replays`, `reports`, `timing`, `reasons`)
  - `GET …/provider-stats` (`duplicate_recipients`, `max_per_recipient`, `max_in_any_second`, replays)
  - `GET …/messages?channel=&state=&limit=&before=` and `GET …/messages/{mid}` (`rendered`, `events`, `idempotency_key`, and `attempt_log` from T16: the attempt array. `attempts` stays the integer counter)
  - `GET /v1/app` (`pacing`), `GET /v1/system` (services strip)
- **Components:** `DpConveyor` (follow: `total`, `sent`, `paused`/`pauseText`, `done`), `DpFlap`, `DpTally`, `DpCircledZero`, `DpDrawer`, `DpTable`, `DpStatusPill`, `DpPhone`/`DpMail` (the rendered message), `DpBanner`.

**Scope:**
- `web/src/views/{Live,Message}.vue`, `web/src/views/live/*`, `web/src/views/message/*`
- `web/src/stores/live.ts`
- API types and functions for the T16 additions (`attempt_log`, `retries_by_cause`, `replays`, `reports`, `timing`, `pending_question`)

**Out of scope:**
- the report (FE7)
- Pause and Cancel of a sending campaign: not in the backend, so left out and listed
- Go code

### Live (`/app/c/:id/live`)

- **Data flow:**
  - One `liveStream` for snapshots.
  - `GET …/stats` every 3 s and `GET …/provider-stats` every 5 s, **only while the campaign is approving or sending and the page is visible**.
  - One final read of each when the status becomes `completed` or `failed`.
  - Stop all of it on unmount.
- **Header:** the name, "Approved by <approved_by> at <approved_at> · N messages queued", the status pill; "Open report" once completed. The services strip (as on Campaigns).
- **Tallies** (each from server numbers):
  - **Sent to providers:** accepted + delivered + undelivered, of the total. Skipped and failed are named beside it ("3 skipped · consent withdrawn").
  - **Delivered:** delivered, and % of sent.
  - **Retries (S2):** `retries` and its causes from `retries_by_cause` ("1 × 429 · 42 × 5xx · 6 × timeout"), plus replays.
  - **Duplicates (S2):** `duplicate_recipients` summed over the channels, measured at the provider, with `DpCircledZero` when 0. If either channel's stats are null, say which channel is not reported.
- **The press:**
  - One `DpConveyor` per enabled channel: `total` = that channel's messages; `sent` = its accepted + delivered + undelivered + failed + skipped (handled); `paused` from `snapshot.pacing[channel].paused`, with "PAUSED · until hh:mm:ss.mmm"; `done` when the channel has nothing queued, sending or accepted.
  - Under each: "N / M handled", and "R delivered".
  - **A ticket click** opens a `DpDrawer` listing that channel's messages in the ticket's state (`GET …/messages?channel&state&limit=20`, paged): masked recipient, state, attempts, error label. A row opens the inspector.
- **Every message, by state:** per channel, the seven states, with the flow line "queued → sending → accepted → one final state".
- **Throughput:**
  - From `stats.rate`: a per-second bar chart per channel, the **cap line from `/v1/app` pacing** (100/s), and the target line (90/s).
  - Beside it: "Busiest second at the provider: N/s" from `max_in_any_second`.
  - "Show as table" toggles an accessible table of the same series.
  - `bucket_seconds > 1` is labelled.
- **Event log** (newest first; filters All / SMS / Email / Problems):
  - Built **only from observed changes**: status transitions (with their times), a channel's pacing turning paused or resumed (snapshot diffs), and increases in `retries_by_cause` between stats reads ("+2 retries · 503").
  - Each entry carries the time it was observed.
  - No invented per-message events.
- **Failure:** status `failed` shows `failure_reason` in words, with what happened to the queued messages (they failed, nothing more was sent).

### Message inspector (`/app/c/:id/m/:mid`, also inside the drawer)

- **Header:** the message id as `#…` short form, channel, recipient (first name + masked address), state.
- **Timeline** (in time order), from the record:
  - queued (`queued_at`)
  - each attempt from `attempt_log[]` (`attempt`, `outcome`, `http_status`, `error_code`, `label`, `started_at`, `duration_ms`): outcome label, HTTP status, duration, "same Idempotency-Key", "replayed: the service had already accepted this key" when `replayed`
  - accepted (`accepted_at`, `provider_message_id`)
  - delivery reports from `events[]` (status, outcome `applied`/`stale`, "signature verified": every stored event was verified, which is how it got stored)
  - finished
  - For a skipped message: "skipped before any send: consent withdrawn" (frame 07).
- **The rendered message:** `DpPhone` or `DpMail` from `rendered`, with the server's length info if present.
- **The key:** "Idempotency-Key = message id = uuid5(campaign · recipient · channel)", the value shown, plus a line on what it guarantees.
- **Backoff explanation:** the mock's backoff and jitter explanation **without numbers** unless the API gives them. The worker's policy isn't served; say "retries wait an exponentially growing, jittered delay".
- **Not found:** "This message isn't in this campaign".

### Acceptance

Stubbed fetch/EventSource, injected clock and visibility; no real timers. **Assertion-level red per row.**

| # | Behaviour |
|---|---|
| 1 | **Data flow:** one stream; stats and provider polling only while active and visible; final reads at completion; everything stopped on unmount. |
| 2 | **Tallies:** each figure from the server; causes and replays; duplicates with the circled zero; a null channel named. |
| 3 | **Conveyors:** `total`/`sent`/`paused`/`done` mapping per channel; the pause text from `pacing`; a ticket click → drawer list by state → inspector. |
| 4 | **By state:** the seven states per channel. |
| 5 | **Throughput:** bars from the series, the cap and target lines from `/v1/app`, the provider's busiest second, the table toggle, bucket labelling. |
| 6 | **Event log:** entries only from observed transitions, pauses and resumes, and retry deltas; filters. |
| 7 | **Failed campaign:** the reason in words. |
| 8 | **Inspector:** timeline order; attempts with labels and the replay line; reports; skipped (frame 07); rendered message; key section; 404. |
| 9 | **Gates:** `make web-test`, `make web-lint`, `make web-build` green. |
| 10 | **Against the real stack:** `make up`; compose → approve → watch Live to completion (with the mock's faults on, so retries and maybe a 429 show); open a retried message and a replayed one if any. Screenshots. `make down`. Don't touch other Docker projects. |

**Constraints:**
- No new dependencies; the chart is SVG.
- Light only.
- The mocks' voice.
- No number the server didn't send, except labelled ratios of server numbers (delivered %).
- Comments explain why.

**Report:**
1. The files.
2. Red and green per row.
3. The commands.
4. Every mock element left out or changed, and why.
5. Deviations.
6. Open questions.
7. Screenshot paths.
