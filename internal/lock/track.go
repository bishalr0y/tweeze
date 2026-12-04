package lock

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/bishalr0y/tweeze/internal/fetch"
)

// NewEntries builds the lock entries for a plan: one per requested path (a
// folder, or a file), each recording what was asked for, what it resolved to,
// and the blob SHA of every file that will be written for it. lockDir is the
// directory that holds the lockfile; destinations must lie inside it, and
// relative ones are taken from cwd.
//
// This is the rule for tracking several selected items: one entry per item,
// each with its own dest under the chosen destination. One selected folder
// gives one entry for it, one selected file one file entry.
func NewEntries(plan *fetch.Plan, cwd, lockDir string) ([]Entry, error) {
	res := plan.Resolved
	items := plan.Items
	if len(items) == 0 { // a plan built by hand
		items = []fetch.Item{{Path: res.Path, IsDir: plan.IsDir, Dest: plan.Dest}}
	}
	out := make([]Entry, 0, len(items))
	for _, it := range items {
		abs := it.Dest
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(cwd, abs)
		}
		dest, err := RelDest(lockDir, abs)
		if err != nil {
			return nil, fmt.Errorf("cannot track %s: it must be inside %s, the directory that holds %s (choose a destination inside it, or run tweeze from another project)", abs, lockDir, FileName)
		}
		e := Entry{
			Source: res.Owner + "/" + res.Repo,
			Path:   it.Path,
			Ref:    res.Ref,
			Commit: res.Commit,
			Dest:   dest,
			Files:  map[string]string{},
		}
		if !it.IsDir {
			e.Kind = KindFile
		}
		for _, j := range plan.Jobs {
			if j.SkipReason() != "" {
				continue
			}
			switch {
			case !it.IsDir && j.RepoPath == it.Path:
				e.Files[path0(j.Rel)] = j.Entry.SHA
			case it.IsDir && under(it.Path, j.RepoPath):
				e.Files[strings.TrimPrefix(j.RepoPath, prefixOf(it.Path))] = j.Entry.SHA
			}
		}
		if e.IsFile() && len(e.Files) == 0 {
			return nil, errors.New("there is nothing to track: this file is skipped on this platform")
		}
		out = append(out, e)
	}
	return out, nil
}

// path0 is the base name of a slash-separated path.
func path0(p string) string { return p[strings.LastIndexByte(p, '/')+1:] }

// under reports whether repoPath is inside dir ("" is the repository root).
func under(dir, repoPath string) bool { return dir == "" || strings.HasPrefix(repoPath, dir+"/") }

// prefixOf is what to strip from a repository path to make it relative to dir.
func prefixOf(dir string) string {
	if dir == "" {
		return ""
	}
	return dir + "/"
}

// AlreadyTrackedError is returned by Prepare when some destinations are in the
// lockfile already and force was not given.
type AlreadyTrackedError struct{ Dests []string }

func (e *AlreadyTrackedError) Error() string {
	if len(e.Dests) == 1 {
		return fmt.Sprintf("%s is already tracked; use --force to re-add it (this overwrites its files, including local changes)", e.Dests[0])
	}
	return fmt.Sprintf("%d destinations are already tracked (%s); use --force to re-add them (this overwrites their files, including local changes)",
		len(e.Dests), strings.Join(e.Dests, ", "))
}

// Pending is tracking that has been checked but not recorded yet: Commit
// records it once the files are on disk.
type Pending struct {
	// Path is the lockfile (which may not exist yet).
	Path string
	// Entries are what Commit records.
	Entries []Entry

	file *File
}

// Prepare does everything about tracking that can fail, before anything is
// downloaded, so a refusal never leaves files behind: it finds the lockfile
// (the nearest one above cwd, else at the git root, else in cwd), builds the
// entries, and checks them against what is tracked. Entries whose dest is
// already tracked are refused with *AlreadyTrackedError unless force is set.
func Prepare(cwd string, plan *fetch.Plan, force bool) (*Pending, error) {
	path, existed, err := Locate(cwd)
	if err != nil {
		return nil, err
	}
	lf := New()
	if existed {
		if lf, err = Load(path); err != nil {
			return nil, err
		}
	}
	entries, err := NewEntries(plan, cwd, filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	var tracked []string
	for _, e := range entries {
		if lf.Find(e.Dest) != nil {
			tracked = append(tracked, e.Dest)
		}
	}
	if len(tracked) > 0 && !force {
		return nil, &AlreadyTrackedError{Dests: tracked}
	}
	trial := &File{Version: Version, Entries: append([]Entry(nil), lf.Entries...)}
	for _, e := range entries {
		if err := trial.Upsert(e); err != nil {
			return nil, err
		}
	}
	return &Pending{Path: path, Entries: entries, file: lf}, nil
}

// Commit records the entries and saves the lockfile.
func (p *Pending) Commit() error {
	for _, e := range p.Entries {
		if err := p.file.Upsert(e); err != nil {
			return err
		}
	}
	return p.file.Save(p.Path)
}
