## Task LN1: real, marked names on the landing instead of `{{first_name}}`

Goal:        the landing shows the copy as a person receives it, with the name marked as the one
             word that changes per recipient; no template syntax anywhere on the landing.
Requirements: D-028 (Gate A, user 2026-11-28: "static name only").
Context:     the approved mock `docs/design/type-v3/index.html`, section "Names without template
             syntax" (the user chose the **static** variant: one name, no cycling, no people chips).
             The marked name is `.nm-live` in the mock: semibold ink with a soft signal underline
             band (`linear-gradient(transparent 62%, rgba(242,90,29,.22) 62%)`). `DECISIONS.md` D-028.
             i18n: `docs/plan/i18n-plan.md` (every string in both languages via `landing/messages.ts`).

### Scope
- `web/src/landing/*` (StoryCopy.vue, StorySign.vue, run.ts, messages.ts, example.ts only if
  needed, tests), and a NEW `web/src/landing/names.css` for the mark's style (import it from the
  landing component that needs it). Do not edit any other `.css` file (a parallel task restyles them).
- `web/src/components/ds/DpTape.vue`, `RenderedText.vue`, `template.ts`: you may add an **opt-in**
  prop so a tape renders a known variable's value instead of its token, wrapped in a mark element
  (e.g. `<mark class="dp-name">Elif</mark>`, or a span with a class), as text nodes only. The default
  behaviour (tokens shown, as the app's review/compose screens use) must be byte-for-byte unchanged;
  all existing DpTape/RenderedText tests pass unchanged.
- Out of scope: app screens (they keep `{{first_name}}` chips), fonts, any other css.

### What the landing must say (both languages, natural Turkish)
- SMS and email tapes in the copy scene: the copy filled with the example person's name (the example
  recipient, Elif; the existing worst-case name stays mentioned where it is today), the name marked.
  The tape's counter and the check "SMS ≤ 160 …" keep counting the filled text exactly as today.
- Under the tapes, one short caption, e.g. TR "İsim her alıcı için değişir; sınırlar isim
  yerleştirildikten sonra sayılır." / EN "The name changes for every recipient; limits are counted
  after it is filled in." (same meaning, your wording may differ slightly).
- The scene lede: drop the `<DpVar>` chip; say in words that each message goes out with the
  recipient's own name and limits are counted after the name is filled in.
- Checklist item "Only known variables: {{first_name}}" → e.g. "Yalnızca ad kişiselleştirilir" /
  "Only the first name is personalised".
- Sign-off row "Değişkenler: {{first_name}} yalnızca" → label "Kişiselleştirme" / "Personalisation",
  value "yalnızca ad" / "first name only".
- The mark needs an accessible meaning: the caption covers it; don't rely on colour alone (the band
  plus semibold is enough), and don't add aria-labels that read the name twice.
- `grep -n "first_name\|{{" web/src/landing/*.vue web/src/landing/messages.ts` shows no template
  syntax rendered to visitors (keys in `vars` objects and the example data's templates are fine).

### Acceptance (tests, TDD red first)
1. Landing in tr and en: the rendered text contains no `{{` and no `first_name`.
2. The copy scene's SMS tape shows "Elif" inside the mark element; the counter value is unchanged
   from today (the existing landing/story/example tests stay green unchanged).
3. The lede, checklist, sign-off row and caption read as above in both languages; Turkish leftovers
   check (`englishLeftovers`) stays clean in tr.
4. DpTape/RenderedText default (token) behaviour unchanged: existing tests pass unmodified; new tests
   for the opt-in prop (value marked, unknown variable still shown as its token, text nodes only).

### Done when
From `web/`, each followed by `echo "exit $?"`: `npx vitest run`, `npx eslint . --max-warnings 0`,
`npx vue-tsc --noEmit`, `npm run build`: all 0. Never run `npm ci`/`npm install`. Commit on the task
branch (`Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>`). Report files, red/green, counts,
deviations, Turkish you were unsure of.
