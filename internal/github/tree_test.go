package github_test

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/github/githubtest"
)

func paths(es []github.Entry) string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.Path
	}
	return strings.Join(out, ",")
}

func TestTreeCompleteIsOneRequest(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	c1 := repo.Commit("main", map[string]string{
		"README.md": "r", "src/main.go": "m", "src/util/u.go": "u", "docs/a.md": "a", "z.txt": "z",
	})
	tree, err := srv.Client("").Tree(ctx, "o", "r", c1)
	if err != nil {
		t.Fatal(err)
	}
	if tree.Lazy() {
		t.Error("a normal tree must not be lazy")
	}

	// Every query below is answered from memory.
	if got, _ := tree.Children(ctx, ""); paths(got) != "README.md,docs,src,z.txt" {
		t.Errorf("root children = %s", paths(got))
	}
	if got, _ := tree.Children(ctx, "src"); paths(got) != "src/main.go,src/util" {
		t.Errorf("src children = %s", paths(got))
	}
	if got, _ := tree.Children(ctx, "src/util/"); paths(got) != "src/util/u.go" {
		t.Errorf("trailing slash: %s", paths(got))
	}
	if got, err := tree.Files(ctx, "src"); err != nil || paths(got) != "src/main.go,src/util/u.go" {
		t.Errorf("Files(src) = %s, %v", paths(got), err)
	}
	if got, _ := tree.Files(ctx, "docs/a.md"); paths(got) != "docs/a.md" {
		t.Errorf("Files(file) = %s", paths(got))
	}
	if got, _ := tree.Files(ctx, ""); paths(got) != "README.md,docs/a.md,src/main.go,src/util/u.go,z.txt" {
		t.Errorf("Files(root) = %s", paths(got))
	}
	if got := tree.All(); paths(got) != "README.md,docs,docs/a.md,src,src/main.go,src/util,src/util/u.go,z.txt" {
		t.Errorf("All = %s", paths(got))
	}
	if n := srv.Count("api", "/git/trees/"); n != 1 {
		t.Errorf("tree requests = %d, want exactly 1", n)
	}
	if got := srv.Requests()[0].Query; got != "recursive=1" {
		t.Errorf("query = %q", got)
	}
}

func TestTreeLookup(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	c1 := repo.Commit("main", map[string]string{"dir/f.txt": "hello\n", "top": "x"})
	tree, err := srv.Client("").Tree(ctx, "o", "r", c1)
	if err != nil {
		t.Fatal(err)
	}

	f, err := tree.Lookup(ctx, "dir/f.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := github.Entry{Path: "dir/f.txt", Mode: "100644", Type: github.TypeBlob, SHA: "ce013625030ba8dba906f756967f9e9ca394464a", Size: 6}
	if f != want || f.IsDir() {
		t.Errorf("file = %+v", f)
	}
	d, err := tree.Lookup(ctx, "/dir/")
	if err != nil || !d.IsDir() || d.Path != "dir" || d.Mode != "040000" {
		t.Errorf("dir = %+v, %v", d, err)
	}
	root, err := tree.Lookup(ctx, "")
	if err != nil || !root.IsDir() || root.Path != "" {
		t.Errorf("root = %+v, %v", root, err)
	}

	for _, p := range []string{"missing", "dir/missing", "top/child", "nope/deeper/still"} {
		if _, err := tree.Lookup(ctx, p); !errors.Is(err, github.ErrNotFound) {
			t.Errorf("Lookup(%q) = %v, want ErrNotFound", p, err)
		}
		if _, err := tree.Files(ctx, p); !errors.Is(err, github.ErrNotFound) {
			t.Errorf("Files(%q) = %v, want ErrNotFound", p, err)
		}
	}
	if _, err := tree.Children(ctx, "top"); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Errorf("Children(file) = %v", err)
	}
	if _, err := tree.Children(ctx, "missing"); !errors.Is(err, github.ErrNotFound) {
		t.Errorf("Children(missing) = %v", err)
	}
}

func TestTreeEntryKinds(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	c1 := repo.Apply("main",
		githubtest.File("a.txt", "a"),
		githubtest.Exec("run.sh", "#!/bin/sh"),
		githubtest.Symlink("link", "a.txt"),
		githubtest.Submodule("vendor/lib", "2222222222222222222222222222222222222222"),
	)
	tree, err := srv.Client("").Tree(ctx, "o", "r", c1)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]github.Entry{}
	files, err := tree.Files(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range files {
		got[e.Path] = e
	}
	if len(got) != 4 {
		t.Fatalf("files = %v", paths(files))
	}
	if e := got["run.sh"]; !e.IsExecutable() || e.IsSymlink() {
		t.Errorf("run.sh = %+v", e)
	}
	if e := got["link"]; !e.IsSymlink() || e.IsExecutable() {
		t.Errorf("link = %+v", e)
	}
	if e := got["a.txt"]; e.IsSymlink() || e.IsExecutable() {
		t.Errorf("a.txt = %+v", e)
	}
	// A submodule is surfaced (so callers can warn) but is neither blob nor tree.
	if e := got["vendor/lib"]; e.Type != github.TypeCommit || e.IsDir() || e.IsSymlink() || e.IsExecutable() {
		t.Errorf("vendor/lib = %+v", e)
	}
	// Selecting just the submodule works too.
	if sel, err := tree.Files(ctx, "vendor/lib"); err != nil || len(sel) != 1 || sel[0].Type != github.TypeCommit {
		t.Errorf("Files(submodule) = %+v, %v", sel, err)
	}
}

func TestTreeAtOldCommitIsUnaffectedByNewerOnes(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	c1 := repo.Commit("main", map[string]string{"keep": "1", "gone": "2", "mod": "old"})
	c2 := repo.Commit("main", map[string]string{"mod": "new", "added": "3"})
	c3 := repo.Delete("main", "gone")
	c := srv.Client("")
	for commit, want := range map[string]string{
		c1: "gone,keep,mod", c2: "added,gone,keep,mod", c3: "added,keep,mod",
	} {
		tree, err := c.Tree(ctx, "o", "r", commit)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := tree.Files(ctx, ""); paths(got) != want {
			t.Errorf("commit %s: %s, want %s", commit[:7], paths(got), want)
		}
	}
}

func TestTreeErrors(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"a": "1"})
	c := srv.Client("")
	if _, err := c.Tree(ctx, "o", "r", "0123456789012345678901234567890123456789"); !errors.Is(err, github.ErrNotFound) {
		t.Errorf("unknown commit: %v", err)
	}
	if _, err := c.Tree(ctx, "o", "missing", "abc"); !errors.Is(err, github.ErrNotFound) {
		t.Errorf("missing repo: %v", err)
	}
}

func TestEmptyTree(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	c1 := repo.Commit("main", map[string]string{"a": "1"})
	c2 := repo.Delete("main", "a")
	_ = c1
	tree, err := srv.Client("").Tree(ctx, "o", "r", c2)
	if err != nil {
		t.Fatal(err)
	}
	if kids, err := tree.Children(ctx, ""); err != nil || len(kids) != 0 {
		t.Errorf("children = %v, %v", kids, err)
	}
	if files, err := tree.Files(ctx, ""); err != nil || len(files) != 0 {
		t.Errorf("files = %v, %v", files, err)
	}
	if len(tree.All()) != 0 {
		t.Error("All should be empty")
	}
}

// bigRepo has 3 directories below the root: a, a/b and c.
func bigRepo(t *testing.T) (*githubtest.Server, string) {
	t.Helper()
	srv := githubtest.New(t)
	c1 := srv.AddRepo("o", "r").Commit("main", map[string]string{
		"root.txt": "r", "a/one.txt": "1", "a/b/two.txt": "2", "a/b/three.txt": "3", "c/four.txt": "4", "c/five.txt": "5",
	})
	srv.TruncateTrees(true)
	return srv, c1
}

func TestTruncatedTreeLoadsDirectoriesLazily(t *testing.T) {
	srv, c1 := bigRepo(t)
	tree, err := srv.Client("").Tree(ctx, "o", "r", c1)
	if err != nil {
		t.Fatal(err)
	}
	if !tree.Lazy() {
		t.Fatal("truncated response must produce a lazy tree")
	}
	treeReqs := func() int { return srv.Count("api", "/git/trees/") }
	// 1 recursive request (truncated) + 1 non-recursive for the root.
	if treeReqs() != 2 {
		t.Errorf("after Tree: %d tree requests, want 2", treeReqs())
	}
	// The partial recursive listing was discarded: only the root is known.
	if got := paths(tree.All()); got != "a,c,root.txt" {
		t.Errorf("All after open = %s", got)
	}
	if kids, _ := tree.Children(ctx, ""); paths(kids) != "a,c,root.txt" || treeReqs() != 2 {
		t.Errorf("root children = %s with %d requests (the root needs no new request)", paths(kids), treeReqs())
	}

	// Opening a directory costs exactly one request, once.
	if kids, err := tree.Children(ctx, "a"); err != nil || paths(kids) != "a/b,a/one.txt" {
		t.Fatalf("children(a) = %s, %v", paths(kids), err)
	}
	if treeReqs() != 3 {
		t.Errorf("after opening a: %d, want 3", treeReqs())
	}
	if _, err := tree.Children(ctx, "a"); err != nil || treeReqs() != 3 {
		t.Errorf("reopening a must be cached: %d requests", treeReqs())
	}
	// All reports only what has been loaded so far.
	if got := paths(tree.All()); got != "a,a/b,a/one.txt,c,root.txt" {
		t.Errorf("All = %s", got)
	}
	// c has not been visited.
	for _, r := range srv.Requests() {
		if strings.Contains(r.Path, "four") {
			t.Error("unexpected request")
		}
	}
}

func TestTruncatedTreeLookupLoadsAncestors(t *testing.T) {
	srv, c1 := bigRepo(t)
	tree, err := srv.Client("").Tree(ctx, "o", "r", c1)
	if err != nil {
		t.Fatal(err)
	}
	before := srv.Count("api", "/git/trees/")
	e, err := tree.Lookup(ctx, "a/b/two.txt")
	if err != nil || e.Path != "a/b/two.txt" || e.Size != 1 {
		t.Fatalf("lookup = %+v, %v", e, err)
	}
	if got := srv.Count("api", "/git/trees/") - before; got != 2 {
		t.Errorf("a deep lookup should load a and a/b: %d requests", got)
	}
	for _, p := range []string{"a/missing.txt", "nope/x", "root.txt/child", "a/b/two.txt/child"} {
		if _, err := tree.Lookup(ctx, p); !errors.Is(err, github.ErrNotFound) {
			t.Errorf("Lookup(%q) = %v, want ErrNotFound", p, err)
		}
	}
}

func TestTruncatedTreeFilesWalksEveryDirectoryOnce(t *testing.T) {
	srv, c1 := bigRepo(t)
	tree, err := srv.Client("").Tree(ctx, "o", "r", c1)
	if err != nil {
		t.Fatal(err)
	}
	before := srv.Count("api", "/git/trees/")
	files, err := tree.Files(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := paths(files); got != "a/b/three.txt,a/b/two.txt,a/one.txt,c/five.txt,c/four.txt,root.txt" {
		t.Errorf("files = %s", got)
	}
	if got := srv.Count("api", "/git/trees/") - before; got != 3 { // a, a/b, c
		t.Errorf("walk made %d requests, want 3 (one per directory)", got)
	}
	// A second walk is free.
	before = srv.Count("api", "/git/trees/")
	if _, err := tree.Files(ctx, "a"); err != nil || srv.Count("api", "/git/trees/") != before {
		t.Error("loaded directories must be cached")
	}
	if got := len(tree.All()); got != 9 { // 6 files + a, a/b, c
		t.Errorf("All = %d entries", got)
	}
}

func TestTruncatedTreeErrorsPropagate(t *testing.T) {
	srv, c1 := bigRepo(t)
	tree, err := srv.Client("").Tree(ctx, "o", "r", c1)
	if err != nil {
		t.Fatal(err)
	}
	srv.RateLimited(true)
	var rl *github.RateLimitError
	if _, err := tree.Children(ctx, "a"); !errors.As(err, &rl) {
		t.Errorf("Children: %v, want RateLimitError", err)
	}
	if _, err := tree.Files(ctx, ""); !errors.As(err, &rl) {
		t.Errorf("Files: %v, want RateLimitError", err)
	}
	// A failure leaves nothing half-loaded: retrying later works.
	srv.RateLimited(false)
	if kids, err := tree.Children(ctx, "a"); err != nil || len(kids) != 2 {
		t.Errorf("retry: %v, %v", kids, err)
	}
}

func TestTreeConcurrentUse(t *testing.T) {
	srv, c1 := bigRepo(t)
	tree, err := srv.Client("").Tree(ctx, "o", "r", c1)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := tree.Files(ctx, ""); err != nil {
				t.Error(err)
			}
			_ = tree.All()
			if _, err := tree.Lookup(ctx, "a/b/two.txt"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if got := len(tree.All()); got != 9 {
		t.Errorf("All = %d", got)
	}
}

func TestTreeAgainstLargeRepoIsOneRequest(t *testing.T) {
	srv := githubtest.New(t)
	files := map[string]string{}
	for d := 0; d < 20; d++ {
		for f := 0; f < 25; f++ {
			files[fmt.Sprintf("d%02d/f%02d.txt", d, f)] = fmt.Sprint(d, f)
		}
	}
	c1 := srv.AddRepo("o", "r").Commit("main", files)
	tree, err := srv.Client("").Tree(ctx, "o", "r", c1)
	if err != nil {
		t.Fatal(err)
	}
	if all, _ := tree.Files(ctx, ""); len(all) != 500 {
		t.Errorf("files = %d", len(all))
	}
	if n := srv.Count("api", "/git/trees/"); n != 1 {
		t.Errorf("tree requests = %d, want 1", n)
	}
}

func TestTreeLoaded(t *testing.T) {
	t.Run("a complete tree knows every directory", func(t *testing.T) {
		srv := githubtest.New(t)
		c1 := srv.AddRepo("o", "r").Commit("main", map[string]string{"a/b/c": "1", "d/e": "2", "empty-parent/x": "3"})
		tree, err := srv.Client("").Tree(ctx, "o", "r", c1)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range []string{"", "a", "a/b", "d", "empty-parent", "/a/", "a/b/"} {
			if !tree.Loaded(d) {
				t.Errorf("Loaded(%q) = false", d)
			}
		}
		if tree.Loaded("nope") || tree.Loaded("a/b/c") {
			t.Error("unknown paths and files are not loaded directories")
		}
	})
	t.Run("a lazy tree knows only the directories it opened", func(t *testing.T) {
		srv, c1 := bigRepo(t)
		tree, err := srv.Client("").Tree(ctx, "o", "r", c1)
		if err != nil {
			t.Fatal(err)
		}
		if !tree.Loaded("") || tree.Loaded("a") || tree.Loaded("c") {
			t.Errorf("after open: root %v, a %v, c %v", tree.Loaded(""), tree.Loaded("a"), tree.Loaded("c"))
		}
		before := srv.Count("api", "/git/trees/")
		if _, err := tree.Children(ctx, "a"); err != nil {
			t.Fatal(err)
		}
		if !tree.Loaded("a") || tree.Loaded("a/b") || tree.Loaded("c") {
			t.Errorf("after opening a: a %v, a/b %v, c %v", tree.Loaded("a"), tree.Loaded("a/b"), tree.Loaded("c"))
		}
		if srv.Count("api", "/git/trees/")-before != 1 {
			t.Error("opening a directory costs one request")
		}
		// Asking whether something is loaded never makes a request.
		before = srv.Count("api", "/git/trees/")
		_ = tree.Loaded("a/b")
		_ = tree.Loaded("c")
		if srv.Count("api", "/git/trees/") != before {
			t.Error("Loaded must not make requests")
		}
	})
}
