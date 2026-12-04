package cli

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/bishalr0y/tweeze/internal/fetch"
	"github.com/bishalr0y/tweeze/internal/lock"
)

func newAddCmd(a *app) *cobra.Command {
	var out string
	var force bool
	cmd := &cobra.Command{
		Use:   "add <source>",
		Short: "Download a file or folder and track it in tweeze.lock",
		Long: "Download a file or folder from a GitHub repository, like \"tweeze get\", and\n" +
			"record where it came from in tweeze.lock so it can be checked and updated later.\n\n" +
			sourceHelp + `

tweeze.lock is kept at the root of your git repository (or the nearest existing
one above the current directory) and should be committed. The destination must
be inside that directory. Adding a destination that is already tracked needs
--force, which also overwrites its files.`,
		Example: `  tweeze add vercel/next.js/examples/with-tailwindcss -o templates/tailwind
  tweeze add actions/starter-workflows/ci/go.yml -o .github/workflows/go.yml`,
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: a.completeRecentRepos,
		RunE: func(cmd *cobra.Command, args []string) error {
			return interrupted(a.add(cmd.Context(), args[0], out, force))
		},
	}
	cmd.Flags().StringVarP(&out, "output", "o", "", "destination file or directory")
	cmd.Flags().BoolVar(&force, "force", false, "overwrite existing files, and re-add an already tracked destination")
	return cmd
}

func (a *app) add(ctx context.Context, rawSource, out string, force bool) error {
	cwd, err := a.env.Getwd()
	if err != nil {
		return err
	}
	client, res, tree, err := a.resolveSource(ctx, rawSource)
	if err != nil {
		return err
	}

	// Work out the absolute destination with the same rules as "get".
	root, err := tree.Lookup(ctx, res.Path)
	if err != nil {
		return err
	}
	dest, err := fetch.Destination(res, root.IsDir(), out)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(dest) {
		dest = filepath.Join(cwd, dest)
	}
	plan, err := fetch.NewPlan(ctx, tree, res, dest)
	if err != nil {
		return err
	}

	// Everything that can be checked is checked before downloading, so a
	// refusal never leaves files behind.
	pending, err := lock.Prepare(cwd, plan, force)
	if err != nil {
		return err
	}

	rel, _ := filepath.Rel(cwd, plan.Dest)
	if err := a.download(ctx, client, plan, displayDest(rel), force); err != nil {
		return err // the lockfile is untouched
	}

	if err := pending.Commit(); err != nil {
		return fmt.Errorf("the files were downloaded, but %s could not be written: %w", lock.FileName, err)
	}
	_, _ = fmt.Fprintf(a.out, "  tracked %s in %s\n", pending.Entries[0].Dest, displayPath(cwd, pending.Path))
	return nil
}

// displayPath shows p relative to cwd when it lies inside it.
func displayPath(cwd, p string) string {
	if rel, err := filepath.Rel(cwd, p); err == nil && rel != ".." && !filepath.IsAbs(rel) && len(rel) > 0 && rel[0] != '.' {
		return rel
	}
	return p
}
