package cli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"

	"github.com/spf13/cobra"

	"github.com/bishalr0y/tweeze/internal/lock"
)

func newUpdateCmd(a *app) *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "update [<dest>...]",
		Short: "Pull upstream changes into tracked files",
		Long: `Bring the tracked entries in tweeze.lock up to date with upstream: for all
entries, or only the given <dest>s.

  upstream changed   the file is rewritten
  added upstream     the file is created
  removed upstream   the file is deleted (if you have not edited it)
  locally modified   kept as it is
  conflict           skipped and reported (see "tweeze diff")

A file you changed is never overwritten or deleted unless you pass --force,
which makes the local files match upstream exactly. Files are written
atomically and checked against their git hash, and tweeze.lock is saved once
at the end. If an entry cannot be updated its files and lock entry stay as
they were and the other entries still proceed.

The exit code is 1 if a conflict was skipped or something failed.`,
		Example: `  tweeze update
  tweeze update templates/tailwind
  tweeze update --force`,
		Args:              cobra.ArbitraryArgs,
		ValidArgsFunction: a.completeTrackedDests(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			return interrupted(a.update(cmd.Context(), args, force))
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "overwrite local changes so files match upstream exactly")
	return cmd
}

func (a *app) update(ctx context.Context, args []string, force bool) error {
	cwd, err := a.env.Getwd()
	if err != nil {
		return err
	}
	lockPath, err := lock.Find(cwd)
	if errors.Is(err, lock.ErrNoLockfile) {
		return fmt.Errorf("no %s found here or in a parent directory, so nothing is tracked (start with \"tweeze add\")", lock.FileName)
	}
	if err != nil {
		return err
	}
	lf, err := lock.Load(lockPath)
	if err != nil {
		return err
	}
	lockDir := filepath.Dir(lockPath)
	if len(lf.Entries) == 0 {
		_, _ = fmt.Fprintln(a.out, "nothing is tracked yet (start with \"tweeze add\")")
		return nil
	}
	entries, err := selectEntries(lf, lockDir, cwd, lockPath, args)
	if err != nil {
		return err
	}

	client, _, _ := a.client()
	statuses := lock.NewChecker(client).Check(ctx, lockDir, entries)
	if ctx.Err() != nil {
		return ctx.Err()
	}

	paint := painter(a.colorOut())
	var problem, changed bool
	for _, st := range statuses {
		e := st.Entry
		if st.Err != nil {
			problem = true
			_, _ = fmt.Fprintf(a.out, "%s  %s\n", e.Dest, paint(red, "error"))
			_, _ = fmt.Fprintf(a.err, "error: %s: %v\n", e.Dest, st.Err)
			continue
		}
		plan := lock.PlanUpdate(st, force)
		newEntry, dropped := plan.NewEntry()

		if len(plan.Actions) == 0 {
			_, _ = fmt.Fprintf(a.out, "%s  %s\n", e.Dest, paint(green, "up to date"))
		} else {
			_, _ = fmt.Fprintf(a.out, "%s  %s\n", e.Dest, commitRange(e.Commit, st.UpstreamCommit))
			warnings, err := lock.ApplyUpdate(ctx, client, lockDir, plan, a.opts.Jobs)
			for _, w := range warnings {
				_, _ = fmt.Fprintf(a.err, "warning: %s: %s\n", w.Path, w.Msg)
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				problem = true
				_, _ = fmt.Fprintf(a.out, "  %s not updated, its files and lock entry are unchanged\n", paint(red, "!"))
				_, _ = fmt.Fprintf(a.err, "error: %s: %v\n", e.Dest, err)
				continue
			}
			for _, act := range plan.Actions {
				if act.Kind == lock.ActSkip {
					problem = true
				}
				printAction(a, paint, e, act)
			}
		}

		// The lockfile is only touched for entries that were applied successfully.
		switch {
		case dropped:
			lf.Remove(e.Dest)
			changed = true
		case !reflect.DeepEqual(newEntry, e):
			if err := lf.Upsert(newEntry); err != nil {
				return err
			}
			changed = true
		}
	}

	if changed {
		if err := lf.Save(lockPath); err != nil {
			return fmt.Errorf("the files were updated, but %s could not be written: %w", lock.FileName, err)
		}
	}
	if problem {
		return &exitCodeError{code: 1}
	}
	return nil
}

// selectEntries returns all entries, or the ones named by args (each a dest,
// relative to the current directory), in the order given and without repeats.
func selectEntries(lf *lock.File, lockDir, cwd, lockPath string, args []string) ([]lock.Entry, error) {
	if len(args) == 0 {
		return lf.Entries, nil
	}
	var out []lock.Entry
	seen := map[string]bool{}
	for _, arg := range args {
		abs := arg
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(cwd, arg)
		}
		dest, err := lock.RelDest(lockDir, filepath.Clean(abs))
		if err != nil {
			return nil, fmt.Errorf("%s is not inside the project that holds %s", arg, displayPath(cwd, lockPath))
		}
		e := lf.Find(dest)
		if e == nil {
			if outer := lf.Lookup(dest); outer != nil {
				return nil, fmt.Errorf("%s is part of the tracked entry %s; update that instead", dest, outer.Dest)
			}
			return nil, fmt.Errorf("%s is not tracked%s", dest, trackedList(lf))
		}
		if !seen[dest] {
			seen[dest] = true
			out = append(out, *e)
		}
	}
	return out, nil
}

// printAction prints one file's outcome: ✓ applied, – kept, ! skipped.
func printAction(a *app, paint func(color, text string) string, e lock.Entry, act lock.FileAction) {
	dest := e.Dest
	var mark, text string
	switch act.Kind {
	case lock.ActKeep:
		mark, text = paint(yellow, "–"), act.Text
	case lock.ActSkip:
		hint := fmt.Sprintf("see `tweeze diff %s`, or --force", dest)
		if act.Detail != "" {
			hint = act.Detail + "; " + hint
		}
		mark, text = paint(red, "!"), act.Text+" ("+hint+")"
	default:
		mark, text = paint(green, "✓"), act.Text
	}
	_, _ = fmt.Fprintf(a.out, "  %s %s  %s\n", mark, displayRel(e, act.File.Rel), text)
}
