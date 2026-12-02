package cli

import (
	"context"
	"errors"

	"github.com/spf13/cobra"

	"github.com/bishalr0y/tweeze/internal/fetch"
	"github.com/bishalr0y/tweeze/internal/source"
)

func newGetCmd(a *app) *cobra.Command {
	var out string
	var force bool
	cmd := &cobra.Command{
		Use:   "get <source>",
		Short: "Download a file or folder from GitHub (not tracked)",
		Long: `Download a file or folder from a GitHub repository.

<source> can be:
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
never overwritten unless --force is given.`,
		Example: `  tweeze get vercel/next.js/examples/with-tailwindcss
  tweeze get owner/repo/path/to/file.txt -o ./local.txt
  tweeze get https://github.com/owner/repo/tree/main/docs -o docs --force`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			err := a.get(cmd.Context(), args[0], out, force)
			if errors.Is(err, context.Canceled) {
				return errors.New("interrupted")
			}
			return err
		},
	}
	cmd.Flags().StringVarP(&out, "output", "o", "", "destination file or directory")
	cmd.Flags().BoolVar(&force, "force", false, "overwrite existing files")
	return cmd
}

func (a *app) get(ctx context.Context, rawSource, out string, force bool) error {
	src, err := source.Parse(rawSource)
	if err != nil {
		return err
	}
	client, _, _ := a.client()

	res, err := client.Resolve(ctx, src)
	if err != nil {
		return err
	}
	tree, err := client.Tree(ctx, res.Owner, res.Repo, res.Commit)
	if err != nil {
		return err
	}
	plan, err := fetch.NewPlan(ctx, tree, res, out)
	if err != nil {
		return err
	}

	r := newRenderer(a, plan)
	var runErr error
	for ev := range fetch.Run(ctx, client, plan, fetch.Options{Jobs: a.opts.Jobs, Force: force}) {
		r.Event(ev)
		if f, ok := ev.(fetch.Failed); ok {
			runErr = f.Err
		}
	}
	return runErr
}
