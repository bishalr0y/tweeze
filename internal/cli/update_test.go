package cli

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bishalr0y/tweeze/internal/github/githubtest"
	"github.com/bishalr0y/tweeze/internal/lock"
)

func TestUpdateAppliesEachStateAndProtectsLocalChanges(t *testing.T) {
	h := newHarness(t)
	proj, c1, c2 := drifted(t, h)
	d := filepath.Join(proj, "vendor", "d")
	h.srv.ResetRequests()

	out, errOut, code := h.run("update")

	want := fmt.Sprintf(`.github/ci.yml  up to date
vendor/d  %s → %s
  ! conf  skipped: conflict (see `+"`tweeze diff vendor/d`"+`, or --force)
  – delloc  kept (deleted locally)
  – loc  kept (local changes)
  ✓ new  added
  ✓ rmclean  removed
  ! rmmod  skipped: conflict (edited locally, removed upstream; see `+"`tweeze diff vendor/d`"+`, or --force)
  ✓ up  updated
`, c1[:7], c2[:7])
	if out != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", out, want)
	}
	if code != 1 || errOut != "" {
		t.Errorf("exit %d (a skipped conflict must exit 1), stderr %q", code, errOut)
	}

	// Disk: changed files updated, local changes intact.
	got := tree(t, d)
	for p, c := range map[string]string{
		"up": "up v2\n", "new": "brand new\n", "same": "same\n",
		"loc": "loc EDITED\n", "conf": "conf EDITED\n", "rmmod": "rmmod EDITED\n",
	} {
		if got[p] != c {
			t.Errorf("%s = %q, want %q", p, got[p], c)
		}
	}
	if _, ok := got["rmclean"]; ok {
		t.Error("rmclean (removed upstream, untouched locally) should be deleted")
	}
	if _, ok := got["delloc"]; ok {
		t.Error("delloc was deleted by the user and must stay deleted")
	}
	// Only the two files that needed new content were downloaded.
	if n := h.srv.Count("raw", ""); n != 2 {
		t.Errorf("downloads = %d, want 2 (up and new)", n)
	}

	// Lock: commit moved; applied files carry the new SHA; kept/skipped keep the old one.
	e := loadLock(t, proj).Find("vendor/d")
	s := h.srv.Repo("o", "s")
	wantFiles := map[string]string{
		"up": s.BlobSHA(c2, "d/up"), "new": s.BlobSHA(c2, "d/new"), "same": s.BlobSHA(c1, "d/same"),
		"loc": s.BlobSHA(c1, "d/loc"), "conf": s.BlobSHA(c1, "d/conf"),
		"delloc": s.BlobSHA(c1, "d/delloc"), "rmmod": s.BlobSHA(c1, "d/rmmod"),
	}
	if e.Commit != c2 || len(e.Files) != len(wantFiles) {
		t.Fatalf("entry = %+v", e)
	}
	for rel, sha := range wantFiles {
		if e.Files[rel] != sha {
			t.Errorf("lock %s = %s, want %s", rel, e.Files[rel], sha)
		}
	}

	// What was skipped keeps showing up.
	status, _, _ := h.run("status")
	for _, w := range []string{"  C  conf", "  L  delloc", "  L  loc", "  C  rmmod"} {
		if !strings.Contains(status, w) {
			t.Errorf("status after update is missing %q:\n%s", w, status)
		}
	}
	listed := map[string]bool{}
	for _, line := range strings.Split(status, "\n") {
		if f := strings.Fields(line); len(f) > 2 && strings.HasPrefix(line, "  ") {
			listed[f[1]] = true
		}
	}
	for _, gone := range []string{"up", "new", "rmclean", "same"} {
		if listed[gone] {
			t.Errorf("%q is up to date and must not be listed:\n%s", gone, status)
		}
	}
}

func TestUpdateNeverOverwritesLocalChangesWithoutForce(t *testing.T) {
	h := newHarness(t)
	proj, _, _ := drifted(t, h)
	d := filepath.Join(proj, "vendor", "d")
	before := map[string]string{}
	for _, rel := range []string{"loc", "conf", "rmmod"} {
		before[rel] = fileBytes(t, filepath.Join(d, rel))
	}

	for i := 0; i < 2; i++ { // twice: the protection must hold on every run
		h.run("update")
		for rel, want := range before {
			if got := fileBytes(t, filepath.Join(d, rel)); got != want {
				t.Fatalf("run %d: %s was changed: %q -> %q", i+1, rel, want, got)
			}
		}
		if exists(filepath.Join(d, "delloc")) {
			t.Fatalf("run %d: a file the user deleted came back", i+1)
		}
	}
}

func TestUpdateForceMakesFilesMatchUpstream(t *testing.T) {
	h := newHarness(t)
	proj, c1, c2 := drifted(t, h)
	d := filepath.Join(proj, "vendor", "d")

	out, errOut, code := h.run("update", "--force")

	if code != 0 || errOut != "" {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	want := fmt.Sprintf(`.github/ci.yml  up to date
vendor/d  %s → %s
  ✓ conf  updated (local changes overwritten)
  ✓ delloc  restored
  ✓ loc  updated (local changes overwritten)
  ✓ new  added
  ✓ rmclean  removed
  ✓ rmmod  removed (local changes discarded)
  ✓ up  updated
`, c1[:7], c2[:7])
	if out != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", out, want)
	}
	got := tree(t, d)
	for p, c := range map[string]string{"conf": "conf v2\n", "delloc": "delloc v1\n", "loc": "loc v1\n", "up": "up v2\n", "new": "brand new\n", "same": "same\n"} {
		if got[p] != c {
			t.Errorf("%s = %q, want %q", p, got[p], c)
		}
	}
	if len(got) != 6 {
		t.Errorf("files = %v (rmmod and rmclean must be gone)", got)
	}
	wantStatus := ".github/ci.yml  o/s@main  up to date\nvendor/d        o/s@main  up to date\n"
	if status, _, code := h.run("status", "--exit-code"); code != 0 || status != wantStatus {
		t.Errorf("after --force everything must be up to date (exit %d):\n%s", code, status)
	}
}

func TestUpdateRoundTrip(t *testing.T) {
	h := newHarness(t)
	s := h.srv.AddRepo("o", "s")
	s.Commit("main", map[string]string{"d/a": "a1\n", "d/b": "b1\n", "d/c": "c1\n", "d/sub/e": "e1\n"})
	h.project()
	if _, errOut, code := h.run("add", "o/s/d", "-o", "vendor/d"); code != 0 {
		t.Fatalf("add: %s", errOut)
	}
	if out, _, code := h.run("status", "--exit-code"); code != 0 || out != "vendor/d  o/s@main  up to date\n" {
		t.Fatalf("fresh status: exit %d: %s", code, out)
	}

	c1 := loadLock(t, h.cwd).Find("vendor/d").Commit
	// Upstream: modify a file, add a file (also in a new folder), delete a file and a folder.
	c2 := s.Apply("main",
		githubtest.File("d/a", "a2\n"),
		githubtest.File("d/new", "n\n"),
		githubtest.File("d/fresh/x", "x\n"),
		githubtest.Remove("d/b"),
		githubtest.Remove("d/sub"),
	)

	status, _, code := h.run("status")
	wantStatus := fmt.Sprintf(`vendor/d  o/s@main  %s → %s
  M  a        upstream changed
  -  b        removed upstream
  +  fresh/x  added upstream
  +  new      added upstream
  -  sub/e    removed upstream
`, c1[:7], c2[:7])
	if code != 0 || status != wantStatus {
		t.Fatalf("status after the upstream change (exit %d):\n%s\nwant:\n%s", code, status, wantStatus)
	}

	if out, errOut, code := h.run("update"); code != 0 || errOut != "" {
		t.Fatalf("update: exit %d, stderr %q\n%s", code, errOut, out)
	}

	out, _, code := h.run("status", "--exit-code")
	if code != 0 || out != "vendor/d  o/s@main  up to date\n" {
		t.Errorf("after update every file must be up to date (exit %d):\n%s", code, out)
	}
	files := tree(t, filepath.Join(h.cwd, "vendor", "d"))
	want := map[string]string{"a": "a2\n", "c": "c1\n", "new": "n\n", "fresh/x": "x\n"}
	if len(files) != len(want) {
		t.Errorf("files = %v", files)
	}
	for p, c := range want {
		if files[p] != c {
			t.Errorf("%s = %q, want %q", p, files[p], c)
		}
	}
	if exists(filepath.Join(h.cwd, "vendor", "d", "sub")) {
		t.Error("a folder that lost all its files upstream should be gone")
	}
	if e := loadLock(t, h.cwd).Find("vendor/d"); e.Commit != c2 || len(e.Files) != 4 {
		t.Errorf("entry = %+v", e)
	}
	// And a second update has nothing to do.
	if out, _, code := h.run("update"); code != 0 || out != "vendor/d  up to date\n" {
		t.Errorf("second update: exit %d: %q", code, out)
	}
}

func TestUpdateRoundTripKeepsLocalEditsVisible(t *testing.T) {
	h := newHarness(t)
	s := h.srv.AddRepo("o", "s")
	s.Commit("main", map[string]string{"d/mine": "m1\n", "d/theirs": "t1\n"})
	proj := h.project()
	if _, errOut, code := h.run("add", "o/s/d", "-o", "vendor/d"); code != 0 {
		t.Fatalf("add: %s", errOut)
	}
	write(t, filepath.Join(proj, "vendor", "d", "mine"), "my edit\n")

	t.Run("upstream changes elsewhere: the edit stays a local modification", func(t *testing.T) {
		s.Commit("main", map[string]string{"d/theirs": "t2\n"})
		if out, errOut, code := h.run("update"); code != 0 || errOut != "" || !strings.Contains(out, "✓ theirs  updated") || !strings.Contains(out, "– mine  kept (local changes)") {
			t.Fatalf("exit %d: %s %s", code, out, errOut)
		}
		status, _, code := h.run("status", "--exit-code")
		if code != 1 || !strings.Contains(status, "  L  mine  locally modified") || strings.Contains(status, "theirs") {
			t.Errorf("the edited file must not silently become up to date (exit %d):\n%s", code, status)
		}
		if fileBytes(t, filepath.Join(proj, "vendor", "d", "mine")) != "my edit\n" {
			t.Error("the edit was lost")
		}
	})

	t.Run("upstream changes the same file: it becomes a conflict, still not up to date", func(t *testing.T) {
		s.Commit("main", map[string]string{"d/mine": "m2 upstream\n"})
		if out, _, code := h.run("update"); code != 1 || !strings.Contains(out, "! mine  skipped: conflict") {
			t.Fatalf("exit %d: %s", code, out)
		}
		status, _, _ := h.run("status")
		if !strings.Contains(status, "  C  mine  conflict") {
			t.Errorf("status:\n%s", status)
		}
		if fileBytes(t, filepath.Join(proj, "vendor", "d", "mine")) != "my edit\n" {
			t.Error("the edit was lost")
		}
		// The user resolves it by adopting upstream by hand; update then just records it.
		write(t, filepath.Join(proj, "vendor", "d", "mine"), "m2 upstream\n")
		h.srv.ResetRequests()
		if out, _, code := h.run("update"); code != 0 || !strings.Contains(out, "✓ mine  updated") {
			t.Errorf("exit %d: %s", code, out)
		}
		if h.srv.Count("raw", "") != 0 {
			t.Error("nothing needs downloading when the file already matches")
		}
		if out, _, code := h.run("status", "--exit-code"); code != 0 {
			t.Errorf("exit %d:\n%s", code, out)
		}
	})
}

func TestUpdateFailureLeavesThatEntryUntouchedAndOthersProceed(t *testing.T) {
	h := newHarness(t)
	s := h.srv.AddRepo("o", "s")
	s.Commit("main", map[string]string{"d/up": "up v1\n", "d/new0": "n0\n", "cfg.yml": "cfg v1\n"})
	proj := h.project()
	for _, args := range [][]string{{"add", "o/s/d", "-o", "vendor/d"}, {"add", "o/s/cfg.yml", "-o", "ci.yml"}} {
		if _, errOut, code := h.run(args...); code != 0 {
			t.Fatalf("%s", errOut)
		}
	}
	c1 := loadLock(t, proj).Find("vendor/d").Commit
	dEntryBefore := *loadLock(t, proj).Find("vendor/d")
	c2 := s.Commit("main", map[string]string{"d/up": "up v2\n", "d/added": "added\n", "cfg.yml": "cfg v2\n"})
	h.srv.FailNext("d/up", 500, 100) // "up" keeps failing, even after the client's retries

	out, errOut, code := h.run("update", "-j", "1")

	if code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	if !strings.Contains(errOut, "error: vendor/d: up:") {
		t.Errorf("stderr = %q", errOut)
	}
	if !strings.Contains(out, "! not updated, its files and lock entry are unchanged") || !strings.Contains(out, "ci.yml  "+c1[:7]+" → "+c2[:7]) || !strings.Contains(out, "✓ ci.yml  updated") {
		t.Errorf("stdout:\n%s", out)
	}

	lf := loadLock(t, proj)
	if e := lf.Find("vendor/d"); e.Commit != c1 || fmt.Sprint(e.Files) != fmt.Sprint(dEntryBefore.Files) {
		t.Errorf("the failed entry's lock must be unchanged: %+v", e)
	}
	if e := lf.Find("ci.yml"); e.Commit != c2 || fileBytes(t, filepath.Join(proj, "ci.yml")) != "cfg v2\n" {
		t.Errorf("the healthy entry must still be updated: %+v", e)
	}
	if fileBytes(t, filepath.Join(proj, "vendor", "d", "up")) != "up v1\n" {
		t.Error("the file that failed must be untouched")
	}
	for p := range tree(t, proj) {
		if strings.HasSuffix(p, ".tweeze-tmp") {
			t.Errorf("partial file left behind: %s", p)
		}
	}
}

func TestUpdateSelectsEntries(t *testing.T) {
	h := newHarness(t)
	s := h.srv.AddRepo("o", "s")
	s.Commit("main", map[string]string{"one/a": "1\n", "two/b": "2\n", "three/c": "3\n"})
	proj := h.project()
	for _, n := range []string{"one", "two", "three"} {
		if _, errOut, code := h.run("add", "o/s/"+n, "-o", "v/"+n); code != 0 {
			t.Fatalf("%s", errOut)
		}
	}
	s.Commit("main", map[string]string{"one/a": "1b\n", "two/b": "2b\n", "three/c": "3b\n"})

	out, _, code := h.run("update", "v/two", "v/one", "./v/two/")
	if code != 0 || strings.Count(out, "v/two") != 1 || !strings.HasPrefix(out, "v/two ") || !strings.Contains(out, "v/one") || strings.Contains(out, "v/three") {
		t.Errorf("exit %d (named entries only, in the order given, once each):\n%s", code, out)
	}
	if fileBytes(t, filepath.Join(proj, "v", "three", "c")) != "3\n" || fileBytes(t, filepath.Join(proj, "v", "one", "a")) != "1b\n" {
		t.Error("only the named entries may be updated")
	}
	if loadLock(t, proj).Find("v/three").Commit == s.Head("main") {
		t.Error("an entry that was not named must keep its lock entry")
	}

	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"not tracked": {[]string{"update", "nope"}, "nope is not tracked (tracked: v/one, v/three, v/two)"},
		"inside one":  {[]string{"update", "v/one/a"}, "part of the tracked entry v/one"},
		"outside":     {[]string{"update", filepath.Join(filepath.Dir(proj), "x")}, "not inside the project"},
	} {
		before := fileBytes(t, filepath.Join(proj, lock.FileName))
		_, errOut, code := h.run(tc.args...)
		if code == 0 || !strings.Contains(errOut, tc.want) {
			t.Errorf("%s: exit %d: %s", name, code, errOut)
		}
		if fileBytes(t, filepath.Join(proj, lock.FileName)) != before {
			t.Errorf("%s: a refused update must not change the lockfile", name)
		}
	}
}

func TestUpdateWhenEverythingIsUpToDate(t *testing.T) {
	h := newHarness(t)
	proj := h.project()
	if _, errOut, code := h.run("add", "o/r/d", "-o", "vendor/d"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	before := fileBytes(t, filepath.Join(proj, lock.FileName))
	h.srv.ResetRequests()
	out, errOut, code := h.run("update")
	if code != 0 || out != "vendor/d  up to date\n" || errOut != "" {
		t.Errorf("exit %d: %q %q", code, out, errOut)
	}
	if fileBytes(t, filepath.Join(proj, lock.FileName)) != before {
		t.Error("the lockfile must not be rewritten when nothing changed")
	}
	if h.srv.Count("raw", "") != 0 {
		t.Error("nothing to download")
	}
}

func TestUpdateRecordsAnUnrelatedUpstreamCommit(t *testing.T) {
	h := newHarness(t)
	proj := h.project()
	if _, errOut, code := h.run("add", "o/r/d", "-o", "vendor/d"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	c2 := h.repo.Commit("main", map[string]string{"elsewhere": "x"})
	out, _, code := h.run("update")
	if code != 0 || out != "vendor/d  up to date\n" {
		t.Errorf("exit %d: %q", code, out)
	}
	if e := loadLock(t, proj).Find("vendor/d"); e.Commit != c2 {
		t.Errorf("the locked commit should move to %s, got %s", c2, e.Commit)
	}
}

func TestUpdateStopsTrackingASingleFileRemovedUpstream(t *testing.T) {
	h := newHarness(t)
	s := h.srv.AddRepo("o", "s")
	s.Commit("main", map[string]string{"cfg.yml": "v1\n", "keep": "k\n"})
	proj := h.project()
	if _, errOut, code := h.run("add", "o/s/cfg.yml", "-o", ".github/ci.yml"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	write(t, filepath.Join(proj, ".github", "CODEOWNERS"), "* @me")
	s.Delete("main", "cfg.yml")

	out, _, code := h.run("update")

	if code != 0 || !strings.Contains(out, "✓ ci.yml  removed") {
		t.Fatalf("exit %d: %s", code, out)
	}
	if exists(filepath.Join(proj, ".github", "ci.yml")) || !exists(filepath.Join(proj, ".github", "CODEOWNERS")) {
		t.Error("the file goes, its (possibly shared) folder stays")
	}
	if len(loadLock(t, proj).Entries) != 0 {
		t.Error("an entry with nothing left to track must be dropped")
	}
}

func TestUpdateAddedUpstreamNextToAnUnrelatedLocalFile(t *testing.T) {
	h := newHarness(t)
	s := h.srv.AddRepo("o", "s")
	s.Commit("main", map[string]string{"d/a": "a\n"})
	proj := h.project()
	if _, errOut, code := h.run("add", "o/s/d", "-o", "v"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	write(t, filepath.Join(proj, "v", "extra"), "my own extra file\n")
	s.Commit("main", map[string]string{"d/extra": "upstream extra\n"})

	out, _, code := h.run("update")
	if code != 1 || !strings.Contains(out, "! extra  skipped: conflict (new upstream file, but a different local file is in the way;") {
		t.Fatalf("exit %d: %s", code, out)
	}
	if fileBytes(t, filepath.Join(proj, "v", "extra")) != "my own extra file\n" {
		t.Error("the local file must survive")
	}
	if _, ok := loadLock(t, proj).Find("v").Files["extra"]; ok {
		t.Error("a skipped file must not be recorded")
	}
	if out, _, code := h.run("update", "--force"); code != 0 || !strings.Contains(out, "✓ extra  updated (local changes overwritten)") {
		t.Errorf("--force: exit %d: %s", code, out)
	}
	if fileBytes(t, filepath.Join(proj, "v", "extra")) != "upstream extra\n" {
		t.Error("--force should overwrite")
	}
}

func TestUpdateWithoutOrWithEmptyLockfile(t *testing.T) {
	h := newHarness(t)
	h.cd(t.TempDir())
	if _, errOut, code := h.run("update"); code == 0 || !strings.Contains(errOut, "no tweeze.lock found") {
		t.Errorf("exit %d: %s", code, errOut)
	}
	proj := h.project()
	if err := lock.New().Save(filepath.Join(proj, lock.FileName)); err != nil {
		t.Fatal(err)
	}
	if out, _, code := h.run("update"); code != 0 || !strings.Contains(out, "nothing is tracked yet") {
		t.Errorf("exit %d: %s", code, out)
	}
}

func TestUpdateReportsABrokenEntryAndKeepsGoing(t *testing.T) {
	h := newHarness(t)
	proj := h.project()
	if _, errOut, code := h.run("add", "o/r/d", "-o", "good"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	lf := loadLock(t, proj)
	broken := *lf.Find("good")
	broken.Source, broken.Dest = "o/deleted-repo", "aaa-broken"
	_ = lf.Upsert(broken)
	if err := lf.Save(filepath.Join(proj, lock.FileName)); err != nil {
		t.Fatal(err)
	}
	h.repo.Commit("main", map[string]string{"d/a.txt": "A2\n"})

	out, errOut, code := h.run("update")

	if code != 1 || !strings.Contains(errOut, "error: aaa-broken: not found") || !strings.Contains(out, "aaa-broken  error") || !strings.Contains(out, "✓ a.txt  updated") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr: %s", code, out, errOut)
	}
	if fileBytes(t, filepath.Join(proj, "good", "a.txt")) != "A2\n" {
		t.Error("the healthy entry must be updated")
	}
}

func TestUpdateWarnsAboutLFSPointers(t *testing.T) {
	h := newHarness(t)
	h.project()
	if _, errOut, code := h.run("add", "o/r/d", "-o", "v"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	h.repo.Apply("main", githubtest.LFS("d/big.bin", 999))
	out, errOut, code := h.run("update")
	if code != 0 || !strings.Contains(out, "✓ big.bin  added") || !strings.Contains(errOut, "warning: big.bin: Git LFS pointer") {
		t.Errorf("exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
}

func TestUpdateColorsOnlyOnATerminal(t *testing.T) {
	h := newHarness(t)
	drifted(t, h)
	// Run once on a copy of the state: colors must not change the text.
	h.ttyOut = true
	colored, _, _ := h.run("update")
	for _, want := range []string{"\x1b[32m✓\x1b[0m", "\x1b[33m–\x1b[0m", "\x1b[31m!\x1b[0m", "\x1b[32mup to date\x1b[0m"} {
		if !strings.Contains(colored, want) {
			t.Errorf("missing %q in %q", want, colored)
		}
	}
	if strings.Contains(stripANSI(colored), "\x1b") {
		t.Error("stray escape codes")
	}
}

func TestUpdateInterruptedChangesNothing(t *testing.T) {
	h := newHarness(t)
	proj, _, _ := drifted(t, h)
	before := snapshot(t, proj)
	ctx, cancel := contextCancelled()
	defer cancel()
	out, errOut, code := h.runCtx(ctx, "update")
	if code == 0 || out != "" || !strings.Contains(errOut, "interrupted") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if snapshot(t, proj) != before {
		t.Error("a cancelled update must change nothing")
	}
}

func TestUpdateNeverTouchesFilesOutsideTheTrackedSet(t *testing.T) {
	h := newHarness(t)
	s := h.srv.AddRepo("o", "s")
	s.Commit("main", map[string]string{"d/a": "a\n", "other/x": "x\n"})
	proj := h.project()
	if _, errOut, code := h.run("add", "o/s/d", "-o", "v"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	write(t, filepath.Join(proj, "outside.txt"), "not tracked")
	write(t, filepath.Join(proj, "v", "untracked.txt"), "also not tracked")
	s.Commit("main", map[string]string{"d/a": "a2\n", "other/x": "x2\n"})
	if _, _, code := h.run("update"); code != 0 {
		t.Fatal("update failed")
	}
	if fileBytes(t, filepath.Join(proj, "outside.txt")) != "not tracked" || fileBytes(t, filepath.Join(proj, "v", "untracked.txt")) != "also not tracked" {
		t.Error("untracked files must be left alone")
	}
	if exists(filepath.Join(proj, "v", "x")) {
		t.Error("files outside the tracked path must not be pulled in")
	}
}
