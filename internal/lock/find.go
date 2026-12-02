package lock

import (
	"errors"
	"os"
	"path/filepath"
)

// ErrNoLockfile means no tweeze.lock exists in the directory or any parent.
var ErrNoLockfile = errors.New("no " + FileName + " found")

// Find walks up from start, like go.mod discovery, and returns the path of the
// nearest tweeze.lock. It returns ErrNoLockfile if there is none.
func Find(start string) (string, error) { return findUp(start, "") }

// findUp is Find that also stops after checking stop (when not empty).
func findUp(start, stop string) (string, error) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}
	for {
		p := filepath.Join(dir, FileName)
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return p, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir || dir == stop {
			return "", ErrNoLockfile
		}
		dir = parent
	}
}

// Locate returns the lockfile path to use for start: the nearest existing one,
// otherwise a new one at the git repository root, otherwise in start itself.
// existed says whether the file is already on disk (Locate never creates it).
func Locate(start string) (path string, existed bool, err error) {
	return locate(start, "")
}

func locate(start, stop string) (string, bool, error) {
	if p, err := findUp(start, stop); err == nil {
		return p, true, nil
	} else if !errors.Is(err, ErrNoLockfile) {
		return "", false, err
	}
	abs, err := filepath.Abs(start)
	if err != nil {
		return "", false, err
	}
	if root := gitRoot(abs, stop); root != "" {
		return filepath.Join(root, FileName), false, nil
	}
	return filepath.Join(abs, FileName), false, nil
}

// gitRoot returns the nearest directory at or above dir containing .git (a
// directory, or a file for worktrees and submodules), or "".
func gitRoot(dir, stop string) string {
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir || dir == stop {
			return ""
		}
		dir = parent
	}
}
