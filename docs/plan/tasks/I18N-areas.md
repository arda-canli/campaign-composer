## Tasks I18N-2 … I18N-6: Turkish for each screen area

One spec for the five area tasks; each task owns the files listed for it in `docs/plan/i18n-plan.md`
§Tasks and nothing else. They run in parallel worktrees, so touching another task's file causes a
merge conflict: if you need a change outside your files, stop and report it.

Goal:        every word the area's screens write is Turkish by default and English after the switch.
Requirements: user request 2026-11-28; U10; TE1.
Context:     `docs/plan/i18n-plan.md` (core API, test rules, Turkish conventions, glossary).
             The core lives in `web/src/i18n/` (merged from I18N-1): read `locale.ts`, `messages.ts`,
             `format.ts`, `common.ts`, and how `components/AppShell.vue` and `views/SignIn.vue` use
             them, before writing anything. Use `common.ts` words (states, channels) rather than
             re-translating them. Do not edit `src/i18n/*`.

### What to translate
- Template text, `aria-label`, `title`, `placeholder`, `alt`, toasts, banners, empty states, confirm
  dialogs, error sentences, tooltips, chart axis labels and legends, units ("/s", "ms" stay), and every
  string built in the area's `.ts` helpers and stores that ends up on screen.
- Numbers through `formatNumber`/`formatPercent` (or `motion/format.ts`'s `format`, which is
  locale-aware now) instead of `toLocaleString('en-US')` or hand-made grouping.
- Dates/times through `utils/time.ts` (already locale-aware).
- Example briefs and starter texts: the briefs are Turkish data already; their kicker labels are chrome.

### What not to translate
- Data: the brief, Claude's proposal/summary, the copy, customer names, rule values (`İstanbul`),
  provider error codes, ids, HTTP statuses, env keys, `{{first_name}}`, Composer/Claude/SMS/LLM.
- **Anything parsed from the wire.** Some helpers read server sentences with a regex (for example
  `views/compose/issues.ts` reads `proposal/check.go`'s length message). Keep parsing the server's
  English exactly as today; translate only what is displayed.
- Server sentences (`issue.message`, reason `label`, problem `detail`): in `tr`, show a Turkish
  sentence chosen by the stable `code` when the area knows the code (find the code list in the Go
  source the existing comments point to, e.g. `internal/campaign/api/reasons.go`); otherwise the
  server's text. In `en` keep today's behaviour exactly.

### How
- One (or a few) `messages.ts` files in the area's own folder (e.g. `views/compose/messages.ts`) built
  with `defineMessages(en, tr)`. The English values are the current strings, character for character,
  so every existing test keeps passing unchanged.
- Helpers call `m()` when they build the string; never store a translated string in a module-level
  constant (it would not follow the switch).
- Plurals: English as today; Turkish keeps the noun singular after a number.
- Don't change behaviour, layout, classes or ARIA structure. Turkish text is often longer: check the
  areas where text sits in fixed-width chips, tiles or buttons and say in the report if anything may
  overflow (you can't see a browser; the orchestrator checks screenshots).

### Acceptance (tests)
1. **Every existing test passes unchanged** (they run in `en` via `src/test/setup.ts`). Never edit an
   existing assertion; if one must change, stop and report why.
2. For every screen and helper in the area: a Turkish test (`setLocale('tr')`) that renders it with the
   existing fixtures, in each of its main states (empty, loading, error, the populated states the
   existing tests cover), asserts a few key Turkish strings, and asserts
   `englishLeftovers(wrapper.text())` is empty (from `src/test/i18n.ts`; an allow-list only for fixture
   *data*, named in the test). Also check translated attributes (`aria-label`, `title`,
   `placeholder`) of the main controls.
3. A switch test per screen: mounted in `tr`, `setLocale('en')` → the English text appears without a
   remount.
4. Pure helpers that produce text: table tests in `tr` for the cases their `en` tests cover.
5. Server-code translation: a known code shows Turkish in `tr`, an unknown code shows the server text.

### Constraints
- TDD (rules §5): red first per behaviour; keep red/green output for the report.
- Natural, correct Turkish: formal "siz", short bare verbs on buttons, the glossary's words, proper
  İ/ı/ç/ğ/ş/ö/ü, no suffix on a variable. Keep the meaning of every English string.
- No new dependencies. Never run `npm ci`/`npm install` (`node_modules` is a symlink to main's).
- Comments explain why; no dead code.

### Done when
From `web/` in your worktree, print the exit code after each: `npx vitest run`, `npx eslint .
--max-warnings 0`, `npx vue-tsc --noEmit`, `npm run build` all exit 0. Then grep your files for
leftover English that tests can't see (strings in rarely shown states) and fix them. Commit on the task
branch. Report: files changed; red/green evidence; test counts before/after; exit codes; deviations;
open questions; Turkish strings you were unsure of; possible overflow spots.
