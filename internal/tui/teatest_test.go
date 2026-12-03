package tui

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/exp/teatest/v2"
)

// These run the real Bubble Tea program (renderer, input loop, commands) in a
// virtual terminal, as a final check on top of the deterministic tests above.

// termView accumulates everything the program has printed, so successive waits
// can look for text that was already drawn.
type termView struct {
	t   *testing.T
	tm  *teatest.TestModel
	buf bytes.Buffer
}

func newTermView(t *testing.T, tm *teatest.TestModel) *termView { return &termView{t: t, tm: tm} }

// waitFor blocks until want appears in the (escape-stripped) output.
func (s *termView) waitFor(want string) {
	s.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		b, _ := io.ReadAll(s.tm.Output())
		s.buf.Write(b)
		if strings.Contains(plain(s.buf.String()), want) {
			return
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("%q never appeared. Output so far:\n%s", want, plain(s.buf.String()))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// forget drops what was seen so far, so the next wait only matches new output.
func (s *termView) forget() {
	b, _ := io.ReadAll(s.tm.Output())
	_ = b
	s.buf.Reset()
}

func TestProgramFlowEndToEnd(t *testing.T) {
	f := newFake(t)
	tm := teatest.NewTestModel(t, New(f.opts("")), teatest.WithInitialTermSize(100, 30))
	t.Cleanup(func() { _ = tm.Quit() })

	scr := newTermView(t, tm)
	scr.waitFor("Open a repository")
	scr.waitFor("Not signed in")

	scr.forget()
	tm.Type("o/r")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	scr.waitFor("⎇ main")
	scr.waitFor("README.md")

	tm.Send(tea.KeyPressMsg{Code: 'q', Text: "q"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(5*time.Second))
}

func TestProgramShowsAnInlineError(t *testing.T) {
	f := newFake(t)
	tm := teatest.NewTestModel(t, New(f.opts("tok")), teatest.WithInitialTermSize(100, 30))
	t.Cleanup(func() { _ = tm.Quit() })

	scr := newTermView(t, tm)
	scr.waitFor("Open a repository")
	tm.Type("o/missing")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	scr.waitFor("not found")

	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	tm.WaitFinished(t, teatest.WithFinalTimeout(5*time.Second))
}

func TestProgramBrowseModeAndRecentRepos(t *testing.T) {
	f := newFake(t)
	store := NewRecentFile(t.TempDir() + "/recent.json")
	opts := f.opts("tok")
	opts.Recent = store
	opts.Initial = "o/r/src"
	tm := teatest.NewTestModel(t, New(opts), teatest.WithInitialTermSize(100, 30))
	t.Cleanup(func() { _ = tm.Quit() })

	scr := newTermView(t, tm)
	scr.waitFor("main.go")
	// Going back lists the repository that was just opened.
	scr.forget()
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEscape})
	scr.waitFor("Recent")
	if got := strings.Join(store.List(), ","); got != "o/r" {
		t.Errorf("recent = %q", got)
	}
	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	tm.WaitFinished(t, teatest.WithFinalTimeout(5*time.Second))
}

func TestProgramSelectionAndFilterEndToEnd(t *testing.T) {
	srv := mockupRepo(t)
	opts := Options{Backend: srv.Client("tok"), Initial: "vercel/next.js/examples/with-tailwindcss"}
	tm := teatest.NewTestModel(t, New(opts), teatest.WithInitialTermSize(100, 30))
	t.Cleanup(func() { _ = tm.Quit() })

	scr := newTermView(t, tm)
	scr.waitFor("tailwind.config.ts")
	scr.waitFor("nothing selected")

	// Select the public/ folder (2 files) with the keyboard: down, space.
	tm.Send(tea.KeyPressMsg{Code: tea.KeyDown})
	tm.Send(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	scr.waitFor("2 selected")

	// Filter, pick the first result, jump to it.
	tm.Send(tea.KeyPressMsg{Code: '/', Text: "/"})
	tm.Type("favicon")
	scr.waitFor("1 match")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	scr.waitFor("favicon.ico")

	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	tm.WaitFinished(t, teatest.WithFinalTimeout(5*time.Second))
}

func TestProgramPreviewEndToEnd(t *testing.T) {
	srv := previewRepo(t)
	tm := teatest.NewTestModel(t, New(Options{Backend: srv.Client("tok"), Initial: "o/p"}), teatest.WithInitialTermSize(100, 30))
	t.Cleanup(func() { _ = tm.Quit() })

	scr := newTermView(t, tm)
	scr.waitFor("main.go")
	// Down to main.go (the ninth row): the file is fetched after the debounce and shown.
	for i := 0; i < 8; i++ {
		tm.Send(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	scr.waitFor("package main")
	scr.waitFor("· go")

	// Tab focuses the preview; the arrows then scroll it, and esc gives focus back.
	tm.Send(tea.KeyPressMsg{Code: tea.KeyTab})
	scr.waitFor("scroll")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEscape})
	scr.waitFor("tab")

	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	tm.WaitFinished(t, teatest.WithFinalTimeout(5*time.Second))
}
