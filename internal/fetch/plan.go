package fetch

import (
	"context"
	"path"
	"path/filepath"

	"github.com/bishalr0y/tweeze/internal/github"
)

// Job is one file (or symlink, or submodule) to materialise.
type Job struct {
	// Rel is the slash-separated path relative to the destination, used in events.
	Rel string
	// RepoPath is the path inside the repository.
	RepoPath string
	// Local is where the file is written.
	Local string
	// Entry carries the git blob SHA, size and mode from the tree.
	Entry github.Entry
}

// SkipReason returns why Run will not write this job (a submodule, or a symlink
// on Windows), or "" if it will. Callers recording what was downloaded, such
// as the lockfile, must leave skipped jobs out.
func (j Job) SkipReason() string { return skipReason(j) }

// Item is one thing the user asked for: a file or a folder of the repository
// and where it ends up. A plan of several selected paths has one Item each;
// that is the unit the lockfile tracks.
type Item struct {
	// Path is the path inside the repository ("" for the repository root).
	Path  string
	IsDir bool
	// Dest is where it is written: the destination directory of a folder, or
	// the file itself.
	Dest string
}

// Plan says what Run will write.
type Plan struct {
	Resolved github.Resolved
	// Dest is the destination file (IsDir false) or directory (IsDir true).
	Dest  string
	IsDir bool
	Jobs  []Job
	// Items are the requested paths, in the order of their repository paths.
	// A plan of one path has one Item whose Dest is Plan.Dest.
	Items []Item
}

// NewPlan selects the files at res.Path in tree and maps them under the
// destination chosen by Destination(out).
func NewPlan(ctx context.Context, tree *github.Tree, res github.Resolved, out string) (*Plan, error) {
	entry, err := tree.Lookup(ctx, res.Path)
	if err != nil {
		return nil, err
	}
	entries, err := tree.Files(ctx, res.Path)
	if err != nil {
		return nil, err
	}
	dest, err := Destination(res, entry.IsDir(), out)
	if err != nil {
		return nil, err
	}
	p := &Plan{Resolved: res, Dest: dest, IsDir: entry.IsDir(), Jobs: make([]Job, 0, len(entries)),
		Items: []Item{{Path: res.Path, IsDir: entry.IsDir(), Dest: dest}}}
	for _, e := range entries {
		if !p.IsDir {
			p.Jobs = append(p.Jobs, Job{Rel: path.Base(e.Path), RepoPath: e.Path, Local: dest, Entry: e})
			continue
		}
		rel, err := relativeTo(res.Path, e.Path)
		if err != nil {
			return nil, err
		}
		p.Jobs = append(p.Jobs, Job{Rel: rel, RepoPath: e.Path, Local: filepath.Join(dest, filepath.FromSlash(rel)), Entry: e})
	}
	return p, nil
}
