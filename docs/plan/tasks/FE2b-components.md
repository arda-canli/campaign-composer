## Task FE2b: The design-system Vue components and a dev gallery

**Goal:** the approved design system (`docs/design/final/system.css` + `gallery.html`) as Vue 3 components on top of the FE2a motion modules. FE3–FE7 build screens from them without touching raw motion calls. Also a dev-only gallery route that shows each one, and a cross-language check that the browser's SMS counter agrees with the Go one.

**Requirements:** D-014, D-018, D-019, U10, TE1, C1 (the counter's parity with Go).

**Context:**
- `docs/design/final/gallery.html` (each component's markup, classes, ARIA and states: **the spec for structure**), `system.css`.
- `web/src/motion/` (FE2a; read `index.ts` and the JSDoc of what you wrap).
- `web/src/components/AppShell.vue` (FE1's style: `<script setup lang="ts">`, tests next to components).
- `docs/plan/frontend-plan.md` §3 (what the screens will need).

**Scope:**
- `web/src/components/ds/` (new)
- `web/src/views/dev/Gallery.vue` and a route
- `web/src/motion/` (only the small fixes listed below)
- `internal/content` (a test-only golden writer)

**Out of scope:**
- the stream-driven components: routing slip, receipt tape, ticket conveyor and constellation (FE2c)
- screens
- `docker-compose.yml`, the `Makefile`, `cmd/`

### Components (`web/src/components/ds/`)

Each component renders **the gallery's markup and classes exactly**, so `system.css` styles it unchanged. Props are typed; motion runs on mount or when a prop changes, and is cancelled on unmount. Reduced motion is honoured through the motion modules. Light only.

| Component | Wraps / renders | Notes |
|---|---|---|
| `DpButton` | `.dp-btn` variants (primary, secondary, ghost, danger), sizes, a `loading` state with `.dp-spinner` | `<button>` or a router link (`to`); disabled while loading |
| `DpStatusPill` | `.dp-status` per campaign status and message state | one map from status → class + label; unknown → neutral |
| `DpBanner` | `.dp-banner` (info, warn, error, mock) | optional action slot; `role` as in the gallery |
| `DpEmpty` | `.dp-empty` | title, body, action slot |
| `DpField` | label, input or textarea, help, error, counter slot | `v-model`; `aria-describedby` wires help and error |
| `DpSegmented` | `.dp-segmented` | `v-model`; keyboard arrows |
| `DpTabs` | `.dp-tabs` + panels via `motion.tabs` | `v-model` of the selected tab; emits change |
| `DpDrawer` | `<dialog class="dp-drawer">` via `motion.drawer` | `v-model:open`; focus returns to the opener |
| `useToast()` + `DpToastHost` | `motion.toast` | `toast.show(text, {tone, action})`; one host in the shell |
| `DpFlap` | `motion.flap` | `value` (number or string), `pad`, `group`; animates from the old to the new value on change; the screen-reader text stays current |
| `DpDie` / `DpDieSet` | `.dp-die` chips via `punch`/`unpunch` | Rule chips: `removable`; a `system` chip can't be removed (shakes, per FE2a); emits `remove(index)` **after** the punch resolves; keyboard Delete/Backspace on a focused chip; the label is the plain-language condition |
| `DpVar` | `.dp-var` inline variable token | `name`, `value` (rendered value for previews), unknown → the error style |
| `DpSmsCounter` | `motion.counterGSM` + the gallery's counter markup | `text` (already rendered); shows chars/units/parts/encoding; lists the non-GSM characters that forced UCS-2 ("ş ı force UCS-2: 70 per SMS"); a `limit` prop (160) turns it to the error style when exceeded |
| `DpPhone` / `DpMail` | `.dp-phone` / `.dp-mail` previews | SMS bubble / inbox row + opened mail; variables rendered from a `vars` prop |
| `DpSignature` | `motion.signature` | `name`; draws on `play()` (exposed) or on mount when `autoplay` |
| `DpStamp` | `motion.stamp` | `text`, `play()`; `is-pending` until played |
| `DpCircledZero` | `motion.circle` | the "duplicates 0" mark; draws when `value === 0` and `play` is set |
| `DpMeter` / `DpTally` | `.dp-meter`, `.dp-tally` | static data displays |
| `DpTable` | `.dp-table-wrap` + `.dp-table` | slots for the header and rows; horizontal scroll inside the wrap only |

### Motion fixes (from FE2a's open questions)

1. `SlipStep.ms` becomes optional; a missing `ms` uses the slip's minimum (test it).
2. The conveyor's `finish()` and `run()` after `destroy()` do nothing and fire no callbacks. Vue unmounts and a late live event must not call into a dead component. Test it; this is a deliberate change from the source and goes in the FE2a deviation list in `motion/index.ts`'s header.

### Gallery route

- `/app/dev/gallery`, registered **only when `import.meta.env.DEV`**. The production build has no route and no chunk for it; verify with a build-output check in a test or script.
- It shows every component in each state the gallery mock shows, with Replay buttons for motion.
- It's how a developer of FE3+ checks a component in isolation.

### Go ↔ browser SMS counter parity (C1)

The review screen's instant counter (browser) and the server's validation (Go `content.AnalyzeSMS`) must agree. Otherwise the counter could say "fits" when the server says "too long".
- **Go:** a test-only golden writer in `internal/content` produces `web/src/motion/testdata/sms-golden.json` from a fixed input table (≥ 60 cases: Turkish letters, the extension table, the 160/161/306/307 and 70/71 boundaries, emoji at a part boundary, NFD input, empty).
  - **Default mode:** the Go test **fails if the file is out of date**.
  - **With `-update`:** it rewrites the file.
- **TS:** a test reads the same file and asserts `counterGSM` gives the same `{chars, encoding, units, parts}` for every case.
- **Mismatches:** if any case disagrees, **stop and report it** with the case. Don't change either implementation; the orchestrator decides which side is right.

### Acceptance

Vitest + @vue/test-utils with an injected frame clock (FE2a's helpers); no real timers. **Assertion-level red per row.**

| # | Behaviour |
|---|---|
| 1 | **Markup parity:** each component's rendered root has the gallery's classes and ARIA for its main states (asserted per component, not snapshots). |
| 2 | **Interaction:** `DpDie` emits `remove` after punch and not for a system chip; Delete key; `DpSegmented` and `DpTabs` arrows/Home/End; `DpDrawer` focus return; `DpField` describedby; `useToast` shows and dismisses; `DpButton` loading disables. |
| 3 | **Motion lifecycle:** `DpFlap` animates old → new on prop change and lands exactly; an unmount mid-animation cancels with no errors and no callbacks after unmount; reduced motion → final state at once (for flap, stamp, signature, circle, die). |
| 4 | **`DpSmsCounter`:** the GSM-7 vs UCS-2 example texts from the gallery; non-GSM characters listed; limit exceeded → error style and an accessible message. |
| 5 | **Motion fixes:** `SlipStep` without `ms`; the conveyor after `destroy()`. |
| 6 | **Gallery** exists in dev and is absent from the production build. |
| 7 | **Parity:** the Go golden test is up to date and passes; the TS test passes on every case (or the task stops with the mismatch). |
| 8 | **Gates:** `make web-test`, `make web-lint`, and the Go suite (`go test ./internal/content/...` at least, plus the full suite once) green. |

**Constraints:**
- No new npm dependencies.
- No Tailwind, no UI kit.
- No changes to `system.css` (if something is missing, add it in `app.css` and say why).
- Comments explain why.

**Report:**
1. The files.
2. Red and green per row.
3. The final commands.
4. Any gallery markup you could not reproduce and why.
5. Parity results.
6. Deviations.
7. Open questions.
