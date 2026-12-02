package githubtest

import (
	"bytes"
	"crypto/sha1" //nolint:gosec // git object ids are SHA-1
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

// Change is one modification applied by Repo.Apply.
type Change struct {
	path    string
	mode    string
	typ     string
	content []byte
	sha     string // for submodules
	remove  bool
}

// File adds or replaces a regular file.
func File(path, content string) Change {
	return Change{path: path, mode: "100644", typ: "blob", content: []byte(content)}
}

// Exec adds or replaces an executable file (mode 100755).
func Exec(path, content string) Change {
	return Change{path: path, mode: "100755", typ: "blob", content: []byte(content)}
}

// Symlink adds a symlink (mode 120000) whose content is its target.
func Symlink(path, target string) Change {
	return Change{path: path, mode: "120000", typ: "blob", content: []byte(target)}
}

// Submodule adds a submodule entry (type "commit", mode 160000).
func Submodule(path, commitSHA string) Change {
	return Change{path: path, mode: "160000", typ: "commit", sha: commitSHA}
}

// LFS adds a Git LFS pointer file claiming the given real size.
func LFS(path string, size int) Change {
	oid := sha256Hex(path)
	ptr := fmt.Sprintf("version https://git-lfs.github.com/spec/v1\noid sha256:%s\nsize %d\n", oid, size)
	return Change{path: path, mode: "100644", typ: "blob", content: []byte(ptr)}
}

// Remove deletes a file, or a whole directory when path names one.
func Remove(path string) Change { return Change{path: path, remove: true} }

type node struct {
	mode string
	typ  string
	sha  string
	size int64
}

type commit struct {
	sha    string
	parent string
	tree   string          // root tree sha
	files  map[string]node // flat: repo path -> node
}

type treeEntry struct {
	name string
	node
}

// Repo is one fake repository.
type Repo struct {
	srv           *Server
	owner, name   string
	private       bool
	defaultBranch string

	commits  map[string]*commit
	branches map[string]string
	tags     map[string]string
	blobs    map[string][]byte
	trees    map[string][]treeEntry
	n        int
}

// RepoOption configures AddRepo.
type RepoOption func(*Repo)

// Private makes the repo require a token (404 otherwise, like GitHub).
func Private(p bool) RepoOption { return func(r *Repo) { r.private = p } }

// DefaultBranch sets the default branch (default "main").
func DefaultBranch(b string) RepoOption { return func(r *Repo) { r.defaultBranch = b } }

// Commit adds a commit on branch applying the given files (path -> content)
// on top of the branch head, creating the branch if needed. It returns the
// commit SHA.
func (r *Repo) Commit(branch string, files map[string]string) string {
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	changes := make([]Change, len(paths))
	for i, p := range paths {
		changes[i] = File(p, files[p])
	}
	return r.Apply(branch, changes...)
}

// Delete adds a commit on branch removing paths (files or directories).
func (r *Repo) Delete(branch string, paths ...string) string {
	changes := make([]Change, len(paths))
	for i, p := range paths {
		changes[i] = Remove(p)
	}
	return r.Apply(branch, changes...)
}

// Apply adds a commit on branch with the given changes on top of the branch
// head (or an empty tree if the branch does not exist yet).
func (r *Repo) Apply(branch string, changes ...Change) string {
	r.srv.mu.Lock()
	defer r.srv.mu.Unlock()

	files := map[string]node{}
	parent := r.branches[branch]
	if parent != "" {
		for p, n := range r.commits[parent].files {
			files[p] = n
		}
	}
	for _, c := range changes {
		p := strings.Trim(c.path, "/")
		if c.remove {
			delete(files, p)
			for k := range files {
				if strings.HasPrefix(k, p+"/") {
					delete(files, k)
				}
			}
			continue
		}
		n := node{mode: c.mode, typ: c.typ, sha: c.sha}
		if c.typ == "blob" {
			n.sha = blobSHA(c.content)
			n.size = int64(len(c.content))
			r.blobs[n.sha] = c.content
		}
		files[p] = n
	}

	r.n++
	tree := r.buildTree(files)
	var body bytes.Buffer
	fmt.Fprintf(&body, "tree %s\n", tree)
	if parent != "" {
		fmt.Fprintf(&body, "parent %s\n", parent)
	}
	fmt.Fprintf(&body, "author Test <test@example.com> 1700000000 +0000\n")
	fmt.Fprintf(&body, "committer Test <test@example.com> 1700000000 +0000\n\ncommit %d\n", r.n)
	sha := objectSHA("commit", body.Bytes())

	r.commits[sha] = &commit{sha: sha, parent: parent, tree: tree, files: files}
	r.branches[branch] = sha
	return sha
}

// Branch points branch at an existing commit.
func (r *Repo) Branch(name, commitSHA string) {
	r.srv.mu.Lock()
	defer r.srv.mu.Unlock()
	r.mustHave(commitSHA)
	r.branches[name] = commitSHA
}

// Tag points tag at an existing commit.
func (r *Repo) Tag(name, commitSHA string) {
	r.srv.mu.Lock()
	defer r.srv.mu.Unlock()
	r.mustHave(commitSHA)
	r.tags[name] = commitSHA
}

// Head returns the commit SHA a branch points at ("" if it does not exist).
func (r *Repo) Head(branch string) string {
	r.srv.mu.Lock()
	defer r.srv.mu.Unlock()
	return r.branches[branch]
}

// BlobSHA returns the git blob SHA of the content of path at commitSHA.
func (r *Repo) BlobSHA(commitSHA, path string) string {
	r.srv.mu.Lock()
	defer r.srv.mu.Unlock()
	r.mustHave(commitSHA)
	return r.commits[commitSHA].files[path].sha
}

func (r *Repo) mustHave(commitSHA string) {
	if _, ok := r.commits[commitSHA]; !ok {
		r.srv.t.Fatalf("githubtest: %s/%s has no commit %q", r.owner, r.name, commitSHA)
	}
}

// resolve maps a branch, tag, full SHA or unique SHA prefix (>= 7) to a commit.
func (r *Repo) resolve(ref string) (*commit, bool) {
	if sha, ok := r.branches[ref]; ok {
		return r.commits[sha], true
	}
	if sha, ok := r.tags[ref]; ok {
		return r.commits[sha], true
	}
	if c, ok := r.commits[ref]; ok {
		return c, true
	}
	if len(ref) >= 7 {
		var found *commit
		for sha, c := range r.commits {
			if strings.HasPrefix(sha, ref) {
				if found != nil {
					return nil, false
				}
				found = c
			}
		}
		return found, found != nil
	}
	return nil, false
}

// buildTree stores tree objects for files and returns the root tree SHA.
func (r *Repo) buildTree(files map[string]node) string {
	if len(files) == 0 {
		return r.storeTree(nil)
	}
	files2 := map[string]node{}
	for p, n := range files {
		files2[p] = n
	}
	return r.buildDir(files2)
}

func (r *Repo) buildDir(files map[string]node) string {
	sub := map[string]map[string]node{}
	var entries []treeEntry
	for p, n := range files {
		i := strings.IndexByte(p, '/')
		if i < 0 {
			entries = append(entries, treeEntry{name: p, node: n})
			continue
		}
		dir := p[:i]
		if sub[dir] == nil {
			sub[dir] = map[string]node{}
		}
		sub[dir][p[i+1:]] = n
	}
	for dir, children := range sub {
		entries = append(entries, treeEntry{name: dir, node: node{mode: "040000", typ: "tree", sha: r.buildDir(children)}})
	}
	return r.storeTree(entries)
}

// storeTree hashes entries exactly as git does and records the object.
func (r *Repo) storeTree(entries []treeEntry) string {
	sort.Slice(entries, func(i, j int) bool { return gitSortKey(entries[i]) < gitSortKey(entries[j]) })
	var body bytes.Buffer
	for _, e := range entries {
		mode := e.mode
		if e.typ == "tree" {
			mode = "40000" // git omits the leading zero inside tree objects
		}
		fmt.Fprintf(&body, "%s %s\x00", mode, e.name)
		raw, _ := hex.DecodeString(e.sha)
		body.Write(raw)
	}
	sha := objectSHA("tree", body.Bytes())
	r.trees[sha] = entries
	return sha
}

// gitSortKey orders tree entries like git: directories compare as name + "/".
func gitSortKey(e treeEntry) string {
	if e.typ == "tree" {
		return e.name + "/"
	}
	return e.name
}

func blobSHA(content []byte) string { return objectSHA("blob", content) }

func objectSHA(kind string, body []byte) string {
	h := sha1.New() //nolint:gosec // git object ids are SHA-1
	_, _ = fmt.Fprintf(h, "%s %d\x00", kind, len(body))
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}

// TreeSHA returns the root git tree SHA of a commit.
func (r *Repo) TreeSHA(commitSHA string) string {
	r.srv.mu.Lock()
	defer r.srv.mu.Unlock()
	r.mustHave(commitSHA)
	return r.commits[commitSHA].tree
}
