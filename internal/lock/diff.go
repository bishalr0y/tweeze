package lock

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/aymanbagabas/go-udiff"

	"github.com/bishalr0y/tweeze/internal/githash"
)

// maxDiffBytes is the largest file Diffs will read; bigger ones are reported
// as "too large" instead of being downloaded and compared.
var maxDiffBytes int64 = 10 << 20

// Content supplies file bytes at a commit. *github.Client implements it.
type Content interface {
	FileContent(ctx context.Context, owner, repo, commit, path string) (io.ReadCloser, error)
}

// FileDiff is the difference between a tracked file on disk and its latest
// upstream version.
type FileDiff struct {
	// Rel is the file's path relative to the entry's dest.
	Rel string
	// Path is the file's path relative to the lockfile's directory.
	Path  string
	State State
	// Binary is true when the contents are not text (or too large to compare);
	// Patch is then a one-line "Binary files ... differ" note.
	Binary bool
	// Patch is a unified diff from the local file (a) to upstream (b).
	Patch string
}

// DisplayPath returns the path of the tracked file rel relative to the
// lockfile's directory, using forward slashes.
func DisplayPath(e Entry, rel string) string {
	if e.IsFile() {
		return e.Dest
	}
	return e.Dest + "/" + rel
}

// Diffs returns the content differences between the local files of a checked
// entry and their upstream versions, in file order. Only files that are not up
// to date and whose bytes really differ are returned. A file missing on one
// side is compared against empty content, so an added or removed file shows as
// all additions or all deletions. Upstream bytes are fetched at the commit the
// status was computed against, and verified against their git blob SHA.
func Diffs(ctx context.Context, c Content, lockDir string, st EntryStatus) ([]FileDiff, error) {
	if st.Err != nil {
		return nil, st.Err
	}
	owner, repo, err := st.Entry.Repo()
	if err != nil {
		return nil, err
	}
	short := st.UpstreamCommit
	if len(short) > 7 {
		short = short[:7]
	}

	var out []FileDiff
	for _, f := range st.Files {
		if f.State == UpToDate {
			continue
		}
		p := DisplayPath(st.Entry, f.Rel)
		local, tooBigLocal, err := readLocal(st.Entry.LocalPath(lockDir, f.Rel), f.Local != "")
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		var upstream []byte
		tooBigUp := f.Entry.Size > maxDiffBytes
		if f.Upstream != "" && !tooBigUp {
			upstream, err = fetchVerified(ctx, c, owner, repo, st.UpstreamCommit, f)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", p, err)
			}
		}

		d := FileDiff{Rel: f.Rel, Path: p, State: f.State}
		switch {
		case tooBigLocal || tooBigUp:
			d.Binary = true
			d.Patch = fmt.Sprintf("Files a/%s (local) and b/%s (upstream %s) differ (too large to compare)\n", p, p, short)
		case bytes.Equal(local, upstream):
			continue // e.g. the local copy already matches the new upstream
		case isBinary(local) || isBinary(upstream):
			d.Binary = true
			d.Patch = fmt.Sprintf("Binary files a/%s (local) and b/%s (upstream %s) differ\n", p, p, short)
		default:
			d.Patch = udiff.Unified("a/"+p+" (local)", "b/"+p+" (upstream "+short+")", string(local), string(upstream))
		}
		out = append(out, d)
	}
	return out, nil
}

// readLocal reads a local file (a symlink's target counts as its content). If
// present is false the file is known to be absent and nothing is read.
func readLocal(p string, present bool) (data []byte, tooBig bool, err error) {
	if !present {
		return nil, false, nil
	}
	st, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(p)
		return []byte(target), false, err
	}
	if st.Size() > maxDiffBytes {
		return nil, true, nil
	}
	data, err = os.ReadFile(p)
	return data, false, err
}

func fetchVerified(ctx context.Context, c Content, owner, repo, commit string, f FileStatus) ([]byte, error) {
	rc, err := c.FileContent(ctx, owner, repo, commit, f.Entry.Path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	b, err := io.ReadAll(rc)
	if err != nil {
		return nil, err
	}
	if got := githash.Bytes(b); got != f.Upstream {
		return nil, fmt.Errorf("upstream content does not match its git hash (got blob %s, expected %s)", got, f.Upstream)
	}
	return b, nil
}

// isBinary uses git's rule: a NUL byte in the first 8000 bytes.
func isBinary(b []byte) bool {
	return bytes.IndexByte(b[:min(len(b), 8000)], 0) >= 0
}
