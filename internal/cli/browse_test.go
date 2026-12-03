package cli

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bishalr0y/tweeze/internal/tui"
)

func TestBrowseOpensTheTUIWithTheSource(t *testing.T) {
	h := newHarness(t)
	h.interactive = true
	for _, src := range []string{"o/r", "o/r@main", "o/r/d", "https://github.com/o/r/tree/main/d"} {
		h.tuiRuns = nil
		out, errOut, code := h.run("browse", src)
		if code != 0 || out != "" || errOut != "" {
			t.Fatalf("%s: exit %d, stdout %q, stderr %q", src, code, out, errOut)
		}
		if len(h.tuiRuns) != 1 || h.tuiRuns[0].Initial != src {
			t.Errorf("%s: TUI runs = %+v", src, h.tuiRuns)
		}
	}
}

func TestBareTweezeInATerminalOpensThePrompt(t *testing.T) {
	h := newHarness(t)
	h.interactive = true
	out, errOut, code := h.run()
	if code != 0 || out != "" || errOut != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if len(h.tuiRuns) != 1 || h.tuiRuns[0].Initial != "" {
		t.Errorf("TUI runs = %+v; the prompt opens with no initial source", h.tuiRuns)
	}
}

func TestBareTweezeOutsideATerminalPrintsHelp(t *testing.T) {
	h := newHarness(t) // not interactive: a pipe or CI
	out, errOut, code := h.run()
	if code != 0 || !strings.Contains(out, "Usage:") || !strings.Contains(out, "browse") || errOut != "" {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if len(h.tuiRuns) != 0 {
		t.Error("the TUI must not start without a terminal")
	}
}

func TestBrowseRefusesWithoutATerminal(t *testing.T) {
	h := newHarness(t)
	out, errOut, code := h.run("browse", "o/r")
	if code == 0 || out != "" || !strings.Contains(errOut, "interactive terminal") || !strings.Contains(errOut, "tweeze get") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if len(h.tuiRuns) != 0 {
		t.Error("the TUI must not start")
	}
}

func TestBrowseNeedsExactlyOneArgument(t *testing.T) {
	h := newHarness(t)
	h.interactive = true
	for _, args := range [][]string{{"browse"}, {"browse", "a/b", "c/d"}} {
		if _, errOut, code := h.run(args...); code == 0 || !strings.Contains(errOut, "accepts 1 arg") {
			t.Errorf("%v: exit %d: %s", args, code, errOut)
		}
	}
	if len(h.tuiRuns) != 0 {
		t.Error("no TUI")
	}
}

func TestTUIGetsTheClientColorAndRecentStore(t *testing.T) {
	h := newHarness(t)
	h.interactive = true
	cfg := t.TempDir()
	h.env["TWEEZE_CONFIG_DIR"] = cfg
	t.Setenv("TWEEZE_CONFIG_DIR", cfg)

	h.run("browse", "o/r", "--token", "tok")
	o := h.tuiRuns[0]
	if !o.Color || o.Backend == nil || !o.Backend.Authenticated() {
		t.Errorf("color %v, backend %v", o.Color, o.Backend)
	}
	rf, ok := o.Recent.(*tui.RecentFile)
	if !ok {
		t.Fatalf("recent store = %T", o.Recent)
	}
	if err := rf.Add("a/b"); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(cfg, "recent.json")); !strings.Contains(got, "a/b") {
		t.Errorf("recent.json = %s (the store must live in the config dir)", got)
	}

	// Without a token the backend is unauthenticated (the UI shows its banner).
	h.tuiRuns = nil
	h.run("browse", "o/r")
	if h.tuiRuns[0].Backend.Authenticated() {
		t.Error("no token: unauthenticated")
	}
	// --no-color and NO_COLOR turn colors off.
	h.tuiRuns = nil
	h.run("browse", "o/r", "--no-color")
	h.env["NO_COLOR"] = "1"
	h.run("browse", "o/r")
	if len(h.tuiRuns) != 2 || h.tuiRuns[0].Color || h.tuiRuns[1].Color {
		t.Errorf("runs = %+v", h.tuiRuns)
	}
}

func TestTUIErrorsAreReportedOnStderr(t *testing.T) {
	h := newHarness(t)
	h.interactive = true
	h.tuiErr = errors.New("terminal exploded")
	out, errOut, code := h.run("browse", "o/r")
	if code == 0 || out != "" || !strings.Contains(errOut, "error: terminal exploded") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestHelpMentionsBrowse(t *testing.T) {
	out, _, _ := newHarness(t).run("browse", "--help")
	for _, want := range []string{"interactive terminal", "tweeze browse vercel/next.js", "recently"} {
		if !strings.Contains(out, want) {
			t.Errorf("browse --help is missing %q:\n%s", want, out)
		}
	}
}
