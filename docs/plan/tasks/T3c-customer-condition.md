## Task T3c: A `customer` condition in the segment DSL (D-016)

**Goal:** a rule can target specific customers by ID, so a customer that Claude finds with `find_customer` can be reached:

```json
{"type": "customer", "op": "in", "ids": ["<uuid>", "…"]}
```

It's validated, normalised and compiled to parameterised SQL like every other condition, and it is ANDed with the consent filter.

**Requirements:** A1, U7 (the single-customer example), AI1.

**Context:**
- D-016.
- `internal/segment` (T3b):
  - `Rule`, the `Condition` tagged union, `Validate`, cross-checks/contradictions
  - `ToolSchema`: strict typed variants, every property required, no min/max
  - `Describe`, `Catalog`, `DefaultCatalog`
- `internal/crm/segmentsql` (T5a): `Compile`, which returns parameterised SQL.
- `internal/crm/api` (T5b) serves the catalog and the tool schema; json tags on `Catalog` are now part of the wire contract.

**Scope:** `internal/segment` and `internal/crm/segmentsql`. **Out of scope:** the composer, the API handlers and the seed.

### Behaviour

- **Rule shape:**
  - New `TypeCustomer = "customer"`.
  - The operator is `OpIn`; the only allowed op for this type is `in`.
  - New field `Condition.IDs []string` with json `"ids,omitempty"`.
  - `rejectUnexpected` must reject `ids` on other types, and other fields on `customer`.
- **Catalog:** add `MaxCustomerIDs int` (json `max_customer_ids`), default 10 in `DefaultCatalog`.
- **Validation:**
  - Between 1 and `MaxCustomerIDs` IDs.
  - Each must be a UUID; normalise to canonical lower-case 36-character form.
  - Duplicates are removed, keeping the first occurrence.
  - Errors carry paths like `conditions[2].ids[1]`, with codes consistent with the existing ones (`too_many`, `invalid`, `empty`, …). Reuse the existing code constants where they fit.
- **Cross-checks:** two `customer` conditions in one rule intersect. An empty intersection is a `contradiction`, as attributes already work.
- **Tool schema:**
  - A new strict variant: `type` const, `op` enum `["in"]`, and `ids` an array of strings with `"format": "uuid"` (a supported string format).
  - Its descriptions tell Claude to use IDs returned by `find_customer`, and give the 1..N bound in words.
  - No min/max keywords (strict schemas forbid them).
- **Describe:** "is one of N specific customers" ("is a specific customer" for 1). Never print the IDs (they mean nothing to a marketer).
- **segmentsql:** `c.id = ANY($n::uuid[])`, with the IDs as one array parameter. Consent is still ANDed by the existing code.

### Acceptance

Show assertion-level red for each row.

| # | Behaviour |
|---|---|
| 1 | **Validate, happy path:** one or several IDs, mixed case, with duplicates → normalised, deduped, no errors. |
| 2 | **Validate, errors:** 0 IDs, 11 IDs, a non-UUID, a braced or URN-form UUID, the op `not_in`, `ids` on an attribute condition, `values` on a customer condition. Each gives the right path and code. |
| 3 | **Contradiction:** two customer conditions with disjoint IDs → contradiction. With overlapping IDs → valid, and the intersection is what applies. |
| 4 | **ToolSchema:** the new variant is present and strict (`additionalProperties: false`, all properties required). There are no `minItems`/`maxItems`/`minimum`/`maximum` anywhere (the existing walker test must still pass). The golden or structural test is updated. |
| 5 | **Describe** wording for 1 and for N, with no IDs printed. |
| 6 | **segmentsql against real Postgres** (`pgtest` + the crm fixture): a rule with a customer condition + `city in [İstanbul]` returns only those customers who match both. The SQL text has no literal IDs, only a `$n` placeholder. A customer without consent on a channel isn't returned for that channel's export. |
| 7 | **The JSON catalog** served by the crm includes `max_customer_ids`. Extend the existing catalog wire test. |
| 8 | **Gates:** the full test command and lint green. |

**Constraints:**
- No new modules.
- `-race`.
- No `time.Sleep`.

**Report:**
1. The files.
2. Red and green per row.
3. The final commands.
4. Deviations.
5. Open questions.
