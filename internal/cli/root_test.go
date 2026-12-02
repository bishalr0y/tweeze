package cli

import (
	"bytes"
	"strings"
	"testing"
)

func run(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = Execute(args, &out, &errOut)
	return out.String(), errOut.String(), code
}

func TestVersion(t *testing.T) {
	out, errOut, code := run(t, "version")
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

func TestHelpListsGlobalFlags(t *testing.T) {
	out, _, code := run(t, "--help")
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	for _, want := range []string{"--token", "--verbose", "-v", "--no-color", "--jobs", "-j", "version"} {
		if !strings.Contains(out, want) {
			t.Errorf("help output missing %q:\n%s", want, out)
		}
	}
}

func TestBareCommandPrintsHelp(t *testing.T) {
	out, _, code := run(t)
	if code != 0 || !strings.Contains(out, "Usage:") {
		t.Errorf("code = %d, out = %q", code, out)
	}
}

func TestUnknownCommandErrorsOnStderr(t *testing.T) {
	out, errOut, code := run(t, "nope")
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
	root := NewRootCmd(&bytes.Buffer{}, &bytes.Buffer{})
	f := root.PersistentFlags().Lookup("jobs")
	if f == nil || f.DefValue != "8" {
		t.Fatalf("jobs flag = %+v", f)
	}
}
