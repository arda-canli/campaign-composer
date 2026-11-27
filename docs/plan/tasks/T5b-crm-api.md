## Task T5b: CRM HTTP API and the typed client

**Goal:** crm serves its audience, customer and consent queries over an authenticated HTTP API. The app (composer tools, the approval export, the worker's consent re-check) calls it through a typed Go client.

**Requirements:** A1, A2, U4, U6, F1 (audience count shown).

**Context:**
- `docs/plan/backend-plan.md` §3.6, §3.7 and §3.10
- `internal/crm/store` and `internal/crm/segmentsql` (T5a)
- `internal/segment` (`Validate`, `DefaultCatalog`, `ToolSchema`, `Describe`)
- `internal/platform/*` (httpx, `WriteDecodeError`, service, config, clock)

**Scope:**
- `internal/crm/api` (handlers)
- `internal/crmclient`
- `cmd/crm` serve wiring
- `.env.example` and compose: `CRM_API_TOKEN`

**Out of scope:** any app code.

### API (every route behind bearer auth `CRM_API_TOKEN`, plus an optional `CRM_API_TOKEN_NEXT`; body limit 256 KiB; strict JSON)

| Route | Request | Response |
|---|---|---|
| `GET /v1/audience/schema` | — | `{"catalog": <segment catalog as JSON>, "tool_schema": <segment.ToolSchema>, "today": "YYYY-MM-DD", "customers": N}` |
| `POST /v1/audience/count` | `{"rule": Rule}` | `{"rule": <normalised rule>, "description": "...", "total": n, "sms": n, "email": n, "max_first_name_len": {"sms": n, "email": n}}` |
| `POST /v1/audience/sample` | `{"rule": Rule, "limit": 1..10, "seed": "opt"}` | `{"customers": [SampleCustomer…]}`, masked |
| `GET /v1/customers?query=&limit=` | query 2..100 chars, limit ≤ 5 | `{"customers": [SampleCustomer…]}`, masked |
| `POST /v1/audience/export` | `{"rule": Rule, "channel": "sms"\|"email", "after": "uuid"?, "limit": 1..1000}` | `{"recipients": [{id, first_name, address, language}], "next": "uuid"\|null}` |
| `POST /v1/consents/check` | `{"channel": "sms"\|"email", "customer_ids": [≤100 uuid]}` | `{"consented": [uuid…]}` |
| `PATCH /v1/customers/{id}/consents` | `{"sms": bool?, "email": bool?}` (at least one) | 200 `{"sms": bool, "email": bool}`, or 404 |

**Behaviour:**
- **Rule validation:** every rule-taking route runs `segment.Validate(rule, catalog)`. Failures → **422** problem with `code: "invalid_rule"` and `errors` = the `FieldError`s mapped to `httpx.FieldError{Field: Path, Code, Message}`. The normalised rule is what reaches the store.
- **Catalog:** built at startup from `store.Cities()` and refreshed every 5 min in the background. A failed refresh keeps the last good catalog and logs a warning.
- **`today`/`now`:** from the injected clock, so tests are deterministic.
- **Errors:** a store timeout → 503 `unavailable`; unknown customer → 404; bad limits → 422.

**Metrics:**
- `crm_queries_total{op,result}`
- `crm_query_duration_seconds{op}`
- `crm_catalog_refresh_total{result}`

### Client (`internal/crmclient`)

```go
type Options struct{ BaseURL string; Token config.Secret; Timeout time.Duration /* default 5s */; HTTPClient *http.Client }
func New(o Options) (*Client, error)
func (c *Client) Schema(ctx) (Schema, error)
func (c *Client) Count(ctx, r segment.Rule) (Count, error)
func (c *Client) Sample(ctx, r segment.Rule, limit int, seed string) ([]Customer, error)
func (c *Client) FindCustomers(ctx, query string, limit int) ([]Customer, error)
func (c *Client) Export(ctx, r segment.Rule, channel string, after *uuid.UUID, limit int) (page []Recipient, next *uuid.UUID, err error)
func (c *Client) ConsentedIDs(ctx, channel string, ids []uuid.UUID) ([]uuid.UUID, error)
func (c *Client) SetConsent(ctx, id uuid.UUID, sms, email *bool) (ConsentState, error)
// Typed errors: *InvalidRuleError{Errors []segment.FieldError}, *NotFoundError, *UnavailableError (5xx/timeout/network), *RequestError (other 4xx).
```

- No retries inside the client; callers decide.
- Keep-alive is tuned like `providerclient`.
- Request IDs propagate as `X-Request-ID`.

### Acceptance

| # | Behaviour |
|---|---|
| 1 | Handler tests through the full chain against a `pgtest` DB seeded with T5a's tiny fixture: every route's happy path and its error rows (401, 422 `invalid_rule` with field paths, 404, limit bounds, more than 100 IDs). |
| 2 | **Normalisation shows through:** `{"field":"city","values":["istanbul"]}` comes back as `"İstanbul"` in the `count` response's `rule`. |
| 3 | **Masking:** no unmasked email or phone appears in `sample`, `customers` or any log line (assert on captured logs). `export` returns unmasked addresses. |
| 4 | **Export pagination via the client:** walking `next` over 2,500 matching rows yields each recipient once. |
| 5 | **Catalog refresh:** a new city inserted after startup becomes valid after a forced refresh (expose `RefreshCatalog(ctx)` for tests). A failing refresh keeps the old catalog. |
| 6 | **Client typed errors** against fake handlers: 422 → `InvalidRuleError` with the field errors; 404; 503 and a closed port → `UnavailableError`; deadline. |
| 7 | **`cmd/crm` serve `run`** with the token: an authenticated `count` works end to end. Config errors are listed together. |
| 8 | **Gates:** `make test` and `make lint` green. |

**Constraints:**
- Libraries: what's already in `go.mod`.
- No `time.Sleep` in tests; the clock is injected.

**Report format:**
1. The files.
2. Red and green.
3. The final `make test` and `make lint`.
4. Deviations.
5. Open questions.
