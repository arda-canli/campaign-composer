# i18n plan: Turkish by default, English on a switch (2026-11-28)

The user, 2026-11-28: the UI must be Turkish. It was built in English, so add a language option:
**Turkish is the default**, and English stays available through a switch. "Implement, validate and commit."

Scope is the web app's chrome (every word the UI itself writes). Content is not translated: the brief,
Claude's proposal, the copy, customer names and anything else that is data. The Go backend is out of
scope; where the UI shows a sentence the server wrote, the UI translates it by its stable `code` when
it knows the code, and shows the server's text otherwise. The dev-only gallery (`views/dev/`) stays
English.

No new library: a small typed dictionary module (below) is enough, keeps the bundle as it is, and the
type checker proves every Turkish dictionary has exactly the English one's keys and argument lists.

## Core API (`web/src/i18n/`, built by I18N-1; area tasks use it and never change it)

```ts
// locale.ts
export type Locale = 'tr' | 'en'
export const LOCALES: readonly Locale[]           // ['tr', 'en'], the switch's order
export const DEFAULT_LOCALE: Locale                // 'tr'
export const LOCALE_STORAGE_KEY = 'composer.locale'
export function initialLocale(stored: string | null): Locale   // a valid stored value, else 'tr'
export function locale(): Locale                   // reactive read: computeds and templates re-run on a switch
export function setLocale(next: Locale): void      // updates the ref, localStorage, <html lang>

// messages.ts
export function defineMessages<T extends Dict>(en: T, tr: Translation<T>): () => Translation<T>
//   Values are strings, or functions of typed arguments returning a string (plurals, numbers,
//   names). Nesting is allowed. The returned function reads locale(), so calling it inside a
//   template, computed or pure function used by a computed is reactive.

// format.ts (locale-aware; replaces hard-coded en-US formatting)
export function formatNumber(n: number): string    // en 1,284 · tr 1.284 (rounded integers)
export function formatPercent(p: number, digits?: number): string  // en 30% · tr %30, decimal comma in tr
```

Usage in an area:

```ts
// views/compose/messages.ts
export const m = defineMessages(
  { title: 'Compose', sent: (n: number) => `${formatNumber(n)} ${n === 1 ? 'message' : 'messages'} sent` },
  { title: 'Oluştur', sent: (n: number) => `${formatNumber(n)} mesaj gönderildi` },
)
// in a component: {{ m().title }} · in a pure .ts helper: return m().sent(n)
```

Pure helpers (`rows.ts`, `sheet.ts`, `failures.ts` …) keep their signatures; they call `m()` at the
moment they build the string, so a computed that calls them re-runs when the locale changes. A
helper must never cache a translated string in a module-level constant.

## Tests

- `src/test/setup.ts` (vitest `setupFiles`) sets the locale to `en` before every test and clears the
  stored choice. **Every existing test keeps asserting the English it asserts today, unchanged.**
- New tests switch to `tr` explicitly (`setLocale('tr')`) and assert the Turkish.
- `src/test/i18n.ts` gives `englishLeftovers(text, allow?)`: whole-word English function words found in
  a rendered text (the, and, of, your, you, with, from, this, that, will, was, were, has, have, been,
  are, is, not, yet, for, into, when, which, there, their, our, we, it, an, or, can, could, no, all,
  any, only, than, then, out, up, at, by, as, be, do, did, does, does, here, more, most, must, need,
  needs, nothing, one, same, should, so, some, still, them, these, they, those, too, what, who, would).
  Each area's Turkish test mounts its screens in `tr` and asserts there are no leftovers (an allow-list
  is for fixture *data* only, named in the test).

## Turkish conventions

- Address the marketer formally ("siz"): "Kampanyanızı onaylayın". Buttons are short bare verbs:
  "Gönder", "Onayla", "Tekrar dene", "Kaydet", "İptal".
- A noun after a number stays singular: "5 mesaj", "1.148 kişi".
- Don't put a case suffix on a variable (a name or a number); vowel harmony can't be known in advance.
  Rephrase instead: "Kitle: 1.148 kişi", not "1.148'e".
- Numbers: `1.284`, decimals `0,5`, percent `%30` (use `formatNumber`/`formatPercent`).
- Dates: `23 Kas`, `27 Kas 2026, 14:02:13`, `az önce`, `18 dk önce`, `bugün 09:05`, `dün 18:20`.
- Keep as is: Composer, Claude, SMS, LLM, DEMO, UAT, API, `{{first_name}}`, provider error codes
  (`30005`), HTTP statuses, ids, technical identifiers in monospace (state names in code style, env
  keys).
- Every element whose text is Turkish inherits `<html lang="tr">`; keep existing `lang="tr"` marks on
  data. Where English text is shown on purpose inside the Turkish UI, mark it `lang="en"`.

## Glossary (use these words everywhere, for consistency across tasks)

| English | Türkçe |
|---|---|
| Campaigns / campaign | Kampanyalar / kampanya |
| New campaign | Yeni kampanya |
| Brief | Brief |
| Compose (step) | Oluştur |
| Review (step) | İncele |
| Approve (step), sign-off | Onayla, onay |
| Live send | Canlı gönderim |
| Report | Rapor |
| Health (system screen) | Sistem durumu |
| Audience | Hedef kitle (short: kitle) |
| Segment rule, condition | Segment kuralı, koşul |
| Copy (message text) | Metin |
| Subject | Konu |
| Preview | Önizleme |
| Draft / proposal | Taslak / öneri |
| Consent, opt-out | İzin, izin geri çekme |
| Recipient / customer / person | Alıcı / müşteri / kişi |
| Message, email | Mesaj, e-posta |
| States: draft, composing, approving, scheduled, sending, completed, failed | taslak, oluşturuluyor, onaylanıyor, zamanlandı, gönderiliyor, tamamlandı, başarısız |
| Message states: queued, sending, accepted, delivered, undelivered, failed, skipped | kuyrukta, gönderiliyor, kabul edildi, teslim edildi, teslim edilemedi, başarısız, atlandı |
| Sent (accepted by a provider) | Gönderildi |
| Retry (noun) / Retry (button) | Yeniden deneme / Tekrar dene |
| Attempt | Deneme |
| Provider | Sağlayıcı |
| Rate limit / cap | Hız sınırı / üst sınır |
| Throughput | Gönderim hızı |
| Pacer | Hız ayarlayıcı |
| Duplicate | Mükerrer |
| Delivery report | Teslim raporu |
| Paused | Duraklatıldı |
| Schedule / scheduled send | Zamanla / zamanlanmış gönderim |
| Language (recipient) | Dil |
| Sign in / sign out | Giriş yap / Çıkış yap |
| Username / password | Kullanıcı adı / Şifre |
| Save / Cancel / Edit / Reset | Kaydet / İptal / Düzenle / Sıfırla |
| Characters / parts (SMS) / encoding | karakter / parça / kodlama |
| Mock LLM | Mock LLM |

## Tasks

| Task | Owns (and only these files, plus its own new `messages.ts` files and tests) |
|---|---|
| I18N-1 foundation | `src/i18n/*`, `src/test/setup.ts`, `src/test/i18n.ts`, `vite.config.ts` (setupFiles only), `index.html`, `App.vue`, `router.ts`, `components/AppShell.vue`, new `components/LocaleSwitch.vue`, `components/ScheduledBanner.vue`, `components/ds/*`, `motion/format.ts`, `utils/*`, `stores/app.ts`, `stores/session.ts`, `views/SignIn.vue`, `views/NotFound.vue`, `views/Landing.vue` (the switch in its header only), `styles/app.css` |
| I18N-2 campaigns + system | `views/Campaigns.vue`, `views/campaigns/*`, `views/System.vue`, `views/system/*`, `stores/campaigns.ts`, `stores/system.ts`, `stores/unschedule.ts` |
| I18N-3 compose | `views/Compose.vue`, `views/compose/*`, `stores/compose.ts`, `stores/composeRun.ts` |
| I18N-4 review + approve | `views/Review.vue`, `views/review/*`, `views/Approve.vue`, `views/approve/*`, `stores/draft.ts`, `stores/approval.ts` |
| I18N-5 live + message + report | `views/Live.vue`, `views/live/*`, `views/MessageInspector.vue`, `views/message/*`, `views/Report.vue`, `views/report/*`, `views/shared/*`, `stores/live.ts`, `stores/report.ts` |
| I18N-6 landing | `views/Landing.vue` (except the switch), `landing/*` |

I18N-1 runs first; I18N-2…6 run in parallel worktrees after it merges (disjoint files). Each area task
may read but not edit another task's files; a string it needs from a shared component is I18N-1's.

**Added after I18N-1 (2026-11-28):** I18N-7 owns `motion/slip.ts`, `motion/conveyor.ts`, `motion/chips.ts`,
`motion/ui.ts` and `components/ds/*`: the English those motion modules write (slip stamps, conveyor
aria-labels and `RESUMED`, chip "Remove rule:" labels, the toast's "Dismiss") becomes an option the ds
wrapper passes in translated, with today's English as the default so the motion parity tests hold.
Route titles: `meta.title` stays the English title and is the key into `router.ts`'s titles table.
