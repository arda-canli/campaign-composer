# Final mockups: brief

Gate A, round 2. On 2026-11-25 the user chose:
- **C "Daylight Signal" for the look:** palette, type, light, depth, frosted glass.
- **A "Work Order" for animation and visualisation:** die-cut chips, split-flap counters, receipt-tape printing, the routing slip, the rubber stamp, ticket conveyors, the circled zero.
- **The whole app, end to end,** not just a landing page, covering every functional requirement of the case. It must be creative, even revolutionary, in its animations and flows.

Light only (rules U10). No dark theme and no theme toggle.

Source mocks to study before building: `docs/design/mocks/c-daylight-signal.html` (look) and `docs/design/mocks/a-work-order.html` (motion and visualisation). The requirement IDs below are from `rules.md` §1.

---

## 1. The combined language: "Daylight Press"

| From C (keep) | From A (bring in, restyled for daylight) |
|---|---|
| Mist/sky ground, ink `#0F2530`, Signal orange `#F25A1D`, Cobalt `#2A5BD7`, Alarm `#D0213C`, Leaf `#1E9E5A`, slate neutrals | **Die-cut chips:** rule chips punch out of dashed cut-outs with a small overshoot |
| Bricolage Grotesque (condensed) display, Instrument Serif italic for *the marketer's own words*, Instrument Sans body, IBM Plex Mono data | **Split-flap counters** for every number that changes: audience count, character counts, sent counts, clocks |
| Frosted-glass panels only where they carry UI; soft long shadows; haze; parallax depth; grain at 5% | **Receipt tape:** generated copy prints line by line, with a torn edge and a cut line |
| The spatial point field: customers as points on a daylight plane | **Routing slip:** Claude's tool calls as punched rows that stamp "done" |
| Calm, legible app screens | **Rubber stamp** for the human approval (Signal ink, multiply blend, slight rotation, ink texture) |
| | **Ticket conveyor:** each send is a ticket that feeds through a slot and jams at a 429 with a "PAUSED · Retry-After 1s" tag |
| | **Circled zero** around "Duplicates 0" |
| | Mechanical, honest motion: `steps()`, hard cuts and small overshoots for system actions |

**Motion rule.** *System actions are mechanical* (punch, flap, print, feed, jam). *Human actions are smooth* (signature, stamp landing, drag). This contrast is the design's idea of who is in control: the machine drafts and sends, a person decides. Respect `prefers-reduced-motion`: every animation has a static final state.

**Borders.** No thick black brutalist borders. Use 1–1.5 px ink hairlines, frosted fills and the soft C shadow. A's chunkiness comes back through motion and visualisation, not stroke weight.

---

## 2. The product, end to end

The marketer writes what they want; Claude proposes; a human decides; the system sends reliably and shows it.

Every screen lives in one app shell:
- A left rail: Campaigns, New campaign, System.
- A top bar with the environment badge **DEMO · providers mocked · nothing reaches a real person** (F6), the LLM badge (`claude-opus-5-5`, or **mock LLM** when there's no key, D-010), and the user (Elif K.).

### Screens and flows

| # | Screen | Requirements | Must show |
|---|---|---|---|
| 0 | **Landing** (`landing.html`) | | The scroll story in the combined language. Brief → audience (the point field gathers 1,284 points; chips punch out; split-flap count) → copy (tape prints into frosted 3D panels) → approve (signature + stamp) → send (the point stream passes the rate gate *and* the ticket conveyor; the 429 jam; the circled zero). Then guarantees, then "Open the app". |
| 1 | **Campaigns** (app home) | F5, T1 | Campaign list with status pills (draft, approving, sending, completed, failed), mini progress per channel, sent / delivered / duplicates. One campaign live right now, animating. A clear "New campaign" action. A designed empty state too, shown as a secondary frame. |
| 2 | **Compose**: brief and conversation | F1, F2, AI1, U7 | A big brief input (serif italic, the marketer's voice) with three example briefs as starters. On "Draft it", Claude's **routing slip** fills live: schema read → count 1,284 → sample 5 → propose, with timings. The proposal streams into the workspace: audience first, then the SMS and email **printing as tape**. A refine box ("Make the SMS shorter") and the conversation history. |
| 3 | **Audience** (in the compose workspace) | F1, A1, A2 | The **live audience constellation**: 5,000 points, 1,284 lit, split by channel consent (SMS orange, email cobalt, both). **Removable die-cut rule chips:** removing or adding one re-counts with split-flaps and the constellation re-filters. The consent chip is system-added and can't be removed. A sample table with masked PII. "Rule checked: allow-listed fields, compiled to parameterised SQL" with an expandable read-only view of the rule JSON. Show what an invalid rule from Claude looks like (e.g. city "Istanbull" normalised to the suggestion İstanbul). |
| 4 | **Review and edit** | F3, C1, C2 | A phone-frame SMS preview and an email-client preview, each in a frosted 3D panel. A **Preview as** switcher (Elif / Mert / Gülşahnur, the longest name) that re-renders and re-counts. Editable copy with **variable chips** (`{{first_name}}`); typing `{{last_name}}` flags `unknown variable` live. Split-flap counters `116 / 160` and `48 / 80`, plus the **worst-case length** for the longest name in the audience, and encoding (GSM-7 vs UCS-2, parts). **A real live counter in JS** (count runes; detect non-GSM characters ç ğ ı İ ş Ş; parts 160/153 or 70/67). Validation summary bar. Optional, marked "extra": an **A/B variant** tab (B2). |
| 5 | **Approve** | F3, F4, S1, A2, F6 | A sign-off sheet: audience, per-channel counts, limits, variables, consent re-check at send, the pacing estimate ("SMS 1,102 at 100/s ≈ 11 s"), and the mock-mode notice. Approval is a **signature drawn smoothly**, then the **stamp slams**: "APPROVED · Elif K. · 14:02". Optional, marked "extra": **Send now / Schedule** (B1). After approval the page hands off to Live with a transition, the "press starts". |
| 6 | **Live send** | F4, F5, S1, S2, A2, T1 | Per-channel **ticket conveyors** through a **rate gate** at 100/s, with the particle stream behind (C). Split-flap counters per state: queued → sending → accepted → delivered / undelivered / failed / skipped (consent withdrawn). Throughput line flat at the 100/s limit with the 429 dip. Retries counter. **Duplicates 0** circled. Event log (newest first) with filters. Service health pills. The 429 jam moment plays in real time. "Pause" and "Cancel" controls are shown, but disabled with the tooltip "later". Clicking a ticket opens the inspector. |
| 7 | **Message inspector** (drawer or page) | S2, T1 | One message's timeline, rendered as a **receipt**: queued 14:02:07.120 → sending (attempt 1) → 503 → retry in 0.8 s (backoff + jitter) → sending (attempt 2, *same Idempotency-Key*) → 202 accepted (provider id `sms_01JD…`, replayed: false) → delivered (callback `evt_…`, signature verified, applied once). Also the masked recipient, the rendered text, the idempotency key `uuid5(campaign·recipient·channel)`, and the consent check at send time. |
| 8 | **Report** (campaign complete) | F5, S2 | The final "print run" receipt: per-channel funnel, delivery rate, failures by reason (invalid number 9, undelivered 14, skipped 3), retries 37 by cause (429 / 5xx), duplicates **0** circled. Time to drain, average and peak rate. |
| 9 | **System** | T1, U5, U6, U8 | Services drawn as stations on the daylight plane: web, api, worker, crm, sms-service, email-service, postgres (River queue), Claude. Each shows health, mode (`mock` / `prod`), and key metrics: throughput, p95 provider latency, 429s in the last hour, queue depth and lag, callbacks verified, signatures rejected. The environment (demo/UAT) and what it implies. Links to `/metrics` and `/readyz`. |
| 10 | **States** | AI1, AI2, A2 | Small frames for: Claude still working; **repair loop** ("first draft SMS 171 chars → validator → repaired to 116"); Claude refused; proposal invalid after 2 repairs (clear error and the next step); crm unavailable; **mock LLM** banner; consent withdrawn mid-campaign (skipped). |

### The flow must be clickable

These are prototypes, not posters:
- Links and buttons move between screens.
- Compose → Review → Approve → Live → Report plays as one story.
- Each animated screen has a "Replay" control.
- Use hash routes or separate pages, whichever suits the file.

---

## 3. Content

Reuse every exact string and number in `docs/design/mock-brief.md` (brief, steps, rule, 1,284 / 1,102 / 968, SMS, email, tallies, event log, health pills). Additional data:

**Campaigns list:**

| Campaign | State | Detail |
|---|---|---|
| Sepet hatırlatma · %30 | sending | 62%, live |
| Black Friday erken erişim | completed 3 days ago | 4,210 messages, 97.8% delivered, duplicates 0 |
| Yeni üyelere hoş geldin | draft | proposal ready |
| Ankara mağaza açılışı | scheduled | 1 Dec 10:00, extra B1 |
| Kış koleksiyonu A/B | completed | extra B2 |

**Other content:**
- **Example briefs:**
  - Cart reminder (the example brief).
  - "Son 90 günde 3'ten fazla alışveriş yapan Ankara'daki müşterilere teşekkür et, kargo bedava olsun."
  - "Doğum günü bu ay olan müşterilere %15 hediye çeki gönder, sıcak bir dille."
- **Sample customers, masked:**
  - Elif K. (Kadıköy)
  - Mert A. (Beşiktaş)
  - Zeynep T. (Üsküdar)
  - Can D. (Şişli)
  - Gülşahnur Y. (Bakırköy), the longest first name at 9 characters.
  - Phones as `+90555*****67`, emails as `e***@example.com`.
- **Worst case:** with Gülşahnur the SMS is 121 / 160.
- **Repair example:** first draft SMS 171 characters for the longest name → `too_long_worst_case` → repaired to 116 for Elif / 121 for Gülşahnur.
- **Skipped:** 3 SMS skipped because consent was withdrawn after approval (A2).
- **System numbers:**
  - SMS 100/s and email 100/s at peak.
  - p95 provider latency 84 ms (sms), 112 ms (email).
  - 429s in the last hour: 1.
  - Queue: 0 available, 12 scheduled retries, lag 0.2 s.
  - Callbacks: 2,067 verified, 0 rejected.
  - crm: 5,000 customers.

Content clearly marked as example data. No Composer branding; the product is "Composer". Copy in plain English; briefs and messages stay Turkish.

---

## 4. Technical rules (all files)

- **Location:** `docs/design/final/`.
- **Shared files:**
  - `system.css`: tokens and components
  - `motion.js`: motion components (split-flap, die-cut punch, tape print, stamp, conveyor, routing slip, circled zero, constellation)

  Pages link them relatively (`<link rel="stylesheet" href="system.css">`, `<script src="motion.js">`). Page-specific CSS and JS stay inline.
- **Every page:**
  - a full HTML document: `<!doctype html>`, `lang="en"`, `<meta charset="utf-8">`, `<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">`, a `<title>`
  - base styles from `system.css`
- **External resources:**
  - fonts from Google Fonts only
  - scripts from cdnjs only, pinned: GSAP 3.12.5 + ScrollTrigger
  - no other hosts, no external images (draw with CSS, SVG or canvas)
- **Light only:** `color-scheme: light`, every color explicit, an explicit `body` background.
- **Complete at rest:** the first frame of every page is readable without scrolling or clicking. Nothing meant to be read sits at opacity 0 waiting for an observer.
- **`prefers-reduced-motion`:** final states, no scrubbing or pinning.
- **Phone width (~400 px):** no horizontal page scroll, at least a 16 px gutter. App screens may stack; the app is desktop-first but must not break.
- **Accessibility:** visible focus, real buttons and links, labelled inputs, sufficient contrast, `aria-hidden` on decorative canvases.
- **Before finishing:**
  - extract inline scripts to the scratchpad and run `node --check` on them, and on `motion.js`
  - check that tags balance
  - if headless Chrome is available, screenshot desktop and 400 px and fix overflow
- **Footer line on each page:** "Final mock · Daylight Press · <screen> · static prototype, not the working app".
