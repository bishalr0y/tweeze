package fetch_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bishalr0y/tweeze/internal/fetch"
	"github.com/bishalr0y/tweeze/internal/githash"
	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/github/githubtest"
	"github.com/bishalr0y/tweeze/internal/source"
)

var ctx = context.Background()

// env is a fake GitHub plus a client, a resolved source and its tree.
type env struct {
	srv    *githubtest.Server
	client *github.Client
	res    github.Resolved
	tree   *github.Tree
}

func newEnv(t *testing.T, token, src string, srv *githubtest.Server) *env {
	t.Helper()
	s, err := source.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	c := srv.Client(token)
	res, err := c.Resolve(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := c.Tree(ctx, res.Owner, res.Repo, res.Commit)
	if err != nil {
		t.Fatal(err)
	}
	return &env{srv: srv, client: c, res: res, tree: tree}
}

func (e *env) plan(t *testing.T, out string) *fetch.Plan {
	t.Helper()
	p, err := fetch.NewPlan(ctx, e.tree, e.res, out)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func drain(ch <-chan fetch.Event) []fetch.Event {
	var evs []fetch.Event
	for e := range ch {
		evs = append(evs, e)
	}
	return evs
}

func run(t *testing.T, c fetch.Content, p *fetch.Plan, opts fetch.Options) []fetch.Event {
	t.Helper()
	return drain(fetch.Run(ctx, c, p, opts))
}

func failed(t *testing.T, evs []fetch.Event) error {
	t.Helper()
	f, ok := evs[len(evs)-1].(fetch.Failed)
	if !ok {
		t.Fatalf("last event = %#v, want Failed", evs[len(evs)-1])
	}
	return f.Err
}

func done(t *testing.T, evs []fetch.Event) fetch.Done {
	t.Helper()
	d, ok := evs[len(evs)-1].(fetch.Done)
	if !ok {
		t.Fatalf("last event = %#v, want Done (events: %v)", evs[len(evs)-1], evs)
	}
	return d
}

func warnings(evs []fetch.Event) []fetch.Warning {
	var out []fetch.Warning
	for _, e := range evs {
		if w, ok := e.(fetch.Warning); ok {
			out = append(out, w)
		}
	}
	return out
}

// tree returns every file under dir as relative path -> content.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		if d.Type()&fs.ModeSymlink != 0 {
			target, _ := os.Readlink(p)
			out[filepath.ToSlash(rel)] = "-> " + target
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return out
}

func noTmpFiles(t *testing.T, dir string) {
	t.Helper()
	for p := range tree(t, dir) {
		if strings.HasSuffix(p, ".tweeze-tmp") {
			t.Errorf("leftover temp file %s", p)
		}
	}
}

func inTmp(t *testing.T) (dest string) {
	t.Helper()
	return filepath.Join(t.TempDir(), "out")
}

// contentFunc adapts a function to fetch.Content.
type contentFunc func(ctx context.Context, owner, repo, commit, path string) (io.ReadCloser, error)

func (f contentFunc) FileContent(ctx context.Context, owner, repo, commit, path string) (io.ReadCloser, error) {
	return f(ctx, owner, repo, commit, path)
}

func readAll(rc io.ReadCloser) ([]byte, error) {
	defer func() { _ = rc.Close() }()
	return io.ReadAll(rc)
}

var sampleFiles = map[string]string{
	"examples/app/package.json":    `{"name":"app"}`,
	"examples/app/src/main.go":     "package main\n",
	"examples/app/src/deep/x/y.go": "package y\n",
	"examples/app/bin/blob.dat":    "\x00\x01\x02\xff\xfe",
	"examples/app/empty.txt":       "",
	"examples/other/ignored.txt":   "not selected",
	"README.md":                    "# readme\n",
}

func TestDownloadDirectoryPublic(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", sampleFiles)
	e := newEnv(t, "", "o/r/examples/app", srv)
	dest := inTmp(t)

	evs := run(t, e.client, e.plan(t, dest), fetch.Options{Jobs: 4})

	want := map[string]string{
		"package.json": `{"name":"app"}`, "src/main.go": "package main\n", "src/deep/x/y.go": "package y\n",
		"bin/blob.dat": "\x00\x01\x02\xff\xfe", "empty.txt": "",
	}
	got := tree(t, dest)
	if len(got) != len(want) {
		t.Errorf("files = %v", got)
	}
	for p, c := range want {
		if got[p] != c {
			t.Errorf("%s = %q, want %q", p, got[p], c)
		}
	}
	d := done(t, evs)
	if d.Files != 5 || d.Bytes != int64(len(`{"name":"app"}`)+len("package main\n")+len("package y\n")+5) || d.Elapsed <= 0 {
		t.Errorf("done = %+v", d)
	}
	noTmpFiles(t, dest)
}

func TestEventStreamShape(t *testing.T) {
	srv := githubtest.New(t)
	files := map[string]string{}
	for i := 0; i < 40; i++ {
		files[fmt.Sprintf("d/f%02d.txt", i)] = strings.Repeat("x", i+1)
	}
	srv.AddRepo("o", "r").Commit("main", files)
	e := newEnv(t, "", "o/r/d", srv)
	dest := inTmp(t)

	ch := fetch.Run(ctx, e.client, e.plan(t, dest), fetch.Options{Jobs: 8})
	var evs []fetch.Event
	for ev := range ch {
		evs = append(evs, ev)
	}
	if _, open := <-ch; open {
		t.Error("channel must be closed after the last event")
	}

	planned, ok := evs[0].(fetch.Planned)
	if !ok || planned.Files != 40 || planned.Bytes != 40*41/2 {
		t.Fatalf("first event = %#v, want Planned{40, 820}", evs[0])
	}
	d := done(t, evs)
	if d.Files != 40 || d.Bytes != planned.Bytes {
		t.Errorf("done = %+v", d)
	}
	started, finished := map[string]int{}, map[string]fetch.FileDone{}
	lastProgress := map[string]int64{}
	order := map[string]int{} // event index of start/done per file
	for i, ev := range evs[1 : len(evs)-1] {
		switch ev := ev.(type) {
		case fetch.FileStarted:
			started[ev.Path]++
			order[ev.Path] = i
		case fetch.FileDone:
			if _, ok := started[ev.Path]; !ok || order[ev.Path] > i {
				t.Errorf("FileDone for %s before FileStarted", ev.Path)
			}
			finished[ev.Path] = ev
		case fetch.Progress:
			if ev.Bytes < lastProgress[ev.Path] {
				t.Errorf("progress for %s went backwards", ev.Path)
			}
			lastProgress[ev.Path] = ev.Bytes
		default:
			t.Errorf("unexpected middle event %#v", ev)
		}
	}
	if len(started) != 40 || len(finished) != 40 {
		t.Errorf("started %d, finished %d, want 40 each", len(started), len(finished))
	}
	for p, n := range started {
		if n != 1 {
			t.Errorf("%s started %d times", p, n)
		}
	}
	for p, b := range lastProgress {
		if b > finished[p].Bytes {
			t.Errorf("progress for %s (%d) exceeds file size %d", p, b, finished[p].Bytes)
		}
	}
	for p, c := range tree(t, dest) {
		if finished[p].Bytes != int64(len(c)) {
			t.Errorf("%s: FileDone says %d bytes, file has %d", p, finished[p].Bytes, len(c))
		}
	}
}

func TestDownloadSingleFileDestinationRules(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"dir/a.txt": "A", "b.txt": "B"})
	base := t.TempDir()
	existing := filepath.Join(base, "existing")
	if err := os.Mkdir(existing, 0o755); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ out, want string }{
		{filepath.Join(base, "renamed.txt"), filepath.Join(base, "renamed.txt")},
		{existing, filepath.Join(existing, "a.txt")},
		{filepath.Join(base, "newdir") + "/", filepath.Join(base, "newdir", "a.txt")},
	} {
		e := newEnv(t, "", "o/r/dir/a.txt", srv)
		p := e.plan(t, tc.out)
		if p.IsDir || p.Dest != tc.want {
			t.Errorf("-o %q: plan dest = %q (dir=%v), want %q", tc.out, p.Dest, p.IsDir, tc.want)
		}
		evs := run(t, e.client, p, fetch.Options{})
		if d := done(t, evs); d.Files != 1 || d.Bytes != 1 {
			t.Errorf("done = %+v", d)
		}
		if b, err := os.ReadFile(tc.want); err != nil || string(b) != "A" {
			t.Errorf("%s: %q, %v", tc.want, b, err)
		}
	}
}

func TestDownloadRepoRoot(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"a.txt": "A", "d/b.txt": "B"})
	e := newEnv(t, "", "o/r", srv)
	p := e.plan(t, "")
	if p.Dest != "r" {
		t.Errorf("repo root default dest = %q, want %q", p.Dest, "r")
	}
	dest := inTmp(t)
	evs := run(t, e.client, e.plan(t, dest), fetch.Options{})
	if d := done(t, evs); d.Files != 2 {
		t.Errorf("done = %+v", d)
	}
	if got := tree(t, dest); got["a.txt"] != "A" || got["d/b.txt"] != "B" {
		t.Errorf("tree = %v", got)
	}
}

func TestDownloadPrivateRepoWithToken(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "priv", githubtest.Private(true)).Commit("main", map[string]string{"d/a": "A", "d/b": "B", "d/c": "C"})
	srv.RequireToken("tok")
	e := newEnv(t, "tok", "o/priv/d", srv)
	dest := inTmp(t)

	// Raw is refused for every file, so each repo-level fallback hits the contents API.
	srv.FailNext("/priv/"+e.res.Commit, 404, 1000)
	evs := run(t, e.client, e.plan(t, dest), fetch.Options{Jobs: 3})

	if d := done(t, evs); d.Files != 3 {
		t.Fatalf("done = %+v", d)
	}
	if got := tree(t, dest); got["a"] != "A" || got["b"] != "B" || got["c"] != "C" {
		t.Errorf("tree = %v", got)
	}
	if srv.Count("api", "/contents/") != 3 {
		t.Errorf("contents API requests = %d, want 3", srv.Count("api", "/contents/"))
	}
	for _, r := range srv.Requests() {
		if r.Host == "api" && r.Authorization != "Bearer tok" {
			t.Errorf("request without the token: %+v", r)
		}
	}
}

func TestDownloadTruncatedTreeLazily(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", sampleFiles)
	srv.TruncateTrees(true)
	e := newEnv(t, "", "o/r/examples/app", srv)
	if !e.tree.Lazy() {
		t.Fatal("tree should be lazy")
	}
	dest := inTmp(t)
	evs := run(t, e.client, e.plan(t, dest), fetch.Options{})
	if d := done(t, evs); d.Files != 5 {
		t.Errorf("done = %+v", d)
	}
	if got := tree(t, dest); got["src/deep/x/y.go"] != "package y\n" {
		t.Errorf("tree = %v", got)
	}
}

func TestRefuseToOverwriteWithoutForce(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"d/a": "new A", "d/b": "new B", "d/c": "new C"})
	e := newEnv(t, "", "o/r/d", srv)
	dest := inTmp(t)
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "b"), []byte("precious"), 0o644); err != nil {
		t.Fatal(err)
	}

	evs := run(t, e.client, e.plan(t, dest), fetch.Options{})

	var ce *fetch.ConflictError
	if err := failed(t, evs); !errors.As(err, &ce) || len(ce.Paths) != 1 || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("err = %v", err)
	}
	if len(evs) != 1 {
		t.Errorf("a conflict must fail before anything starts, got %d events: %v", len(evs), evs)
	}
	if got := tree(t, dest); len(got) != 1 || got["b"] != "precious" {
		t.Errorf("nothing may be written or changed; tree = %v", got)
	}
	if srv.Count("raw", "") != 0 {
		t.Error("no downloads should start when there is a conflict")
	}

	// With Force the existing file is replaced.
	evs = run(t, e.client, e.plan(t, dest), fetch.Options{Force: true})
	if d := done(t, evs); d.Files != 3 {
		t.Fatalf("done = %+v", d)
	}
	if got := tree(t, dest); got["a"] != "new A" || got["b"] != "new B" || got["c"] != "new C" {
		t.Errorf("tree = %v", got)
	}
	noTmpFiles(t, dest)
}

func TestConflictErrorMessage(t *testing.T) {
	paths := []string{"a", "b", "c", "d", "e", "f", "g"}
	msg := (&fetch.ConflictError{Paths: paths}).Error()
	if !strings.Contains(msg, "7 existing") || !strings.Contains(msg, "and 2 more") || strings.Contains(msg, "f,") {
		t.Errorf("msg = %q", msg)
	}
	if msg := (&fetch.ConflictError{Paths: []string{"x"}}).Error(); strings.Contains(msg, "more") {
		t.Errorf("msg = %q", msg)
	}
}

func TestDirectoryWhereFileBelongsFailsEvenWithForce(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"d/a": "A"})
	e := newEnv(t, "", "o/r/d", srv)
	dest := inTmp(t)
	if err := os.MkdirAll(filepath.Join(dest, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	err := failed(t, run(t, e.client, e.plan(t, dest), fetch.Options{Force: true}))
	if err == nil || !strings.Contains(err.Error(), "a directory exists") {
		t.Errorf("err = %v", err)
	}
}

func TestOverwriteRaceIsDetected(t *testing.T) {
	// The file appears after the preflight check but before the rename.
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"a": "A"})
	e := newEnv(t, "", "o/r/a", srv)
	dest := filepath.Join(t.TempDir(), "a")
	c := contentFunc(func(ctx context.Context, o, r, commit, p string) (io.ReadCloser, error) {
		if err := os.WriteFile(dest, []byte("raced in"), 0o644); err != nil {
			t.Error(err)
		}
		return e.client.FileContent(ctx, o, r, commit, p)
	})
	err := failed(t, run(t, c, e.plan(t, dest), fetch.Options{}))
	var ce *fetch.ConflictError
	if !errors.As(err, &ce) {
		t.Fatalf("err = %v", err)
	}
	if b, _ := os.ReadFile(dest); string(b) != "raced in" {
		t.Errorf("the racing file was clobbered: %q", b)
	}
	noTmpFiles(t, filepath.Dir(dest))
}

func TestSubmoduleSymlinkAndLFSWarnings(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creates real symlinks")
	}
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Apply("main",
		githubtest.File("d/a.txt", "A"),
		githubtest.Symlink("d/link", "a.txt"),
		githubtest.Symlink("d/up", "../../outside"),
		githubtest.Submodule("d/vendor/lib", "1111111111111111111111111111111111111111"),
		githubtest.LFS("d/big.bin", 123456),
		githubtest.Exec("d/run.sh", "#!/bin/sh\n"),
	)
	e := newEnv(t, "", "o/r/d", srv)
	dest := inTmp(t)

	evs := run(t, e.client, e.plan(t, dest), fetch.Options{})

	d := done(t, evs)
	if d.Files != 5 {
		t.Errorf("done = %+v; the submodule must not count", d)
	}
	if p := evs[0].(fetch.Planned); p.Files != 5 {
		t.Errorf("planned = %+v", p)
	}
	got := tree(t, dest)
	if got["a.txt"] != "A" || got["link"] != "-> a.txt" || got["up"] != "-> ../../outside" {
		t.Errorf("tree = %v", got)
	}
	if !strings.HasPrefix(got["big.bin"], "version https://git-lfs.github.com/spec/v1") {
		t.Errorf("the LFS pointer must still be written: %q", got["big.bin"])
	}
	if _, ok := got["vendor/lib"]; ok {
		t.Error("submodule must not be created")
	}
	if st, err := os.Stat(filepath.Join(dest, "run.sh")); err != nil || st.Mode()&0o100 == 0 {
		t.Errorf("run.sh should be executable: %v %v", st, err)
	}
	if st, err := os.Stat(filepath.Join(dest, "a.txt")); err != nil || st.Mode()&0o111 != 0 {
		t.Errorf("a.txt should not be executable: %v %v", st, err)
	}
	if st, err := os.Lstat(filepath.Join(dest, "link")); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Errorf("link should be a symlink: %v %v", st, err)
	}

	var msgs []string
	for _, w := range warnings(evs) {
		msgs = append(msgs, w.Path+": "+w.Msg)
	}
	sort.Strings(msgs)
	joined := strings.Join(msgs, "\n")
	for _, want := range []string{"big.bin: Git LFS pointer", "vendor/lib: skipped submodule", "up: symlink points outside"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing warning %q in:\n%s", want, joined)
		}
	}
	if len(msgs) != 3 {
		t.Errorf("warnings = %v (the safe symlink must not warn)", msgs)
	}
}

func TestSymlinkForceReplacesExisting(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creates real symlinks")
	}
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Apply("main", githubtest.File("d/a", "A"), githubtest.Symlink("d/l", "a"))
	e := newEnv(t, "", "o/r/d", srv)
	dest := inTmp(t)
	if d := done(t, run(t, e.client, e.plan(t, dest), fetch.Options{})); d.Files != 2 {
		t.Fatalf("done = %+v", d)
	}
	if err := failed(t, run(t, e.client, e.plan(t, dest), fetch.Options{})); err == nil {
		t.Fatal("second run without --force must conflict")
	}
	if d := done(t, run(t, e.client, e.plan(t, dest), fetch.Options{Force: true})); d.Files != 2 {
		t.Errorf("force run: %+v", d)
	}
	if target, _ := os.Readlink(filepath.Join(dest, "l")); target != "a" {
		t.Errorf("link target = %q", target)
	}
}

func TestSymlinkSkippedOnWindows(t *testing.T) {
	defer fetch.SetGOOS("windows")()
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Apply("main", githubtest.File("d/a.txt", "A"), githubtest.Symlink("d/link", "a.txt"))
	e := newEnv(t, "", "o/r/d", srv)
	dest := inTmp(t)

	evs := run(t, e.client, e.plan(t, dest), fetch.Options{})

	if d := done(t, evs); d.Files != 1 {
		t.Errorf("done = %+v", d)
	}
	if got := tree(t, dest); len(got) != 1 || got["a.txt"] != "A" {
		t.Errorf("tree = %v; the symlink must be skipped", got)
	}
	ws := warnings(evs)
	if len(ws) != 1 || ws[0].Path != "link" || !strings.Contains(ws[0].Msg, "Windows") {
		t.Errorf("warnings = %+v", ws)
	}
}

func TestOnlySubmoduleSelected(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Apply("main", githubtest.Submodule("vendor/lib", "1111111111111111111111111111111111111111"))
	e := newEnv(t, "", "o/r/vendor/lib", srv)
	dest := filepath.Join(t.TempDir(), "lib")
	evs := run(t, e.client, e.plan(t, dest), fetch.Options{})
	if d := done(t, evs); d.Files != 0 {
		t.Errorf("done = %+v", d)
	}
	if p := evs[0].(fetch.Planned); p.Files != 0 || p.Bytes != 0 {
		t.Errorf("planned = %+v", p)
	}
	if len(warnings(evs)) != 1 {
		t.Errorf("warnings = %v", warnings(evs))
	}
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("nothing should be created: %v", err)
	}
}

func TestRetryOnServerErrorsSucceedsTransparently(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"d/a.txt": "A", "d/b.txt": "B"})
	e := newEnv(t, "", "o/r/d", srv)
	dest := inTmp(t)
	srv.FailNext("a.txt", 503, 2)

	evs := run(t, e.client, e.plan(t, dest), fetch.Options{})

	if d := done(t, evs); d.Files != 2 {
		t.Fatalf("done = %+v", d)
	}
	if got := tree(t, dest); got["a.txt"] != "A" {
		t.Errorf("tree = %v", got)
	}
	if n := srv.Count("raw", "a.txt"); n != 3 {
		t.Errorf("raw requests for a.txt = %d, want 3 (2 failures + success)", n)
	}
	for _, ev := range evs {
		if _, ok := ev.(fetch.Failed); ok {
			t.Error("a retried failure must not surface")
		}
	}
}

func TestRateLimitStopsTheWholeRun(t *testing.T) {
	for _, jobs := range []int{1, 4} {
		t.Run(fmt.Sprintf("jobs=%d", jobs), func(t *testing.T) {
			srv := githubtest.New(t)
			files := map[string]string{}
			for i := 0; i < 12; i++ {
				files[fmt.Sprintf("d/f%02d", i)] = "content"
			}
			srv.AddRepo("o", "priv", githubtest.Private(true)).Commit("main", files)
			e := newEnv(t, "tok", "o/priv/d", srv)
			dest := inTmp(t)
			p := e.plan(t, dest)

			// Raw is refused, so downloads fall back to the API, which is rate limited.
			srv.FailNext("/priv/"+e.res.Commit, 404, 1000)
			srv.RateLimited(true)
			srv.ResetRequests()

			evs := run(t, e.client, p, fetch.Options{Jobs: jobs})

			var rl *github.RateLimitError
			if err := failed(t, evs); !errors.As(err, &rl) {
				t.Fatalf("err = %v, want a RateLimitError", err)
			}
			if n := srv.Count("api", "/contents/"); n > jobs {
				t.Errorf("%d API requests after the limit was hit; at most one per worker (%d) may be in flight", n, jobs)
			}
			if jobs == 1 && srv.Count("api", "/contents/") != 1 {
				t.Errorf("with one worker exactly one API request is expected, got %d", srv.Count("api", "/contents/"))
			}
			if got := tree(t, dest); len(got) != 0 {
				t.Errorf("nothing should have been written: %v", got)
			}
			noTmpFiles(t, dest)
		})
	}
}

func TestFailureStopsRemainingFilesButKeepsCompletedOnes(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"d/a.txt": "A", "d/b.txt": "B", "d/c.txt": "C"})
	e := newEnv(t, "", "o/r/d", srv)
	dest := inTmp(t)
	srv.FailNext("b.txt", 404, 100)

	evs := run(t, e.client, e.plan(t, dest), fetch.Options{Jobs: 1})

	err := failed(t, evs)
	if err == nil || !strings.HasPrefix(err.Error(), "b.txt: ") || !errors.Is(err, github.ErrNotFound) {
		t.Errorf("err = %v", err)
	}
	got := tree(t, dest)
	if got["a.txt"] != "A" || len(got) != 1 {
		t.Errorf("a.txt completed before the failure and c.txt must never start: %v", got)
	}
	noTmpFiles(t, dest)
}

// stalled serves the first part of data, then blocks until ctx is cancelled.
type stalled struct {
	ctx     context.Context
	data    []byte
	stalled chan struct{}
	once    sync.Once
}

func (s *stalled) Read(p []byte) (int, error) {
	if len(s.data) > 0 {
		n := copy(p, s.data)
		s.data = s.data[n:]
		return n, nil
	}
	s.once.Do(func() { close(s.stalled) })
	<-s.ctx.Done()
	return 0, s.ctx.Err()
}

func (s *stalled) Close() error { return nil }

func TestInterruptedDownloadLeavesNoPartialFile(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"d/big.bin": strings.Repeat("0123456789", 1000)})
	e := newEnv(t, "", "o/r/d", srv)
	dest := inTmp(t)
	stall := make(chan struct{})

	c := contentFunc(func(ctx context.Context, o, r, commit, p string) (io.ReadCloser, error) {
		rc, err := e.client.FileContent(ctx, o, r, commit, p)
		if err != nil {
			return nil, err
		}
		b, err := readAll(rc)
		if err != nil {
			return nil, err
		}
		return &stalled{ctx: ctx, data: b[:len(b)/2], stalled: stall}, nil
	})

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	ch := fetch.Run(runCtx, c, e.plan(t, dest), fetch.Options{})

	select {
	case <-stall:
	case <-time.After(10 * time.Second):
		t.Fatal("download never started streaming")
	}
	// Mid-stream: the bytes live in a temp file, the real name does not exist yet.
	if _, err := os.Stat(filepath.Join(dest, "big.bin")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the final file must not exist while downloading: %v", err)
	}
	if st, err := os.Stat(filepath.Join(dest, "big.bin.tweeze-tmp")); err != nil || st.Size() == 0 {
		t.Errorf("expected a partially written temp file: %v %v", st, err)
	}

	cancel()
	evs := drain(ch)

	if err := failed(t, evs); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if got := tree(t, dest); len(got) != 0 {
		t.Errorf("an interrupted download must leave no files at all, found %v", got)
	}
}

func TestCorruptedDownloadIsRejected(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"d/good.txt": "fine", "d/bad.txt": "important data"})
	e := newEnv(t, "", "o/r/d", srv)
	dest := inTmp(t)

	for name, corrupt := range map[string]func([]byte) []byte{
		"flipped byte": func(b []byte) []byte { b[0] ^= 0xff; return b },
		"truncated":    func(b []byte) []byte { return b[:len(b)-3] },
		"extended":     func(b []byte) []byte { return append(b, "junk"...) },
	} {
		t.Run(name, func(t *testing.T) {
			c := contentFunc(func(ctx context.Context, o, r, commit, p string) (io.ReadCloser, error) {
				rc, err := e.client.FileContent(ctx, o, r, commit, p)
				if err != nil || !strings.HasSuffix(p, "bad.txt") {
					return rc, err
				}
				b, err := readAll(rc)
				if err != nil {
					return nil, err
				}
				return io.NopCloser(strings.NewReader(string(corrupt(b)))), nil
			})
			evs := run(t, c, e.plan(t, dest), fetch.Options{Jobs: 1, Force: true})
			if err := failed(t, evs); err == nil || !strings.Contains(err.Error(), "hash mismatch") || !strings.HasPrefix(err.Error(), "bad.txt: ") {
				t.Errorf("err = %v", err)
			}
			if _, err := os.Stat(filepath.Join(dest, "bad.txt")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the corrupted file must not be in place: %v", err)
			}
			noTmpFiles(t, dest)
		})
	}
}

func TestHashMismatchDoesNotDamageExistingFileWithForce(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"a.txt": "upstream"})
	e := newEnv(t, "", "o/r/a.txt", srv)
	dest := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(dest, []byte("my local edits"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := contentFunc(func(ctx context.Context, o, r, commit, p string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("garbage")), nil
	})
	if err := failed(t, run(t, c, e.plan(t, dest), fetch.Options{Force: true})); err == nil {
		t.Fatal("expected failure")
	}
	if b, _ := os.ReadFile(dest); string(b) != "my local edits" {
		t.Errorf("a failed overwrite must leave the old file untouched, got %q", b)
	}
	noTmpFiles(t, filepath.Dir(dest))
}

func TestCancelledBeforeStart(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"d/a": "A", "d/b": "B"})
	e := newEnv(t, "", "o/r/d", srv)
	dest := inTmp(t)
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	evs := drain(fetch.Run(cctx, e.client, e.plan(t, dest), fetch.Options{}))
	if err := failed(t, evs); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	if got := tree(t, dest); len(got) != 0 {
		t.Errorf("tree = %v", got)
	}
	noTmpFiles(t, dest)
}

func TestProgressEventsAreMonotonicAndBounded(t *testing.T) {
	srv := githubtest.New(t)
	data := strings.Repeat("abcdefghij", 20_000) // 200 KB: several copy chunks
	srv.AddRepo("o", "r").Commit("main", map[string]string{"d/big": data})
	e := newEnv(t, "", "o/r/d", srv)
	evs := run(t, e.client, e.plan(t, inTmp(t)), fetch.Options{})

	var last int64
	var n int
	for _, ev := range evs {
		if p, ok := ev.(fetch.Progress); ok {
			n++
			if p.Path != "big" || p.Bytes < last || p.Bytes > int64(len(data)) {
				t.Errorf("progress = %+v after %d (size %d)", p, last, len(data))
			}
			last = p.Bytes
		}
	}
	if n == 0 {
		t.Error("expected at least one Progress event (the first write always reports)")
	}
}

func TestManyFilesInParallel(t *testing.T) {
	srv := githubtest.New(t)
	files := map[string]string{}
	for d := 0; d < 10; d++ {
		for f := 0; f < 20; f++ {
			files[fmt.Sprintf("d/dir%d/f%d.txt", d, f)] = strings.Repeat(fmt.Sprint(d, f), 50+f)
		}
	}
	repo := srv.AddRepo("o", "r")
	c1 := repo.Commit("main", files)
	e := newEnv(t, "", "o/r/d", srv)
	dest := inTmp(t)

	evs := run(t, e.client, e.plan(t, dest), fetch.Options{Jobs: 16})

	if d := done(t, evs); d.Files != 200 {
		t.Fatalf("done = %+v", d)
	}
	got := tree(t, dest)
	for p, want := range files {
		rel := strings.TrimPrefix(p, "d/")
		if got[rel] != want {
			t.Errorf("%s differs", rel)
		}
		// Every file on disk hashes to the tree's blob SHA.
		sum, err := githash.FileBlobSHA(filepath.Join(dest, filepath.FromSlash(rel)))
		if err != nil || sum != repo.BlobSHA(c1, p) {
			t.Errorf("%s: hash %s (%v), want %s", rel, sum, err, repo.BlobSHA(c1, p))
		}
	}
	noTmpFiles(t, dest)
}

func TestDefaultJobsWhenUnset(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"d/a": "A"})
	e := newEnv(t, "", "o/r/d", srv)
	for _, jobs := range []int{0, -3} {
		evs := run(t, e.client, e.plan(t, inTmp(t)), fetch.Options{Jobs: jobs})
		if d := done(t, evs); d.Files != 1 {
			t.Errorf("jobs=%d: %+v", jobs, d)
		}
	}
}

func TestNewPlanErrors(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"d/a": "A"})
	e := newEnv(t, "", "o/r", srv)

	missing := e.res
	missing.Path = "nope"
	if _, err := fetch.NewPlan(ctx, e.tree, missing, ""); !errors.Is(err, github.ErrNotFound) {
		t.Errorf("missing path: %v", err)
	}
	// A directory source onto an existing file.
	f := filepath.Join(t.TempDir(), "f")
	_ = os.WriteFile(f, nil, 0o644)
	dir := e.res
	dir.Path = "d"
	if _, err := fetch.NewPlan(ctx, e.tree, dir, f); err == nil || !strings.Contains(err.Error(), "existing file") {
		t.Errorf("dir onto file: %v", err)
	}
}

func TestPreflightReportsUnreadableDestinations(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission bits")
	}
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"d/sub/a": "A"})
	e := newEnv(t, "", "o/r/d", srv)
	dest := inTmp(t)
	locked := filepath.Join(dest, "sub")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(locked, 0o755) }()
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}
	err := failed(t, run(t, e.client, e.plan(t, dest), fetch.Options{}))
	if err == nil || !strings.Contains(err.Error(), "checking") {
		t.Errorf("err = %v", err)
	}
}

func TestWriteFailureLeavesNoTempFile(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"d/a": "A"})
	e := newEnv(t, "", "o/r/d", srv)
	base := t.TempDir()
	// A regular file where the destination directory should be: MkdirAll fails.
	blocker := filepath.Join(base, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(blocker, "out")
	err := failed(t, run(t, e.client, e.plan(t, dest), fetch.Options{}))
	if err == nil {
		t.Fatal("expected an error")
	}
	if got := tree(t, base); len(got) != 1 || got["blocker"] != "x" {
		t.Errorf("tree = %v", got)
	}
}

func symlinkEnv(t *testing.T, target string) *env {
	t.Helper()
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Apply("main", githubtest.File("d/a", "A"), githubtest.Symlink("d/l", target))
	return newEnv(t, "", "o/r/d", srv)
}

func TestSymlinkVariants(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creates real symlinks")
	}
	t.Run("absolute target warns", func(t *testing.T) {
		e := symlinkEnv(t, "/etc/passwd")
		evs := run(t, e.client, e.plan(t, inTmp(t)), fetch.Options{})
		done(t, evs)
		if ws := warnings(evs); len(ws) != 1 || !strings.Contains(ws[0].Msg, "outside") {
			t.Errorf("warnings = %+v", ws)
		}
	})
	t.Run("target staying inside does not warn", func(t *testing.T) {
		e := symlinkEnv(t, "sub/../a")
		evs := run(t, e.client, e.plan(t, inTmp(t)), fetch.Options{})
		done(t, evs)
		if ws := warnings(evs); len(ws) != 0 {
			t.Errorf("warnings = %+v", ws)
		}
	})
	t.Run("corrupted target is rejected", func(t *testing.T) {
		e := symlinkEnv(t, "a")
		c := contentFunc(func(ctx context.Context, o, r, commit, p string) (io.ReadCloser, error) {
			if strings.HasSuffix(p, "/l") {
				return io.NopCloser(strings.NewReader("../../evil")), nil
			}
			return e.client.FileContent(ctx, o, r, commit, p)
		})
		dest := inTmp(t)
		err := failed(t, run(t, c, e.plan(t, dest), fetch.Options{Jobs: 1}))
		if err == nil || !strings.Contains(err.Error(), "hash mismatch") {
			t.Errorf("err = %v", err)
		}
		if _, err := os.Lstat(filepath.Join(dest, "l")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the symlink must not be created: %v", err)
		}
	})
	t.Run("absurdly long target is rejected", func(t *testing.T) {
		e := symlinkEnv(t, "a")
		c := contentFunc(func(ctx context.Context, o, r, commit, p string) (io.ReadCloser, error) {
			if strings.HasSuffix(p, "/l") {
				return io.NopCloser(strings.NewReader(strings.Repeat("x", 5000))), nil
			}
			return e.client.FileContent(ctx, o, r, commit, p)
		})
		err := failed(t, run(t, c, e.plan(t, inTmp(t)), fetch.Options{Jobs: 1}))
		if err == nil || !strings.Contains(err.Error(), "implausibly long") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("fetch error is reported", func(t *testing.T) {
		e := symlinkEnv(t, "a")
		e.srv.FailNext("/l", 404, 100)
		err := failed(t, run(t, e.client, e.plan(t, inTmp(t)), fetch.Options{Jobs: 1}))
		if !errors.Is(err, github.ErrNotFound) || !strings.HasPrefix(err.Error(), "l: ") {
			t.Errorf("err = %v", err)
		}
	})
}

func TestContentOpenErrorIsReported(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"d/a": "A"})
	e := newEnv(t, "", "o/r/d", srv)
	boom := errors.New("boom")
	c := contentFunc(func(context.Context, string, string, string, string) (io.ReadCloser, error) { return nil, boom })
	if err := failed(t, run(t, c, e.plan(t, inTmp(t)), fetch.Options{})); !errors.Is(err, boom) {
		t.Errorf("err = %v", err)
	}
}

func TestJobSkipReason(t *testing.T) {
	file := fetch.Job{Entry: github.Entry{Type: github.TypeBlob, Mode: "100644"}}
	sub := fetch.Job{Entry: github.Entry{Type: github.TypeCommit, Mode: "160000"}}
	link := fetch.Job{Entry: github.Entry{Type: github.TypeBlob, Mode: "120000"}}
	if file.SkipReason() != "" || link.SkipReason() != "" && runtime.GOOS != "windows" {
		t.Errorf("file %q, symlink %q", file.SkipReason(), link.SkipReason())
	}
	if !strings.Contains(sub.SkipReason(), "submodule") {
		t.Errorf("submodule: %q", sub.SkipReason())
	}
	defer fetch.SetGOOS("windows")()
	if !strings.Contains(link.SkipReason(), "Windows") {
		t.Errorf("symlink on windows: %q", link.SkipReason())
	}
}
