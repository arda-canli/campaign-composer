# Targets are POSIX-make friendly: no GNU extensions, plain recipes.
.DEFAULT_GOAL := help

.PHONY: load-build load-controls load-r2 load-r3 load-r5 load-r5-provider load-r6 load-r1 load-r4 load-down eval record-cassette help test test-unit test-down lint fmt tidy cover build docker-build up down smoke smoke-clean web-install web-test web-lint web-build

# The host port of the test Postgres. Change it when 55432 is taken:
# `make test TEST_DB_PORT=55433`. The compose project is fixed, so this moves
# the one test database to the new port (compose recreates the container).
TEST_DB_PORT ?= 55432
export TEST_DB_PORT
TEST_DATABASE_URL ?= postgres://postgres:postgres@localhost:$(TEST_DB_PORT)/postgres?sslmode=disable

help: ## Show this help
	@echo "Targets:"
	@echo "  test          Start the test Postgres, run all Go tests with the race detector, and the web tests"
	@echo "  test-unit     Run all Go tests without a database (integration tests skip), and the web tests"
	@echo "  test-down     Stop the test Postgres"
	@echo "  lint          Run golangci-lint, and eslint plus the type check on the web app"
	@echo "  fmt           Format code with gofmt and goimports (via golangci-lint fmt)"
	@echo "  tidy          Run go mod tidy"
	@echo "  cover         Run tests with coverage and print the per-package summary"
	@echo "  build         Build the three binaries into bin/"
	@echo "  docker-build  Build the app, provider and crm images"
	@echo "  up            Build and start the whole demo stack, and wait until it is healthy (http://localhost:3000)"
	@echo "  down          Stop the demo stack (its data is kept)"
	@echo "  smoke         Start the stack, then drive brief to delivered through nginx. Leaves the stack running"
	@echo "                so you can open the UI; stop it with 'make down' (or 'make smoke-clean' to wipe the data)"
	@echo "  smoke-clean   Stop the demo stack and delete its data"
	@echo "  load-build    Build the load harness's container-side tool (test/load, tag load)"
	@echo "  load-controls Negative controls: the detectors must trip on a deliberate breach and injected duplicates"
	@echo "  load-r2       Load proof, clean: 3 x ~110,000 messages at the cap (about 45 min; resets the stack)"
	@echo "  load-r3       Load proof with injected faults, 429s and channel pauses (2 runs)"
	@echo "  load-r5       Load proof with crashes: SIGKILL of the worker, then the api, mid-send"
	@echo "  load-r5-provider  The same for the SMS service (kept apart: it is the run most likely to find a defect)"
	@echo "  load-r6       Load proof with 990 live viewers and 20 concurrent compose runs"
	@echo "  load-r1       The SMS service alone: an open-loop ramp (k6 in a container), unique keys then 10% and 50% replays"
	@echo "  load-r4       The send path above the cap: make load-r4 CAP=500 [REPLICAS=2] [SYNC=off] (one configuration, fresh stack)"
	@echo "  eval          Run the live mini-eval against the real Claude API (needs ANTHROPIC_API_KEY; costs money)"
	@echo "  record-cassette  Record a real streaming response as a test cassette (needs ANTHROPIC_API_KEY)"
	@echo "  web-install   Install the web app's dependencies (npm ci, only when the lockfile changed)"
	@echo "  web-test      Run the web app's unit tests (Vitest)"
	@echo "  web-lint      Run eslint and the type check on the web app"
	@echo "  web-build     Type-check and build the web app into web/dist"

# REQUIRE_DB=1 turns "no database" from a skip into a failure, so a green
# `make test` always includes the integration tests. No API keys or network
# access beyond localhost are needed.
test: web-test ## Run all Go tests against the test Postgres, and the web tests
	docker compose -f compose.test.yml up -d --wait
	REQUIRE_DB=1 TEST_DATABASE_URL='$(TEST_DATABASE_URL)' go test -race -count=1 ./...

test-unit: web-test ## Run all Go tests without a database, and the web tests
	go test -race -count=1 ./...

test-down: ## Stop the test Postgres
	docker compose -f compose.test.yml down -v

lint: web-lint ## Run golangci-lint, and the web lint
	golangci-lint run

fmt: ## Format code with gofmt and goimports
	golangci-lint fmt

tidy: ## Run go mod tidy
	go mod tidy

cover: ## Run tests with coverage
	go test -race -count=1 -covermode=atomic -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -n 1

build: ## Build the three binaries into bin/
	go build -trimpath -o bin/ ./cmd/...

docker-build: ## Build the app, provider and crm images
	docker build --target app -t campaign-composer/app:dev .
	docker build --target provider -t campaign-composer/provider:dev .
	docker build --target crm -t campaign-composer/crm:dev .

# The demo stack (docker-compose.yml). `smoke` needs a Go toolchain on the host
# and nothing else: it talks to the published port like a browser would. The
# smoke test is behind a build tag, so `make test` never needs a running stack.
up: ## Build and start the demo stack and wait until it is healthy
	docker compose up -d --build --wait

down: ## Stop the demo stack, keeping its data
	docker compose down

smoke: up ## Start the stack and run the smoke test through nginx; leaves the stack running
	go test -tags smoke -count=1 -v ./test/smoke/

smoke-clean: ## Stop the demo stack and delete its data
	docker compose down -v

# The web app uses the local npm when there is a usable one (Node 22+), else a
# Node container, so these targets need no local Node (D-019). The script does
# that choice and installs dependencies when the lockfile changed.
WEB_NPM = sh web/scripts/npm.sh

web-install: ## Install the web app's dependencies
	$(WEB_NPM)

web-test: ## Run the web app's unit tests
	$(WEB_NPM) test

web-lint: ## Run eslint and the type check on the web app
	$(WEB_NPM) run lint
	$(WEB_NPM) run typecheck

web-build: ## Type-check and build the web app into web/dist
	$(WEB_NPM) run build

# The two targets that call the real Claude API. Neither is part of make test:
# they need a key and cost money, so they refuse to start without one.
eval: ## Run the live mini-eval against the real Anthropic API
	@test -n "$$ANTHROPIC_API_KEY" || { echo "make eval: ANTHROPIC_API_KEY is not set; it calls the real API and needs your key" >&2; exit 1; }
	docker compose -f compose.test.yml up -d --wait
	REQUIRE_DB=1 TEST_DATABASE_URL='$(TEST_DATABASE_URL)' go test -tags live -count=1 -timeout 20m -v -run TestLive_MiniEval ./internal/composer/eval/

record-cassette: ## Record real streaming responses as test cassettes
	@test -n "$$ANTHROPIC_API_KEY" || { echo "make record-cassette: ANTHROPIC_API_KEY is not set" >&2; exit 1; }
	go run -tags live ./internal/composer/llm/anthropic/cmd/record

# The load proof (T12a). Each target resets the demo stack (docker compose down -v,
# up with a 100,000-customer seed, see compose.load.yml), drives it through nginx
# and writes its evidence under docs/load-testing/. None of this is part of make
# test: it needs Docker, takes tens of minutes, and exits non-zero when an
# assertion fails. See docs/load-testing.md.
LOAD_ARCH ?= $(shell docker info --format '{{.Architecture}}' 2>/dev/null | sed 's/aarch64/arm64/; s/x86_64/amd64/')
LOAD = go run -tags load ./test/load

load-build: ## Build the load harness's container-side tool
	GOOS=linux GOARCH=$(LOAD_ARCH) CGO_ENABLED=0 go build -tags load -trimpath -o bin/loadtool ./test/load/tool

load-controls: load-build ## Negative controls: the detectors must trip
	$(LOAD) ctl-breach
	$(LOAD) ctl-dup

load-r2: load-build ## Load proof, clean
	$(LOAD) r2

load-r3: load-build ## Load proof with faults
	$(LOAD) r3

load-r5: load-build ## Load proof with crashes of the worker and the api
	$(LOAD) r5 -targets worker,api

load-r5-provider: load-build ## Load proof with a crash of the SMS service
	$(LOAD) r5 -targets sms-service

load-r6: load-build ## Load proof with 990 live viewers
	$(LOAD) r6

# T12b: the scaling runs. R1 pulls grafana/k6 (a pinned version) and drives the
# SMS service alone; R4 moves the cap, the worker sizing and the replicas
# together (see docs/load-testing.md Part C). Both write under
# docs/load-testing/scaling/ and use compose.scaling.yml.
CAP ?= 500
REPLICAS ?= 1
SYNC ?= on
R4_ARGS ?=

load-r1: load-build ## R1: the SMS service alone, 100 to 3,000 requests per second
	$(LOAD) r1 -out docs/load-testing/scaling

load-r4: load-build ## R4: the whole send path at CAP messages per second per channel
	$(LOAD) r4 -out docs/load-testing/scaling -cap $(CAP) -replicas $(REPLICAS) -r4-sync $(SYNC) $(R4_ARGS)

load-down: ## Stop the load stack and delete its data
	docker compose -f docker-compose.yml -f compose.load.yml -f compose.scaling.yml down -v
