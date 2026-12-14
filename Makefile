.PHONY: up down logs migrate migrate-down sqlc tidy test check-hygiene build build-web build-with-web run-serve run-worker

include .env.example
-include .env
export

COMPOSE := docker compose -f deploy/docker-compose.yml
DB_URL  := postgres://$(POSTGRES_USER):$(POSTGRES_PASSWORD)@127.0.0.1:$(POSTGRES_PORT)/$(POSTGRES_DB)?sslmode=disable

up:
	$(COMPOSE) up -d postgres

down:
	$(COMPOSE) down

logs:
	$(COMPOSE) logs -f postgres

migrate:
	goose -dir internal/store/migrations postgres "$(DB_URL)" up

migrate-down:
	goose -dir internal/store/migrations postgres "$(DB_URL)" down

sqlc:
	sqlc generate

tidy:
	go mod tidy

# GNU Make preserves the surrounding quotes from dotenv cron expressions.
test: PAVO_DREAM_CRON := $(subst ",,$(PAVO_DREAM_CRON))
test:
	go test -v -race ./...

check-hygiene:
	@! grep -rnE 'file:///home/|file:///Users/|例如 gqzcl' docs/ README.md AGENTS.md web/README.md internal/store/migrations/

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/pavo ./cmd/pavo

build-web:
	cd web && npm ci --no-audit --no-fund && npm run build -- --base=/admin/

build-with-web: build-web
	CGO_ENABLED=0 go build -tags embedweb -trimpath -ldflags="-s -w" -o bin/pavo ./cmd/pavo

run-serve:
	go run ./cmd/pavo serve

run-worker:
	go run ./cmd/pavo worker
