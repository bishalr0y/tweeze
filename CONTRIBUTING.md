# Contributing to tweeze

Thanks for helping. This is the short version; [AGENTS.md](AGENTS.md) has the full rules and the layout of the code.

## Set up

You need Go (see `go.mod` for the version) and `golangci-lint` (v2).

```sh
make build   # ./tweeze
make test    # go test -race ./...
make lint    # go vet + golangci-lint
```

`make lint test` must pass before a pull request; CI runs lint on Linux and tests on Linux and Windows.

## How the code is organised

`cli` (commands) and `tui` (the terminal browser) are **thin front-ends** over the same engine: `source` (parse `<source>`), `github` (HTTP client, auth, API), `fetch` (download engine), `lock` (`tweeze.lock`, status, update, tracking). Logic goes in the engine and is tested there; a front-end only turns input into engine calls and engine events into output. Errors and warnings go to stderr, results to stdout.

## Tests never touch the network

Everything runs against an in-memory fake of GitHub, `internal/github/githubtest`. It serves the same REST and raw endpoints the client uses, including pagination, truncated trees, private repositories, rate limits and failures:

```go
srv := githubtest.New(t)
srv.AddRepo("o", "r").Apply("main",
    githubtest.File("README.md", "# hi"),
    githubtest.File("src/main.go", "package main"),
)
client := srv.Client("a-token")   // a *github.Client pointed at the fake
```

`srv.FailNext`, `srv.RateLimited`, `srv.TruncateTrees`, `srv.Requests()` and `srv.Count` let a test break things or check what was requested. A test that reaches the real network is a bug. Manual checks against real GitHub belong in the pull request description, not in the test suite.

## Golden files (the TUI screens)

The terminal screens are tested by comparing 80×24 text with files in `internal/tui/testdata/*.golden`. After an intended change to a screen, regenerate them and **read the diff**:

```sh
go test ./internal/tui/... -update
git diff internal/tui/testdata
```

## Demos

The GIFs in the README are recorded from the tapes in `demo/` with [vhs](https://github.com/charmbracelet/vhs):

```sh
brew install vhs                      # also needs ttyd and ffmpeg
make demo                             # every tape; or: make demo TAPES=demo/track.tape
```

`make demo` runs this checkout's build and needs a GitHub token (`GITHUB_TOKEN` or `gh auth login`). The auth demo also needs a private repository of your own (`DEMO_REPO=you/private-demo DEMO_FILE=config.example.env make demo`); without `DEMO_REPO` that tape is skipped. It shrinks the palette until each GIF is under 5 MB. Only re-record a GIF when the thing it shows changed.

## Conventions

- One branch and one pull request per issue (`issue-<n>-<slug>`); the description says `Closes #<n>` and how each acceptance criterion was verified.
- Never use `http.Get` or `http.DefaultClient`; use the shared client. A test enforces it.
- Write files to a temp file and `os.Rename` them; never leave a partial file.
- Build API and raw URLs by escaping each path segment.
- `docs/PLAN.md` is a private planning document and is never committed.
