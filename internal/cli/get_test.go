package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bishalr0y/tweeze/internal/github/githubtest"
)

func TestGetDirectoryPlainOutput(t *testing.T) {
	h := newHarness(t)
	dest := filepath.Join(t.TempDir(), "out")

	out, errOut, code := h.run("get", "o/r/d", "-o", dest, "-j", "1")

	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errOut)
	}
	want := fmt.Sprintf(`→ o/r @ main (%s)  d
  3 files, 6 B → %s
  a.txt
  b.txt
  sub/c.txt
✓ 3 files downloaded in <t>
`, h.repo.Head("main")[:7], dest)
	if got := normalize(out); got != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", got, want)
	}
	if errOut != "" {
		t.Errorf("stderr should be empty, got %q", errOut)
	}
	if strings.ContainsAny(out, "\x1b\r█") {
		t.Errorf("plain output must have no color, bars or carriage returns: %q", out)
	}
	for p, c := range map[string]string{"a.txt": "A", "b.txt": "BB", "sub/c.txt": "CCC"} {
		if got := read(t, filepath.Join(dest, filepath.FromSlash(p))); got != c {
			t.Errorf("%s = %q", p, got)
		}
	}
}

func TestGetFile(t *testing.T) {
	h := newHarness(t)
	base := t.TempDir()
	existing := filepath.Join(base, "existing")
	if err := os.Mkdir(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ out, want string }{
		{filepath.Join(base, "renamed.txt"), filepath.Join(base, "renamed.txt")},
		{existing, filepath.Join(existing, "a.txt")},
		{filepath.Join(base, "newdir") + "/", filepath.Join(base, "newdir", "a.txt")},
	} {
		stdout, stderr, code := h.run("get", "o/r/d/a.txt", "-o", tc.out)
		if code != 0 {
			t.Fatalf("-o %q: exit %d: %s", tc.out, code, stderr)
		}
		if read(t, tc.want) != "A" {
			t.Errorf("-o %q: %s has wrong content", tc.out, tc.want)
		}
		if !strings.Contains(stdout, "1 file,") || !strings.Contains(stdout, "✓ 1 file downloaded") {
			t.Errorf("-o %q: stdout = %q", tc.out, stdout)
		}
	}
}

func TestGetFlagsBeforeAndAfterPositional(t *testing.T) {
	h := newHarness(t)
	base := t.TempDir()
	for name, args := range map[string][]string{
		"after":      {"get", "o/r/d", "-o", filepath.Join(base, "after")},
		"before":     {"get", "-o", filepath.Join(base, "before"), "o/r/d"},
		"long equal": {"get", "o/r/d", "--output=" + filepath.Join(base, "long equal")},
		"mixed":      {"-j", "2", "get", "o/r/d", "--force", "-o", filepath.Join(base, "mixed"), "-v"},
	} {
		if _, stderr, code := h.run(args...); code != 0 {
			t.Fatalf("%s: exit %d: %s", name, code, stderr)
		}
		if read(t, filepath.Join(base, name, "a.txt")) != "A" {
			t.Errorf("%s: destination not written", name)
		}
	}
	// The ghdl bug: "-o" was taken as a positional and written as a file named "-o".
	if exists("-o") || exists(filepath.Join(base, "-o")) {
		t.Error(`a file literally named "-o" was created`)
	}
}

func TestGetRefusesToOverwriteUnlessForced(t *testing.T) {
	h := newHarness(t)
	dest := filepath.Join(t.TempDir(), "out")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "a.txt"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, errOut, code := h.run("get", "o/r/d", "-o", dest)
	if code == 0 {
		t.Fatal("expected a non-zero exit")
	}
	if out != "" {
		t.Errorf("nothing may go to stdout on failure, got %q", out)
	}
	if !strings.HasPrefix(errOut, "error: refusing to overwrite 1 existing file(s)") || !strings.Contains(errOut, "--force") {
		t.Errorf("stderr = %q", errOut)
	}
	if read(t, filepath.Join(dest, "a.txt")) != "mine" || exists(filepath.Join(dest, "b.txt")) {
		t.Error("nothing may be written or changed when refusing")
	}

	if _, errOut, code := h.run("get", "o/r/d", "-o", dest, "--force"); code != 0 {
		t.Fatalf("--force: exit %d: %s", code, errOut)
	}
	if read(t, filepath.Join(dest, "a.txt")) != "A" {
		t.Error("--force should overwrite")
	}
}

func TestGetFailuresGoToStderrWithNonZeroExit(t *testing.T) {
	h := newHarness(t)
	dest := filepath.Join(t.TempDir(), "out")
	tests := []struct {
		name string
		args []string
		want []string
	}{
		{"missing repo", []string{"get", "o/missing", "-o", dest}, []string{"error:", "not found", "gh auth login"}},
		{"missing ref", []string{"get", "o/r@nope", "-o", dest}, []string{"error:", "ref not found", `"nope"`}},
		{"missing path", []string{"get", "o/r/nope", "-o", dest}, []string{"error:", "not found", `"nope"`}},
		{"bad source", []string{"get", "notasource"}, []string{"error:", "invalid source", "owner/repo"}},
		{"no source", []string{"get"}, []string{"error:", "accepts 1 arg"}},
		{"two sources", []string{"get", "o/r", "o/r"}, []string{"error:", "accepts 1 arg"}},
		{"unsupported host", []string{"get", "https://gitlab.com/o/r"}, []string{"error:", "unsupported host"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, errOut, code := h.run(tt.args...)
			if code == 0 {
				t.Fatal("expected a non-zero exit")
			}
			if out != "" {
				t.Errorf("stdout must stay empty on failure, got %q", out)
			}
			for _, w := range tt.want {
				if !strings.Contains(errOut, w) {
					t.Errorf("stderr missing %q: %q", w, errOut)
				}
			}
			if strings.Count(errOut, "\n") != 1 && tt.name != "no source" && tt.name != "two sources" {
				t.Errorf("expected a single error line, got %q", errOut)
			}
		})
	}
	if exists(dest) {
		t.Error("a failed resolve must not create the destination")
	}
}

func TestGetRateLimitShowsResetTime(t *testing.T) {
	h := newHarness(t)
	h.srv.RateLimited(true)
	out, errOut, code := h.run("get", "o/r/d", "-o", filepath.Join(t.TempDir(), "x"))
	if code == 0 || out != "" {
		t.Fatalf("exit %d, stdout %q", code, out)
	}
	for _, w := range []string{"rate limit", "resets at", "gh auth login"} {
		if !strings.Contains(errOut, w) {
			t.Errorf("stderr missing %q: %q", w, errOut)
		}
	}
	// With a token the unauthenticated advice is not repeated.
	_, errOut, _ = h.run("get", "o/r/d", "-o", filepath.Join(t.TempDir(), "x"), "--token", "tok")
	if !strings.Contains(errOut, "resets at") || strings.Contains(errOut, "gh auth login") {
		t.Errorf("authenticated stderr = %q", errOut)
	}
}

func TestGetWarningsGoToStderr(t *testing.T) {
	h := newHarness(t)
	h.repo.Apply("main",
		githubtest.Submodule("d/vendor/lib", "1111111111111111111111111111111111111111"),
		githubtest.LFS("d/big.bin", 999),
	)
	dest := filepath.Join(t.TempDir(), "out")

	out, errOut, code := h.run("get", "o/r/d", "-o", dest, "-j", "1")

	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	for _, w := range []string{"warning: vendor/lib: skipped submodule", "warning: big.bin: Git LFS pointer"} {
		if !strings.Contains(errOut, w) {
			t.Errorf("stderr missing %q: %q", w, errOut)
		}
	}
	if strings.Contains(out, "warning") {
		t.Errorf("warnings must not appear on stdout: %q", out)
	}
	if !strings.Contains(out, "✓ 4 files downloaded") {
		t.Errorf("stdout = %q", out)
	}
}

func TestGetPassesTokenAndJobs(t *testing.T) {
	h := newHarness(t)
	if _, errOut, code := h.run("get", "o/r/d", "-o", filepath.Join(t.TempDir(), "x"), "--token", "abc"); code != 0 {
		t.Fatalf("%s", errOut)
	}
	api := 0
	for _, r := range h.srv.Requests() {
		if r.Authorization != "Bearer abc" {
			t.Errorf("request without the flag token: %+v", r)
		}
		api++
	}
	if api == 0 {
		t.Fatal("no requests recorded")
	}
	// Environment tokens are used when there is no flag.
	h.srv.ResetRequests()
	h.env["GITHUB_TOKEN"] = "from-env"
	_, _, _ = h.run("get", "o/r/d", "-o", filepath.Join(t.TempDir(), "y"))
	if r := h.srv.Requests()[0]; r.Authorization != "Bearer from-env" {
		t.Errorf("Authorization = %q", r.Authorization)
	}
}

func TestGetVerbose(t *testing.T) {
	h := newHarness(t)
	h.env["GH_TOKEN"] = "s3cret-token-value"
	out, errOut, code := h.run("get", "o/r/d", "-o", filepath.Join(t.TempDir(), "x"), "-v")
	if code != 0 {
		t.Fatalf("%s", errOut)
	}
	for _, w := range []string{"using token from: GH_TOKEN", "GET " + h.srv.APIURL() + "/repos/o/r -> 200", "GET " + h.srv.RawURL() + "/o/r/"} {
		if !strings.Contains(errOut, w) {
			t.Errorf("verbose stderr missing %q:\n%s", w, errOut)
		}
	}
	if strings.Contains(errOut, "s3cret") || strings.Contains(out, "s3cret") {
		t.Error("the token must never be printed")
	}
	if strings.Contains(out, "GET ") || strings.Contains(out, "using token") {
		t.Errorf("verbose logs belong on stderr: %q", out)
	}
	// Without -v there is no chatter.
	_, errOut, _ = h.run("get", "o/r/d", "-o", filepath.Join(t.TempDir(), "y"))
	if errOut != "" {
		t.Errorf("stderr without -v = %q", errOut)
	}
}

func TestGetInteractiveTerminalUI(t *testing.T) {
	h := newHarness(t)
	h.tty = true
	dest := filepath.Join(t.TempDir(), "out")

	out, errOut, code := h.run("get", "o/r/d", "-o", dest)

	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	for _, w := range []string{"→ o/r @ main (", "3 files, 6 B → " + dest, "█", "░", "3/3", "6 B", "\x1b[2K"} {
		if !strings.Contains(errOut, w) {
			t.Errorf("stderr missing %q: %q", w, errOut)
		}
	}
	// The summary is the result: stdout, one line, no escape codes.
	if got := normalize(out); got != "✓ 3 files downloaded in <t>\n" {
		t.Errorf("stdout = %q", got)
	}
	if read(t, filepath.Join(dest, "a.txt")) != "A" {
		t.Error("file not written")
	}
}

func TestGetInteractiveWarningAndFailure(t *testing.T) {
	h := newHarness(t)
	h.tty = true
	h.repo.Apply("main", githubtest.Submodule("d/vendor/lib", "1111111111111111111111111111111111111111"))
	_, errOut, code := h.run("get", "o/r/d", "-o", filepath.Join(t.TempDir(), "x"))
	if code != 0 || !strings.Contains(errOut, "warning:") || !strings.Contains(errOut, "vendor/lib") {
		t.Errorf("exit %d, stderr %q", code, errOut)
	}
	// A failure mid-download clears the bar before the error is printed.
	h.srv.FailNext("b.txt", 404, 100)
	_, errOut, code = h.run("get", "o/r/d", "-o", filepath.Join(t.TempDir(), "y"), "-j", "1")
	if code == 0 || !strings.Contains(errOut, "error: b.txt:") {
		t.Errorf("exit %d, stderr %q", code, errOut)
	}
	// The bar is erased before the error text, which therefore starts on a clean line.
	if !strings.Contains(errOut, "\x1b[2Kerror: b.txt:") {
		t.Errorf("the error must follow a cleared bar line: %q", errOut)
	}
}

func TestNoColorForcesPlainOutputEvenOnATerminal(t *testing.T) {
	for name, setup := range map[string]func(h *harness) []string{
		"--no-color flag": func(h *harness) []string { return []string{"--no-color"} },
		"NO_COLOR env":    func(h *harness) []string { h.env["NO_COLOR"] = "1"; return nil },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.tty = true
			extra := setup(h)
			args := append([]string{"get", "o/r/d", "-o", filepath.Join(t.TempDir(), "x")}, extra...)
			out, errOut, code := h.run(args...)
			if code != 0 {
				t.Fatalf("%s", errOut)
			}
			if strings.ContainsAny(out+errOut, "\x1b\r█░") {
				t.Errorf("expected plain output: out=%q err=%q", out, errOut)
			}
			if !strings.Contains(out, "  a.txt") {
				t.Errorf("expected per-file lines: %q", out)
			}
		})
	}
}

func TestGetInterrupted(t *testing.T) {
	h := newHarness(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dest := filepath.Join(t.TempDir(), "out")
	out, errOut, code := h.runCtx(ctx, "get", "o/r/d", "-o", dest)
	if code == 0 || out != "" || !strings.Contains(errOut, "error: interrupted") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if exists(dest) {
		t.Error("nothing should be written")
	}
}

func TestGetSlashRefURL(t *testing.T) {
	h := newHarness(t)
	c1 := h.repo.Head("main")
	h.repo.Branch("feature/foo", c1)
	h.repo.Commit("feature/foo", map[string]string{"d/only-on-branch.txt": "yes"})
	dest := filepath.Join(t.TempDir(), "out")
	out, errOut, code := h.run("get", "https://github.com/o/r/tree/feature/foo/d", "-o", dest)
	if code != 0 {
		t.Fatalf("%s", errOut)
	}
	if !strings.Contains(out, "@ feature/foo (") || read(t, filepath.Join(dest, "only-on-branch.txt")) != "yes" {
		t.Errorf("stdout = %q", out)
	}
}
