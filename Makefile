# Targets are POSIX-make friendly: no GNU extensions, plain recipes.
.DEFAULT_GOAL := help

.PHONY: help test test-unit test-down lint fmt tidy cover build docker-build

TEST_DATABASE_URL ?= postgres://postgres:postgres@localhost:55432/postgres?sslmode=disable

help: ## Show this help
	@echo "Targets:"
	@echo "  test          Start the test Postgres, run all Go tests with the race detector"
	@echo "  test-unit     Run all Go tests without a database (integration tests skip)"
	@echo "  test-down     Stop the test Postgres"
	@echo "  lint          Run golangci-lint"
	@echo "  fmt           Format code with gofmt and goimports (via golangci-lint fmt)"
	@echo "  tidy          Run go mod tidy"
	@echo "  cover         Run tests with coverage and print the per-package summary"
	@echo "  build         Build the three binaries into bin/"
	@echo "  docker-build  Build the app, provider and crm images"

# REQUIRE_DB=1 turns "no database" from a skip into a failure, so a green
# `make test` always includes the integration tests. No API keys or network
# access beyond localhost are needed.
test: ## Run all Go tests against the test Postgres
	docker compose -f compose.test.yml up -d --wait
	REQUIRE_DB=1 TEST_DATABASE_URL='$(TEST_DATABASE_URL)' go test -race -count=1 ./...

test-unit: ## Run all Go tests without a database
	go test -race -count=1 ./...

test-down: ## Stop the test Postgres
	docker compose -f compose.test.yml down -v

lint: ## Run golangci-lint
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
