package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bishalr0y/tweeze/internal/github/githubtest"
	"github.com/bishalr0y/tweeze/internal/lock"
)

// drifted builds the project the issue describes: a directory entry and a
// single-file entry added with the real commands, then upstream moves on
// (modify, add, delete) and the user edits and deletes some files.
func drifted(t *testing.T, h *harness) (proj, c1, c2 string) {
	t.Helper()
	s := h.srv.AddRepo("o", "s")
	c1 = s.Commit("main", map[string]string{
		"d/same": "same\n", "d/up": "up v1\n", "d/loc": "loc v1\n", "d/conf": "conf v1\n",
		"d/delloc": "delloc v1\n", "d/rmclean": "rmclean v1\n", "d/rmmod": "rmmod v1\n",
		"cfg.yml": "cfg v1\n",
	})
	proj = h.project()
	for _, args := range [][]string{{"add", "o/s/d", "-o", "vendor/d"}, {"add", "o/s/cfg.yml", "-o", ".github/ci.yml"}} {
		if _, errOut, code := h.run(args...); code != 0 {
			t.Fatalf("%v: %s", args, errOut)
		}
	}
	// Local edits.
	d := filepath.Join(proj, "vendor", "d")
	write(t, filepath.Join(d, "loc"), "loc EDITED\n")
	write(t, filepath.Join(d, "conf"), "conf EDITED\n")
	write(t, filepath.Join(d, "rmmod"), "rmmod EDITED\n")
	if err := os.Remove(filepath.Join(d, "delloc")); err != nil {
		t.Fatal(err)
	}
	// Upstream moves on.
	c2 = s.Apply("main",
		githubtest.File("d/up", "up v2\n"),
		githubtest.File("d/conf", "conf v2\n"),
		githubtest.File("d/new", "brand new\n"),
		githubtest.Remove("d/rmclean"),
		githubtest.Remove("d/rmmod"),
	)
	return proj, c1, c2
}

func TestStatusShowsEveryKindOfChange(t *testing.T) {
	h := newHarness(t)
	_, c1, c2 := drifted(t, h)

	out, errOut, code := h.run("status")

	want := fmt.Sprintf(`.github/ci.yml  o/s@main  up to date
vendor/d        o/s@main  %s → %s
  C  conf     conflict
  L  delloc   deleted locally
  L  loc      locally modified
  +  new      added upstream
  -  rmclean  removed upstream
  C  rmmod    conflict (edited locally, removed upstream)
  M  up       upstream changed
`, c1[:7], c2[:7])
	if code != 0 || out != want {
		t.Errorf("exit %d\nstdout:\n%s\nwant:\n%s", code, out, want)
	}
	if errOut != "" {
		t.Errorf("stderr = %q", errOut)
	}
	if strings.ContainsAny(out, "\x1b\r") {
		t.Error("non-terminal output must be plain")
	}
}

func TestStatusAllUpToDate(t *testing.T) {
	h := newHarness(t)
	h.project()
	for _, args := range [][]string{{"add", "o/r/d", "-o", "vendor/d"}, {"add", "o/r/d/a.txt", "-o", "a.txt"}} {
		if _, errOut, code := h.run(args...); code != 0 {
			t.Fatalf("%s", errOut)
		}
	}
	want := "a.txt     o/r@main  up to date\nvendor/d  o/r@main  up to date\n"
	for _, args := range [][]string{{"status"}, {"status", "--exit-code"}} {
		out, errOut, code := h.run(args...)
		if code != 0 || out != want || errOut != "" {
			t.Errorf("%v: exit %d\nstdout:\n%s\nstderr: %q", args, code, out, errOut)
		}
	}
}

func TestStatusWithOnlyLocalChangesShowsOneCommit(t *testing.T) {
	h := newHarness(t)
	proj := h.project()
	if _, errOut, code := h.run("add", "o/r/d", "-o", "vendor/d"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	write(t, filepath.Join(proj, "vendor", "d", "a.txt"), "edited\n")
	out, _, code := h.run("status")
	want := fmt.Sprintf("vendor/d  o/r@main  %s\n  L  a.txt  locally modified\n", h.repo.Head("main")[:7])
	if code != 0 || out != want {
		t.Errorf("exit %d\n%s\nwant:\n%s", code, out, want)
	}
}

func TestStatusExitCodes(t *testing.T) {
	h := newHarness(t)
	drifted(t, h)

	plain, _, code := h.run("status")
	if code != 0 {
		t.Errorf("drift without --exit-code: exit %d, want 0", code)
	}
	out, errOut, code := h.run("status", "--exit-code")
	if code != 1 {
		t.Errorf("drift with --exit-code: exit %d, want 1", code)
	}
	if out != plain || errOut != "" {
		t.Errorf("--exit-code must print the same report and no extra error text; stderr = %q", errOut)
	}
}

func TestStatusReportsABrokenEntryAndKeepsGoing(t *testing.T) {
	h := newHarness(t)
	proj := h.project()
	if _, errOut, code := h.run("add", "o/r/d", "-o", "good"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	lf, err := lock.Load(filepath.Join(proj, lock.FileName))
	if err != nil {
		t.Fatal(err)
	}
	broken := *lf.Find("good")
	broken.Source, broken.Dest = "o/deleted-repo", "broken"
	if err := lf.Upsert(broken); err != nil {
		t.Fatal(err)
	}
	if err := lf.Save(filepath.Join(proj, lock.FileName)); err != nil {
		t.Fatal(err)
	}

	out, errOut, code := h.run("status")

	if want := "broken  o/deleted-repo@main  error\ngood    o/r@main             up to date\n"; out != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", out, want)
	}
	if !strings.HasPrefix(errOut, "error: broken: not found") {
		t.Errorf("stderr = %q", errOut)
	}
	if code != 1 {
		t.Errorf("exit %d: a check that could not be completed must not look like success", code)
	}
}

func TestStatusMakesOneTreeRequestPerRepoAndRef(t *testing.T) {
	h := newHarness(t)
	h.project()
	for _, args := range [][]string{{"add", "o/r/d", "-o", "one"}, {"add", "o/r/d/sub", "-o", "two"}, {"add", "o/r/d/a.txt", "-o", "three.txt"}} {
		if _, errOut, code := h.run(args...); code != 0 {
			t.Fatalf("%s", errOut)
		}
	}
	h.srv.ResetRequests()

	out, _, code := h.run("status")

	if code != 0 || strings.Count(out, "up to date") != 3 {
		t.Fatalf("exit %d: %s", code, out)
	}
	if n := h.srv.Count("api", "/git/trees/"); n != 1 {
		t.Errorf("tree requests = %d, want 1 for three entries from the same repo@ref", n)
	}
	if n := h.srv.Count("api", "/commits/"); n != 1 {
		t.Errorf("ref resolutions = %d, want 1", n)
	}
	if n := h.srv.Count("raw", "") + h.srv.Count("api", "/contents/") + h.srv.Count("api", "/git/blobs/"); n != 0 {
		t.Errorf("status must not download file contents (%d requests)", n)
	}
}

func TestStatusWithoutALockfile(t *testing.T) {
	h := newHarness(t)
	h.cd(t.TempDir())
	out, errOut, code := h.run("status")
	if code == 0 || out != "" || !strings.Contains(errOut, "no tweeze.lock found") || !strings.Contains(errOut, "tweeze add") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestStatusWithAnEmptyLockfile(t *testing.T) {
	h := newHarness(t)
	proj := h.project()
	if err := lock.New().Save(filepath.Join(proj, lock.FileName)); err != nil {
		t.Fatal(err)
	}
	out, _, code := h.run("status", "--exit-code")
	if code != 0 || !strings.Contains(out, "nothing is tracked yet") {
		t.Errorf("exit %d: %q", code, out)
	}
}

func TestStatusFromASubdirectory(t *testing.T) {
	h := newHarness(t)
	proj := h.project()
	if _, errOut, code := h.run("add", "o/r/d", "-o", "vendor/d"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	h.cd(filepath.Join(proj, "vendor", "d", "sub"))
	out, _, code := h.run("status")
	if code != 0 || out != "vendor/d  o/r@main  up to date\n" {
		t.Errorf("exit %d: %q", code, out)
	}
}

func TestStatusColorsOnlyOnATerminal(t *testing.T) {
	h := newHarness(t)
	drifted(t, h)

	plain, _, _ := h.run("status")
	h.ttyOut = true
	colored, _, _ := h.run("status")
	if !strings.Contains(colored, "\x1b[") || strings.Count(colored, "\n") != strings.Count(plain, "\n") {
		t.Errorf("expected colored output on a terminal:\n%q", colored)
	}
	for _, want := range []string{"\x1b[32mup to date", "\x1b[36mM\x1b[0m", "\x1b[33mL\x1b[0m", "\x1b[31mC\x1b[0m", "\x1b[32m+\x1b[0m", "\x1b[31m-\x1b[0m"} {
		if !strings.Contains(colored, want) {
			t.Errorf("missing %q", want)
		}
	}
	// Same text once the color codes are removed.
	if stripANSI(colored) != plain {
		t.Errorf("colors must not change the text:\n%q\n%q", stripANSI(colored), plain)
	}
	// NO_COLOR and --no-color turn it off even on a terminal.
	h.env["NO_COLOR"] = "1"
	if out, _, _ := h.run("status"); out != plain {
		t.Error("NO_COLOR must disable color")
	}
	delete(h.env, "NO_COLOR")
	if out, _, _ := h.run("status", "--no-color"); out != plain {
		t.Error("--no-color must disable color")
	}
}

func stripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			for i < len(s) && s[i] != 'm' {
				i++
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func TestStatusRejectsArguments(t *testing.T) {
	h := newHarness(t)
	h.project()
	if _, errOut, code := h.run("status", "vendor/d"); code == 0 || !strings.Contains(errOut, "unknown command") && !strings.Contains(errOut, "accepts 0 arg") {
		t.Errorf("exit %d: %s", code, errOut)
	}
}

func TestStatusDoesNotChangeAnything(t *testing.T) {
	h := newHarness(t)
	proj, _, _ := drifted(t, h)
	before := snapshot(t, proj)
	h.run("status")
	h.run("status", "--exit-code")
	if after := snapshot(t, proj); after != before {
		t.Errorf("status modified the project:\n%s\n---\n%s", before, after)
	}
}

// snapshot lists every file under dir (except .git) with its content.
func snapshot(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	files := tree(t, dir)
	keys := make([]string, 0, len(files))
	for k := range files {
		if !strings.HasPrefix(k, ".git/") {
			keys = append(keys, k)
		}
	}
	sortStrings(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, "%s=%q\n", k, files[k])
	}
	return b.String()
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func TestDescribeSaysWhichKindOfConflict(t *testing.T) {
	for name, tc := range map[string]struct {
		f    lock.FileStatus
		want string
	}{
		"both edited":                        {lock.FileStatus{State: lock.Conflict, Lock: "a", Local: "b", Upstream: "c"}, "conflict"},
		"edited locally, removed upstream":   {lock.FileStatus{State: lock.Conflict, Lock: "a", Local: "b"}, "conflict (edited locally, removed upstream)"},
		"deleted locally, changed upstream":  {lock.FileStatus{State: lock.Conflict, Lock: "a", Upstream: "c"}, "conflict (deleted locally, changed upstream)"},
		"new upstream, different local file": {lock.FileStatus{State: lock.Conflict, Local: "b", Upstream: "c"}, "conflict (new upstream file, but a different local file is in the way)"},
		"not a conflict":                     {lock.FileStatus{State: lock.UpstreamChanged, Lock: "a", Local: "a", Upstream: "c"}, "upstream changed"},
	} {
		if got := describe(tc.f); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	for s, want := range map[lock.State]string{lock.UpstreamChanged: "M", lock.LocallyModified: "L", lock.DeletedLocally: "L", lock.Conflict: "C", lock.AddedUpstream: "+", lock.RemovedUpstream: "-", lock.UpToDate: " "} {
		if got, _ := stateLetter(s); got != want {
			t.Errorf("stateLetter(%v) = %q, want %q", s, got, want)
		}
	}
}
