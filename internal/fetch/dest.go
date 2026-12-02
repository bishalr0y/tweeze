// Package fetch is the download engine: it plans which files to write, writes
// them concurrently and atomically, and reports progress as Event values. The
// CLI and the TUI are thin front-ends that only render those events.
package fetch

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/bishalr0y/tweeze/internal/github"
)

// Destination applies the one -o rule used by every command.
//
//   - Source is a file: out is the destination file path. If out names an
//     existing directory, or ends in a path separator, the file is written
//     inside it under its original name.
//   - Source is a directory: out is the destination directory; the contents go
//     inside it.
//   - out is empty: the source's base name in the current directory
//     (owner/repo/examples/foo -> ./foo; the repo root -> ./repo).
//
// It does not create anything and does not check for existing files (Plan and
// Run do that). isDir says whether the source path is a directory.
func Destination(res github.Resolved, isDir bool, out string) (string, error) {
	base := path.Base(res.Path)
	if res.Path == "" {
		base = res.Repo
	}

	if out == "" {
		return filepath.FromSlash(base), nil
	}

	st, statErr := os.Stat(out)
	existsAsDir := statErr == nil && st.IsDir()
	existsAsFile := statErr == nil && !st.IsDir()
	trailingSep := os.IsPathSeparator(out[len(out)-1]) || out[len(out)-1] == '/'

	if isDir {
		if existsAsFile {
			return "", fmt.Errorf("destination %q is an existing file, but %s is a directory", out, displaySource(res))
		}
		return filepath.Clean(out), nil
	}
	if existsAsDir || trailingSep {
		return filepath.Join(out, base), nil
	}
	return filepath.Clean(out), nil
}

func displaySource(res github.Resolved) string {
	p := res.Owner + "/" + res.Repo
	if res.Path != "" {
		p += "/" + res.Path
	}
	return p
}

// relativeTo returns repoPath relative to the source directory, or an error
// if the result could escape the destination.
func relativeTo(dir, repoPath string) (string, error) {
	rel := repoPath
	if dir != "" {
		rel = strings.TrimPrefix(repoPath, dir+"/")
	}
	if !filepath.IsLocal(filepath.FromSlash(rel)) {
		return "", fmt.Errorf("refusing unsafe path %q in repository", repoPath)
	}
	return rel, nil
}
