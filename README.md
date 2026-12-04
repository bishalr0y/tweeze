<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/logo-dark.svg">
    <img alt="tweeze" src="assets/logo-light.svg" height="84">
  </picture>
</h1>

<p align="center">Pull <b>parts</b> of GitHub repositories (a folder, a single file) onto disk, from the terminal.</p>

![Browsing vercel/next.js in tweeze: jump to a folder, preview its README, pick three files, download them](demo/browse.gif)

- **Browse and pick.** `tweeze browse owner/repo` opens the repository in your terminal: search every file, preview markdown and highlighted code, pick what you want, press `d`.
- **Or just get it.** `tweeze get owner/repo/path` downloads a folder or file in one command, in parallel, with no clone and no setup.
- **Private repos just work.** tweeze reuses your `gh` login or `GITHUB_TOKEN`. Files are written atomically and verified against git's own hashes; existing files are never overwritten unless you say so.

```console
$ tweeze get vercel/next.js/examples/blog-starter@v15.0.0
→ vercel/next.js @ v15.0.0 (51bfe3c)  examples/blog-starter
  53 files, 355 KB → ./blog-starter
  ████████████████████████████░░  45/53  301 KB
✓ 53 files downloaded in 2.9s
```

**And keep it up to date.** `tweeze add` is `get` plus a record in `tweeze.lock`, so later `tweeze status` shows what changed upstream and `tweeze update` pulls it in without touching your own edits. See [Track and update](#track-and-update).

## Install

**Homebrew** (macOS and Linux)

```sh
brew install bishalr0y/tap/tweeze
```

**Go**

```sh
go install github.com/bishalr0y/tweeze/cmd/tweeze@latest
```

**Binaries** for Linux, macOS and Windows (amd64 and arm64) are attached to every [release](https://github.com/bishalr0y/tweeze/releases).

## The terminal browser

```sh
tweeze browse vercel/next.js            # or: tweeze browse vercel/next.js@v15.0.0
tweeze                                  # in a terminal: a prompt, with recent repositories listed
```

Any [source](#sources) works, and a path opens the browser in that folder. It needs an interactive terminal; use `get` in scripts.

| Key | Does |
|---|---|
| `↑` `↓` / `j` `k` | move (`pgup` `pgdn` page, `g` `G` first / last) |
| `enter` `→` `l` | open the folder (on `..`: go up) |
| `←` `h` `backspace` | up one folder |
| `space` | select or unselect (a folder selects everything in it) |
| `/` | filter **every file in the repository**, fuzzy; `enter` jumps to the match, `space` selects it, `esc` clears |
| `tab` | move focus to the preview, where `↑` `↓` scroll; `tab` or `esc` goes back |
| `shift+↑` `shift+↓`, `ctrl+d` `ctrl+u` | scroll the preview without leaving the list |
| `b` | switch branch or tag (fuzzy; type any ref or commit and press `enter`) |
| `d` | download the selection, or the item under the cursor if nothing is selected |
| `a` | the same, and **track** it in `tweeze.lock` so it can be updated later (one entry per selected item) |
| `?` | show every key |
| `esc` / `q` | back to the repository prompt / quit |

The preview renders markdown, highlights code, and says `binary` or `large file` instead of downloading those. Contents are fetched after the cursor rests for a moment and cached, so scrolling a long list costs nothing.

On `d` or `a` you choose the destination (prefilled like `get`; `tab` completes folder names). Several selected items keep their layout relative to their common folder. Existing files are listed first, and are replaced only if you press `o`. `esc` cancels a running download and leaves no partial files.

Tracking (`a`, or `ctrl+t` on the destination screen) does what `tweeze add` does: the files are recorded in `tweeze.lock`, which lives at the root of your git project. Several selected items become one entry each, a destination that is already tracked is refused unless you press `o`, and items that are tracked are marked `↻` in the browser. Check them later with `tweeze status`.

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

## Track and update

A copied folder goes stale. `tweeze add` downloads like `get` and also records where it came from in **`tweeze.lock`**, so you can see what changed upstream and pull it in later, without clobbering your own edits.

![tweeze add, then status, diff and update: an edited file is kept, upstream changes are applied](demo/track.gif)

```sh
tweeze add vercel/next.js/examples/hello-world -o templates/hello   # download and track
tweeze status                                                        # what changed, upstream and locally?
tweeze diff templates/hello                                          # see the changes
tweeze update                                                        # pull upstream in
tweeze remove templates/hello                                        # stop tracking (and delete what tweeze wrote)
```

In the terminal browser, `a` does the same as `add`, and tracked items are marked `↻`.

### `tweeze.lock`

A small TOML file at the root of your git project (or the nearest one above where you run the command). **Commit it**; change it with tweeze commands, not by hand. One `[[entry]]` per tracked download:

```toml
version = 1

[[entry]]
source = "vercel/next.js"                 # owner/repo
path   = "examples/hello-world"           # path in the repository ("" = the whole repo)
ref    = "canary"                         # what you asked for: a branch, tag or commit
commit = "0b5feeea1b98667a3c8872d5c4a1aceebc317c7f"   # what the ref was when you added or last updated
dest   = "templates/hello"                # where it lives, relative to this file
# kind = "file" for a single file, absent for a folder

[entry.files]                             # every file written -> its git blob hash at that commit
".gitignore"   = "8777267507c0eed1d543499a9dca179da99edc16"
"app/page.tsx" = "e85d5092c7c368601b26639036904566ba9bf6d4"
```

Because it records git's own hash of each file, tweeze can tell *your* edits from *upstream's* changes without keeping a copy of anything. Tracking a tag or commit never changes; tracking a branch follows it.

### `tweeze status`

Compares every entry with the latest upstream of its ref, and with the files on disk. Only metadata is fetched, never file contents. For each file that is not up to date it prints one line:

| | State | Meaning | `update` does |
|---|---|---|---|
| | *(nothing listed)* | up to date | nothing |
| `M` | upstream changed | changed upstream, untouched by you | rewrites it |
| `L` | locally modified | you edited or deleted it, upstream did not change | leaves it alone |
| `C` | conflict | changed on both sides | skips it and reports it |
| `+` | added upstream | a new file upstream | creates it |
| `-` | removed upstream | deleted upstream | deletes it, if you have not edited it |

Use `tweeze diff [<dest>]` for the changes themselves (from your copy to upstream, as a unified diff).

`status` exits 0 unless something could not be checked. **`tweeze status --exit-code`** also exits 1 when anything is not up to date, so a CI job can fail when vendored files drift:

```yaml
- run: go install github.com/bishalr0y/tweeze/cmd/tweeze@latest
- run: tweeze status --exit-code
  env:
    GITHUB_TOKEN: ${{ github.token }}   # lifts the anonymous rate limit
```

### `tweeze update` never loses your work

- A file you changed is **never overwritten or deleted** unless you pass `--force` (which makes the local files match upstream exactly).
- Conflicts are skipped and reported, with a pointer to `tweeze diff`. `update` then exits 1.
- Every file is written atomically and checked against its git hash; an entry that cannot be updated keeps its files and its lock entry, and the others carry on.
- `tweeze.lock` is saved once, at the end of the run.

```console
$ tweeze update
hello  51bfe3c → b0416fb
  ✓ .gitignore  updated
  – README.md  kept (local changes)
  ✓ next.config.ts  added
  ✓ package.json  updated
```

`tweeze update templates/hello` updates just that entry. Adding a destination that is already tracked needs `--force`, and a destination must be inside the directory that holds `tweeze.lock`.

## How tweeze compares

Other tools already copy a folder out of a GitHub repository. Here is what each does, taken from its own documentation (checked 2026-12-04; a "No" means its documentation describes no such feature).

| | **tweeze** | [degit](https://github.com/Rich-Harris/degit) | [download-directory.github.io](https://github.com/download-directory/download-directory.github.io) | [GitZip](https://gitzip.org/) | [`git sparse-checkout`](https://git-scm.com/docs/git-sparse-checkout) |
|---|---|---|---|---|---|
| Runs as | terminal program | terminal program | web page | browser extension | part of git |
| Browse in the terminal | **Yes**: `tweeze browse`, with filter and preview | No: with no arguments it only asks for a source and destination | No (browser) | No (browser) | No: you name the directories |
| Pick several files and folders | **Yes**: `space` in the browser | By typing paths: `--files a,b` | One folder per download | Yes: checkboxes | By directory names (`set DIR1 DIR2`; cone mode takes directories only) |
| Private repositories | Reuses your `gh` login or `GITHUB_TOKEN` | Falls back to an SSH clone (needs `git` and an SSH key) | Paste a token | A GitHub API token (its settings have a "Private" option) | Your git credentials |
| Track and update what you copied | **Yes**: `add`, `status`, `diff`, `update` | No | No | No | It is a git checkout, so `git pull` |
| One binary, nothing else to install | **Yes** | No: needs Node.js 20 or later | n/a | n/a | n/a: needs git |
| Avoids a full clone | **Yes**: fetches only the files you pick | No history, but it downloads the repository's tar snapshot | Yes: only that folder's files | Yes: only what you check | Partly: `--sparse` and `--filter` limit what is fetched and checked out, but it is still a git clone |
| Hosts | GitHub only | GitHub, GitLab, Bitbucket, Sourcehut, Gist | GitHub | GitHub | any git remote |

Where the others are the better choice: **degit** works with more hosts than GitHub and caches downloads so it can work offline; the **web tools** need nothing installed; **git** is already on your machine, gives you history and lets you commit back, and `tweeze` does not replace any of that. tweeze is for the case in between: you want *some files* from a GitHub repository, picked from a terminal, and you want to know later when they change upstream. Note that git's own documentation marks `git sparse-checkout` as experimental.

Sources: [degit README](https://github.com/Rich-Harris/degit#readme) and [USAGE](https://github.com/Rich-Harris/degit/blob/master/docs/USAGE.md), [download-directory.github.io README](https://github.com/download-directory/download-directory.github.io#readme), [gitzip.org](https://gitzip.org/) and the [extension's source](https://github.com/GitZip/chrome-extension/blob/master/popup.html), [git-sparse-checkout](https://git-scm.com/docs/git-sparse-checkout) and [git-clone](https://git-scm.com/docs/git-clone).

## Authentication

![A private repository fails with no login, then tweeze reuses the gh login and downloads it](demo/auth.gif)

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

## Command reference

Every command also has `--help` with examples. `<source>` is any of the [source forms](#sources).

| Command | What it does |
|---|---|
| `tweeze` | In a terminal: open the repository prompt (recent repositories listed). Otherwise: print help. |
| `tweeze browse <owner/repo[@ref]>` | Browse a repository in the terminal: filter, preview, pick, download, track. [Keys](#the-terminal-browser). |
| `tweeze get <source> [-o dest] [--force]` | Download a file or folder. Never overwrites without `--force`. |
| `tweeze add <source> [-o dest] [--force]` | `get`, and record it in `tweeze.lock`. `--force` also re-adds a tracked destination. |
| `tweeze status [--exit-code]` | What changed upstream and locally, per tracked file. `--exit-code`: exit 1 if anything is not up to date. |
| `tweeze diff [dest]` | Unified diff from your copy to upstream. |
| `tweeze update [dest...] [--force]` | Pull upstream in. `--force` makes the files match upstream exactly, discarding local changes. |
| `tweeze remove <dest> [--keep-files] [--force]` | Stop tracking and delete the files tweeze wrote. `--keep-files` keeps them; `--force` also deletes edited ones. |
| `tweeze auth status` | Which token is used, who it is, and the rate limit. |
| `tweeze completion bash\|zsh\|fish\|powershell` | Print the shell completion script. |
| `tweeze version` | Version, commit and build date. |

**Flags for every command**

| Flag | |
|---|---|
| `--token <token>` | GitHub token (overrides `GITHUB_TOKEN`, `GH_TOKEN` and `gh`) |
| `-v`, `--verbose` | show the token source and every HTTP request (never the token) |
| `--no-color` | plain output, no progress bar (`NO_COLOR` works too) |
| `-j`, `--jobs N` | parallel downloads (default 8) |

**Exit codes.** `0` success. `1` an error, or: `status --exit-code` found something not up to date, `update` skipped a conflict, `status` could not check an entry. Errors go to stderr; stdout carries only results.

**Environment.** `GITHUB_TOKEN`, `GH_TOKEN` (token), `NO_COLOR`, `TWEEZE_CONFIG_DIR` (where `recent.json` lives, instead of the user config directory).

## Shell completion and man pages

Homebrew installs both. Otherwise:

```sh
source <(tweeze completion zsh)       # also: bash, fish, powershell
```

Completion knows your tracked destinations (for `update`, `diff`, `remove`) and recently opened repositories, from local files only. Man pages (`man tweeze`) ship in the release archives.

## Development

```sh
make build   # ./tweeze
make test    # go test -race ./...
make lint    # go vet + golangci-lint
make demo    # re-record the GIFs in demo/ (needs vhs and a GitHub token)
```

Tests run against an in-memory fake of GitHub and never touch the network. See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

MIT, see [LICENSE](LICENSE).
