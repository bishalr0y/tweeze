package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/bishalr0y/tweeze/internal/github/githubtest"
	"github.com/bishalr0y/tweeze/internal/lock"
)

func loadLock(t *testing.T, dir string) *lock.File {
	t.Helper()
	f, err := lock.Load(filepath.Join(dir, lock.FileName))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func fileBytes(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAddDirectoryCreatesTheLockfile(t *testing.T) {
	h := newHarness(t)
	proj := h.project()
	head := h.repo.Head("main")

	out, errOut, code := h.run("add", "o/r/d", "-o", "vendor/d", "-j", "1")

	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	wantOut := fmt.Sprintf(`→ o/r @ main (%s)  d
  3 files, 6 B → %s
  a.txt
  b.txt
  sub/c.txt
✓ 3 files downloaded in <t>
  tracked vendor/d in tweeze.lock
`, head[:7], "."+string(filepath.Separator)+filepath.Join("vendor", "d"))
	if got := normalize(out); got != wantOut {
		t.Errorf("stdout:\n%s\nwant:\n%s", got, wantOut)
	}
	if errOut != "" {
		t.Errorf("stderr = %q", errOut)
	}
	for p, c := range map[string]string{"a.txt": "A", "b.txt": "BB", "sub/c.txt": "CCC"} {
		if got := read(t, filepath.Join(proj, "vendor", "d", filepath.FromSlash(p))); got != c {
			t.Errorf("%s = %q", p, got)
		}
	}

	want := fmt.Sprintf(`# tweeze.lock: records what tweeze downloaded and from where.
# Commit this file. Change it with tweeze commands, not by hand.

version = 1

[[entry]]
source = "o/r"
path = "d"
ref = "main"
commit = "%s"
dest = "vendor/d"

[entry.files]
"a.txt" = "%s"
"b.txt" = "%s"
"sub/c.txt" = "%s"
`, head, h.repo.BlobSHA(head, "d/a.txt"), h.repo.BlobSHA(head, "d/b.txt"), h.repo.BlobSHA(head, "d/sub/c.txt"))
	if got := fileBytes(t, filepath.Join(proj, lock.FileName)); got != want {
		t.Errorf("tweeze.lock:\n%s\nwant:\n%s", got, want)
	}
}

func TestAddFile(t *testing.T) {
	h := newHarness(t)
	proj := h.project()
	head := h.repo.Head("main")

	for _, tc := range []struct{ out, dest string }{
		{"docs/renamed.txt", "docs/renamed.txt"},
		{"notes/", "notes/a.txt"},
	} {
		if _, errOut, code := h.run("add", "o/r/d/a.txt", "-o", tc.out); code != 0 {
			t.Fatalf("-o %q: exit %d: %s", tc.out, code, errOut)
		}
		e := loadLock(t, proj).Find(tc.dest)
		if e == nil {
			t.Fatalf("-o %q: no entry for %s in %+v", tc.out, tc.dest, loadLock(t, proj).Entries)
		}
		if !e.IsFile() || e.Path != "d/a.txt" || len(e.Files) != 1 || e.Files["a.txt"] != h.repo.BlobSHA(head, "d/a.txt") {
			t.Errorf("entry = %+v", e)
		}
		if read(t, filepath.Join(proj, filepath.FromSlash(tc.dest))) != "A" {
			t.Errorf("%s has wrong content", tc.dest)
		}
	}
}

func TestAddDefaultDestinationIsTheBaseName(t *testing.T) {
	h := newHarness(t)
	proj := h.project()
	if _, errOut, code := h.run("add", "o/r/d"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	if e := loadLock(t, proj).Find("d"); e == nil || read(t, filepath.Join(proj, "d", "a.txt")) != "A" {
		t.Errorf("entries = %+v", loadLock(t, proj).Entries)
	}
}

func TestAddFromASubdirectoryWritesDestRelativeToTheLockfile(t *testing.T) {
	h := newHarness(t)
	proj := h.project()
	sub := filepath.Join(proj, "services", "api")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	h.cd(sub)

	// No lockfile yet: it is created at the git root, not in the subdirectory.
	if _, errOut, code := h.run("add", "o/r/d", "-o", "vendor/d"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	if exists(filepath.Join(sub, lock.FileName)) {
		t.Error("the lockfile must not be created in the subdirectory")
	}
	if e := loadLock(t, proj).Find("services/api/vendor/d"); e == nil {
		t.Fatalf("entries = %+v", loadLock(t, proj).Entries)
	}
	if read(t, filepath.Join(sub, "vendor", "d", "a.txt")) != "A" {
		t.Error("files must land relative to the current directory")
	}

	// Now a lockfile exists above: a second add finds it and appends.
	other := filepath.Join(proj, "tools")
	if err := os.Mkdir(other, 0o755); err != nil {
		t.Fatal(err)
	}
	h.cd(other)
	if _, errOut, code := h.run("add", "o/r/d/b.txt", "-o", "b.txt"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	f := loadLock(t, proj)
	if len(f.Entries) != 2 || f.Find("tools/b.txt") == nil || f.Find("services/api/vendor/d") == nil {
		t.Errorf("entries = %+v", f.Entries)
	}
	if exists(filepath.Join(other, lock.FileName)) {
		t.Error("a second lockfile was created")
	}
}

func TestAddWithoutAGitRepositoryPutsTheLockfileHere(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	h.cd(dir)
	if _, errOut, code := h.run("add", "o/r/d", "-o", "x"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	if !exists(filepath.Join(dir, lock.FileName)) || loadLock(t, dir).Find("x") == nil {
		t.Error("expected a lockfile in the current directory")
	}
}

func TestAddRecordsTheRefAsAsked(t *testing.T) {
	h := newHarness(t)
	proj := h.project()
	c1 := h.repo.Head("main")
	h.repo.Tag("v1", c1)
	h.repo.Branch("feature/foo", c1)
	c2 := h.repo.Commit("feature/foo", map[string]string{"d/a.txt": "A on the branch"})

	for _, tc := range []struct {
		args              []string
		dest, ref, commit string
	}{
		{[]string{"o/r/d"}, "default", "main", c1},
		{[]string{"o/r/d@v1"}, "tag", "v1", c1},
		{[]string{"https://github.com/o/r/tree/feature/foo/d"}, "slash", "feature/foo", c2},
		{[]string{"o/r/d@" + c1}, "sha", c1, c1},
	} {
		if _, errOut, code := h.run(append(append([]string{"add"}, tc.args...), "-o", tc.dest)...); code != 0 {
			t.Fatalf("%v: %s", tc.args, errOut)
		}
		e := loadLock(t, proj).Find(tc.dest)
		if e == nil || e.Ref != tc.ref || e.Commit != tc.commit || e.Path != "d" || e.Source != "o/r" {
			t.Errorf("%v: entry = %+v, want ref %q commit %s", tc.args, e, tc.ref, tc.commit)
		}
	}
}

func TestAddRepoRoot(t *testing.T) {
	h := newHarness(t)
	proj := h.project()
	if _, errOut, code := h.run("add", "o/r", "-o", "mirror"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	e := loadLock(t, proj).Find("mirror")
	if e == nil || e.Path != "" || len(e.Files) != 3 || e.Files["d/sub/c.txt"] == "" {
		t.Errorf("entry = %+v", e)
	}
}

func TestFailedDownloadLeavesTheLockfileUntouched(t *testing.T) {
	h := newHarness(t)
	proj := h.project()

	// No lockfile before: none must appear.
	h.srv.FailNext("b.txt", 404, 100)
	if _, errOut, code := h.run("add", "o/r/d", "-o", "first", "-j", "1"); code == 0 || !strings.Contains(errOut, "b.txt") {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if exists(filepath.Join(proj, lock.FileName)) {
		t.Error("a failed add must not create the lockfile")
	}

	// A lockfile before: its bytes must not change.
	if _, errOut, code := h.run("add", "o/r/d/a.txt", "-o", "ok.txt"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	before := fileBytes(t, filepath.Join(proj, lock.FileName))
	if _, _, code := h.run("add", "o/r/d", "-o", "second", "-j", "1"); code == 0 {
		t.Fatal("expected the download to fail (b.txt still fails)")
	}
	if after := fileBytes(t, filepath.Join(proj, lock.FileName)); after != before {
		t.Errorf("the lockfile changed after a failed add:\n%s\n---\n%s", before, after)
	}
	if loadLock(t, proj).Find("second") != nil {
		t.Error("the failed entry was recorded")
	}
}

func TestReAddingATrackedDestinationNeedsForce(t *testing.T) {
	h := newHarness(t)
	proj := h.project()
	if _, errOut, code := h.run("add", "o/r/d", "-o", "vendor/d"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	first := loadLock(t, proj).Find("vendor/d").Commit
	before := fileBytes(t, filepath.Join(proj, lock.FileName))
	write(t, filepath.Join(proj, "vendor", "d", "a.txt"), "my local edit")
	c2 := h.repo.Commit("main", map[string]string{"d/a.txt": "A v2", "d/new.txt": "new"})
	h.srv.ResetRequests()

	out, errOut, code := h.run("add", "o/r/d", "-o", "vendor/d")

	if code == 0 || out != "" {
		t.Fatalf("exit %d, stdout %q", code, out)
	}
	if !strings.Contains(errOut, "vendor/d is already tracked") || !strings.Contains(errOut, "--force") {
		t.Errorf("stderr = %q", errOut)
	}
	if h.srv.Count("raw", "") != 0 {
		t.Error("a refused re-add must not download anything")
	}
	if fileBytes(t, filepath.Join(proj, lock.FileName)) != before || read(t, filepath.Join(proj, "vendor", "d", "a.txt")) != "my local edit" {
		t.Error("a refused re-add must change nothing")
	}

	if _, errOut, code := h.run("add", "o/r/d", "-o", "vendor/d", "--force"); code != 0 {
		t.Fatalf("--force: %s", errOut)
	}
	e := loadLock(t, proj).Find("vendor/d")
	if e.Commit != c2 || e.Commit == first || len(e.Files) != 4 || len(loadLock(t, proj).Entries) != 1 {
		t.Errorf("entry after --force = %+v", e)
	}
	if read(t, filepath.Join(proj, "vendor", "d", "a.txt")) != "A v2" || read(t, filepath.Join(proj, "vendor", "d", "new.txt")) != "new" {
		t.Error("--force must overwrite the files")
	}
}

func TestOverlappingDestinationsAreRejectedBeforeDownloading(t *testing.T) {
	h := newHarness(t)
	proj := h.project()
	if _, errOut, code := h.run("add", "o/r/d", "-o", "vendor/d"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	before := fileBytes(t, filepath.Join(proj, lock.FileName))
	h.srv.ResetRequests()

	for _, dest := range []string{"vendor/d/inner", "vendor"} {
		_, errOut, code := h.run("add", "o/r/d/sub", "-o", dest)
		if code == 0 || !strings.Contains(errOut, "overlapping") {
			t.Errorf("-o %s: exit %d, stderr %q", dest, code, errOut)
		}
	}
	if h.srv.Count("raw", "") != 0 || fileBytes(t, filepath.Join(proj, lock.FileName)) != before {
		t.Error("nothing may be downloaded or recorded")
	}
}

func TestAddOutsideTheProjectIsRefused(t *testing.T) {
	h := newHarness(t)
	proj := h.project()
	outside := filepath.Join(filepath.Dir(proj), "outside-"+filepath.Base(proj))

	_, errOut, code := h.run("add", "o/r/d", "-o", outside)

	if code == 0 || !strings.Contains(errOut, "must be inside") {
		t.Errorf("exit %d, stderr %q", code, errOut)
	}
	if exists(outside) || exists(filepath.Join(proj, lock.FileName)) {
		t.Error("nothing may be written")
	}
	// The project root itself cannot be tracked either.
	if _, errOut, code := h.run("add", "o/r/d", "-o", "."); code == 0 || !strings.Contains(errOut, "must be inside") {
		t.Errorf("-o . : exit %d, stderr %q", code, errOut)
	}
}

func TestAddRefusesToClobberUntrackedFiles(t *testing.T) {
	h := newHarness(t)
	proj := h.project()
	write(t, filepath.Join(proj, "vendor", "a.txt"), "mine")
	_, errOut, code := h.run("add", "o/r/d", "-o", "vendor")
	if code == 0 || !strings.Contains(errOut, "--force") {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if read(t, filepath.Join(proj, "vendor", "a.txt")) != "mine" || exists(filepath.Join(proj, lock.FileName)) {
		t.Error("nothing may change")
	}
	if _, errOut, code := h.run("add", "o/r/d", "-o", "vendor", "--force"); code != 0 {
		t.Fatalf("--force: %s", errOut)
	}
	if read(t, filepath.Join(proj, "vendor", "a.txt")) != "A" || loadLock(t, proj).Find("vendor") == nil {
		t.Error("--force should overwrite and track")
	}
}

func TestAddLeavesSkippedEntriesOutOfTheLockfile(t *testing.T) {
	h := newHarness(t)
	proj := h.project()
	h.repo.Apply("main",
		githubtest.Submodule("d/vendor/lib", "1111111111111111111111111111111111111111"),
		githubtest.Symlink("d/link", "a.txt"),
	)
	if _, errOut, code := h.run("add", "o/r/d", "-o", "x"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	e := loadLock(t, proj).Find("x")
	if _, ok := e.Files["vendor/lib"]; ok {
		t.Error("a submodule is never downloaded, so it must not be tracked")
	}
	if _, ok := e.Files["link"]; ok == (runtime.GOOS == "windows") {
		t.Errorf("symlink tracked = %v on %s", ok, runtime.GOOS)
	}
	if len(e.Files) < 3 {
		t.Errorf("files = %v", e.Files)
	}
}

func TestAddAFileThatIsSkippedHasNothingToTrack(t *testing.T) {
	h := newHarness(t)
	proj := h.project()
	h.repo.Apply("main", githubtest.Submodule("sub", "1111111111111111111111111111111111111111"))
	_, errOut, code := h.run("add", "o/r/sub", "-o", "x")
	if code == 0 || !strings.Contains(errOut, "nothing to track") {
		t.Errorf("exit %d: %s", code, errOut)
	}
	if exists(filepath.Join(proj, lock.FileName)) {
		t.Error("no lockfile expected")
	}
}

func TestAddWithACorruptLockfileStopsBeforeDownloading(t *testing.T) {
	h := newHarness(t)
	proj := h.project()
	write(t, filepath.Join(proj, lock.FileName), "version = 99\n")
	h.srv.ResetRequests()
	_, errOut, code := h.run("add", "o/r/d", "-o", "x")
	if code == 0 || !strings.Contains(errOut, "unsupported lockfile version 99") {
		t.Errorf("exit %d: %s", code, errOut)
	}
	if h.srv.Count("raw", "") != 0 || exists(filepath.Join(proj, "x")) {
		t.Error("nothing may be downloaded")
	}
	if fileBytes(t, filepath.Join(proj, lock.FileName)) != "version = 99\n" {
		t.Error("the unreadable lockfile must not be rewritten")
	}
}

func TestAddCommonFailuresMatchGet(t *testing.T) {
	h := newHarness(t)
	h.project()
	for name, args := range map[string][]string{
		"missing repo": {"add", "o/missing"},
		"bad source":   {"add", "notasource"},
		"missing path": {"add", "o/r/nope"},
		"no source":    {"add"},
	} {
		out, errOut, code := h.run(args...)
		if code == 0 || out != "" || !strings.Contains(errOut, "error:") {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", name, code, out, errOut)
		}
	}
}
