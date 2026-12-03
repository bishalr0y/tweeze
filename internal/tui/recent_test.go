package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func newStore(t *testing.T) (*RecentFile, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config", "tweeze", "recent.json")
	return NewRecentFile(p), p
}

func TestRecentMissingFileIsEmpty(t *testing.T) {
	s, p := newStore(t)
	if got := s.List(); len(got) != 0 {
		t.Errorf("List() = %v", got)
	}
	if _, err := os.Stat(p); err == nil {
		t.Error("listing must not create the file")
	}
}

func TestRecentMostRecentFirst(t *testing.T) {
	s, _ := newStore(t)
	for _, r := range []string{"a/one", "b/two", "c/three"} {
		if err := s.Add(r); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(s.List(), ","); got != "c/three,b/two,a/one" {
		t.Errorf("List() = %s", got)
	}
}

func TestRecentDedupeMovesToFront(t *testing.T) {
	s, _ := newStore(t)
	for _, r := range []string{"a/one", "b/two", "c/three", "a/one"} {
		_ = s.Add(r)
	}
	if got := strings.Join(s.List(), ","); got != "a/one,c/three,b/two" {
		t.Errorf("List() = %s (a repeated repo moves to the front, once)", got)
	}
	// Names compare case-insensitively; the latest spelling wins.
	_ = s.Add("B/TWO")
	if got := strings.Join(s.List(), ","); got != "B/TWO,a/one,c/three" {
		t.Errorf("List() = %s", got)
	}
}

func TestRecentIsCappedAtTwenty(t *testing.T) {
	s, _ := newStore(t)
	for i := 1; i <= 30; i++ {
		if err := s.Add(fmt.Sprintf("o/r%02d", i)); err != nil {
			t.Fatal(err)
		}
	}
	got := s.List()
	if len(got) != 20 || got[0] != "o/r30" || got[19] != "o/r11" {
		t.Errorf("len %d, first %s, last %s", len(got), got[0], got[len(got)-1])
	}
}

func TestRecentPersistsAcrossInstances(t *testing.T) {
	s, p := newStore(t)
	_ = s.Add("a/one")
	_ = s.Add("b/two")
	if got := strings.Join(NewRecentFile(p).List(), ","); got != "b/two,a/one" {
		t.Errorf("a new store on the same file sees %s", got)
	}
}

func TestRecentCorruptFileIsTreatedAsEmptyAndRepaired(t *testing.T) {
	s, p := newStore(t)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, junk := range []string{"not json at all", `{"repos": "nope"}`, "", "[1,2,3]"} {
		if err := os.WriteFile(p, []byte(junk), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := s.List(); len(got) != 0 {
			t.Errorf("%q: List() = %v", junk, got)
		}
		if err := s.Add("a/one"); err != nil {
			t.Fatalf("%q: Add: %v", junk, err)
		}
		if got := s.List(); len(got) != 1 || got[0] != "a/one" {
			t.Errorf("%q: after Add, List() = %v", junk, got)
		}
	}
}

func TestRecentIgnoresInvalidNames(t *testing.T) {
	s, p := newStore(t)
	for _, bad := range []string{"", "noslash", "a/b/c", "has space/x", "/x", "x/", "a /b"} {
		if err := s.Add(bad); err != nil {
			t.Errorf("Add(%q) = %v; invalid names are ignored, not errors", bad, err)
		}
	}
	if _, err := os.Stat(p); err == nil {
		t.Error("nothing valid was added, so no file should exist")
	}
	// Bad or duplicate entries already in the file are filtered when reading.
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(p, []byte(`{"repos":["a/one","junk","A/ONE","b/two",""]}`), 0o644)
	if got := strings.Join(s.List(), ","); got != "a/one,b/two" {
		t.Errorf("List() = %s", got)
	}
}

func TestRecentFileFormatAndPermissions(t *testing.T) {
	s, p := newStore(t)
	_ = s.Add("a/one")
	b, err := os.ReadFile(p)
	if err != nil || string(b) != "{\n  \"repos\": [\n    \"a/one\"\n  ]\n}\n" {
		t.Errorf("file = %q, %v", b, err)
	}
	if st, _ := os.Stat(p); st.Mode().Perm()&0o077 != 0 && filepath.Separator == '/' {
		t.Errorf("mode = %v, want private", st.Mode().Perm())
	}
	// No temp files left behind.
	entries, _ := os.ReadDir(filepath.Dir(p))
	if len(entries) != 1 {
		t.Errorf("directory has %d entries, want just recent.json", len(entries))
	}
}

func TestRecentAddFailsCleanlyWhenTheDirectoryCannotBeCreated(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	s := NewRecentFile(filepath.Join(blocker, "sub", "recent.json"))
	if err := s.Add("a/one"); err == nil {
		t.Error("expected an error")
	}
	if got := s.List(); len(got) != 0 {
		t.Errorf("List() = %v", got)
	}
}

func TestRecentConcurrentAddsDoNotCorruptTheFile(t *testing.T) {
	s, _ := newStore(t)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = s.Add(fmt.Sprintf("o/r%02d", i))
			_ = s.List()
		}()
	}
	wg.Wait()
	if got := s.List(); len(got) != 20 {
		t.Errorf("got %d entries after 20 concurrent adds: %v", len(got), got)
	}
}

func TestDefaultRecentPath(t *testing.T) {
	t.Setenv("TWEEZE_CONFIG_DIR", "/custom")
	if p, err := DefaultRecentPath(); err != nil || p != filepath.Join("/custom", "recent.json") {
		t.Errorf("override: %q, %v", p, err)
	}
	t.Setenv("TWEEZE_CONFIG_DIR", "")
	p, err := DefaultRecentPath()
	if err != nil {
		t.Skipf("no user config dir here: %v", err)
	}
	if !strings.HasSuffix(p, filepath.Join("tweeze", "recent.json")) {
		t.Errorf("default = %q", p)
	}
	if base, _ := os.UserConfigDir(); !strings.HasPrefix(p, base) {
		t.Errorf("default %q should live under os.UserConfigDir() = %q", p, base)
	}
}

func TestMemoryRecent(t *testing.T) {
	m := &memoryRecent{}
	_ = m.Add("a/one")
	_ = m.Add("b/two")
	_ = m.Add("A/ONE")
	if got := strings.Join(m.List(), ","); got != "A/ONE,b/two" {
		t.Errorf("List() = %s", got)
	}
	if err := m.Add("bad"); err == nil {
		t.Error("invalid names are rejected")
	}
	for i := 0; i < 30; i++ {
		_ = m.Add(fmt.Sprintf("o/r%d", i))
	}
	if len(m.List()) != 20 {
		t.Errorf("len = %d", len(m.List()))
	}
}
