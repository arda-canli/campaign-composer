# Targets are POSIX-make friendly: no GNU extensions, plain recipes.
.DEFAULT_GOAL := help

.PHONY: eval record-cassette help test test-unit test-down lint fmt tidy cover build docker-build up down smoke smoke-clean web-install web-test web-lint web-build

TEST_DATABASE_URL ?= postgres://postgres:postgres@localhost:55432/postgres?sslmode=disable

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
