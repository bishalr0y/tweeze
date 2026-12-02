package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/bishalr0y/tweeze/internal/github/githubtest"
	"github.com/bishalr0y/tweeze/internal/lock"
)

func TestDiffShowsLocalVersusUpstream(t *testing.T) {
	h := newHarness(t)
	s := h.srv.AddRepo("o", "s")
	s.Commit("main", map[string]string{"f/up": "line1\nline2\nline3\n", "f/rm": "gone\n", "f/img": "\x00bin v1", "f/same": "same\n"})
	proj := h.project()
	if _, errOut, code := h.run("add", "o/s/f", "-o", "v/f"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	c2 := s.Apply("main",
		githubtest.File("f/up", "line1\nline2 changed\nline3\n"),
		githubtest.Remove("f/rm"),
		githubtest.File("f/new", "n1\nn2\n"),
		githubtest.File("f/img", "\x00bin v2"),
	)
	before := snapshot(t, proj)

	out, errOut, code := h.run("diff")

	want := `Binary files a/v/f/img (local) and b/v/f/img (upstream ` + c2[:7] + `) differ
--- a/v/f/new (local)
+++ b/v/f/new (upstream ` + c2[:7] + `)
@@ -0,0 +1,2 @@
+n1
+n2
--- a/v/f/rm (local)
+++ b/v/f/rm (upstream ` + c2[:7] + `)
@@ -1 +0,0 @@
-gone
--- a/v/f/up (local)
+++ b/v/f/up (upstream ` + c2[:7] + `)
@@ -1,3 +1,3 @@
 line1
-line2
+line2 changed
 line3
`
	if code != 0 || out != want {
		t.Errorf("exit %d\nstdout:\n%s\nwant:\n%s", code, out, want)
	}
	if errOut != "" {
		t.Errorf("stderr = %q", errOut)
	}
	if snapshot(t, proj) != before {
		t.Error("diff must not change anything")
	}
}

func TestDiffLimitedToOneEntry(t *testing.T) {
	h := newHarness(t)
	drifted(t, h)

	all, _, _ := h.run("diff")
	one, _, code := h.run("diff", "vendor/d")
	cfg, _, _ := h.run("diff", ".github/ci.yml")

	if code != 0 || one != all {
		t.Errorf("vendor/d holds every change, so the output should be the same")
	}
	if cfg != "" {
		t.Errorf(".github/ci.yml is up to date, so there is nothing to show: %q", cfg)
	}
	for _, rel := range []string{"up", "loc", "conf", "delloc", "rmclean", "rmmod", "new"} {
		if !strings.Contains(one, "+++ b/vendor/d/"+rel+" (upstream ") {
			t.Errorf("no diff for %s", rel)
		}
	}
	if strings.Contains(one, "/same ") {
		t.Error("an up-to-date file must not appear")
	}
	// Conflict: both sides visible in one diff.
	if !strings.Contains(one, "-conf EDITED\n+conf v2\n") {
		t.Errorf("conflict diff missing:\n%s", one)
	}
}

func TestDiffSingleFileEntryUsesItsDest(t *testing.T) {
	h := newHarness(t)
	s := h.srv.AddRepo("o", "s")
	s.Commit("main", map[string]string{"cfg.yml": "v1\n"})
	h.project()
	if _, errOut, code := h.run("add", "o/s/cfg.yml", "-o", ".github/ci.yml"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	c2 := s.Commit("main", map[string]string{"cfg.yml": "v2\n"})
	out, _, code := h.run("diff", ".github/ci.yml")
	want := "--- a/.github/ci.yml (local)\n+++ b/.github/ci.yml (upstream " + c2[:7] + ")\n@@ -1 +1 @@\n-v1\n+v2\n"
	if code != 0 || out != want {
		t.Errorf("exit %d\n%s\nwant:\n%s", code, out, want)
	}
}

func TestDiffWithNothingToShow(t *testing.T) {
	h := newHarness(t)
	h.project()
	if _, errOut, code := h.run("add", "o/r/d", "-o", "vendor/d"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	if out, errOut, code := h.run("diff"); code != 0 || out != "" || errOut != "" {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestDiffErrors(t *testing.T) {
	h := newHarness(t)
	proj := h.project()
	if _, errOut, code := h.run("add", "o/r/d", "-o", "vendor/d"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"not tracked", []string{"diff", "nope"}, "nope is not tracked (tracked: vendor/d)"},
		{"inside an entry", []string{"diff", "vendor/d/a.txt"}, "part of the tracked entry vendor/d"},
		{"outside the project", []string{"diff", filepath.Join(filepath.Dir(proj), "x")}, "not inside the project"},
		{"two arguments", []string{"diff", "a", "b"}, "accepts at most 1 arg"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, errOut, code := h.run(tt.args...)
			if code == 0 || out != "" || !strings.Contains(errOut, tt.want) {
				t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
			}
		})
	}
	h.cd(t.TempDir())
	if _, errOut, code := h.run("diff"); code == 0 || !strings.Contains(errOut, "no tweeze.lock found") {
		t.Errorf("no lockfile: exit %d: %s", code, errOut)
	}
}

func TestDiffReportsABrokenEntryAndKeepsGoing(t *testing.T) {
	h := newHarness(t)
	proj := h.project()
	if _, errOut, code := h.run("add", "o/r/d", "-o", "good"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	write(t, filepath.Join(proj, "good", "a.txt"), "edited\n")
	lf, err := lock.Load(filepath.Join(proj, lock.FileName))
	if err != nil {
		t.Fatal(err)
	}
	broken := *lf.Find("good")
	broken.Source, broken.Dest = "o/deleted-repo", "aaa-broken" // sorts before "good"
	_ = lf.Upsert(broken)
	if err := lf.Save(filepath.Join(proj, lock.FileName)); err != nil {
		t.Fatal(err)
	}

	out, errOut, code := h.run("diff")

	if code != 1 || !strings.HasPrefix(errOut, "error: aaa-broken: not found") {
		t.Errorf("exit %d, stderr %q", code, errOut)
	}
	if !strings.Contains(out, "--- a/good/a.txt (local)") || !strings.Contains(out, "-edited\n+A\n") {
		t.Errorf("the healthy entry must still be diffed:\n%s", out)
	}
}

func TestDiffUpstreamContentIsVerified(t *testing.T) {
	h := newHarness(t)
	h.project()
	if _, errOut, code := h.run("add", "o/r/d", "-o", "v"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	h.repo.Commit("main", map[string]string{"d/a.txt": "changed upstream\n"})
	// A raw host that answers 200 with the wrong bytes is caught by the blob hash.
	h.srv.FailNext("a.txt", 200, 1)
	out, errOut, code := h.run("diff")
	if code != 1 || out != "" || !strings.Contains(errOut, "does not match its git hash") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestDiffColorsOnlyOnATerminal(t *testing.T) {
	h := newHarness(t)
	drifted(t, h)
	plain, _, _ := h.run("diff")

	h.ttyOut = true
	colored, _, _ := h.run("diff")
	for _, want := range []string{"\x1b[1m--- a/vendor/d/up (local)\x1b[0m", "\x1b[36m@@ -1 +1 @@\x1b[0m", "\x1b[31m-up v1\x1b[0m", "\x1b[32m+up v2\x1b[0m"} {
		if !strings.Contains(colored, want) {
			t.Errorf("missing %q in:\n%q", want, colored)
		}
	}
	if stripANSI(colored) != plain {
		t.Error("colors must not change the text")
	}
	h.ttyOut = false
	if out, _, _ := h.run("diff"); strings.Contains(out, "\x1b") {
		t.Error("no color when stdout is not a terminal")
	}
}

func TestDiffInterrupted(t *testing.T) {
	h := newHarness(t)
	drifted(t, h)
	ctx, cancel := contextCancelled()
	defer cancel()
	out, errOut, code := h.runCtx(ctx, "diff")
	if code == 0 || out != "" || !strings.Contains(errOut, "interrupted") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if _, errOut, code := h.runCtx(ctx, "status"); code == 0 || !strings.Contains(errOut, "interrupted") {
		t.Errorf("status: exit %d, stderr %q", code, errOut)
	}
}
