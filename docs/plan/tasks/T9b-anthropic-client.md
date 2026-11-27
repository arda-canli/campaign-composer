## Task T9b: The Anthropic client behind `llm.LLM`

**Goal:** a production implementation of `internal/composer/llm.LLM` on the official Go SDK (`github.com/anthropics/anthropic-sdk-go`), streaming. With `ANTHROPIC_API_KEY` set, the composer runs on Claude (`claude-opus-5-5` by default) exactly as it runs on the scripted and demo mocks. Nothing in the engine changes.

**Requirements:** U7, AI1, AI2, F1, F2, RS1; rules §7 (all of it); `docs/plan/composer-design.md` §5 "Request settings" + "Caching" + "Errors" + "Observability", §8 ("`anthropic`" and "Verifying real output"), D-015 and its 2026-11-27 amendment.

**Read §7 first: the advisor's review amendments override anything above them.**

**Read first** (rules §7: never guess SDK names or API shapes). The claude-api skill files are under `/private/tmp/claude-501/bundled-skills/2.1.294/2409be76657f59d9d8d02ecd7d777bd4/claude-api/`:
- `go/claude-api/README.md`, `go/claude-api/streaming.md`, `go/claude-api/tool-use.md`
- `shared/tool-use-concepts.md` (the "Eager input streaming" section)
- `shared/prompt-caching.md`
- `shared/model-migration.md` (Claude Opus 5.5 sections, preserved thinking)
- `shared/error-codes.md`
- `shared/preserved-thinking-migration.md` (what `input_transformations` look like)

Then **verify every SDK symbol you use with `go doc`** against the module you pin (e.g. `go doc github.com/anthropics/anthropic-sdk-go.BetaMessageNewParams`). Where the skill and the SDK disagree, the SDK you pinned wins; report it.

**Scope:**
- new package `internal/composer/llm/anthropic`
- `cmd/app`: the LLM selection and config, moved into a new `cmd/app/llm.go`; the old `newLLM` and `effectiveLLMMode` in `api.go` are removed
- `go.mod`/`go.sum` (the SDK, pinned to its latest release)

**Out of scope:**
- the engine, prompts and tool schemas (frozen and versioned; a change needs the orchestrator)
- `docker-compose.yml`, `.env.example`, `Makefile` (another task is editing them; list the lines you need)
- the frontend

### 1. Request building (`TurnRequest` → one streaming request)

| Field | Value |
|---|---|
| Endpoint | the SDK's **streaming** Messages call. Use the **Beta** namespace, because `thinking.block_binding` needs the beta header. |
| Betas | `thinking-binding-controls-2026-08-01` |
| `model` | from config (`LLM_MODEL`, default `claude-opus-5-5`) |
| `max_tokens` | `req.MaxTokens` (it includes thinking) |
| `thinking` | `{type: "adaptive", block_binding: {prefix_mismatch_behavior: "drop_block"}}`. **Never** `disabled`/`enabled` (400 on Opus 5.5). |
| `output_config.effort` | `req.Effort` (the engine pins it per route). Config rejects values outside the documented set (`low`, `medium`, `high`, `xhigh`, `max`). |
| `system` | one text block `req.System` with `cache_control {type: ephemeral, ttl: "1h"}` |
| top-level `cache_control` | automatic caching `{type: ephemeral, ttl: "1h"}`, for the growing tail |
| `tools` | each `llm.Tool` → a custom tool with `name`, `description`, `input_schema` (verbatim map), `strict` and `eager_input_streaming` as flagged. **Order kept.** No `cache_control` on tools: the system breakpoint covers tools + system. |
| `tool_choice` | **not sent** (auto). Forced choice is a 400 on Opus 5.5. |
| `messages` | see below |

**Messages:**
- **User messages:** text and `tool_result` blocks (`tool_use_id`, the content string, and `is_error` only when true).
- **System messages** (`llm.RoleSystem`): sent as `role: "system"` entries inside `messages`. That is the documented append-only way to add context; find the documentation and the SDK representation. If the SDK's typed params can't express it, use the SDK's own documented raw override mechanism (verify it in the SDK source) rather than hand-rolling HTTP.
- **Assistant messages:** `Message.Raw`, the content array returned by this client earlier, sent **byte for byte**. Thinking signatures bind the prefix. A re-marshal that reorders keys or re-escapes text is a defect even if the API accepts it. Use the SDK's raw-JSON override for the content (or the whole message) and prove it with a request-body test.
- Never send `temperature`, `top_p`, `top_k` or an assistant prefill.

**Client options:**
- API key from config as a `config.Secret`; never logged, never in an error string.
- `option.WithBaseURL` only from tests.
- `MaxRetries` 2 (the SDK default, set explicitly).
- A per-request timeout from config (default 120 s, matching the engine's run budget; the engine's ctx deadline still wins).
- The HTTP client is a plain one with a proxy from the environment allowed. This is the one outbound internet call in the system.

### 2. Streaming (`onDelta` and the returned `Turn`)

**Deltas:**
- `text_delta` → `DeltaText`
- a `tool_use` block start → `DeltaToolStart` (id, name)
- each `input_json_delta` → `DeltaToolInput` with the **exact** `partial_json` fragment
- `Index` is the content block index

**Tool input bytes:** this client **owns** them. A tool_use block's `Input` is the byte-for-byte concatenation of its fragments; empty fragments give `{}` only if the API sent no fragments at all (verify what the API sends for an empty input). Do not take the input from the SDK's accumulated, tolerant parse.

**`Raw`:** the content array for replay, built in content-block order.
- Thinking blocks with their `signature` (and redacted thinking with `data`) exactly as streamed (thinking text may be empty on Opus 5.5 by default; keep the block anyway).
- Text blocks.
- tool_use blocks with `id`, `name` and **`input` = our concatenated bytes**.
- **If a tool_use's bytes aren't valid JSON** (eager streaming, or a `max_tokens`/`refusal` cut), `Raw` must not be replayable. Return it anyway with `Turn.Blocks` carrying the raw bytes. The engine already refuses to append such a turn (design §4). Document this on the type.

**The rest of the `Turn`:**
- `StopReason` as received (`end_turn`, `tool_use`, `max_tokens`, `refusal`, `pause_turn`, or any new string).
- `StopDetails`: for `refusal`, the category and explanation, formatted `category: explanation`.
- `Usage`: input, output, cache read, cache write.
- `InputTransformations`: from the response. Find where the API reports them on a streamed response (message_start or the final message; check the docs and the SDK), map them to `llm.Transformation`, and log unknown types once at WARN.

**Mid-stream errors:** an SSE `error` event (e.g. `overloaded_error`) or a broken connection after some deltas → return an `*llm.APIError` (kind from the error type). Deltas already delivered stay delivered; the engine handles it.

**Cancellation:** ctx cancel → return `ctx.Err()` (wrapped), promptly, with the stream closed.

### 3. Errors → `llm.APIError`

| SDK / HTTP | Kind |
|---|---|
| 401, 403 | `ErrAuth` (detail says to check the key; no key text) |
| 400, 404, 413, 422 | `ErrInvalidRequest` (the API's message, which carries no key) |
| 429 after the SDK's retries | `ErrRateLimited` |
| 529, `overloaded_error` | `ErrOverloaded` |
| other 5xx, network, timeout | `ErrUnavailable` |
| anything else | `ErrOther` |

Use the SDK's typed error (verify its name and fields with `go doc`), not string matching. The request id (`request-id` header) goes into the error message and one log line, so a failure can be traced at Anthropic.

### 4. Wiring (`cmd/app/llm.go`)

**`LLM_MODE`:**
- `demo`: the demo LLM.
- `anthropic`: this client; startup **fails** without `ANTHROPIC_API_KEY`.
- `auto` (default): anthropic when the key is set, else demo, with one INFO line saying which and why (never the key).

Also:
- `/v1/app` reports the effective mode and model (the existing `api.LLMAnthropic` / `api.LLMDemo`).
- `LLM_MODEL` (default `claude-opus-5-5`), `LLM_EFFORT` (validated), `LLM_TIMEOUT` (default 120 s).
- The "ignored key" WARN from T10a goes away; the config tests change accordingly.
- **The demo and test stacks are unchanged.** Compose sets no key, so `auto` → demo; `make test` never constructs this client against the network.

### 5. Tests (offline, in `make test`)

**The fake Anthropic server:**
- An `httptest.Server` that records each request (headers + body) and answers with **SSE fixtures** from `testdata/*.sse`.
- Write the fixtures by hand from the streaming event format in the docs: `message_start`, `content_block_start`/`delta`/`stop`, `message_delta`, `message_stop`, `ping`, `error`.
- The fixture writer splits fragments in hostile places: inside an escape, inside a multi-byte character, an empty `partial_json`.

**Acceptance.** Assertion-level red first, per row.

| # | Behaviour |
|---|---|
| 1 | **Request body** (decoded JSON, asserted field by field): model; max_tokens; thinking adaptive with block_binding drop_block; the beta header present; output_config.effort; the system block with the 1h cache_control; top-level cache_control 1h; tools in order with strict, eager and schema verbatim; **no** tool_choice, temperature or prefill. |
| 2 | **Messages:** user text; tool_results in the order given with is_error; `role: "system"` entries where the conversation has them; assistant `Raw` **byte-identical** inside the request body (find the bytes in the raw request body). |
| 3 | **Streaming:** text deltas in order; tool start and input fragments exact (concatenation = fixture bytes); two parallel tool_use blocks keep their own bytes; a thinking block (empty text, a signature) lands in `Raw` with its signature; `Usage` with cache read/write; `InputTransformations` (a fixture with a `thinking_dropped` / `prefix_binding_mismatch` entry). |
| 4 | **Stop reasons:** `end_turn`; `tool_use`; `max_tokens` cutting tool input mid-string (bytes returned as-is, invalid JSON, `Raw` documented as not replayable); `refusal` with category and explanation; `pause_turn`; an unknown string kept. |
| 5 | **Errors:** each row of §3 (with `MaxRetries` set so the test counts the SDK's attempts: a 429 then 200 succeeds; three 429s → `ErrRateLimited`); a mid-stream `error` event → `ErrOverloaded` after the earlier deltas were delivered; a connection cut mid-stream → `ErrUnavailable`; ctx cancel → prompt return with `ctx.Err()`; request id in the error. |
| 6 | **The engine on this client:** the existing engine test harness drives one full compose run (count → sample → propose) against the fake server with fixtures. The proposal is validated, deltas stream, and every request passes `llm.CheckInvariants`: frozen system and tools, append-only, byte-identical replay, system placement. |
| 7 | **No secrets:** captured logs and every error string contain no key (tests use a recognizable fake key and grep for it). |
| 8 | **Wiring:** the mode table (`auto` ± key, `demo` with a key, `anthropic` without a key fails, effort validation); `/v1/app` reports the effective mode. |
| 9 | **Gates:** full Go suite with `-race`, lint 0, vet, gofmt; `make test` makes no external call (the fake server only). |

### 6. Real-output verification, built but **not run** (needs the user's key and approval; costs money)

**A cassette recorder** (`go run -tags live ./internal/composer/llm/anthropic/cmd/record`, or a `live`-tagged test):
- Runs one short real compose turn and writes the raw SSE stream to `testdata/cassette-*.sse`.
- **Scrubbed:** no key, no `request-id`, no organization id, no anthropic-ratelimit headers. The body has no personal data, since the seed is fake and addresses are masked in tool results.
- A normal test replays the committed cassette through §2, so the decoder is proven on real bytes.
- Until a cassette exists, that test skips with a message naming the command.

**The live mini-eval** (`go test -tags live ./internal/composer/eval/...` or similar):
- 5 briefs (3 Turkish incl. the example brief, 2 English), each with expectations: the city condition, the day window, cart_add without purchase where asked, channels, C1 limits after rendering for the longest name.
- Runs the **real engine** against an in-process crm on the test Postgres with the seed (reuse the `cmd/app` stack helpers or `crm/apitest`).
- Prints a table: pass/fail per expectation, iterations, repairs, tokens (incl. cache read/write) and an estimated cost from the per-MTok prices in config.
- Exits non-zero below 4/5.
- `make eval` runs it and refuses to start without `ANTHROPIC_API_KEY` (the target only, no network otherwise). Put the target text in your report; another task owns the Makefile right now.

**Constraints:**
- The SDK is the only new module.
- No hand-rolled HTTP to Anthropic; the SDK's transport, retries and SSE decoder.
- Comments explain why.
- No `time.Sleep` in tests.

**Report:**
1. The files.
2. Red and green per row.
3. The SDK version, and every place where the skill docs and the SDK differed.
4. How `role: "system"` messages and byte-identical assistant replay are expressed in the SDK, with the evidence (`go doc` output or SDK source lines).
5. The final commands.
6. The Makefile and `.env.example` lines needed.
7. Deviations.
8. Open questions.

### 7. Amendments after the advisor's review (2026-11-27); these override §1–§6

The Fable advisor read the SDK source (`anthropic-sdk-go` v1.84.0) and the skill docs. The orchestrator spot-checked the SDK lines cited. Pin **v1.84.0 or later**, and re-verify every line cited below against the version you pin.

1. **Classify by error type first, then status.**
   - A mid-stream SSE `error` event surfaces with the **open stream's status, 200** (`packages/ssestream/ssestream.go`, `richErrorDecoder`). The kind is only in `err.Type()`.
   - Map `overloaded_error` → `ErrOverloaded`, `rate_limit_error` → `ErrRateLimited`, `api_error` → `ErrUnavailable`, `authentication_error`/`permission_error` → `ErrAuth`, `invalid_request_error`/`not_found_error`/`request_too_large` → `ErrInvalidRequest`; then fall back to §3's status table.
   - Say why in a comment. Row 5's mid-stream case must go through this path.
2. **The byte-identical replay needs a specific encoding of `Raw`.**
   - The SDK honours `param.Override` on a message param, but re-encodes it **compact with HTML escaping on** (`packages/param/encoder.go`, `internal/encoding/json/shims/shims.go: EscapeHTMLByDefault = true`). So `<`, `>`, `&`, U+2028 and U+2029 become `\u003c` and so on.
   - **Build `Raw` with the standard library `encoding/json` defaults** (compact, HTML escaping on), so the SDK's pass is a no-op.
   - Row 2 stays as written. Add a case with `<`, `&` and U+2028 in the copy.
   - Do **not** use the role-system raw override: `role: "system"` is typed (`BetaMessageParamRoleSystem`). Don't use `NewBetaSystemMessage`: it's the per-message `output_config` form.
3. **Never take `Raw` or any tool `Input` from the SDK's `Accumulate`.**
   - `betamessageutil.go` silently rewrites non-JSON tool input to `{}` ("so the block marshals"), so a `max_tokens` cut would look replayable.
   - `Accumulate` also errors on an out-of-order `content_block_start`.
   - Build the blocks yourself, keyed by `index`; deltas and stops of open blocks may interleave.
   - Take usage and the stop fields from the events directly, or from `Accumulate` only for those.
   - **Unknown block types** from `content_block_start` pass through to `Raw` verbatim.
4. **`input_transformations`** arrive on **`message_start.message`**, and again on the final `message_delta` only after a mid-stream fallback (SDK `BetaMessage.InputTransformations`, `BetaRawMessageDeltaEvent.InputTransformations`; the skill's `preserved-thinking-migration/drop_block_probe.py` reads them the same way). Merge both. Row 3's fixture puts the entry in `message_start`.
5. **No environment autoload.**
   - `anthropic.NewClient` reads `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_BASE_URL`, profiles and federation by itself. A key and a token together give a 401; a stray `ANTHROPIC_BASE_URL` silently redirects the one outbound call.
   - Use **`option.WithoutEnvironmentDefaults()`** + explicit `option.WithAPIKey`.
   - **New test row 10:** with those variables set to junk in the test env, the request still reaches the fake server, carrying only `X-Api-Key` (no `Authorization`).
6. **Timeouts.**
   - `option.WithRequestTimeout` is per attempt and bounds the whole stream read.
   - An SDK-internal deadline shows up as `context.DeadlineExceeded` from the SDK's own context. So check **the caller's** `ctx.Err() != nil` first; only then is it cancellation.
   - The internal timeout maps to `ErrUnavailable`. Test both.
7. **Table gaps:**
   - 408 and 409 are SDK-retried; after the retries → `ErrUnavailable`.
   - 402 (`billing_error`) → `ErrAuth`, with a message saying it is a billing/credit problem (no new kind; the interface stays as it is).
8. **Retry backoff is real time** in the SDK (`time.After`, honouring `Retry-After-Ms`/`Retry-After`). Every retry fixture sends `Retry-After-Ms: 0`, so the tests don't sleep.
9. **Live mini-eval and cassette:**
   - **A config knob for the mismatch behaviour:** `LLM_THINKING_MISMATCH` = `drop_block` (default) or `error`. The eval runs with **`error`**, so any history edit fails loudly (`model-migration.md`, the three-step check: "In CI, set `error`").
   - **The eval asserts, per turn:**
     - `input_transformations` is empty
     - `cache_read_input_tokens > 0` from the second turn on (`prompt-caching.md` § Verifying cache hits)
   - **The eval includes one refine:** a second run on the same campaign that **reloads the conversation from Postgres** (`composer_turns` bytea) and replays it. A single run never exercises storage.
   - **The cassette:** the SDK stream exposes no raw bytes, so record through `option.WithMiddleware`, teeing the response body. Keep no headers in the cassette (or scrub `request-id`, `anthropic-organization-id`, `anthropic-ratelimit-*`).
10. **Tool schemas:** `BetaToolInputSchemaParam` has typed `Properties`/`Required`/`Type` only. Pass our schema with `param.Override[BetaToolInputSchemaParam](schema)`, keeping `propose_campaign`'s ordered properties. Row 1 compares against the golden tool file **modulo the SDK's HTML escaping**.

**Recorded for the README** (orchestrator):
- **No server-side refusal fallbacks.** A fallback model can't read Opus 5.5 thinking blocks, and our conversation fingerprint pins the model; a refusal ends the run with its stated reason.
- **Caching TTLs stay as approved** (1h on the system marker and 1h on the automatic tail). The advisor notes that a 5-minute tail would cost less per turn. The live eval's cache write/read numbers decide whether to propose that change.
