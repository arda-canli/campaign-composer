## Task T17: Correctness items found while building the review screen

**Goal:** four backend fixes from the FE5 report. Each removes a place where the screen would show something subtly wrong or need a workaround.

**Requirements:** C1 (one measure of the limit), F3, D-018 (the estimates are correct), U4 (the CRM stays a separate service).

**Context:** the FE5 report (in the ledger, 2026-11-27); `internal/content/validate.go` (`checkField`), `internal/composer/proposal/check.go` (the worst-case stand-in `strings.Repeat("x", n)` and `contentMessage`), `internal/crm/store/store.go` (`countQuery`), `internal/crm/contract`, `internal/crmclient`, `internal/campaign/domain` (`Audience`), `internal/campaign/api/{draft,approve,sample}.go`, `internal/campaign/approval`, `web/src/api/types.ts`.

**Scope:** the packages above and the TS types. **Out of scope:** screens (they already read these fields), migrations (the audience is jsonb).

### Fixes

1. **The worst-case encoding must consider the names.**
   - Today the worst case renders `{{first_name}}` with `x × max_len`. So a GSM-7 template is reported GSM-7 even when the audience has names with ş, ğ, ı or İ. Those recipients actually get UCS-2, at 70 per part, so parts and segments are under-counted. C1's character count is unaffected.
   - **CRM:** the count also returns, per channel, how many consented customers have a first name with a character outside GSM-7: `non_gsm_names` (channel ints).
     - The predicate must match Go's GSM table **exactly**: build it from `internal/content`'s alphabet (the CRM binary may import that library package; it shares code, not data). Test both against the same characters.
   - **Carried through:** the client, `domain.Audience` (nullable for old rows), the compose `count`, check, approval.
   - **Worst case:** when `non_gsm_names > 0` for SMS, use a non-GSM stand-in (`ş × max_len`) for the worst-case render, so encoding, units and parts come out right. Otherwise keep `x`.
   - **Everywhere the worst case is computed:** content, proposal, check, approval. The FE2b golden file still passes (it tests `AnalyzeSMS`, which is unchanged).
2. **One measure in the too-long message.**
   - `checkField` reports the fallback render's length ("204 characters") even when the worst case is longer (206), while the counters show 206.
   - Fix: when either exceeds the limit, report the **larger** of the two, with the matching message (the worst-case wording when it is the worst case).
   - Adjust the proposal's `contentMessage` to match.
3. **A real `composing` code.**
   - PATCH and approve answer 409 `conflict` for three different reasons.
   - When the cause is a live compose lease, answer **409 with code `composing`** (detail "Claude is drafting this campaign right now"), as the compose route does.
   - Keep `conflict` for a stale version and for not-a-draft.
4. **Stable preview people.**
   - The sample's seed is `campaign:version`, so every copy-only save reshuffles the people.
   - Seed it with the campaign id + **a hash of the normalised rule**: the people change only when the audience does.

5. **No send-path waits on the campaign row lock** (T16 finding).
   - Every `message_attempts` insert takes a `FOR KEY SHARE` lock on its campaign row, through the foreign key.
   - The materialise pages and approval lock that row `FOR UPDATE` for their whole transaction. `FOR UPDATE` conflicts with `FOR KEY SHARE`, so send bookkeeping can wait on a page commit.
   - Neither path changes the campaign's key, so lock with **`FOR NO KEY UPDATE`**. It still serialises the lockers against each other (the materialise "all channels done" decision keeps its guarantee), and does not conflict with the foreign key's key-share lock.
   - Find every `FOR UPDATE` on `campaigns` in the store and say which changed.

### Acceptance

Assertion-level red per row; real Postgres for the CRM query.

| # | Behaviour |
|---|---|
| 1 | **CRM `non_gsm_names`:** exact on a seeded set (names with ş/ğ/ı/İ, ç, the GSM-only Ç/ö/ü, and an extension character); the SQL predicate and Go's table agree on every character of a test table (generated from the alphabet). |
| 2 | **Worst case:** a GSM-7 template + an audience with non-GSM names → UCS-2, with the right units and parts, in content, proposal, check and approval (a parity test across them, like T9a-1's); without non-GSM names, unchanged. Old audiences without the field → treated as unknown, and the safer UCS-2 is assumed (say so in the message). |
| 3 | **Message:** both lengths over the limit → the larger is reported, with worst-case wording; only the fallback over → the fallback wording. |
| 4 | **409 `composing`** on PATCH and approve under a live lease; `conflict` otherwise. |
| 5 | **Sample seed:** stable across copy-only saves; changes with the rule. |
| 6 | **TS types** mirror `non_gsm_names`; `make web-test` and `make web-lint` green (the screens may show it later). |
| 7 | **Lock:** a test holds the campaign row through the materialise/approval locking path in one transaction, and in another an attempt insert (a `TransitionMessage` with an attempt) completes **without waiting** (a short `lock_timeout` in the second session proves it). Two materialise-style lockers still serialise. |
| 8 | **Gates:** full Go suite with `-race`, lint 0, `make smoke` once (`make down` after; don't touch other Docker projects). |

**Report:**
1. The files.
2. Red and green per row.
3. The commands.
4. Deviations.
5. Open questions.
