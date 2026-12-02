package fetch_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bishalr0y/tweeze/internal/fetch"
	"github.com/bishalr0y/tweeze/internal/github"
)

func res(p string) github.Resolved {
	return github.Resolved{Owner: "vercel", Repo: "next.js", Ref: "canary", Path: p}
}

// TestDestinationFile covers every -o rule for a file source.
func TestDestinationFile(t *testing.T) {
	existingDir := t.TempDir()
	existingFile := filepath.Join(t.TempDir(), "already.txt")
	if err := os.WriteFile(existingFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	sep := string(filepath.Separator)

	tests := []struct {
		name string
		out  string
		want string
	}{
		{"omitted: base name in cwd", "", "page.tsx"},
		{"-o is the destination file path", "renamed.tsx", "renamed.tsx"},
		{"-o with nested new dirs", filepath.Join("a", "b", "c.tsx"), filepath.Join("a", "b", "c.tsx")},
		{"-o names an existing directory: write inside, original name", existingDir, filepath.Join(existingDir, "page.tsx")},
		{"-o ends in / : write inside, original name (dir need not exist)", "newdir/", filepath.Join("newdir", "page.tsx")},
		{"-o ends in a path separator", "newdir" + sep, filepath.Join("newdir", "page.tsx")},
		{"-o is an existing file: that path (the overwrite check comes later)", existingFile, existingFile},
		{"-o ./name", "./out.tsx", "out.tsx"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := fetch.Destination(res("app/page.tsx"), false, tt.out)
			if err != nil || got != tt.want {
				t.Errorf("Destination(file, %q) = %q, %v; want %q", tt.out, got, err, tt.want)
			}
		})
	}
}

// TestDestinationDir covers every -o rule for a directory source.
func TestDestinationDir(t *testing.T) {
	existingDir := t.TempDir()
	tests := []struct {
		name string
		path string
		out  string
		want string
	}{
		{"omitted: base name of the path in cwd", "examples/with-tailwindcss", "", "with-tailwindcss"},
		{"omitted, repo root: the repo name", "", "", "next.js"},
		{"omitted, top-level dir", "examples", "", "examples"},
		{"-o is the destination directory", "examples/foo", "dest", "dest"},
		{"-o with trailing slash is the same directory", "examples/foo", "dest/", "dest"},
		{"-o existing dir: contents go inside it, no extra nesting", "examples/foo", existingDir, existingDir},
		{"-o . puts contents in the cwd", "examples/foo", ".", "."},
		{"-o nested", "examples/foo", filepath.Join("a", "b"), filepath.Join("a", "b")},
		{"repo root with -o", "", "mirror", "mirror"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := fetch.Destination(res(tt.path), true, tt.out)
			if err != nil || got != tt.want {
				t.Errorf("Destination(dir %q, %q) = %q, %v; want %q", tt.path, tt.out, got, err, tt.want)
			}
		})
	}
}

func TestDestinationDirOntoExistingFileFails(t *testing.T) {
	f := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(f, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := fetch.Destination(res("examples/foo"), true, f)
	if err == nil || !strings.Contains(err.Error(), "existing file") || !strings.Contains(err.Error(), "vercel/next.js/examples/foo") {
		t.Errorf("err = %v", err)
	}
	// Trailing slash on a non-existent dir is fine for a directory source.
	if got, err := fetch.Destination(res("x"), true, "new/"); err != nil || got != "new" {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestRelativeToRejectsUnsafePaths(t *testing.T) {
	good := []struct{ dir, repoPath, want string }{
		{"", "a/b.txt", "a/b.txt"},
		{"examples/foo", "examples/foo/a/b.txt", "a/b.txt"},
		{"examples/foo", "examples/foo/x", "x"},
	}
	for _, g := range good {
		if got, err := fetch.RelativeTo(g.dir, g.repoPath); err != nil || got != g.want {
			t.Errorf("RelativeTo(%q, %q) = %q, %v", g.dir, g.repoPath, got, err)
		}
	}
	for _, bad := range []string{"../evil", "a/../../evil", "a/../../../evil", "..", "", "/etc/passwd"} {
		if _, err := fetch.RelativeTo("", bad); err == nil || !strings.Contains(err.Error(), "unsafe path") {
			t.Errorf("RelativeTo(%q) = %v, want an unsafe path error", bad, err)
		}
	}
}
