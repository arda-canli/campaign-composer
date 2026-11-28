## Task I18N-1: i18n foundation, the language switch, and the shared chrome in Turkish

Goal:        Turkish becomes the UI's default language with an English switch; build the typed
             i18n core every area task will use, and translate the shell and shared pieces.
Requirements: user request 2026-11-28 (Turkish UI by default, English on a switch); U10 (light only);
             TE1 (Vue).
Context:     `docs/plan/i18n-plan.md` (READ IT FIRST: core API, test rules, Turkish conventions,
             glossary, file ownership). `rules.md` §5 (TDD), §8 (style). The approved shell:
             `web/src/components/AppShell.vue`.

### Scope (only these files, plus new tests)
- New `web/src/i18n/locale.ts`, `messages.ts`, `format.ts`, `index.ts` (re-exports), and
  `web/src/i18n/common.ts` (shared words: channel names, campaign states, message states, Retry,
  Cancel… for the ds components; area tasks may import it read-only).
- New `web/src/components/LocaleSwitch.vue`.
- New `web/src/test/setup.ts`, `web/src/test/i18n.ts`; `web/vite.config.ts` (add `setupFiles` only).
- `web/index.html` (`<html lang="tr">`, Turkish meta description), `App.vue` (if needed for the title
  watch), `router.ts` (titles), `components/AppShell.vue`, `components/ScheduledBanner.vue`,
  `components/ds/*` (every user-visible string, aria-labels and titles included), `motion/format.ts`,
  `utils/*` (time.ts, schedule.ts, errors.ts, estimate.ts, rule.ts, language.ts, crumbs.ts …),
  `stores/app.ts`, `stores/session.ts`, `views/SignIn.vue`, `views/NotFound.vue`, `views/Landing.vue`
  (**only** to place the switch in its `lp-top` header), `styles/app.css` (switch styling).
- Out of scope: every other view/store (I18N-2…6), the Go backend, the dev gallery, new npm packages.

### Contracts
Exactly the core API in `i18n-plan.md`. Details:
- `locale()` reads one module-level `ref<Locale>`; `setLocale` writes it, writes
  `localStorage[LOCALE_STORAGE_KEY]` (ignore storage exceptions), sets
  `document.documentElement.lang`. On module load the ref is `initialLocale(localStorage value)` and
  `<html lang>` is synced.
- `defineMessages(en, tr)` returns `() => (locale() === 'tr' ? tr : en)`; `Translation<T>` maps every
  key of `T` to the same shape (string → string, `(...a: A) => string` → same `A`, object → recursive).
  A missing or extra key, or a different argument list, is a **type error** (prove with a
  `// @ts-expect-error` test in `messages.test.ts`, checked by `vue-tsc`).
- `formatNumber`: en `1,284` / tr `1.284`, rounds, non-number → 0, negatives keep a minus.
  `formatPercent(p, digits=0)` with `p` in percent units: en `30%`, `12.5%` · tr `%30`, `%12,5`.
- `motion/format.ts` `format()` uses the locale's grouping separator. **Check first** whether any
  motion module (flap, counters, conveyor) treats `,` as a special character; if so, keep it working
  for `.` in tr and say so in the report. The motion parity tests run in `en` and must stay green.
- `utils/time.ts`: Turkish month abbreviations (Oca Şub Mar Nis May Haz Tem Ağu Eyl Eki Kas Ara) and
  phrases (`az önce`, `N dk önce`, `bugün hh:mm`, `dün hh:mm`). Same rules as today.
- `LocaleSwitch.vue`: a `role="group"` with an accessible name ("Dil" / "Language"), two buttons
  `TR` and `EN` with `aria-pressed`, `lang` on each label, `title` "Türkçe" / "English". Clicking
  calls `setLocale`. Light theme, consistent with the shell's existing top-bar chips (`dp-env`,
  `dp-llm`); compact (fits the top bar on a 1280 px screen and on a phone). Placed:
  1. AppShell top bar (`dp-topbar__meta`, before the account avatar);
  2. SignIn page (top-right corner of the page);
  3. Landing header (`lp-top`, at the end of its nav).
- Route titles: `meta.title` becomes a key; `document.title` is `<translated title> · Composer` and
  updates when the locale changes as well as on navigation.
- `problemText` (utils/errors.ts) and every place in your scope that shows a server sentence: when
  the locale is `tr` and the problem `code` is one the Go API sends (grep `internal/**/*.go` for the
  problem codes written by `httpx.WriteProblem` and friends), show a Turkish sentence for that code;
  otherwise the server's `detail`, or the generic Turkish sentence. In `en` behaviour is unchanged.
- `src/test/setup.ts`: `beforeEach` → `localStorage.removeItem(LOCALE_STORAGE_KEY)`; `setLocale('en')`.
- `src/test/i18n.ts`: `englishLeftovers(text: string, allow: string[] = []): string[]` exactly as the
  plan's word list (case-insensitive, whole words, Unicode-aware boundaries so Turkish letters are
  word characters; the allow-list removes exact substrings from the text before scanning).

### Acceptance (Given/When/Then; each a test)
1. `initialLocale(null)`, `('xx')`, `('')` → `tr`; `('en')` → `en`; `('tr')` → `tr`.
2. `setLocale('en')` → `locale()==='en'`, storage holds `en`, `<html lang="en">`; and back to tr.
3. A computed built from `defineMessages` re-evaluates after `setLocale` (reactivity proven).
4. `formatNumber` / `formatPercent` table: 0, 7, 1284, 1234567, -1284, 12.6, NaN in both locales;
   `formatPercent(30)`, `(12.5, 1)` in both.
5. `relativeTime` / `absoluteTime` table in tr (same clock fixtures as the existing en tests).
6. AppShell in `tr`: the nav reads Kampanyalar / Yeni kampanya / Sistem durumu, breadcrumbs, env
   note, account menu, banners are Turkish; `englishLeftovers(wrapper.text())` is empty. Clicking
   `EN` switches the same mounted shell to the English text (existing tests' strings) without a
   reload, and `aria-pressed` follows.
7. SignIn in `tr`: labels, button, every failure state (mismatch, throttled with countdown,
   unreachable, expired) are Turkish, with no leftovers; the switch is present.
8. NotFound, ScheduledBanner and each ds component with text, in `tr`: no leftovers.
9. `document.title` in tr after navigating to campaigns is `Kampanyalar · Composer`; after
   `setLocale('en')` it is `Campaigns · Composer` without navigating.
10. `problemText` in tr for a known code gives the Turkish sentence; for an unknown code the server
    detail; for a non-API error the Turkish generic sentence. In en: today's behaviour (existing tests).
11. A `@ts-expect-error` test: a tr dictionary missing a key, and one with a wrong argument list, fail
    to type-check.
12. **Every existing web test passes unchanged** (the setup file runs them in `en`). Do not edit an
    existing assertion; if one must change, stop and report why.

### Constraints
- TDD: red first per behaviour (§5); report red and green output.
- No new dependencies. Never run `npm ci`/`npm install` (the worktree's `node_modules` is a symlink to
  main's; installing would corrupt it).
- Turkish must be natural, correct Turkish (proper İ/ı, ç, ğ, ş, ö, ü), formal "siz", the plan's
  glossary words. Don't machine-literal-translate; write what a Turkish product would say.
- Comments explain why; no dead code. Keep the strings' meaning identical to the English.

### Done when
`cd web && npx vitest run` exit 0, `npx eslint . --max-warnings 0` exit 0, `npx vue-tsc --noEmit`
exit 0, `npm run build` exit 0 (print `exit $?` after each). Commit on the task branch. Report:
files changed, red/green evidence, test counts before/after, deviations, open questions, and the list
of Turkish strings you were unsure about.
