## Task T10a: Wire the api process, plus the small additions the UI needs

**Goal:** the `api` role of `cmd/app` serves the whole product API, so a browser (through nginx later) can sign in, create a campaign, compose with Claude (demo LLM until T9b), edit, approve, watch it send live, and read the report.
- It assembles the merged packages: auth, campaign api, compose runner, live hub, callbacks.
- It adds four small pieces the UI needs: `/v1/app`, a `composing` flag, approval refused during a compose run, and the provider-stats proxy.
- It adds trusted-proxy handling, needed behind nginx (D-019).

**Requirements:** F1–F5, T1, U6, D-010, D-017, D-019, S2 (duplicates measured at the provider).

**Context:**
- **Packages and how to mount them** (each package's doc and its task report in `ledger.md`):
  - `internal/auth` (T6b-1)
  - `internal/campaign/api` (T6b-2): `Routes(mux, require)`, `Options` (`Catalog`, `Probes`, `ProbeTimeout`)
  - `internal/composer` (T9a-2): `NewEngine`, `Budgets`
  - `internal/composer/llm/demo` (T9a-4)
  - `internal/composer/runner` (T9a-3): `Handler`, `RoutePattern`, `Close`, `Options.CustomerCount`
  - `internal/campaign/live` (T8b): `NewHub`, `Run`, `Handler`, `RoutePattern`, `Close`
  - `internal/campaign/callbacks` (T8a)
  - `internal/campaign/approval` (T6c)
  - `internal/crmclient` (T5b): `Schema()` returns the catalog and the customer count
  - `internal/providerclient` (T4a)
  - `internal/provider` `/v1/stats` (T4b)
- **Existing `cmd/app`:** roles, `loadConfig` (errors listed together), the worker wiring in `worker.go`, the insert-only queue client, and the shutdown order.

**Scope:**
- `cmd/app` (a new `api.go` for the api-role wiring, plus config and tests)
- small additions in `internal/auth` (trusted proxies), `internal/campaign/domain` + `store` (the lease field on reads), `internal/campaign/api` (the `composing` field, `/v1/app`, provider stats), `internal/campaign/approval` (refuse during a lease), `internal/providerclient` (`Stats`)
- `docker-compose.yml` / `.env.example` (the api environment only)

**Out of scope:**
- the web container
- the crm seed service and the smoke test (T10b)
- the Anthropic client (T9b)

### 1. The api role (`cmd/app/api.go`)

Build in this order and **list every config error together**:

1. **`crmclient`** from `CRM_URL` and `CRM_API_TOKEN`, now required for the api role too.
2. **A catalog cache:** `Schema()` at startup, retried with backoff for up to 60 s, since crm may still be starting. It is refreshed every 5 minutes in the background.
   - It exposes `Catalog() segment.Catalog` and `CustomerCount(ctx) (int, error)`.
   - It is safe for concurrent use; an atomic pointer to a snapshot will do.
3. **Auth** from `DEMO_USERNAME`, `DEMO_PASSWORD`, `DEMO_DISPLAY_NAME`, `SESSION_SECRET` (≥32 bytes), `SESSION_SECRET_NEXT`, `SESSION_TTL`, `COOKIE_SECURE` and `TRUSTED_PROXIES` (see §2).
4. **`approval.Service`** on the insert-only River client.
5. **The campaign api.** Its probes are `GET <url>/readyz` for crm, sms-service and email-service (1 s timeout), with modes from `SMS_SERVICE_MODE` and `EMAIL_SERVICE_MODE` (default `mock`), and crm reported as `mock` too.
6. **The LLM, by `LLM_MODE`** (`auto` | `demo` | `anthropic`; default `auto`):
   - `auto` → the demo, until T9b lands.
   - `anthropic` → a config error, "the Anthropic client is not built yet (T9b)".
   - If `ANTHROPIC_API_KEY` is set while the demo is used: one WARN that it is ignored until T9b, **without logging the key**.
   - `LLM_MODEL` (default `claude-opus-5-5`) and `LLM_EFFORT` (default `medium`) feed the engine and the fingerprint.
7. **The engine and the runner** (`Location` Europe/Istanbul; `CustomerCount` from the cache). Mounted behind `auth.Require` at `runner.RoutePattern`.
8. **The live hub:** `Run` on the root ctx, mounted behind `Require` at `live.RoutePattern`.
9. **Callbacks** from `SMS_CALLBACK_SECRET`, `EMAIL_CALLBACK_SECRET` and their `_NEXT` values, mounted **without** auth.
10. **`auth.Routes`** + `api.Routes(mux, auth.Require)` + `GET /v1/app`.

**Shutdown** (after `Serve` returns): first `runner.Close` (grace 10 s), then `hub.Close`, then the queue and the pool.

The api role's `DB_MAX_CONNS` in compose is 40: the hub holds one connection, and up to 8 compose runs and the API handlers share the rest.

### 2. Trusted proxies (`internal/auth`)

- New `Options.TrustedProxies []netip.Prefix` (from `TRUSTED_PROXIES`, comma-separated CIDRs; empty = trust none).
- When `RemoteAddr` is inside a trusted prefix and `X-Real-IP` is a valid IP, the throttle keys on `X-Real-IP`; otherwise on `RemoteAddr`.
- `X-Forwarded-For` is **never** used.
- Tests:
  - trusted + `X-Real-IP` → per-client throttling
  - untrusted + `X-Real-IP` → ignored
  - a malformed header → `RemoteAddr`

### 3. The `composing` flag and approval during a run

- `domain.Campaign` gains `ComposeLeaseUntil *time.Time`, which the store's campaign reads select.
- The campaign api's `Campaign` and `CampaignSummary` gain `"composing": bool` (lease > now on the api's clock).
- `approval.Service.Approve`: in its transaction, a live lease → `store.ErrConflict` (reason "composing") → 409. Test it in approval, and in the api through the existing mapping.

### 4. `GET /v1/app` (behind `Require`)

```
{"environment": "demo"|"uat",              // APP_ENV, default "demo"
 "llm": {"mode": "demo"|"anthropic", "model": "claude-opus-5-5"},
 "user": {"username", "display_name"},
 "version": "<build version or dev>"}
```

The UI uses it for the DEMO/UAT badge, the "Mock LLM" banner and the avatar.

### 5. Provider stats (S2, measured at the provider)

- `providerclient.Client.Stats(ctx, campaignID) (contract.Stats, error)` calls `GET /v1/stats?campaign_id=`. Define `contract.Stats` from T4b's JSON.
- `GET /v1/campaigns/{id}/provider-stats` (behind `Require`) → `{"sms": Stats|null, "email": Stats|null, "checked_at"}`.
  - The two calls run concurrently with a 2 s timeout.
  - A failed channel is `null`, with the error logged but never returned.
- The report screen shows "duplicates: 0, measured at the provider" from it.

### 6. Compose (api service only)

Add to `api`:
- the `DEMO_*` variables, with demo defaults: `elif` / `demo-password` / `Elif K.`
- `SESSION_SECRET` (a demo default of ≥32 characters)
- the callback secrets, the same values the providers get
- `LLM_MODE`, `APP_ENV`
- the SMS/EMAIL service URLs and tokens, for probes and stats
- `DB_MAX_CONNS: "40"`

Document every new variable in `.env.example`, with demo values marked "DEMO ONLY". Keep api's port published for now; T10b/FE1 make it internal once `web` exists.

### Acceptance

Show assertion-level red for each row.

| # | Behaviour |
|---|---|
| 1 | **Config:** each missing or invalid variable of the api role is named, all in one error. `LLM_MODE=anthropic` → the T9b error. Defaults are as listed. The key is never logged (captured logs). |
| 2 | **End-to-end in-process** (the `cmd/app` test style: real Postgres; an in-process crm on its own DB through `apitest`; fake provider services or the real `providertest`): log in → create a campaign → **compose with the demo LLM** (read the SSE until `done`; expect `proposal`) → GET shows the draft → approve → a worker-role app in the same test sends to the provider fake → the campaign ends `completed`, and `/v1/campaigns/{id}/provider-stats` reports `duplicate_recipients: 0`. Wait on conditions, not sleeps. **This is the walking skeleton, proven in-process.** |
| 3 | **Callbacks are reachable without a session; everything else needs one** (walk `api.Patterns()`, `runner.RoutePattern`, `live.RoutePattern`, `/v1/app`, provider-stats). |
| 4 | **Composing:** `composing: true` while a run holds the lease (use a `Hang`-style LLM in the test), and an approve during it → 409. |
| 5 | **Trusted proxies,** as in §2. |
| 6 | **Catalog cache:** crm unavailable at first, then up → startup waits and succeeds. A refresh failure keeps the old snapshot. |
| 7 | **Shutdown:** a cancelled root ctx closes the runner, the hub and the servers in order, with no goroutine leak in the in-process test. |
| 8 | **Gates:** the full test command, lint and `docker compose config -q` green. |

**Constraints:**
- No new modules.
- `-race`.
- No `time.Sleep`.
- Never log secrets, addresses, the brief or the copy.

**Report:**
1. The files.
2. Red and green per row.
3. The final commands.
4. The env table (variable, default, purpose).
5. Deviations.
6. Open questions.
