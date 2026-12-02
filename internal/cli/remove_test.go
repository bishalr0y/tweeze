package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bishalr0y/tweeze/internal/lock"
)

// trackedProject adds o/r/d at vendor/d, plus a directory that holds only
// tracked files (d/x/y.txt), and returns the project directory.
func trackedProject(t *testing.T, h *harness) string {
	t.Helper()
	h.repo.Commit("main", map[string]string{"d/x/y.txt": "Y"})
	proj := h.project()
	if _, errOut, code := h.run("add", "o/r/d", "-o", "vendor/d"); code != 0 {
		t.Fatalf("setup add: %s", errOut)
	}
	return proj
}

func TestRemoveDeletesOnlyTrackedFilesAndEmptyFolders(t *testing.T) {
	h := newHarness(t)
	proj := trackedProject(t, h)
	dest := filepath.Join(proj, "vendor", "d")
	write(t, filepath.Join(dest, "notes.txt"), "my own file")      // untracked, same folder
	write(t, filepath.Join(dest, "sub", "extra.txt"), "also mine") // untracked, inside a tracked folder

	out, errOut, code := h.run("remove", "vendor/d")

	if code != 0 || errOut != "" {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if !strings.Contains(out, "✓ removed vendor/d (deleted 4 files)") || !strings.Contains(out, "still contains files tweeze did not download") {
		t.Errorf("stdout = %q", out)
	}
	if got := tree(t, dest); len(got) != 2 || got["notes.txt"] != "my own file" || got["sub/extra.txt"] != "also mine" {
		t.Errorf("only the untracked files may remain, got %v", got)
	}
	if exists(filepath.Join(dest, "x")) {
		t.Error("a folder that became empty must be removed")
	}
	if len(loadLock(t, proj).Entries) != 0 {
		t.Error("the entry must be gone")
	}
}

func TestRemoveDeletesTheWholeFolderWhenNothingElseIsInIt(t *testing.T) {
	h := newHarness(t)
	proj := trackedProject(t, h)
	out, _, code := h.run("remove", "vendor/d")
	if code != 0 || strings.Contains(out, "still contains") {
		t.Fatalf("exit %d: %q", code, out)
	}
	if exists(filepath.Join(proj, "vendor", "d")) {
		t.Error("the destination folder should be gone")
	}
	if !exists(filepath.Join(proj, "vendor")) {
		t.Error("only folders inside the destination may be removed; its parent stays")
	}
}

func TestRemoveKeepFiles(t *testing.T) {
	h := newHarness(t)
	proj := trackedProject(t, h)
	write(t, filepath.Join(proj, "vendor", "d", "a.txt"), "edited too") // --keep-files does not care
	out, _, code := h.run("remove", "vendor/d", "--keep-files")
	if code != 0 || !strings.Contains(out, "stopped tracking vendor/d (files kept)") {
		t.Fatalf("exit %d: %q", code, out)
	}
	if got := tree(t, filepath.Join(proj, "vendor", "d")); len(got) != 4 || got["a.txt"] != "edited too" {
		t.Errorf("every file must stay: %v", got)
	}
	if len(loadLock(t, proj).Entries) != 0 {
		t.Error("the entry must be gone")
	}
}

func TestRemoveRefusesToDeleteEditedFilesWithoutForce(t *testing.T) {
	h := newHarness(t)
	proj := trackedProject(t, h)
	dest := filepath.Join(proj, "vendor", "d")
	write(t, filepath.Join(dest, "a.txt"), "my important edit")
	write(t, filepath.Join(dest, "sub", "c.txt"), "another edit")
	before := fileBytes(t, filepath.Join(proj, lock.FileName))

	out, errOut, code := h.run("remove", "vendor/d")

	if code == 0 || out != "" {
		t.Fatalf("exit %d, stdout %q", code, out)
	}
	for _, w := range []string{"local changes in 2 tracked files", "a.txt, sub/c.txt", "--force", "--keep-files"} {
		if !strings.Contains(errOut, w) {
			t.Errorf("stderr missing %q: %q", w, errOut)
		}
	}
	if got := tree(t, dest); len(got) != 4 || got["a.txt"] != "my important edit" {
		t.Errorf("nothing may be deleted: %v", got)
	}
	if fileBytes(t, filepath.Join(proj, lock.FileName)) != before {
		t.Error("the lockfile must not change")
	}

	if out, errOut, code := h.run("remove", "vendor/d", "--force"); code != 0 || !strings.Contains(out, "deleted 4 files") {
		t.Fatalf("--force: exit %d, %q %q", code, out, errOut)
	}
	if exists(dest) {
		t.Error("--force should delete everything tracked, edits included")
	}
}

func TestRemoveToleratesFilesAlreadyDeleted(t *testing.T) {
	h := newHarness(t)
	proj := trackedProject(t, h)
	if err := os.Remove(filepath.Join(proj, "vendor", "d", "a.txt")); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := h.run("remove", "vendor/d")
	if code != 0 || !strings.Contains(out, "deleted 3 files") {
		t.Fatalf("exit %d: %q %q", code, out, errOut)
	}
}

func TestRemoveSingleFileEntryLeavesItsFolder(t *testing.T) {
	h := newHarness(t)
	proj := h.project()
	if _, errOut, code := h.run("add", "o/r/d/a.txt", "-o", ".github/workflows/a.txt"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	write(t, filepath.Join(proj, ".github", "CODEOWNERS"), "* @me")
	out, _, code := h.run("remove", ".github/workflows/a.txt")
	if code != 0 || !strings.Contains(out, "deleted 1 file)") || strings.Contains(out, "still contains") {
		t.Fatalf("exit %d: %q", code, out)
	}
	if exists(filepath.Join(proj, ".github", "workflows", "a.txt")) {
		t.Error("the file should be deleted")
	}
	if !exists(filepath.Join(proj, ".github", "workflows")) || !exists(filepath.Join(proj, ".github", "CODEOWNERS")) {
		t.Error("a file entry must not remove folders: they may be shared with other things")
	}
}

func TestRemoveErrors(t *testing.T) {
	h := newHarness(t)
	proj := trackedProject(t, h)
	if _, errOut, code := h.run("add", "o/r/d/a.txt", "-o", "other.txt"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	before := fileBytes(t, filepath.Join(proj, lock.FileName))

	tests := []struct {
		name string
		args []string
		want []string
	}{
		{"not tracked", []string{"remove", "nope"}, []string{"nope is not tracked", "tracked: other.txt, vendor/d"}},
		{"inside a tracked entry", []string{"remove", "vendor/d/a.txt"}, []string{"part of the tracked entry vendor/d"}},
		{"outside the project", []string{"remove", filepath.Join(filepath.Dir(proj), "elsewhere")}, []string{"not inside the project"}},
		{"no argument", []string{"remove"}, []string{"accepts 1 arg"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, errOut, code := h.run(tt.args...)
			if code == 0 || out != "" {
				t.Fatalf("exit %d, stdout %q", code, out)
			}
			for _, w := range tt.want {
				if !strings.Contains(errOut, w) {
					t.Errorf("stderr missing %q: %q", w, errOut)
				}
			}
		})
	}
	if fileBytes(t, filepath.Join(proj, lock.FileName)) != before || len(tree(t, filepath.Join(proj, "vendor", "d"))) != 4 {
		t.Error("failed removals must change nothing")
	}
}

func TestRemoveWithoutALockfile(t *testing.T) {
	h := newHarness(t)
	h.cd(t.TempDir())
	_, errOut, code := h.run("remove", "anything")
	if code == 0 || !strings.Contains(errOut, "no tweeze.lock found") || !strings.Contains(errOut, "nothing is tracked") {
		t.Errorf("exit %d: %s", code, errOut)
	}
}

func TestRemoveNothingTrackedYet(t *testing.T) {
	h := newHarness(t)
	proj := h.project()
	if err := (lock.New()).Save(filepath.Join(proj, lock.FileName)); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := h.run("remove", "x"); code == 0 || !strings.Contains(errOut, "(nothing is tracked)") {
		t.Errorf("exit %d: %s", code, errOut)
	}
}

func TestRemoveArgumentForms(t *testing.T) {
	for name, tc := range map[string]struct {
		cwd  func(proj string) string
		arg  func(proj string) string
		want string
	}{
		"relative":               {func(p string) string { return p }, func(string) string { return "vendor/d" }, ""},
		"trailing slash":         {func(p string) string { return p }, func(string) string { return "vendor/d/" }, ""},
		"dot slash":              {func(p string) string { return p }, func(string) string { return "./vendor/d" }, ""},
		"absolute":               {func(p string) string { return p }, func(p string) string { return filepath.Join(p, "vendor", "d") }, ""},
		"from a subdirectory":    {func(p string) string { return filepath.Join(p, "vendor") }, func(string) string { return "d" }, ""},
		"from another directory": {func(p string) string { return filepath.Join(p, "docs") }, func(string) string { return "../vendor/d" }, ""},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			proj := trackedProject(t, h)
			if err := os.MkdirAll(filepath.Join(proj, "docs"), 0o755); err != nil {
				t.Fatal(err)
			}
			h.cd(tc.cwd(proj))
			if out, errOut, code := h.run("remove", tc.arg(proj)); code != 0 {
				t.Fatalf("exit %d: %q %q", code, out, errOut)
			}
			if exists(filepath.Join(proj, "vendor", "d")) || len(loadLock(t, proj).Entries) != 0 {
				t.Error("not removed")
			}
		})
	}
}

func TestRemoveLastEntryLeavesAnEmptyValidLockfile(t *testing.T) {
	h := newHarness(t)
	proj := trackedProject(t, h)
	if _, _, code := h.run("remove", "vendor/d"); code != 0 {
		t.Fatal("remove failed")
	}
	f, err := lock.Load(filepath.Join(proj, lock.FileName))
	if err != nil || len(f.Entries) != 0 {
		t.Errorf("lockfile = %+v, %v", f, err)
	}
	// And the destination can be added again.
	if _, errOut, code := h.run("add", "o/r/d", "-o", "vendor/d"); code != 0 {
		t.Fatalf("re-add: %s", errOut)
	}
}

func TestAddThenRemoveRoundTripLeavesNothingBehind(t *testing.T) {
	h := newHarness(t)
	proj := h.project()
	for _, args := range [][]string{{"add", "o/r/d", "-o", "a/b/c"}, {"remove", "a/b/c"}} {
		if _, errOut, code := h.run(args...); code != 0 {
			t.Fatalf("%v: %s", args, errOut)
		}
	}
	if exists(filepath.Join(proj, "a", "b", "c")) {
		t.Error("the destination should be gone")
	}
	if len(loadLock(t, proj).Entries) != 0 {
		t.Error("entry left")
	}
}
