# HomeMoS – common commands. Run `make` or `make help` for an overview.

MAKEFLAGS  += --no-print-directory

SERVER_DIR := server
COMPOSE    := docker compose -f $(SERVER_DIR)/compose.yaml

# Database settings come from server/.env (POSTGRES_USER, POSTGRES_PASSWORD,
# POSTGRES_DB, POSTGRES_HOST, POSTGRES_PORT). An exported DATABASE_URL takes
# precedence over the one built here.
-include $(SERVER_DIR)/.env
DATABASE_URL ?= postgres://$(POSTGRES_USER):$(POSTGRES_PASSWORD)@$(POSTGRES_HOST):$(POSTGRES_PORT)/$(POSTGRES_DB)?sslmode=disable

# Defaults for `make mock-sensor`, override like `make mock-sensor fail=humidity,co2`.
device ?= mock-sensor-01
fail   ?=

.DEFAULT_GOAL := help
.PHONY: help run dev test test-integration test-all lint migrate db-reset mock-sensor

help: ## Show this overview
	@grep -hE '^[a-zA-Z_-]+:.*## ' $(firstword $(MAKEFILE_LIST)) | awk 'BEGIN {FS = ":.*## "}; {printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2}'

run: ## Start the server (HTTP :8080, MQTT :1883); needs a running, migrated database
	cd $(SERVER_DIR) && DATABASE_URL='$(DATABASE_URL)' go run ./cmd

dev: ## Start the database, apply migrations and start the server
	$(MAKE) migrate
	$(MAKE) run

test: ## Run the unit tests (no Docker needed)
	cd $(SERVER_DIR) && go test -race ./...

test-integration: ## Run only the integration tests (starts a TimescaleDB container, needs Docker)
	cd $(SERVER_DIR) && go test -race -tags=integration -run '^TestIntegration' -count=1 ./...

test-all: ## Run unit and integration tests (needs Docker)
	cd $(SERVER_DIR) && go test -race -tags=integration -count=1 ./...

lint: ## Check formatting (gofmt) and run go vet, incl. integration tests and mock-sensor
	@unformatted=$$(gofmt -l $(SERVER_DIR) mock-sensor); \
	if [ -n "$$unformatted" ]; then echo "Not gofmt-formatted:"; echo "$$unformatted"; exit 1; fi
	cd $(SERVER_DIR) && go vet ./... && go vet -tags=integration ./...
	cd mock-sensor && go vet ./...

migrate: ## Apply all pending migrations to the database (starts it if necessary)
	$(COMPOSE) run --rm migrations

db-reset: ## DELETE all data: remove the database container and volume, then migrate again
	@printf "This deletes ALL data in the local database. Continue? [y/N] "; \
	read answer; [ "$$answer" = "y" ] || { echo "Aborted."; exit 1; }
	$(COMPOSE) down --volumes
	$(MAKE) migrate

mock-sensor: ## Send one test measurement via MQTT (vars: device=mock-sensor-01, fail=humidity,co2)
	cd mock-sensor && go run . -device '$(device)' -fail '$(fail)'
