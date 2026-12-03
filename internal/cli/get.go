package cli

import (
	"context"
	"errors"

	"github.com/spf13/cobra"

	"github.com/bishalr0y/tweeze/internal/fetch"
	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/source"
)

// sourceHelp describes the <source> argument for get and add.
const sourceHelp = `<source> can be:
  owner/repo                       the whole repository
  owner/repo/path/to/dir           a folder (or file)
  owner/repo/path@v1.2.0           at a branch, tag or commit (refs may contain "/")
  https://github.com/owner/repo
  https://github.com/owner/repo/tree/<ref>/path
  https://github.com/owner/repo/blob/<ref>/file
  https://raw.githubusercontent.com/owner/repo/<ref>/path

-o sets the destination. For a file it is the destination file (or, if it names
an existing directory or ends in "/", the directory to put the file in). For a
folder it is the destination directory, and the contents go inside it. Without
-o the source's base name is used in the current directory. Existing files are
never overwritten unless --force is given.`

func newGetCmd(a *app) *cobra.Command {
	var out string
	var force bool
	cmd := &cobra.Command{
		Use:   "get <source>",
		Short: "Download a file or folder from GitHub (not tracked)",
		Long: "Download a file or folder from a GitHub repository.\n\n" + sourceHelp + `

This is a one-off download. To keep a download up to date later, use "tweeze add".`,
		Example: `  tweeze get vercel/next.js/examples/with-tailwindcss
  tweeze get owner/repo/path/to/file.txt -o ./local.txt
  tweeze get https://github.com/owner/repo/tree/main/docs -o docs --force`,
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: a.completeRecentRepos,
		RunE: func(cmd *cobra.Command, args []string) error {
			return interrupted(a.get(cmd.Context(), args[0], out, force))
		},
	}
	cmd.Flags().StringVarP(&out, "output", "o", "", "destination file or directory")
	cmd.Flags().BoolVar(&force, "force", false, "overwrite existing files")
	return cmd
}

// interrupted turns a cancelled context (Ctrl-C) into a plain message.
func interrupted(err error) error {
	if errors.Is(err, context.Canceled) {
		return errors.New("interrupted")
	}
	return err
}

func (a *app) get(ctx context.Context, rawSource, out string, force bool) error {
	client, res, tree, err := a.resolveSource(ctx, rawSource)
	if err != nil {
		return err
	}
	plan, err := fetch.NewPlan(ctx, tree, res, out)
	if err != nil {
		return err
	}
	return a.download(ctx, client, plan, displayDest(plan.Dest), force)
}

// resolveSource parses a <source>, pins it to a commit and loads its tree.
func (a *app) resolveSource(ctx context.Context, rawSource string) (*github.Client, github.Resolved, *github.Tree, error) {
	src, err := source.Parse(rawSource)
	if err != nil {
		return nil, github.Resolved{}, nil, err
	}
	client, _, _ := a.client()
	res, err := client.Resolve(ctx, src)
	if err != nil {
		return nil, github.Resolved{}, nil, err
	}
	tree, err := client.Tree(ctx, res.Owner, res.Repo, res.Commit)
	if err != nil {
		return nil, github.Resolved{}, nil, err
	}
	return client, res, tree, nil
}

// download runs the plan and renders its events. destLabel is how the
// destination is shown. It returns nil only if every file was written.
func (a *app) download(ctx context.Context, client *github.Client, plan *fetch.Plan, destLabel string, force bool) error {
	r := newRenderer(a, plan, destLabel)
	var runErr error
	for ev := range fetch.Run(ctx, client, plan, fetch.Options{Jobs: a.opts.Jobs, Force: force}) {
		r.Event(ev)
		if f, ok := ev.(fetch.Failed); ok {
			runErr = f.Err
		}
	}
	return runErr
}
