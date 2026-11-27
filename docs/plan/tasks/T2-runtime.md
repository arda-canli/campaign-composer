## Task T2: Postgres layer, the three binaries, Docker and test database

**Goal:** Give every service a database connection with embedded migrations, start the three binaries with health and metrics, build them into one Docker image, and run integration tests against a real Postgres from `make test`.

**Requirements:** DL2 (groundwork), DL3, T1, U6, D-005, D-008.

**Context:**
- `docs/plan/backend-plan.md` §1–§2
- `DECISIONS.md`: D-005 (three binaries, six containers), D-008 (one Postgres server, a database and a role per owner), D-013 (libraries)
- The T1 platform packages under `internal/platform/` (config, logging, httpx, metrics, health, clock, retry). Use them; don't duplicate them.

Docker engine 20.10 with Compose v2.15 is on the host. Don't use `healthcheck.start_interval` or Compose `include`.

**Scope.** Create these:
1. **`internal/platform/postgres`:**
   - `Connect(ctx, url string, o PoolOptions, log *slog.Logger) (*pgxpool.Pool, error)`
     - Retries the first connection with `retry.Policy` until `o.ConnectTimeout` (the database may start after us).
     - Sets `MaxConns` and `MinConns` from options.
     - Logs host and database only, never the password.
   - `Migrate(ctx, pool *pgxpool.Pool, fsys fs.FS, dir string) error`: goose v3 with the pgx stdlib driver. Each call uses its own goose version table name (e.g. `goose_db_version`), and concurrent callers are safe: a goose session lock or a Postgres advisory lock.
   - `Ping` check for `health`.
2. **`internal/platform/postgres/pgtest`:**
   - `New(t testing.TB) (url string, pool *pgxpool.Pool)`
     - Creates a fresh database named `t_<random>` from `TEST_DATABASE_URL` (admin connection).
     - Drops it on cleanup (`WITH (FORCE)`).
   - No `TEST_DATABASE_URL` → `t.Skip`, unless `REQUIRE_DB=1`, in which case `t.Fatal`.
3. **`compose.test.yml`:** `postgres:18-alpine` on host port **55432**.
   - tmpfs data and `fsync=off` for speed, with a healthcheck.
   - User `postgres`, password `postgres`.
4. **Makefile:**
   - `test` = bring up `compose.test.yml` with `--wait`, then `REQUIRE_DB=1 TEST_DATABASE_URL=postgres://postgres:postgres@localhost:55432/postgres?sslmode=disable go test -race -count=1 ./...`.
   - `test-unit` = no DB, integration tests skip.
   - `test-down`.
   - `build` = `go build -trimpath -o bin/ ./cmd/...`.
   - `docker-build`.
   - Keep the existing targets.
5. **Binaries.** Each `main.go` calls `run(ctx, args []string, getenv func(string) string, stdout io.Writer) error`. Signals → ctx (SIGINT, SIGTERM).
   - **`cmd/app`:**
     - `APP_ROLE=api|worker|all` (default `all`).
     - Config: `HTTP_ADDR` (default `:8080`), `DATABASE_URL` (required), `LOG_LEVEL`, `LOG_FORMAT`.
     - Connects to Postgres, runs migrations from an embedded, empty-but-valid `internal/campaign/migrations` (one `00001_init.sql` creating `schema_info` or similar), and serves `/healthz`, `/readyz` (DB ping) and `/metrics`.
     - The worker role serves the same health and metrics on `WORKER_HTTP_ADDR` (default `:8081`), so both roles can be probed.
   - **`cmd/provider`:**
     - `PROVIDER_CHANNEL=sms|email` (required), `PROVIDER_MODE=mock|prod` (default `mock`), `HTTP_ADDR` (default `:8090`), `DATABASE_URL` (required).
     - Migrations from `internal/provider/migrations` (init only). Health, ready and metrics.
     - The log attr `service` is `sms-service` or `email-service`.
   - **`cmd/crm`:**
     - Subcommands `serve` (default) and `seed` (prints "not implemented yet" and exits 0; T5 fills it in).
     - `HTTP_ADDR` (default `:8070`), `DATABASE_URL`. Migrations from `internal/crm/migrations` (init only).
   - All three:
     - Load config through `config.Loader` and fail fast listing every bad variable.
     - Use the `httpx` chain (RequestID, Recover, AccessLog, metrics) and graceful shutdown.
     - Log one structured "starting" line with version info (`runtime/debug.ReadBuildInfo` VCS revision if present).
6. **`Dockerfile`:**
   - Multi-stage: `golang:1.27-bookworm` builder with a module-download cache layer and `CGO_ENABLED=0 -trimpath -ldflags="-s -w"`.
   - Three final targets: `app`, `provider`, `crm`. Each is `gcr.io/distroless/static-debian12:nonroot` with only its binary, as `USER nonroot:nonroot`, with an `EXPOSE`.
   - Add a `.dockerignore`.
7. **`deploy/postgres/init/01-databases.sh`** (runs in `docker-entrypoint-initdb.d`):
   - Creates the databases `campaign`, `crm` and `messaging`, with roles `campaign_app`, `crm_app` and `messaging_app`.
   - Passwords come from env vars (`CAMPAIGN_DB_PASSWORD`, etc.).
   - Each role owns only its database. Revoke `CONNECT` from `PUBLIC` on all three.
   - Idempotent where Postgres allows it. Comment why it's a shell script and not plain SQL (the passwords come from env).
8. **`docker-compose.yml` (skeleton for now):**
   - Services: `postgres`, `crm`, `sms-service`, `email-service`, `api`, `worker`, built from the Dockerfile targets.
   - An internal network `backend` (`internal: true`), plus a `public` network that only `api` joins, publishing `8080`.
   - Healthchecks: distroless has no shell or curl, so give each binary a `healthcheck` subcommand that GETs its own `/healthz` and exits 0 or 1. Implement it in each main and test it.
   - `depends_on` with `condition: service_healthy`.
   - Env comes from `.env` with safe demo defaults: `${VAR:-default}` for passwords in demo. Document in `.env.example` that these are demo-only.
   - Add every new variable to `.env.example`.

**Out of scope:**
- Any domain tables or endpoints beyond health and metrics. Real migrations come in later tasks.
- The Web UI container.
- River (T6a adds it to the campaign database; the provider doesn't use River).

**Acceptance:**

| # | Behaviour |
|---|---|
| 1 | `pgtest.New` creates and drops an isolated DB. Two parallel tests see separate databases. A skip happens without the env var; a fatal under `REQUIRE_DB=1`. |
| 2 | `Connect` succeeds against the test DB. It retries and then fails with a wrapped error naming the host (not the password) when the DB is unreachable, using a short timeout in the test. |
| 3 | `Migrate` applies the embedded SQL once. A second call is a no-op. Two concurrent calls on a fresh DB both succeed with no error. |
| 4 | Each binary's `run`, started in a test against a `pgtest` DB on `127.0.0.1:0` (expose the listener address, e.g. through a callback or by printing it), answers `/healthz` 200, `/readyz` 200 and `/metrics` 200. It exits cleanly on ctx cancel. |
| 5 | Each binary's `run` with missing or invalid config returns an error naming every bad variable (one test per binary, table-driven). |
| 6 | The `healthcheck` subcommand exits 0 against a healthy server and 1 against a closed port. |
| 7 | `docker build --target app` (and `provider`, `crm`) succeeds. Run it once manually and include the output tail. `docker compose config` validates. If the daemon permits, bring the stack up and report `docker compose ps` showing every service healthy, then bring it down. |
| 8 | `make test` (with the DB) and `make lint` are green. |

**Constraints:**
- Libraries: `github.com/jackc/pgx/v5` (pgxpool and stdlib) and `github.com/pressly/goose/v3`, plus what T1 already uses. Nothing else without asking.
- Never log DSNs with passwords.
- Use the context everywhere. No `time.Sleep` in tests: poll readiness with a bounded loop on a ticker inside a helper, or use the listener callback.

**Done when:**
- The acceptance tests pass, `make test` and `make lint` are green, the Docker build works, and the report is delivered.

**Report format** (same as T1):
1. The files created or changed.
2. Red and green evidence for each package.
3. The final `make test` and `make lint` outputs.
4. The tails of the Docker build and compose runs.
5. Deviations.
6. Open questions.
