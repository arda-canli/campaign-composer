## Task FE8: The landing page, a scroll story with the audience as a three.js point cloud

**Goal:** the approved `landing.html` as the app's public front page (`/`). The scroll-scrubbed story of one campaign:
1. the brief
2. the audience (its rule chips and the constellation)
3. the copy printing inside its limits
4. the sign-off
5. the paced send with the 429 jam

Then the Guarantees and How it works sections. Per D-019, the audience is a **three.js point cloud** in place of the mock's 2D canvas: lazily loaded, reduced-motion aware, with the 2D canvas as the fallback.

**Requirements:** D-014, D-018, D-019, U10, TE1.

**Context:**
- **The mock:** `docs/design/final/landing.html` (structure, copy, the story's steps, the scroll choreography in its script) and `motion.js` (FE2a's port: `web/src/motion/`).
- **FE2 components:** `DpDieSet`, `DpRoutingSlip`/`DpTape`/`DpConveyor` in **replay** mode, `DpConstellation` (the 2D fallback), `DpSignature`, `DpStamp`, `DpFlap`.
- **The router:** `/` is public (FE1). "Open the app" → `/app` (the guard sends a signed-out visitor to sign-in).

**Scope:**
- `web/src/views/Landing.vue`, `web/src/landing/*` (the scene, scroll mapping, fallback)
- `web/package.json` (three.js, exact pin, current stable; check with `npm view three version`)
- a build check that the main bundle has no three.js

**Out of scope:** the app screens, Go code.

### Behaviour

- **The story uses example data, labelled as such** ("example data"), the same numbers as the mock. They must be internally consistent: the legend's groups sum to the audience, and the channel numbers are consistent with them.
- **Scroll mapping:** a pure function from scroll progress (0–1 per pinned section) to the story state (which chip is lit, the tape length, the conveyor's sent count, the stamp shown). It is tested as a function, and drives the replay components.
- **The three.js scene:**
  - **The points:** the 5,000 customers as points on a soft disc/volume. The audience lit in the channel colours (both / SMS only / email only), the rest dim, with gentle parallax on scroll.
  - **The transition:** as chips are punched in (rule conditions 1–3), the lit set narrows in three steps, as the 2D mock does.
  - **Rendering limits:** device pixel ratio capped at 2. It renders only while the canvas is on screen (`IntersectionObserver`) and the tab is visible, and holds no animation loop otherwise. Everything is disposed on unmount (geometries, materials, renderer, listeners).
  - **Loading:** `three` imported **dynamically**, in its own chunk, when the audience section approaches the viewport.
- **Fallbacks:**
  - Reduced motion (the OS setting or `data-dp-reduced`) → no scroll scrubbing: each section shows its final state, and the scene is a still frame (or the 2D canvas).
  - No WebGL (a context creation failure) → the 2D `DpConstellation` with the same numbers.
  - A failing dynamic import → the 2D fallback, not a blank area.
- **Accessibility:** the story's text is real text in reading order. The canvas is `aria-hidden`, with a text summary of the audience next to it. Keyboard users reach "Open the app" first.
- **Performance budget:**
  - The landing route's initial JS (without three) is ≤ the current app shell chunk + 30 KB gzip.
  - The three chunk loads only on demand.
  - Report the sizes.

### Acceptance

Vitest (jsdom; stub WebGL and `IntersectionObserver`; injected frame clock). **Assertion-level red per row.**

| # | Behaviour |
|---|---|
| 1 | **Scroll mapping:** pure function tests per section (chip order, tape length monotonic, conveyor count ≤ total and monotonic, the stamp at the end). |
| 2 | **Scene lifecycle:** created when visible, paused when hidden or off-screen, everything disposed on unmount (count `dispose` calls on stubs); dpr capped. |
| 3 | **Fallbacks:** reduced motion → final states with no loop; no WebGL → the 2D constellation; an import failure → the 2D constellation. |
| 4 | **Example-data consistency:** the numbers sum (asserted). |
| 5 | **Lazy loading:** the production build's entry chunk has no three.js (a script like `check-no-gallery`, wired into `build`), and the three chunk exists. |
| 6 | **Accessibility:** canvas `aria-hidden`; the text summary; the tab order. |
| 7 | **Gates:** `make web-test`, `make web-lint`, `make web-build` green. |
| 8 | **Real browser:** `make up`; headless Chrome screenshots at 1440 and 400 px, at four scroll positions (brief, audience, copy, send), plus one with reduced motion emulated and one with WebGL disabled (`--disable-webgl`). Report the frame rate on scroll if measurable. `make down`. Don't touch other Docker projects. |

**Constraints:**
- three.js is the only new dependency (exact pin).
- No GSAP.
- Light only.
- The mocks' voice.
- Comments explain why.

**Report:**
1. The files.
2. Red and green per row.
3. The commands.
4. The bundle sizes.
5. Mock elements changed, and why.
6. Deviations.
7. Open questions.
8. Screenshot paths.
