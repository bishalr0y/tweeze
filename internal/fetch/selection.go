package fetch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bishalr0y/tweeze/internal/github"
)

// CommonParent returns the deepest directory that contains every path, "" for
// the repository root. A path is a file or a folder; only its parent counts,
// so ["a/b/x.ts", "a/b/sub/y.ts"] gives "a/b" and ["a/b", "a/c"] gives "a".
func CommonParent(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	common := strings.Split(parentDir(paths[0]), "/")
	if common[0] == "" {
		return ""
	}
	for _, p := range paths[1:] {
		segs := strings.Split(parentDir(p), "/")
		n := 0
		for n < len(common) && n < len(segs) && common[n] == segs[n] {
			n++
		}
		common = common[:n]
		if n == 0 {
			return ""
		}
	}
	return strings.Join(common, "/")
}

func parentDir(p string) string {
	d := path.Dir(strings.Trim(p, "/"))
	if d == "." {
		return ""
	}
	return d
}

// NewSelectionPlan plans a download of several paths of one commit, as chosen
// in the TUI. A single path behaves exactly like NewPlan with res.Path set to
// it ("get owner/repo/path"). Several paths are written under one destination
// directory, each keeping its location relative to their common parent:
// selecting "examples/a/x.ts" and "examples/a/sub/y.ts" writes "x.ts" and
// "sub/y.ts". out is the destination directory; empty means the base name of
// the common parent (the repository name at the root).
//
// Paths inside another selected folder are covered by it and dropped.
func NewSelectionPlan(ctx context.Context, tree *github.Tree, res github.Resolved, paths []string, out string) (*Plan, error) {
	paths = dropCovered(paths)
	switch len(paths) {
	case 0:
		return nil, errors.New("nothing selected")
	case 1:
		res.Path = paths[0]
		return NewPlan(ctx, tree, res, out)
	}
	res.Path = CommonParent(paths)
	dest, err := Destination(res, true, out)
	if err != nil {
		return nil, err
	}
	p := &Plan{Resolved: res, Dest: dest, IsDir: true}
	seen := map[string]bool{}
	for _, sel := range paths {
		entry, err := tree.Lookup(ctx, sel)
		if err != nil {
			return nil, err
		}
		entries, err := tree.Files(ctx, sel)
		if err != nil {
			return nil, err
		}
		rel, err := relativeTo(res.Path, sel)
		if err != nil {
			return nil, err
		}
		p.Items = append(p.Items, Item{Path: sel, IsDir: entry.IsDir(), Dest: filepath.Join(dest, filepath.FromSlash(rel))})
		for _, e := range entries {
			if seen[e.Path] {
				continue
			}
			seen[e.Path] = true
			rel, err := relativeTo(res.Path, e.Path)
			if err != nil {
				return nil, err
			}
			p.Jobs = append(p.Jobs, Job{Rel: rel, RepoPath: e.Path, Local: filepath.Join(dest, filepath.FromSlash(rel)), Entry: e})
		}
	}
	sort.SliceStable(p.Jobs, func(i, j int) bool { return p.Jobs[i].RepoPath < p.Jobs[j].RepoPath })
	return p, nil
}

// dropCovered removes duplicates and any path that lies inside another path of
// the list, and sorts the rest.
func dropCovered(paths []string) []string {
	clean := make([]string, 0, len(paths))
	for _, p := range paths {
		clean = append(clean, strings.Trim(p, "/"))
	}
	sort.Strings(clean)
	var out []string
	for _, p := range clean {
		if len(out) > 0 && (p == out[len(out)-1] || strings.HasPrefix(p, out[len(out)-1]+"/")) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// WithDest returns the plan retargeted to another destination, by the same
// rule as Destination, without touching the tree or the network. The TUI uses
// it as the user edits the destination.
func (p *Plan) WithDest(out string) (*Plan, error) {
	dest, err := Destination(p.Resolved, p.IsDir, out)
	if err != nil {
		return nil, err
	}
	q := &Plan{Resolved: p.Resolved, Dest: dest, IsDir: p.IsDir, Jobs: make([]Job, len(p.Jobs)), Items: make([]Item, len(p.Items))}
	for i, it := range p.Items {
		switch {
		case len(p.Items) == 1:
			it.Dest = dest // one path: the destination as Destination() rules give it
		default:
			rel, _ := relativeTo(p.Resolved.Path, it.Path)
			it.Dest = filepath.Join(dest, filepath.FromSlash(rel))
		}
		q.Items[i] = it
	}
	for i, j := range p.Jobs {
		if q.IsDir {
			j.Local = filepath.Join(dest, filepath.FromSlash(j.Rel))
		} else {
			j.Local = dest
		}
		q.Jobs[i] = j
	}
	return q, nil
}

// Conflicts lists the files the plan would overwrite: those that already exist
// on disk. Skipped jobs are not counted. It fails if a directory is where a
// file belongs or a path cannot be inspected, which --force does not cure.
func (p *Plan) Conflicts() ([]string, error) {
	var conflicts []string
	for _, j := range p.Jobs {
		if skipReason(j) != "" {
			continue
		}
		st, err := os.Lstat(j.Local)
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return nil, fmt.Errorf("checking %s: %w", j.Local, err)
		case st.IsDir():
			return nil, fmt.Errorf("cannot write %s: a directory exists at that path", j.Local)
		default:
			conflicts = append(conflicts, j.Local)
		}
	}
	return conflicts, nil
}
