# tweeze

Pull **parts** of GitHub repositories (a folder, a single file) onto disk, from the terminal.

```console
$ tweeze get vercel/next.js/examples/with-tailwindcss
→ vercel/next.js @ canary (3f9c2a1)  examples/with-tailwindcss
  14 files, 182 KB → ./with-tailwindcss
  ████████████████████████████░░  12/14  156 KB
✓ 14 files downloaded in 1.2s
```

- **No clone, no setup.** Downloads only what you ask for, in parallel, straight from GitHub.
- **Private repos just work.** tweeze reuses your `gh` login or `GITHUB_TOKEN`.
- **Safe by default.** Files are written atomically and verified against git's own hashes; existing files are never overwritten unless you say so.

> **Status:** v0.1.0 is the plain CLI (`get`, `auth status`). A terminal browser for picking files, and tracking downloads so they can be updated when upstream changes, are on the way.

## Install

**Homebrew** (macOS and Linux)

```sh
brew install bishalr0y/bishalr0y/tweeze
```

**Go**

```sh
go install github.com/bishalr0y/tweeze/cmd/tweeze@latest
```

**Binaries** for Linux, macOS and Windows (amd64 and arm64) are attached to every [release](https://github.com/bishalr0y/tweeze/releases).

## Usage

```sh
tweeze get <source> [-o <dest>] [--force]
```

### Sources

| Form | Example |
|---|---|
| Whole repo | `owner/repo` |
| Folder or file | `owner/repo/path/to/dir` |
| At a branch, tag or commit | `owner/repo/path@v1.2.0` (the ref may contain `/`: `owner/repo/src@feature/foo`) |
| Repo URL | `https://github.com/owner/repo` |
| Tree / blob URL | `https://github.com/owner/repo/tree/<ref>/path`, `https://github.com/owner/repo/blob/<ref>/file` |
| Raw URL | `https://raw.githubusercontent.com/owner/repo/<ref>/path` |

Without a ref, the repository's default branch is used. Branch names containing `/` work in URLs too (`/tree/feature/foo/src`).

### Where it goes: `-o`

One rule, everywhere:

- **Source is a file:** `-o` is the destination file. If it names an existing directory, or ends in `/`, the file is written inside it under its original name.
- **Source is a folder:** `-o` is the destination directory; the contents go inside it.
- **No `-o`:** the source's base name in the current directory (`owner/repo/examples/foo` → `./foo`; the repo root → `./repo`).

Parent directories are created as needed. tweeze **refuses to overwrite** existing files (and says which) unless you pass `--force`. Flags can go before or after the source.

```sh
tweeze get owner/repo/docs                       # → ./docs
tweeze get owner/repo/docs -o site/docs          # → ./site/docs
tweeze get owner/repo/README.md -o notes/        # → ./notes/README.md
tweeze get https://github.com/owner/repo/blob/main/LICENSE -o ./LICENSE.upstream
tweeze get owner/repo/path@v1.2.0 -o vendor/thing --force
```

### Output

On a terminal you get a live progress bar. Piped, in CI, or with `--no-color` / `NO_COLOR`, you get plain text: one line per file and a summary. Results go to stdout; errors, warnings and `-v` logs go to stderr, and a failure exits non-zero.

Things tweeze can't copy are skipped or flagged, not silently mangled: git submodules are skipped with a warning, symlinks are created on macOS/Linux (skipped with a warning on Windows), and Git LFS pointer files are written as-is with a warning (LFS content is not downloaded).

### Global flags

| Flag | |
|---|---|
| `--token <token>` | GitHub token (overrides everything below) |
| `-v`, `--verbose` | show the token source and every HTTP request (never the token) |
| `--no-color` | plain output, no progress bar |
| `-j`, `--jobs N` | parallel downloads (default 8) |

## Authentication

tweeze looks for a token in this order and uses the first it finds:

1. `--token`
2. `GITHUB_TOKEN`, then `GH_TOKEN`
3. `gh auth token` (your [GitHub CLI](https://cli.github.com) login)
4. none: anonymous requests, limited by GitHub to **60 per hour**, public repos only

```sh
tweeze auth status
```

```console
Token source: gh auth token
User:         octocat
Rate limit:   4948/5000 requests remaining, resets at 13:48:27 IST (in 21m18s)
```

Run `gh auth login` or set `GITHUB_TOKEN` to lift the anonymous limit and reach private repositories. For a fine-grained token, read-only access to **Contents** and **Metadata** of the repositories you need is enough.

## Development

```sh
make build   # ./tweeze
make test    # go test -race ./...
make lint    # go vet + golangci-lint
```

Tests run against an in-memory fake of GitHub and never touch the network.

## License

MIT, see [LICENSE](LICENSE).
