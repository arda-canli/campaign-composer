## Task T6b-2: The campaign HTTP API (the UI's contract)

**Goal:** the browser's API for everything except composing:
- create a campaign from a brief, list and read campaigns
- edit the draft with server-side validation (F3), plus a dry-run check that drives the live counters
- approve
- read message lists and one message's timeline for the live and report screens
- read the system status

Every route sits behind the demo session (D-017). The JSON shapes below **are the contract the Vue app is built against**.

**Requirements:** F1 (count shown), F3 (preview, edit, approve; edits validated again), F5 (status, message details), T1, C1, C2, A1, U6.

**Context:**
- **T6b-1** `internal/auth`: `Require`, `UserFrom`.
- **T6c** `approval.Service.Approve(ctx, id, approver, version)` and its typed errors (`ValidationError`, `DependencyError`, `store.ErrNotFound`, `store.ErrConflict`).
- **T6a/T8a/T8c** `internal/campaign/store` (`CreateCampaign`, `GetCampaign`, `ListCampaigns`, `UpdateDraft`, `CountsByState`, `GetMessage`); `delivery_events`.
- **T9a-1** `content.ValidateChannels`, `segment.Validate`/`Describe`.
- `crmclient.Count`.
- **T8b** `live.Hub.Handler`, mounted by T10.
- `internal/platform/httpx` (problems, `DecodeJSON`).

**Scope:**
- a new package `internal/campaign/api`
- store additions in **new files** in `internal/campaign/store` (`views.go` + tests)

**Out of scope:**
- `cmd/app` wiring, compose (T10)
- the compose endpoint (T9a-3)
- the live SSE (T8b)
- the UI

### Handler contract

```go
type Options struct {
    Store    Store                 // consumer-side interface over *store.Store
    Approver Approver              // Approve(ctx, id, approver string, version int) (domain.Campaign, error)
    CRM      Counter               // Count(ctx, segment.Rule) (crmclient.Count, error)
    Catalog  func() segment.Catalog // current catalog (from crm's schema; refreshed by the caller)
    Probes   []Probe               // for /v1/system
    Clock    clock.Clock
    Log      *slog.Logger
    Registerer prometheus.Registerer
}
type Probe struct{ Name, Mode string; Check func(ctx context.Context) error } // e.g. "crm", "sms-service" (mode "mock")
func New(o Options) (*API, error)
func (a *API) Routes(mux *http.ServeMux, require func(http.Handler) http.Handler) // every route wrapped with require
```

The approver is always `auth.UserFrom(ctx).DisplayName`, never taken from the request body.

### Routes and shapes

| Method & path | Request | Response |
|---|---|---|
| `POST /v1/campaigns` | `{"brief": "…"}` (1–1000 runes) | **201** `Campaign`. Status `draft`, `name` = the first 60 runes of the brief (trimmed, ellipsis if cut). |
| `GET /v1/campaigns?limit=20&before=<id>` | — | `{"campaigns": [CampaignSummary], "next": "<id>"|null}`, newest first. `limit` 1–50. |
| `GET /v1/campaigns/{id}` | — | `Campaign` |
| `PATCH /v1/campaigns/{id}` | `{"version": n, "name"?, "rule"?, "sms_body"?, "email_subject"?, "email_body"?}` (absent = unchanged; `""` clears a copy field = channel off) | **200** `Campaign`, or **422** `{"code":"invalid_draft","issues":[…],"warnings":[…]}` with nothing saved |
| `POST /v1/campaigns/{id}/check` | the same body as PATCH, `version` not needed | **200** `Check`. Never saves; the review screen calls it as the marketer types. |
| `POST /v1/campaigns/{id}/approve` | `{"version": n}` | **202** `Campaign` |
| `GET /v1/campaigns/{id}/messages?channel=&state=&limit=50&before=<id>` | — | `{"messages": [MessageRow], "next": …}` |
| `GET /v1/campaigns/{id}/messages/{mid}` | — | `MessageDetail` |
| `GET /v1/system` | — | `{"services": [{"name","mode","status":"up"|"down","latency_ms"}], "checked_at"}` |

**`PATCH` and `check` validation:**
1. Merge the patch into the current draft.
2. If the rule is set, `segment.Validate` it against `Catalog()`; issues go under `rule.<path>`.
3. If the rule is valid, `CRM.Count` it. `InvalidRuleError` → issues; unavailable → **503**.
4. Run `content.ValidateChannels` for the channels whose copy is non-empty, with each channel's `MaxFirstNameLen`.

On success, PATCH stores via `UpdateDraft` with the normalised rule, its description and the **fresh count** as the audience snapshot.

**`approve` errors:** `ValidationError` → 422 `{"code":"not_approvable","issues","rule_issues","reason"}`; `DependencyError` → 503; not found → 404; conflict → 409.

**Errors:** PATCH and approve on a non-draft, or with a stale version → **409**. Problem documents throughout; `422` carries the issue arrays.

**Shapes** (snake_case JSON; times RFC 3339 UTC):

```
Campaign = {
  id, name, brief, status, version,
  rule: Rule|null, rule_description,
  sms_body, email_subject, email_body,
  channels: ["sms","email"],                 // derived: the channels whose copy is non-empty
  audience: {total, sms, email, max_first_name_len:{sms,email}}|null,
  approved_by, approved_at, materialized_at, completed_at, failure_reason,
  created_at, updated_at,
  counts: {sms:{queued,sending,accepted,delivered,undelivered,failed,skipped}, email:{…}}
}
CampaignSummary = {
  id, name, status, audience|null, created_at, updated_at,
  totals: {queued, sending, accepted, delivered, undelivered, failed, skipped}   // across channels
}
Check = {
  ok: bool, issues: [{field, code, message}], warnings: [{code, message}],
  audience: {total, sms, email, max_first_name_len}|null, rule_description,
  worst_case: {sms_body?: n, email_subject?: n},
  sms: {encoding:"GSM-7"|"UCS-2", parts, chars}|null
}
MessageRow = {
  id, channel, state, attempts, to /* masked */, first_name,
  error_code, queued_at, accepted_at, finished_at
}
MessageDetail = MessageRow + {
  provider_message_id, error_detail,
  rendered: {sms_body?|email_subject?, email_body?},   // rendered for this recipient from the campaign's templates
  events: [{event_id, status, outcome, occurred_at, received_at}],   // from delivery_events, oldest first
  idempotency_key                                       // = id
}
```

**Lists of summaries** need totals without N+1 queries. Add a store method, `TotalsForCampaigns(ctx, ids []uuid.UUID) (map[uuid.UUID]domain.Counts, error)`: one `GROUP BY campaign_id, channel, state` using `messages_campaign_channel_state`.

**Store additions** (new file `views.go`):
- `TotalsForCampaigns`
- `ListMessages(ctx, campaignID, channel?, state?, limit, before?)`, keyset by `id`. Add the index `messages (campaign_id, id)` in migration **`00006_message_list_index.sql`**. The number is reserved for this task; T9a-3 uses 00007. Include an `EXPLAIN` test.
- `DeliveryEventsFor(ctx, messageID)`

**Masking:** `to` is `MaskPhone` / `MaskEmail`. Addresses never appear unmasked in any response or log.

**`/v1/system`:** runs each `Probe` concurrently with a 1 s timeout per probe, and reports up/down with its latency. It never returns error text.

### Acceptance

Use `httptest` through `Routes` with a fake `require` (it injects a user) **and** one test with the real `auth.Require`. Use the real store on `pgtest`, fake approver/crm/probes, an injected clock and no sleeps. **Show assertion-level red for each row.**

| # | Behaviour |
|---|---|
| 1 | **Create:** 201 with the derived name; an empty or too-long brief → 422; the brief is stored verbatim. |
| 2 | **List:** newest first, keyset paging (the `next` cursor), totals from one query (assert via a query counter or `pg_stat_statements` substitute: inject a counting store wrapper), limit bounds. |
| 3 | **Get:** the full `Campaign`, with zero-filled counts; 404; a malformed id → 404. |
| 4 | **PATCH valid:** the rule is normalised, the description and fresh audience are stored, the version bumps, and the copy is saved. A copy field set to `""` turns the channel off in `channels`. |
| 5 | **PATCH invalid:** an SMS over 160 for the longest name, an unknown variable, an invalid rule → 422 with issues, and **nothing changes**. Stale version / non-draft → 409. crm down → 503. |
| 6 | **Check:** returns the same issues as PATCH would and never saves. `worst_case` and the `sms` encoding are correct for Turkish text (UCS-2). Warnings are present. |
| 7 | **Approve:** the approver is the session user's display name, even if the body tries to set one. 202. Each approval error maps as specified. |
| 8 | **Messages:** filter by channel and state, keyset paging, `to` masked. Detail: the rendered text for that recipient, events oldest first, `idempotency_key` = id. Another campaign's message under this id → 404. |
| 9 | **System:** one probe up and one down (fake), with latencies. A probe slower than 1 s is reported down without delaying the response beyond that (use a `Hang`-style probe on ctx, no sleeps). |
| 10 | **Auth:** with the real `Require`, no cookie → 401 on every route; a cross-site POST → 403. |
| 11 | **Privacy:** no unmasked address and no brief/copy text in captured logs. |
| 12 | **Gates:** the full test command and lint green. |

**Constraints:**
- No new modules.
- `-race`.
- No `time.Sleep`.
- Comments explain why.

**Report:**
1. The files.
2. Red and green per row.
3. The final commands.
4. Deviations.
5. Open questions.
