# Values in .env are exported to every recipe. Keep them free of `$`.
-include .env
export

.DEFAULT_GOAL := help
.PHONY: help db-up db-down migrate run build test test-integration check

help: ## List targets
	@grep -hE '^[a-z-]+:.*## ' $(firstword $(MAKEFILE_LIST)) | awk -F ':.*## ' '{printf "  %-18s %s\n", $$1, $$2}'

db-up: ## Start PostgreSQL 16 on :5440 with the owner and API roles (Docker)
	docker compose up -d --wait

db-down: ## Stop PostgreSQL (data is kept in the pgdata volume)
	docker compose down

migrate: ## Apply pending migrations as the schema owner
	go run ./cmd/migrate

run: ## Run the API
	go run ./cmd/api

build: ## Build both binaries into bin/
	go build -o bin/ ./cmd/...

test: ## Unit and architecture tests (database tests are skipped)
	go test -race ./...

test-integration: ## Every test, against the database configured in .env
	TEST_DATABASE_URL="$(DATABASE_URL)" TEST_MIGRATE_DATABASE_URL="$(MIGRATE_DATABASE_URL)" go test -race -count=1 ./...

check: ## What CI should run: formatting, vet, all tests
	@test -z "$$(gofmt -l .)" || (echo "gofmt needed:"; gofmt -l .; exit 1)
	go vet ./...
	$(MAKE) test-integration
