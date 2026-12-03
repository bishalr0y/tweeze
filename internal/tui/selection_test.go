package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/github/githubtest"
)

// selFixture is a small repo with known sizes:
//
//	README.md            100 B
//	docs/a.md             10 B
//	docs/b.md             20 B
//	docs/img/logo.png     40 B
//	src/main.go          200 B
//	src/pkg/p.go         300 B
//	vendor/lib           (submodule)
func selFixture(t *testing.T, lazy bool) *index {
	t.Helper()
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	repo.Apply("main",
		githubtest.File("README.md", strings.Repeat("r", 100)),
		githubtest.File("docs/a.md", strings.Repeat("a", 10)),
		githubtest.File("docs/b.md", strings.Repeat("b", 20)),
		githubtest.File("docs/img/logo.png", strings.Repeat("l", 40)),
		githubtest.File("src/main.go", strings.Repeat("m", 200)),
		githubtest.File("src/pkg/p.go", strings.Repeat("p", 300)),
		githubtest.Submodule("vendor/lib", "1111111111111111111111111111111111111111"),
	)
	if lazy {
		srv.TruncateTrees(true)
	}
	c := srv.Client("")
	tree, err := c.Tree(context.Background(), "o", "r", repo.Head("main"))
	if err != nil {
		t.Fatal(err)
	}
	return newIndex(tree)
}

func totals(s *Selection, ix *index) string {
	f, b, exact := s.Totals(ix)
	mark := ""
	if !exact {
		mark = "+"
	}
	return fmt.Sprintf("%d files, %d B%s", f, b, mark)
}

func TestIndexAggregates(t *testing.T) {
	ix := selFixture(t, false)
	for dir, want := range map[string]string{
		"": "6 files, 670 B", "docs": "3 files, 70 B", "docs/img": "1 files, 40 B", "src": "2 files, 500 B", "src/pkg": "1 files, 300 B", "vendor": "0 files, 0 B",
	} {
		if got := fmt.Sprintf("%d files, %d B", ix.files[dir], ix.bytes[dir]); got != want {
			t.Errorf("%q: %s, want %s (the submodule is not counted)", dir, got, want)
		}
		if !ix.complete[dir] || !ix.loaded[dir] {
			t.Errorf("%q should be loaded and complete", dir)
		}
	}
	if got := strings.Join(entryNames(ix.kids[""]), ","); got != "docs,src,vendor,README.md" {
		t.Errorf("root children = %s (folders first, then files)", got)
	}
	if !ix.isDir("") || !ix.isDir("docs") || ix.isDir("README.md") || ix.isDir("nope") {
		t.Error("isDir")
	}
}

func entryNames(es []github.Entry) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.Path
	}
	return out
}

func TestSelectingAFolderSelectsEverythingUnderIt(t *testing.T) {
	ix := selFixture(t, false)
	s := NewSelection()
	if !s.Empty() || totals(s, ix) != "0 files, 0 B" {
		t.Fatal("a new selection is empty")
	}

	s.Toggle(ix, "docs")

	for p, want := range map[string]SelState{
		"docs": SelAll, "docs/a.md": SelAll, "docs/b.md": SelAll, "docs/img": SelAll, "docs/img/logo.png": SelAll,
		"src": SelNone, "src/main.go": SelNone, "README.md": SelNone, "": SelPartial,
	} {
		if got := s.State(ix, p); got != want && p != "" {
			t.Errorf("State(%q) = %v, want %v", p, got, want)
		}
	}
	if got := totals(s, ix); got != "3 files, 70 B" {
		t.Errorf("totals = %s", got)
	}
	if got := strings.Join(s.Paths(ix), ","); got != "docs" {
		t.Errorf("Paths = %s (a fully selected folder is one path)", got)
	}
	if s.Empty() {
		t.Error("not empty")
	}
}

func TestDeselectingAChildMakesTheParentPartial(t *testing.T) {
	ix := selFixture(t, false)
	s := NewSelection()
	s.Toggle(ix, "docs")

	s.Toggle(ix, "docs/a.md") // deselect one file

	if got := s.State(ix, "docs"); got != SelPartial {
		t.Errorf("docs = %v, want partial", got)
	}
	if s.State(ix, "docs/a.md") != SelNone || s.State(ix, "docs/b.md") != SelAll || s.State(ix, "docs/img") != SelAll {
		t.Error("only the toggled file is deselected")
	}
	if got := totals(s, ix); got != "2 files, 60 B" {
		t.Errorf("totals = %s", got)
	}
	if got := strings.Join(s.Paths(ix), ","); got != "docs/b.md,docs/img" {
		t.Errorf("Paths = %s (the folder expands into what is still selected)", got)
	}

	// Deselecting a nested folder works the same way, one level down.
	s.Toggle(ix, "docs/img")
	if got := totals(s, ix); s.State(ix, "docs") != SelPartial || got != "1 files, 20 B" {
		t.Errorf("after deselecting docs/img: %v, %s", s.State(ix, "docs"), got)
	}

	// Putting the file back leaves the folder fully selected again, with minimal marks.
	s.Toggle(ix, "docs/a.md")
	s.Toggle(ix, "docs/img")
	if s.State(ix, "docs") != SelAll || len(s.marks) != 1 {
		t.Errorf("docs = %v, marks = %v; re-selecting every child must collapse back to one mark", s.State(ix, "docs"), s.marks)
	}
	if got := strings.Join(s.Paths(ix), ","); got != "docs" {
		t.Errorf("Paths = %s", got)
	}
}

func TestDeselectingEveryChildLeavesTheFolderUnselected(t *testing.T) {
	ix := selFixture(t, false)
	s := NewSelection()
	s.Toggle(ix, "docs/img")
	s.Toggle(ix, "docs") // docs is partial (only img) -> becomes fully selected
	if s.State(ix, "docs") != SelAll {
		t.Fatalf("a partial folder toggles to fully selected, got %v", s.State(ix, "docs"))
	}
	s.Toggle(ix, "docs/a.md")
	s.Toggle(ix, "docs/b.md")
	s.Toggle(ix, "docs/img")
	if got := s.State(ix, "docs"); got != SelNone {
		t.Errorf("docs = %v: with every file deselected nothing is selected, not 'partial'", got)
	}
	if got := totals(s, ix); got != "0 files, 0 B" {
		t.Errorf("totals = %s", got)
	}
	if len(s.Paths(ix)) != 0 {
		t.Errorf("Paths = %v", s.Paths(ix))
	}
}

func TestTotalsAreCorrectWithOverlappingSelections(t *testing.T) {
	ix := selFixture(t, false)

	t.Run("file first, then its folder: counted once", func(t *testing.T) {
		s := NewSelection()
		s.Toggle(ix, "docs/a.md")
		if got := totals(s, ix); got != "1 files, 10 B" {
			t.Fatalf("totals = %s", got)
		}
		s.Toggle(ix, "docs")
		if got := totals(s, ix); got != "3 files, 70 B" {
			t.Errorf("totals = %s; docs/a.md is selected twice over but counts once", got)
		}
		if len(s.marks) != 1 {
			t.Errorf("marks = %v; the file's own mark is redundant under its folder", s.marks)
		}
	})
	t.Run("folder first, then a file in it: that toggles it off", func(t *testing.T) {
		s := NewSelection()
		s.Toggle(ix, "docs")
		s.Toggle(ix, "docs/a.md")
		if got := totals(s, ix); got != "2 files, 60 B" {
			t.Errorf("totals = %s", got)
		}
	})
	t.Run("nested folders", func(t *testing.T) {
		s := NewSelection()
		s.Toggle(ix, "docs/img")
		s.Toggle(ix, "docs")
		s.Toggle(ix, "")
		_ = s
		s2 := NewSelection()
		s2.Toggle(ix, "docs/img")
		s2.Toggle(ix, "docs")
		if got := totals(s2, ix); got != "3 files, 70 B" {
			t.Errorf("totals = %s", got)
		}
	})
	t.Run("a parent and a child selected from the other side", func(t *testing.T) {
		s := NewSelection()
		s.Toggle(ix, "src/pkg/p.go")
		s.Toggle(ix, "src/main.go")
		if got := totals(s, ix); got != "2 files, 500 B" {
			t.Fatalf("totals = %s", got)
		}
		if s.State(ix, "src") != SelAll {
			t.Errorf("src = %v: every file in it is selected", s.State(ix, "src"))
		}
		s.Toggle(ix, "src") // now fully selected: clears it
		if got := totals(s, ix); got != "0 files, 0 B" {
			t.Errorf("totals = %s", got)
		}
	})
	t.Run("everything", func(t *testing.T) {
		s := NewSelection()
		for _, p := range []string{"docs", "src", "README.md", "vendor"} {
			s.Toggle(ix, p)
		}
		if got := totals(s, ix); got != "6 files, 670 B" {
			t.Errorf("totals = %s (the submodule adds nothing)", got)
		}
		if got := strings.Join(s.Paths(ix), ","); got != "README.md,docs,src" {
			t.Errorf("Paths = %s", got)
		}
	})
}

func TestPartialFolderTogglesToFullyThenToNone(t *testing.T) {
	ix := selFixture(t, false)
	s := NewSelection()
	s.Toggle(ix, "docs/a.md")
	if s.State(ix, "docs") != SelPartial {
		t.Fatalf("docs = %v", s.State(ix, "docs"))
	}
	s.Toggle(ix, "docs")
	if s.State(ix, "docs") != SelAll || totals(s, ix) != "3 files, 70 B" {
		t.Errorf("partial -> all: %v %s", s.State(ix, "docs"), totals(s, ix))
	}
	s.Toggle(ix, "docs")
	if s.State(ix, "docs") != SelNone || !s.Empty() || len(s.marks) != 0 {
		t.Errorf("all -> none: %v marks %v", s.State(ix, "docs"), s.marks)
	}
}

func TestSubmodulesCannotBeSelected(t *testing.T) {
	ix := selFixture(t, false)
	s := NewSelection()
	s.Toggle(ix, "vendor/lib")
	if !s.Empty() || s.State(ix, "vendor/lib") != SelNone {
		t.Error("a submodule is never downloaded, so it is not selectable")
	}
	s.Toggle(ix, "")
	if len(s.Paths(ix)) == 0 {
		t.Fatal("selecting the root selects its files")
	}
	for _, p := range s.Paths(ix) {
		if strings.HasPrefix(p, "vendor") {
			t.Errorf("Paths includes %s", p)
		}
	}
}

func TestSelectionClear(t *testing.T) {
	ix := selFixture(t, false)
	s := NewSelection()
	s.Toggle(ix, "docs")
	s.Toggle(ix, "src/main.go")
	s.Clear()
	if !s.Empty() || totals(s, ix) != "0 files, 0 B" || len(s.Paths(ix)) != 0 {
		t.Error("Clear deselects everything")
	}
}

func TestSelectionOnALazyTreeCountsWhatIsLoaded(t *testing.T) {
	ix := selFixture(t, true) // only the root is loaded
	if ix.loaded["docs"] || ix.complete[""] || ix.complete["docs"] {
		t.Fatalf("lazy: docs loaded %v, complete %v/%v", ix.loaded["docs"], ix.complete[""], ix.complete["docs"])
	}
	s := NewSelection()
	s.Toggle(ix, "docs") // a folder that is not loaded: one mark, no files fetched
	if s.State(ix, "docs") != SelAll || len(s.marks) != 1 {
		t.Errorf("docs = %v marks %v", s.State(ix, "docs"), s.marks)
	}
	f, _, exact := s.Totals(ix)
	if exact || f != 0 {
		t.Errorf("totals = %d files, exact %v: an unloaded selected folder gives a lower bound", f, exact)
	}
	s.Toggle(ix, "README.md")
	if f, b, exact := s.Totals(ix); f != 1 || b != 100 || exact {
		t.Errorf("totals = %d, %d, exact %v", f, b, exact)
	}
	if got := strings.Join(s.Paths(ix), ","); got != "README.md,docs" {
		t.Errorf("Paths = %s (an unloaded folder is returned as the folder; the download expands it)", got)
	}
	// A fully loaded lazy folder is exact again.
	s2 := NewSelection()
	s2.Toggle(ix, "README.md")
	if _, _, exact := s2.Totals(ix); !exact {
		t.Error("a selection of loaded files alone is exact")
	}
}
