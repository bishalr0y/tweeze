package cli

import (
	"context"
	"errors"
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
	lockPath, existed, err := lock.Locate(cwd)
	if err != nil {
		return err
	}
	lf := lock.New()
	if existed {
		if lf, err = lock.Load(lockPath); err != nil {
			return err
		}
	}
	entry, err := newEntry(plan, filepath.Dir(lockPath))
	if err != nil {
		return err
	}
	if lf.Find(entry.Dest) != nil && !force {
		return fmt.Errorf("%s is already tracked; use --force to re-add it (this overwrites its files, including local changes)", entry.Dest)
	}
	trial := &lock.File{Version: lock.Version, Entries: append([]lock.Entry(nil), lf.Entries...)}
	if err := trial.Upsert(entry); err != nil {
		return err
	}

	rel, _ := filepath.Rel(cwd, plan.Dest)
	if err := a.download(ctx, client, plan, displayDest(rel), force); err != nil {
		return err // the lockfile is untouched
	}

	if err := lf.Upsert(entry); err != nil {
		return err
	}
	if err := lf.Save(lockPath); err != nil {
		return fmt.Errorf("the files were downloaded, but %s could not be written: %w", lock.FileName, err)
	}
	_, _ = fmt.Fprintf(a.out, "  tracked %s in %s\n", entry.Dest, displayPath(cwd, lockPath))
	return nil
}

// newEntry builds the lock entry for a plan: what was asked for, what it
// resolved to, and the blob SHA of every file that will be written.
func newEntry(plan *fetch.Plan, lockDir string) (lock.Entry, error) {
	res := plan.Resolved
	dest, err := lock.RelDest(lockDir, plan.Dest)
	if err != nil {
		return lock.Entry{}, fmt.Errorf("cannot track %s: it must be inside %s, the directory that holds %s", plan.Dest, lockDir, lock.FileName)
	}
	e := lock.Entry{
		Source: res.Owner + "/" + res.Repo,
		Path:   res.Path,
		Ref:    res.Ref,
		Commit: res.Commit,
		Dest:   dest,
		Files:  map[string]string{},
	}
	if !plan.IsDir {
		e.Kind = lock.KindFile
	}
	for _, j := range plan.Jobs {
		if j.SkipReason() == "" {
			e.Files[j.Rel] = j.Entry.SHA
		}
	}
	if e.IsFile() && len(e.Files) == 0 {
		return lock.Entry{}, errors.New("there is nothing to track: this file is skipped on this platform")
	}
	return e, nil
}

// displayPath shows p relative to cwd when it lies inside it.
func displayPath(cwd, p string) string {
	if rel, err := filepath.Rel(cwd, p); err == nil && rel != ".." && !filepath.IsAbs(rel) && len(rel) > 0 && rel[0] != '.' {
		return rel
	}
	return p
}
