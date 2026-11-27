## Task FE2a: Port the approved motion library to typed modules

**Goal:** `docs/design/final/motion.js` (the global `DP` API used by every approved mock) becomes `web/src/motion/`.
- Typed ES modules with **the same behaviour**: same timings, eases, final states, reduced-motion handling, cancellation semantics.
- The FE2b components and the screens call them, so the app moves exactly like the approved mocks.

**Requirements:** D-014 (motion language), D-018 (approved mocks are the spec), U10, TE1.

**Context:**
- `docs/design/final/motion.js`: read all of it. Its header and the JSDoc are the contract.
- `docs/design/final/gallery.html`: every function exercised live; use it to see the intended behaviour.
- The FE1 scaffold: `web/` (Vite, TS, Vitest + jsdom).

**Scope:** `web/src/motion/` (new) and its tests. **Out of scope:**
- Vue components (FE2b)
- screens
- changes to the approved CSS
- GSAP: the source's optional GSAP ease registration is dropped (D-019: no GSAP)

### Requirements

- **One module per area,** re-exported from `web/src/motion/index.ts`:
  - `ease.ts`: linear, in, out, inOut, quad, human, back(s), steps(n)
  - `job.ts`: claim, cancel and the tween clock
  - `reduced.ts`
  - `format.ts`
  - `flap.ts`
  - `chips.ts`: punch, unpunch
  - `tape.ts`, `slip.ts`, `signature.ts`, `stamp.ts`, `circle.ts`
  - `conveyor.ts`, `constellation.ts`
  - `gsm.ts`: counterGSM
  - `ui.ts`: tabs, drawer, toast, upgrade
- **Same semantics as the source:**
  - Every animation leaves the element in its final readable state when it ends **or is cancelled**.
  - Calling it again on the same element cancels the running one.
  - Promises never reject: true when completed, false when cancelled.
  - Reduced motion (the OS media query, or `data-dp-reduced` on `<html>`) jumps straight to the final state.
- **Types:** exported option interfaces matching the JSDoc. Controllers (`ConveyorController`, `ConstellationController`) are typed. No `any` in the public API.
- **No globals.** The source attaches `window.DP`; the port exports functions. The once-per-element job registry stays a module-level `WeakMap`. It is the only module state, a cache keyed by element, so document why.
- **Frame clock injection:** a `setFrameClock({ now, request, cancel })` seam (default `performance.now` + `requestAnimationFrame`), so tests advance time deterministically. `setTimeout` is used only where the source used it (toast and drawer).
- **counterGSM must give byte-identical results** to the source for every input. It is the only "logic" that must match the Go side's encoding analysis (`internal/content`'s `AnalyzeSMS`).
- **Canvas:** the constellation uses a 2D canvas. In jsdom, tests stub `getContext`.

### Acceptance

Vitest + jsdom with an injected frame clock; no real timers or `requestAnimationFrame` waits. **Show assertion-level red for each row.**

| # | Behaviour |
|---|---|
| 1 | **counterGSM parity:** a table of at least 25 inputs → identical `{chars, encoding, units, parts, nonGsm, ext, single, perPart}` to the source. Run the source `motion.js` in the test (import it as text and evaluate it in a sandboxed function with a fake `window`) and compare. Include Turkish (ç ğ ı İ ş vs Ç ö ü), the extension table `^{}\[~]|€`, a 160/161/306/307 boundary, a 70/71 UCS-2 boundary, an emoji surrogate pair at a part boundary, NFC/NFD forms, and empty. |
| 2 | **Eases** equal the source at 0, 0.25, 0.5, 0.75 and 1 for each; `steps(n)` and `back(s)` included. |
| 3 | **flap:** grouping and padding (`968` with pad 4 → `0,968`), string values one tile per char, `data-value` and the screen-reader copy updated, a counting run that ends at the exact value, a re-call that cancels the first (it resolves false, and the final value is the second target), reduced → immediate. |
| 4 | **punch / unpunch:** the class transitions `is-out`/`is-punching` and the ARIA label text; a system chip refuses (resolves false); reduced and instant paths. |
| 5 | **tape:** the char count with `data-value` variables (`{{first_name}}` with data-value "Elif" counts 4), no-count lines excluded, `onProgress` sequence, clip cleared at the end and on cancel. |
| 6 | **slip:** the state sequence pending → running → done per row with timeScale/min/max clamping, `onStep` order, reduced → all rows done with only 'done' callbacks. |
| 7 | **signature / stamp / circle:** final states, `is-pending` removed by stamp, the circle path complete at the end. |
| 8 | **conveyor:** `sentAt`/`pausedAt` math with a jam (pauseAt 5, pauseFor 1, rate 100, total 1102 → done at 12.02 s); the `pause`/`resume`/`done` event order; `finish()`; ticket pool size bounded (≤64 nodes for any total); `onTicketClick` info. |
| 9 | **constellation:** deterministic layout for a seed (same seed → same positions); `setLit` stats (`both`/`smsOnly`/`emailOnly`/`none`) as in the source; `destroy` removes every listener. |
| 10 | **ui:** tabs keyboard (arrows, Home, End) and `aria-selected`; drawer open/close returns focus; toast `aria-live` region and dismiss. |
| 11 | **Gates:** `make web-test` and `make web-lint` green; the Go suite untouched. |

**Constraints:**
- No new dependencies.
- Light only.
- Comments explain why.
- Keep the source's comments where they still apply.

**Report:**
1. The files.
2. Red and green per row.
3. The final commands.
4. Every behaviour where the port differs from the source, and why.
5. Open questions.
