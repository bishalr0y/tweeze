MODULE  := github.com/bishalr0y/tweeze
VERSION ?= dev
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w \
	-X $(MODULE)/internal/version.Version=$(VERSION) \
	-X $(MODULE)/internal/version.Commit=$(COMMIT) \
	-X $(MODULE)/internal/version.Date=$(DATE)

.PHONY: build test lint demo

build:
	go build -ldflags "$(LDFLAGS)" -o tweeze ./cmd/tweeze

test:
	go test -race ./...

lint:
	go vet ./...
	golangci-lint run

# demo re-records demo/browse.gif from demo/browse.tape. It needs vhs (with ttyd
# and ffmpeg) and a GitHub token, in GITHUB_TOKEN or through `gh auth login`.
# The tape runs this checkout's build, not whatever tweeze is installed.
demo: build
	PATH="$(CURDIR):$$PATH" vhs demo/browse.tape
