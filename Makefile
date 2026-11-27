# money-money: run `make` (or `make help`) to see the targets.
#
# Recipes avoid shell-specific syntax so they behave the same with sh (Linux, macOS) and
# cmd.exe (Windows, whichever terminal make is started from).

COMPOSE := docker compose -f deploy/docker-compose.yml

ifeq ($(OS),Windows_NT)
# Without a POSIX shell on PATH, make would try to run built-ins like `echo` as programs.
SHELL := cmd.exe
.SHELLFLAGS := /c
BLANK := echo.
# The race detector needs cgo (a C compiler), which a stock Windows machine lacks; CI runs it.
RACE ?=
else
BLANK := echo
RACE ?= -race
endif

.DEFAULT_GOAL := help
.PHONY: help demo up down clean logs ps seed reconcile \
        test test-large e2e web-install web-dev web-test lint fmt tidy generate build run \
        bank-outage bank-stale bank-restore bank-rates

help:
	@echo money-money targets
	@$(BLANK)
	@echo   Run it
	@echo     make demo          build and start everything, load demo data, print the URLs
	@echo     make up            build and start postgres, mock bank, api and web
	@echo     make seed          load demo data (safe to repeat: requests are idempotent)
	@echo     make logs          follow the logs
	@echo     make ps            show the containers
	@echo     make down          stop everything (data is kept)
	@echo     make clean         stop everything and delete the data
	@$(BLANK)
	@echo   Operate it
	@echo     make reconcile     check every ledger invariant against the live database
	@echo     make bank-outage   make the mock national bank fail
	@echo     make bank-stale    make it publish 48h-old rates
	@echo     make bank-restore  make it healthy again
	@echo     make bank-rates RATES=USD=1.20,JPY=150
	@$(BLANK)
	@echo   Develop it
	@echo     make test          Go unit and integration tests (needs Docker)
	@echo     make test-large    the same plus the 1,000,000-entry index check
	@echo     make web-test      UI unit tests
	@echo     make e2e           browser tests against the running stack (make up first)
	@echo     make web-dev       UI dev server on :5173 (proxies /v1 to the api on :8080)
	@echo     make generate      regenerate API code from api/openapi.yaml
	@echo     make lint / fmt / tidy / build / run

# --- run -------------------------------------------------------------------------------------

demo: up seed
	@$(BLANK)
	@echo   UI:          http://localhost:3000
	@echo   API:         http://localhost:8080/v1/accounts
	@echo   Metrics:     http://localhost:8080/metrics
	@echo   Mock bank:   http://localhost:18090/rates

up:
	$(COMPOSE) up -d --build

down:
	$(COMPOSE) down

clean:
	$(COMPOSE) down -v

logs:
	$(COMPOSE) logs -f

ps:
	$(COMPOSE) ps

# Runs inside the api container, so it needs nothing installed locally.
seed:
	$(COMPOSE) exec -T api seed

reconcile:
	$(COMPOSE) exec -T api reconcile

bank-outage:
	$(COMPOSE) exec -T nbank-mock nbank-mock ctl outage on

bank-stale:
	$(COMPOSE) exec -T nbank-mock nbank-mock ctl stale -48h

bank-restore:
	$(COMPOSE) exec -T nbank-mock nbank-mock ctl restore

bank-rates:
	$(COMPOSE) exec -T nbank-mock nbank-mock ctl rates $(RATES)

# --- develop ---------------------------------------------------------------------------------

test:
	go test $(RACE) -count=1 ./...

test-large: export LARGE_TESTS = 1
test-large:
	go test -count=1 -timeout 15m ./...

web-install:
	cd web && npm ci

web-test: web-install
	cd web && npm test

web-dev: web-install
	cd web && npm run dev

e2e: web-install
	cd web && npm run e2e

lint:
	golangci-lint run

fmt:
	gofmt -w cmd internal migrations

tidy:
	go mod tidy

generate:
	go generate ./...
	cd web && npm run generate

build:
	go build -o bin/ ./cmd/...

run:
	go run ./cmd/api
