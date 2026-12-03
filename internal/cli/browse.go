package cli

import (
	"context"
	"errors"

	"github.com/spf13/cobra"

	"github.com/bishalr0y/tweeze/internal/tui"
)

func newBrowseCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "browse <owner/repo[@ref]>",
		Short: "Browse a repository in the terminal",
		Long: `Open a repository in an interactive terminal browser.

Accepts any <source> form: owner/repo, owner/repo@ref, owner/repo/path, or a
GitHub URL. A path opens the browser at that directory (for a file, at the
folder that contains it). Without an argument, "tweeze" on its own opens a
prompt for the repository, with the ones you opened recently listed below it.

Needs an interactive terminal. For scripts use "tweeze get".`,
		Example: `  tweeze browse vercel/next.js
  tweeze browse vercel/next.js@canary
  tweeze browse https://github.com/vercel/next.js/tree/canary/examples`,
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: a.completeRecentRepos,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !a.interactive() {
				return errors.New("browse needs an interactive terminal; use \"tweeze get\" in scripts")
			}
			return interrupted(a.runTUI(cmd.Context(), args[0]))
		},
	}
}

// interactive reports whether the TUI can run: stdin and stdout are terminals.
func (a *app) interactive() bool {
	return a.env.Interactive != nil && a.env.Interactive()
}

// runTUI starts the terminal UI, optionally opening source straight away.
func (a *app) runTUI(ctx context.Context, source string) error {
	client, _, _ := a.client()
	opts := tui.Options{
		Backend: client,
		Initial: source,
		Color:   a.color(),
	}
	if p, err := tui.DefaultRecentPath(); err == nil {
		opts.Recent = tui.NewRecentFile(p)
	}
	return a.env.RunTUI(ctx, opts)
}
