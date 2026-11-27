## Task T9a-4: The demo LLM (no API key, D-010)

**Goal:** an `llm.LLM` implementation that needs no key and no network. A reviewer who runs `docker compose up` without `ANTHROPIC_API_KEY` still sees a believable compose run:
- Claude-style tool calls (count, then sample, then propose)
- copy that streams in pieces
- a proposal that passes validation
- refine messages that change the copy

It is deterministic. It never pretends to be Claude: the UI shows the "Mock LLM" banner, and this package's doc says what it is.

**Requirements:** D-010, AI2, F2, RS1 ("development may use a mock LLM").

**Context:**
- `internal/composer/llm` (types, `LLM`, `Turn`, `Delta`, `Message`, `Block`, `Raw`; `Script` shows how Raw and deltas are built).
- The conversation format the engine builds is in `docs/plan/tasks/T9a2-composer-loop.md` §"Building the conversation":
  - the brief is the user text `The marketer's brief:\n<text>`
  - the context is a `role: system` message with `Cities with customers: …`
  - refine messages are `The marketer says:\n<text>`
  - answers are `The marketer answers your question:\n<text>`
  - tool results are JSON `tool_result` blocks
- The tool names and input shapes are in that spec and in `docs/plan/composer-design.md` §2–§3.
- The rule DSL is in `internal/segment` (attribute `city in`, event `occurred_within_days` / `not_occurred_within_days`, customer).

**Scope:** a new package `internal/composer/llm/demo`. **Out of scope:** the engine, HTTP, config wiring (T10).

### Behaviour

`demo.New(demo.Options{Sleep func(ctx, d) error /* default real; tests inject no-op */, ChunkDelay time.Duration /* default 25ms */, Seed uint64})` returns an `llm.LLM`. On each `Turn` it reads the request's messages and decides the next step:

1. **Where are we?**
   - Find the latest marketer text: the brief, a "says" message or an answer.
   - Find the tool results after the last assistant message, decoding their JSON.
2. **Interpret the brief.** These are simple, documented heuristics, Turkish and English.
   - **City:** whole-word, case-insensitive with the Turkish fold (`segment.FoldKey`) against the context message's city list.
   - **Days:** `(\d+)\s*(gün|gun|day|days)`, default 30.
   - **Cart:** `sepet|cart`.
   - **Not bought:** `alışveriş yapmayan|almayan|satın almayan|didn't buy|did not buy|without buying|not purchased`.
   - **Discount:** `%\s*(\d+)|(\d+)\s*%`.
   - **Language:** Turkish if the brief has Turkish letters or common Turkish words, else English.
   - **Channels:** `sadece sms|only sms` → sms; `sadece e-?posta|only email` → email; otherwise both.
3. **Steps,** one per `Turn`:
   - No tool results yet → `tool_use count_audience` with the rule built from 2.
   - After count:
     - The audience is empty → propose anyway. The engine's validation returns `audience_empty`, and the demo then drops the narrowest condition and proposes again.
     - Otherwise → `tool_use sample_audience` with `{rule, limit: 3}`.
   - After sample → `tool_use propose_campaign` with:
     - a name (≤80)
     - the rule
     - an `audience_summary` that states the assumptions
     - channels, language
     - the copy from fixed templates (TR/EN), using `{{first_name}}` and the discount if the brief gives one, never inventing a code or deadline
   - After a `propose_campaign` `is_error` with issues → propose again with the shorter template variant. If the same issue comes back twice → `end_turn` with a short text, so the engine's nudge/fail path is visible in the demo.
   - After a refine message containing `kısa|kısalt|shorter|shorten` → propose the shorter variant; `samimi|friendly` → the friendlier variant; otherwise re-propose the current variant with the marketer's request noted in `audience_summary`.
   - **Never** calls `ask_marketer`, so the demo always reaches a proposal.
4. **Streaming:**
   - Emit `DeltaToolStart` then `DeltaToolInput` fragments of the tool input in chunks of about 12 bytes, sleeping `ChunkDelay` between chunks via `Sleep` so the UI animates.
   - Honour ctx: return `ctx.Err()` promptly.
   - `Raw` is a valid content-block array, with no thinking block.
   - `StopReason` is `tool_use` or `end_turn`.
   - `Usage` holds plausible token counts (deterministic from input sizes).
5. **Copy templates:**
   - Fit the limits with **any** first name up to 20 characters (the SMS template at most 140 characters before the name).
   - In Turkish, natural and warm; the email body is plain text.
   - Put them in one file as constants with a test that renders each with a 20-character name and checks `content.Validate` passes.

### Acceptance

Show assertion-level red for each row.

| # | Behaviour |
|---|---|
| 1 | **The example brief** ("Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."), with simulated tool results fed back → count with the rule `{city in [İstanbul], cart_add occurred 30, purchase not_occurred 30}`, then sample, then propose in Turkish with "%30" and both channels. |
| 2 | **An English brief** ("Remind Ankara customers who added to cart in the last 14 days but didn't buy; only SMS") → the English rule with days=14, Ankara, channels [sms], email fields "". |
| 3 | **Repair path:** an `is_error` with issues → the shorter variant. The same issue twice → `end_turn`. |
| 4 | **Refine:** "daha kısa olsun" → the shorter variant; "more friendly" → the friendly variant. |
| 5 | **Determinism:** the same request gives the same `Turn` and the same delta sequence. |
| 6 | **Streaming:** deltas concatenate exactly to `Input`; `Sleep` is called between chunks; a cancelled ctx stops promptly with `ctx.Err()`. |
| 7 | **Templates:** every variant × language, rendered with a 20-character name, passes `content.Validate` (SMS ≤160, subject ≤80, `{{first_name}}` only). |
| 8 | **Proposal validity:** the propose input of row 1, decoded and run through `proposal.Validate` with a fake counter (a non-empty audience, max name 9), has **no issues**. |
| 9 | **Gates:** the full test command and lint green. |

**Constraints:**
- No new modules.
- `-race`.
- No `time.Sleep` in tests (inject a no-op `Sleep`).
- No network.
- Comments explain why.

**Report:**
1. The files.
2. Red and green per row.
3. The final commands.
4. Deviations.
5. Open questions.
