## Task T1: Module, tooling and platform packages

**Goal:** Create the Go module, the Makefile, the lint config and the shared platform packages that every service builds on.

**Requirements:** T1 (health/metrics groundwork), U6 (secure defaults), DL3 (`make test`). Also rules §5 (TDD) and §8 (conventions).

**Context:**
- `rules.md` §5 and §8
- `docs/plan/backend-plan.md` §1–§2
- `DECISIONS.md` D-013 (libraries)

Toolchain: Go 1.27.4 and golangci-lint 2.15.0 are installed on the host.

**Scope.** Create these:
- `go.mod`: module `github.com/arda-canli/campaign-composer`, with `go` set to the installed toolchain.
- `Makefile` targets:

  | Target | Runs |
  |---|---|
  | `test` | `go test -race -count=1 ./...` |
  | `lint` | `golangci-lint run` |
  | `fmt` | gofmt + goimports through golangci-lint fmt |
  | `tidy` | |
  | `cover` | |
  | `help` | the default target |

  Use `.PHONY` and keep it POSIX-make friendly.
- `.golangci.yml` in the **v2** config format.
  - Use the standard linters plus: bodyclose, errorlint, gosec, misspell, noctx, revive (with a sane rule set), rowserrcheck, sqlclosecheck, unconvert, gocritic, nilerr, usestdlibvars.
  - Formatters: gofmt and goimports, with `local-prefixes` set to the module path.
  - Exclude gosec G104 only if errcheck already covers it.
  - Tests may use relaxed rules where noise is obvious, but say why in a comment.
- `.gitignore`: `.env`, `bin/`, `coverage.*`, `node_modules/`, `dist/`, `.DS_Store`, `*.test`, `*.out`.
- `.editorconfig`.
- `.env.example`: `ANTHROPIC_API_KEY=`, `LOG_LEVEL=info`, `LOG_FORMAT=json`, each with a one-line comment.
- The packages below under `internal/platform/`, each with `_test.go` files written first.

**Out of scope:**
- Any `cmd/`, the database, Docker, and domain code.
- Do not touch `docs/`, `rules.md`, `ledger.md`, `DECISIONS.md` or `CLAUDE.md`.
- Do not run any git command that changes state (no add, commit or stash).

**Contracts.** Exact exported API. Unexported helpers are up to you.

```go
// package config — typed env loading that collects every problem at once.
type Secret string                       // String() and LogValue() → "[redacted]" when non-empty, "" when empty
func (s Secret) Value() string
type Loader struct{ /* unexported */ }
func New(getenv func(string) string) *Loader
func (l *Loader) String(key, def string) string
func (l *Loader) Required(key string) string                  // records "KEY is required" if empty
func (l *Loader) Secret(key string, required bool) Secret
func (l *Loader) Int(key string, def int) int                 // records "KEY: not an integer: …"
func (l *Loader) Float(key string, def float64) float64
func (l *Loader) Bool(key string, def bool) bool              // strconv.ParseBool semantics
func (l *Loader) Duration(key string, def time.Duration) time.Duration
func (l *Loader) OneOf(key, def string, allowed ...string) string
func (l *Loader) Err() error                                  // errors.Join of all problems, in call order; nil if none

// package logging — slog JSON with context attributes and PII masking.
type Options struct{ Level slog.Level; Format string /* "json"|"text" */; Service string }
func New(w io.Writer, o Options) *slog.Logger                // adds service=<Service>; handler adds ctx attrs
func ParseLevel(s string) (slog.Level, error)                 // debug|info|warn|error, case-insensitive
func WithAttrs(ctx context.Context, attrs ...slog.Attr) context.Context
type Phone string   // LogValue() → masked
type Email string   // LogValue() → masked
func MaskPhone(s string) string   // "+905551234567" → "+90555*****67"; keep first 6 and last 2 runes; shorter than 9 runes → "***"
func MaskEmail(s string) string   // "elif.kaya@example.com" → "e***@example.com"; no '@' or empty local part → "***"

// package httpx — server lifecycle, middleware, JSON and problem errors.
type ServerConfig struct{ Addr string; ReadHeaderTimeout, ReadTimeout, WriteTimeout, IdleTimeout, ShutdownTimeout time.Duration }
func DefaultServerConfig(addr string) ServerConfig            // 5s / 15s / 30s / 120s / 20s
func Serve(ctx context.Context, ln net.Listener, cfg ServerConfig, h http.Handler, log *slog.Logger) error
    // serves until ctx is done, then graceful Shutdown within ShutdownTimeout; nil on clean shutdown
type Middleware func(http.Handler) http.Handler
func Chain(h http.Handler, m ...Middleware) http.Handler      // m[0] is outermost
func RequestID() Middleware        // X-Request-ID: accept ^[A-Za-z0-9._-]{1,64}$ else generate; echo on response; store in ctx (+ logging.WithAttrs request_id)
func RequestIDFrom(ctx context.Context) string
func Recover(log *slog.Logger) Middleware                     // panic → 500 problem, logs panic value + stack; re-panics http.ErrAbortHandler
func AccessLog(log *slog.Logger) Middleware                   // method, route, status, bytes, duration_ms; Info <500, Error ≥500; never logs bodies or query strings
func BodyLimit(n int64) Middleware
func BearerAuth(tokens ...config.Secret) Middleware           // constant-time compare; empty tokens are ignored; no valid token configured → every request 401
func DecodeJSON(r *http.Request, dst any) error               // requires application/json; DisallowUnknownFields; rejects trailing data; errors are *DecodeError{Status int; Detail string} (400, 413, 415)
func WriteJSON(w http.ResponseWriter, status int, v any)
type FieldError struct{ Field, Code, Message string }         // json: field, code, message
type Problem struct{ Type, Title string; Status int; Detail, Instance, Code string; Errors []FieldError } // RFC 9457 json names; omitempty except title/status
func WriteProblem(w http.ResponseWriter, r *http.Request, p Problem) // application/problem+json; Instance defaults to the request ID; Type defaults to "about:blank"

// package metrics — Prometheus registry and HTTP RED metrics.
func NewRegistry() *prometheus.Registry                       // with Go + process collectors
func Handler(reg *prometheus.Registry) http.Handler
type HTTPMetrics struct{ /* unexported */ }
func NewHTTPMetrics(reg prometheus.Registerer, service string) *HTTPMetrics
func (m *HTTPMetrics) Middleware() httpx.Middleware
    // http_requests_total{service,route,method,code}, http_request_duration_seconds{service,route,method} (histogram)

// package health
type Check func(ctx context.Context) error
type Health struct{ /* unexported */ }
func New(timeout time.Duration) *Health
func (h *Health) Add(name string, c Check)
func (h *Health) Live() http.Handler    // 200 {"status":"ok"}
func (h *Health) Ready() http.Handler   // runs checks concurrently, each bounded by timeout;
                                        // 200 {"status":"ok","checks":{"db":"ok"}} or 503 {"status":"unavailable","checks":{"db":"fail: <msg>"}}

// package clock
type Clock interface{ Now() time.Time }
type Real struct{}
type Fake struct{ /* mutex-protected */ }
func NewFake(t time.Time) *Fake
func (f *Fake) Now() time.Time
func (f *Fake) Set(t time.Time)
func (f *Fake) Advance(d time.Duration)

// package retry — backoff policy and a small retry loop with injectable sleep and randomness.
type Jitter int
const ( NoJitter Jitter = iota; FullJitter; EqualJitter )
type Policy struct{ Base, Max time.Duration; Multiplier float64; Jitter Jitter; Rand func() float64 /* [0,1), must be goroutine-safe; nil → math/rand/v2 */ }
func (p Policy) Delay(attempt int) time.Duration   // attempt ≥1; Base*Multiplier^(attempt-1) capped at Max, then jitter; never overflows, never negative
type SleepFunc func(ctx context.Context, d time.Duration) error
func Sleep(ctx context.Context, d time.Duration) error        // timer-based; returns ctx.Err() if cancelled
func Permanent(err error) error                               // stop retrying; errors.Is/As still see err
func After(err error, d time.Duration) error                  // retry after exactly d (e.g. Retry-After); errors.Is/As still see err
func Do(ctx context.Context, p Policy, maxAttempts int, sleep SleepFunc, fn func(ctx context.Context, attempt int) error) error
    // calls fn until nil, a Permanent error, maxAttempts reached, or ctx done; returns the last error (unwrapped from Permanent/After)
```

**Important details:**
- **Route labels.** `metrics.Middleware` and `httpx.AccessLog` need the route *pattern* (`r.Pattern`, e.g. `POST /v1/messages`), never the raw path, or the label cardinality explodes. `http.ServeMux` sets `r.Pattern` on the request pointer it receives. A middleware that calls `r.WithContext` passes a copy, so the outer middleware never sees the pattern.
  - Design so the route is captured correctly whatever the order. One way: a small mutable holder that the outermost middleware puts in the context and an innermost wrapper around the mux fills in.
  - Unmatched requests use route `"unmatched"`.
  - Prove it with a test that uses a real `ServeMux` and `RequestID` in the chain.
- **The response-writer wrapper** that records status and bytes must keep `http.Flusher` working (SSE comes later). Implement `Unwrap() http.ResponseWriter` so `http.ResponseController` works, and test flushing through the full chain.
- **No package-level mutable state**, apart from Prometheus collectors created inside constructors.
- **No `time.Sleep` in tests.** Use `clock.Fake` and an injected `SleepFunc`/`Rand`. Use `httptest` for handlers. For `Serve`, use a `127.0.0.1:0` listener, cancel the ctx, and assert a clean shutdown plus a drained in-flight request.
- Comments explain *why*, not *what*. Doc comments go on every exported identifier.

**Acceptance.** Each row is at least one test.

| Package | Behaviour |
|---|---|
| config | Missing required key, a bad int and a bad duration in one Loader: `Err()` lists all three, each naming its key. `Secret` never prints its value via `fmt`, `%v`, `%+v` or slog. `OneOf` rejects a value outside the set. |
| logging | Output is JSON with `service`. A ctx attr (`request_id`) appears on records logged with that ctx. `Phone` and `Email` values are masked in output. Table tests for `MaskPhone` and `MaskEmail`, including Turkish/Unicode local parts and edge cases. |
| httpx | `RequestID` accepts a valid incoming ID, replaces an invalid one, and echoes it. `Recover` returns a 500 problem JSON and logs a stack. `BodyLimit` makes `DecodeJSON` return 413. `DecodeJSON` gives 415 on the wrong content type and 400 on unknown fields, trailing data or bad JSON. `BearerAuth` returns 401 with `WWW-Authenticate: Bearer` on a missing or wrong token and passes the right one; no tokens configured means 401 always. `WriteProblem` sets the content type and defaults. `Serve` shuts down cleanly and finishes an in-flight request. |
| metrics | The route label is the pattern, through the full chain. Unmatched requests are labelled `unmatched`. The histogram observes. `/metrics` serves text exposition. |
| health | Live is always 200. Ready is 200 when all checks pass, 503 with the failing check named, and times out a hanging check within the timeout. Checks run concurrently. |
| clock | `Fake` `Set` and `Advance`; safe under `-race`. |
| retry | `Delay` table: exponential growth, cap, no overflow at attempt 200, full and equal jitter bounds using a fixed `Rand`. `Do` stops on success, on `Permanent`, and at `maxAttempts`; uses the `After` delay when given; returns `ctx.Err()` when cancelled during sleep; passes the attempt number. |

**Constraints:**
- Libraries: the standard library, `github.com/prometheus/client_golang`, and `github.com/google/go-cmp` (tests only). Nothing else.
- Run `go mod tidy` once at the end.

**Done when:**
- `make test` is green with `-race`.
- `make lint` is clean.
- Every exported identifier has a doc comment.
- Your report is delivered.

**Report format.** Send back:
1. The files created.
2. For each package, one red run (failing test output, trimmed) and the final green run.
3. The final output of `make test` and `make lint`.
4. Any deviations from this spec, with reasons.
5. Open questions.
