package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bishalr0y/tweeze/internal/lock"
)

func newRemoveCmd(a *app) *cobra.Command {
	var keepFiles, force bool
	cmd := &cobra.Command{
		Use:   "remove <dest>",
		Short: "Stop tracking a download (and delete its files)",
		Long: `Stop tracking <dest>, an entry in tweeze.lock, and delete the files tweeze
downloaded for it. Only files that are listed in the lockfile are deleted: any
other file in the same folder is left alone, and folders are removed only if
they end up empty.

Files you have edited are never deleted without --force. Use --keep-files to
stop tracking but leave every file in place.`,
		Example: `  tweeze remove templates/tailwind
  tweeze remove .github/workflows/go.yml --keep-files`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.remove(args[0], keepFiles, force)
		},
	}
	cmd.Flags().BoolVar(&keepFiles, "keep-files", false, "stop tracking but keep the files")
	cmd.Flags().BoolVar(&force, "force", false, "also delete files with local changes")
	return cmd
}

func (a *app) remove(arg string, keepFiles, force bool) error {
	cwd, err := a.env.Getwd()
	if err != nil {
		return err
	}
	lockPath, err := lock.Find(cwd)
	if errors.Is(err, lock.ErrNoLockfile) {
		return fmt.Errorf("no %s found here or in a parent directory, so nothing is tracked", lock.FileName)
	}
	if err != nil {
		return err
	}
	lf, err := lock.Load(lockPath)
	if err != nil {
		return err
	}
	lockDir := filepath.Dir(lockPath)

	abs := arg
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(cwd, arg)
	}
	dest, err := lock.RelDest(lockDir, filepath.Clean(abs))
	if err != nil {
		return fmt.Errorf("%s is not inside the project that holds %s", arg, displayPath(cwd, lockPath))
	}
	entry := lf.Find(dest)
	if entry == nil {
		if outer := lf.Lookup(dest); outer != nil {
			return fmt.Errorf("%s is part of the tracked entry %s; remove that instead", dest, outer.Dest)
		}
		return fmt.Errorf("%s is not tracked%s", dest, trackedList(lf))
	}

	deleted := 0
	if !keepFiles {
		modified, err := lock.ModifiedFiles(lockDir, *entry)
		if err != nil {
			return err
		}
		if len(modified) > 0 && !force {
			return fmt.Errorf("%s has local changes in %s: %s; use --force to delete them anyway, or --keep-files to keep every file",
				dest, plural(len(modified), "tracked file"), list(modified, 5))
		}
		if deleted, err = deleteTracked(lockDir, *entry); err != nil {
			return err
		}
	}

	lf.Remove(dest)
	if err := lf.Save(lockPath); err != nil {
		return err
	}
	switch {
	case keepFiles:
		_, _ = fmt.Fprintf(a.out, "✓ stopped tracking %s (files kept)\n", dest)
	default:
		_, _ = fmt.Fprintf(a.out, "✓ removed %s (deleted %s)\n", dest, plural(deleted, "file"))
		if !entry.IsFile() {
			if _, err := os.Stat(filepath.Join(lockDir, filepath.FromSlash(dest))); err == nil {
				_, _ = fmt.Fprintf(a.out, "  %s still contains files tweeze did not download; they were left in place\n", dest)
			}
		}
	}
	return nil
}

// deleteTracked deletes the entry's tracked files that exist, then the
// directories inside the entry's dest that became empty (including dest
// itself). It returns how many files it deleted. Nothing else is touched.
func deleteTracked(lockDir string, e lock.Entry) (int, error) {
	n := 0
	dirs := map[string]bool{}
	for rel := range e.Files {
		p := e.LocalPath(lockDir, rel)
		if err := os.Remove(p); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return n, err
		}
		n++
		if !e.IsFile() {
			dirs[filepath.Dir(p)] = true
		}
	}
	if e.IsFile() {
		return n, nil
	}
	top := filepath.Join(lockDir, filepath.FromSlash(e.Dest))
	// Deepest first, walking up to dest, so nested empty folders collapse.
	var all []string
	for d := range dirs {
		for ; d != top && strings.HasPrefix(d, top); d = filepath.Dir(d) {
			all = append(all, d)
		}
	}
	all = append(all, top)
	sort.Slice(all, func(i, j int) bool { return len(all[i]) > len(all[j]) })
	for _, d := range all {
		_ = os.Remove(d) // fails harmlessly if the folder is not empty or gone
	}
	return n, nil
}

func trackedList(lf *lock.File) string {
	if len(lf.Entries) == 0 {
		return " (nothing is tracked)"
	}
	dests := make([]string, len(lf.Entries))
	for i, e := range lf.Entries {
		dests[i] = e.Dest
	}
	sort.Strings(dests)
	return " (tracked: " + strings.Join(dests, ", ") + ")"
}

// list joins up to max items, then "and N more".
func list(items []string, max int) string {
	if len(items) <= max {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(items[:max], ", "), len(items)-max)
}
