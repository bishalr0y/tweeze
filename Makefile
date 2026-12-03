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
# The tape runs this checkout's build, not whatever tweeze is installed. vhs
# records video, and ffmpeg makes the GIF from it: 15 frames a second, 1200
# pixels wide, one 96-colour palette fitted to the whole recording and no
# dithering, which keeps terminal text sharp. The GIF must stay under 5 MB (the
# last step fails if not; lower max_colors or the width).
demo: build
	PATH="$(CURDIR):$$PATH" vhs demo/browse.tape
	ffmpeg -v error -y -i demo/browse.mp4 -vf "fps=15,scale=1200:-1:flags=lanczos,split[a][b];[a]palettegen=stats_mode=diff:max_colors=96[p];[b][p]paletteuse=dither=none:diff_mode=rectangle" demo/browse.gif
	rm demo/browse.mp4
	@size=$$(wc -c < demo/browse.gif); echo "demo/browse.gif: $$size bytes"; test $$size -lt 5000000
