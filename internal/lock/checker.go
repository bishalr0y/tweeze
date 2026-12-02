package lock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"runtime"
	"sort"
	"strings"

	"github.com/bishalr0y/tweeze/internal/githash"
	"github.com/bishalr0y/tweeze/internal/github"
)

// Upstream is the part of the GitHub client the Checker needs.
// *github.Client implements it.
type Upstream interface {
	ResolveRef(ctx context.Context, owner, repo, ref string) (string, error)
	Tree(ctx context.Context, owner, repo, commitSHA string) (*github.Tree, error)
}

// Checker computes entry statuses. It resolves each distinct (repo, ref) once
// and fetches each tree once, however many entries share them, so checking
// many entries costs one tree request per distinct (repo, ref), not one per
// file or per entry.
type Checker struct {
	// SkipSymlinks ignores upstream symlinks, which tweeze does not create on
	// Windows. It defaults to true on Windows.
	SkipSymlinks bool

	up      Upstream
	commits map[string]commitResult
	trees   map[string]treeResult
}

type commitResult struct {
	sha string
	err error
}

type treeResult struct {
	tree *github.Tree
	err  error
}

// NewChecker returns a Checker that reads upstream state through up.
func NewChecker(up Upstream) *Checker {
	return &Checker{
		SkipSymlinks: runtime.GOOS == "windows",
		up:           up,
		commits:      map[string]commitResult{},
		trees:        map[string]treeResult{},
	}
}

// Check returns the status of each entry, in order. A failure to check one
// entry is reported in its Err and does not stop the others.
func (c *Checker) Check(ctx context.Context, lockDir string, entries []Entry) []EntryStatus {
	out := make([]EntryStatus, len(entries))
	for i, e := range entries {
		out[i] = c.CheckEntry(ctx, lockDir, e)
	}
	return out
}

// CheckEntry returns the status of one entry for a lockfile in lockDir.
func (c *Checker) CheckEntry(ctx context.Context, lockDir string, e Entry) EntryStatus {
	st := EntryStatus{Entry: e}
	fail := func(err error) EntryStatus {
		st.Err = err
		return st
	}
	owner, repo, err := e.Repo()
	if err != nil {
		return fail(err)
	}
	commit, err := c.resolve(ctx, owner, repo, e.Ref)
	if err != nil {
		return fail(err)
	}
	st.UpstreamCommit = commit
	tree, err := c.tree(ctx, owner, repo, commit)
	if err != nil {
		return fail(err)
	}
	upstream, err := c.upstreamFiles(ctx, tree, e)
	if err != nil {
		return fail(err)
	}
	local := map[string]string{}
	for _, rel := range relsOf(e, upstream) {
		sha, exists, err := localSHA(e.LocalPath(lockDir, rel))
		if err != nil {
			return fail(err)
		}
		if exists {
			local[rel] = sha
		}
	}
	st.Files = ComputeFiles(e, local, upstream)
	return st
}

func (c *Checker) resolve(ctx context.Context, owner, repo, ref string) (string, error) {
	key := owner + "/" + repo + "@" + ref
	r, ok := c.commits[key]
	if !ok {
		sha, err := c.up.ResolveRef(ctx, owner, repo, ref)
		r = commitResult{sha: sha, err: err}
		c.commits[key] = r
	}
	return r.sha, r.err
}

func (c *Checker) tree(ctx context.Context, owner, repo, commit string) (*github.Tree, error) {
	key := owner + "/" + repo + "@" + commit
	r, ok := c.trees[key]
	if !ok {
		t, err := c.up.Tree(ctx, owner, repo, commit)
		r = treeResult{tree: t, err: err}
		c.trees[key] = r
	}
	return r.tree, r.err
}

// upstreamFiles lists the files of e's path in tree, keyed like e.Files. A path
// that no longer exists upstream yields no files (everything is removed).
func (c *Checker) upstreamFiles(ctx context.Context, tree *github.Tree, e Entry) (map[string]github.Entry, error) {
	out := map[string]github.Entry{}
	root, err := tree.Lookup(ctx, e.Path)
	if errors.Is(err, github.ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	if e.IsFile() {
		if root.IsDir() {
			return nil, fmt.Errorf("%s is now a directory upstream, but it was tracked as a file", e.Path)
		}
		if c.skip(root) {
			return out, nil
		}
		out[lockedFileKey(e)] = root
		return out, nil
	}
	if !root.IsDir() {
		return nil, fmt.Errorf("%s is now a file upstream, but it was tracked as a directory", e.Path)
	}
	files, err := tree.Files(ctx, e.Path)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if c.skip(f) {
			continue
		}
		rel := f.Path
		if e.Path != "" {
			rel = strings.TrimPrefix(f.Path, e.Path+"/")
		}
		out[rel] = f
	}
	return out, nil
}

// skip reports entries tweeze never writes: submodules, and symlinks when
// SkipSymlinks is set.
func (c *Checker) skip(e github.Entry) bool {
	return e.Type == github.TypeCommit || (c.SkipSymlinks && e.IsSymlink())
}

// lockedFileKey is the single key of a file entry's Files (its base name).
func lockedFileKey(e Entry) string {
	for k := range e.Files {
		return k
	}
	return path.Base(e.Path)
}

func relsOf(e Entry, upstream map[string]github.Entry) []string {
	seen := map[string]bool{}
	var rels []string
	for rel := range e.Files {
		seen[rel] = true
		rels = append(rels, rel)
	}
	for rel := range upstream {
		if !seen[rel] {
			rels = append(rels, rel)
		}
	}
	return rels
}

// localSHA returns the git blob SHA of the file at p: its content, or for a
// symlink its target, as git would store it. exists is false if p is absent.
func localSHA(p string) (sha string, exists bool, err error) {
	st, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	switch {
	case st.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(p)
		if err != nil {
			return "", false, err
		}
		return githash.Bytes([]byte(target)), true, nil
	case st.IsDir():
		return "", false, fmt.Errorf("%s is a directory, but a file is tracked there", p)
	}
	sha, err = githash.FileBlobSHA(p)
	return sha, err == nil, err
}

// ModifiedFiles returns, sorted, the tracked files of e that exist on disk
// (under lockDir) with content different from what the lockfile recorded.
// Files that are missing are not reported. remove uses it to avoid deleting
// work the user has edited.
func ModifiedFiles(lockDir string, e Entry) ([]string, error) {
	var out []string
	for rel, want := range e.Files {
		sha, exists, err := localSHA(e.LocalPath(lockDir, rel))
		if err != nil {
			return nil, err
		}
		if exists && sha != want {
			out = append(out, rel)
		}
	}
	sort.Strings(out)
	return out, nil
}
