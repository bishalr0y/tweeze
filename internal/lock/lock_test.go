package lock

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	sha1a = "3f9c2a1e3f9c2a1e3f9c2a1e3f9c2a1e3f9c2a1e"
	sha1b = "5e329a286aeb62cf9f7ffa6cf8721c4c3caae5b4"
	blobA = "a1b2c3a1b2c3a1b2c3a1b2c3a1b2c3a1b2c3a1b2"
	blobB = "d4e5f6d4e5f6d4e5f6d4e5f6d4e5f6d4e5f6d4e5"
	blobC = "ea32c990100e68b81fc8def8c51dfefc0e3e7576"
)

func dirEntry() Entry {
	return Entry{
		Source: "vercel/next.js", Path: "examples/with-tailwindcss", Ref: "canary", Commit: sha1a,
		Dest:  "templates/tailwind",
		Files: map[string]string{"package.json": blobA, "app/page.tsx": blobB},
	}
}

func fileEntry() Entry {
	return Entry{
		Source: "github/gitignore", Path: "Go.gitignore", Ref: "main", Commit: sha1b,
		Dest: ".gitignore", Kind: KindFile,
		Files: map[string]string{"Go.gitignore": blobC},
	}
}

const golden = `# tweeze.lock: records what tweeze downloaded and from where.
# Commit this file. Change it with tweeze commands, not by hand.

version = 1

[[entry]]
source = "github/gitignore"
path = "Go.gitignore"
ref = "main"
commit = "5e329a286aeb62cf9f7ffa6cf8721c4c3caae5b4"
dest = ".gitignore"
kind = "file"

[entry.files]
"Go.gitignore" = "ea32c990100e68b81fc8def8c51dfefc0e3e7576"

[[entry]]
source = "vercel/next.js"
path = "examples/with-tailwindcss"
ref = "canary"
commit = "3f9c2a1e3f9c2a1e3f9c2a1e3f9c2a1e3f9c2a1e"
dest = "templates/tailwind"

[entry.files]
"app/page.tsx" = "d4e5f6d4e5f6d4e5f6d4e5f6d4e5f6d4e5f6d4e5"
"package.json" = "a1b2c3a1b2c3a1b2c3a1b2c3a1b2c3a1b2c3a1b2"
`

func TestGoldenOutputIsStableAndSorted(t *testing.T) {
	// Insert in the "wrong" order; output must be sorted by dest and file name.
	f := New()
	for _, e := range []Entry{dirEntry(), fileEntry()} {
		if err := f.Upsert(e); err != nil {
			t.Fatal(err)
		}
	}
	got, err := f.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != golden {
		t.Errorf("marshalled lockfile differs from golden:\n%s\nwant:\n%s", got, golden)
	}
}

func TestSaveLoadSaveIsByteIdentical(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, FileName)
	f := New()
	_ = f.Upsert(dirEntry())
	_ = f.Upsert(fileEntry())
	if err := f.Save(p); err != nil {
		t.Fatal(err)
	}
	first, _ := os.ReadFile(p)

	loaded, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := loaded.Save(p); err != nil {
		t.Fatal(err)
	}
	second, _ := os.ReadFile(p)
	if string(first) != string(second) {
		t.Errorf("save -> load -> save changed the bytes:\n%s\n---\n%s", first, second)
	}
	if string(first) != golden {
		t.Errorf("saved file differs from golden:\n%s", first)
	}
	if len(loaded.Entries) != 2 || loaded.Find("templates/tailwind").Files["app/page.tsx"] != blobB {
		t.Errorf("loaded = %+v", loaded)
	}
	// No temp files left behind.
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("directory contains %d files, want just the lockfile", len(entries))
	}
}

func TestSaveFailureLeavesExistingFileAndNoTemp(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, FileName)
	if err := os.WriteFile(p, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := New()
	bad := dirEntry()
	bad.Dest = "../escape"
	f.Entries = []Entry{bad}
	if err := f.Save(p); err == nil {
		t.Fatal("expected a validation error")
	}
	if b, _ := os.ReadFile(p); string(b) != "original" {
		t.Errorf("a failed save must not touch the file: %q", b)
	}
	// Saving into a directory that does not exist fails cleanly.
	good := New()
	_ = good.Upsert(dirEntry())
	if err := good.Save(filepath.Join(dir, "missing", FileName)); err == nil {
		t.Error("expected an error for a missing directory")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("leftover files: %v", entries)
	}
}

func TestEmptyLockfileRoundTrips(t *testing.T) {
	p := filepath.Join(t.TempDir(), FileName)
	if err := New().Save(p); err != nil {
		t.Fatal(err)
	}
	f, err := Load(p)
	if err != nil || len(f.Entries) != 0 || f.Version != Version {
		t.Errorf("got %+v, %v", f, err)
	}
}

func TestLoadErrors(t *testing.T) {
	dir := t.TempDir()
	write := func(content string) string {
		p := filepath.Join(dir, "lock-"+strings.ReplaceAll(t.Name(), "/", "_"))
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if _, err := Load(filepath.Join(dir, "nope")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
	tests := []struct{ name, content, want string }{
		{"unknown version", "version = 2\n", "unsupported lockfile version 2"},
		{"no version", "", "unsupported lockfile version 0"},
		{"not toml", "this is = = not toml", "toml: line 1"},
		{"unknown field", "version = 1\nsurprise = true\n", `unknown field "surprise"`},
		{"unknown entry field", "version = 1\n[[entry]]\nsource=\"a/b\"\nfuture=1\n", "unknown field"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(write(tt.content))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want it to contain %q", err, tt.want)
			}
		})
	}
	if _, err := Parse([]byte("version = 2\n"), "x"); err == nil || !strings.Contains(err.Error(), "upgrade tweeze") {
		t.Errorf("version error should say to upgrade: %v", err)
	}
}

func TestValidate(t *testing.T) {
	mut := func(f func(*Entry)) Entry {
		e := dirEntry()
		f(&e)
		return e
	}
	tests := []struct {
		name string
		e    Entry
		want string
	}{
		{"bad source", mut(func(e *Entry) { e.Source = "justone" }), "owner/repo"},
		{"extra source part", mut(func(e *Entry) { e.Source = "a/b/c" }), "owner/repo"},
		{"missing ref", mut(func(e *Entry) { e.Ref = "" }), "missing ref"},
		{"bad commit", mut(func(e *Entry) { e.Commit = "main" }), "not a commit SHA"},
		{"empty dest", mut(func(e *Entry) { e.Dest = "" }), "dest is empty"},
		{"dest escapes", mut(func(e *Entry) { e.Dest = "../outside" }), "inside the lockfile"},
		{"dest absolute", mut(func(e *Entry) { e.Dest = "/etc" }), "inside the lockfile"},
		{"dest not clean", mut(func(e *Entry) { e.Dest = "a/./b" }), "not a clean path"},
		{"dest backslash", mut(func(e *Entry) { e.Dest = `a\b` }), "forward slashes"},
		{"dest dotdot inside", mut(func(e *Entry) { e.Dest = "a/../../b" }), "not a clean path"},
		{"path escapes", mut(func(e *Entry) { e.Path = "../x" }), "path"},
		{"file key escapes", mut(func(e *Entry) { e.Files = map[string]string{"../../etc/passwd": blobA} }), "inside the lockfile"},
		{"file key absolute", mut(func(e *Entry) { e.Files = map[string]string{"/etc/passwd": blobA} }), "inside the lockfile"},
		{"file key empty", mut(func(e *Entry) { e.Files = map[string]string{"": blobA} }), "file is empty"},
		{"bad blob sha", mut(func(e *Entry) { e.Files = map[string]string{"a": "xyz"} }), "invalid blob SHA"},
		{"unknown kind", mut(func(e *Entry) { e.Kind = "symlink" }), "unknown kind"},
		{"file entry without path", mut(func(e *Entry) { e.Kind = KindFile; e.Path = ""; e.Files = map[string]string{"a": blobA} }), "needs a path"},
		{"file entry with two files", mut(func(e *Entry) { e.Kind = KindFile }), "exactly one file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &File{Version: Version, Entries: []Entry{tt.e}}
			err := f.Validate()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Validate() = %v, want it to contain %q", err, tt.want)
			}
			if err := New().Upsert(tt.e); err == nil {
				t.Error("Upsert must reject the same invalid entry")
			}
		})
	}
	if err := (&File{Version: Version, Entries: []Entry{dirEntry(), fileEntry()}}).Validate(); err != nil {
		t.Errorf("valid file rejected: %v", err)
	}
}

func TestHandEditedEscapingDestIsRejectedOnLoad(t *testing.T) {
	// A lockfile is committed and reviewed but can be edited by anyone; a dest
	// that points outside the project must never be accepted.
	content := `version = 1
[[entry]]
source = "a/b"
path = ""
ref = "main"
commit = "` + sha1a + `"
dest = "../../.ssh"
[entry.files]
"authorized_keys" = "` + blobA + `"
`
	if _, err := Parse([]byte(content), "tweeze.lock"); err == nil || !strings.Contains(err.Error(), "inside the lockfile") {
		t.Errorf("err = %v", err)
	}
}

func TestOverlapIsRejected(t *testing.T) {
	f := New()
	if err := f.Upsert(dirEntry()); err != nil {
		t.Fatal(err)
	}
	inner := dirEntry()
	inner.Dest = "templates/tailwind/nested"
	outer := dirEntry()
	outer.Dest = "templates"
	for _, e := range []Entry{inner, outer} {
		if err := f.Upsert(e); !errors.Is(err, ErrOverlap) {
			t.Errorf("Upsert(%s) = %v, want ErrOverlap", e.Dest, err)
		}
	}
	// A sibling with a shared name prefix is not an overlap.
	sibling := dirEntry()
	sibling.Dest = "templates/tailwind-v2"
	if err := f.Upsert(sibling); err != nil {
		t.Errorf("sibling rejected: %v", err)
	}
	// Overlaps in a hand-edited file are caught on load too.
	bad := &File{Version: Version, Entries: []Entry{dirEntry(), func() Entry { e := dirEntry(); e.Dest = "templates/tailwind/x"; return e }()}}
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "overlap") {
		t.Errorf("Validate = %v", err)
	}
}

func TestEntryOperations(t *testing.T) {
	f := New()
	_ = f.Upsert(dirEntry())
	_ = f.Upsert(fileEntry())

	if e := f.Find("templates/tailwind"); e == nil || e.Source != "vercel/next.js" {
		t.Errorf("Find = %+v", e)
	}
	if f.Find("templates") != nil || f.Find("templates/tailwind/app") != nil {
		t.Error("Find is exact")
	}
	for _, p := range []string{"templates/tailwind", "templates/tailwind/", "templates/tailwind/app/page.tsx"} {
		if e := f.Lookup(p); e == nil || e.Dest != "templates/tailwind" {
			t.Errorf("Lookup(%q) = %+v", p, e)
		}
	}
	for _, p := range []string{"templates", "templates/tailwind-v2", "other", ""} {
		if e := f.Lookup(p); e != nil {
			t.Errorf("Lookup(%q) = %+v, want nil", p, e)
		}
	}
	if e := f.Lookup(".gitignore"); e == nil || !e.IsFile() {
		t.Errorf("file entry lookup = %+v", e)
	}

	// Upsert replaces an entry with the same dest.
	updated := dirEntry()
	updated.Commit = sha1b
	if err := f.Upsert(updated); err != nil || len(f.Entries) != 2 || f.Find("templates/tailwind").Commit != sha1b {
		t.Errorf("replace: %v, %d entries", err, len(f.Entries))
	}
	nilFiles := dirEntry()
	nilFiles.Dest, nilFiles.Files = "other", nil
	if err := f.Upsert(nilFiles); err != nil || f.Find("other").Files == nil {
		t.Errorf("nil files: %v", err)
	}

	if !f.Remove("templates/tailwind") || f.Remove("templates/tailwind") || f.Find("templates/tailwind") != nil {
		t.Error("Remove")
	}
	if len(f.Entries) != 2 {
		t.Errorf("entries = %d", len(f.Entries))
	}
}

func TestEntryPaths(t *testing.T) {
	lockDir := filepath.Join(t.TempDir(), "proj")
	d := dirEntry()
	if got, want := d.LocalPath(lockDir, "app/page.tsx"), filepath.Join(lockDir, "templates", "tailwind", "app", "page.tsx"); got != want {
		t.Errorf("LocalPath = %q, want %q", got, want)
	}
	if got := d.RepoPath("app/page.tsx"); got != "examples/with-tailwindcss/app/page.tsx" {
		t.Errorf("RepoPath = %q", got)
	}
	root := dirEntry()
	root.Path = ""
	if got := root.RepoPath("a/b"); got != "a/b" {
		t.Errorf("root RepoPath = %q", got)
	}
	fe := fileEntry()
	if got, want := fe.LocalPath(lockDir, "Go.gitignore"), filepath.Join(lockDir, ".gitignore"); got != want {
		t.Errorf("file LocalPath = %q, want %q", got, want)
	}
	if got := fe.RepoPath("Go.gitignore"); got != "Go.gitignore" {
		t.Errorf("file RepoPath = %q", got)
	}
	owner, repo, err := d.Repo()
	if err != nil || owner != "vercel" || repo != "next.js" {
		t.Errorf("Repo = %q %q %v", owner, repo, err)
	}
}

func TestRelDest(t *testing.T) {
	base := t.TempDir()
	for in, want := range map[string]string{
		filepath.Join(base, "templates", "x"):  "templates/x",
		filepath.Join(base, "a"):               "a",
		filepath.Join(base, "a", "b", "c.txt"): "a/b/c.txt",
	} {
		if got, err := RelDest(base, in); err != nil || got != want {
			t.Errorf("RelDest(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{base, filepath.Dir(base), filepath.Join(filepath.Dir(base), "sibling")} {
		if _, err := RelDest(base, in); err == nil {
			t.Errorf("RelDest(%q) should fail: it is the lock directory itself or outside it", in)
		}
	}
}
