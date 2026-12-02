package lock_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/bishalr0y/tweeze/internal/githash"
	"github.com/bishalr0y/tweeze/internal/github/githubtest"
	"github.com/bishalr0y/tweeze/internal/lock"
)

func diffsByRel(t *testing.T, ds []lock.FileDiff) map[string]lock.FileDiff {
	t.Helper()
	m := map[string]lock.FileDiff{}
	for _, d := range ds {
		m[d.Rel] = d
	}
	return m
}

// scenario mirrors a project a few weeks after `tweeze add`: the upstream moved
// on and the user edited some files.
func scenario(t *testing.T) (srv *githubtest.Server, lockDir string, e lock.Entry, c2 string) {
	t.Helper()
	srv = githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	v1 := map[string]string{
		"d/same": "same\n", "d/up": "up v1\n", "d/loc": "loc v1\n", "d/conf": "conf v1\n",
		"d/delloc": "delloc v1\n", "d/rmclean": "rmclean v1\n", "d/rmmod": "rmmod v1\n",
	}
	repo.Commit("main", v1)
	lockDir = t.TempDir()
	e = track(t, srv, lockDir, "o", "r", "main", "d", "vendor/d", v1)
	write(t, e.LocalPath(lockDir, "loc"), "loc EDITED\n")
	write(t, e.LocalPath(lockDir, "conf"), "conf EDITED\n")
	write(t, e.LocalPath(lockDir, "rmmod"), "rmmod EDITED\n")
	if err := os.Remove(e.LocalPath(lockDir, "delloc")); err != nil {
		t.Fatal(err)
	}
	c2 = repo.Apply("main",
		githubtest.File("d/up", "up v2\n"),
		githubtest.File("d/conf", "conf v2\n"),
		githubtest.File("d/added", "brand new\n"),
		githubtest.Remove("d/rmclean"),
		githubtest.Remove("d/rmmod"),
	)
	return srv, lockDir, e, c2
}

func TestDiffsForEveryState(t *testing.T) {
	srv, lockDir, e, c2 := scenario(t)
	client := srv.Client("")
	st := lock.NewChecker(client).CheckEntry(ctx, lockDir, e)

	ds, err := lock.Diffs(ctx, client, lockDir, st)
	if err != nil {
		t.Fatal(err)
	}
	got := diffsByRel(t, ds)
	short := c2[:7]

	want := map[string]string{
		// upstream changed: local (a) -> upstream (b)
		"up": "--- a/vendor/d/up (local)\n+++ b/vendor/d/up (upstream " + short + ")\n@@ -1 +1 @@\n-up v1\n+up v2\n",
		// locally modified: the diff shows what update would undo
		"loc": "--- a/vendor/d/loc (local)\n+++ b/vendor/d/loc (upstream " + short + ")\n@@ -1 +1 @@\n-loc EDITED\n+loc v1\n",
		// conflict: both sides changed
		"conf": "--- a/vendor/d/conf (local)\n+++ b/vendor/d/conf (upstream " + short + ")\n@@ -1 +1 @@\n-conf EDITED\n+conf v2\n",
		// deleted locally: local is empty, so everything is an addition
		"delloc": "--- a/vendor/d/delloc (local)\n+++ b/vendor/d/delloc (upstream " + short + ")\n@@ -0,0 +1 @@\n+delloc v1\n",
		// removed upstream: upstream is empty, so everything is a deletion
		"rmclean": "--- a/vendor/d/rmclean (local)\n+++ b/vendor/d/rmclean (upstream " + short + ")\n@@ -1 +0,0 @@\n-rmclean v1\n",
		"rmmod":   "--- a/vendor/d/rmmod (local)\n+++ b/vendor/d/rmmod (upstream " + short + ")\n@@ -1 +0,0 @@\n-rmmod EDITED\n",
		// added upstream
		"added": "--- a/vendor/d/added (local)\n+++ b/vendor/d/added (upstream " + short + ")\n@@ -0,0 +1 @@\n+brand new\n",
	}
	for rel, patch := range want {
		d, ok := got[rel]
		if !ok {
			t.Errorf("%s: no diff", rel)
			continue
		}
		if d.Patch != patch {
			t.Errorf("%s patch:\n%q\nwant:\n%q", rel, d.Patch, patch)
		}
		if d.Binary || d.Path != "vendor/d/"+rel {
			t.Errorf("%s: %+v", rel, d)
		}
	}
	if _, ok := got["same"]; ok || len(ds) != len(want) {
		t.Errorf("up-to-date files must not appear; got %d diffs", len(ds))
	}
	for i := 1; i < len(ds); i++ {
		if ds[i-1].Rel >= ds[i].Rel {
			t.Errorf("diffs must be in file order: %s, %s", ds[i-1].Rel, ds[i].Rel)
		}
	}
}

func TestDiffsMatchSystemDiffU(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no diff(1)")
	}
	if _, err := exec.LookPath("diff"); err != nil {
		t.Skip("diff not installed")
	}
	// gen builds n numbered lines, replacing some by index.
	gen := func(n int, changed map[int]string) string {
		var b strings.Builder
		for i := 1; i <= n; i++ {
			if c, ok := changed[i]; ok {
				b.WriteString(c + "\n")
				continue
			}
			fmt.Fprintf(&b, "line %d\n", i)
		}
		return b.String()
	}
	cases := map[string][2]string{
		"one line changed":         {"a\nb\nc\n", "a\nB\nc\n"},
		"change in a long file":    {gen(40, nil), gen(40, map[int]string{20: "CHANGED"})},
		"two distant changes":      {gen(60, nil), gen(60, map[int]string{10: "CHANGE 1", 50: "CHANGE 2"})},
		"two nearby changes":       {gen(30, nil), gen(30, map[int]string{10: "X", 13: "Y"})},
		"append":                   {"a\nb\n", "a\nb\nc\nd\n"},
		"prepend":                  {"b\n", "a\nb\n"},
		"delete lines":             {"a\nb\nc\nd\ne\n", "a\ne\n"},
		"no newline at end (old)":  {"x\ny", "x\ny\n"},
		"no newline at end (both)": {"x\ny", "x\nz"},
		"whole file replaced":      {"old1\nold2\n", "new1\nnew2\nnew3\n"},
		"whitespace only":          {"a b\n", "a  b\n"},
		"blank lines":              {"a\n\n\nb\n", "a\n\nb\n"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			srv := githubtest.New(t)
			repo := srv.AddRepo("o", "r")
			repo.Commit("main", map[string]string{"f": c[0]})
			e := lock.Entry{Source: "o/r", Path: "f", Ref: "main", Commit: repo.Head("main"), Dest: "f", Kind: lock.KindFile,
				Files: map[string]string{"f": githash.Bytes([]byte(c[0]))}}
			write(t, filepath.Join(dir, "f"), c[0])
			repo.Commit("main", map[string]string{"f": c[1]})
			client := srv.Client("")
			ds, err := lock.Diffs(ctx, client, dir, lock.NewChecker(client).CheckEntry(ctx, dir, e))
			if err != nil || len(ds) != 1 {
				t.Fatalf("diffs = %v, %v", ds, err)
			}

			oldP, newP := filepath.Join(dir, "old"), filepath.Join(dir, "new")
			write(t, oldP, c[0])
			write(t, newP, c[1])
			sys, _ := exec.Command("diff", "-u", oldP, newP).Output() // exit 1 means "differ"
			wantBody := stripHeader(string(sys))
			if got := stripHeader(ds[0].Patch); got != wantBody {
				t.Errorf("hunks differ from diff -u:\n%s\nwant:\n%s", got, wantBody)
			}
		})
	}
}

// stripHeader drops the two "---"/"+++" lines, whose labels and timestamps differ by tool.
func stripHeader(s string) string {
	lines := strings.SplitN(s, "\n", 3)
	if len(lines) < 3 {
		return ""
	}
	return lines[2]
}

func TestDiffsSkipIdenticalContent(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	repo.Commit("main", map[string]string{"d/a": "v1\n"})
	lockDir := t.TempDir()
	e := track(t, srv, lockDir, "o", "r", "main", "d", "v", map[string]string{"d/a": "v1\n"})
	repo.Commit("main", map[string]string{"d/a": "v2\n"})
	write(t, e.LocalPath(lockDir, "a"), "v2\n") // the user already applied the change by hand

	client := srv.Client("")
	st := lock.NewChecker(client).CheckEntry(ctx, lockDir, e)
	if st.Files[0].State != lock.UpstreamChanged {
		t.Fatalf("state = %v", st.Files[0].State)
	}
	if ds, err := lock.Diffs(ctx, client, lockDir, st); err != nil || len(ds) != 0 {
		t.Errorf("diffs = %v, %v; identical content has nothing to show", ds, err)
	}
}

func TestDiffsBothSidesGone(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	repo.Commit("main", map[string]string{"d/a": "x\n", "d/b": "y\n"})
	lockDir := t.TempDir()
	e := track(t, srv, lockDir, "o", "r", "main", "d", "v", map[string]string{"d/a": "x\n", "d/b": "y\n"})
	repo.Delete("main", "d/a")
	if err := os.Remove(e.LocalPath(lockDir, "a")); err != nil {
		t.Fatal(err)
	}
	client := srv.Client("")
	ds, err := lock.Diffs(ctx, client, lockDir, lock.NewChecker(client).CheckEntry(ctx, lockDir, e))
	if err != nil || len(ds) != 0 {
		t.Errorf("diffs = %v, %v", ds, err)
	}
}

func TestDiffsBinaryAndTooLarge(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	repo.Commit("main", map[string]string{"d/img.png": "\x89PNG\x00\x01v1", "d/text": "hello\n", "d/big": strings.Repeat("a", 100) + "\n"})
	lockDir := t.TempDir()
	e := track(t, srv, lockDir, "o", "r", "main", "d", "v", map[string]string{"d/img.png": "\x89PNG\x00\x01v1", "d/text": "hello\n", "d/big": strings.Repeat("a", 100) + "\n"})
	c2 := repo.Apply("main",
		githubtest.File("d/img.png", "\x89PNG\x00\x01v2"),
		githubtest.File("d/text", "hello\x00world\n"), // a NUL turns text into binary
		githubtest.File("d/big", strings.Repeat("b", 100)+"\n"),
	)
	client := srv.Client("")
	st := lock.NewChecker(client).CheckEntry(ctx, lockDir, e)

	got := diffsByRel(t, mustDiffs(t, client, lockDir, st))
	for _, rel := range []string{"img.png", "text"} {
		d := got[rel]
		want := "Binary files a/v/" + rel + " (local) and b/v/" + rel + " (upstream " + c2[:7] + ") differ\n"
		if !d.Binary || d.Patch != want {
			t.Errorf("%s: %+v, want patch %q", rel, d, want)
		}
	}
	if d := got["big"]; d.Binary || !strings.Contains(d.Patch, "@@") {
		t.Errorf("big is small enough to diff: %+v", d)
	}

	// With a tiny limit the same files are reported, not downloaded and compared.
	defer lock.SetMaxDiffBytes(50)()
	srv.ResetRequests()
	got = diffsByRel(t, mustDiffs(t, client, lockDir, st))
	if d := got["big"]; !d.Binary || !strings.Contains(d.Patch, "too large to compare") || !strings.Contains(d.Patch, "a/v/big (local)") {
		t.Errorf("big = %+v", d)
	}
	if n := srv.Count("raw", "/d/big"); n != 0 {
		t.Errorf("a too-large file must not be downloaded (%d requests)", n)
	}
	// Local side too large (upstream small).
	write(t, e.LocalPath(lockDir, "text"), strings.Repeat("z", 200))
	if d := diffsByRel(t, mustDiffs(t, client, lockDir, lock.NewChecker(client).CheckEntry(ctx, lockDir, e)))["text"]; !d.Binary || !strings.Contains(d.Patch, "too large") {
		t.Errorf("text = %+v", d)
	}
}

func mustDiffs(t *testing.T, c lock.Content, lockDir string, st lock.EntryStatus) []lock.FileDiff {
	t.Helper()
	ds, err := lock.Diffs(ctx, c, lockDir, st)
	if err != nil {
		t.Fatal(err)
	}
	return ds
}

func TestDiffsFileEntryUsesTheDestAsItsPath(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	repo.Commit("main", map[string]string{"cfg/ci.yml": "v1\n"})
	lockDir := t.TempDir()
	e := lock.Entry{Source: "o/r", Path: "cfg/ci.yml", Ref: "main", Commit: repo.Head("main"), Dest: ".github/workflows/ci.yml",
		Kind: lock.KindFile, Files: map[string]string{"ci.yml": githash.Bytes([]byte("v1\n"))}}
	write(t, filepath.Join(lockDir, ".github", "workflows", "ci.yml"), "v1\n")
	c2 := repo.Commit("main", map[string]string{"cfg/ci.yml": "v2\n"})
	client := srv.Client("")
	ds := mustDiffs(t, client, lockDir, lock.NewChecker(client).CheckEntry(ctx, lockDir, e))
	want := "--- a/.github/workflows/ci.yml (local)\n+++ b/.github/workflows/ci.yml (upstream " + c2[:7] + ")\n@@ -1 +1 @@\n-v1\n+v2\n"
	if len(ds) != 1 || ds[0].Patch != want || ds[0].Path != ".github/workflows/ci.yml" {
		t.Errorf("diffs = %+v", ds)
	}
}

func TestDiffsRejectCorruptedUpstreamContent(t *testing.T) {
	srv, lockDir, e, _ := scenario(t)
	client := srv.Client("")
	st := lock.NewChecker(client).CheckEntry(ctx, lockDir, e)
	bad := contentFunc(func(context.Context, string, string, string, string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("not what git has")), nil
	})
	if _, err := lock.Diffs(ctx, bad, lockDir, st); err == nil || !strings.Contains(err.Error(), "git hash") {
		t.Errorf("err = %v", err)
	}
	boom := errors.New("boom")
	failing := contentFunc(func(context.Context, string, string, string, string) (io.ReadCloser, error) { return nil, boom })
	if _, err := lock.Diffs(ctx, failing, lockDir, st); !errors.Is(err, boom) {
		t.Errorf("err = %v", err)
	}
}

type contentFunc func(ctx context.Context, owner, repo, commit, path string) (io.ReadCloser, error)

func (f contentFunc) FileContent(ctx context.Context, owner, repo, commit, path string) (io.ReadCloser, error) {
	return f(ctx, owner, repo, commit, path)
}

func TestDiffsEntryThatCouldNotBeChecked(t *testing.T) {
	boom := errors.New("repo gone")
	if _, err := lock.Diffs(ctx, nil, t.TempDir(), lock.EntryStatus{Err: boom}); !errors.Is(err, boom) {
		t.Errorf("err = %v", err)
	}
	if _, err := lock.Diffs(ctx, nil, t.TempDir(), lock.EntryStatus{Entry: lock.Entry{Source: "bad"}}); err == nil {
		t.Error("an invalid source must be an error")
	}
}

func TestDiffsSymlinksCompareTargets(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creates real symlinks")
	}
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	repo.Apply("main", githubtest.File("d/a", "A"), githubtest.Symlink("d/link", "a"))
	lockDir := t.TempDir()
	e := lock.Entry{Source: "o/r", Path: "d", Ref: "main", Commit: repo.Head("main"), Dest: "v", Files: map[string]string{
		"a": githash.Bytes([]byte("A")), "link": githash.Bytes([]byte("a")),
	}}
	write(t, e.LocalPath(lockDir, "a"), "A")
	if err := os.Symlink("elsewhere", e.LocalPath(lockDir, "link")); err != nil {
		t.Fatal(err)
	}
	client := srv.Client("")
	chk := lock.NewChecker(client)
	chk.SkipSymlinks = false
	ds := mustDiffs(t, client, lockDir, chk.CheckEntry(ctx, lockDir, e))
	if len(ds) != 1 || ds[0].Rel != "link" || !strings.Contains(ds[0].Patch, "-elsewhere") || !strings.Contains(ds[0].Patch, "+a") {
		t.Errorf("diffs = %+v", ds)
	}
}

func TestDiffsPathThatIsNowADirectory(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	repo.Commit("main", map[string]string{"d/a": "A\n"})
	lockDir := t.TempDir()
	e := track(t, srv, lockDir, "o", "r", "main", "d", "v", map[string]string{"d/a": "A\n"})
	repo.Commit("main", map[string]string{"d/a": "A2\n"})
	st := lock.NewChecker(srv.Client("")).CheckEntry(ctx, lockDir, e)
	// A directory appears where the file was (after the status was computed).
	if err := os.Remove(e.LocalPath(lockDir, "a")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(e.LocalPath(lockDir, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := lock.Diffs(ctx, srv.Client(""), lockDir, st); err == nil {
		t.Error("expected an error")
	}
}
