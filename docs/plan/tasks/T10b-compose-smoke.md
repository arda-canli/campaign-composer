## Task T10b: One `docker compose up`, and a smoke test from brief to delivered

**Goal:** `docker compose up --build` on a clean machine, with no API key, gives a working system at **http://localhost:3000**.
- The crm is seeded **once** (re-runs are fine).
- nginx serves the web app and proxies the API, and is the only published port.
- Every service is healthy.
- `make smoke` drives the whole flow through nginx: sign in → create → compose (demo LLM) → approve → sent → delivered, with zero duplicates measured at the provider.

**Requirements:** DL2 (one command, including the seed data and the mock provider), DL3, F1–F6, D-019.

**Context:**
- `docker-compose.yml` (current services), `Dockerfile` (Go targets), `web/Dockerfile` + `web/nginx/nginx.conf` (FE1).
- `cmd/crm` (`seed` command; `seed.Load` returns `seed.ErrAlreadySeeded` on a non-empty DB).
- `cmd/app` (T10a): the api role env table is in the ledger's T10a entry.
- The in-process skeleton test `cmd/app/skeleton_test.go`: the flow to repeat over real HTTP.
- `ledger.md` Environment: Docker 20.10 / Compose v2.15.1. That means no `include` and no `develop.watch`. `service_completed_successfully` and healthcheck conditions **are** supported.

**Scope:**
- `cmd/crm` (`seed --if-empty`)
- `docker-compose.yml`, `.env.example`, `Makefile`
- a new `test/smoke/` package with the `smoke` build tag

**Out of scope:** screens (FE3+), the README (the orchestrator writes it from your report), UAT compose (T11).

### Changes

1. **`crm seed --if-empty`:** exit 0 with a clear log line (`crm already seeded: N customers; skipping`) when customers exist. Without the flag, behaviour is unchanged. Test it (`cmd/crm` tests: an empty DB seeds; a seeded DB with the flag → exit 0 and no change; without the flag → the existing error).
2. **Compose:**
   - **`crm-seed` (new):** the crm image, `command: ["seed", "--if-empty"]`, the crm DB env, `restart: "no"`, `depends_on: postgres healthy`.
     - `crm` depends on `crm-seed: { condition: service_completed_successfully }`.
     - Everything that depended on crm keeps doing so.
   - **`web` (new):** `build: ./web`, published as **`127.0.0.1:3000:8080`** (or whatever port nginx listens on in FE1's conf; adjust consistently), healthcheck on `/healthz`, `depends_on: api healthy`, network `public` only.
   - **`api`:** **no published port** any more; reachable by `web` on `public` and by the services on `backend`.
     - `TRUSTED_PROXIES` = the `public` network's subnet, made fixed with `ipam` (e.g. `172.28.0.0/24`), so the login throttle sees real client IPs through nginx (D-019).
     - `stop_grace_period: 40s` (in-flight compose runs persist on shutdown; T10a's note).
   - **`worker`:** `stop_grace_period: 20s`.
   - **Images:** pinned tags only (no `latest`), the same as the Dockerfiles.
3. **Makefile:**
   - `make up`: `docker compose up -d --build --wait`
   - `make down`: `docker compose down`
   - `make smoke`: `make up`, then `go test -tags smoke -count=1 -v ./test/smoke/`. It leaves the stack running so the person running it can open the UI; the help text says so.
   - `make smoke-clean`: `down -v`
4. **Smoke test** (`test/smoke/smoke_test.go`, build tag `smoke`; excluded from `make test` because it needs the running stack):
   - **Settings:** `BASE_URL` (default `http://localhost:3000`) and demo credentials from env with the compose defaults. Wait for readiness with a deadline (poll `/healthz` and `GET /v1/app` returning 401, not 502).
   - **Flow:**
     1. `GET /` returns the SPA HTML.
     2. `POST /v1/session` sets the cookie.
     3. `GET /v1/app` shows `llm.mode == "demo"`.
     4. Create the campaign with the example brief.
     5. `POST …/compose {brief}`: read the SSE until `done`; assert `proposal` with SMS ≤160 for the longest name and both channels.
     6. `GET` the campaign: draft, audience > 0.
     7. `POST …/approve`.
     8. Follow `GET …/live` (SSE) **or** poll `GET` the campaign until `completed`, with a 5-minute deadline. At 90/s per channel the example audience (~1,150 recipients) needs ~15 s.
     9. Assert:
        - counts: nothing left in queued/sending/accepted
        - delivered + undelivered + failed + skipped = total
        - provider-stats: `duplicate_recipients == 0` on both channels
        - `GET …/messages?limit=5`: masked addresses (no full phone or email)
        - `GET /v1/system`: every service up
   - **Logging:** each step with timings, so a failure says where it stopped.
5. **Verify for real** on this machine:
   - `docker compose down -v && docker compose up -d --build --wait`, then `make smoke`, **twice** (the second run proves `--if-empty` and restarts work).
   - Then `docker compose restart api worker` mid-way through a third campaign: the campaign still completes, and duplicates stay 0. That's a mini chaos check; record what happened, without asserting it in the smoke test.
   - Report the timings.

### Acceptance

| # | Behaviour |
|---|---|
| 1 | `crm seed --if-empty` unit/integration tests (red then green). |
| 2 | `docker compose config -q` passes; `api` has no published port; `web` is the only published port; `crm-seed` runs once and exits 0. |
| 3 | `docker compose up -d --build --wait` from `down -v` → all services healthy. Report the time to healthy. |
| 4 | `make smoke` passes twice in a row against the running stack. Report the timings per step and the final counts. |
| 5 | The restart-mid-send observation, reported. |
| 6 | The login throttle keys on the real client through nginx: 6 wrong passwords from the smoke client → 429, and the api log shows the client's IP, not nginx's. Assert it in the smoke test. |
| 7 | **Gates:** `make test` (Go + web) and `make lint` green. |

**Constraints:**
- No new Go modules.
- No secrets in compose beyond the documented demo defaults.
- Nothing reaches the internet at runtime (F6): mock providers, the demo LLM.

**Report:**
1. The files.
2. Red and green.
3. Exact commands and timings.
4. Observations from the restart test.
5. Deviations.
6. Open questions.
7. Proposed README run section text: a short paragraph and a table of URLs and credentials.
