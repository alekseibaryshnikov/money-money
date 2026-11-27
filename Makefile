COMPOSE := docker compose -f deploy/docker-compose.yml

.PHONY: build test lint fmt up down run tidy generate bank-outage bank-stale bank-restore bank-rates

build:
	go build -o bin/ ./cmd/...

test:
	go test -race -count=1 ./...

lint:
	golangci-lint run

fmt:
	gofmt -w .

tidy:
	go mod tidy

generate:
	go generate ./...

up:
	$(COMPOSE) up -d --build

down:
	$(COMPOSE) down

run:
	go run ./cmd/api

# Make the mock national bank misbehave, to watch cross-currency transfers fail closed.
bank-outage:
	$(COMPOSE) exec nbank-mock /nbank-mock ctl outage on

bank-stale:
	$(COMPOSE) exec nbank-mock /nbank-mock ctl stale -48h

bank-restore:
	$(COMPOSE) exec nbank-mock /nbank-mock ctl restore

# usage: make bank-rates RATES=USD=1.20,JPY=150
bank-rates:
	$(COMPOSE) exec nbank-mock /nbank-mock ctl rates $(RATES)
