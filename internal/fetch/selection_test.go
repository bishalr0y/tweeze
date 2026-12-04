package fetch_test

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bishalr0y/tweeze/internal/fetch"
	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/github/githubtest"
)

func TestCommonParent(t *testing.T) {
	for _, c := range []struct {
		paths []string
		want  string
	}{
		{nil, ""},
		{[]string{"a/b/c.txt"}, "a/b"},
		{[]string{"top.txt"}, ""},
		{[]string{"examples/a/x.ts", "examples/a/sub/y.ts"}, "examples/a"},
		{[]string{"examples/a", "examples/b"}, "examples"},
		{[]string{"examples/a/x.ts", "examples/b/y.ts"}, "examples"},
		{[]string{"a/b/c", "x/y/z"}, ""},
		{[]string{"top.txt", "a/b.txt"}, ""},
		{[]string{"a/b/c", "a/b/d", "a/e"}, "a"},
		{[]string{"a/b/", "a/c/"}, "a"}, // trailing slashes are ignored
		{[]string{"ab/x", "abc/y"}, ""}, // segments, not string prefixes
	} {
		if got := fetch.CommonParent(c.paths); got != c.want {
			t.Errorf("CommonParent(%v) = %q, want %q", c.paths, got, c.want)
		}
	}
}

func selectionEnv(t *testing.T) *env {
	t.Helper()
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Apply("main",
		githubtest.File("README.md", "# readme"),
		githubtest.File("examples/a/x.ts", "x"),
		githubtest.File("examples/a/sub/y.ts", "y"),
		githubtest.File("examples/a/sub/deep/z.ts", "z"),
		githubtest.File("examples/a/other.ts", "other"),
		githubtest.File("examples/ab.txt", "ab"),
		githubtest.File("examples/b/b.txt", "b"),
		githubtest.File("examples/c/c.txt", "c"),
		githubtest.File("docs/guide.md", "guide"),
		githubtest.Submodule("examples/a/vendored", "1111111111111111111111111111111111111111"),
	)
	return newEnv(t, "", "o/r", srv)
}

func (e *env) selection(t *testing.T, out string, paths ...string) *fetch.Plan {
	t.Helper()
	p, err := fetch.NewSelectionPlan(ctx, e.tree, e.res, paths, out)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func rels(p *fetch.Plan) []string {
	var out []string
	for _, j := range p.Jobs {
		out = append(out, j.Rel)
	}
	return out
}

func TestSelectionKeepsPathsRelativeToTheCommonParent(t *testing.T) {
	e := selectionEnv(t)
	dest := inTmp(t)
	p := e.selection(t, dest, "examples/a/x.ts", "examples/a/sub/y.ts")
	if got := rels(p); !reflect.DeepEqual(got, []string{"sub/y.ts", "x.ts"}) {
		t.Errorf("rels = %v", got)
	}
	done(t, run(t, e.client, p, fetch.Options{}))
	if got := tree(t, dest); !reflect.DeepEqual(got, map[string]string{"x.ts": "x", "sub/y.ts": "y"}) {
		t.Errorf("on disk: %v", got)
	}
}

func TestSelectionOfFoldersAndFiles(t *testing.T) {
	e := selectionEnv(t)
	dest := inTmp(t)
	p := e.selection(t, dest, "examples/a/sub", "examples/b", "examples/a/x.ts")
	// Common parent is examples: folders keep their names.
	done(t, run(t, e.client, p, fetch.Options{}))
	want := map[string]string{"a/sub/y.ts": "y", "a/sub/deep/z.ts": "z", "a/x.ts": "x", "b/b.txt": "b"}
	if got := tree(t, dest); !reflect.DeepEqual(got, want) {
		t.Errorf("on disk: %v, want %v", got, want)
	}
}

func TestSelectionAcrossTheRepositoryRoot(t *testing.T) {
	e := selectionEnv(t)
	p := e.selection(t, "", "README.md", "docs")
	if p.Resolved.Path != "" || p.Dest != "r" {
		t.Errorf("a selection at the root is named after the repository: dest %q, path %q", p.Dest, p.Resolved.Path)
	}
	if got := rels(p); !reflect.DeepEqual(got, []string{"README.md", "docs/guide.md"}) {
		t.Errorf("rels = %v", got)
	}
}

func TestSelectionDefaultDestinationIsTheBaseNameOfTheCommonParent(t *testing.T) {
	e := selectionEnv(t)
	if p := e.selection(t, "", "examples/a/x.ts", "examples/a/other.ts"); p.Dest != "a" {
		t.Errorf("dest = %q, want a", p.Dest)
	}
	if p := e.selection(t, "", "examples/a", "examples/b"); p.Dest != "examples" {
		t.Errorf("dest = %q, want examples", p.Dest)
	}
}

func TestSelectionOfOneItemBehavesLikeGet(t *testing.T) {
	e := selectionEnv(t)
	// One folder: its contents, in a folder named after it.
	p := e.selection(t, "", "examples/a/sub")
	if p.Dest != "sub" || !reflect.DeepEqual(rels(p), []string{"deep/z.ts", "y.ts"}) {
		t.Errorf("dest %q rels %v", p.Dest, rels(p))
	}
	// One file: a file at the destination.
	p = e.selection(t, "", "examples/a/x.ts")
	if p.IsDir || p.Dest != "x.ts" {
		t.Errorf("dest %q isDir %v", p.Dest, p.IsDir)
	}
}

func TestSelectionDropsPathsCoveredByAFolderAndDuplicates(t *testing.T) {
	e := selectionEnv(t)
	p := e.selection(t, "", "examples/a/x.ts", "examples/a", "examples/a", "examples/a/sub/y.ts", "docs")
	// "examples/a" covers the two files; "docs" is a separate item at the root.
	if got := rels(p); len(got) != 6 || got[0] != "docs/guide.md" {
		t.Errorf("rels = %v", got)
	}
	seen := map[string]bool{}
	for _, r := range rels(p) {
		if seen[r] {
			t.Errorf("%s planned twice", r)
		}
		seen[r] = true
	}
	// Names that merely share a prefix are not nested.
	if got := rels(e.selection(t, "", "examples/a", "examples/ab.txt")); got[0] != "a/other.ts" || got[len(got)-1] != "ab.txt" {
		t.Errorf("examples/ab.txt is not inside examples/a: %v", got)
	}
}

func TestSelectionErrors(t *testing.T) {
	e := selectionEnv(t)
	if _, err := fetch.NewSelectionPlan(ctx, e.tree, e.res, nil, ""); err == nil {
		t.Error("an empty selection must be an error")
	}
	if _, err := fetch.NewSelectionPlan(ctx, e.tree, e.res, []string{"README.md", "nope/missing.txt"}, ""); err == nil {
		t.Error("a path that does not exist must be an error")
	}
	existing := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(existing, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := fetch.NewSelectionPlan(ctx, e.tree, e.res, []string{"docs", "README.md"}, existing); err == nil {
		t.Error("a destination that is an existing file must be an error")
	}
}

func TestSelectionWithASubmoduleWarnsAndSkipsIt(t *testing.T) {
	e := selectionEnv(t)
	dest := inTmp(t)
	p := e.selection(t, dest, "examples/a/vendored", "examples/a/x.ts")
	evs := run(t, e.client, p, fetch.Options{})
	d := done(t, evs)
	if d.Files != 1 {
		t.Errorf("files = %d", d.Files)
	}
	if w := warnings(evs); len(w) != 1 || w[0].Path != "vendored" {
		t.Errorf("warnings = %v", w)
	}
}

func TestSelectionInALazilyLoadedTree(t *testing.T) {
	e := selectionEnv(t)
	e.srv.TruncateTrees(true)
	e = newEnv(t, "", "o/r", e.srv)
	if !e.tree.Lazy() {
		t.Fatal("expected a lazy tree")
	}
	dest := inTmp(t)
	p := e.selection(t, dest, "examples/a/sub", "docs/guide.md")
	done(t, run(t, e.client, p, fetch.Options{}))
	want := map[string]string{"examples/a/sub/y.ts": "y", "examples/a/sub/deep/z.ts": "z", "docs/guide.md": "guide"}
	if got := tree(t, dest); !reflect.DeepEqual(got, want) {
		t.Errorf("on disk: %v", got)
	}
}

func TestWithDestRetargetsWithoutTheNetwork(t *testing.T) {
	e := selectionEnv(t)
	p := e.selection(t, "", "examples/a/x.ts", "examples/a/sub/y.ts")
	e.srv.ResetRequests()
	q, err := p.WithDest("elsewhere")
	if err != nil {
		t.Fatal(err)
	}
	if q.Dest != "elsewhere" || q.Jobs[0].Local != filepath.Join("elsewhere", "sub", "y.ts") || q.Jobs[1].Local != filepath.Join("elsewhere", "x.ts") {
		t.Errorf("dest %q, locals %q %q", q.Dest, q.Jobs[0].Local, q.Jobs[1].Local)
	}
	if p.Dest != "a" || p.Jobs[1].Local != filepath.Join("a", "x.ts") {
		t.Error("the original plan must not change")
	}
	if n := len(e.srv.Requests()); n != 0 {
		t.Errorf("%d requests: retargeting must not touch GitHub", n)
	}
	// An empty destination goes back to the default.
	if r, _ := q.WithDest(""); r.Dest != "a" {
		t.Errorf("default dest = %q", r.Dest)
	}
	// A single file follows the file rules: an existing directory gets the file inside.
	f := e.selection(t, "", "examples/a/x.ts")
	dir := t.TempDir()
	g, err := f.WithDest(dir)
	if err != nil || g.Dest != filepath.Join(dir, "x.ts") || g.Jobs[0].Local != g.Dest {
		t.Errorf("file plan retargeted to a directory: %q %v", g.Dest, err)
	}
	if _, err := p.WithDest(filepath.Join(dir, "x.ts")); err != nil {
		t.Errorf("a new path is fine: %v", err)
	}
	existing := filepath.Join(dir, "afile")
	_ = os.WriteFile(existing, []byte("x"), 0o644)
	if _, err := p.WithDest(existing); err == nil {
		t.Error("a folder plan onto an existing file must be an error")
	}
}

func TestConflictsListsExistingFiles(t *testing.T) {
	e := selectionEnv(t)
	dest := inTmp(t)
	p := e.selection(t, dest, "examples/a/x.ts", "examples/a/sub/y.ts", "examples/a/vendored")
	if c, err := p.Conflicts(); err != nil || len(c) != 0 {
		t.Fatalf("nothing exists yet: %v %v", c, err)
	}
	if err := os.MkdirAll(filepath.Join(dest, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dest, "x.ts"), []byte("old"), 0o644)
	_ = os.WriteFile(filepath.Join(dest, "vendored"), []byte("a file where a submodule would be"), 0o644)
	c, err := p.Conflicts()
	if err != nil || len(c) != 1 || c[0] != filepath.Join(dest, "x.ts") {
		t.Errorf("conflicts = %v, %v (a skipped submodule is never a conflict)", c, err)
	}
	// A directory where a file belongs cannot be forced.
	if err := os.MkdirAll(filepath.Join(dest, "sub", "y.ts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Conflicts(); err == nil || !strings.Contains(err.Error(), "a directory exists") {
		t.Errorf("err = %v", err)
	}
}

func TestRunStillRefusesToOverwriteAfterTheRefactor(t *testing.T) {
	e := selectionEnv(t)
	dest := inTmp(t)
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dest, "x.ts"), []byte("mine"), 0o644)
	p := e.selection(t, dest, "examples/a/x.ts", "examples/a/other.ts")
	evs := run(t, e.client, p, fetch.Options{})
	if err := failed(t, evs); !strings.Contains(fmt.Sprint(err), "refusing to overwrite 1") {
		t.Errorf("err = %v", err)
	}
	if got := tree(t, dest); len(got) != 1 || got["x.ts"] != "mine" {
		t.Errorf("nothing may be written: %v", got)
	}
	done(t, run(t, e.client, p, fetch.Options{Force: true}))
	if tree(t, dest)["x.ts"] != "x" {
		t.Error("force overwrites")
	}
}

func TestPlanItemsRecordWhatWasAskedFor(t *testing.T) {
	e := selectionEnv(t)
	dest := filepath.Join(t.TempDir(), "out")

	// Several paths: one item each, laid out beneath the destination.
	p := e.selection(t, dest, "examples/a/sub", "examples/a/x.ts", "examples/b")
	want := []fetch.Item{
		{Path: "examples/a/sub", IsDir: true, Dest: filepath.Join(dest, "a", "sub")},
		{Path: "examples/a/x.ts", IsDir: false, Dest: filepath.Join(dest, "a", "x.ts")},
		{Path: "examples/b", IsDir: true, Dest: filepath.Join(dest, "b")},
	}
	if !reflect.DeepEqual(p.Items, want) {
		t.Errorf("items:\n got  %+v\n want %+v", p.Items, want)
	}

	// One folder, one file, and the plain NewPlan agree with the destination.
	p = e.selection(t, dest, "examples/a")
	if len(p.Items) != 1 || p.Items[0] != (fetch.Item{Path: "examples/a", IsDir: true, Dest: p.Dest}) {
		t.Errorf("one folder: %+v (dest %s)", p.Items, p.Dest)
	}
	p = e.selection(t, dest, "examples/a/x.ts")
	if len(p.Items) != 1 || p.Items[0] != (fetch.Item{Path: "examples/a/x.ts", IsDir: false, Dest: p.Dest}) {
		t.Errorf("one file: %+v (dest %s)", p.Items, p.Dest)
	}
	np, err := fetch.NewPlan(ctx, e.tree, withPath(e.res, "examples/a"), dest)
	if err != nil || len(np.Items) != 1 || np.Items[0] != (fetch.Item{Path: "examples/a", IsDir: true, Dest: dest}) {
		t.Errorf("NewPlan: %+v %v", np.Items, err)
	}
}

func TestWithDestRetargetsTheItemsToo(t *testing.T) {
	e := selectionEnv(t)
	p := e.selection(t, "", "examples/a/sub", "examples/a/x.ts")
	q, err := p.WithDest("elsewhere")
	if err != nil {
		t.Fatal(err)
	}
	want := []fetch.Item{
		{Path: "examples/a/sub", IsDir: true, Dest: filepath.Join("elsewhere", "sub")},
		{Path: "examples/a/x.ts", IsDir: false, Dest: filepath.Join("elsewhere", "x.ts")},
	}
	if !reflect.DeepEqual(q.Items, want) {
		t.Errorf("items = %+v", q.Items)
	}
	if p.Items[0].Dest != filepath.Join("a", "sub") {
		t.Errorf("the original plan changed: %+v", p.Items)
	}
	// A single folder follows the destination itself.
	one, _ := e.selection(t, "", "examples/a/sub").WithDest("moved")
	if one.Items[0].Dest != "moved" {
		t.Errorf("single folder item dest = %q", one.Items[0].Dest)
	}
}

func withPath(r github.Resolved, p string) github.Resolved {
	r.Path = p
	return r
}
