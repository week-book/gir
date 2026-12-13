SHELL := /bin/sh
BINARY  ?= gir
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build test test-docker cover lint check docs release-check snapshot vendor hooks clean

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(BINARY) ./cmd/gir

test:
	go test ./...

# Интеграционный тест up/down на настоящем docker (нужен docker compose v2; без него тест пропускается).
test-docker:
	go test -tags docker -count=1 -run TestDockerUpDown ./internal/cli/

cover:
	go test -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out

lint:
	golangci-lint run

check: lint test build

# Справочник команд docs/commands.md создаётся из описаний cobra; тест проверяет, что файл актуален.
docs:
	go run ./cmd/gendocs > docs/commands.md

# Проверка конфигурации релиза и локальная сборка всех платформ без публикации (нужен goreleaser v2).
release-check:
	goreleaser check

snapshot:
	goreleaser release --snapshot --clean

vendor:
	go mod tidy
	go mod vendor

hooks:
	git config core.hooksPath .githooks

clean:
	rm -rf bin coverage.out
