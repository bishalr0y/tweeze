package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/github/githubtest"
	"github.com/bishalr0y/tweeze/internal/tui"
)

// harness runs the CLI against the fake GitHub with a controllable environment.
type harness struct {
	t      *testing.T
	srv    *githubtest.Server
	tty    bool // stderr is a terminal
	ttyOut bool // stdout is a terminal
	env    map[string]string
	repo   *githubtest.Repo
	cwd    string // what the CLI sees as the working directory

	interactive bool          // stdin and stdout are terminals
	tuiRuns     []tui.Options // every call of RunTUI
	tuiErr      error         // what RunTUI returns
	recent      []string      // the recently opened repositories
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	repo.Commit("main", map[string]string{"d/a.txt": "A", "d/b.txt": "BB", "d/sub/c.txt": "CCC"})
	return &harness{t: t, srv: srv, env: map[string]string{}, repo: repo, cwd: t.TempDir()}
}

// project creates a git repository to work in and makes it the working
// directory (for the CLI and for the process, so relative paths agree).
func (h *harness) project() string {
	h.t.Helper()
	dir := h.t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		h.t.Fatal(err)
	}
	h.cd(dir)
	return dir
}

// cd changes the working directory seen by the CLI and by the process.
func (h *harness) cd(dir string) {
	h.t.Helper()
	h.cwd = dir
	h.t.Chdir(dir)
}

// run executes the CLI and returns stdout, stderr and the exit code.
func (h *harness) run(args ...string) (string, string, int) {
	h.t.Helper()
	return h.runCtx(context.Background(), args...)
}

func (h *harness) runCtx(ctx context.Context, args ...string) (string, string, int) {
	h.t.Helper()
	var out, errOut bytes.Buffer
	getenv := func(k string) string { return h.env[k] }
	env := Env{
		Out: &out, Err: &errOut,
		Getwd:       func() (string, error) { return h.cwd, nil },
		Interactive: func() bool { return h.interactive },
		RunTUI: func(_ context.Context, o tui.Options) error {
			h.tuiRuns = append(h.tuiRuns, o)
			return h.tuiErr
		},
		Getenv:      getenv,
		RecentRepos: func() []string { return h.recent },
		IsTerminal: func(w io.Writer) bool {
			return (h.tty && w == io.Writer(&errOut)) || (h.ttyOut && w == io.Writer(&out))
		},
		ResolveToken: func(flag string) (string, github.TokenSource) {
			return github.ResolveTokenWith(flag, github.AuthEnv{
				Getenv:      getenv,
				GHAuthToken: func() (string, error) { return "", errors.New("gh not installed") },
			})
		},
		NewClient: func(cfg ClientConfig) *github.Client {
			o := h.srv.Options(cfg.Token)
			o.Logf = cfg.Logf
			return github.New(o)
		},
	}
	code := ExecuteContext(ctx, args, env)
	return out.String(), errOut.String(), code
}

var elapsed = regexp.MustCompile(`in \d+(\.\d)?m?s`)

// normalize replaces the variable elapsed time so output can be compared exactly.
func normalize(s string) string { return elapsed.ReplaceAllString(s, "in <t>") }

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

// write creates a file (and its directories) with the given content.
func write(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// tree returns every file under dir as slash-separated relative path -> content.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		out[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return out
}

func contextCancelled() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx, cancel
}
