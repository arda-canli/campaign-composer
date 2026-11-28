# ledger.md — project knowledge & experience log

This is the project's working memory: what we know, what we've learned, and what's still open. Read it at the start of every session and update it at the end of every task.

Conventions:
- Every entry is dated (YYYY-MM-DD).
- External facts carry a source.
- Log entries go newest first.
- Approved decisions live in `DECISIONS.md`. This file only points to them.

---

## Status

| | |
|---|---|
| **Phase** | 2: integration + frontend. Backend core done; plans in `docs/plan/backend-plan.md` and `docs/plan/frontend-plan.md` |
| **Deadline** | Tracked by the user, not in this file |
| **Done** | T1, T2, T3a, T3b, T4a, T4c, T5a, T4b, T5b, T6a, T6c, T6d, T7a, T7b, T8a, T8b, T8c, T3c, T6b-1, T9a-1, T9a-2, T9a-3, T9a-4, T7c, T6b-2, FE1, T10a, FE2a, T10b, T13, FE2b, T9b, FE2c, FE3b, T14, T15, FE4, FE5, T16, T17, FE6, FE8, FE7, T12a-harness, T18, T12a-2, T12a-3, T12b, FE3a (merged; full suite + lint green 2026-11-28) |
| **Running** | Turkish UI (D-027) done. Deploy test #2. Then: README final, ai-sessions (user `/export` + scrub), `make smoke-clean`, push (needs the user's OK) |
| **Gates** | B: D-015 composer, D-016 customer condition, D-017 demo login, D-019 frontend stack, D-020 attempt log, D-021 UAT deferred, D-022 S1 guard + breaker. A: D-018 mockups approved with extras. All 2026-11-27 |
| **Waiting on** | Nothing from the user right now |
| **Next** | T10a → T10b (runnable demo) · FE1 → FE2 → FE3…FE8 · T13 insights · T9b Anthropic · T11 UAT · T12 load/stress/chaos last |

---

## Requirements status

IDs and full wording are in `rules.md` §1, which is the single source of truth. Tick an item only when a test proves it.

| Group | IDs | Status |
|---|---|---|
| User flow | F1 F2 F3 F4 F5 F6 | not started |
| Functional | A1 A2 C1 C2 S1 S2 T1 | not started |
| AI | AI1 AI2 | not started |
| Resources | RS1 RS2 RS3 | not started |
| Deliverables | DL1 DL2 DL3 DL4 DL5 DL6 | DL5 started (`DECISIONS.md`) |
| Extra | B1 B2 B3 B4 | not started (only after the core) |
| User's own | U1–U9 | U2, U3, U9 in place (rules, research) |

**Example brief from the case:** "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."

That is: users in Istanbul who added something to their cart in the last 30 days but didn't buy; send a 30% discount reminder; friendly but short. So the seed data needs:
- a city per user
- timestamped events: `cart_add`, `purchase`
- per-channel consent flags

**From the project notes:**
- For questions or extra time, reply to the project notes.
- Scrub API keys and personal data from session exports.

---

## Environment

Checked 2026-11-22.

- **Host:** macOS 26.6.2 on Apple Silicon (arm64), Homebrew 6.0.21.
- **Docker:**
  - Docker Desktop is installed, but the **daemon was not running**.
  - CLI 20.10.23 and Compose v2.15.1, both from early 2023. That Compose version lacks newer features (e.g. `include`, `develop.watch`).
  - Either upgrade Docker Desktop or stay within v2.15 features. Reviewers will likely run a recent Docker.
- **Go:** 1.27.4, installed with brew on 2026-11-25. golangci-lint 2.15.0 is also installed (brew).
- **Node:** 22.14.0, npm 10.9.2.
- **Git:** `git init` done on 2026-11-25. **Local commits authorised on 2026-11-27 (never push without a separate OK).** The baseline commit `377ee14` holds everything reviewed through T8c. GitHub CLI is logged in as `arda-canli`.
  - From now on each task runs in its own git worktree on a `task/<id>` branch under the scratchpad. The orchestrator reviews `git diff main...task/<id>`, re-runs the gates and merges into `main` (no fast-forward), one reviewed task per merge.
- **Docker:** started on 2026-11-25; the engine is still 20.10.23 / Compose v2.15.1 (no `start_interval` on healthchecks). On 2026-11-27 `docker pull` worked again (node, nginx).
- **Go module cache gotcha (2026-11-25):** `GOPATH` is `~/Documents/goworkspace`, and `~/Documents` is synced to iCloud Drive (a file-provider domain). Tooling hangs intermittently: `go list`, `golangci-lint` and `go test -cover` block in read syscalls.
  - Workaround: every session and subagent exports `GOMODCACHE` to the session scratchpad (`<scratchpad>/gomodcache`). With that, lint runs in about 4 s.
  - Permanent fix: the user's call, e.g. `go env -w GOMODCACHE=$HOME/.cache/go-mod`.

---

## Domain knowledge

Each fact carries a date and a source.

The full comparison and its sources are in `docs/research/01-messaging-providers.md` (2026-11-22). The facts most likely to matter later:

**Turkey SMS**
- International routes to +90 carry only pre-registered alphanumeric sender IDs, and registration needs company documents.
- Twilio's TR guideline blocks unregistered senders from 2026-11-18.
- Since 2026-04-01 (BTK), sender IDs are 3–11 characters and not digits-only, and foreign-origin A2P SMS containing URLs isn't carried.
- An individual's only free way to put our own text on a +90 phone is their own SIM, through an Android gateway app.
- **iletiMerkezi's free `APITEST` sender sends a fixed test text**, not our content, and only to the account's own phone.

**SMS encoding**
- GSM-7 fits 160 characters per SMS (153 per part). UCS-2 fits 70 (67 per part).
- ç, ğ, Ğ, ı, İ, ş, Ş are not in GSM-7. Any one of them makes the whole SMS UCS-2.
- Turkish operators reserve 5 characters, so the effective limits are 155 (GSM-7) and 65 (UCS-2).
- No maintained Go library does this (`warthog618/sms` is archived). Write our own small counter if we need one.

**İYS** (Law 6563 and its regulation)
- Commercial messages need prior consent recorded in İYS, and a platform must check consent before starting a send.
- Every message needs a free opt-out on the same channel, honoured within 3 business days.
- Purely transactional notices are exempt.
- Design consequence: re-check consent right before sending, not only at approval.

**Email bulk-sender rules**
- Gmail (≈5k/day): SPF, DKIM and aligned DMARC; RFC 8058 one-click unsubscribe; spam rate under 0.10%.
- Outlook.com (> 5k/day): SPF/DKIM/DMARC must pass since 2025-05-05.
- Add the `List-Unsubscribe` and `List-Unsubscribe-Post` headers from day one.

**Providers differ in how they signal throttling**

| Provider | Signal |
|---|---|
| Resend, Netgsm, Bird | 429 + `Retry-After` |
| Twilio | 429 with code `20429`; `Retry-After` only "if present" |
| Mailgun | `X-RateLimit-Reset` in Unix milliseconds |
| Vonage SMS API | in-body status `"1"` |
| AWS | HTTP **400** `ThrottlingException` |

Adapters must normalise these, and our mock should exercise several of them.

**Idempotency**
- Only Resend (`Idempotency-Key`, 24 h), Telnyx and Bird have a real idempotency key; Brevo has a short-TTL key in the body.
- Everyone else needs our own dedupe.
- Store the provider's message ID at send time so incoming delivery reports can be matched to the right message.

**Tooling**
- Mailpit's webhook allows 1 call/s by default (excess is dropped); set `MP_WEBHOOK_LIMIT=0`.
- Mailpit keeps 500 messages by default (`MP_MAX_MESSAGES`), and its chaos feature only injects SMTP errors.
- LocalStack needs an auth token since 2026.03.0, so it's unfit for an offline compose.

**Free tiers** (verified 2026-11-22)
- Resend: 100/day and 3,000/month; without a domain it sends only to your own account inbox.
- SendGrid: the free plan was retired in May 2025 (now a 60-day trial).
- SES: no free tier. The sandbox sends only to verified recipients, 200/day.

---

## Claude API notes

Source: the `claude-api` skill, model table cached 2026-10-06. Re-check against the skill before writing code (rules §7).

- **Go SDK:** `github.com/anthropics/anthropic-sdk-go`. Go also has a beta Tool Runner (`client.Beta.Messages.NewToolRunner`), but we own the loop (rules §7).
- **Default model `claude-opus-5-5`** ($4 / $20 per MTok):
  - Thinking can't be disabled.
  - The effort default is **`medium`**, so set it explicitly.
  - Forced `tool_choice` (`any`/`tool`) returns **400**. Use `auto` plus `strict: true` tools, or structured outputs.
  - Assistant prefill isn't supported.
  - Handle `stop_reason: "refusal"` (with `stop_details`). The server-side `fallbacks` option exists (beta).
- **Structured outputs:** use `output_config.format`; the old `output_format` is deprecated. Strict tools need `strict: true`, plus `additionalProperties: false` and `required` in the schema.
- **Streaming with client tools:** set `eager_input_streaming: true` on each tool. Validate partial and final tool input ourselves.
- **SDK retries:** 408/409/429/5xx are retried twice by default. Configure timeouts with `option.WithRequestTimeout`.

---

## Open questions

- **Q2 (design):** How do we stream structured content to the UI and still validate it? Advisor's suggestion: a strict `propose_campaign` tool with `eager_input_streaming: true`; stream its input to the UI, then validate the final JSON in Go. Verify against the `claude-api` skill before building.
- **Q3 (design):** Is "SMS ≤ 160 characters" counted in characters or GSM-7 septets? The Turkish letters ş, ğ and ı aren't in GSM-7. Current plan: enforce 160 characters as the spec says, and show the encoding and segment count as extra information.
- **Q4 (user, later):** Which inbox goes on the UAT allowlist? Without a domain, Resend can only deliver to the Resend account owner's address anyway.
- **Resolved 2026-11-22:**
  - Deadline: the user tracks it.
  - Domain: none for now (Resend's own-inbox mode).
  - UAT SMS: stays mock, so no Android gateway is needed.

---

## Lessons & experiences

- **2026-11-22: Research agents are thorough but slow.** Three broad research prompts took 64, 72 and 109 minutes and about 1.27M subagent tokens in total.
  - Next time: narrower scopes (fewer providers per agent) and a word cap per section.
- **2026-11-22: Spot-checks pay off.** All six decision-critical claims held up, but one material catch was missed: iletiMerkezi's free sender delivers a *fixed* test text, not ours.
  - Lesson: for anything a recommendation rests on, ask the agent what the end user actually *gets or sees*, not only the feature name.
- **2026-11-22: Confirm the user's mental model before designing.** I proposed a separate fake-provider server copying Twilio's and Resend's APIs. The user meant something different: our own SMS and email services, each with a mock mode and a prod mode.
  - Lesson: when an option label names a vendor ("Twilio + Resend"), spell out whether we *use* it or *imitate* it.
- **2026-11-22: The advisor earns its keep on topology.** The Fable review took 2 minutes and changed the design: River instead of a separate broker plus outbox relay, three binaries instead of five, and no batch endpoint.
  - Two of its points conflicted with the user's explicit requirements (dropping the customer-lookup tool, dropping the Twilio driver). They went to the user instead of being adopted silently.
- **2026-11-25: The advisor's second pass caught real defects in the plan, not just matters of taste.** It took 5.5 minutes. The findings:
  - The pacer would have burned slots on messages later skipped for consent.
  - Slots reserved before a 429 would have fired into a paused provider.
  - Sleeping until an absolute DB timestamp would have broken under clock skew.
  - River-based mock lifecycle jobs would have doubled the write load of the system under test.
  - "±2% at 100/s" with random 429s was an assertion that couldn't hold.
  - "A unique index proves no duplicates" proves nothing about the sender.

  All adopted (plan revised 2026-11-25). The lesson: ask the advisor specifically *what a skeptical reviewer would reject*.
- **2026-11-22: The rule stays.** Research goes to Sonnet subagents with a mandatory source URL per fact and an UNVERIFIED flag for the rest. The orchestrator re-checks the facts a decision depends on and records the checks in a verification log.

---

## Log

- **2026-11-28 — The demo account is Zeynep; the demo sign-in is pre-filled (D-029).**
  - **DM1a (Go):** `GET /v1/session/demo` behind `DEMO_SIGNIN_PREFILL` (compose default true; 404 when off; `no-store`; no log line; refused with `APP_ENV=uat`). Defaults `zeynep` / `Zeynep K.` in compose and `.env.example`; smoke asserts the endpoint through nginx. The local `.env`'s two demo-name lines were updated too.
  - **DM1b (web):** the sign-in page asks once, fills both fields only while empty, shows "Demo hesabı sizin için dolduruldu." and focuses the button; the landing's example marketer and recipient are Zeynep (SMS 116→118, subject 48→50; worst case 121 unchanged).
  - **Branding found in the main checkout** (BrandMark, favicons, OG image, manifest; not this session's work): committed as found at the user's request (`b9175e3`), then the merges went on top. Gates green with it.
  - **Incident (mine):** DM1a's brief said "run `make test`"; in a worktree `make test` → `web/scripts/npm.sh` → `npm ci` through the `node_modules` symlink, which emptied main's install. Restored with `npm ci`; **`npm.sh` now skips installing when `node_modules` is a symlink** (tested with a newer lockfile). Lesson: a worktree that shares a dependency tree by symlink must never run a target that reinstalls it; say so in every brief, and make the tool refuse.
  - **Verified on main (exit codes):** `make test` 0 (Go `-race` + 3,308 web), `make lint` 0, smoke vet 0, compose config 0. Real stack: the endpoint returns zeynep with `no-store`; a fresh browser opens sign-in filled, one click signs in as Zeynep K.; the Approve sheet signs "Zeynep K."; no "Elif" in any landing scene.

- **2026-11-28 — Typography and landing names (D-028, Gate A).** The user: the italic serif and the display face read as "AI slop"; the landing's `{{first_name}}` chips make no sense to a visitor.
  - **Gate A:** a specimen mock with three directions (`docs/design/type-v3/`, artifact https://claude.ai/artifact/3Unk2J7N6FBoRCUZSN4wFd). The user chose A (Newsreader + Hanken Grotesk, Plex Mono kept) and one **static** marked name.
  - **TY1:** new faces self-hosted per subset (`styles/faces.css`, latin + latin-ext); every italic and `font-stretch` removed; the marketer's voice is the upright serif with a signal rule. Bricolage, Instrument Sans and Instrument Serif uninstalled.
  - **LN1:** an opt-in `names` prop on `DpTape` (value in `<mark class="dp-name">`; the app keeps its tokens); the landing's lede, checklist, sign-off row and a caption say it in words.
  - **Orchestrator fixes from screenshots:** the landing hero was five lines (sized for the condensed face) → three; air between a mono eyebrow and a serif title with a dotted İ; Live state chips ("teslim edilemedi") wrap instead of clipping; one Turkish word ("ad") for the first name.
  - **Verified on main (exit codes):** web-test 0 (3,295), lint 0, type check 0, build 0; screenshots of the landing scenes and every app screen.

- **2026-11-28 — The UI is Turkish by default with an English switch (D-027).** User request: "make the UI in Turkish… a language option, default Turkish, English with a switch. Implement, validate and commit."
  - **Plan:** `docs/plan/i18n-plan.md` (core API, Turkish conventions, a glossary, file ownership); specs `docs/plan/tasks/I18N-1-foundation.md`, `I18N-areas.md`.
  - **I18N-1 (foundation):** a typed `defineMessages(en, tr)` core with no new dependency, the `TR | EN` switch (shell, sign-in, landing), locale-aware numbers and dates, the shell, ds components and server problem codes in Turkish. `src/test/setup.ts` runs every existing test in `en`; `englishLeftovers` flags English in rendered Turkish.
  - **I18N-2…7 in parallel worktrees:** Campaigns+Health, Compose, Review+Approve, Live+Message+Report, Landing, motion-module labels. Server sentences are translated by `code`, with the server's text as the fallback.
  - **Orchestrator review fixes (test-first):**
    - one word for the routing slip ("Yönlendirme fişi")
    - a saved draft's UCS-2 warning (draft.go's sentence) stayed English on Compose; it now falls back to Review's translator
    - the tape slot said `email` → "E-posta"
    - the CSS-drawn "stamp" caption → "mühür"
    - "İmzalar imzalamaz" → "İmzalanır imzalanmaz"
    - the landing's guarantees log line had drifted in English; restored
  - **Validation:**
    - Web tests 2,886 → 3,282, every pre-existing assertion unchanged; lint, type check and build exit 0.
    - A headless-Chrome CDP walk (signed in) of 12 screens: in `tr` the English scan went from hundreds of lines to data only (the English alternate copy, an SQL sample, a shell command); in `en` every screen's text equals the pre-i18n UI except the switch and timing data. A fresh profile opens in Turkish.
  - **Lessons:**
    - Labels drawn by CSS `attr()` are invisible to text-based tests and scans: grep `data-label=` and look at screenshots.
    - A real-browser diff of the English text against the original UI caught a drift that no unit test asserted.
    - Two servers wrote the "same" warning in different words (composer vs campaign api); a translation keyed only on one sentence shape missed the other.
  - **Not done (README):** rule validation errors, `failure_reason` and unknown codes stay English; the dev gallery is English.

- **2026-11-28 — A reviewer simulation and a requirements audit; extras B1, B3 and B4 approved, B2 skipped; a business-first UI redesign started.**
  - **Requirements audit** (Sonnet, static, shallow: 6 tool calls): every core requirement met. Blocking items: no git remote (DL1); no `ai-sessions/` (DL6); demo data not reset; README silent on the extra items.
  - **Deploy test from a fresh clone, no `.env`** (Sonnet, README and compose only, project `reviewer-sim`):
    - The cold build took 2m16s with no OOM, and the stack was all healthy 25 s later.
    - The example brief ran through the API to completed: 1,148 audience, 0 duplicates, busiest second 95.
    - A restart kept the seed idempotent.
    - Findings:
      1. the test DB port 55432 is hard-coded (it collided with ours, so `make test` from the clone was not run)
      2. `make test-unit` exits 2 without a DB
      3. the README doesn't list what `make test` needs on the host
      4. `localhost:3000/metrics` returns the SPA with 200
      5. there is no API or UI walkthrough
  - **Process note:** the demo stack had to be stopped for the deploy test (fixed project name, port and subnet). Its volume was kept and the stack restarted afterwards.
  - **The user, Gate B on the extras:**
    - B1 "schedule at approve" (fresh audience and consent at send time)
    - B3 "copy per recipient language" (tr + en, fallback to the primary)
    - B2 skipped
    - B4 CI goes with T19
  - **Running:**
    - T19: the five fixes + `.github/workflows/ci.yml`
    - UX2 (Opus): business-first UI research + new app mocks (Gate A), landing page excluded
    - the advisor's review of the B1/B3 design draft
  - **After the fixes:** a second deploy test from a fresh clone.
  - **Merged the same day:**
    - **T19:** the five fixes + CI (B4). `make test`, `make test-unit` without a DB and lint all exit 0. The smoke assertion and the CI run are unverified: `make smoke` would recreate the demo stack, and there is no remote.
    - **T21a:** the CRM count gains `languages` through `GROUPING SETS`, so the language rows add up to the totals. The 5k timing is unchanged; **100k is unmeasured** (it hit the statement timeout at load 30); re-measure on a quiet host.
    - **T20 (B1 backend):**
      - The advisor found 9 real defects in my draft (verified in the code and River's source). All are in D-023.
      - My review found one more, fixed test-first: a channel whose count failed for good after the other channel had promoted would have left the campaign `approving` for ever.
  - **A load flake fixed (orchestrator, test-only):** `TestRun_WorkerRoleMaterialisesAndSendsThroughItsServices` expected exactly 1 SMS pacer slot. The D-022 guard legitimately re-takes a late slot, so it now asserts ≥1.
  - **Host:** the load average stays ~30 even when idle (the Docker VM, StorageManagement, Chrome), so the demo stack's 3 s healthchecks time out ("unhealthy" while serving).
  - **UX2 mocks:** in the UX2 worktree, `docs/design/v2/` + `docs/research/02-business-ui.md`. Waiting on Gate A.
  - **Running:** T21b-1 (language storage + helpers). Next: T22 (composer) ∥ T21b-2 (PATCH/approve/materialise/sender/stats).
  - **B3 backend merged:**
    - T21b-1: storage + `CopyFor`/`UncoveredLanguages`/`ValidateAlt`.
    - T21b-2: PATCH tri-state alt copy, approval, materialise guard, sender per language, stats by language, sample preview per language. The orchestrator mutation-checked the preview test.
    - T22: four flat `alt_*` fields, prompt v2, the demo LLM, alt edits in the refine context.
  - **The live eval decided a rule.** The first run was 3/5: for English briefs, Haiku made Turkish the primary copy, which matches the user's "falls back to tr". D-024 was amended (the copy languages follow the audience; `primary_language` issue). The re-run was **5/5**, with every hygiene check ok (`docs/evals/2026-11-28-haiku-5-5-languages.txt`).
  - **Strict grammar:** propose with the 4 extra fields still fits.
  - **The cassette** was re-recorded (2 turns). A stale `cassette-turn-3.sse` had to be deleted by hand, because the recorder doesn't remove old turns (small follow-up).
  - **Seen once under load:** `TestWalkingSkeleton` ("the reconciler had to recover messages"). Callbacks arrived after the reconciler; 2/2 on re-run on both the branch and main.
  - **Open:** `GET …/proposal` (Reset to Claude's draft) doesn't return the alt fields yet; goes into the FE task.
  - **Gate A (D-026):** the user kept the current UI. The v2 mocks and research are kept as a record. "System" was renamed "Health". Extras: people reached + estimated vs actual only.
  - **T23 merged:**
    - stats `people` (distinct targeted/sent/delivered; 65 ms on 100k)
    - `scheduled_audience`
    - `/proposal` returns the alt fields (closes the open item above)
    - the recorder removes stale cassette turns
  - **FE9 merged (scheduling UI + Health):**
    - 2,766 web tests; 28/33 hand mutants killed, the rest equivalent or redundant
    - real stack: a schedule started on its own and completed with 0 duplicates; a cancel returned a draft
    - the list summary has no `version`, so cancel reads the campaign first (two requests; accepted)
  - **FE10 merged (language UI + people + estimate):**
    - 2,886 web tests; 23/23 mutants killed
    - real stack on Haiku: split 1,041 tr / 105 en; the English person previewed the English copy; the report showed 1,045 people and a language split that sums to the channel totals
    - Nit: the main SMS counter counts the previewed person even when they get the English copy.
  - **Verified on main (exit codes):** `make test` 0 (Go `-race` + 2,886 web), `make lint` 0. `web/node_modules` on main had been emptied (the FE worktrees used symlinks); `make web-install` restored it.
  - **Running:** deploy test #2 from a fresh clone of `ef3fe69` (the demo stack was stopped, its volume kept).

- **2026-11-28 — FE3a merged (sign-in); a real campaign through the stack with Claude Haiku 5.5.**
  - **FE3a:**
    - `safeNext` (no open redirect; 28 cases plus browser checks)
    - the 401, 429-countdown (deadline-based), unreachable-server and `reason=expired` states
    - already signed in → redirect; one POST per submit; empty fields don't count as attempts
    - 25 hand mutants, the survivors killed or justified
    - real-browser run incl. a real 429
  - **Verified on main (exit codes):** web-test 0 (2,623 tests), web-lint 0, web-build 0.
  - **Open, noted:** the DEMO tag can't show on `/signin`, because `/v1/app` needs a session. The help line names `.env` keys (kept as approved; the user will restyle).
  - **Real stack with `.env` (`LLM_MODE=anthropic`, Haiku):**
    - the example brief composed in 9.0 s (4 steps, 92 streamed draft events), with the right 3-condition rule and Turkish copy with `{{first_name}}`
    - audience 1,148 (980 SMS / 878 email / 811 both)
    - approved → completed; 0 duplicates; provider busiest second 93/93
  - The stack is left up for the user to try.

- **2026-11-28 — The live Claude eval ran: the first run found a real defect, fixed; 5/5 on Haiku 5.5. FE3a started.**
  - **The user:**
    - put the key in `.env.example` (tracked). It was moved to `.env` (gitignored, 600) and `.env.example` restored; the key was never committed or printed.
    - Tests use `claude-haiku-5-5`, and Sonnet 5.5 only for semantic or reasoning checks. `.env` sets `LLM_MODEL=claude-haiku-5-5` locally; the product default stays Opus.
    - The sign-in mock is approved ("I will change it later").
  - **The defect:** with all 5 tools strict, every request got a 400, "The compiled grammar is too large", on Opus, Sonnet and Haiku alike. The rule schema appears in 3 tools.
    - Probes (400s cost nothing): propose (+ find, ask) strict fits; count+sample fits; propose+count doesn't.
    - The user chose "strict on propose only". It is test-first, pinned by `TestTools_StrictOnlyWhereTheGrammarFits`, with the tools golden updated. D-015 amended.
  - **`make eval` (Haiku 5.5, `LLM_THINKING_MISMATCH=error`):**
    - 5/5 briefs, 1 repair in all.
    - Hygiene all ok: no input transformations, cache reads from turn 2, the stored history byte-identical.
    - $0.007. Saved in `docs/evals/2026-11-28-haiku-5-5.txt`.
  - **`make record-cassette` (Haiku):** a 3-turn real stream ending in a proposal. Scrubbed (no key; message ids replaced). Its cassette test passes.
  - **Verified (exit codes):** Go suite `-race` 0, lint 0.
  - **Resolved from the T9b "unverified" list:** system content as an array; strict + eager + effort together; the 1h cache. All accepted by the live API (the zero-argument tool input was not exercised).
  - **Lesson:** the API's grammar limit for strict tools isn't in the skill docs. Only a live request found it, so run the live path early, even for a few cents.

- **2026-11-28 — T12b merged (load proof Part C: beyond the cap). Harness and docs only.**
  - **R1:** k6 0.58.0, open-loop, on the compose network. The SMS service alone sustained 2,000 req/s (p99 84 ms; 3,000 with a pool of 40). The limit is its 10-connection pool. Replays cost more statements than first sends (G9).
  - **R4:**
    - The first limit is the pacer's hot row, at ~135 msg/s per channel. Throughput fell to 74–79% of target at cap 200, 8–10% at 300, and <1% at 1,000 and 5,000. That is a collapse: about 2.5 refused reservations per message, and stale clocks under the lock queue (G1, G2).
    - S1, S2, A2 and F4 held in all 12 completed runs.
  - **The prototype (throwaway, not merged):** group slot reservation + a NOTIFY gate. Cap 300 went from 8% to 89% of target.
  - **The next limits:** a NOTIFY that takes a database-wide lock at commit (G3), and the commit path. 18 commits per message, refuting the plan's "~3" (G7).
  - **Replicas made it worse on this VM** (G8).
  - **Overload uses up River attempts** (G4: `pacer_unavailable` after 6 attempts). The api goes unresponsive when the DB is saturated (G5). One River rescuer deadlock was seen once (G6).
  - **Cut:** 5,000/s, replica gains, and the 50k audience above 100/s. All listed in C8.
  - **Orchestrator fix in review:** inconsistent commits-per-message figures in C0 and C7.
  - **Verified (exit codes):** harness tests 0, lint 0, compose config 0; product code untouched.
  - **The user, 2026-11-28: "the current architecture is fine, no need to overengineer it."** The scaling fixes are not built; they stay documented in Part C7 and the README as the path to 10×/50×. The candidates:
    - group slot reservation + `clock_timestamp()` inside the reservation
    - a NOTIFY gate
    - G4: overload shouldn't consume attempts
    - the messaging pool at 40

- **2026-11-28 — T12a-3 merged: F1 fixed and re-measured; the load proof is complete at the cap.**
  - **F1 fix:** `rereadAt` is now taken before the re-read query. `MaxStartsPerWindow` has no rtt term (94 at the defaults, pinned). A red test advances the clock during the re-read.
  - **F4:** `sender_breaker_pauses_total{channel}`.
  - **Re-run** (R3 ×2, R5 sms-service + api, R2 ×2): the sender's busiest window was 93 against 94 in all 6 runs, the provider's at most 95. 0 duplicates, 0 failed. The probe's worst re-read rtt reached 135 ms, which the old formula would have needed a bound of 106 for.
  - **F6 (the mock, not the product):** after a backward clock step of 100 ms or more, the mock's limiter refuses one request. It caused one 429 per channel in R2 run 1 and failed `R2.clean`; a second R2 run was clean. Optional fix: treat a backward step as a full bucket.
  - **The consent tail:** one SMS was stamped 906 ms after a withdrawal (within the 1.5 s bound). Both the README A2 row and the load doc now state the bound.
  - **Verified on main (exit codes):** Go suite `-race` 0, lint (load, smoke, live tags) 0.
  - **Docs:** the README status, the S1 and A2 rows, a new "Under load" section and the limits. D-022 amended (where the local time is read; the breaker metric).
  - **Not re-run on the final pacer (marked "before F1" in the doc):** R2 run 3, R5 worker, R6. They don't exercise the changed line any differently.

- **2026-11-28 — T12a-2 done (the full matrix on D-022's code, committed on `task/T12a2`); one claim failed; T12a-3 started.**
  - **9 full-size runs, ~906k messages:** 0 provider windows over 100 per channel (busiest 97). 0 duplicates, 0 failed, 0 `status_unknown`; every run completed.
  - **The breaker works:** a 10 s SMS-service kill produced 5 not-sent calls and a paused channel. No River job went past attempt 1, and the provider's busiest second was 93 (141 before).
  - **The guard works:** 7,359 late slots given up and 4,009 stale sends re-taken in the 3 clean runs. Cost: 2–3% throughput.
  - **F1, the failed claim:** the sender bound exceeded 95 under CPU starvation (98 in R3, 97 in R5-api). `rereadAt` was stamped after the re-read's answer, so worker scheduling delay went uncounted. Fix (orchestrator, inside D-022): stamp it before the query. The estimate can then only err late, and the bound is 94 whatever the round trip.
  - **F2:** consent is re-checked before the slot wait, so the lag is ≤ ~1.5 s (0.53 s at full size; the same before T18). The assertion's grace is now 1,500 ms. README to state the bound; İYS allows 3 business days.
  - **F3:** whole-system silences of 0.3–0.5 s happen at load 11–21. Not the checkpointer; absorbed by the guard.
  - **F4:** breaker pauses had no metric; T12a-3 adds one.
  - **F5:** a message hit by an outage is retried behind the backlog (~400 s later). Documented.
  - **Lesson:** a bound "by construction" is only as good as where each clock reading is taken. Stamp the local reading before the remote one, so the error falls on the safe side.

- **2026-11-28 — T18 merged (D-022: the send-time guard + the outage breaker); the full load re-run started.**
  - **T18:**
    - `pacer.Wait` returns a `Slot` (the re-read lateness + local time). The sender re-judges it right before the request, after the mark-sending commit: >30 ms late → a fresh slot, or revert + snooze.
    - `MaxStartsPerWindow` = 94 at the defaults (rtt 3 ms), pinned and property-tested; worst pattern 93.
    - `NotSentError` for dial failures (300 ms dial timeout; only while our ctx is alive; errors after `GotConn` stay unknown-outcome).
    - The breaker: pause 1 s doubling to 10 s; failures admitted together count once (a generation counter); a half-open probe; reset only on accepted/replayed; no River attempt used.
    - Postgres `max_wal_size=4GB`, `checkpoint_timeout=15min`.
    - The paused-label fix.
  - **Verified on main (exit codes):** Go suite 0, lint (load, smoke, live tags) 0, web-test 0.
  - **Cost noted:** a failed probe or a late-guard revert each count one of the message's 30 tries. Bounded, and documented in `breaker.go`.
  - **T12a-2 running** (the full matrix with the new assertions, before/after in the doc).

- **2026-11-28 — S1 fix approved (D-022); T18 dispatched.**
  - **The advisor's design review corrected my candidate:**
    - **The guard carries the re-read's lateness forward on the monotonic clock** (no extra DB query, no skew), which gives a provable sender bound of ≤ 94 starts/s/channel.
    - **A short dial timeout alone would burn more River attempts during an outage.** So a dial failure is classified "not sent" and becomes a channel pause with no attempt used, plus a half-open probe.
    - **The Postgres WAL settings are hygiene, not the fix.**
    - **Headroom stays 0.10.**
  - **Verified:** the dial timeout is 5 s and the request timeout 10 s (the load doc said "5 s client timeout"; T18 corrects it).
  - **The user approved the recommended design.**
  - **After T18:** the full T12a matrix re-run on the fixed code, then T12b.

- **2026-11-28 — T12a merged: the load-proof harness found two S1 defects.**
  - **Built:**
    - `test/load` (tag `load`), `make load-*`, `compose.load.yml` (a 100k seed)
    - `docs/load-testing.md` + raw data
  - **Negative controls all tripped:** a 130/s breach, a hand-posted duplicate, an untagged row, a wrong campaign id.
  - **R2 ×3 (~110k messages each):** S2, F4 and A2 held. 0 duplicates; every provider row reconciled; one attempt row per message; consent withdrawals of ~610 customers mid-run with 0 violations.
  - **D1 (S1 breached in 2 of 3 clean runs):**
    - The busiest window at the provider was 101–102, confirmed by the sender's attempt series.
    - Mechanism: ~130 ms stalls in both channels at once, after the pacer's late-slot check (likely Postgres WAL checkpoints, logged "too frequently"). A stall `s` adds ≈ 90·s sends to a window.
    - Headroom 0.20 (one run) gave a margin of 13.
  - **D2 (small probe):** SIGKILL of the SMS service for 10 s left requests hanging in connect until the 5 s timeout. They were delivered together on return: 141 in one second at the provider. No message failed (the retry budget covers ~30 s).
  - **Costs:**
    - D-020's attempt write is +0.107 ms per transition statement (about 1% of a core at 90/s per channel), 179 B per row.
    - The pacer costs ~1.7 River snoozes per message (for T12b).
  - **Observation:** `pacer_snoozes_total{reason="paused"}` is mislabelled (`PausedUntil` is clamped to now).
  - **R6 (small campaign, 990 viewers):** all completed; snapshot latency p95 35 ms; nginx all 2xx.
  - **Not yet at full size:** R3 and R5. They wait for the fix.
  - **Next:** the fix design. The advisor is reviewing my candidate:
    - a re-check after the mark-sending commit
    - Postgres WAL config
    - a short dial timeout
    - a per-channel circuit breaker via the shared pause
    - then the user's decision, an implementer, and the full matrix re-run.

- **2026-11-27 — The user's answers: UAT skipped (D-021); session exports via `/export`; T12a running.**
  - **UAT:** "Skip UAT, document it". Recorded as D-021; the README "Not done" carries the plan. T11 is dropped.
  - **ai-sessions (DL6):** the user runs `/export` at the end (this session and any others) into `ai-sessions/`. The orchestrator scans and scrubs keys, emails and phones, and shows the changes before committing.
  - **T12a** has the machine to itself. The host baseline is the Docker VM at ~96% CPU (the other project's containers + the test Postgres) and macOS StorageManagement at ~80%. That is recorded per run.

- **2026-11-27 — FE7 merged (the campaign report); every screen except sign-in is built.**
  - **FE7:**
    - six claims, each with its number and source (the cap per channel at the provider, one final state, duplicates across retries, consent at send, reports applied)
    - headline tiles; a print run per channel; the shared throughput chart (moved to `views/shared/`); not delivered by reason with a drawer; the drafting runs
  - **Real runs:** default faults, then 429 and 5xx at 5% + 2% lost acks (251 retries, 129 × 429, 8 replays, 0 duplicates). All claims green; busiest second 84/s.
  - **What the 5% 429 run shows:** every 429 pauses the channel for Retry-After (≥1 s), so throughput falls to ~14/s average. That's correct provider semantics, and worth a line in the load report.
  - **FE7 found on the real stack and fixed test-first:**
    - a same-millisecond tie put "accepted" after the lost answer
    - an `approving` campaign said "Nothing was queued"
  - **Rulings (orchestrator):**
    1. **"sent" = accepted by a provider** (accepted + delivered + undelivered). One shared `sentOf` in `views/shared/counts.ts`, pinned across Live, Campaigns and the report.
    2. **The reports claim says "applied"** (signed callbacks + the reconciler), not "verified".
  - **Orchestrator follow-up, test-first:** the inspector labelled reconciled reports "signature verified". They now say "found by the reconciler".
  - **Backlog:** a `code` filter and a min-attempts filter on the messages list (the report's reason drawer pages client-side; no "inspect a retried message" link yet).
  - **Gates on main (exit codes):** web-test 0 (2,343 tests), web-lint 0, web-build 0.
  - **Next:** T12a alone on the machine (quiet), then T12b.

- **2026-11-27 — FE8 merged (the landing with a lazy three.js audience).**
  - **The story:** the approved scroll story with example data (asserted consistent). The 5,000 customers are a three.js point cloud lit by channel, plus ring/flash at sign-off and leave-on-send.
  - **three 0.187.0** is exact-pinned and only in the lazy `sceneKit` chunk (129.6 KB gzip). `check-lazy-three` in the build enforces it.
  - **Fallbacks:** reduced motion, no WebGL, an import failure and phones all fall back to the 2D constellation.
  - **Measured:** 60 fps on a scripted 8 s scroll (p95 16.7 ms).
  - **Landing initial JS** is 83.7 KB gzip (entry 43.1 + landing and shared design-system chunks 40.5). That is ~10 KB over my "shell + 30 KB" budget; the overage is shared design-system code the app screens reuse. **Accepted.**
  - **FE8's `make up` hit a container-name conflict** with FE7's stack (the shared Compose project again). FE8 verified against its own nginx container on port 3100 instead.
  - **Orchestrator copy fix:** the landing said "100 messages a second per channel". It now says "at most 100", with the pacer aiming below the cap.
  - **Gates on main (exit codes):** web-test 0, web-lint 0, web-build 0 (both bundle checks ok).

- **2026-11-27 — T17 and FE6 merged; a red `make test` on main found and fixed; FE7 started.**
  - **Process defect (mine):** `make web-test` had exited non-zero on main since FE5. Every test passed, but vitest counted 7 unhandled rejections: `AppShell.test.ts` answered `/v1/campaigns/{id}` with the list shape, so the real Review/Approve views threw.
    - My merge gates grepped the pass count and never looked at the exit code. T17 reported it.
    - Fixed on main (a 404 for single-campaign routes); FE6 had made the same fix and the merge kept theirs.
    - **Lesson: every gate is judged by its exit code.** All gate commands now print `exit $?`.
  - **Process incident:** T17's `make smoke` recreated FE6's running demo stack, because all worktrees share Compose project `campaign-composer` (fixed name, subnet and port).
    - Mitigation: implementers check the project's `working_dir` label before `make up` and wait rather than tear down.
    - A per-worktree project name would also need a distinct `WEB_PORT` and `PUBLIC_SUBNET`.
  - **T17:**
    - `non_gsm_names` from the CRM; its SQL predicate is built from `content.GSMChars()` and agrees with `AnalyzeSMS` on ~19.5k generated names (NFC-normalised regex: 75 ms vs 233 ms with `translate`).
    - The worst case uses a `ş` stand-in when such names exist; unknown means UCS-2 is assumed.
    - The too-long message reports the larger measure.
    - 409 `composing` on PATCH/approve.
    - The sample seed is id + a hash of the normalised rule.
    - **`GetCampaignForUpdate` → `FOR NO KEY UPDATE`**, proven with a `lock_timeout` test (lockers still take turns).
  - **FE6:**
    - Live: stream, polling only while moving and visible, server-only tallies, conveyors on the real `pacing`, a by-state drawer, a throughput chart with cap/target, an event log from observed changes only.
    - Inspector: the attempt-log receipt (503 → same key → "replayed", 0 provider sends).
    - 2,140 web tests; 160+ mutants.
    - Real run: 6 × 429 pauses, ~35 × 5xx retries, 2–3 replays, duplicates 0, provider's busiest second 92–93/s.
  - **Verified on main (exit codes):** Go suite 0 (load 44), lint 0, web-test 0, web-lint 0, web-build 0.
  - **Carried into FE7:** the inspector timeline in strict time order (`accepted_at` in the lost-ack case is the provider's original acceptance, during attempt 1); the `unavailable` cause labelled "5xx or unreadable answer".

- **2026-11-27 — T16 merged (the attempt log, D-020); T17 and FE6 started.**
  - **T16:**
    - `message_attempts` is written by `TransitionMessage` in the **same SQL statement** (a CTE) as the state change, and recorded even when the transition is refused.
    - Numbered by the message's own attempt counter. **River's `JobSnooze` puts the attempt number back** (v0.51.2 `job_executor.go:453`), so River numbering would have dropped the acceptance row after a 429. The e2e proves it.
    - Served as `attempt_log` on the message detail (`attempts` stays the integer); stats `retries_by_cause`/`replays`/`reports`/`timing` in one snapshot.
    - `last_proposed` (sticky), `pending_question` (kept until replaced; hidden while composing), the brief editable until a conversation exists.
  - **Real stack:** 1,853 messages / 1,894 attempt rows, rows == `messages.attempts` everywhere; the stats causes match.
  - **Verified on main:** full suite (`-race`), lint 0, 1,895 web tests.
  - **Cost:** stats at 100k rose from 152 ms to ~255 ms. Smoke warm runs were 22.7–23.7 s, the same as before (T12 measures properly).
  - **T16 found:** the attempt FK takes `FOR KEY SHARE` on the campaign row, which conflicts with `GetCampaignForUpdate`'s `FOR UPDATE` held through materialise pages. Added to T17: `FOR NO KEY UPDATE` (same serialisation among lockers, no conflict with the FK's key-share), proven with a `lock_timeout` test.
  - **Observed, not a bug:** a message can end `delivered` with only a failed attempt recorded (the ack was lost and the report arrived before the retry ran, which then found it finished).
  - **Running:** T17 (backend correctness) and FE6 (Live + inspector).

- **2026-11-27 — FE5 merged (review/edit + approve); T17 spec from FE5's findings.**
  - **FE5:**
    - server-check counters (debounced, latest wins, aborts)
    - preview as sample recipients
    - rule chips via check + versioned PATCH
    - a word diff against Claude's proposal; a reset that doesn't save
    - a Continue gate (ok + saved + no `no_rule`/`no_copy`)
    - the sign-off sheet from the API; a labelled pacing estimate
    - stamp and press from the live stream
    - ~90 mutants; 1,895 web tests; real-stack e2e with screenshots (an over-limit SMS caught by the server, fixed, saved, signed, sent, a 429 pause in the press log)
  - **FE5 found its own bug:** the stamp landed at the 202, before the signature finished drawing.
  - **FE5's backend findings → T17:**
    1. **The worst-case render uses an `x` stand-in.** A GSM template sent to names with ş/ğ/ı/İ is really UCS-2, so parts and segments are under-counted. C1 characters are unaffected. Fix: the CRM counts non-GSM names, and the worst case uses an `ş` stand-in then.
    2. **The too-long message counted the fallback render** (204) while the counters showed the worst case (206). Report the larger.
    3. **PATCH/approve answer `conflict` for a live compose lease.** Add the real `composing` code.
    4. **The sample seed included the version,** so every save reshuffled the preview people. Key it on the rule.
  - **Not implemented and noted:** the RFC 8058 one-click List-Unsubscribe header and an opt-out route (the 2026-11-22 domain notes said "from day one"; İYS requires a same-channel opt-out). The FE5 sheet no longer claims it. A candidate T18, or the README's Not done.

- **2026-11-27 — Specs FE6, FE7, T12a and T12b written; the advisor reviewed T12 and found defects that would have made the load proof unsound.** Verified by the orchestrator in the code.
  - **The provider stamps `accepted_at` after the mock's latency sleep.** With faults on, its S1 window measures jittered stamps, not arrivals. R3 uses a constant latency, and `message_attempts.started_at` is the arrival-side series.
  - **Vacuous passes:** a wrong `campaign_id` returns zeros and every assertion passes.
    - Fix: assert provider accepted == app messages.
    - Add a deliberate breach (rate 130 vs assert 100) and a hand-posted duplicate. Both must trip the harness.
  - **The "clean" run wasn't clean:** the 120/s limiter (burst 12) can 429 bunched slots. R2 raises `MOCK_RATE_LIMIT` and asserts `limiter == 0`.
  - **Consent (d) was unmeasurable:** the CRM keeps no history. It is now a real test: revoke a 1% subset mid-run and assert no send after T_rev + G.
  - **Likely real weakness (to be measured, not assumed):** a 10 s provider outage vs 6 attempts with full jitter from a 1 s base. Only 429 pauses a channel, so messages may fail with `provider_unavailable`.
    - R5 asserts 0; a non-zero count is a stop-and-report defect.
    - The candidate fix: pause the channel on consecutive connection failures (a circuit breaker).
  - **R6 at exactly the hub cap (1,000)** → 990 viewers. nginx `worker_connections` may bind first.
  - **T12b:** at higher rates the first "limit" would have been our own config (64 workers × 500 ms horizon ≈ 115/s; the connection budget). The configuration now varies coherently, R4 is capped at 70% of the provider's saturation, and costs are isolated with `pg_stat_statements` and a `synchronous_commit=off` variant.
  - **Lesson (third time):** ask the advisor "which assertion could pass while the property is violated". Test plans need the same skepticism as code.

- **2026-11-27 — T15 and FE4 merged; D-020 approved (a record of every send attempt); FE5 and T16 started.**
  - **T15:** the CRM counts `both` (the true SMS∩email overlap), carried through client, composer events, the count tool result Claude sees, the stored audience (null for older rows), the funnel steps and the web types.
    - The legend shows Both/SMS only/Email only/No consent only with a real `both`.
    - Measured on the demo stack: true overlap 809 vs the old lower bound 708.
    - `GET …/proposal` and `GET …/runs` (no text in runs).
    - Prompt and tool goldens are byte-identical.
  - **FE4 (Compose):** a pure reducer from events to state; slip by `seq`; audience before copy; tapes per field; repair note and ladder; a proposal panel from the server's numbers only; funnel with narrowest and without-counts; sample; refine/answer; Stop; every failure frame.
    - crm down: watched every 5 s, retry offered, never automatic. Verified for real: 6 s with crm back, 0 extra compose requests.
    - In demo mode nothing is labelled Claude. A TS port of `DescribeCondition` is tested against Go's table.
    - 1,618 → 1,644 web tests after the merge.
  - **Orchestrator follow-up (test-first):** pass the CRM's `both` to the constellation. The fixtures default `both` to 900 (not the bound 786) so tests can tell real from derived. Also fixed FE4's fixtures for T15's required field.
  - **Verified on main:** full Go suite, lint, 1,644 web tests, build, smoke PASS.
  - **FE4 couldn't produce these with the demo LLM:** refusal, repairs exhausted, 409 and a cut stream. They are rendered through the real UI with a scripted stream (screenshots `shot-20-*`).
  - **D-020 (user, Gate B):** a `message_attempts` table, written in the same transaction as the attempt's state change. It makes per-message receipts and per-campaign retries-by-cause real.
  - **T16 (running):**
    - D-020, plus stats `retries_by_cause`/`replays`/`reports`/`timing`
    - a sticky `last_proposed` (Reset to Claude's draft survives a question run)
    - `pending_question` on the campaign view (survives a reload)
    - a brief editable until a conversation exists
  - **FE5 (running):** review/edit and approve.

- **2026-11-27 — T14 merged (UI contract additions + compose cancel); T15 and FE4 started; FE5 spec written.**
  - **T14:**
    - the list summary gains `failure_reason`/`channels`/`has_rule`, computed in SQL with no copy text
    - `step.seq`: a dense per-run ordinal, shared by start and end
    - snapshot `pacing`: per enabled channel, approving/sending only; a read failure → null + `live_pacing_read_errors_total`
    - `/v1/app` `customers`
    - `POST …/compose/cancel`: 202 + `done{end: canceled}`; the draft unchanged; the lease released; 409 when idle or in the persist window
    - `domain.EnabledChannels` (moved from api)
  - **Verified on main:** full Go suite (`-race`), lint 0, 1,268 web tests.
  - **Known limit:** cancel works only in the process that holds the run (one api process in compose). Commented and in the report.
  - **FE2c's legend bug, found by the orchestrator:** "Both" was `sms + email − total`, a lower bound, because the CRM's total includes people with no consent. T15 has the CRM count the true overlap.
  - **T15 also adds:** `GET …/proposal` (from `composer_conversations.last_proposal`: Reset to Claude's draft + the diff) and `GET …/runs` (per-run turns, repairs, tokens, failure code; no text).
  - **FE5 spec:** review/edit with the server's `check` (debounced, latest wins), versioned PATCH, diff/reset, sign-off with a pacing estimate from `/v1/app`, approve and stamp, meters fed by the live stream.
    - `{{city}}` is left out: only `first_name` is allowed.
    - B1/B2 are left out.

- **2026-11-27 — FE2c and FE3b merged; the user's answers; T14 started.**
  - **The user:**
    - The sign-in mock: "Not yet, I'll review it later". FE3a waits.
    - The live eval: "I will put the llm key later on". `make eval` / `make record-cassette` wait for the key in `.env`.
  - **FE2c:** follow modes appended beside the untouched replay code (only two import lines changed).
    - The conveyor never shows more than the server reported, asserted at every frame, including 100 seeded random sequences.
    - Tape lag ≤ 1.5 s; tear-and-reprint on a repair.
    - A dev-gallery Streams section; the SMS counter reads plain numbers.
    - ~80 mutants checked.
  - **FE3b:** the Campaigns home and the System screen.
    - Headline tiles only from API data; mock tiles without an API are left out and listed.
    - Live rows (≤3 streams); System polling every 3 s while visible; a read-only environment indicator with a mode-mismatch warning (F6 safety).
    - The screenshots match the mocks; one caught a real 429 pause on email.
    - 38 mutants killed.
  - **Verified on main:** 1,259 web tests, lint, build (gallery absent).
  - **FE3b corrected my spec:** `approving` means signed off and being queued, not "needs your signature". "Needs you" = a draft with an audience and no compose lease (one predicate in `rows.ts`).
  - **T14 (running)** closes the contract gaps the implementers reported:
    - list summary `failure_reason`/`channels`/`has_rule`
    - a compose `step.seq` (parallel calls of one tool collided)
    - live snapshot `pacing` (the conveyor jam needs a real pause signal)
    - `/v1/app` `customers` (the constellation population before a rule exists)
  - **Before submission:** reset the demo data (`make smoke-clean`). The screenshot runs added test campaigns (one named "x").

- **2026-11-27 — T9b merged (Anthropic client); a Docker build OOM found and fixed; FE3b started.**
  - **T9b:** `internal/composer/llm/anthropic` on `anthropic-sdk-go` v1.84.0 (beta namespace). Every advisor amendment is applied:
    - errors classified by type first
    - `Raw` built by index, with stdlib escaping, so the SDK's re-encode is a no-op (proven with `<`, `&`, U+2028)
    - no env autoload, plus `WithoutOpenTelemetry` (the SDK sends trace headers if a global tracer exists; found by the implementer)
    - the caller's ctx vs the SDK timeout
    - `LLM_TIMEOUT`, `LLM_THINKING_MISMATCH`
    - `make eval` / `make record-cassette` refuse to start without a key; not run
  - **Skill vs SDK differences found:**
    - `role: system` content is an array of text blocks in the SDK (the docs show a string)
    - `NewBetaToolResultBlock` always sets `is_error`
    - `WithoutEnvironmentDefaults` and `WithoutOpenTelemetry` aren't in the skill's Go docs
  - **Unverified until the first live run:**
    - that the API accepts system-message content as an array
    - `strict` + `eager` + `effort` together
    - the 1h top-level cache with the 1h marker
    - the zero-argument tool input
  - **Merge:** conflicted with T13 in `cmd/app/api.go` and `go.mod`; resolved by hand. Full suite (`-race`), lint and `-tags live` vet/lint are green.
  - **Docker build OOM (found by the orchestrator's smoke re-run):**
    - The SDK's main package (~150k lines) peaks at **2.1 GB** to compile.
    - Every image compiled all three binaries, in parallel, so a 3.8 GB Docker VM killed the compiler.
    - **Fix:**
      - per-binary build stages (only `app` compiles the SDK)
      - a locked BuildKit Go cache mount (one compile at a time)
      - `GOMEMLIMIT=1200MiB` + `-gcflags=<sdk>=-c=1` for the SDK (measured **1.48 GB**, +20 s)
      - the README states that Docker needs ~3 GB
    - Smoke PASS after the fix.
  - **Lesson:** re-run the full Docker path after adding a dependency. Unit gates can't see build-time memory.
  - **FE3b running:** the Campaigns home and the System screen, with the rule "never show a number the API didn't give".

- **2026-11-27 — T13 and FE2b merged; FE2c started.**
  - **T13 (insight endpoints):**
    - funnel: prefix + leave-one-out, ≤4 CRM counts in flight, `narrowest` = a condition index (0-based; the UI shows `steps[narrowest+1]`)
    - sample `{rule_version, customers}`, seeded by `campaign:version`
    - stats in one repeatable-read snapshot: reasons with labels, attempts/retries, latency percentiles, a per-second series and its 1 s peak
    - the provider's `max_in_any_second` (a sliding window)
    - `/v1/system` + postgres/worker probes, River queue depth, pacer state
  - **T13 catches:**
    - `GREATEST(0, NULL)` = 0 had counted never-accepted messages as instant.
    - `date_part` instead of numeric `extract(epoch)` (327 → 83 ms).
  - **T13 at 100k messages:** stats 152 ms, system 20 ms, provider stats 210 ms; no index needed. `latencies` spills a 5.5 MB sort at 1M rows: T12 re-measures.
  - **Orchestrator fix in review (test-first):** a saved rule the CRM refuses → 409 "edit the rule", not 503. Compose gained `WORKER_URL`.
  - **Smoke on main after T13:** PASS; all 6 services up. The provider's `max_in_any_second` was 93 SMS / 96 email (cap 100; aligned peak 89/91).
    - Reasons were labelled (`30005` "Unknown or inactive phone number" ×9, …).
    - The funnel: 5,000 → İstanbul 1,685 → cart 30 d 1,398 → no purchase 1,147.
  - **FE2b:**
    - 22 components with gallery markup; a dev-only gallery route, checked absent from the build
    - motion fixes: slip without `ms`; the conveyor after `destroy`
    - 821 web tests; 54 mutants killed; a headless Chrome check of the interactions
  - **The Go `AnalyzeSMS` now packs parts greedily (handset billing) and empty = 0 parts.** This supersedes the T3a note "Parts=1 for empty text accepted". The Go-written golden file (83 cases) agrees with the browser counter on everything.
  - **FE3 split:** FE3a sign-in (after Gate A approval of `app-signin.html`) and FE3b campaigns + system.

- **2026-11-27 — T10b merged: one `docker compose up`, nginx `web`, smoke test (DL2). FE2b parity tripwire fired.**
  - **T10b:**
    - `crm seed --if-empty` as a run-once `crm-seed` service (crm waits on `service_completed_successfully`)
    - `web` (nginx) is the only published port: `127.0.0.1:${WEB_PORT:-3000}`
    - api not published; `TRUSTED_PROXIES` = the fixed `public` subnet (`PUBLIC_SUBNET`, default 172.28.0.0/24)
    - stop grace: api 40 s, worker 20 s
    - `make up/down/smoke/smoke-clean`; `test/smoke` (tag `smoke`, linted via `.golangci.yml` build-tags)
  - **Orchestrator re-ran `make smoke` on main:** PASS.
    - 979 SMS / 877 email accepted, 0 duplicates; random 429s and lost-ack replays absorbed.
    - Completed 17.9 s after approval; test 22.9 s; 56 s including the build.
    - The throttle test proves per-client counting through nginx, mutation-checked with `TRUSTED_PROXIES=""`.
  - **Restart observations:**
    - `restart api worker` mid-send costs nothing.
    - SIGKILL mid-send costs about one `RESCUE_STUCK_AFTER` window (60 s), then completes with 0 duplicates. In the README; T12 measures more.
  - **Spec row 6 ("the api log shows the client IP") was wrong:** the api never logs client addresses by design. It is proven by behaviour instead.
  - **Compose v2.15.1 quirk:** a repeat `up --build` sometimes recreates services. Harmless.
  - **README updated:** run section, port table, AI1/AI2/F2/DL2 rows, status, not-done.
  - **FE2b parity tripwire (Go `AnalyzeSMS` vs the browser `counterGSM`):**
    - chars, encoding and units agreed on all 83 cases; `parts` differed on 5.
    - Go used `ceil(units/perPart)`. A handset never splits a GSM escape pair or a surrogate pair, so greedy packing is the true count. Go also gave empty text 1 part.
    - **Decision (orchestrator, implementation detail):** Go packs greedily like the handset and the approved `motion.js`; empty = 0 parts. C1 is unaffected (chars and units agreed).
    - The FE2b implementer makes the Go change test-first.
  - **Lesson:** a cross-language golden file is cheap and caught a real billing-count error that both sides' own tests passed.

- **2026-11-27 — The advisor's review of the T9b spec caught SDK-level defects; T9b dispatched.**
  - **Fable read `anthropic-sdk-go` v1.84.0's source; the orchestrator spot-checked the cited lines.** Real defects in my spec:
    1. **Mid-stream SSE `error` events carry status 200.** Classify by `err.Type()` first, then status.
    2. **The SDK re-encodes `param.Override` JSON compact with HTML escaping on** (`EscapeHTMLByDefault = true`). `Raw` is built with stdlib defaults so the re-encode is a no-op and the byte-identical replay holds.
    3. **`Accumulate` silently rewrites cut tool input to `{}`.** `Raw` and inputs are built from the events by block index, never from the accumulator.
    4. **`input_transformations` arrive on `message_start`** (plus `message_delta` after a fallback).
    5. **`NewClient` autoloads `ANTHROPIC_*` env** (incl. base URL and auth token). Use `WithoutEnvironmentDefaults` + an explicit key.
    6. The SDK's per-attempt timeout vs the caller's ctx.
    7. 402/408/409 rows.
    8. Real-time SDK backoff: fixtures send `Retry-After-Ms: 0`.
    9. **The eval runs with `prefix_mismatch_behavior: error`,** asserts empty transformations and cache reads per turn, and includes a refine reloaded from Postgres.
  - **Also verified:** `role: "system"` is typed in the SDK (`BetaMessageParamRoleSystem`), so no raw override is needed.
  - **Kept as approved:** 1h/1h caching. The live eval's numbers decide whether to propose a 5-minute tail, which the advisor estimates is cheaper.
  - **Recorded for the README:** no server-side refusal fallbacks (a fallback model can't read Opus 5.5 thinking blocks; the fingerprint pins the model).
  - **Lesson (again):** SDK behaviour matters as much as API rules. Have the advisor read the SDK source a spec relies on, not only the docs.

- **2026-11-27 — FE2a merged (typed motion library); T13, FE2b started; T9b spec under advisor review.**
  - **FE2a:** `web/src/motion/` ports the approved `motion.js` with the same timings, eases, final states, cancellation and reduced motion; an injectable frame clock.
    - Differential tests run the original source beside the port on the same fake clock and compare the DOM on every frame.
    - counterGSM is compared on boundaries, every code point below 1,280 and 600 seeded texts.
    - 346 tests; ~59 hand mutations all killed.
  - **Verified on main:** `make web-test` (462), `make web-lint`.
  - **Accepted deviations:**
    - a second piece of module state (the frame-clock seam)
    - `upgrade()` no longer auto-runs
    - Symbol-keyed element state instead of expandos
    - a no-context constellation doesn't throw
    - a 73 KB byte-identical source fixture with a guard test (the web container mounts only `web/`)
  - **Into FE2b:** `SlipStep.ms` optional; the conveyor ignores `finish()`/`run()` after `destroy()`.
  - **FE2b:** the Vue component set (markup = the gallery's), a dev-only gallery route, and a **Go ↔ browser SMS counter parity** golden file (Go writes it, TS checks it; a mismatch stops the task).
  - **FE2c (next):** stream-driven modes, so live screens never simulate progress:
    - the conveyor follows real snapshot counts
    - the routing slip follows compose `step` events
    - the tape prints streamed copy as it arrives
    - the constellation lights from counts
  - **T13 running:** funnel (prefix + leave-one-out), sample, stats (reasons with labels, attempts, latency percentiles, a per-second series), the provider-measured `max_in_any_second` (sliding window), and the system extension (postgres and worker probes, River queue depth, pacer state).
  - **T9b spec written** (Anthropic client behind `llm.LLM`; recorder and live eval built but not run without the user's key). The Fable advisor is reviewing it before dispatch.
  - **No `.env` exists yet,** so there is no key. The cassette and the live eval need the user's key and OK.

- **2026-11-27 — T10a merged (api wiring + in-process walking skeleton); T10b started.**
  - **T10a:** the api role of `cmd/app` builds everything the product API needs:
    - the crm client + catalog cache (startup retries within 60 s; 4xx fails at once; a refresh failure keeps the old snapshot)
    - auth with `TRUSTED_PROXIES` (CIDRs only; a doubled `X-Real-IP` falls back to the peer)
    - approval, campaign API, composer engine (demo LLM; `LLM_MODE=anthropic` refused until T9b), runner, live hub, signed callbacks
    - shutdown in dependency order (runner → hub → catalog), goleak-clean
  - **New API surface:**
    - `GET /v1/app` (environment, LLM, user, `pacing` with target rates)
    - `composing` on campaigns; approve and PATCH return 409 while a compose lease is live
    - `GET /v1/campaigns/{id}/provider-stats` (a failing channel is `null`)
  - **The walking skeleton test** (`cmd/app/skeleton_test.go`, ~5 s): login → create → compose over SSE → approve → paced sends via the real service handlers → signed callbacks → completed; `duplicate_recipients: 0`.
    - The mutation check found that callbacks verified with the wrong secret were masked by the reconciler. The test now asserts `callbacks_total{result="applied"}` per channel and no reconcile activity.
  - **Verified on main:** full Go suite with `-race`, lint 0, `docker compose config -q`.
  - **Notes:**
    - The engine's tool schema is built from the catalog at startup; a new city needs a restart (accepted).
    - `stop_grace_period` on api/worker goes into T10b.
    - `provider.Stats` and `contract.Stats` are two types with a parity test; alias them later.
    - `import _ "time/tzdata"` because the distroless image has no zoneinfo.
  - **T10b dispatched:** `crm seed --if-empty`, the `web` service as the only published port, `make up/down/smoke`, a smoke test through nginx, plus a restart-mid-send observation.
  - **Host note:** this Docker host also runs another project's containers (`supabase_*`). Implementers are told never to touch them.

- **2026-11-27 — FE1 merged (Vue scaffold); FE2a started.**
  - **FE1:** in `web/`:
    - Vite + Vue 3 + TS + Pinia + Router + Vitest, exact-pinned, self-hosted fonts
    - a typed client for the whole contract; a WHATWG SSE parser (chunk boundaries anywhere)
    - `composeStream` (fetch-streamed POST) and `liveStream` (EventSource)
    - the session store + guard; the approved shell with env/LLM badges and the mock-LLM banner
    - nginx (SSE-safe, overwrites `X-Real-IP`, `/internal` not proxied)
    - 116 tests, 24 hand mutations killed
  - **Verified on main:** `make web-test` (116), `make web-lint`, Go lint 0.
  - **Environment update:** today `docker pull` of `node:22-alpine` and `nginx:1.27-alpine` worked; the web image built and ran healthy.
  - **Accepted deviations:**
    - TS 6.0.3 (typescript-eslint peer range)
    - jsdom 29 (Node 22.14 host)
    - a nested `web/go.mod` so root `./...` skips `node_modules` (an npm package ships Go code)
    - `liveStream`'s optional `onState`
  - **Open items:**
    - FE3's sign-in must allow only same-app `next` paths (no `//`, no open redirect).
    - 5 moderate dev-only `npm audit` findings (via @vue/test-utils).
    - EBADENGINE warnings on host Node 22.14 (container Node is newer).
  - **T10a was asked to add `pacing` rates to `/v1/app`,** for the Approve ETA.
  - **FE2a:** port `motion.js` to typed modules, with counterGSM parity against the original source.

- **2026-11-27 — T6b-2 (campaign API) and T9a-3 (compose runner) merged; Gate A approved with extras (D-018); frontend stack decided (D-019); T10a and FE1 started.**
  - **T6b-2:** the UI contract.
    - create, list (totals in one query), get, PATCH with validation, a dry-run check, approve (the session user is the approver)
    - messages and their timeline, `/v1/system` probes
    - migration 00006, including a `delivery_events(message_id)` index
  - **T9a-3:** compose runs.
    - a lease; byte-for-byte conversation storage as `bytea`; a fingerprint reset
    - the detached run with SSE; one-transaction finish; failed runs write only their record
    - `CheckInvariants` rule 5 (system placement)
  - **Two load-sensitive test races fixed by the orchestrator** (test-only):
    - The pacer's `FabricateNowAfterSleep` seam compared a pause raised to the real DB clock with a fabricated now.
    - The consent metrics test read the counters before the SMS batch answered.
    - Stressed 60×/300× at load 18–22; full suite green.
  - **Gate A (D-018):** the mocks are approved; the user wants "more insightful content and character". The extras stay inside the approved screens (`docs/plan/frontend-plan.md` §3).
  - **Gate B (D-019):** Vite + TS + Pinia; a separate nginx `web` container (needs `TRUSTED_PROXIES` for the login throttle and SSE-safe proxying); a three.js landing.
  - **A sign-in screen** (new after D-017) is mocked and published (`app-signin.html`, artifact v2), awaiting approval. The FE3 builder waits for it.
  - **Running:**
    - T10a: api wiring + `/v1/app`, the `composing` flag, approve-during-lease 409, provider-stats, trusted proxies
    - FE1: Vue scaffold, typed client, stream readers, shell, nginx, Makefile
  - **Next:**
    - T10b: compose with the `web` service, a `crm seed --if-empty` one-shot, the smoke test
    - FE2: the design system
    - T13: insight endpoints
    - T9b: Anthropic
  - **Notes for later:**
    - `crm seed` returns `ErrAlreadySeeded` on a non-empty DB, so the one-shot service needs `--if-empty`.
    - Approve while composing must 409 (in T10a).
    - The `(campaign_id, state, id)` index for filtered message lists at scale: measure in T12.

- **2026-11-27 — T7c merged (late-slot guard); the rate-test flake is resolved.**
  - **The guard:** after sleeping to its slot, the pacer compares the DB clock with the slot. More than 30 ms late → give the slot up and re-acquire (up to 3 times), then a short snooze.
  - **Measured, `-count=10` with three suites looping beside it:**
    - before: busiest second 94–106, with 2 breaches
    - after: 88–100, no breach (100 = at the cap, at load 27)
  - **The cost** is throughput under CPU starvation (down to ~64/s). The orchestrator lowered the e2e test's floor from 80 to 70/s, with the measurements in a comment: the cap is the requirement, the floor only checks the pacer doesn't over-throttle. Three quiet reruns: busiest second 93, 84–90/s.
  - **The remaining unguarded delay** is the mark-sending write + HTTP. Closing it would change the `Wait` contract; left for T12 to measure.
  - The README's S1 row is updated with the guard and the numbers.

- **2026-11-27 — T9a-2 (composer loop) and T9a-4 (demo LLM) merged; T9a-3 started.**
  - **T9a-2:**
    - the engine, the five tools, verbatim descriptions, ordered propose properties, prompt v1 (golden-tested)
    - every stop reason and budget handled
    - a failed run appends nothing (accepted: a partial history could become unreplayable)
    - 44 mutants killed
    - every test checks `CheckInvariants`, system-message placement and the event protocol
  - **T9a-4:**
    - a stateless, deterministic demo LLM (TR/EN heuristics, cart/general × short/standard/friendly templates)
    - every proposal passes `proposal.Validate`; the summary says "Demo modu: … Claude değil"
    - a refine regenerates copy over hand edits (README note)
  - **Flaky test on `main`:** `sender/TestRate_TheCapHoldsEndToEndThroughRiver` failed once after the T9a-4 merge (email 101 arrivals at load ~28, four suites running) and passed after the T9a-2 merge. T7c (running) is the fix. Until it lands, `main` is "green except a known load-sensitive flake".
  - **T9a-3 spec additions:**
    - a failed run → only the run record + lease release
    - the system-message placement check promoted into `llm.CheckInvariants`
  - **Running:** T6b-2 (campaign API), T7c (pacer guard), T9a-3 (runner).

- **2026-11-27 — T9a-1 merged (composer foundations); T9a-2 started; the advisor reviewed the prompt.**
  - **T9a-1:**
    - `composer/llm`: neutral types; a scripted mock that records every request; `CheckInvariants`.
    - `composer/jsonscan`: a streaming field scanner, fuzzed for about 2.3M executions.
    - `composer/proposal`: the AI1 pipeline.
    - **Follow-up:** `content.ValidateChannels` sizes each channel with its own audience's longest name, and **both the composer and approval call it**. A parity test runs both on 11 cases. `segment.FoldKey` is exported, so there is one Turkish fold.
  - **The advisor's review of T9a-2 and prompt v1 caught real API-rule defects, verified in the skill:**
    - A mid-conversation `role: system` message must follow a user message and be last. My spec put it before the tool_results, which would be a 400.
    - User text must not go inside a `tool_result`. The marketer's answer now goes as user text after a neutral result (D-015 amended).
    - The prompt now states the bounds Claude can't infer (name ≤80, summary ≤400, empty fields for an unused channel), the UCS-2 fact, and "no sign-off/opt-out/invented links".
    - The tool descriptions are verbatim, `propose_campaign`'s properties are ordered, and invalid JSON has its own budget.
    - I corrected the advisor too: ö and ü **are** GSM-7. Only ç ğ ı İ ş force UCS-2.
  - **Lesson:** API placement rules live in `prompt-caching.md` and `model-migration.md`, not only in the tool-use docs. Have the advisor check every request-shape decision against them.

- **2026-11-27 — T3c and T6b-1 merged (first merges through git worktrees); T7c started.**
  - **T3c (customer condition, D-016):**
    - one strict UUID spelling (`segment.ParseCustomerID`), shared by the validator and the compiler
    - IDs are deduplicated and intersected across conditions
    - the tool-schema variant is omitted when `MaxCustomerIDs` is 0
    - `c.id = ANY($n::uuid[])`
    - 14 mutants killed; fuzzers extended
  - **T6b-1 (demo login, D-017):**
    - `internal/auth`: a strict-base64 HMAC cookie, verified against the current and the rotation secret with no early exit
    - same-origin checks through `net/http.CrossOriginProtection`
    - a throttle that counts attempts when they start (exact under parallel guesses), held in a bounded LRU (10k)
    - 99% coverage; 24 mutants killed
  - **Note for wiring and the frontend:** the throttle keys on `RemoteAddr`. Behind a reverse proxy, every browser shares one budget. That's acceptable for the one-user demo; README.
  - **Flake seen twice by implementers:** `sender/TestRate_TheCapHoldsEndToEndThroughRiver` hit 102 and 104 arrivals in one second at load average ~20 (parallel agents). A late send (woken late by CPU or pool contention) lands in a later second next to on-time sends.
    - T7c: the pacer re-acquires instead of sending when it is more than 30 ms past its slot, plus a `pacer_late_seconds` histogram as evidence.

- **2026-11-27 — Gate B answered; local commits allowed; baseline committed.**
  - **The user's answers:**
    - composer design v2 approved as recommended (D-015)
    - add the `customer` condition (D-016)
    - browser auth = simple demo login with a signed HttpOnly cookie (D-017)
    - local commits yes, never push
  - **Baseline commit `377ee14`** (T1–T8c, docs). The unapproved final mockups (`docs/design/final/`) stay untracked until Gate A.
  - **Next, in parallel worktrees:**
    - T3c: customer condition
    - T6b-1: demo login (`internal/auth`)
    - T9a-1: composer foundations (LLM interface + scripted mock, JSON scanner, proposal validation)
  - **The composer is split into three tasks:**
    - T9a-1: foundations
    - T9a-2: the tool loop, tools, prompt and metrics
    - T9a-3: persistence + lease + SSE endpoint + demo mock
  - **Then:**
    - T6b-2: campaign API + mounting
    - T9b: the Anthropic implementation
    - T10: the walking skeleton

- **2026-11-27 — T8c merged (lost-callback reconciler).** Full suite (`-race`), vet, lint and compose were clean.
  - **What it does:**
    - A leader-only periodic job (30 s) asks the provider about messages stuck in `accepted` (more than 2 min, partial index) and applies the answer through `ApplyDeliveryEvent` with event IDs `reconcile:<id>:<status>`.
    - **Fix loop:**
      - rotation via `messages.reconcile_checked_at`, so permanently stuck messages can't starve newer ones
      - give up after 24 h (`RECONCILE_GIVE_UP_AFTER`) → `undelivered` / `status_unknown`, so a campaign can always complete; never on an unavailable provider
      - 401/403 stop the channel with one ERROR, since they mean a config problem
  - **The backend's sending side is complete:** CRM, approval/materialise, paced idempotent send worker, mock providers, callbacks, completion, reconciler, live feed.
  - **Still to do:** the campaign HTTP API (T6b), the composer (T9a/T9b), `cmd/app` mounting of the live hub and callbacks, the Vue frontend, the walking skeleton (T10), UAT (T11), load tests (T12). All except T12 wait on Gate A/B answers.

- **2026-11-27 — README drafted; T8c (lost-callback reconciler) started.**
  - `README.md` covers run, test, architecture, a requirement → mechanism → proof table, how AI output was verified, and "Not done yet". It states only what is true today, and is updated as each part lands (DL4).
  - **T8c:** a leader-only periodic job polls the provider for messages stuck in `accepted` and applies the answer exactly once, using synthetic event IDs `reconcile:<id>:<status>`. Without it, one lost callback keeps a campaign `sending` forever.

- **2026-11-27 — T8b merged (live status hub + SSE).** Full suite (`-race`, `goleak`) and lint were green on the merged tree.
  - **What it does:**
    - One LISTEN connection per api process. On loss it is closed and replaced with backoff, and every watched campaign is re-read.
    - A 250 ms debounce with one shared read per campaign per tick.
    - A 2 s heartbeat for `approving` and `sending` campaigns, covering the worker's silent transitions.
    - A latest-wins buffer per subscriber.
    - An SSE handler that extends its write deadline per write.
  - **The one real-time wait in the tests** (300 ms, an SSE write deadline past `WriteTimeout`) is accepted: deadlines are wall-clock moments, and the wait can only make the test pass more surely.
  - **To carry into T6b:**
    - mount `live.RoutePattern` on the api's main server
    - run `hub.Run` on the root ctx
    - `DB_MAX_CONNS` +1 for the held LISTEN connection
    - `EventSource` can't send `Authorization` (relevant to the auth decision)
    - the 503s carry `Retry-After`
  - **Next steps for the README:** no ping on the LISTEN connection, so a half-open TCP connection is detected only by OS keepalive (the heartbeat still covers active campaigns). Identical heartbeat snapshots are not suppressed.

- **2026-11-27 — T4b merged (mock realism); T8b (live hub + SSE) started.** Full suite (`-race`) and lint were green on the merged tree.
  - **What the mock now does:**
    - its own GCRA rate limit (default 120/s; burst = limit/10; a replay skips the limiter)
    - seeded faults: latency 20–120 ms, a random 429 at 0.2%, 5xx at 1%, ack-lost at 0.5% (stored, then 503)
    - `MOCK_FAULTS=off` for clean runs
    - recipient-level counters: `GET /v1/stats?campaign_id=` returns duplicate recipients and replays after ack-lost, index-backed
    - a test drives the app's real `providerclient` against it
  - **Fix loop:** the seed's `+90555%07d` numbers collided with the magic suffixes (about 10 per 100k customers). Magic SMS now requires the reserved `+90500` prefix. A test generates the real 100k seed and proves none of it is magic.
  - **Orchestrator config change:** compose passes `MOCK_*` to both provider services through an `x-mock-env` anchor, and `.env.example` documents the knobs and the magic recipients.
  - **To mention in the README:**
    - The unfiltered `/v1/stats` is a scan by nature; load harnesses pass `campaign_id`.
    - Some counters (`rejected`, `rate_limited`, `5xx`) are in-memory since process start and not per campaign.

- **2026-11-27 — T6d merged (a failed campaign stops its queued sends; the pacer is wired in; sizing).** Full suite (`-race`), vet, lint and compose were clean.
  - `store.FailQueuedMessages` runs in the same transaction as the campaign's failure. A real defect was shown red first: the sender had called the provider twice for messages of a failed campaign.
  - The worker role builds the pacer from `SMS_RATE_PER_SEC`, `EMAIL_RATE_PER_SEC` (100), `PACER_HEADROOM` (default 0.10) and `PACER_HORIZON` (500 ms). The wiring test asserts that a send took a pacer slot.
  - Workers default to 64 per queue. The compose worker has `DB_MAX_CONNS` 160 and `DB_MIN_CONNS` 64 (new; validated ≤ max).
  - **T4b (mock realism)** is in its fix loop. The seed's `+90555%07d` numbers collide with the magic suffixes (about 1 in 10k), so magic SMS numbers move to a reserved `+90500` prefix.

- **2026-11-27 — T6c (approve + materialise + worker wiring) and T7b (pacer) merged; T6d follow-up running.** Full suite (`-race`), vet, lint, `docker compose config` and `go mod tidy` were all clean on the merged tree.
  - **T6c:**
    - `approval.Service.Approve`: a fresh count, worst-case C1 over the enabled channels only, and one transaction with the in-tx version re-check.
    - A materialise chain of one-page jobs: the row lock makes the "all channels done" decision safe; idempotent re-runs; the render guard; zero-send completion; a failed campaign on the last attempt.
    - `TransitionCampaign` sends NOTIFY.
    - The worker role is complete: materialise, send and the completion sweep; an insert-only client for enqueueing; shutdown order River → batcher → pool.
    - Rows 5–9 were red by mutation, not stub-first. That's disclosed and accepted; each mutation failed on its assertions.
  - **T7b:** the default headroom is 0.10 and the 429 pause has a 250 ms floor. The cap held in every end-to-end run (busiest second 93–95).
  - **T6d (follow-up, the same implementer):**
    1. A failed campaign moves its still-`queued` messages to `failed`/`campaign_failed`. This was T6c's open question 1: otherwise a campaign that fails partway would keep sending.
    2. Wire the pacer into the worker role.
    3. Sizing: 64 workers per queue; `DB_MAX_CONNS` 160; a new `DB_MIN_CONNS` (64 for the worker).
- **2026-11-26 — T7b (pacer) reviewed; small fix loop running.**
  - **Real defect found in the approved plan's §3.3 SQL.** In one statement with a data-modifying CTE, the outer `SELECT` reads the snapshot from *before* the statement. So a request refused after waiting on the row lock reported a stale `next_slot`: a 5 ms snooze instead of about 500 ms, which means snooze churn. Reproduced deterministically and fixed: acquire returns `(slot, clock)`, and a refusal reads the state in a second statement.
  - **Headroom.** It was measured end to end through River with 50 workers per queue. At 5% (target 95/s) the busiest second reached 101–103 under load; at 10% it was 92–95.
    - Decision: default headroom **0.10** (target 90/s for the 100/s cap), because S1 is a hard cap.
    - Also: floor the 429 pause at 250 ms.
  - **To carry into wiring (T6b/T10):**
    - 64 workers per queue (≈ rate × horizon + job time).
    - Warm and size the pool: pgxpool `MinConns`, `DB_MAX_CONNS` ≈ 2 × workers + 10. A worker woken for its slot must not queue for a connection.
    - Env: `SMS_RATE_PER_SEC`, `EMAIL_RATE_PER_SEC`, `PACER_HEADROOM`, `PACER_HORIZON`.
  - **Lesson:** "approved in the plan" isn't "correct". Implementer tests that reproduce concurrency deterministically (an open transaction holding a booking) catch what review of SQL text doesn't.
- **2026-11-26 — T7a done (the send worker, without the pacer); T6c started.** Two review passes, plus one fix loop. The orchestrator merged it and re-ran the full suite (all `ok`, `-race`), lint (0 issues) and `go mod tidy` (clean).
  - **What it does:**
    - dedupe on the message state
    - a micro-batched consent re-check that fails closed
    - a tries cap
    - render plus the C1 check
    - the pacer seam (`NoPacer` until T7b)
    - mark `sending`, then send with key = message ID
    - outcomes: 202/replay → `accepted`; 429 → requeue + jittered snooze (≥250 ms); 4xx → `failed` + `JobCancel`; 5xx → requeue + `NextRetry` backoff; last attempt → `failed`
  - **End to end:** 200 messages through real River with injected 503s and lost acks → every key accepted exactly once. 31 mutants were killed.
  - **Fix loop.** On shutdown, River gives the attempt back only if the returned error wraps `context.Canceled` (`isSoftStopCancelError`, verified in River's source). A 503 at the moment of shutdown, on the last attempt, would have been discarded and left a ghost `queued` message, so the campaign would never complete. Fixed test-first: the worker wraps `ctx.Err()`.
  - **Accepted:**
    - The reordered steps: dedupe, consent, tries, render, pacer, mark sending. Nothing that won't be sent takes a slot. `backend-plan.md` §3.2/§3.3 updated.
    - `consent_unavailable` / `pacer_unavailable` failures on the last attempt.
    - Bookkeeping on a context that outlives the job.
    - The `waiters` counters, read only by tests to synchronise without sleeps.
  - **TDD note:** the sender package's red was at compile level, with all tests written before the code but not one by one. The mutation run (31/31 killed) stands in as behavioural evidence. Ask implementers for assertion-level red per behaviour in future specs.
  - **T6c additions:** finish the worker role. That means `queue.Options` `PeriodicJobs` + completed-job retention; the completer; `DB_MAX_CONNS=150`; Postgres `max_connections=300`; the shutdown order River → batcher → pool.
- **2026-11-26 — T8a done (signed callbacks applied once + the completion sweep).** Both review passes are clean; the orchestrator merged it and re-ran the full suite (all `ok`, `-race`) and lint (0 issues).
  - **What it proves:**
    - Exactly once under concurrency: 50 parallel copies of one event give 1 applied, 49 duplicates, 1 notification and 1 write, counted by an audit trigger.
    - Forward-only: delivered and undelivered raced give one winner and one stale.
    - The provider's real `Dispatcher` interoperates with the handler.
    - The sweep runs on River's leader with nobody inserting a job.
    - Thorough mutation checks.
  - **Accepted deviations:**
    - A `campaigntest` helper package.
    - The migration test counts migration files instead of a hard-coded 2.
    - The extra metric `callback_signature_failures_total{reason}`.
    - 415 for a non-JSON content type.
    - Per-callback logs at Debug; Warn for `ignored`.
    - The completer cancels (not fails) on error, because the next tick is the retry.
    - A 1 s floor on the sweep interval (River's minimum unique period).
  - **To carry into T6b (wiring):**
    - The api role needs `SMS_CALLBACK_SECRET` / `EMAIL_CALLBACK_SECRET` (+ `_NEXT`) and mounts `callbacks.RoutePattern`.
    - The worker role needs `PeriodicJobs: [completer.PeriodicJob(COMPLETER_INTERVAL)]`, which means adding `PeriodicJobs` to `queue.Options`, plus `completer.NewWorker` in the workers bundle.
    - Set River's `CompletedJobRetentionPeriod` to about 1 min, so a 2 s periodic job doesn't leave ~43k rows a day.
  - **Next steps for the README:**
    - `delivery_events` has no retention job.
    - NOTIFY costs about 17% of callback throughput on a non-durable test Postgres; T12 re-measures on a durable one.
    - The callback route is on the published api port, protected by HMAC; move it to the internal port in T10.
- **2026-11-26 — Composer design v2 (Gate B, awaiting the user): `docs/plan/composer-design.md`.**
  - **The advisor's review** (Fable, 5.6 min) found real defects, all adopted after I verified the API claims in the claude-api skill:
    1. **The draft would have 400'd on refine.** On Opus 5.5, a thinking signature binds `system`, `tools` and every earlier message, and new accounts are enforced.
       - Fix: freeze the system prompt; put dynamic facts in `messages`; store assistant turns as raw JSON; keep a fingerprint per conversation; send `drop_block` + beta `thinking-binding-controls-2026-08-01`.
    2. **Unparseable eager tool input** must not be appended; re-issue the request instead.
    3. **Every `tool_use` in the final turn must be answered,** including `ask_marketer`. The marketer's reply is its `tool_result`.
    4. **`find_customer` can't reach anyone,** because the DSL has no identity condition. This went to the user as decision 5.
    5. **A Postgres lease for runs.** crm being down fails the run instead of going back to Claude as `is_error`.
    6. **Caching:** an explicit 1h marker on the system prompt plus top-level automatic caching.
    7. **The mock records requests,** so the API's invariants can be tested.
    8. **A live mini-eval and a recorded cassette** as "how we verify AI output".
  - **Lesson:** ask the advisor to check API claims against the skill docs. Its biggest catch (preserved thinking) was an API rule I hadn't read, in `model-migration.md`, not in the tool-use docs.
- **2026-11-26 — T5b done (crm HTTP API + `crmclient`); T8a started.**
  - **Review:** both passes clean. The orchestrator read all production code, merged it, and re-ran the full suite (all `ok`, `-race`), lint (0 issues) and `docker compose config`.
  - **Accepted deviations:**
    - `internal/crm/contract`, a shared wire package that mirrors `messaging/contract`.
    - `internal/crm/apitest`, a test server helper.
    - json tags on `segment.Catalog`.
    - Split serve/seed config: `crm seed` needs no token.
    - `store.CustomerCount`.
    - The export `next` can lead to one final empty page.
    - A PATCH of both channels isn't atomic, but withdrawals are applied first, so a partial failure leaves the customer opted out (A2).
    - The client unwraps `*url.Error`: the lookup URL holds the search term.
  - **Privacy check:** the access log records only the route pattern, never the query string, and the privacy test drives every route through the full chain.
  - **Its open questions, answered:**
    - `today` stays UTC, consistent with the seed.
    - The contract duplicates the store's limits; that's fine, since a test pins them equal.
    - An atomic multi-channel consent update isn't needed now.
    - `CRM_URL` / `CRM_API_TOKEN` are already in compose for api and worker; T6c reads them.
  - **The rule shape on the wire** is `{"conditions":[{"type":"attribute","field":"city","op":"in","values":[…]}]}`.
  - **T8 split so it can run alongside T7a with disjoint files:**
    - T8a: callback intake + completion sweep, new files only.
    - T8b: live hub + SSE.
    - T8c: the reconciler for lost callbacks.
    - `cmd/app` wiring → T6b; `TransitionCampaign` NOTIFY → T6c.
    - T6c waits for T7a, because both edit `domain.go` and `queue/args.go`.
- **2026-11-26 — Final mockups published for Gate A; T4c, T5a, T6a merged; T5b and T7a started.**
  - **Final mockups** (D-014, Daylight Press): https://claude.ai/artifact/2j814SoH4MKU6rkkYuoF8N, with sources in `docs/design/final/` (unstaged until approved).
    - The set: landing, campaigns, compose, review, approve, live, message inspector, report, system, edge states, the design-system gallery, and a hub page in flow order.
    - Before publishing I read every file in full. I also fixed the system page's ports to match compose, and the approve→live hand-off (`app-live.html#play`).
    - **For the Vue build:** the gallery's "rule checked" JSON is illustrative (nested `all`/`not`). The real UI must render `internal/segment`'s flat AND-list.
  - **Merged:** T4c (default `CALLBACK_MAX_ATTEMPTS` raised to 8, about 2 min of retries), T5a and T6a.
    - The orchestrator re-ran the whole suite on the merged tree: every package `ok` with `-race`, lint 0 issues.
  - **T6a's open points, and where each went:**
    - The `approving → completed` edge, `GetCampaignForUpdate`, `MergeMaterializeCursor` and inserting through an insert-only client → T6c spec ("Additions after T6a").
    - River refuses to insert a job kind that has no registered worker (`UnknownJobKindError`), so T6c inserts jobs through the api-role client.
    - `sending → skipped`, `SendArgs.MaxAttempts` 6 and `DB_MAX_CONNS` → T7a.
    - `cmd/app` wiring of both workers → T6c.
  - **T7a design note:**
    - An attempt whose ack was lost, followed by a consent revocation before the retry, ends `skipped` or `failed` even if the provider accepted it. Nobody gets the message twice; only the reported state can be wrong.
    - The T8 reconciler should cover it, and the README should mention it.
  - **Parallelism:** T5b and T7a share no packages. T7a reaches crm through a consumer-side `ConsentSource` interface, so it doesn't need `crmclient` yet.
- **2026-11-26 — T4a done (provider send API, idempotency, contract, client).** Accepted after review; the orchestrator re-ran `make test` and `make lint`.
  - **Orchestrator fix, test-first:** the client now treats 408 as retryable `UnavailableError`.
  - **Decisions on its open questions:**
    - `PROVIDER_MODE=prod` keeps starting with a WARN until T11. Demo and test never use prod.
    - The app reads `SMS_SERVICE_TOKEN` / `EMAIL_SERVICE_TOKEN` (plus `*_URL`).
    - The worker adds its own floor and jitter to `Retry-After: 0` (T7b).
  - **River v0.51.2 facts, verified in its source:**
    - `JobSnooze` does not count as an attempt.
    - `RescueStuckJobsAfter` must be ≥ `JobTimeout`.
    - `InsertManyFastTx` exists, and workers can override `NextRetry` and `Timeout`.
  - **Materialisation redesigned as a chain of one-page jobs (T6c),** so no job runs long and a crash costs one idempotent page.
- **2026-11-26 — T2, T3a, T3b done and merged.** The orchestrator re-ran `make test` (real Postgres, all packages) and `make lint` (0 issues).
  - **T2** brought the postgres package, pgtest, the three binaries, Docker and compose; all 6 services are healthy and role isolation is verified.
    - Accepted deviations:
      - a shared `internal/platform/service` bootstrap
      - its own advisory lock around goose
      - `prod` mode accepted but behaving like mock until T11
  - **T3a** brought signing and content (mutation-checked).
    - Its open questions are answered: the decomposed-İ pair it chose is the correct one; `PerPart` is accepted. (`Parts=1` for empty text was accepted then and superseded on 2026-11-27: empty = 0 parts.)
    - The "Merhaba" fallback reads oddly ("Selam Merhaba"). It's moot while `first_name` is NOT NULL in crm; revisit if names can be missing.
  - **T3b** brought the segment DSL. A review fix changed the attribute contradiction check to the logical rule: an allowed set that ends up empty, rather than a literal overlap.
  - **Docker gotcha:** the old Docker Desktop (20.10) hangs on `docker pull`. The T2 implementer fetched the base images by hand and ran `docker load`. Recommend the user update Docker Desktop.
  - **Follow-ups:**
    - Probe routes log at Debug (added to T4a).
    - `/metrics` is served on the published api port; move ops endpoints to an internal admin port in T10.
    - UAT needs an egress network (T11).
- **2026-11-25 — Design direction chosen (D-014): C's look + A's motion, whole app end to end.**
  - The user pointed out that the round-1 mocks centred on the landing page. The app must cover the whole case flow (F1–F6 plus T1) and be creative in its animations and flows.
  - Brief: `docs/design/final/brief.md`.
  - Build order:
    1. Phase 1: shared `system.css` + `motion.js` + gallery (Opus).
    2. Phase 2: landing, create flow and run flow pages, in parallel.
- **2026-11-25 — T1 done; design mocks published.**
  - **T1 (platform packages).** Accepted after both review passes; the orchestrator re-ran `make test` and `make lint` (both green, 98.4% coverage). The implementer mutation-checked the riskiest behaviours.
    - Accepted deviations: `httpx.Observe`/`Observation`, route capture inside `Chain`, extra `Secret` redaction methods, method-label folding.
    - Follow-ups carried into later specs:
      - SSE handlers must extend `WriteTimeout` and watch for shutdown (T8).
      - Add a `WriteDecodeError` helper (T4a).
      - `Recover` logs the panic value unmasked (accepted, noted).
  - **Mocks.** A Work Order, B Instrument and C Daylight Signal published as one artifact: https://claude.ai/artifact/R8VxXdKGwLADGP6J1pMd47. Waiting on the user's pick (Gate A).
- **2026-11-25 — Architecture approved; backend started; design mocks in progress.**
  - The user approved the architecture as updated after the advisor review. It is recorded as D-005…D-012, plus D-013 for the Go libraries (open to veto). Q1 is resolved by D-010.
  - **The user's emphasis:** the reviewers care most about how the send service works under load. So the plan ends with load, stress and chaos tests (`docs/plan/backend-plan.md` §6).
  - **Frontend:**
    - Three design-language mocks (Gate A), each with a landing page that changes as you scroll (the user's reference: digitalpanda.com). Shared brief: `docs/design/mock-brief.md`.
    - The mocks are built by Opus subagents, because design mocks are orchestrator-level work (rules §2).
  - **Strict tool schemas** can't be recursive or set min/max (claude-api skill, structured outputs). So the segment DSL is a flat AND-list, and all bounds are checked in Go.
  - **Started:** T1 (platform packages), Sonnet. In parallel, the Fable advisor is reviewing the backend plan.
  - **User rule: light only (U10).** No dark theme, no theme toggle, no dark design direction.
    - Added to `rules.md` (U10 and Gate A) and to the mock brief.
    - Mock B was told to drop its dark theme.
    - Mock C (dark "Night Signal") was redirected to a light cinematic direction.
    - The chooser page is now light-only.

- **2026-11-22 — Provider decisions approved; architecture proposal drafted.**
  - The user chose:
    - mock APIs that imitate Twilio and Resend
    - no real SMS in UAT
    - Resend with no domain for UAT email
  - The user clarified that SMS and email are our own services with mock and prod modes. Recorded as D-002…D-004 in the new `DECISIONS.md`.
  - `rules.md` §1 is now the numbered requirements source of truth (case IDs F/A/C/S/T/AI/RS/TE/DL/B, plus the user's U1–U9).
  - The Fable advisor reviewed the topology. Wrote `docs/architecture/architecture.html` (no code yet), with an open "Decide next" list awaiting approval.
- **2026-11-22 — Messaging research done.**
  - Wrote `docs/research/01-messaging-providers.md` and re-checked 6 decision-critical claims.
  - **Recommendation:**
    - Demo: our own Go `mock-provider` with Twilio- and Resend-compatible APIs, plus Mailpit for viewing emails.
    - UAT: an Android SMS gateway (backup: iletiMerkezi) and Resend (backup: Gmail SMTP).
    - Scale: SES plus a second email provider; two Turkish aggregators, plus Infobip or Twilio for other countries.
  - Waiting on Gate B.
- **2026-11-22 — Kickoff.**
  - Read the spec page and the project notes.
  - Wrote `rules.md`, `ledger.md` and `CLAUDE.md` (which imports both).
  - Started the messaging research with three Sonnet agents in parallel: email providers, SMS providers, and mock/dev tooling.
