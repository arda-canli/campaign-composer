## Task T5a: CRM core: schema, deterministic seed, rule → SQL compiler, queries

**Goal:** crm owns the customer data. It seeds a realistic, deterministic population, compiles a validated segment rule into parameterised SQL, and answers the audience and consent queries that the composer, approval and the worker need. This task stops at the store and compiler layer; the HTTP API and client come in T5b.

**Requirements:**
- A1: never run LLM output as SQL; allow-listed DSL → parameterised SQL.
- A2: consent per channel.
- RS2: seed with a few thousand users.
- U4: crm as its own service and database.
- C1 support: the longest first name per audience.

**Context:**
- `docs/plan/backend-plan.md` §3.6, §3.7 and §3.10.
- `DECISIONS.md` D-008.
- `internal/segment` (T3b): `Rule`, `Condition`, `Catalog`, `DefaultCatalog(cities)`, `Validate`. The compiler takes **only validated rules** and still defends itself (unknown names → error, never interpolated).
- T2 provides `postgres.Connect/Migrate`, `pgtest`, and `cmd/crm` with `serve` and a placeholder `seed` subcommand.

**Scope:**
- Create:
  - `internal/crm/migrations` (new migration; keep T2's init)
  - `internal/crm/store` (queries)
  - `internal/crm/segmentsql` (compiler)
  - `internal/crm/seed` (generator + loader)
- Wire `crm seed` in `cmd/crm`.

**Out of scope:** HTTP handlers, the client, and any change to the app.

### Schema (`crm` database)

```sql
CREATE TABLE customers (
  id          uuid PRIMARY KEY,
  first_name  text NOT NULL,
  last_name   text NOT NULL,
  email       text NOT NULL UNIQUE,          -- always @example.com / example.org (RFC 2606): undeliverable by design
  phone       text NOT NULL UNIQUE,          -- E.164, fictional +90555… range
  city        text NOT NULL,
  district    text,
  language    text NOT NULL CHECK (language IN ('tr','en')),
  birth_date  date NOT NULL,
  created_at  timestamptz NOT NULL
);
CREATE INDEX customers_city ON customers (city);
CREATE TABLE customer_events (
  id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  customer_id  uuid NOT NULL REFERENCES customers(id) ON DELETE CASCADE,
  type         text NOT NULL CHECK (type IN ('cart_add','purchase','product_view')),
  occurred_at  timestamptz NOT NULL,
  amount       numeric(12,2) CHECK ((type = 'purchase') = (amount IS NOT NULL))
);
CREATE INDEX customer_events_lookup ON customer_events (customer_id, type, occurred_at);
CREATE TABLE consents (
  customer_id  uuid NOT NULL REFERENCES customers(id) ON DELETE CASCADE,
  channel      text NOT NULL CHECK (channel IN ('sms','email')),
  granted      boolean NOT NULL,
  source       text NOT NULL CHECK (source IN ('signup','iys','preference_center','api')),
  updated_at   timestamptz NOT NULL,
  PRIMARY KEY (customer_id, channel)
);
```

Add whatever indexes the queries need, and justify each one with `EXPLAIN` in your report (at 100k customers).

### Compiler (`internal/crm/segmentsql`)

```go
// Compile turns a validated rule into a WHERE fragment over "customers c" with $n placeholders starting at
// argOffset+1, plus its args. now is a parameter (never SQL now()), so results are deterministic in tests.
func Compile(r segment.Rule, now time.Time, argOffset int) (where string, args []any, err error)
// ConsentPredicate returns the fragment "EXISTS (… consents … channel = $n AND granted)" for one channel.
func ConsentPredicate(channel string, argOffset int) (string, []any, error)
```

Mapping:
- **`attribute`:**
  - `city`/`language` with `in` → `c.city = ANY($n::text[])`
  - `not_in` → `NOT (c.city = ANY($n::text[]))`
- **`number` `age`** (derived from `birth_date` and `now`):
  - `gte X` → `c.birth_date <= $now::date - make_interval(years => X)`
  - `lte X` → `c.birth_date > $now::date - make_interval(years => X + 1)`

  Pin both with boundary tests on birthdays.
- **`event`:**
  - `occurred_within_days` with `min_count` 1 → `EXISTS (SELECT 1 FROM customer_events e WHERE e.customer_id = c.id AND e.type = $t AND e.occurred_at >= $now - make_interval(days => $d))`
  - `min_count` > 1 → a `(SELECT count(*) …) >= $k` form
  - `not_occurred_within_days` → `NOT EXISTS (…)`
- **`spend`:** `COALESCE((SELECT sum(e.amount) FROM customer_events e WHERE … type = 'purchase' …), 0) >= / <= $amount`.
- Conditions are joined with `AND`.

**Safety rules:**
- Column and table names come only from a fixed Go map keyed by catalog names.
- An unknown field, event or op returns an error; it never reaches SQL.
- No value is ever formatted into the SQL string.

### Store (`internal/crm/store`), every method context-first and run with a statement timeout of 5 s

```go
type AudienceCount struct{ Total, SMS, Email int; MaxFirstNameLen struct{ SMS, Email int } } // max over the consented audience per channel
func (s *Store) Count(ctx, r segment.Rule, now time.Time) (AudienceCount, error)        // one query, FILTER clauses
type SampleCustomer struct{ ID uuid.UUID; FirstName, LastInitial, City, District string; Email, Phone string /* masked */
                             SMSConsent, EmailConsent bool; LastCartAdd, LastPurchase *time.Time }
func (s *Store) Sample(ctx, r segment.Rule, now time.Time, limit int, seed string) ([]SampleCustomer, error) // deterministic: ORDER BY md5(c.id::text || seed); limit 1..10
func (s *Store) FindCustomers(ctx, query string, limit int) ([]SampleCustomer, error)   // exact email, exact E.164 phone, or case-insensitive first/last-name prefix (Turkish-aware via lower() on both sides is enough; escape LIKE wildcards); limit ≤ 5; masked
type Recipient struct{ ID uuid.UUID; FirstName, Address, Language string }               // Address = phone (sms) or email (email), unmasked: only the app's approval path calls this
func (s *Store) Export(ctx, r segment.Rule, now time.Time, channel string, after uuid.UUID, limit int) ([]Recipient, error) // keyset by id, consented only, limit 1..1000
func (s *Store) ConsentedIDs(ctx, channel string, ids []uuid.UUID) ([]uuid.UUID, error)  // ≤ 100 ids; returns the subset currently granted
func (s *Store) SetConsent(ctx, id uuid.UUID, channel string, granted bool, source string, now time.Time) error // upsert; ErrNotFound for unknown customer
func (s *Store) Cities(ctx) ([]string, error)                                            // distinct, sorted (feeds segment.DefaultCatalog)
```

### Seed (`internal/crm/seed`)

```go
type Options struct{ Customers int /* default 5000 */; Seed int64 /* default 42 */; Now time.Time /* truncated to the day */ }
func Generate(o Options) (iter.Seq[Customer] …) // or a callback; your call, but streaming, never all in memory for 100k
func Load(ctx, pool, o Options) (Stats, error)   // pgx CopyFrom in batches; one transaction; refuses if customers exist unless Reset
```

- **Deterministic:** the same `Options` give byte-identical data (test this with a hash of the generated rows).
- **Realistic Turkish data:**
  - At least 120 first names (male and female, including **Gülşahnur**, the longest at 9) and at least 80 surnames.
  - Cities weighted toward İstanbul (about 35%), Ankara 12%, İzmir 9%, then about 15 more. İstanbul and Ankara get districts.
  - About 10% `en` language.
  - Birth dates between 1960 and 2006.
- **Contact details:**
  - Emails: ASCII-folded `first.last<n>@example.com`, unique.
  - Phones: `+90555` plus 7 digits, unique.
- **Consent:** SMS about 80% and email about 70%, correlated. The source is mostly `iys` or `signup`.
- **Events over the 90 days before `Now`:**
  - `product_view` common, `cart_add` frequent, `purchase` with TRY amounts 50–5,000, log-normal-ish.
- **Calibrate** so the example rule (İstanbul AND cart_add within 30 days AND NOT purchase within 30 days) matches **900–1,600** of 5,000, and SMS/email consent splits roughly like 85% / 75% of that.
- `crm seed --customers N --seed S [--reset]` prints the stats: customers, events and consents loaded, plus the example-rule count.

### Acceptance

| # | Behaviour |
|---|---|
| 1 | **Compiler golden tests:** SQL text plus args for each condition type and op, and a multi-condition rule. Placeholders number correctly from `argOffset`. |
| 2 | **Compiler safety:** an unknown field, event or op returns an error. A value containing `'; DROP TABLE customers; --` ends up only in args. A fuzz test (`FuzzCompile` over random rules from `segment.Validate`-accepted inputs) never panics and never emits a value inside the SQL text. |
| 3 | **Semantics against a tiny hand-built dataset** (`pgtest`; about 10 customers with known events and consents): each condition type returns exactly the expected IDs, including the age birthday boundaries, `min_count`, spend thresholds and consent per channel. |
| 4 | **`Count`** returns total, SMS, email and max first-name length per channel correctly on the tiny dataset. |
| 5 | **`Sample`** is deterministic for a given seed, masks email and phone, and enforces limit bounds. **`FindCustomers`** handles email, phone and name prefix; `%` and `_` in the query are escaped. |
| 6 | **`Export`:** keyset pagination over 2,500 matching rows in pages of 1,000 returns every row exactly once, in order, consented only. |
| 7 | **`ConsentedIDs`** returns the granted subset and rejects more than 100 IDs. **`SetConsent`** upserts and returns `ErrNotFound` for an unknown customer. |
| 8 | **Seed determinism:** a hash of the generated data is identical across two runs; changing `Seed` changes it. |
| 9 | **Seed calibration:** load 5,000 into `pgtest`; the example rule count is within 900–1,600, and the SMS/email split ratios are as specified. |
| 10 | **Performance (opt-in test, `CRM_PERF=1`):** load 100,000. `Count` for the example rule p50 < 300 ms on the host. Report the `EXPLAIN (ANALYZE, BUFFERS)` summary. |
| 11 | **`crm seed`** subcommand: a test runs `run(... "seed" ...)` against `pgtest` and checks the stats. A second run without `--reset` refuses with a clear error. |
| 12 | **Gates:** `make test` and `make lint` green. |

**Constraints:**
- Libraries: what's in `go.mod`, plus `github.com/google/uuid` if T4a hasn't added it yet.
- Seeded randomness only: `math/rand/v2` with `rand.NewPCG(seed, …)`.
- The clock and `now` are injected.
- No `time.Sleep` in tests.

**Done when:** acceptance passes, `make test` and `make lint` are green, and the report is delivered.

**Report format:**
1. The files.
2. Red and green per package.
3. The final `make test` and `make lint`.
4. Seed stats and the example-rule count.
5. `EXPLAIN` notes.
6. Deviations.
7. Open questions.
