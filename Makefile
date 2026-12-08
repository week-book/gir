SHELL := /bin/sh
BINARY  ?= gir
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build test cover lint check vendor hooks clean

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(BINARY) ./cmd/gir

test:
	go test ./...

cover:
	go test -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out

lint:
	golangci-lint run

check: lint test build

vendor:
	go mod tidy
	go mod vendor

hooks:
	git config core.hooksPath .githooks

clean:
	rm -rf bin coverage.out
