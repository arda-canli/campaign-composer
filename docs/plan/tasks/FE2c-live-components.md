## Task FE2c: Stream-driven components that follow real data and never simulate it

**Goal:** the four components of the approved design that move with the run: the routing slip, the receipt tape, the ticket conveyor and the audience constellation.
- In the mocks they play **scripted timelines**. In the app they must be driven by **real events**: compose SSE events and live snapshots.
- What they show must never run ahead of what the server has said.
- Each keeps a `replay` mode (the mock's timed animation), for the landing and the gallery.

**Requirements:** F1 (audience), F2 (streamed copy), F5 (live status), S1 (the conveyor shows the paced rate as measured), D-014, D-018.

**Context:**
- **The motion modules:** `web/src/motion/{slip,tape,conveyor,constellation}.ts` (FE2a) and FE2b's components in `web/src/components/ds/` (conventions, test helpers).
- **The approved mocks:** `app-compose.html` (slip, constellation, tape), `app-live.html` (conveyors, tallies), `gallery.html`.
- **Event shapes:**
  - `web/src/api/types.ts` (FE1): the compose events (`step`, `audience`, `draft`, `validation`, `proposal`, `question`, `error`, `done`) and the live `Snapshot`.
  - The Go sources: `internal/composer/events.go`, `internal/composer/run.go` (step phases), `internal/campaign/live/hub.go`.
  - **`draft.text` is the whole value so far, not a delta;** a repair can restart a field.

**Scope:**
- `web/src/motion/{slip,tape,conveyor,constellation}.ts`: add the follow modes; the replay paths stay exactly as ported.
- `web/src/components/ds/{DpRoutingSlip,DpTape,DpConveyor,DpConstellation}.vue`
- the gallery route (add them)

**Out of scope:** screens, stores, the API client.

### Follow modes

**1. Routing slip, `follow`**
- `DpRoutingSlip` takes `steps: SlipRow[]`, a reactive list the compose store builds from `step` events: `{key, tool, label (the event's summary), state: 'pending' | 'running' | 'done' | 'error', ms?}`.
- A row animates **when its state changes** (running → the mock's in-progress look; done → the stamp-in with `ms`).
- New rows append with the mock's entry motion.
- **No row ever shows `done` before its `done` event arrived.**
- The existing timed `slip()` stays for replay.

**2. Receipt tape, `stream`**
- `DpTape` takes `text`, the whole value so far.
- When `text` extends the shown text, the new suffix prints at the tape's pace, **at most ~1.5 s behind the stream**: if it falls further behind, it prints faster.
- If `text` is **not** an extension (a repair restarted the field), the tape tears off (the mock's cut style) and prints the new text from the start.
- `final` set → finish printing within 300 ms.
- Variables (`{{first_name}}`) render as `DpVar` tokens with a sample value; a partial `{{first_na` at the end is shown as plain text until it closes.
- Reduced motion → the text appears as it arrives, without the print effect.

**3. Ticket conveyor, `follow`**
- `DpConveyor` takes `total` and `sent` (accepted + delivered + undelivered + failed + skipped for this channel, from snapshots), `paused` (boolean, plus an optional `pauseText`) and `done`.
- Snapshots arrive every 250 ms to 2 s, so between them the belt **interpolates**: the displayed count moves toward the latest `sent` at the rate observed between the last two snapshots, capped so it **never exceeds the latest real `sent`**.
- `paused` → the jam look and the text; the belt stops.
- `done` → finish.
- The ticket pool stays bounded as in FE2a (≤ 64 nodes).
- Ticket click gives `{ticket number range, state}` for the inspector link.
- **A test proves the displayed count is ≤ the real one at every frame,** under bursty and stalled snapshot sequences.

**4. Audience constellation, `follow`**
- `DpConstellation` takes `total`, `sms` and `email` (from `audience` events and the campaign's audience), plus `seed`.
- Changes re-light the dots with the mock's transition.
- A count that drops (a chip removed) dims dots; one that rises lights them.
- The dot count is capped as in the mock (it represents, not enumerates); the legend shows the real numbers via `DpFlap`.

### Small fix carried from FE2b

`DpSmsCounter` keeps the gallery's zero-padded look ("013"), but its screen-reader text must be the plain number ("13 characters"), not the padded digits. Test it.

### Acceptance

Injected frame clock; no real timers. **Assertion-level red per row.**

| # | Behaviour |
|---|---|
| 1 | **Slip:** rows appear and change state only on the given state changes; `done` shows `ms`; an `error` row has the error style; replay mode unchanged (FE2a's differential tests still pass). |
| 2 | **Tape:** suffix printing within the lag bound under a fast stream (assert the max lag over a scripted delta sequence); a non-prefix change → tear and reprint; `final` → done ≤ 300 ms; a partial variable at the end stays plain until closed; reduced motion. |
| 3 | **Conveyor:** displayed ≤ real at every frame across bursty, stalled and decreasing-interval snapshot sequences; interpolation reaches the real value; pause and resume visuals; `done` → finish; pool ≤ 64; ticket click info. |
| 4 | **Constellation:** lit stats follow `sms`/`email` changes (up and down); the legend values exact; same seed → same layout. |
| 5 | **Lifecycle:** unmount mid-animation in each component → no callbacks after unmount, no errors. |
| 6 | **Gallery:** each component in follow mode, with a scripted event player (dev only). |
| 7 | **Gates:** `make web-test`, `make web-lint` green; FE2a's differential tests untouched and green. |

**Constraints:**
- No new dependencies.
- Replay behaviour byte-for-byte as ported: change only by adding follow paths.
- Comments explain why.

**Report:**
1. The files.
2. Red and green per row.
3. The final commands.
4. Deviations.
5. Open questions.
