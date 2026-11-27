# Targets are POSIX-make friendly: no GNU extensions, plain recipes.
.DEFAULT_GOAL := help

.PHONY: help test test-unit test-down lint fmt tidy cover build docker-build web-install web-test web-lint web-build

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
