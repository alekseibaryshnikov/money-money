.PHONY: build test lint fmt up down run tidy generate

build:
	go build -o bin/api ./cmd/api

test:
	go test -race -count=1 ./...

lint:
	golangci-lint run

fmt:
	gofmt -w .

tidy:
	go mod tidy

up:
	docker compose -f deploy/docker-compose.yml up -d --build

down:
	docker compose -f deploy/docker-compose.yml down

run:
	go run ./cmd/api

generate:
	go generate ./...
