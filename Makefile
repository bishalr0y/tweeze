MODULE  := github.com/bishalr0y/tweeze
VERSION ?= dev
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w \
	-X $(MODULE)/internal/version.Version=$(VERSION) \
	-X $(MODULE)/internal/version.Commit=$(COMMIT) \
	-X $(MODULE)/internal/version.Date=$(DATE)

.PHONY: build test lint

build:
	go build -ldflags "$(LDFLAGS)" -o tweeze ./cmd/tweeze

test:
	go test -race ./...

lint:
	go vet ./...
	golangci-lint run
