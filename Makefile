# Cross-platform Makefile for SereniBase
# Works on Linux, macOS, and Windows
#
# All build scripts are located in: build/scripts/
# Configuration templates are in:   build/config/

.PHONY: setup setup-y help up down down-all restart logs clean clean-all ps status test test-coverage

# Detect OS
ifeq ($(OS),Windows_NT)
    DETECTED_OS := Windows
    SETUP_SCRIPT := build\scripts\setup.ps1
    SETUP_SCRIPT_Y := build\scripts\setup-y.ps1
    COMPOSE_FILE := docker-compose.all.yaml
else
    UNAME_S := $(shell uname -s)
    ifeq ($(UNAME_S),Linux)
        DETECTED_OS := Linux
    else ifeq ($(UNAME_S),Darwin)
        DETECTED_OS := macOS
    else
        DETECTED_OS := Unix
    endif
    SETUP_SCRIPT := build/scripts/setup.sh
    SETUP_SCRIPT_Y := build/scripts/setup-y.sh
    COMPOSE_FILE := docker-compose.all.yaml
endif

# Default target
help:
	@echo ""
	@echo "========================================================================"
	@echo "                     SERENIBASE - COMMANDS"
	@echo "========================================================================"
	@echo ""
	@echo "  Quick Start:"
	@echo "    make setup              - Interactive setup wizard (recommended)"
	@echo ""
	@echo "  Testing:"
	@echo "    make test               - Run all tests"
	@echo "    make test-unit          - Run unit tests only"
	@echo "    make test-integration   - Run integration tests (requires services running)"
	@echo "    make test-public-api    - Run the workspace public API against Postgres (needs PLATFORM_TEST_PG_PASSWORD)"
	@echo "    make test-coverage      - Run tests with coverage report"
	@echo ""
	@echo "  Phase 1, Step 1a (Postgres tests need PLATFORM_TEST_PG_PASSWORD=...):"
	@echo "    make test-step1a          - All Step 1a tests"
	@echo "    make test-step1a-nodb     - Only the tests that need no database"
	@echo "    make test-step1a-routes   - Order 3: schema write routes and guards"
	@echo "    make test-step1a-bulk     - Order 2: bulk all-or-nothing, OpenAPI vs routes"
	@echo "    make test-step1a-compiler - Order 42: condition compiler and fuzz seeds"
	@echo "    make fuzz-step1a          - Order 42: run the fuzzer (FUZZTIME=2m)"
	@echo "    make test-step1a-lock     - Order 43: lock across instances, time limits, kill switch"
	@echo ""
	@echo "  Docker Management:"
	@echo "    make up                 - Start all services"
	@echo "    make down               - Stop all services (keep data)"
	@echo "    make down-all           - Stop all services and remove volumes"
	@echo "    make restart            - Restart all services"
	@echo "    make logs               - View logs from all services"
	@echo "    make ps                 - Show running services"
	@echo "    make status             - Show detailed service status"
	@echo ""
	@echo "  Cleanup:"
	@echo "    make clean              - Stop services and remove containers"
	@echo "    make clean-all          - Full cleanup (containers + volumes + images)"
	@echo ""
	@echo "  Detected OS: $(DETECTED_OS)"
	@echo ""
	@echo "  Documentation:"
	@echo "    See docs/ENV_CONFIGURATION.md for environment setup"
	@echo ""

# Interactive setup wizard
setup:
	@echo "Starting SereniBase Setup Wizard..."
ifeq ($(OS),Windows_NT)
	@powershell -NoProfile -ExecutionPolicy Bypass -File $(SETUP_SCRIPT)
else
	@chmod +x $(SETUP_SCRIPT)
	@bash $(SETUP_SCRIPT)
endif

# Full automated setup with defaults (no prompts)
setup-y:
	@echo "Starting SereniBase Setup with defaults (no prompts)..."
ifeq ($(OS),Windows_NT)
	@powershell -NoProfile -ExecutionPolicy Bypass -File $(SETUP_SCRIPT_Y)
else
	@chmod +x $(SETUP_SCRIPT_Y)
	@bash $(SETUP_SCRIPT_Y)
endif

# ============================================================================
# Testing Commands
# ============================================================================

# Run all tests
test:
ifeq ($(OS),Windows_NT)
	@go test ./tests/...
else
	go test ./tests/...
endif

# Run tests with coverage report
test-coverage: ## Run tests with coverage report
ifeq ($(OS),Windows_NT)
	@go test -v -race -coverprofile="coverage.out" -covermode=atomic -coverpkg=./internal/... ./tests/...
else
	go test -v -race -coverprofile="coverage.out" -covermode=atomic -coverpkg=./internal/... ./tests/...
endif
	go tool cover -func="coverage.out"
	@echo "Coverage report generated at coverage.out"

# Run unit tests only (excludes integration tests)
test-unit: ## Run unit tests only
ifeq ($(OS),Windows_NT)
	@go test -v -race -short ./tests/...
else
	go test -v -race -short ./tests/...
endif

# Run integration tests (requires services running)
test-integration: ## Run integration tests (requires Docker services)
	@echo "Running integration tests..."
	@echo "Ensure PostgreSQL and other services are running: make up"
ifeq ($(OS),Windows_NT)
	@go test -v -tags=integration -timeout=10m ./tests/integration_test.go
else
	go test -v -tags=integration -timeout=10m ./tests/integration_test.go
endif

# Run the workspace public API against a real Postgres (throwaway schema). PLATFORM_TEST_PG_HOST, _PORT, _USER
# and _DB default to localhost, 5432, postgres and serenibase.
test-public-api: ## Run the public API end-to-end test against Postgres
ifeq ($(PLATFORM_TEST_PG_PASSWORD),)
	$(error Set PLATFORM_TEST_PG_PASSWORD, e.g. make test-public-api PLATFORM_TEST_PG_PASSWORD=postgres)
endif
	go test -v -count=1 -timeout=5m ./tests/platform/ -run TestPublicAPIAgainstPostgres

# Every endpoint of the base API as every kind of caller, over HTTP against a stack of its own (tests/e2e). The stack
# runs next to a normal installation and stays up for the next run; test-e2e-down removes it with its data.
E2E_COMPOSE := docker compose -f tests/e2e/docker-compose.yaml

.PHONY: test-e2e test-e2e-down
test-e2e: ## Run the end-to-end tests of the base API in their own Docker stack
	$(E2E_COMPOSE) up -d --build --wait serenibase sereni-auth mailpit email-service storage antivirus-service jwt-provider
	go test -tags=e2e -count=1 -timeout=15m ./tests/e2e/

test-e2e-down: ## Remove the end-to-end test stack
	$(E2E_COMPOSE) down -v

# Admin API docs (served at /swagger/index.html): regenerates docs/docs.go, swagger.json and swagger.yaml from the
# handler annotations. services/ and tests/ are left out: their own "models" packages make type names ambiguous.
# swag must be built with the Go toolchain in use (go install github.com/swaggo/swag/cmd/swag@v1.16.4), or it
# can't read the standard library. A handler that names a type in an annotation must import its package; a blank
# import (_ ".../internal/models") is enough.
.PHONY: swagger
swagger: ## Regenerate the admin API swagger docs
	swag init -g internal/app/app.go -o docs --parseInternal --parseDependency --exclude ./services,./tests

# ============================================================================
# Phase 1, Step 1a tests (SERENI-DOCUMENTATION/phase-1-step-1a-plan.md)
# ============================================================================
# Tests in tests/step1a that need Postgres skip unless PLATFORM_TEST_PG_PASSWORD is set; PLATFORM_TEST_PG_HOST,
# _PORT, _USER and _DB default to localhost, 5432, postgres and serenibase. Each test uses its own throwaway
# schema. On an empty database add PLATFORM_TEST_PG_SETUP=1. Example:
#   make test-step1a PLATFORM_TEST_PG_PASSWORD=postgres
STEP1A_PKG   := ./tests/step1a/
FUZZTIME     ?= 2m
STEP1A_FLAGS := -v -count=1 -timeout=15m

.PHONY: test-step1a test-step1a-nodb test-step1a-routes test-step1a-bulk test-step1a-compiler fuzz-step1a test-step1a-lock

# Everything of Step 1a: the Postgres tests, the contract and config tests, and the mock unit tests of order 43
test-step1a: ## Run all Step 1a tests (Postgres tests need PLATFORM_TEST_PG_PASSWORD)
	go test $(STEP1A_FLAGS) $(STEP1A_PKG)
	go test -v -count=1 ./tests/services/core/ -run "DDL|TimesOut|IsSchemaChangeTimeout|SetsLimitsFirst|TableConstraintService_|PrimaryKeyService_"
	go test -v -count=1 ./tests/app/ -run "OpenPublicAPI"
	go test -v -count=1 ./tests/router/ -run "TestBaseAPISettings"

# Only the tests that need no database: openapi.yaml vs routes, kill switch config, mock unit tests, prod check
test-step1a-nodb: ## Run the Step 1a tests that need no database
	go test $(STEP1A_FLAGS) $(STEP1A_PKG) -run "TestOpenAPIContract|TestKillSwitch_ReadFromEnvironment"
	go test -v -count=1 ./tests/services/core/ -run "DDL|TimesOut|IsSchemaChangeTimeout|SetsLimitsFirst|TableConstraintService_|PrimaryKeyService_"
	go test -v -count=1 ./tests/app/ -run "OpenPublicAPI"
	go test -v -count=1 ./tests/router/ -run "TestBaseAPISettings"

# Order 3: the 14 base management routes and their guards (Postgres), and who may switch base management on (no database)
test-step1a-routes: ## Order 3: schema write routes and guards (Postgres)
	go test $(STEP1A_FLAGS) $(STEP1A_PKG) -run "TestSchemaRoutes|TestSchemaGuards_BaseManagementOff|TestSchemaGuards_ActorFallback"
	go test -v -count=1 ./tests/router/ -run "TestBaseAPISettings"

# Order 2: bulk writes are all-or-nothing (Postgres); openapi.yaml matches the routes (no database)
test-step1a-bulk: ## Order 2: bulk atomicity (Postgres) and the OpenAPI contract
	go test $(STEP1A_FLAGS) $(STEP1A_PKG) -run "TestBulkWrites|TestOpenAPIContract"

# Order 42: the check condition compiler: rejections, exact escaping and the fuzz seeds (Postgres)
test-step1a-compiler: ## Order 42: condition compiler tests and fuzz seeds (Postgres)
	go test $(STEP1A_FLAGS) $(STEP1A_PKG) -run "TestConditionCompiler"

# Order 42: run the fuzzer itself for FUZZTIME (default 2m), e.g. make fuzz-step1a FUZZTIME=10m
fuzz-step1a: ## Order 42: fuzz the condition compiler against Postgres for FUZZTIME
ifeq ($(PLATFORM_TEST_PG_PASSWORD),)
	$(error Set PLATFORM_TEST_PG_PASSWORD, e.g. make fuzz-step1a PLATFORM_TEST_PG_PASSWORD=postgres FUZZTIME=5m)
endif
	go test -v -run "^$$" -fuzz FuzzCheckCondition -fuzztime $(FUZZTIME) -parallel 1 $(STEP1A_PKG)

# Order 43: schema lock across server instances, DDL time limits (waits ~20s), kill switch, prod check
test-step1a-lock: ## Order 43: lock across instances, time limits, kill switch (Postgres)
	go test $(STEP1A_FLAGS) $(STEP1A_PKG) -run "TestSchemaLock|TestSchemaChange_TimeLimits|TestSchemaGuards_KillSwitch|TestKillSwitch"
	go test -v -count=1 ./tests/services/core/ -run "DDL|TimesOut|IsSchemaChangeTimeout|SetsLimitsFirst"
	go test -v -count=1 ./tests/app/ -run "OpenPublicAPI"

# ============================================================================
# Docker Management Commands
# ============================================================================

# Start all services
up:
	@echo "Starting all SereniBase services..."
	@docker compose -f $(COMPOSE_FILE) up -d
	@echo ""
	@echo "Services started! Access:"
	@echo "  Frontend:  http://localhost:5050"
	@echo "  Backend:   http://localhost:8080"
	@echo "  RustFS:     http://localhost:9001"
	@echo ""

# Stop services (keep data)
down:
	@echo "Stopping all services (preserving data)..."
	@docker compose -f $(COMPOSE_FILE) down
	@echo "Services stopped. Data volumes preserved."

# Stop services and remove volumes (clean slate)
down-all:
	@echo "Stopping all services and removing volumes..."
	@docker compose -f $(COMPOSE_FILE) down -v
	@echo "Services stopped and all data removed."

# Restart all services
restart:
	@echo "Restarting all services..."
	@docker compose -f $(COMPOSE_FILE) restart
	@echo "All services restarted."

# View logs
logs:
	@docker compose -f $(COMPOSE_FILE) logs -f

# Show running services
ps:
	@docker compose -f $(COMPOSE_FILE) ps

# Show detailed service status
status:
	@echo "========================================================================"
	@echo "                    SERENIBASE SERVICE STATUS"
	@echo "========================================================================"
	@echo ""
	@docker compose -f $(COMPOSE_FILE) ps --format "table {{.Name}}\t{{.Status}}\t{{.Ports}}"
	@echo ""
	@echo "To view logs: make logs"
	@echo ""

# ============================================================================
# Cleanup Commands
# ============================================================================

# Stop and remove containers (keep volumes)
clean:
	@echo "Cleaning up containers..."
	@docker compose -f $(COMPOSE_FILE) down
	@echo "Containers removed. Volumes preserved."

# Full cleanup: containers + volumes + images
clean-all:
	@echo "========================================================================"
	@echo "                    FULL CLEANUP WARNING"
	@echo "========================================================================"
	@echo ""
	@echo "This will remove:"
	@echo "  - All containers"
	@echo "  - All volumes (DATABASE DATA WILL BE LOST)"
	@echo "  - All built images"
	@echo ""
ifeq ($(OS),Windows_NT)
	@powershell -Command "$$response = Read-Host 'Are you sure? Type YES to continue'; if ($$response -ne 'YES') { Write-Host 'Cleanup cancelled.'; exit 1 }"
else
	@read -p "Are you sure? Type YES to continue: " response; \
	if [ "$$response" != "YES" ]; then \
		echo "Cleanup cancelled."; \
		exit 1; \
	fi
endif
	@echo ""
	@echo "Stopping all services..."
	@docker compose -f $(COMPOSE_FILE) down -v
	@echo ""
	@echo "Removing built images..."
	@docker compose -f $(COMPOSE_FILE) down --rmi local
	@echo ""
	@echo "Full cleanup complete!"
	@echo ""
	@echo "To start fresh, run: make setup"
	@echo ""

