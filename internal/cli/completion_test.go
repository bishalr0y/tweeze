package cli

import (
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/bishalr0y/tweeze/internal/lock"
)

// complete runs cobra's hidden completion command, the one the shell scripts
// call, and returns the candidates with their hints and the directive.
func (h *harness) complete(args ...string) (cands []string, directive string) {
	h.t.Helper()
	out, errOut, code := h.run(append([]string{cobra.ShellCompRequestCmd}, args...)...)
	if code != 0 {
		h.t.Fatalf("completion failed (%d): %s%s", code, out, errOut)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	last := lines[len(lines)-1]
	if !strings.HasPrefix(last, ":") {
		h.t.Fatalf("no directive in %q", out)
	}
	cands = append(cands, lines[:len(lines)-1]...)
	return cands, last
}

// native writes slash-separated paths the way the platform does.
func native(s string) string { return filepath.FromSlash(s) }

const noFile = ":4" // ShellCompDirectiveNoFileComp

// values drops the hints.
func values(cands []string) []string {
	out := make([]string, len(cands))
	for i, c := range cands {
		out[i], _, _ = strings.Cut(c, "\t")
	}
	return out
}

// completionProject is a project with two tracked downloads, made with the CLI.
func completionProject(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.project()
	for _, args := range [][]string{
		{"add", "o/r/d", "-o", "templates/d"},
		{"add", "o/r/d/sub", "-o", "docs/sub"},
		{"add", "o/r/d/a.txt", "-o", "a.txt"},
	} {
		if _, errOut, code := h.run(args...); code != 0 {
			t.Fatalf("%v: %s", args, errOut)
		}
	}
	return h
}

func TestCompleteTrackedDestsFromALockfile(t *testing.T) {
	h := completionProject(t)
	for _, cmd := range []string{"update", "diff", "remove"} {
		cands, dir := h.complete(cmd, "")
		if got := values(cands); strings.Join(got, " ") != native("a.txt docs/sub templates/d") {
			t.Errorf("%s: candidates = %v", cmd, got)
		}
		if dir != noFile {
			t.Errorf("%s: directive = %s, want NoFileComp (%s)", cmd, dir, noFile)
		}
	}
	// Each carries a hint saying where it comes from.
	cands, _ := h.complete("remove", "")
	want := []string{"a.txt\to/r/d/a.txt@main", native("docs/sub") + "\to/r/d/sub@main", native("templates/d") + "\to/r/d@main"}
	if strings.Join(cands, "|") != strings.Join(want, "|") {
		t.Errorf("hints:\n got  %q\n want %q", cands, want)
	}
}

func TestCompleteTrackedDestsFiltersByWhatIsTyped(t *testing.T) {
	h := completionProject(t)
	if got, _ := h.complete("remove", "te"); strings.Join(values(got), " ") != native("templates/d") {
		t.Errorf("te -> %v", got)
	}
	if got, _ := h.complete("remove", "TEMP"); strings.Join(values(got), " ") != native("templates/d") {
		t.Errorf("case-insensitive: %v", got)
	}
	if got, _ := h.complete("remove", "zzz"); len(got) != 0 {
		t.Errorf("zzz -> %v", got)
	}
}

func TestCompleteTrackedDestsAreRelativeToTheWorkingDirectory(t *testing.T) {
	h := completionProject(t)
	root := h.cwd
	h.cd(filepath.Join(root, "docs"))
	got, _ := h.complete("update", "")
	want := []string{native("../a.txt"), "sub", native("../templates/d")}
	sort.Strings(want)
	if strings.Join(values(got), " ") != strings.Join(want, " ") {
		t.Errorf("from docs/: %v, want %v", values(got), want)
	}
	// And what is offered is accepted: it works as the argument.
	if _, errOut, code := h.run("diff", "sub"); code != 0 {
		t.Errorf("diff sub: %s", errOut)
	}
}

func TestCompleteUpdateDoesNotOfferWhatIsAlreadyOnTheCommandLine(t *testing.T) {
	h := completionProject(t)
	got, _ := h.complete("update", "templates/d", "")
	if strings.Join(values(got), " ") != native("a.txt docs/sub") {
		t.Errorf("got %v", got)
	}
	got, _ = h.complete("update", "./templates/d", "a.txt", "")
	if strings.Join(values(got), " ") != native("docs/sub") {
		t.Errorf("a path written differently is still the same destination: %v", got)
	}
}

func TestCompleteDiffAndRemoveTakeOneDestination(t *testing.T) {
	h := completionProject(t)
	for _, cmd := range []string{"diff", "remove"} {
		got, dir := h.complete(cmd, "templates/d", "")
		if len(got) != 0 || dir != noFile {
			t.Errorf("%s offers a second argument: %v %s", cmd, got, dir)
		}
	}
}

func TestCompleteTrackedDestsWithoutALockfile(t *testing.T) {
	h := newHarness(t)
	h.project()
	for _, cmd := range []string{"update", "diff", "remove"} {
		got, dir := h.complete(cmd, "")
		if len(got) != 0 || dir != noFile {
			t.Errorf("%s: %v %s", cmd, got, dir)
		}
	}
}

func TestCompleteTrackedDestsWithABrokenLockfile(t *testing.T) {
	h := newHarness(t)
	dir := h.project()
	write(t, filepath.Join(dir, lock.FileName), "this is [not toml")
	got, d := h.complete("remove", "")
	if len(got) != 0 || d != noFile {
		t.Errorf("a broken lockfile must complete nothing, quietly: %v %s", got, d)
	}
}

func TestCompleteRecentRepos(t *testing.T) {
	h := newHarness(t)
	h.recent = []string{"vercel/next.js", "o/r", "Vercel/Turbo", "golang/go"}
	for _, cmd := range []string{"get", "add", "browse"} {
		got, dir := h.complete(cmd, "")
		if strings.Join(got, " ") != "vercel/next.js o/r Vercel/Turbo golang/go" || dir != noFile {
			t.Errorf("%s: %v %s", cmd, got, dir)
		}
		if got, _ := h.complete(cmd, "vercel/"); strings.Join(got, " ") != "vercel/next.js Vercel/Turbo" {
			t.Errorf("%s vercel/ -> %v", cmd, got)
		}
		if got, _ := h.complete(cmd, "o/r", ""); len(got) != 0 {
			t.Errorf("%s offers a second source: %v", cmd, got)
		}
	}
}

func TestCompleteRecentReposWithNoneRemembered(t *testing.T) {
	h := newHarness(t)
	if got, dir := h.complete("get", ""); len(got) != 0 || dir != noFile {
		t.Errorf("%v %s", got, dir)
	}
	h.recent = nil
	if got, _ := h.complete("browse", "x"); len(got) != 0 {
		t.Errorf("%v", got)
	}
}

func TestCompletionNeverUsesTheNetwork(t *testing.T) {
	h := completionProject(t)
	h.recent = []string{"o/r"}
	h.srv.ResetRequests()
	for _, args := range [][]string{{"get", ""}, {"add", "o"}, {"browse", ""}, {"remove", ""}, {"update", ""}, {"diff", ""}, {""}, {"status", "--"}} {
		h.complete(args...)
	}
	if n := len(h.srv.Requests()); n != 0 {
		t.Errorf("completion made %d requests", n)
	}
}

// The commands are never listed in the completion code: whatever the root
// command has is offered, so a command added later appears by itself.
func TestEveryCommandIsCompleted(t *testing.T) {
	h := newHarness(t)
	got, _ := h.complete("")
	offered := map[string]bool{}
	for _, v := range values(got) {
		offered[v] = true
	}
	root := NewRootCmd(Env{Out: new(strings.Builder), Err: new(strings.Builder)})
	n := 0
	for _, c := range root.Commands() {
		if c.Hidden || !c.IsAvailableCommand() {
			continue
		}
		n++
		if !offered[c.Name()] {
			t.Errorf("%q is not offered; offered: %v", c.Name(), values(got))
		}
	}
	for _, name := range []string{"get", "add", "browse", "remove", "status", "diff", "update", "auth", "version", "completion"} {
		if !offered[name] {
			t.Errorf("%q is not offered", name)
		}
	}
	if n < 9 {
		t.Errorf("only %d commands found", n)
	}
}

func TestFlagsAreCompleted(t *testing.T) {
	h := newHarness(t)
	got, _ := h.complete("get", "--")
	v := strings.Join(values(got), " ")
	for _, f := range []string{"--output", "--force", "--token", "--no-color", "--jobs", "--verbose"} {
		if !strings.Contains(v, f) {
			t.Errorf("%s missing from %v", f, got)
		}
	}
}

func TestCompletionScriptsForEveryShell(t *testing.T) {
	h := newHarness(t)
	for _, c := range []struct{ shell, marker string }{
		{"bash", "_tweeze"},
		{"zsh", "#compdef tweeze"},
		{"fish", "complete -c tweeze"},
		{"powershell", "Register-ArgumentCompleter"},
	} {
		out, errOut, code := h.run("completion", c.shell)
		if code != 0 {
			t.Fatalf("%s: %s", c.shell, errOut)
		}
		if !strings.Contains(out, c.marker) {
			t.Errorf("%s: script does not contain %q", c.shell, c.marker)
		}
		if len(out) < 1000 {
			t.Errorf("%s: suspiciously short (%d bytes)", c.shell, len(out))
		}
	}
	if out, _, _ := h.run("completion", "tcsh"); strings.Contains(out, "compdef") || strings.Contains(out, "complete -c") {
		t.Error("an unknown shell must not print a script")
	}
}
