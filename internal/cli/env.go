package cli

import (
	"context"
	"io"
	"os"
	"sync"

	"golang.org/x/term"

	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/tui"
)

// ClientConfig is what commands ask the Env for when they need a GitHub client.
type ClientConfig struct {
	Token string
	// Logf receives one line per HTTP attempt (set for -v).
	Logf func(format string, args ...any)
}

// Env is everything the commands depend on outside their own arguments, so
// tests can replace it: output streams, environment, terminal detection, token
// lookup and the GitHub client.
type Env struct {
	Out, Err     io.Writer
	Getwd        func() (string, error)
	Getenv       func(string) string
	IsTerminal   func(io.Writer) bool
	ResolveToken func(flag string) (string, github.TokenSource)
	NewClient    func(ClientConfig) *github.Client
	// Interactive reports whether stdin and stdout are both terminals, i.e.
	// whether the TUI can run.
	Interactive func() bool
	// RunTUI runs the terminal UI until the user quits.
	RunTUI func(ctx context.Context, opts tui.Options) error
	// RecentRepos lists the repositories opened recently in the TUI, for
	// shell completion. Nil means none.
	RecentRepos func() []string
}

// DefaultEnv is the real environment. The GitHub URLs can be redirected with
// TWEEZE_API_URL and TWEEZE_RAW_URL (used by tests and for debugging).
func DefaultEnv(out, errOut io.Writer) Env {
	return Env{
		Out:          out,
		Err:          errOut,
		Getwd:        os.Getwd,
		Getenv:       os.Getenv,
		IsTerminal:   isTerminal,
		ResolveToken: github.ResolveToken,
		Interactive: func() bool {
			return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
		},
		RunTUI: tui.Run,
		RecentRepos: func() []string {
			p, err := tui.DefaultRecentPath()
			if err != nil {
				return nil
			}
			return tui.NewRecentFile(p).List()
		},
		NewClient: func(cfg ClientConfig) *github.Client {
			return github.New(github.Options{
				BaseURL: os.Getenv("TWEEZE_API_URL"),
				RawURL:  os.Getenv("TWEEZE_RAW_URL"),
				Token:   cfg.Token,
				Logf:    cfg.Logf,
			})
		},
	}
}

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// syncWriter serialises writes, since download workers log concurrently.
type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}
