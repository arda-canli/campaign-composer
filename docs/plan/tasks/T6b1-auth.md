## Task T6b-1: Demo login with a signed session cookie (D-017)

**Goal:** the browser signs in as the one demo user from config, gets a signed, HttpOnly, SameSite=Strict session cookie, and every campaign API route requires it. State-changing requests must also come from the same origin.

**Requirements:** D-017, U6 (security), F3 (approval is by a named person).

**Context:**
- D-017.
- `internal/platform`: `httpx` (problem documents, `DecodeJSON`, `WriteDecodeError`, `Chain`), `config.Secret`, `clock`, `metrics`.
- The callbacks package (T8a) has its own HMAC auth and is **not** behind this.
- Health and metrics stay open.

**Scope:** a new package `internal/auth`. **Out of scope:**
- Mounting in `cmd/app`, the config loading and compose: T6b-2 does them. Report the env vars.
- The UI.

### Contract

```go
package auth

type User struct{ Username, DisplayName string }

type Options struct {
    Username    string          // e.g. "elif"
    Password    config.Secret   // the demo password
    DisplayName string          // e.g. "Elif K."; the approver shown and recorded
    Secret      config.Secret   // SESSION_SECRET, ≥32 bytes
    SecretNext  config.Secret   // optional, accepted for verification during rotation
    TTL         time.Duration   // default 12h
    Secure      bool            // the cookie's Secure flag; false for the localhost demo
    FailLimit   int             // failed logins per client per minute before 429; default 5
    Clock       clock.Clock
    Log         *slog.Logger
    Registerer  prometheus.Registerer
}
func New(o Options) (*Auth, error)
func (a *Auth) Routes(mux *http.ServeMux)        // POST/GET/DELETE /v1/session
func (a *Auth) Require(next http.Handler) http.Handler
func UserFrom(ctx context.Context) (User, bool)
const CookieName = "cc_session"
```

### Behaviour

- **`POST /v1/session`** takes `{"username","password"}`.
  - **Checking:** compare both in constant time (hash each side with SHA-256, then `subtle.ConstantTimeCompare`), so length and early exit leak nothing.
  - **Wrong credentials** → 401 problem `invalid_credentials`, with the same message whichever field was wrong.
  - **On success** → 200 `{username, display_name, expires_at}` and `Set-Cookie`:
    - name `cc_session`, `HttpOnly`, `SameSite=Strict`, `Path=/`, `Max-Age=TTL`, `Secure` from options
    - the value is `base64url(payload) "." base64url(HMAC-SHA256(Secret, payload))`
    - the payload holds a version, the username and the expiry (Unix seconds)
  - **Throttling:** more than `FailLimit` **failed** attempts from one client IP (`RemoteAddr` host; don't trust `X-Forwarded-For`) within a minute → 429 + `Retry-After`. The window uses the injected clock. Successful logins don't count.
- **`GET /v1/session`** → 200 `{username, display_name, expires_at}` with a valid cookie; otherwise 401 `unauthenticated`.
- **`DELETE /v1/session`** → 204, and the cookie is cleared (`Max-Age` < 0). This is stateless, so the old cookie stays valid until it expires; document it.
- **`Require`:**
  - A missing, malformed, wrongly signed or expired cookie, or a username that isn't the configured one → 401 problem `unauthenticated`.
  - A valid cookie → the `User` goes into the context (`UserFrom`).
  - Verification accepts `Secret` or `SecretNext`, and always compares in constant time.
- **Same-origin for unsafe methods** (POST, PUT, PATCH, DELETE), on `Require` routes **and** on the login:
  - if `Sec-Fetch-Site` is present and isn't `same-origin` or `none` → 403 `cross_site`
  - otherwise, if `Origin` is present and its host:port differs from `r.Host` → 403
  - if both are absent (curl, tests), allow

  This is defence in depth on top of SameSite=Strict.
- **Logs:** never the password, the cookie or the secret. A failed login logs at Info with the reason category only (`bad_credentials` or `throttled`).
- **Metrics:** `auth_logins_total{result}` (`ok`, `invalid`, `throttled`) and `auth_rejections_total{reason}` (`missing`, `invalid`, `expired`, `cross_site`).

### Acceptance

Use `httptest` (a real server where cookies matter), an injected clock and no sleeps. **Show assertion-level red for each row.**

| # | Behaviour |
|---|---|
| 1 | **Login OK:** the cookie attributes are exactly as specified, and the body has the display name and expiry. `GET /v1/session` then works with the cookie (use a `cookiejar` client). |
| 2 | **Bad credentials:** a wrong user, a wrong password or both → 401 with an identical body. |
| 3 | **Tampering:** a flipped signature byte, an edited expiry or username in the payload, and garbage → 401. A cookie signed with `SecretNext` is accepted; one signed with an unknown secret is not. |
| 4 | **Expiry:** advance the fake clock past the TTL → 401 `unauthenticated`. |
| 5 | **Require:** a protected handler sees `UserFrom` = the configured user. Without the cookie → 401, and the handler is never called. |
| 6 | **Same-origin:** POST with `Sec-Fetch-Site: cross-site` → 403. POST with `Origin: http://evil.example` → 403. Same-origin → OK. GET with a cross-site Origin → allowed (safe method). |
| 7 | **Throttle:** 5 failures, then the 6th → 429 with `Retry-After`. After a minute on the fake clock it's allowed again. Successes don't count. Different IPs are counted separately. |
| 8 | **Logout** clears the cookie. |
| 9 | **Options:** a secret shorter than 32 bytes, an empty username or password, or a non-positive TTL/FailLimit after defaults → an error listing every problem. |
| 10 | **Logs:** no password, cookie value or secret in captured logs across all of the above. |
| 11 | **Gates:** the full test command and lint green. |

**Constraints:**
- No new modules: stdlib `crypto/hmac`, `crypto/subtle`, `net/http/cookiejar`.
- `-race`.

**Report:**
1. The files.
2. Red and green per row.
3. The final commands.
4. The env vars for T6b-2 (`DEMO_USERNAME`, `DEMO_PASSWORD`, `DEMO_DISPLAY_NAME`, `SESSION_SECRET`, `SESSION_SECRET_NEXT`, `SESSION_TTL`, `COOKIE_SECURE`).
5. Deviations.
6. Open questions.
