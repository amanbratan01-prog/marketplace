DATABASE_URL ?= postgres://marketplace:marketplace@localhost:5432/marketplace?sslmode=disable
TEST_DATABASE_URL ?= postgres://marketplace:marketplace@localhost:5432/marketplace_test?sslmode=disable
JWT_SECRET ?= dev-only-secret-change-me-0123456789abcdef

.PHONY: run test test-integration lint up down migrate-up migrate-down

run:
	DATABASE_URL="$(DATABASE_URL)" JWT_SECRET="$(JWT_SECRET)" go run ./cmd/api

test:
	go test -race -cover ./...

# Runs all tests, including those that need a real Postgres (race conditions, idempotency).
# Uses a separate database, so your dev data is not touched. Requires `make up`.
test-integration:
	-docker compose exec -T postgres createdb -U marketplace marketplace_test
	goose -dir migrations postgres "$(TEST_DATABASE_URL)" up
	TEST_DATABASE_URL="$(TEST_DATABASE_URL)" go test -race -count=1 ./...

lint:
	golangci-lint run

up:
	docker compose up -d postgres redis

down:
	docker compose down

migrate-up:
	goose -dir migrations postgres "$(DATABASE_URL)" up

migrate-down:
	goose -dir migrations postgres "$(DATABASE_URL)" down
