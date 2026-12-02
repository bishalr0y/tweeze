# AGENTS.md

Conventions for anyone (human or agent) working on tweeze, a Go CLI + TUI that pulls parts of GitHub repos onto disk and keeps them in sync with upstream.

## Layout

| Path | Responsibility |
|---|---|
| `cmd/tweeze` | Wiring only: calls `cli.Execute`. No other logic. |
| `internal/source` | Parse `<source>` strings and URLs into `Source{Owner, Repo, Ref, Path}`. |
| `internal/github` | HTTP client, auth chain, retries, rate limits, API calls. |
| `internal/fetch` | Download engine: worker pool, atomic writes, emits `Event` values. |
| `internal/lock` | `tweeze.lock` read/write and status computation. |
| `internal/cli` | Cobra commands and plain-text rendering of engine events. |
| `internal/tui` | Bubble Tea app. |
| `internal/version` | Build metadata injected via ldflags. |

## Rules

- **`cli` and `tui` are thin front-ends over the same engine.** All GitHub, download and lockfile logic lives in `source`/`github`/`fetch`/`lock` and is tested there. Front-ends only translate user input into engine calls and engine events into output.
- All errors and warnings go to **stderr**; stdout carries only results.
- Never use `http.Get` or `http.DefaultClient`. Always use the shared client with timeouts.
- Never leave partial files: write to a temp file, then `os.Rename`. Check `Close` errors.
- Build API and raw URLs by `url.PathEscape`-ing **each path segment**.
- Tests must not hit the real network. Use the fake GitHub server (`internal/github/githubtest`, added in a later issue).
- `docs/PLAN.md` is a private planning doc and must **never be committed** (it is in `.gitignore`).

## Stack

Go (latest stable), `spf13/cobra`, `charmbracelet/bubbletea` + `bubbles` + `lipgloss`, `charmbracelet/glamour`, `alecthomas/chroma`, `BurntSushi/toml`, goreleaser, `charmbracelet/vhs`. The GitHub client is hand-rolled over `net/http`.

## Workflow

- One branch per issue (`issue-<n>-<slug>`), one PR per issue. The PR description says `Closes #<n>` and states how each acceptance criterion was verified.
- `make build`, `make test` (`go test -race ./...`), `make lint` (`go vet` + `golangci-lint`) must pass; CI runs lint on Linux and tests on Linux and Windows.
- Issues labelled `blocked` must not be started until their blockers are closed.
