package github

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"sort"
	"strings"
	"sync"
)

// Git object types and modes found in tree entries.
const (
	TypeBlob   = "blob"
	TypeTree   = "tree"
	TypeCommit = "commit" // a submodule
)

// Entry is one item of a git tree.
type Entry struct {
	Path string // full path inside the repository
	Mode string // e.g. 100644, 100755, 120000 (symlink), 160000 (submodule), 040000 (dir)
	Type string // TypeBlob, TypeTree or TypeCommit
	SHA  string // git blob/tree SHA (for the root entry: the id the tree was fetched with)
	Size int64  // blobs only
}

// IsDir reports whether the entry is a directory.
func (e Entry) IsDir() bool { return e.Type == TypeTree }

// IsSymlink reports whether the entry is a symlink blob.
func (e Entry) IsSymlink() bool { return e.Type == TypeBlob && e.Mode == "120000" }

// IsExecutable reports whether the entry is an executable file.
func (e Entry) IsExecutable() bool { return e.Type == TypeBlob && e.Mode == "100755" }

type treeEntryJSON struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
	Type string `json:"type"`
	SHA  string `json:"sha"`
	Size int64  `json:"size"`
}

type treeResponse struct {
	SHA       string          `json:"sha"`
	Tree      []treeEntryJSON `json:"tree"`
	Truncated bool            `json:"truncated"`
}

// Tree is the file tree of a repository at one commit.
//
// Normally the whole tree comes from a single recursive request and every
// method answers from memory. When GitHub reports the recursive listing as
// truncated, the Tree is Lazy: directories are fetched one request at a time,
// as they are listed or walked. Methods are safe for concurrent use.
type Tree struct {
	c           *Client
	owner, repo string
	rootID      string
	lazy        bool

	mu       sync.Mutex
	entries  map[string]Entry   // loaded entries by full path
	children map[string][]Entry // direct children of every loaded dir ("" = root)
}

// Tree fetches the tree for a commit SHA. It makes one request, or two when
// the recursive listing was truncated.
func (c *Client) Tree(ctx context.Context, owner, repo, commitSHA string) (*Tree, error) {
	t := &Tree{
		c: c, owner: owner, repo: repo, rootID: commitSHA,
		entries: map[string]Entry{}, children: map[string][]Entry{},
	}
	var resp treeResponse
	u := c.repoURL(owner, repo, "git", "trees", url.PathEscape(commitSHA)) + "?recursive=1"
	if err := c.GetJSON(ctx, u, &resp); err != nil {
		return nil, err
	}
	if !resp.Truncated {
		t.children[""] = nil
		for _, e := range resp.Tree {
			t.add(Entry(e))
		}
		// Every directory is loaded (and empty ones have no children).
		for p, e := range t.entries {
			if e.IsDir() && t.children[p] == nil {
				t.children[p] = []Entry{}
			}
		}
		return t, nil
	}
	// Too large for one response: discard the partial list and load lazily,
	// starting from the root.
	t.lazy = true
	if err := t.loadDir(ctx, "", commitSHA); err != nil {
		return nil, err
	}
	return t, nil
}

// add records an entry and links it to its parent. t.mu need not be held
// during construction; loadDir holds it.
func (t *Tree) add(e Entry) {
	t.entries[e.Path] = e
	parent := parentOf(e.Path)
	t.children[parent] = append(t.children[parent], e)
}

func parentOf(p string) string {
	d := path.Dir(p)
	if d == "." {
		return ""
	}
	return d
}

func cleanPath(p string) string { return strings.Trim(p, "/") }

// Lazy reports whether directories are loaded on demand (truncated tree).
func (t *Tree) Lazy() bool { return t.lazy }

func (t *Tree) notFound(p string) error {
	return fmt.Errorf("%w: %q in %s/%s", ErrNotFound, p, t.owner, t.repo)
}

// loadDir fetches one directory (non-recursively) and records its children.
func (t *Tree) loadDir(ctx context.Context, dir, treeID string) error {
	var resp treeResponse
	u := t.c.repoURL(t.owner, t.repo, "git", "trees", url.PathEscape(treeID))
	if err := t.c.GetJSON(ctx, u, &resp); err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, done := t.children[dir]; done {
		return nil
	}
	t.children[dir] = []Entry{}
	for _, e := range resp.Tree {
		full := e.Path
		if dir != "" {
			full = dir + "/" + e.Path
		}
		t.add(Entry{Path: full, Mode: e.Mode, Type: e.Type, SHA: e.SHA, Size: e.Size})
	}
	return nil
}

// ensureLoaded makes sure the children of dir are known.
func (t *Tree) ensureLoaded(ctx context.Context, dir string) error {
	t.mu.Lock()
	_, ok := t.children[dir]
	t.mu.Unlock()
	if ok {
		return nil
	}
	if !t.lazy {
		return t.notFound(dir) // a complete tree has every directory
	}
	if err := t.ensureLoaded(ctx, parentOf(dir)); err != nil {
		return err
	}
	t.mu.Lock()
	e, found := t.entries[dir]
	t.mu.Unlock()
	if !found || !e.IsDir() {
		return t.notFound(dir)
	}
	return t.loadDir(ctx, dir, e.SHA)
}

// Loaded reports whether the children of dir ("" is the root) are already
// known, so Children(dir) answers from memory without a request. It is always
// true for a complete (non-Lazy) tree; for a Lazy one it is true for the
// directories that were opened or walked.
func (t *Tree) Loaded(dir string) bool {
	dir = cleanPath(dir)
	t.mu.Lock()
	defer t.mu.Unlock()
	_, ok := t.children[dir]
	return ok
}

// Lookup returns the entry at p ("" is the root directory). It returns an
// error matching ErrNotFound if p does not exist.
func (t *Tree) Lookup(ctx context.Context, p string) (Entry, error) {
	p = cleanPath(p)
	if p == "" {
		return Entry{Mode: "040000", Type: TypeTree, SHA: t.rootID}, nil
	}
	if err := t.ensureLoaded(ctx, parentOf(p)); err != nil {
		return Entry{}, t.notFound(p)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.entries[p]
	if !ok {
		return Entry{}, t.notFound(p)
	}
	return e, nil
}

// Children lists the direct children of directory dir ("" is the root), in
// git tree order. In a Lazy tree it fetches the directory if needed.
func (t *Tree) Children(ctx context.Context, dir string) ([]Entry, error) {
	dir = cleanPath(dir)
	if dir != "" {
		e, err := t.Lookup(ctx, dir)
		if err != nil {
			return nil, err
		}
		if !e.IsDir() {
			return nil, fmt.Errorf("%q is not a directory", dir)
		}
	}
	if err := t.ensureLoaded(ctx, dir); err != nil {
		return nil, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]Entry(nil), t.children[dir]...), nil
}

// Files selects what to download for p: the entry itself when p is a file
// (blob, symlink or submodule), or every non-directory entry beneath it when
// p is a directory ("" selects the whole repository). Results are sorted by
// path. In a Lazy tree this fetches every directory under p.
func (t *Tree) Files(ctx context.Context, p string) ([]Entry, error) {
	p = cleanPath(p)
	e, err := t.Lookup(ctx, p)
	if err != nil {
		return nil, err
	}
	if !e.IsDir() {
		return []Entry{e}, nil
	}
	var out []Entry
	var walk func(dir string) error
	walk = func(dir string) error {
		kids, err := t.Children(ctx, dir)
		if err != nil {
			return err
		}
		for _, k := range kids {
			if k.IsDir() {
				if err := walk(k.Path); err != nil {
					return err
				}
				continue
			}
			out = append(out, k)
		}
		return nil
	}
	if err := walk(p); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// All returns every entry loaded so far, sorted by path: the whole repository
// for a complete tree, or only the directories visited for a Lazy one. The TUI
// uses it for repo-wide fuzzy filtering.
func (t *Tree) All() []Entry {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]Entry, 0, len(t.entries))
	for _, e := range t.entries {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}
