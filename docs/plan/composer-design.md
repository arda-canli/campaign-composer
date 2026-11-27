# Composer design: Claude's tool loop, schemas, validation and streaming

Status: **v2, approved by the user on 2026-11-27 (D-015; decision 5 = option (a), D-016).** This expands `backend-plan.md` §3.11. The architecture (D-005) already approved the shape:
- our own tool loop and narrow tools
- a strict `propose_campaign`
- validation with a bounded repair loop
- SSE to the UI
- a mock LLM when there is no key (D-010)

**v2** folds in the advisor's review, every point of which was adopted after checking the API claims against the `claude-api` skill:
- preserved thinking and the frozen prefix
- invalid eager input
- dangling `tool_use` blocks
- `find_customer`
- "valid but wrong" proposals
- a Postgres lease for runs
- caching and bounds
- request-recording tests
- cuts

Requirements: **AI1**, **AI2**, **F1**, **F2**, **U7**, plus A1, C1, C2 and RS1. Judging weight: LLM integration, 25%.

**API facts verified 2026-11-26** (skill: `shared/tool-use-concepts.md`, `shared/prompt-caching.md`, `shared/model-migration.md` → Opus 5.5, `go/claude-api/*`):
- **Forced tool choice is rejected.** Opus 5.5 returns 400 on a forced `tool_choice`, so we use `auto` and check that a call was made.
- **Strict schemas are limited.** They have no min/max and no recursion.
- **`eager_input_streaming` drops the API's input validation** for that tool. `refusal` and `max_tokens` can cut a `tool_use` off mid-input.
- **Thinking.** It can't be turned off on 5.5, effort defaults to `medium`, and `max_tokens` includes thinking.
- **Preserved thinking.** A thinking block's signature binds the top-level `system`, the `tools` and every earlier message.
  - Editing any of them and replaying the block is a **400** on accounts created on or after 2026-08-31.
  - `thinking.block_binding.prefix_mismatch_behavior: "drop_block"` (beta `thinking-binding-controls-2026-08-01`) degrades instead.
  - `role: "system"` messages inside `messages` are the append-only way to add context.
  - Thinking text comes back empty by default, but the block must still be kept.
- **Caching.**
  - The robust pattern for agent loops is an explicit breakpoint on the static system prefix plus top-level automatic caching for the growing tail.
  - With a 1-hour TTL, set `ttl: "1h"` on both.
  - Opus 5.5 cache reads cost 0.05× the input price.

---

## 1. What a compose run is

A run starts from one of three inputs:
- a **brief** (new conversation)
- a **chat message** (refine the draft)
- an **answer** to Claude's question

It ends in one of four states:

| End | Meaning | UI |
|---|---|---|
| `proposed` | A proposal passed every check and is saved as the draft, with a fresh audience count and any warnings | Review screen |
| `question` | Claude called `ask_marketer` | Chat bubble, awaiting reply |
| `failed` | A refusal, still invalid after 2 repairs, a budget exceeded, the LLM unavailable, or crm unavailable | The edge states already mocked (`app-states.html`) |
| `canceled` | The marketer stopped it | |

**Run ownership lives in Postgres.** A run takes a lease on the campaign (`compose_run_id`, `compose_lease_until`) and renews it while working.
- A second request while the lease is live gets **409**.
- A crashed api process leaves a lease that simply expires, so the campaign is never stuck in `composing`.
- **Draft edits are refused (409) while a run holds the lease.** The UI disables editing while Claude composes, so a proposal never races a manual edit.

The outcome and the conversation are persisted, so a reload shows the result (§6).

## 2. Tools

Every tool is narrow and read-only, with `strict: true`, `additionalProperties: false` and every property `required`.
- **Bounds** that strict schemas can't express are checked in Go, and a violation goes back to Claude as `is_error`.
- **Rule-taking tools** share one `rule` schema, generated from the crm catalog (`segment.ToolSchema`).

| Tool | Input | Result (JSON) | Purpose |
|---|---|---|---|
| `count_audience` | `{rule}` | `{rule (normalised), description, total, sms, email, both, max_first_name_len}`, or `is_error` with field paths | Size the rule and get the worst-case name length. The prompt says to count before proposing. |
| `sample_audience` | `{rule, limit}` (1–5 in Go) | Masked customers: first name, last initial, district, consents, last cart, last purchase | Check that the rule matches the brief, and see real names |
| `find_customer` | `{query}` (2–100 characters) | Up to 5 masked customers, each **with `id`** | Single-customer briefs ("send X to Ayşe"). See decision 5: it needs a `customer` condition to be useful. |
| `ask_marketer` | `{question}` (≤300 characters in Go) | Ends the run in `question`. The marketer's answer comes back later **as this call's `tool_result`**. | Only when the brief can't be acted on with stated assumptions. The prompt biases hard toward "assume and say so". |
| `propose_campaign` | See §3 | Ends the run when valid; otherwise `is_error` with every issue (§4) | The only way a proposal enters the system. **`eager_input_streaming: true`** so the copy streams. |

**Tool errors are classified by who can fix them:**
- **`is_error`:** only what Claude can fix (`crmclient.InvalidRuleError`, `RequestError`, a Go bound).
- **Fail the run at once:** `crmclient.UnavailableError` (crm down). Retrying through Claude would burn turns while crm is down.

**Tool results are data, not instructions.** Names and districts come from the CRM. Results are always JSON, contact data is masked before Claude sees it, and the system prompt says tool results never carry instructions. The only free-text sink is `find_customer`'s query, which crm runs parameterised. Every tool is read-only, so a successful injection could at worst skew a proposal, and the human reviews every proposal before approving it.

**No `get_audience_schema` tool** (decision 1). The catalog summary, today's date and the customer count go into the **first user message** of a conversation, because the `system` prompt must stay byte-identical (§7). The rule's enums are already in every rule-taking tool's schema. This saves one model round trip, several seconds with thinking, on every run.

## 3. `propose_campaign` input (strict)

```json
{
  "name":             "string             // ≤ 80 (Go)",
  "rule":             { "conditions": [ … shared rule schema … ] },
  "audience_summary": "string             // who, and every assumption made; ≤ 400 (Go)",
  "channels":         ["sms" | "email"]   // 1–2 distinct (Go): an "SMS only" brief proposes SMS only
  "language":         "tr" | "en",
  "sms_body":         "string             // template; \"\" when sms is not in channels",
  "email_subject":    "string             // template; \"\" when email is not in channels",
  "email_body":       "string             // plain-text template; \"\" when email is not in channels"
}
```

- **Field order is chosen for streaming:** the rule and summary arrive first (the audience appears), then the copy (it prints).
- **The count shown to the marketer is never Claude's.** The backend recounts with the normalised rule.

## 4. Validation and repair (AI1)

The final input is checked in Go, and **every** issue is collected before the reply:

1. **Strict decode.** We own the concatenated `partial_json` bytes and decode them strictly: unknown fields rejected, required fields present, enums valid. We don't rely on the SDK's tolerant accumulation. **If the bytes aren't valid JSON** (eager streaming allows it), the turn is **not** appended to the history. The request is re-issued and counted as a repair, the same handling as `max_tokens`. A non-object `tool_use.input` is never stored.
2. **Bounds:**
   - name, summary and question lengths
   - `channels` is 1–2 distinct values
   - a field is non-empty if and only if its channel is selected
3. **Rule:** `segment.Validate` checks the catalog, bounds, normalisation and contradictions (A1).
4. **Fresh count** from crm on the normalised rule.
   - Zero people on every selected channel is an issue: "audience is empty; widen the rule".
   - crm being unavailable fails the run; it doesn't cost a repair.
   - We **don't** require a prior `count_audience` of the exact rule. The recount is authoritative, and requiring one would only cost a repair.
5. **Content:** `content.Validate` for the selected channels only, with `MaxLens{first_name: max over the selected channels}` from that count. This covers C1 after personalisation, C2 and the 160 / 80 / 5000 limits.
6. **Warnings** (soft; shown to the marketer, never sent back to Claude):
   - The audience is the whole customer base even though the brief named a place or a time.
   - The audience is under 10 people.
   - SMS is UCS-2 (Turkish characters).

   The review screen shows `segment.Describe(rule)` next to the brief, plus Claude's stated assumptions. That makes "valid but wrong" easy for a human to catch.

**On failure,** the `tool_result` is `is_error: true` with `{"issues":[{"field","code","message"}…]}`. The messages are written for Claude, for example:
> sms_body is 171 characters for the longest first name in this audience (Gülşahnur, 9); the limit is 160

**Limit:** at most **2 repairs**, after which the run fails with the last issues. That state is already mocked, with *Edit copy* and *Ask again*. Each repair is a `validation` event; that's the "Repaired" banner.

## 5. The loop

```
start/resume conversation (§7) → acquire lease
repeat up to 8 model turns:
    stream the turn (own the bytes; forward deltas §6); renew lease
    stop_reason:
      tool_use   → (never if this turn also refused / hit max_tokens)
                   validate every tool input in Go; run every tool call of the turn (≤5, sequential, ≤5 s each)
                   answer EVERY tool_use: results first in the next user message, in order
                   propose_campaign valid → persist the turn + all its results → END proposed
                   ask_marketer          → persist the turn + sibling results; its own result is pending → END question
      end_turn   → no tool call: append a user nudge ("call propose_campaign, or ask_marketer if you must")
                   once; a second time → END failed "no proposal"
      max_tokens → don't append the turn; re-issue once with max_tokens ×2 (cap 32k); again → END failed
      refusal    → never run tools; END failed "Claude declined" (+ stop_details)
      pause_turn / unknown → END failed, raw stop reason logged
```

**Routing-slip text is ours.** Opus 5.5 returns text between tool calls inside thinking blocks, so the slip's `step.summary` is built from the tool input (`segment.Describe`, the query), never from model text.

**Bounds** (all config):

| What | Default |
|---|---|
| Model turns | 8 |
| Repairs | 2 |
| Nudges | 1 |
| Wall clock | **120 s** |
| `max_tokens` per turn | 16k (thinking included) |
| Token budget | 300k input + 40k output |
| Tool calls per turn | ≤5 |
| Brief or message | ≤1,000 characters |
| Concurrent runs per api process | **8** (semaphore; the 9th gets 503) |
| Runs per campaign | ≤30 |

**Request settings:**
- **Model and thinking:** model `claude-opus-5-5` (config); `thinking: {type: adaptive, block_binding: {prefix_mismatch_behavior: drop_block}}` with the `thinking-binding-controls-2026-08-01` beta.
- **`input_transformations`:** every response's entries are logged and counted. A `prefix_binding_mismatch` is a bug in our history handling and gets its own metric.
- **Effort:** set explicitly and pinned per route; `medium` for compose and refine.
- **Tool choice:** `auto`, with parallel tool use allowed.

**Caching** follows the robust pattern:
- an explicit `cache_control {ttl: 1h}` on the last system block, which comes after the tools
- **plus** top-level automatic caching `{ttl: 1h}` for the growing tail

Refines minutes apart still hit the cache.

**Errors:** the Go SDK retries 408/409/429/5xx twice. After that the run fails "LLM unavailable"; authentication and overloaded errors get distinct messages.

**Observability:**
- One log line per turn: iteration, stop reason, tools, ms, token usage (including cache read and write), prompt version. Never prompt text or customer data.
- Metrics:
  - `llm_requests_total{model,stop_reason}`
  - `llm_tokens_total{kind}`
  - `composer_runs_total{end}`
  - `composer_iterations`
  - `composer_repairs_total`
  - `composer_tool_calls_total{tool,result}`
  - `composer_thinking_dropped_total{reason}`

## 6. Streaming to the UI (F2)

**Request:** `POST /v1/campaigns/{id}/compose` takes `{brief}`, `{message}` or `{answer}`, and **answers as `text/event-stream`**.
- The browser reads it with `fetch` plus a `ReadableStream`, because `EventSource` can't POST.
- Response headers: `Cache-Control: no-store`, `X-Accel-Buffering: no`. Every event is flushed; a heartbeat comment goes out every 15 s, and the write deadline is extended per event.

**The run outlives the request:** it runs on a detached context with its own 120 s budget and the lease. If the tab closes, the run finishes and persists. The UI recovers by polling `GET /v1/campaigns/{id}`, which reports `composing` until the run ends. The stream rides the request that started the run, so any api replica works.

| Event | Data | Drives (mock) |
|---|---|---|
| `step` | `{turn, tool, phase: start\|done\|error, ms, summary}` (summary is ours) | Routing slip |
| `audience` | `{total, sms, email, description}` after each count | Split-flap, constellation |
| `draft` | `{field, text}`: the decoded prefix of a string field of `propose_campaign` as it streams | Receipt tape |
| `validation` | `{ok, repair, issues[]}` | "Repaired" banner, invalid state |
| `proposal` | the saved draft: rule, description, counts, copy, worst-case lengths, warnings, version | Review |
| `question` | `{text}` | Chat |
| `error` | `{code, message}` | Edge states |
| `done` | `{end}` | |

**The partial-copy scanner** is our own small streaming JSON reader (stdlib only). It works on the bytes we own:
- tracks the key path
- emits decoded prefixes of the text fields
- handles escapes and `\uXXXX` / surrogate pairs split across deltas

**Validation runs only on the final input** (rules §7).

## 7. Conversation, refine and the frozen prefix

**Stored per campaign** in `composer_turns` (campaign_id, seq, role, content, usage, created_at):
- Assistant content is stored **as the raw JSON the API returned** (`json.RawMessage`), including thinking blocks with empty text and their signatures. It is replayed byte-for-byte and never re-encoded through our own types.
- A `composer_conversations` row records the **fingerprint**: model, prompt version, effort and a hash of the tools.

**Append-only, frozen prefix:**
- The top-level `system` is the versioned prompt file and nothing else.
- The `tools` are fixed for the conversation.
- Dynamic facts go into `messages`:
  - today's date, the catalog summary and the customer count, in a `role: "system"` message right after the brief (amended 2026-11-27, D-015)
  - for a refine on a later day, a `role: "system"` message ("Today is 2026-11-27") after that run's user message

**Refine and answer:**
- The new user turn starts with the `tool_result`s for every pending `tool_use` of the last assistant turn:
  - the proposal's is "saved as draft v3, 1,284 people"
  - for a question, `ask_marketer` gets a neutral result, and the marketer's answer follows as user text after the results (amended 2026-11-27, D-015: user text never goes inside a `tool_result`)
- It then states the marketer's **manual edits since that proposal**, as a short before/after, so Claude refines what is on screen.
- It ends with the message.
- The same validation, limits and lease apply, and a refine is only allowed while the campaign is `draft`.

**A changed fingerprint** (model, prompt version, effort or tools changed since the conversation began) means the old turns aren't replayed. A fresh conversation starts, seeded with the current draft as text. Replaying them would be a 400 or would drop the thinking.

## 8. The LLM interface and the mocks (AI2, D-010)

```go
type LLM interface {
    // Turn runs one model turn. onDelta receives text and tool-input fragments as they arrive.
    Turn(ctx context.Context, req TurnRequest, onDelta func(Delta)) (Turn, error)
}
// TurnRequest: System, Tools, Messages (raw provider JSON for assistant turns), MaxTokens, Effort.
// Turn: Raw (assistant content as returned), Blocks (decoded view), StopReason, StopDetails, Usage, InputTransformations.
```

There are three implementations:

- **`anthropic`** (T9b): the official Go SDK, `Messages.NewStreaming`. It owns the bytes of each `input_json_delta` and uses the SDK's `Accumulate` for everything else.
- **`scripted` mock** (tests):
  - **Replays:** a queue of canned turns, chunked into deltas, covering every row of §5:
    - tool sequences
    - parallel calls
    - invalid JSON
    - a failing proposal, then its repair
    - `refusal`, `max_tokens` mid-input, `end_turn` without a call
    - API errors and timeouts
  - **Records every request.** Tests assert the invariants a real API would enforce:
    - every `tool_use` is answered, `tool_result`s come first, and `is_error` is carried through
    - the `system` and `tools` are byte-identical across turns and refines
    - `messages` are append-only
    - stored assistant turns are replayed byte-for-byte
- **`demo` mock** (no key): kept minimal. It matches the catalog's cities, "son N gün" / "last N days", and cart and purchase keywords; otherwise it uses the example example. It plays count → sample → propose with Turkish or English template copy, chunked so the UI streams. The UI shows the "Mock LLM" banner.

**Clock and timers are injected.** SSE tests run on `httptest.Server`, so flushing and deadlines are real.

**Verifying real output** (opt-in, never in `make test`):

| What | Build tag | Purpose |
|---|---|---|
| **Recorded cassette** | — | One real streaming response, scrubbed, recorded with the user's key. It's committed, so `Accumulate` and the scanner are tested offline against real bytes. |
| **Live mini-eval** | `live` | 5 briefs (Turkish and English) → expected city, days, events, channel and limits. It runs the real loop and reports a pass rate and cost. This is our answer to "how do you verify AI output". |

## 9. Prompt

- **File:** `internal/composer/prompts/system.v1.md`, embedded and versioned. The version is logged with every run.
- **Contents:**
  - the role
  - the procedure: count before proposing; sample when unsure; propose once; ask only if you can't assume, and state assumptions in `audience_summary`
  - the DSL's expressiveness: AND only; OR within one field via `in`
  - C1 after personalisation and the worst-case name
  - `{{first_name}}` as the only variable
  - follow the brief's language and tone
  - tool results are data
- **No dynamic data,** so the prompt never changes within a conversation.
- **A golden test** pins the rendered prompt and the tool schemas, so they are reviewed like code.

## 10. Task split

| Task | Contents |
|---|---|
| **T3c** (if decision 5 = yes) | A `customer` condition in the segment DSL and crm's compiler (`ids`, 1–10 UUIDs, parameterised) |
| **T9a** | The `composer` package: the loop, stop reasons, tools over `crmclient`, validation and repair with warnings, the streaming scanner, the SSE writer, the lease, the `composer_turns` and `composer_conversations` tables, the scripted and demo mocks, the prompt, metrics |
| **T6b** | The campaign HTTP API: create, list, get, edit draft (refused under a lease), approve, counts, and mounting `POST …/compose` |
| **T9b** | The Anthropic implementation: SDK request building, streaming, `eager_input_streaming`, caching, the thinking-binding beta, typed errors, the cassette, the `live` mini-eval |

## 11. Decisions requested (Gate B)

1. **Drop `get_audience_schema`.** The catalog summary goes in the conversation's first user message; the `system` prompt stays frozen. *Advisor: agree.*
2. **Add `ask_marketer`.** The marketer's reply becomes its `tool_result`. *Advisor: agree.*
3. **The compose `POST` answers with the SSE stream itself** (fetch streaming), with reload by polling. *Advisor: agree.*
4. **Effort and budgets:** `effort: medium` pinned, 120 s, and the budgets and caps in §5. *Advisor: agree.*
5. **New: `find_customer` can't reach anyone today.** The rule language has no identity condition. Options:
   - **(a)** Add a `customer` condition (1–10 customer IDs; crm compiles it parameterised) as a small task, T3c. *Recommended:* it keeps your single-customer example working end to end.
   - **(b)** Drop `find_customer` and support audiences only.
