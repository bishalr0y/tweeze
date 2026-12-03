package tui

import (
	"path"
	"sort"

	"github.com/bishalr0y/tweeze/internal/github"
)

// index is an in-memory view of the loaded part of a repository's tree. It is
// built once per load (not per keystroke) and answers everything the browser
// draws without touching the network.
type index struct {
	byPath map[string]github.Entry
	// kids maps a directory ("" is the root) to its children: directories
	// first, then files, each group by name.
	kids map[string][]github.Entry
	// loaded says whether a directory's children are known. Always true for a
	// complete tree; in a lazy tree only for opened directories.
	loaded map[string]bool
	// files and bytes are, per directory, the number and total size of the
	// regular files (blobs, symlinks) known beneath it. Submodules are not
	// counted: they are never downloaded.
	files map[string]int
	bytes map[string]int64
	// complete says whether everything beneath a directory is loaded, i.e.
	// whether files and bytes are exact rather than lower bounds.
	complete map[string]bool
	// paths is every known path, sorted, for the filter.
	paths []string
}

func parentOf(p string) string {
	d := path.Dir(p)
	if d == "." || d == "/" {
		return ""
	}
	return d
}

// countsAsFile reports whether an entry is something a download writes.
func countsAsFile(e github.Entry) bool { return e.Type == github.TypeBlob }

func newIndex(tree *github.Tree) *index {
	all := tree.All()
	ix := &index{
		byPath:   make(map[string]github.Entry, len(all)),
		kids:     map[string][]github.Entry{},
		loaded:   map[string]bool{"": true},
		files:    map[string]int{},
		bytes:    map[string]int64{},
		complete: map[string]bool{},
		paths:    make([]string, 0, len(all)),
	}
	for _, e := range all { // sorted by path
		ix.byPath[e.Path] = e
		ix.paths = append(ix.paths, e.Path)
		parent := parentOf(e.Path)
		ix.kids[parent] = append(ix.kids[parent], e)
		if e.IsDir() {
			ix.loaded[e.Path] = tree.Loaded(e.Path)
		}
		if countsAsFile(e) {
			for p := parent; ; p = parentOf(p) {
				ix.files[p]++
				ix.bytes[p] += e.Size
				if p == "" {
					break
				}
			}
		}
	}
	for dir, kids := range ix.kids {
		sort.SliceStable(kids, func(i, j int) bool {
			if kids[i].IsDir() != kids[j].IsDir() {
				return kids[i].IsDir()
			}
			return kids[i].Path < kids[j].Path
		})
		ix.kids[dir] = kids
	}
	var done func(dir string) bool
	done = func(dir string) bool {
		if c, ok := ix.complete[dir]; ok {
			return c
		}
		ok := ix.loaded[dir]
		for _, k := range ix.kids[dir] {
			if k.IsDir() && !done(k.Path) {
				ok = false
			}
		}
		ix.complete[dir] = ok
		return ok
	}
	done("")
	for _, e := range all {
		if e.IsDir() {
			done(e.Path)
		}
	}
	return ix
}

// isDir reports whether p is a known directory ("" is the root).
func (ix *index) isDir(p string) bool {
	if p == "" {
		return true
	}
	e, ok := ix.byPath[p]
	return ok && e.IsDir()
}
