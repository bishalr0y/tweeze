package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/bishalr0y/tweeze/internal/lock"
)

func newStatusCmd(a *app) *cobra.Command {
	var exitCode bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show which tracked files changed upstream or locally",
		Long: `Compare every entry in tweeze.lock with the latest upstream version and with
the files on disk. For each file that is not up to date it shows:

  M  upstream changed   (update will apply it)
  L  locally modified   (you edited or deleted it; update leaves it alone)
  C  conflict           (changed on both sides; update skips it)
  +  added upstream
  -  removed upstream

Only metadata is fetched, no file contents. Use "tweeze diff" to see the
changes themselves.

The exit code is 0 unless something could not be checked. With --exit-code it
is also 1 when anything is not up to date, which is handy in CI.`,
		Example: `  tweeze status
  tweeze status --exit-code    # fail a CI job when tracked files drift`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return interrupted(a.status(cmd.Context(), exitCode))
		},
	}
	cmd.Flags().BoolVar(&exitCode, "exit-code", false, "exit with 1 if anything is not up to date")
	return cmd
}

func (a *app) status(ctx context.Context, exitCode bool) error {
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
	if len(lf.Entries) == 0 {
		_, _ = fmt.Fprintln(a.out, "nothing is tracked yet (start with \"tweeze add\")")
		return nil
	}

	client, _, _ := a.client()
	statuses := lock.NewChecker(client).Check(ctx, filepath.Dir(lockPath), lf.Entries)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	renderStatus(a.out, a.err, statuses, a.colorOut())

	drift, failed := false, false
	for _, st := range statuses {
		drift = drift || !st.UpToDate()
		failed = failed || st.Err != nil
	}
	if failed || (exitCode && drift) {
		return &exitCodeError{code: 1}
	}
	return nil
}

// renderStatus prints one block per entry. Details of entries that could not
// be checked go to errOut; stdout stays a clean, comparable report.
func renderStatus(out, errOut io.Writer, statuses []lock.EntryStatus, color bool) {
	destW, srcW := 0, 0
	for _, st := range statuses {
		destW = max(destW, len(st.Entry.Dest))
		srcW = max(srcW, len(entrySource(st.Entry)))
	}
	paint := painter(color)

	for _, st := range statuses {
		e := st.Entry
		var tail string
		switch {
		case st.Err != nil:
			tail = paint(red, "error")
			_, _ = fmt.Fprintf(errOut, "error: %s: %v\n", e.Dest, st.Err)
		case st.UpToDate():
			tail = paint(green, "up to date")
		default:
			tail = commitRange(e.Commit, st.UpstreamCommit)
		}
		_, _ = fmt.Fprintf(out, "%-*s  %-*s  %s\n", destW, e.Dest, srcW, entrySource(e), tail)

		relW := 0
		for _, f := range st.Files {
			if f.State != lock.UpToDate {
				relW = max(relW, len(displayRel(e, f.Rel)))
			}
		}
		for _, f := range st.Files {
			if f.State == lock.UpToDate {
				continue
			}
			l, c := stateLetter(f.State)
			_, _ = fmt.Fprintf(out, "  %s  %-*s  %s\n", paint(c, l), relW, displayRel(e, f.Rel), paint(c, describe(f)))
		}
	}
}

// displayRel is the name shown for a tracked file: its path inside the dest
// folder, or for a single-file entry the file's own name on disk (which may
// differ from the name in the repository).
func displayRel(e lock.Entry, rel string) string {
	if e.IsFile() {
		return path.Base(e.Dest)
	}
	return rel
}

func entrySource(e lock.Entry) string { return e.Source + "@" + e.Ref }

func commitRange(locked, upstream string) string {
	if locked == upstream {
		return short(locked)
	}
	return short(locked) + " → " + short(upstream)
}

// stateLetter returns the one-letter marker and its color for a file state.
func stateLetter(s lock.State) (letter, color string) {
	switch s {
	case lock.UpstreamChanged:
		return "M", cyan
	case lock.LocallyModified, lock.DeletedLocally:
		return "L", yellow
	case lock.Conflict:
		return "C", red
	case lock.AddedUpstream:
		return "+", green
	case lock.RemovedUpstream:
		return "-", red
	}
	return " ", ""
}

// describe is the text shown next to a file. Conflicts say which kind they are.
func describe(f lock.FileStatus) string {
	if d := f.ConflictDetail(); d != "" {
		return "conflict (" + d + ")"
	}
	return f.State.String()
}

const (
	red  = "\x1b[31m"
	cyan = "\x1b[36m"
	bold = "\x1b[1m"
)

// painter returns a function that wraps text in a color, or returns it
// unchanged when color is off.
func painter(on bool) func(color, text string) string {
	return func(color, text string) string {
		if !on || color == "" {
			return text
		}
		return color + text + reset
	}
}
