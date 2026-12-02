package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/github/githubtest"
)

// harness runs the CLI against the fake GitHub with a controllable environment.
type harness struct {
	t    *testing.T
	srv  *githubtest.Server
	tty  bool
	env  map[string]string
	repo *githubtest.Repo
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	repo.Commit("main", map[string]string{"d/a.txt": "A", "d/b.txt": "BB", "d/sub/c.txt": "CCC"})
	return &harness{t: t, srv: srv, env: map[string]string{}, repo: repo}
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
		Getenv:     getenv,
		IsTerminal: func(w io.Writer) bool { return h.tty && w == io.Writer(&errOut) },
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
