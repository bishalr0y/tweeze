package lock_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/bishalr0y/tweeze/internal/fetch"
	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/github/githubtest"
	"github.com/bishalr0y/tweeze/internal/lock"
	"github.com/bishalr0y/tweeze/internal/source"
)

type trackEnv struct {
	srv  *githubtest.Server
	res  github.Resolved
	tree *github.Tree
	proj string // a git project to track into
}

func newTrackEnv(t *testing.T) *trackEnv {
	t.Helper()
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Apply("main",
		githubtest.File("README.md", "# readme"),
		githubtest.File("examples/a/x.ts", "x"),
		githubtest.File("examples/a/sub/y.ts", "y"),
		githubtest.File("examples/b/b.txt", "b"),
		githubtest.Submodule("examples/b/vendored", "1111111111111111111111111111111111111111"),
	)
	c := srv.Client("")
	src, err := source.Parse("o/r")
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Resolve(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := c.Tree(context.Background(), "o", "r", res.Commit)
	if err != nil {
		t.Fatal(err)
	}
	proj := t.TempDir()
	if err := os.Mkdir(filepath.Join(proj, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	return &trackEnv{srv: srv, res: res, tree: tree, proj: proj}
}

func (e *trackEnv) plan(t *testing.T, out string, paths ...string) *fetch.Plan {
	t.Helper()
	p, err := fetch.NewSelectionPlan(context.Background(), e.tree, e.res, paths, out)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func byDest(es []lock.Entry) map[string]lock.Entry {
	m := map[string]lock.Entry{}
	for _, e := range es {
		m[e.Dest] = e
	}
	return m
}

func TestNewEntriesForOneFolder(t *testing.T) {
	e := newTrackEnv(t)
	p := e.plan(t, filepath.Join(e.proj, "vendor", "a"), "examples/a")
	es, err := lock.NewEntries(p, e.proj, e.proj)
	if err != nil || len(es) != 1 {
		t.Fatalf("%v %v", es, err)
	}
	got := es[0]
	if got.Source != "o/r" || got.Path != "examples/a" || got.Ref != "main" || got.Commit != e.res.Commit || got.Dest != "vendor/a" || got.IsFile() {
		t.Errorf("entry = %+v", got)
	}
	if len(got.Files) != 2 || got.Files["x.ts"] == "" || got.Files["sub/y.ts"] == "" {
		t.Errorf("files = %v", got.Files)
	}
}

func TestNewEntriesForOneFile(t *testing.T) {
	e := newTrackEnv(t)
	p := e.plan(t, filepath.Join(e.proj, "x.ts"), "examples/a/x.ts")
	es, err := lock.NewEntries(p, e.proj, e.proj)
	if err != nil || len(es) != 1 {
		t.Fatalf("%v %v", es, err)
	}
	if !es[0].IsFile() || es[0].Dest != "x.ts" || es[0].Path != "examples/a/x.ts" || len(es[0].Files) != 1 || es[0].Files["x.ts"] == "" {
		t.Errorf("entry = %+v", es[0])
	}
}

func TestNewEntriesForSeveralItemsIsOneEntryEachUnderTheDestination(t *testing.T) {
	e := newTrackEnv(t)
	// A folder, a file inside another folder, and a folder holding a submodule.
	p := e.plan(t, filepath.Join(e.proj, "out"), "examples/a/sub", "examples/a/x.ts", "examples/b")
	es, err := lock.NewEntries(p, e.proj, e.proj)
	if err != nil {
		t.Fatal(err)
	}
	m := byDest(es)
	if len(es) != 3 {
		t.Fatalf("entries = %+v", es)
	}
	// Common parent is "examples": dests keep the layout beneath it.
	sub, x, b := m["out/a/sub"], m["out/a/x.ts"], m["out/b"]
	if sub.Path != "examples/a/sub" || sub.IsFile() || !reflect.DeepEqual(keys(sub.Files), []string{"y.ts"}) {
		t.Errorf("sub = %+v", sub)
	}
	if x.Path != "examples/a/x.ts" || !x.IsFile() || !reflect.DeepEqual(keys(x.Files), []string{"x.ts"}) {
		t.Errorf("x = %+v", x)
	}
	if b.Path != "examples/b" || !reflect.DeepEqual(keys(b.Files), []string{"b.txt"}) {
		t.Errorf("b = %+v (the submodule is never tracked)", b)
	}
	// Every entry is valid for the lockfile and they do not overlap.
	f := lock.New()
	for _, en := range es {
		if err := f.Upsert(en); err != nil {
			t.Errorf("%s: %v", en.Dest, err)
		}
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestNewEntriesOfTheWholeRepository(t *testing.T) {
	e := newTrackEnv(t)
	p, err := fetch.NewPlan(context.Background(), e.tree, e.res, filepath.Join(e.proj, "all"))
	if err != nil {
		t.Fatal(err)
	}
	es, err := lock.NewEntries(p, e.proj, e.proj)
	if err != nil || len(es) != 1 || es[0].Path != "" || es[0].Files["README.md"] == "" || es[0].Files["examples/a/sub/y.ts"] == "" {
		t.Errorf("%+v %v", es, err)
	}
}

func TestNewEntriesRefusesADestinationOutsideTheLockDirectory(t *testing.T) {
	e := newTrackEnv(t)
	p := e.plan(t, filepath.Join(t.TempDir(), "elsewhere"), "examples/a")
	if _, err := lock.NewEntries(p, e.proj, e.proj); err == nil || !strings.Contains(err.Error(), "must be inside") {
		t.Errorf("err = %v", err)
	}
}

func TestNewEntriesTakesRelativeDestinationsFromCwd(t *testing.T) {
	e := newTrackEnv(t)
	p := e.plan(t, "vendor/a", "examples/a")
	es, err := lock.NewEntries(p, e.proj, e.proj)
	if err != nil || es[0].Dest != "vendor/a" {
		t.Errorf("%+v %v", es, err)
	}
	sub := filepath.Join(e.proj, "deep")
	es, err = lock.NewEntries(p, sub, e.proj)
	if err != nil || es[0].Dest != "deep/vendor/a" {
		t.Errorf("from a subdirectory: %+v %v", es, err)
	}
}

func TestPrepareAndCommit(t *testing.T) {
	e := newTrackEnv(t)
	p := e.plan(t, filepath.Join(e.proj, "out"), "examples/a", "examples/b")
	pend, err := lock.Prepare(e.proj, p, false)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(e.proj, lock.FileName); pend.Path != want || len(pend.Entries) != 2 {
		t.Errorf("path %s, %d entries", pend.Path, len(pend.Entries))
	}
	if _, err := os.Stat(pend.Path); err == nil {
		t.Error("Prepare must not create the lockfile")
	}
	if err := pend.Commit(); err != nil {
		t.Fatal(err)
	}
	lf, err := lock.Load(pend.Path)
	if err != nil || len(lf.Entries) != 2 || lf.Find("out/a") == nil || lf.Find("out/b") == nil {
		t.Errorf("%+v %v", lf, err)
	}
}

func TestPrepareFindsTheNearestLockfileAboveCwd(t *testing.T) {
	e := newTrackEnv(t)
	first := e.plan(t, filepath.Join(e.proj, "one"), "examples/a")
	pend, err := lock.Prepare(e.proj, first, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := pend.Commit(); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(e.proj, "deep", "er")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	second := e.plan(t, filepath.Join(sub, "two"), "examples/b")
	pend, err = lock.Prepare(sub, second, false)
	if err != nil {
		t.Fatal(err)
	}
	if pend.Path != filepath.Join(e.proj, lock.FileName) || pend.Entries[0].Dest != "deep/er/two" {
		t.Errorf("path %s dest %s", pend.Path, pend.Entries[0].Dest)
	}
	if err := pend.Commit(); err != nil {
		t.Fatal(err)
	}
	if lf, _ := lock.Load(pend.Path); len(lf.Entries) != 2 {
		t.Errorf("entries = %+v", lf.Entries)
	}
}

func TestPrepareRefusesWhatIsAlreadyTrackedUnlessForced(t *testing.T) {
	e := newTrackEnv(t)
	p := e.plan(t, filepath.Join(e.proj, "out"), "examples/a", "examples/b")
	pend, _ := lock.Prepare(e.proj, p, false)
	if err := pend.Commit(); err != nil {
		t.Fatal(err)
	}
	_, err := lock.Prepare(e.proj, p, false)
	var at *lock.AlreadyTrackedError
	if !errors.As(err, &at) || !reflect.DeepEqual(at.Dests, []string{"out/a", "out/b"}) {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(err.Error(), "2 destinations are already tracked (out/a, out/b); use --force") {
		t.Errorf("message = %q", err)
	}
	// One item says it in the singular, as "tweeze add" always has.
	one := e.plan(t, filepath.Join(e.proj, "single"), "examples/a")
	pend, _ = lock.Prepare(e.proj, one, false)
	if err := pend.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := lock.Prepare(e.proj, one, false); err == nil || !strings.HasPrefix(err.Error(), "single is already tracked; use --force to re-add it") {
		t.Errorf("single message = %v", err)
	}
	if _, err := lock.Prepare(e.proj, p, true); err != nil {
		t.Errorf("force must allow re-adding: %v", err)
	}
}

func TestPrepareRefusesOverlapsBeforeAnythingIsWritten(t *testing.T) {
	e := newTrackEnv(t)
	whole := e.plan(t, filepath.Join(e.proj, "out"), "examples/a")
	pend, _ := lock.Prepare(e.proj, whole, false)
	if err := pend.Commit(); err != nil {
		t.Fatal(err)
	}
	inside := e.plan(t, filepath.Join(e.proj, "out", "nested"), "examples/b")
	if _, err := lock.Prepare(e.proj, inside, false); !errors.Is(err, lock.ErrOverlap) {
		t.Errorf("err = %v, want an overlap", err)
	}
}

func TestPrepareWithABrokenLockfile(t *testing.T) {
	e := newTrackEnv(t)
	if err := os.WriteFile(filepath.Join(e.proj, lock.FileName), []byte("not [toml"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := lock.Prepare(e.proj, e.plan(t, "x", "examples/a"), false); err == nil {
		t.Error("a broken lockfile must be an error, not silently replaced")
	}
}
