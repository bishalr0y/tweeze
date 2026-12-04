package cli

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// Every command has help that says what it does and shows how to use it. The
// walk is over the command tree, so a command added later is held to it too.
// The completion commands are cobra's own and carry their instructions in the
// long description.
func TestEveryCommandHasHelpWithExamples(t *testing.T) {
	root := NewRootCmd(Env{Out: new(strings.Builder), Err: new(strings.Builder)})
	var check func(c *cobra.Command)
	n := 0
	check = func(c *cobra.Command) {
		for _, sub := range c.Commands() {
			if sub.Hidden || sub.Name() == "help" || sub.Name() == "completion" {
				continue
			}
			n++
			path := sub.CommandPath()
			if sub.Short == "" {
				t.Errorf("%s has no short description", path)
			}
			if sub.Example == "" {
				t.Errorf("%s has no Examples section in its --help", path)
			}
			for _, line := range strings.Split(sub.Example, "\n") {
				if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "tweeze ") {
					t.Errorf("%s: example %q should start with \"tweeze\"", path, line)
				}
			}
			check(sub)
		}
	}
	check(root)
	if n < 10 {
		t.Errorf("only %d commands checked", n)
	}
}

// Errors say what to do next.
func TestErrorsSayWhatToDoNext(t *testing.T) {
	h := newHarness(t)
	h.project()

	h.env["GITHUB_TOKEN"] = "tok"
	_, errOut, code := h.run("get", "nobody/nothing")
	if code == 0 || !strings.Contains(errOut, "repository nobody/nothing not found") || !strings.Contains(errOut, "misspelled") ||
		!strings.Contains(errOut, "tweeze auth status") {
		t.Errorf("missing repository (with a token): exit %d, %q", code, errOut)
	}
	if strings.Contains(errOut, "http://") || strings.Contains(errOut, "https://") {
		t.Errorf("the message should name the repository, not an API URL: %q", errOut)
	}

	h.env["GITHUB_TOKEN"] = "" // no token: the fix is to authenticate
	_, errOut, _ = h.run("get", "nobody/nothing")
	if !strings.Contains(errOut, "repository nobody/nothing not found") || !strings.Contains(errOut, `run "gh auth login" or set GITHUB_TOKEN`) {
		t.Errorf("missing repository (no token): %q", errOut)
	}

	_, errOut, _ = h.run("status")
	if !strings.Contains(errOut, `start with "tweeze add"`) {
		t.Errorf("status without a lockfile: %q", errOut)
	}
	_, errOut, _ = h.run("add", "o/r/d", "-o", t.TempDir())
	if !strings.Contains(errOut, "must be inside") || !strings.Contains(errOut, "choose a destination inside it") {
		t.Errorf("add outside the project: %q", errOut)
	}
}
