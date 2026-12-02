package githash_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bishalr0y/tweeze/internal/githash"
)

var cases = map[string]string{
	"empty":  "",
	"hello":  "hello\n",
	"binary": "\x00\x01\xff\xfe\x00 binary",
	"utf8":   "héllo wörld ✓\n",
	"large":  strings.Repeat("0123456789abcdef", 100_000), // 1.6 MB
}

func TestKnownConstants(t *testing.T) {
	for content, want := range map[string]string{
		"":        "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391",
		"hello\n": "ce013625030ba8dba906f756967f9e9ca394464a",
	} {
		if got := githash.Bytes([]byte(content)); got != want {
			t.Errorf("Bytes(%q) = %s, want %s", content, got, want)
		}
	}
}

func TestMatchesGitHashObject(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	for name, content := range cases {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command("git", "hash-object", "--no-filters", path).Output()
		if err != nil {
			t.Fatal(err)
		}
		want := strings.TrimSpace(string(out))

		fromBytes := githash.Bytes([]byte(content))
		fromReader, err := githash.BlobSHA(strings.NewReader(content))
		if err != nil {
			t.Fatal(err)
		}
		fromFile, err := githash.FileBlobSHA(path)
		if err != nil {
			t.Fatal(err)
		}
		h := githash.New(int64(len(content)))
		_, _ = h.Write([]byte(content))
		fromHasher := githash.Sum(h)

		for how, got := range map[string]string{"Bytes": fromBytes, "BlobSHA": fromReader, "FileBlobSHA": fromFile, "New/Sum": fromHasher} {
			if got != want {
				t.Errorf("%s: %s = %s, git says %s", name, how, got, want)
			}
		}
	}
}

func TestWrongLengthNeverMatches(t *testing.T) {
	want := githash.Bytes([]byte("hello\n"))
	for _, size := range []int64{5, 7, 0} {
		h := githash.New(size)
		_, _ = h.Write([]byte("hello\n"))
		if githash.Sum(h) == want {
			t.Errorf("a hash primed with size %d must not match the real blob", size)
		}
	}
}

func TestFileBlobSHAErrors(t *testing.T) {
	if _, err := githash.FileBlobSHA(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("expected an error for a missing file")
	}
	if _, err := githash.FileBlobSHA(t.TempDir()); err == nil {
		t.Error("expected an error for a directory")
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, os.ErrClosed }

func TestBlobSHAReadError(t *testing.T) {
	if _, err := githash.BlobSHA(errReader{}); err == nil {
		t.Error("expected the read error")
	}
}
