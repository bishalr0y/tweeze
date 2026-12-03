package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bishalr0y/tweeze/internal/lock"
)

func newDiffCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "diff [<dest>]",
		Short: "Show how tracked files differ from the latest upstream",
		Long: `Print a unified diff from your local copy (a) to the latest upstream version
(b) of every tracked file that is not up to date, for all entries or just for
<dest>. A file that exists on only one side is compared against empty, so a
file added upstream shows as all additions and one removed upstream as all
deletions. Binary files are reported as differing.

Nothing is changed. Use "tweeze status" for a short summary first.`,
		Example: `  tweeze diff
  tweeze diff templates/tailwind`,
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: a.completeTrackedDests(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dest := ""
			if len(args) == 1 {
				dest = args[0]
			}
			return interrupted(a.diff(cmd.Context(), dest))
		},
	}
}

func (a *app) diff(ctx context.Context, arg string) error {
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

	entries := lf.Entries
	if arg != "" {
		abs := arg
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(cwd, arg)
		}
		dest, err := lock.RelDest(lockDir, filepath.Clean(abs))
		if err != nil {
			return fmt.Errorf("%s is not inside the project that holds %s", arg, displayPath(cwd, lockPath))
		}
		e := lf.Find(dest)
		if e == nil {
			if outer := lf.Lookup(dest); outer != nil {
				return fmt.Errorf("%s is part of the tracked entry %s; diff that instead", dest, outer.Dest)
			}
			return fmt.Errorf("%s is not tracked%s", dest, trackedList(lf))
		}
		entries = []lock.Entry{*e}
	}

	client, _, _ := a.client()
	chk := lock.NewChecker(client)
	paint := painter(a.colorOut())
	failed := false
	for _, e := range entries {
		st := chk.CheckEntry(ctx, lockDir, e)
		var diffs []lock.FileDiff
		err := st.Err
		if err == nil {
			diffs, err = lock.Diffs(ctx, client, lockDir, st)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			failed = true
			_, _ = fmt.Fprintf(a.err, "error: %s: %v\n", e.Dest, err)
			continue
		}
		for _, d := range diffs {
			writePatch(a.out, d.Patch, paint)
		}
	}
	if failed {
		return &exitCodeError{code: 1}
	}
	return nil
}

// writePatch prints a unified diff, coloring it when paint adds color.
func writePatch(w io.Writer, patch string, paint func(color, text string) string) {
	for _, line := range strings.SplitAfter(patch, "\n") {
		if line == "" {
			continue
		}
		body := strings.TrimSuffix(line, "\n")
		nl := line[len(body):]
		color := ""
		switch {
		case strings.HasPrefix(body, "--- "), strings.HasPrefix(body, "+++ "), strings.HasPrefix(body, "Binary files "):
			color = bold
		case strings.HasPrefix(body, "@@"):
			color = cyan
		case strings.HasPrefix(body, "+"):
			color = green
		case strings.HasPrefix(body, "-"):
			color = red
		}
		_, _ = fmt.Fprint(w, paint(color, body)+nl)
	}
}
