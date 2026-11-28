## Task T3a: Callback signatures and message content (templates, limits, SMS encoding)

**Goal:** Pure, well-tested packages for signing and verifying callbacks, and for parsing, rendering and checking campaign copy.

**Requirements:** C1, C2, U6 (signed callbacks), D-007.

**Context:**
- `docs/plan/backend-plan.md` §3.7 and §3.9
- `DECISIONS.md` D-007 (callback signature format)
- `ledger.md` → Domain knowledge → SMS encoding
- T1 packages: `internal/platform/clock`

**Scope.** Create `internal/signing` and `internal/content`, tests first.

**Out of scope:**
- HTTP handlers, the database, the segment DSL.
- Files outside these two directories, except `go.mod`/`go.sum` for the one allowed dependency.
- Don't touch `docs/`, `rules.md`, `ledger.md`, `DECISIONS.md` or `CLAUDE.md`. No git commands that change state.

### `internal/signing`

```go
const Header = "X-Signature"
// Sign returns "t=<unix seconds>,v1=<lowercase hex HMAC-SHA256(secret, "<unix>.<body>")>".
func Sign(secret []byte, t time.Time, body []byte) string
var ( ErrMissing, ErrMalformed, ErrStale, ErrMismatch error )   // sentinel errors, use errors.Is
type Verifier struct {
    Secrets   [][]byte      // more than one during rotation; any match passes
    Tolerance time.Duration // e.g. 5 min, applied in both directions (clock skew)
    Clock     clock.Clock
}
func (v Verifier) Verify(header string, body []byte) error
```

- The header may carry several `v1=` values (the sender signs with old and new secrets during rotation).
- Unknown keys are ignored.
- Compare in constant time (`hmac.Equal`).
- Empty secrets are rejected at verify time (`ErrMismatch`), never treated as "no auth".

### `internal/content`

```go
// Variables: an allow-list. Only first_name exists today; the catalog is data so adding one is a one-line change.
type Var struct{ Name string; Fallback string; MaxLen int } // Fallback used when the recipient's value is empty
func DefaultVars() map[string]Var     // {"first_name": {Fallback: "Merhaba", MaxLen: 50}} — fallback text chosen so the copy still reads
type Template struct{ /* parsed parts */ }
func Parse(src string, vars map[string]Var) (Template, []Issue)
    // syntax: {{name}} with optional inner spaces; anything else between {{ }} is an issue;
    // unbalanced "{{" or "}}" is an issue; positions are rune offsets
func (t Template) Render(values map[string]string) string           // NFC-normalised output; missing/empty → Fallback
func (t Template) MaxRenderedLen() int                              // literal runes + per-occurrence max(MaxLen, len(Fallback))
func (t Template) RenderedLen(values map[string]string) int
func (t Template) Vars() []string                                   // distinct, in order of first use

type Issue struct{ Field, Code, Message string; Offset int; Limit, Actual int } // json snake_case
// Codes: "empty", "too_long", "unknown_variable", "malformed_template", "too_long_worst_case"

type Limits struct{ SMSBody, EmailSubject, EmailBody int }        // characters (runes, after NFC)
func DefaultLimits() Limits                                       // 160, 80, 5000 — the first two come from the spec
type Draft struct{ SMSBody, EmailSubject, EmailBody string }       // json: sms_body, email_subject, email_body
type MaxLens map[string]int                                       // longest known value per variable for this audience, e.g. {"first_name": 14}
// Validate parses all three fields, then checks lengths.
// With MaxLens it also checks the worst case (literal + longest real value or fallback, per occurrence) → "too_long_worst_case".
// Field names in issues: "sms_body", "email_subject", "email_body".
func Validate(d Draft, vars map[string]Var, lim Limits, worst MaxLens) []Issue

type Encoding string // "GSM-7" | "UCS-2"
type SMSInfo struct{ Encoding Encoding; Units, Parts, PerPart int; NonGSM []string } // json snake_case
func AnalyzeSMS(text string) SMSInfo
```

**SMS encoding rules:**
- GSM 03.38 basic set plus the extension table. Each extension character (`^ { } \ [ ~ ] | €`, and form feed) costs 2 septets.
- If every character is representable, the encoding is GSM-7: one part up to 160 septets, otherwise ceil(n/153) parts.
- Otherwise it's UCS-2, with Units = UTF-16 code units: one part up to 70, otherwise ceil(n/67).
- `NonGSM` lists the distinct offending characters in first-seen order, capped at 10.
- Turkish ç is not in the GSM basic set; Ç is. ğ, Ğ, ı, İ, ş and Ş are not. Write a table test that pins exactly this.

**Character counting:**
- Characters means Unicode code points after NFC normalisation, using `golang.org/x/text/unicode/norm`.
- A decomposed "i̇" and a precomposed "İ" must count the same.
- Document in a comment that Turkish networks reserve 5 characters, so 155/65 is a safer target; the spec's limit is 160.

**Acceptance.** Each row is at least one test.

| Area | Behaviour |
|---|---|
| Sign/Verify | A round trip passes. A body changed by one byte → `ErrMismatch`. A timestamp outside the tolerance, past or future → `ErrStale`. Missing header → `ErrMissing`. Garbage, a missing t, or non-hex v1 → `ErrMalformed`. Two secrets where the header carries a v1 for only the second → passes. An empty secret list or an empty secret → `ErrMismatch`. A golden vector: a fixed secret, t and body give a fixed hex string, computed independently in the test with `crypto/hmac`. |
| Parse | `{{first_name}}` and `{{ first_name }}` both parse. `{{last_name}}` → `unknown_variable` at the right offset. `{{first_name}` and `first_name}}` → `malformed_template`. `{{}}` → `malformed_template`. Literal text with a single `{` or `}` is fine. |
| Render | The value is substituted. Empty or missing → fallback. The output is NFC. Repeated variables render each time. |
| Lengths | The example SMS from the example brief rendered for "Elif" is exactly 116 characters ("Selam {{first_name}}, sepetindeki ürünler seni bekliyor! Bugüne özel %30 indirim kodun: SEPET30. Kaçırma, gece yarısı bitiyor."). The subject "{{first_name}}, sepetin seni bekliyor: %30 indirim içeride" is 48. Decomposed vs precomposed input gives the same count. |
| Validate | An empty SMS → `empty`. 161 characters → `too_long` with Limit 160 and Actual 161. Exactly 160 passes. A subject of 81 → `too_long`. Worst case: a template of 150 literal characters plus `{{first_name}}` with MaxLens first_name=14 → `too_long_worst_case`. The same template with MaxLens 10 passes. Multiple issues across fields all come back, ordered by field and then offset. |
| AnalyzeSMS | A pure ASCII 160 → GSM-7, 1 part. 161 → GSM-7, 2 parts. 159 ASCII plus `€` → 161 septets → 2 parts. Any Turkish ı → UCS-2. The example SMS → UCS-2, 116 units, 2 parts, NonGSM contains "ı". An emoji counts as 2 UTF-16 units. |

**Constraints:**
- Standard library plus `golang.org/x/text`, and nothing else.
- No package-level mutable state. Read-only lookup tables built at init or as package-level values are fine if they're never mutated; say so in a comment.
- Doc comments on every exported identifier.

**Done when:** `go test -race ./internal/signing/... ./internal/content/...` is green, `golangci-lint run ./internal/signing/... ./internal/content/...` is clean, and the report is delivered.

**Report format:**
1. The files.
2. Red and green evidence for each package.
3. The final test and lint output.
4. Deviations.
5. Open questions.
