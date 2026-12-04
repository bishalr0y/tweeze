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

# demo re-records the GIFs from the tapes in demo/ (demo/browse.tape gives
# demo/browse.gif, and so on). To record one: make demo TAPES=demo/track.tape.
# It needs vhs (with ttyd and ffmpeg) and a GitHub token, in GITHUB_TOKEN or
# through `gh auth login`. The tapes run this checkout's build, not whatever
# tweeze is installed. vhs records video, and ffmpeg makes the GIF from it: 15
# frames a second, 1200 pixels wide, one palette fitted to the whole recording
# and no dithering, which keeps terminal text sharp. GitHub shows README images
# up to 5 MB, and a recording's size varies a little from run to run, so the
# palette starts at 96 colours and is cut down in steps until the GIF fits.
# demo/auth.tape needs a private repository of your own: see the tape's header.
TAPES ?= $(wildcard demo/*.tape)
GIF_MAX_BYTES ?= 5000000

demo: build
	@set -e; for tape in $(TAPES); do \
		name=$${tape%.tape}; \
		if [ "$$name" = demo/auth ] && [ -z "$$DEMO_REPO" ]; then \
			echo "skipping $$tape: set DEMO_REPO (a private repository you can read) to record it"; continue; \
		fi; \
		echo "recording $$tape"; \
		PATH="$(CURDIR):$$PATH" vhs $$tape; \
		for colors in 96 80 64 48; do \
			ffmpeg -v error -y -i $$name.mp4 -vf "fps=15,scale=1200:-1:flags=lanczos,split[a][b];[a]palettegen=stats_mode=diff:max_colors=$$colors[p];[b][p]paletteuse=dither=none:diff_mode=rectangle" $$name.gif; \
			size=$$(wc -c < $$name.gif); echo "$$name.gif: $$size bytes ($$colors colours)"; \
			if [ $$size -lt $(GIF_MAX_BYTES) ]; then break; fi; \
		done; \
		rm $$name.mp4; \
		test $$size -lt $(GIF_MAX_BYTES); \
	done
