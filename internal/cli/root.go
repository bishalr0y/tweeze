// Package cli contains the cobra commands. It is a thin front-end over the engine packages.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/spf13/cobra"

	"github.com/bishalr0y/tweeze/internal/github"
)

// GlobalOptions holds the values of the persistent flags shared by every command.
type GlobalOptions struct {
	Token   string
	Verbose bool
	NoColor bool
	Jobs    int
}

// app is what every command closes over.
type app struct {
	env  Env
	opts *GlobalOptions
	out  io.Writer // stdout: results only
	err  io.Writer // stderr: errors, warnings, live UI, -v logs
}

// color reports whether decorated terminal output is allowed.
func (a *app) color() bool {
	return !a.opts.NoColor && a.env.Getenv("NO_COLOR") == ""
}

// client resolves the token and builds a GitHub client. With -v it reports the
// token source and every HTTP request on stderr (never the token).
func (a *app) client() (*github.Client, string, github.TokenSource) {
	token, src := a.env.ResolveToken(a.opts.Token)
	cfg := ClientConfig{Token: token}
	if a.opts.Verbose {
		_, _ = fmt.Fprintf(a.err, "using token from: %s\n", src)
		cfg.Logf = func(format string, args ...any) {
			_, _ = fmt.Fprintf(a.err, "  "+format+"\n", args...)
		}
	}
	return a.env.NewClient(cfg), token, src
}

// NewRootCmd builds the root command.
func NewRootCmd(env Env) *cobra.Command {
	opts := &GlobalOptions{}
	a := &app{env: env, opts: opts, out: env.Out, err: &syncWriter{w: env.Err}}

	root := &cobra.Command{
		Use:   "tweeze",
		Short: "Pull parts of GitHub repositories onto disk and keep them in sync",
		Long: `tweeze pulls parts of GitHub repositories (files, folders) onto disk and,
optionally, keeps them in sync with upstream.`,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// In a terminal, bare "tweeze" opens the repository prompt;
			// otherwise (pipes, CI) it prints help.
			if a.interactive() {
				return interrupted(a.runTUI(cmd.Context(), ""))
			}
			return cmd.Help()
		},
	}
	root.SetOut(env.Out)
	root.SetErr(env.Err)

	pf := root.PersistentFlags()
	pf.StringVar(&opts.Token, "token", "", "GitHub token (overrides GITHUB_TOKEN, GH_TOKEN and gh)")
	pf.BoolVarP(&opts.Verbose, "verbose", "v", false, "verbose output")
	pf.BoolVar(&opts.NoColor, "no-color", false, "disable colored output and progress bars")
	pf.IntVarP(&opts.Jobs, "jobs", "j", 8, "number of parallel downloads")

	root.AddCommand(newVersionCmd(), newGetCmd(a), newAddCmd(a), newBrowseCmd(a), newRemoveCmd(a), newStatusCmd(a), newDiffCmd(a), newUpdateCmd(a), newAuthCmd(a))
	return root
}

// exitCodeError makes the process exit with a code without printing an error
// message (the command has already reported what it wanted to).
type exitCodeError struct{ code int }

func (e *exitCodeError) Error() string { return fmt.Sprintf("exit status %d", e.code) }

// colorOut reports whether stdout is a terminal that may show colors.
func (a *app) colorOut() bool {
	return a.color() && a.env.IsTerminal(a.env.Out)
}

// Execute runs the CLI with the real environment and returns the process exit
// code. Ctrl-C cancels running downloads cleanly. Errors are written to
// errOut; stdout carries only results.
func Execute(args []string, out, errOut io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return ExecuteContext(ctx, args, DefaultEnv(out, errOut))
}

// ExecuteContext is Execute with an explicit context and Env.
func ExecuteContext(ctx context.Context, args []string, env Env) int {
	root := NewRootCmd(env)
	root.SetArgs(args)
	if err := root.ExecuteContext(ctx); err != nil {
		var ec *exitCodeError
		if errors.As(err, &ec) {
			return ec.code
		}
		_, _ = fmt.Fprintln(env.Err, "error:", err)
		return 1
	}
	return 0
}
