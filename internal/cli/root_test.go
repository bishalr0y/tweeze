package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bishalr0y/tweeze/internal/humanize"
)

func TestVersion(t *testing.T) {
	out, errOut, code := newHarness(t).run("version")
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, errOut)
	}
	if want := "tweeze dev (commit none, built unknown)"; strings.TrimSpace(out) != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
	if errOut != "" {
		t.Errorf("stderr should be empty, got %q", errOut)
	}
}

func TestHelpListsGlobalFlagsAndCommands(t *testing.T) {
	out, _, code := newHarness(t).run("--help")
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	for _, want := range []string{"--token", "--verbose", "-v", "--no-color", "--jobs", "-j", "version", "get", "auth"} {
		if !strings.Contains(out, want) {
			t.Errorf("help output missing %q:\n%s", want, out)
		}
	}
}

func TestBareCommandPrintsHelp(t *testing.T) {
	out, _, code := newHarness(t).run()
	if code != 0 || !strings.Contains(out, "Usage:") {
		t.Errorf("code = %d, out = %q", code, out)
	}
}

func TestUnknownCommandErrorsOnStderr(t *testing.T) {
	out, errOut, code := newHarness(t).run("nope")
	if code == 0 {
		t.Fatal("expected non-zero exit")
	}
	if out != "" {
		t.Errorf("stdout should be empty, got %q", out)
	}
	if !strings.Contains(errOut, "nope") {
		t.Errorf("stderr = %q", errOut)
	}
}

func TestJobsDefault(t *testing.T) {
	root := NewRootCmd(Env{Out: &strings.Builder{}, Err: &strings.Builder{}})
	f := root.PersistentFlags().Lookup("jobs")
	if f == nil || f.DefValue != "8" {
		t.Fatalf("jobs flag = %+v", f)
	}
}

func TestDefaultEnvAndRealTerminalDetection(t *testing.T) {
	env := DefaultEnv(&strings.Builder{}, &strings.Builder{})
	if env.IsTerminal(&strings.Builder{}) {
		t.Error("a strings.Builder is not a terminal")
	}
	t.Setenv("TWEEZE_API_URL", "http://127.0.0.1:1")
	t.Setenv("TWEEZE_RAW_URL", "http://127.0.0.1:2")
	c := env.NewClient(ClientConfig{Token: "t"})
	if c.BaseURL() != "http://127.0.0.1:1" || c.RawURL() != "http://127.0.0.1:2" || !c.Authenticated() {
		t.Errorf("client = %q %q auth=%v", c.BaseURL(), c.RawURL(), c.Authenticated())
	}
}

func TestFormatHelpers(t *testing.T) {
	for n, want := range map[int64]string{0: "0 B", 600: "600 B", 1024: "1 KB", 1536: "1.5 KB", 182 * 1024: "182 KB", 1024 * 1024: "1 MB", 1_300_000: "1.2 MB", 5 << 30: "5 GB"} {
		if got := humanize.Size(n); got != want {
			t.Errorf("humanize.Size(%d) = %q, want %q", n, got, want)
		}
	}
	if plural(1, "file") != "1 file" || plural(0, "file") != "0 files" || plural(14, "file") != "14 files" {
		t.Error("plural")
	}
	sep := string(filepath.Separator)
	abs := filepath.Join(os.TempDir(), "x") // absolute on every OS
	for in, want := range map[string]string{
		"x":              "." + sep + "x",
		"." + sep + "x":  "." + sep + "x",
		".." + sep + "x": ".." + sep + "x",
		abs:              abs,
	} {
		if got := displayDest(in); got != want {
			t.Errorf("displayDest(%q) = %q, want %q", in, got, want)
		}
	}
	if short("abcdef1234") != "abcdef1" || short("abc") != "abc" {
		t.Error("short")
	}
}

func TestFormatDuration(t *testing.T) {
	for in, want := range map[time.Duration]string{
		0: "0ms", 340 * time.Millisecond: "340ms", time.Second: "1.0s", 1234 * time.Millisecond: "1.2s", 90 * time.Second: "90.0s",
	} {
		if got := formatDuration(in); got != want {
			t.Errorf("formatDuration(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestExecuteUsesTheRealEnvironment(t *testing.T) {
	var out, errOut strings.Builder
	if code := Execute([]string{"version"}, &out, &errOut); code != 0 || !strings.HasPrefix(out.String(), "tweeze ") {
		t.Errorf("code %d, out %q, err %q", code, out.String(), errOut.String())
	}
}
