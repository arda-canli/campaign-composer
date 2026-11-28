## Task TY1: Newsreader + Hanken Grotesk, no italics, across the whole web app

Goal:        replace the typography everywhere with the approved option A (D-028), consistently.
Requirements: D-028 (Gate A, user 2026-11-28); U10 (light only); TE1.
Context:     the approved mock `docs/design/type-v3/index.html` (option A is the spec: look at its CSS
             for sizes, weights, tracking and the brief's "voice" treatment). `DECISIONS.md` D-028.
             The design system: `web/src/styles/system.css` (tokens `--dp-font-*` at the top),
             `web/src/styles/fonts.ts`.

### Scope (only these)
- `web/src/styles/fonts.ts`: import `@fontsource-variable/newsreader` (`standard.css`: opsz + wght,
  normal only, no italic file) and `@fontsource-variable/hanken-grotesk` (normal only), latin +
  latin-ext only, like today's comment explains (Turkish needs latin-ext). Keep IBM Plex Mono. Remove
  Bricolage Grotesque, Instrument Sans and Instrument Serif imports. Prefer per-subset imports if the
  packages offer them; otherwise import the package CSS and say in the report what extra subsets ship.
- Every `.css` file under `web/src` and every `<style>` / inline style in `.vue` files under
  `web/src` (except `views/dev/Gallery.vue`, which may simply inherit), and `components/ds/DpField.vue`.
- Do NOT touch: `landing/names.css` (another task creates it), any `.ts`/`.vue` logic, `package.json`
  (the packages are already installed on main; the old ones are removed by the orchestrator after merge).

### What to change
- Tokens: `--dp-font-display` → Newsreader ("Newsreader Variable", "Newsreader", Georgia, serif);
  `--dp-font-body` → Hanken Grotesk ("Hanken Grotesk Variable", "Hanken Grotesk", "Helvetica Neue",
  Arial, system-ui, sans-serif); `--dp-font-voice` → the display serif; `--dp-font-mono` unchanged.
- **No italics anywhere:** remove every `font-style: italic` (and `<em>`/`<i>`-driven slant used for
  text; `<i class="dp-ico">` icons are not text). The marketer's own words (`.dp-voice-text`, the brief
  input, quotes, refine requests) become the upright serif at regular weight with a 2px signal-coloured
  left rule and a little left padding, as in the mock's `.voice`. Placeholders too.
- **Display headings:** Newsreader has no width axis: remove every `font-stretch` (and `wdth`
  font-variation-settings). Re-tune headings so they keep their hierarchy: weight 600 for page titles,
  500–600 for card titles, tracking about -.015em on large sizes, `font-optical-sizing: auto`,
  line-height ~1.05 for titles. Check sizes still fit their containers now that the face is wider
  than the condensed grotesque was (page heads, card titles, the landing's big scene titles, the
  sign-in hero, the brand word "Composer").
- **Big figures** (flap digits `.dp-flap`, tiles, tallies, the report's headline tiles): keep tabular,
  lining digits (`font-variant-numeric: lining-nums tabular-nums`). If the serif's digits misalign in
  the flap tiles, set the flaps in the display serif with tabular figures, or fall back to Plex Mono
  for the flap tiles only, and say which in the report.
- Body text, buttons, chips, tables: Hanken Grotesk. Keep mono where it is today (data, ids, code,
  receipts/tapes, eyebrows).
- Keep the palette, spacing and layout unchanged; this is a typography change only.

### Acceptance
1. `grep -rn "italic" web/src --include=*.css --include=*.vue` finds nothing that styles text
   (except comments you update and the dev gallery if it has inline mentions; say so).
2. `grep -rn "font-stretch\|Bricolage\|Instrument" web/src` finds nothing outside the dev gallery
   and its tests (update the gallery's mentions if any are just font names).
3. Every existing test passes unchanged (`npx vitest run`). If a test asserts a font name or an italic
   style, stop and report it.
4. `npm run build` passes, including `check-lazy-three` and `check-no-gallery`; report the CSS/font
   asset sizes before and after (the build output lists them).
5. Visual check you can do: none (no browser). List the places where a wider face could overflow;
   the orchestrator checks screenshots of every screen.

### Constraints
- Light theme only (U10). No new dependencies. Never run `npm ci`/`npm install` (`node_modules` is a
  symlink to main's).
- TDD does not apply to pure CSS; there is no production logic in this task. If you change any `.ts`,
  test-first as usual.

### Done when
From `web/`, each followed by `echo "exit $?"`: `npx vitest run`, `npx eslint . --max-warnings 0`,
`npx vue-tsc --noEmit`, `npm run build`: all 0. Commit on the task branch. Report files, the grep
results above, asset sizes, overflow risks, deviations.
