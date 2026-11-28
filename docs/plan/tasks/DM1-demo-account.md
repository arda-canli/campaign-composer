## Tasks DM1a (Go) and DM1b (web): the demo account is Zeynep, and the demo sign-in is pre-filled

User, 2026-11-28: "change the demo and landing page names to Zeynep instead of Elif (also the
signature). On the demo docker the sign-in should come up with id and password filled with the demo
account so they can log in easily (the demo account is Zeynep as well)."

### Contract (both tasks build to this)
`GET /v1/session/demo` (unauthenticated, no cookie needed):
- When the api runs with `DEMO_SIGNIN_PREFILL=true`: `200`, `Content-Type: application/json`,
  `Cache-Control: no-store`, body `{"username":"<DEMO_USERNAME>","password":"<DEMO_PASSWORD>"}`.
- Otherwise the route is not registered: `404` like any unknown route.
- `DEMO_SIGNIN_PREFILL` is a boolean, default `false`. With `APP_ENV=uat` and the flag on, the api
  refuses to start with a clear config error (UAT must never hand out its password).
- The password is a secret everywhere else: never logged; the access log records only the route.

### DM1a (Go) scope
- `internal/auth`: an option (e.g. `Options.PrefillSignIn bool`) that registers the route in `Routes`;
  handler + tests (enabled: 200 body/headers; disabled: 404; the password never appears in logs).
- `cmd/app/api.go`: read `DEMO_SIGNIN_PREFILL` (default false), refuse it with `APP_ENV=uat`, pass it
  to `auth.New`; config tests.
- `docker-compose.yml`: api gets `DEMO_SIGNIN_PREFILL: ${DEMO_SIGNIN_PREFILL:-true}`, and the demo
  defaults become `DEMO_USERNAME: ${DEMO_USERNAME:-zeynep}`, `DEMO_DISPLAY_NAME: ${DEMO_DISPLAY_NAME:-Zeynep K.}`.
- `.env.example`: same defaults (`zeynep`, `Zeynep K.`), plus a commented `DEMO_SIGNIN_PREFILL=true`
  with a one-line explanation (demo only; refused in UAT).
- `test/smoke/smoke_test.go` and `test/load/main.go`: the default username `zeynep` (keep reading
  `DEMO_USERNAME` where they already do). A smoke assertion: `GET /v1/session/demo` through nginx
  returns the demo username (tag `smoke`; compile and vet it, don't run the stack).
- Out of scope: any `web/` file; test fixtures elsewhere that use "Elif" as sample data (leave them).

### DM1b (web) scope
- `web/src/api/*`: a typed client call for the endpoint (404 → `null`, any other failure → `null`;
  never throws to the screen).
- `web/src/views/SignIn.vue` (+ `views/signin/messages.ts`): on mount, ask once; on 200, fill the
  username and password **only if both fields are still empty**, and show a small note under the
  form in both languages (e.g. TR "Demo hesabı sizin için dolduruldu." / EN "The demo account is
  filled in for you."). On 404 or failure: nothing changes. Focus goes to the sign-in button when
  filled. No layout shift for the 404 case. The existing help line about `.env` stays.
- `web/src/landing/example.ts` and whatever derives from it: the marketer becomes `Zeynep K.` and the
  example recipient `Zeynep` (the worst-case name Gülşahnur stays). Every derived number (SMS
  lengths, counters, tapes, run plan, signature, log line "approved by …") must stay consistent:
  the existing consistency tests (`example.test.ts`, `story.test.ts`, `run.test.ts`, landing tests)
  are updated only where they assert the old name or numbers that follow from its length, and every
  such change is listed in the report with the reason.
- Comments that use "Elif K." as an example may be updated; fixtures used by app tests stay.
- Tests (TDD, red first): prefill fills both fields and shows the note (tr and en); 404 leaves them
  empty and shows no note; a value typed before the answer arrives is not overwritten; the client
  call maps 404/network to null; the landing shows Zeynep (and no Elif) in tr and en.

### Done when
Go: `make test` (from the repo root; it starts the test Postgres) and `make lint` exit 0, plus
`go vet -tags smoke ./test/smoke/ && go vet -tags load ./test/load/`. Web: from `web/`,
`npx vitest run`, `npx eslint . --max-warnings 0`, `npx vue-tsc --noEmit`, `npm run build` exit 0.
Print `echo "exit $?"` after each. Commit on the task branch.
