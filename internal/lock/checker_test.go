package lock_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/bishalr0y/tweeze/internal/githash"
	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/github/githubtest"
	"github.com/bishalr0y/tweeze/internal/lock"
)

var ctx = context.Background()

// track builds the entry `tweeze add owner/repo/path` would record for the
// repo's current state of branch, and writes those files under lockDir/dest.
func track(t *testing.T, srv *githubtest.Server, lockDir, owner, repoName, branch, path, dest string, contents map[string]string) lock.Entry {
	t.Helper()
	repo := srv.Repo(owner, repoName)
	commit := repo.Head(branch)
	client := srv.Client("")
	tree, err := client.Tree(ctx, owner, repoName, commit)
	if err != nil {
		t.Fatal(err)
	}
	files, err := tree.Files(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	e := lock.Entry{Source: owner + "/" + repoName, Path: path, Ref: branch, Commit: commit, Dest: dest, Files: map[string]string{}}
	for _, f := range files {
		rel := strings.TrimPrefix(f.Path, path+"/")
		e.Files[rel] = f.SHA
		write(t, e.LocalPath(lockDir, rel), contents[f.Path])
	}
	return e
}

func write(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func states(s lock.EntryStatus) map[string]lock.State {
	m := map[string]lock.State{}
	for _, f := range s.Files {
		m[f.Rel] = f.State
	}
	return m
}

func TestCheckerReportsEveryState(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	v1 := map[string]string{
		"d/same": "same v1", "d/up": "up v1", "d/loc": "loc v1", "d/conf": "conf v1",
		"d/delloc": "delloc v1", "d/rmclean": "rmclean v1", "d/rmmod": "rmmod v1", "other/x": "not tracked",
	}
	repo.Commit("main", v1)
	lockDir := t.TempDir()
	e := track(t, srv, lockDir, "o", "r", "main", "d", "vendor/d", v1)

	// Local edits after `add`.
	write(t, e.LocalPath(lockDir, "loc"), "loc EDITED")
	write(t, e.LocalPath(lockDir, "conf"), "conf EDITED")
	write(t, e.LocalPath(lockDir, "rmmod"), "rmmod EDITED")
	if err := os.Remove(e.LocalPath(lockDir, "delloc")); err != nil {
		t.Fatal(err)
	}
	write(t, e.LocalPath(lockDir, "addedclash"), "my own file") // untracked, in the way of a new upstream file

	// Upstream moves on: modify, add, delete.
	c2 := repo.Apply("main",
		githubtest.File("d/up", "up v2"),
		githubtest.File("d/conf", "conf v2"),
		githubtest.File("d/added", "brand new"),
		githubtest.File("d/addedclash", "upstream version"),
		githubtest.Remove("d/rmclean"),
		githubtest.Remove("d/rmmod"),
	)

	st := lock.NewChecker(srv.Client("")).CheckEntry(ctx, lockDir, e)

	if st.Err != nil {
		t.Fatal(st.Err)
	}
	want := map[string]lock.State{
		"same":       lock.UpToDate,
		"up":         lock.UpstreamChanged,
		"loc":        lock.LocallyModified,
		"conf":       lock.Conflict,
		"delloc":     lock.DeletedLocally,
		"rmclean":    lock.RemovedUpstream,
		"rmmod":      lock.Conflict,
		"added":      lock.AddedUpstream,
		"addedclash": lock.Conflict,
	}
	got := states(st)
	for rel, w := range want {
		if got[rel] != w {
			t.Errorf("%s = %v, want %v", rel, got[rel], w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("got %d files %v, want %d (files outside the tracked path must not appear)", len(got), got, len(want))
	}
	if st.UpstreamCommit != c2 || st.UpToDate() {
		t.Errorf("upstream commit = %q (want %q), up to date = %v", st.UpstreamCommit, c2, st.UpToDate())
	}
	// Files come back sorted, carrying what update needs.
	for i := 1; i < len(st.Files); i++ {
		if st.Files[i-1].Rel >= st.Files[i].Rel {
			t.Errorf("files not sorted: %s, %s", st.Files[i-1].Rel, st.Files[i].Rel)
		}
	}
	for _, f := range st.Files {
		if f.State == lock.UpstreamChanged || f.State == lock.AddedUpstream {
			if f.Entry.Path != "d/"+f.Rel || f.Entry.SHA != f.Upstream || f.Entry.SHA == "" {
				t.Errorf("%s: upstream entry = %+v", f.Rel, f.Entry)
			}
		}
	}
}

func TestCheckerUpToDateAndHistory(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	v1 := map[string]string{"d/a": "A", "d/sub/b": "B"}
	repo.Commit("main", v1)
	lockDir := t.TempDir()
	e := track(t, srv, lockDir, "o", "r", "main", "d", "vendor", v1)

	st := lock.NewChecker(srv.Client("")).CheckEntry(ctx, lockDir, e)
	if !st.UpToDate() || st.Count(lock.UpToDate) != 2 || st.UpstreamCommit != e.Commit {
		t.Errorf("fresh entry: %+v", st)
	}
	// An unrelated upstream commit changes nothing for this entry, even though the commit moved.
	repo.Commit("main", map[string]string{"elsewhere": "x"})
	st = lock.NewChecker(srv.Client("")).CheckEntry(ctx, lockDir, e)
	if !st.UpToDate() || st.UpstreamCommit == e.Commit {
		t.Errorf("unrelated commit: up to date=%v commit=%s (locked %s)", st.UpToDate(), st.UpstreamCommit, e.Commit)
	}
}

func TestCheckerRepoRootEntry(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	v1 := map[string]string{"a.txt": "A", "dir/b.txt": "B"}
	repo.Commit("main", v1)
	lockDir := t.TempDir()
	// A whole-repo entry (path ""), built by hand.
	root := lock.Entry{Source: "o/r", Path: "", Ref: "main", Commit: repo.Head("main"), Dest: "mirror",
		Files: map[string]string{"a.txt": githash.Bytes([]byte("A")), "dir/b.txt": githash.Bytes([]byte("B"))}}
	write(t, root.LocalPath(lockDir, "a.txt"), "A")
	write(t, root.LocalPath(lockDir, "dir/b.txt"), "B")
	repo.Commit("main", map[string]string{"dir/b.txt": "B2"})
	got := states(lock.NewChecker(srv.Client("")).CheckEntry(ctx, lockDir, root))
	if got["a.txt"] != lock.UpToDate || got["dir/b.txt"] != lock.UpstreamChanged || len(got) != 2 {
		t.Errorf("got %v", got)
	}
}

func TestCheckerSingleFileEntries(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	repo.Commit("main", map[string]string{"cfg/ci.yml": "v1", "keep": "k"})
	lockDir := t.TempDir()
	e := lock.Entry{Source: "o/r", Path: "cfg/ci.yml", Ref: "main", Commit: repo.Head("main"), Dest: ".github/workflows/ci.yml",
		Kind: lock.KindFile, Files: map[string]string{"ci.yml": githash.Bytes([]byte("v1"))}}
	local := filepath.Join(lockDir, ".github", "workflows", "ci.yml")
	write(t, local, "v1")
	chk := func() lock.EntryStatus { return lock.NewChecker(srv.Client("")).CheckEntry(ctx, lockDir, e) }

	if st := chk(); !st.UpToDate() || st.Err != nil {
		t.Fatalf("fresh: %+v", st)
	}
	repo.Commit("main", map[string]string{"cfg/ci.yml": "v2"})
	if got := states(chk())["ci.yml"]; got != lock.UpstreamChanged {
		t.Errorf("upstream changed: %v", got)
	}
	write(t, local, "local edit")
	if got := states(chk())["ci.yml"]; got != lock.Conflict {
		t.Errorf("both changed: %v", got)
	}
	repo.Delete("main", "cfg/ci.yml")
	if got := states(chk())["ci.yml"]; got != lock.Conflict {
		t.Errorf("edited locally, removed upstream: %v", got)
	}
	write(t, local, "v1")
	if st := chk(); states(st)["ci.yml"] != lock.RemovedUpstream || st.Err != nil {
		t.Errorf("removed upstream: %+v", st)
	}
	if err := os.Remove(local); err != nil {
		t.Fatal(err)
	}
	if got := states(chk())["ci.yml"]; got != lock.RemovedUpstream {
		t.Errorf("gone on both sides: %v", got)
	}
}

func TestCheckerWholeDirectoryRemovedUpstream(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	v1 := map[string]string{"d/a": "A", "d/b": "B", "keep": "k"}
	repo.Commit("main", v1)
	lockDir := t.TempDir()
	e := track(t, srv, lockDir, "o", "r", "main", "d", "vendor", v1)
	write(t, e.LocalPath(lockDir, "b"), "B edited")
	repo.Delete("main", "d")

	st := lock.NewChecker(srv.Client("")).CheckEntry(ctx, lockDir, e)

	if st.Err != nil {
		t.Fatalf("a deleted upstream directory is a normal state, not an error: %v", st.Err)
	}
	if got := states(st); got["a"] != lock.RemovedUpstream || got["b"] != lock.Conflict {
		t.Errorf("got %v", got)
	}
}

func TestCheckerOneTreeRequestPerRepoAndRef(t *testing.T) {
	srv := githubtest.New(t)
	r1 := srv.AddRepo("o", "r")
	r1.Commit("main", map[string]string{"d1/a": "1", "d2/b": "2"})
	r2 := srv.AddRepo("o", "s")
	r2.Commit("main", map[string]string{"x/c": "3"})
	lockDir := t.TempDir()
	e1 := track(t, srv, lockDir, "o", "r", "main", "d1", "v/d1", map[string]string{"d1/a": "1"})
	e2 := track(t, srv, lockDir, "o", "r", "main", "d2", "v/d2", map[string]string{"d2/b": "2"})
	e3 := track(t, srv, lockDir, "o", "s", "main", "x", "v/x", map[string]string{"x/c": "3"})
	srv.ResetRequests()

	got := lock.NewChecker(srv.Client("")).Check(ctx, lockDir, []lock.Entry{e1, e2, e3})

	if len(got) != 3 {
		t.Fatalf("got %d statuses", len(got))
	}
	for i, st := range got {
		if st.Err != nil || !st.UpToDate() {
			t.Errorf("entry %d: %+v", i, st)
		}
		if st.Entry.Dest != []string{"v/d1", "v/d2", "v/x"}[i] {
			t.Errorf("results must keep the input order, entry %d is %s", i, st.Entry.Dest)
		}
	}
	// 3 entries across 2 distinct (repo, ref) pairs: exactly 2 ref resolutions, 2 tree requests.
	if n := srv.Count("api", "/commits/"); n != 2 {
		t.Errorf("ref resolutions = %d, want 2", n)
	}
	if n := srv.Count("api", "/git/trees/"); n != 2 {
		t.Errorf("tree requests = %d, want 2", n)
	}
	if n := srv.Count("", "/contents/") + srv.Count("raw", ""); n != 0 {
		t.Errorf("status must not download file contents (%d requests)", n)
	}
}

func TestCheckerSharesTreesAcrossRefsThatResolveToTheSameCommit(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	c1 := repo.Commit("main", map[string]string{"d/a": "A", "e/b": "B"})
	repo.Tag("v1", c1)
	lockDir := t.TempDir()
	e1 := track(t, srv, lockDir, "o", "r", "main", "d", "one", map[string]string{"d/a": "A"})
	e2 := track(t, srv, lockDir, "o", "r", "main", "e", "two", map[string]string{"e/b": "B"})
	e2.Ref = "v1" // a different ref pointing at the same commit
	srv.ResetRequests()

	lock.NewChecker(srv.Client("")).Check(ctx, lockDir, []lock.Entry{e1, e2})

	if n := srv.Count("api", "/commits/"); n != 2 {
		t.Errorf("ref resolutions = %d, want 2", n)
	}
	if n := srv.Count("api", "/git/trees/"); n != 1 {
		t.Errorf("tree requests = %d, want 1 (same commit)", n)
	}
}

func TestCheckerOneBrokenEntryDoesNotStopTheOthers(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"d/a": "A"})
	lockDir := t.TempDir()
	good := track(t, srv, lockDir, "o", "r", "main", "d", "good", map[string]string{"d/a": "A"})
	gone := good
	gone.Source, gone.Dest = "o/deleted-repo", "gone"
	badSource := good
	badSource.Source, badSource.Dest = "not-a-repo", "bad"
	badRef := good
	badRef.Ref, badRef.Dest = "no-such-branch", "badref"

	got := lock.NewChecker(srv.Client("")).Check(ctx, lockDir, []lock.Entry{gone, good, badSource, badRef})

	if !errors.Is(got[0].Err, github.ErrNotFound) {
		t.Errorf("missing repo: %v", got[0].Err)
	}
	if got[1].Err != nil || !got[1].UpToDate() {
		t.Errorf("the healthy entry must still be checked: %+v", got[1])
	}
	if got[2].Err == nil || !strings.Contains(got[2].Err.Error(), "owner/repo") {
		t.Errorf("bad source: %v", got[2].Err)
	}
	if !errors.Is(got[3].Err, github.ErrRefNotFound) {
		t.Errorf("bad ref: %v", got[3].Err)
	}
	for _, i := range []int{0, 2, 3} {
		if got[i].UpToDate() {
			t.Errorf("entry %d failed to check and must not count as up to date", i)
		}
	}
}

func TestCheckerRateLimitIsReportedPerEntry(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"d/a": "A"})
	lockDir := t.TempDir()
	e := track(t, srv, lockDir, "o", "r", "main", "d", "x", map[string]string{"d/a": "A"})
	srv.RateLimited(true)
	st := lock.NewChecker(srv.Client("")).CheckEntry(ctx, lockDir, e)
	var rl *github.RateLimitError
	if !errors.As(st.Err, &rl) {
		t.Errorf("err = %v", st.Err)
	}
	// A failed lookup is remembered: the same repo is not requested again for the next entry.
	srv.ResetRequests()
	chk := lock.NewChecker(srv.Client(""))
	chk.Check(ctx, lockDir, []lock.Entry{e, func() lock.Entry { x := e; x.Dest = "y"; return x }()})
	if n := srv.Count("api", "/commits/"); n != 1 {
		t.Errorf("requests after a failed lookup = %d, want 1", n)
	}
}

func TestCheckerIgnoresSubmodulesAndHandlesSymlinks(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	repo.Apply("main",
		githubtest.File("d/a", "A"),
		githubtest.Symlink("d/link", "a"),
		githubtest.Submodule("d/sub", "1111111111111111111111111111111111111111"),
	)
	lockDir := t.TempDir()
	// What add would have recorded on Unix: the file and the symlink, never the submodule.
	e := lock.Entry{Source: "o/r", Path: "d", Ref: "main", Commit: repo.Head("main"), Dest: "v", Files: map[string]string{
		"a": githash.Bytes([]byte("A")), "link": githash.Bytes([]byte("a")),
	}}
	write(t, e.LocalPath(lockDir, "a"), "A")

	t.Run("symlinks skipped (Windows behaviour)", func(t *testing.T) {
		chk := lock.NewChecker(srv.Client(""))
		chk.SkipSymlinks = true
		st := chk.CheckEntry(ctx, lockDir, e)
		got := states(st)
		if got["a"] != lock.UpToDate {
			t.Errorf("got %v", got)
		}
		if _, present := got["sub"]; present {
			t.Error("a submodule is never tracked")
		}
		// The locked symlink is not upstream-visible when skipped, so it reads as removed.
		if got["link"] != lock.RemovedUpstream {
			t.Errorf("link = %v", got["link"])
		}
	})

	t.Run("symlinks tracked (Unix)", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("creates real symlinks")
		}
		if err := os.Symlink("a", e.LocalPath(lockDir, "link")); err != nil {
			t.Fatal(err)
		}
		chk := lock.NewChecker(srv.Client(""))
		chk.SkipSymlinks = false
		st := chk.CheckEntry(ctx, lockDir, e)
		if got := states(st); got["a"] != lock.UpToDate || got["link"] != lock.UpToDate {
			t.Errorf("got %v", got)
		}
		// Retargeting the symlink is a local modification (its blob is its target).
		_ = os.Remove(e.LocalPath(lockDir, "link"))
		if err := os.Symlink("elsewhere", e.LocalPath(lockDir, "link")); err != nil {
			t.Fatal(err)
		}
		if got := states(chk.CheckEntry(ctx, lockDir, e))["link"]; got != lock.LocallyModified {
			t.Errorf("retargeted link = %v", got)
		}
	})
}

func TestCheckerTypeChangesAreErrors(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	repo.Commit("main", map[string]string{"d/a": "A", "f": "file"})
	lockDir := t.TempDir()
	dirEntry := track(t, srv, lockDir, "o", "r", "main", "d", "dd", map[string]string{"d/a": "A"})
	fileEntry := lock.Entry{Source: "o/r", Path: "f", Ref: "main", Commit: repo.Head("main"), Dest: "ff", Kind: lock.KindFile,
		Files: map[string]string{"f": githash.Bytes([]byte("file"))}}
	write(t, filepath.Join(lockDir, "ff"), "file")

	// d becomes a file; f becomes a directory.
	repo.Apply("main", githubtest.Remove("d"), githubtest.File("d", "now a file"), githubtest.Remove("f"), githubtest.File("f/inner", "x"))
	got := lock.NewChecker(srv.Client("")).Check(ctx, lockDir, []lock.Entry{dirEntry, fileEntry})
	if got[0].Err == nil || !strings.Contains(got[0].Err.Error(), "now a file") {
		t.Errorf("dir entry: %v", got[0].Err)
	}
	if got[1].Err == nil || !strings.Contains(got[1].Err.Error(), "now a directory") {
		t.Errorf("file entry: %v", got[1].Err)
	}
}

func TestCheckerLocalDirectoryWhereFileIsTracked(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"d/a": "A"})
	lockDir := t.TempDir()
	e := track(t, srv, lockDir, "o", "r", "main", "d", "v", map[string]string{"d/a": "A"})
	if err := os.Remove(e.LocalPath(lockDir, "a")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(e.LocalPath(lockDir, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	st := lock.NewChecker(srv.Client("")).CheckEntry(ctx, lockDir, e)
	if st.Err == nil || !strings.Contains(st.Err.Error(), "is a directory") {
		t.Errorf("err = %v", st.Err)
	}
}

func TestCheckerTruncatedUpstreamTree(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	v1 := map[string]string{"d/a": "A", "d/sub/b": "B", "d/sub/deep/c": "C", "other": "o"}
	repo.Commit("main", v1)
	lockDir := t.TempDir()
	e := track(t, srv, lockDir, "o", "r", "main", "d", "v", v1)
	repo.Commit("main", map[string]string{"d/sub/b": "B2"})
	srv.TruncateTrees(true)

	st := lock.NewChecker(srv.Client("")).CheckEntry(ctx, lockDir, e)

	if got := states(st); st.Err != nil || got["sub/b"] != lock.UpstreamChanged || got["a"] != lock.UpToDate || got["sub/deep/c"] != lock.UpToDate {
		t.Errorf("err=%v states=%v", st.Err, got)
	}
}

func TestCheckerContextCancellation(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"d/a": "A"})
	lockDir := t.TempDir()
	e := track(t, srv, lockDir, "o", "r", "main", "d", "v", map[string]string{"d/a": "A"})
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	st := lock.NewChecker(srv.Client("")).CheckEntry(cctx, lockDir, e)
	if !errors.Is(st.Err, context.Canceled) {
		t.Errorf("err = %v", st.Err)
	}
}

func TestModifiedFiles(t *testing.T) {
	lockDir := t.TempDir()
	e := lock.Entry{Source: "o/r", Path: "d", Ref: "main", Commit: strings.Repeat("a", 40), Dest: "v", Files: map[string]string{
		"same": githash.Bytes([]byte("same")), "edited": githash.Bytes([]byte("orig")),
		"deleted": githash.Bytes([]byte("x")), "sub/edited2": githash.Bytes([]byte("orig2")),
	}}
	write(t, e.LocalPath(lockDir, "same"), "same")
	write(t, e.LocalPath(lockDir, "edited"), "EDITED")
	write(t, e.LocalPath(lockDir, "sub/edited2"), "EDITED2")
	// "deleted" is missing: not reported. An untracked file is not looked at.
	write(t, filepath.Join(lockDir, "v", "untracked"), "mine")

	got, err := lock.ModifiedFiles(lockDir, e)
	if err != nil || strings.Join(got, ",") != "edited,sub/edited2" {
		t.Errorf("got %v, %v", got, err)
	}
	// A directory where a file is tracked is an error, not a silent "modified".
	if err := os.Remove(e.LocalPath(lockDir, "same")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(e.LocalPath(lockDir, "same"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := lock.ModifiedFiles(lockDir, e); err == nil {
		t.Error("expected an error")
	}
	if got, err := lock.ModifiedFiles(lockDir, lock.Entry{Files: map[string]string{}}); err != nil || got != nil {
		t.Errorf("empty entry: %v, %v", got, err)
	}
}
