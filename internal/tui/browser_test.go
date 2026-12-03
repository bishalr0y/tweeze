package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/bishalr0y/tweeze/internal/github/githubtest"
)

func bigRepo(t *testing.T, n int) *fakeEnv {
	t.Helper()
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "big")
	files := map[string]string{}
	for i := 1; i <= n; i++ {
		files[fmt.Sprintf("file%02d.txt", i)] = strings.Repeat("x", i)
	}
	repo.Commit("main", files)
	return &fakeEnv{srv: srv, repo: repo}
}

func TestBrowserScrollsAndKeepsTheCursorVisible(t *testing.T) {
	f := bigRepo(t, 40)
	opts := f.opts("tok")
	opts.Initial = "o/big"
	d := newDriver(t, opts)
	d.send(tea.WindowSizeMsg{Width: 80, Height: 12})

	d.contains("▸ file01.txt", "40 entries", "(1–")
	d.lacks("file40.txt")

	for i := 0; i < 15; i++ {
		d.key("down")
	}
	d.contains("▸ file16.txt")
	d.lacks("file01.txt") // scrolled away
	v := d.view()
	if strings.Count(v, "▸") != 1 {
		t.Errorf("exactly one row is highlighted:\n%s", v)
	}

	d.key("pgdown")
	d.contains("▸ ")
	d.send(tea.KeyPressMsg{Code: tea.KeyEnd})
	d.contains("▸ file40.txt", "of 40)")
	d.key("down") // stays on the last row
	d.contains("▸ file40.txt")
	d.send(tea.KeyPressMsg{Code: tea.KeyHome})
	d.contains("▸ file01.txt")
	d.key("up") // and the first
	d.contains("▸ file01.txt")
	d.key("j")
	d.contains("▸ file02.txt")
	d.key("k")
	d.contains("▸ file01.txt")
	d.key("pgup")
	d.contains("▸ file01.txt")
}

func TestBrowserResize(t *testing.T) {
	f := bigRepo(t, 40)
	opts := f.opts("")
	opts.Initial = "o/big"
	d := newDriver(t, opts)

	d.send(tea.WindowSizeMsg{Width: 80, Height: 10})
	small := strings.Count(d.view(), "file")
	d.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	large := strings.Count(d.view(), "file")
	if large <= small {
		t.Errorf("a taller window shows more rows (%d vs %d)", large, small)
	}
	// Scroll down, then shrink: the cursor must stay visible.
	for i := 0; i < 30; i++ {
		d.key("down")
	}
	d.send(tea.WindowSizeMsg{Width: 60, Height: 8})
	d.contains("▸ file31.txt")
	// A tiny window never panics or hides the cursor row.
	d.send(tea.WindowSizeMsg{Width: 20, Height: 3})
	d.contains("▸ file31.txt")
}

func TestBrowserEmptyAndSubmoduleAndLazyRepos(t *testing.T) {
	t.Run("an empty directory", func(t *testing.T) {
		srv := githubtest.New(t)
		repo := srv.AddRepo("o", "e")
		repo.Commit("main", map[string]string{"a": "1"})
		repo.Delete("main", "a")
		d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: "o/e"})
		d.contains("o/e @ main", "(empty)")
	})
	t.Run("a submodule is labelled", func(t *testing.T) {
		srv := githubtest.New(t)
		srv.AddRepo("o", "s").Apply("main", githubtest.File("a.txt", "a"), githubtest.Submodule("lib", "1111111111111111111111111111111111111111"))
		d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: "o/s"})
		d.contains("lib", "submodule")
	})
	t.Run("a very large repository says folders load lazily", func(t *testing.T) {
		f := newFake(t)
		f.srv.TruncateTrees(true)
		d := newDriver(t, Options{Backend: f.srv.Client("tok"), Initial: "o/r"})
		d.contains("o/r @ main", "src/", "README.md", "large repository", "load as you open them")
	})
	t.Run("a path inside a lazy repository is preloaded", func(t *testing.T) {
		f := newFake(t)
		f.srv.TruncateTrees(true)
		d := newDriver(t, Options{Backend: f.srv.Client("tok"), Initial: "o/r/src/util"})
		d.contains("/ src / util", "u.go")
	})
}

func TestRootEntriesAreNotMixedWithNestedOnes(t *testing.T) {
	f := newFake(t)
	d := newDriver(t, Options{Backend: f.srv.Client("tok"), Initial: "o/r"})
	d.contains("src/", "docs/")
	d.lacks("main.go", "u.go", "guide.md") // nested files belong to their folders
}

func TestNoColorThemeEmitsNoColorCodes(t *testing.T) {
	colorCode := func(s string) bool {
		for _, marker := range []string{"38;", "48;", "[31m", "[32m", "[33m", "[34m", "[35m", "[36m", "[37m", "[9"} {
			if strings.Contains(s, marker) {
				return true
			}
		}
		return false
	}
	f := newFake(t)
	for _, color := range []bool{false, true} {
		opts := f.opts("") // unauthenticated: the banner and an error use the most styles
		opts.Color = color
		d := newDriver(t, opts)
		d.typeText("o/missing")
		d.key("enter")
		raw := d.m.View().Content
		if got := colorCode(raw); got != color {
			t.Errorf("color=%v: color codes present = %v\n%q", color, got, raw)
		}
		d2 := newDriver(t, Options{Backend: f.srv.Client("tok"), Initial: "o/r", Color: color})
		if got := colorCode(d2.m.View().Content); got != color {
			t.Errorf("browser color=%v: color codes present = %v", color, got)
		}
		if strings.Contains(plain(raw), "\x1b") {
			t.Error("stray escape codes after stripping")
		}
	}
}

func TestViewRequestsTheAlternateScreen(t *testing.T) {
	f := newFake(t)
	v := New(f.opts("tok")).View()
	if !v.AltScreen || v.WindowTitle != "tweeze" {
		t.Errorf("AltScreen=%v title=%q", v.AltScreen, v.WindowTitle)
	}
}

func TestPromptKeepsWorkingAfterResizesAndPaste(t *testing.T) {
	f := newFake(t)
	d := newDriver(t, f.opts("tok"))
	d.send(tea.WindowSizeMsg{Width: 40, Height: 10})
	d.send(tea.PasteMsg{Content: "https://github.com/o/r"})
	d.contains("https://github.com/o/r")
	d.key("enter")
	d.contains("o/r @ main")
}
