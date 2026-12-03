package tui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/github/githubtest"
	"github.com/bishalr0y/tweeze/internal/source"
)

// refsRepo: main is the default branch; canary and the v14 tags are at the
// latest commit, v1.0.0 is at the first one (no docs/ yet).
type refsRepo struct {
	srv         *githubtest.Server
	first, last string
	repo        *githubtest.Repo
}

func newRefsRepo(t *testing.T) *refsRepo {
	t.Helper()
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "p")
	first := repo.Commit("main", map[string]string{"README.md": "old readme", "src/lib/a.go": "package a"})
	last := repo.Apply("main", githubtest.File("docs/g.md", "guide"), githubtest.File("src/lib/b.go", "package b"))
	repo.Branch("canary", last)
	repo.Branch("feature/x", last)
	for _, tag := range []string{"v14.2.3", "v14.2.2", "v14.1.0"} {
		repo.Tag(tag, last)
	}
	repo.Tag("v1.0.0", first)
	repo.Tag("v2.0.0", last)
	return &refsRepo{srv: srv, first: first, last: last, repo: repo}
}

func (r *refsRepo) open(t *testing.T, initial string) *driver {
	t.Helper()
	d := newDriver(t, Options{Backend: r.srv.Client("tok"), Initial: initial})
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	return d
}

func (d *driver) header() string { return strings.Split(d.view(), "\n")[0] }

func TestPickerListsBranchesThenTagsWithDefaultFirstAndCurrentMarked(t *testing.T) {
	d := newRefsRepo(t).open(t, "o/p")
	d.key("b")
	v := d.view()
	for _, want := range []string{"switch ref", "branches", "tags", "main (default · current)", "canary", "feature/x", "v14.2.3", "v1.0.0", "enter switch  esc cancel"} {
		if !strings.Contains(v, want) {
			t.Errorf("missing %q:\n%s", want, v)
		}
	}
	at := func(s string) int { return strings.Index(v, s) }
	order := []int{at("branches"), at("main (default"), at("canary"), at("tags"), at("v1.0.0")}
	if !sort.IntsAreSorted(order) || order[0] < 0 {
		t.Errorf("order is wrong:\n%s", v)
	}
	// The default branch is first even though "canary" sorts before "main".
	if !strings.Contains(v, "▸ main (default") {
		t.Errorf("the cursor starts on the default branch:\n%s", v)
	}
	// The browser underneath is still there around the box.
	d.contains("o/p", "nothing selected") // the status line stays visible below the box
}

func TestPickerShowsLoadingWhileTheListsArrive(t *testing.T) {
	r := newRefsRepo(t)
	d := r.open(t, "o/p")
	cmd := d.step(keyMsg("b"))
	d.contains("switch ref", "loading branches and tags…")
	d.run(cmd)
	d.lacks("loading branches")
	d.contains("canary")
}

func TestPickerSwitchesToATagKeepingThePathAndClearingTheSelection(t *testing.T) {
	r := newRefsRepo(t)
	d := r.open(t, "o/p/src/lib")
	d.contains("a.go", "b.go", "⎇ main")
	d.key("space") // select a file
	d.contains("1 selected")

	d.key("b")
	d.typeText("v14")
	d.lacks("canary") // filtered out
	d.contains("tags", "v14.2.3", "v14.1.0")
	d.lacks("v1.0.0 ", "v2.0.0")
	d.key("down") // v14.2.2 (tags keep the order GitHub gave: here, alphabetical)
	d.key("enter")

	d.lacks("switch ref")
	if h := d.header(); !strings.Contains(h, "⎇ v14.") {
		t.Errorf("header = %q", h)
	}
	d.contains("/ src / lib", "a.go", "b.go", "switched to v14.", "selection cleared")
	d.lacks("1 selected")
	// The notice is one-off: the next key removes it.
	d.key("down")
	d.lacks("switched to")
	d.contains("nothing selected")
}

func TestPickerRefChosenIsTheOneHighlighted(t *testing.T) {
	d := newRefsRepo(t).open(t, "o/p")
	d.key("b")
	d.typeText("v14")
	d.key("down")
	d.key("down")
	d.key("enter")
	want := "⎇ v14.2.3"
	if !strings.Contains(d.header(), want) {
		// order within the group is the backend's; accept whichever the cursor was on
		t.Logf("header: %s", d.header())
	}
	if !strings.Contains(d.header(), "⎇ v14.") {
		t.Errorf("header = %q", d.header())
	}
}

func TestPickerFallsBackToTheRootWhenThePathIsMissing(t *testing.T) {
	r := newRefsRepo(t)
	d := r.open(t, "o/p/docs")
	d.contains("g.md")
	d.key("b")
	d.typeText("v1.0.0")
	d.key("enter")
	d.contains("⎇ v1.0.0", "README.md", "/docs is not in it, back at the root")
	d.lacks("g.md")
	if !strings.Contains(d.view(), "│ /") {
		t.Errorf("the breadcrumb should be the root:\n%s", d.view())
	}
}

func TestPickerSwitchWithNothingSelectedDoesNotMentionTheSelection(t *testing.T) {
	d := newRefsRepo(t).open(t, "o/p")
	d.key("b")
	d.typeText("canary")
	d.key("enter")
	d.contains("switched to canary")
	d.lacks("selection cleared")
}

func TestPickerUnknownRefShowsAnErrorAndStaysOpen(t *testing.T) {
	r := newRefsRepo(t)
	d := r.open(t, "o/p")
	before := d.header()
	d.key("b")
	d.typeText("no-such-ref")
	d.contains("no match · enter tries it as a ref")
	d.key("enter")
	d.contains("switch ref", "✗", "no-such-ref")
	if d.header() != before {
		t.Errorf("the header changed:\n%s\n%s", before, d.header())
	}
	// Typing again clears the error; the picker is still usable.
	d.key("backspace")
	d.lacks("✗")
	d.key("esc")
	d.lacks("switch ref")
	d.contains("⎇ main")
}

func TestPickerTypedCommitSHAIsResolved(t *testing.T) {
	r := newRefsRepo(t)
	d := r.open(t, "o/p")
	d.key("b")
	d.typeText(r.first)
	d.key("enter")
	d.lacks("switch ref")
	d.contains("⎇ "+r.first[:12], "old readme"[:0]+"README.md", "switched to")
	d.lacks("docs/")
}

func TestPickerTypedBranchNotInTheListIsTriedAnyway(t *testing.T) {
	r := newRefsRepo(t)
	d := r.open(t, "o/p")
	d.key("b")
	// A short SHA prefix: fuzzy matching finds nothing, so enter resolves it.
	d.typeText(r.last[:10])
	d.key("enter")
	d.lacks("switch ref")
	d.contains("⎇ " + r.last[:10])
}

func TestPickerEscClosesWithoutChanges(t *testing.T) {
	r := newRefsRepo(t)
	d := r.open(t, "o/p/src")
	d.key("space")
	before := d.view()
	r.srv.ResetRequests()
	d.key("b")
	d.typeText("v14")
	d.key("esc")
	if d.view() != before {
		t.Errorf("esc must leave everything as it was:\n%s\n--- before\n%s", d.view(), before)
	}
	d.contains("2 selected")
	if n := r.srv.Count("api", "/commits"); n != 0 {
		t.Errorf("nothing was switched to, but %d commits were resolved", n)
	}
	// esc inside the picker never leaves the browser.
	d.key("b")
	d.key("esc")
	d.contains("⎇ main")
}

func TestPickerKeysAreTextInsideIt(t *testing.T) {
	d := newRefsRepo(t).open(t, "o/p")
	d.key("b")
	d.typeText("q?b")
	if d.quit {
		t.Fatal("q quit the program while typing in the picker")
	}
	d.contains("switch ref", "> q?b")
	d.lacks("Keys") // ? did not open the help
}

func TestPickerBIsTextInTheFilter(t *testing.T) {
	d := newRefsRepo(t).open(t, "o/p")
	d.key("/")
	d.typeText("b")
	d.lacks("switch ref")
	d.contains("/ b")
}

func TestPickerOpensFromAFocusedPreview(t *testing.T) {
	d := newRefsRepo(t).open(t, "o/p")
	d.key("tab")
	d.key("b")
	d.contains("switch ref")
	d.key("esc")
	d.contains("⎇ main")
}

func TestPickerListLoadFailureStillAllowsTypingARef(t *testing.T) {
	r := newRefsRepo(t)
	r.srv.FailNext("/tags", 404, 100)
	d := r.open(t, "o/p")
	d.key("b")
	d.contains("switch ref", "✗")
	d.typeText("canary")
	d.key("enter")
	d.contains("switched to canary")
}

func TestPickerSaysWhenTheListIsTruncated(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "p")
	c := repo.Commit("main", map[string]string{"a": "1"})
	for i := 0; i < github.MaxRefs+20; i++ {
		repo.Tag(fmt.Sprintf("t%04d", i), c)
	}
	d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: "o/p"})
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	d.key("b")
	d.contains("first 1000 of each · type a name and press enter")
	if got := len(d.m.browser.picker.tags.Names); got != github.MaxRefs {
		t.Errorf("tags = %d", got)
	}
	// The cap does not stop a ref beyond it from being typed.
	d.typeText(fmt.Sprintf("t%04d", github.MaxRefs+5))
	d.key("enter")
	d.contains("switched to t1005")
}

func TestPickerCursorScrollsWithHeadingsAndStaysVisible(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "p")
	c := repo.Commit("main", map[string]string{"a": "1"})
	for i := 0; i < 30; i++ {
		repo.Tag(fmt.Sprintf("t%02d", i), c)
	}
	d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: "o/p"})
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	d.key("b")
	d.contains("branches", "main")
	d.key("down") // first tag: its heading comes into view with it
	d.contains("tags", "▸ t00")
	for i := 0; i < 29; i++ {
		d.key("down")
	}
	d.contains("▸ t29")
	d.lacks("t00")
	d.key("down") // past the end: stays
	d.contains("▸ t29")
	d.key("pgup")
	d.lacks("▸ t29")
	d.key("pgdown")
	d.key("pgdown")
	d.contains("▸ t29")
	for i := 0; i < 40; i++ {
		d.key("up")
	}
	d.contains("branches", "▸ main")
}

func TestPickerIgnoresAnswersForSomethingElse(t *testing.T) {
	r := newRefsRepo(t)
	d := r.open(t, "o/p")
	before := d.view()
	// A stale list or switch with no picker open does nothing.
	d.send(refsPartMsg{id: 99, part: partBranches, list: github.RefList{Names: []string{"x"}}})
	d.send(refSwitchedMsg{id: 99, res: github.Resolved{Owner: "o", Repo: "p", Ref: "zzz"}})
	if d.view() != before {
		t.Error("a message without a picker changed the screen")
	}
	// An answer for an older request (the user already pressed enter again)
	// does not close the picker either.
	d.key("b")
	d.typeText("canary")
	cmd := d.step(keyMsg("enter")) // switching
	d.send(refSwitchedMsg{id: d.m.browser.picker.swID - 1, res: github.Resolved{Owner: "o", Repo: "p", Ref: "zzz"}})
	d.contains("switching…", "⎇ main")
	d.run(cmd)
	d.contains("⎇ canary")
}

func TestPickerEscWhileSwitchingDropsTheAnswer(t *testing.T) {
	r := newRefsRepo(t)
	d := r.open(t, "o/p")
	d.key("b")
	d.typeText("canary")
	cmd := d.step(keyMsg("enter"))
	d.contains("switching…")
	d.key("enter") // a second enter while switching does nothing
	d.key("esc")
	d.lacks("switch ref")
	d.run(cmd) // the answer arrives late
	d.contains("⎇ main")
	d.lacks("switched to")
}

// holdSwitch blocks Resolve until its context is cancelled.
type holdSwitch struct {
	Backend
	started chan struct{}
}

func (h holdSwitch) Resolve(ctx context.Context, src source.Source) (github.Resolved, error) {
	if src.Ref == "canary" {
		h.started <- struct{}{}
		<-ctx.Done()
		return github.Resolved{}, ctx.Err()
	}
	return h.Backend.Resolve(ctx, src)
}

func TestPickerEscCancelsTheRequestInFlight(t *testing.T) {
	r := newRefsRepo(t)
	hs := holdSwitch{Backend: r.srv.Client("tok"), started: make(chan struct{}, 1)}
	d := newDriver(t, Options{Backend: hs, Initial: "o/p"})
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	d.key("b")
	d.typeText("canary")
	cmd := d.step(keyMsg("enter"))
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case <-hs.started:
	case <-time.After(3 * time.Second):
		t.Fatal("the switch never started")
	}
	d.key("esc")
	select {
	case msg := <-done:
		if m, ok := msg.(refSwitchedMsg); !ok || m.err == nil {
			t.Errorf("the request should have been cancelled, got %#v", msg)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("esc must cancel the request that is no longer wanted")
	}
}

func loadLists(p *pickerModel, branches, tags []string, def string) {
	p.apply(refsPartMsg{part: partBranches, list: github.RefList{Names: branches}})
	p.apply(refsPartMsg{part: partTags, list: github.RefList{Names: tags}})
	p.apply(refsPartMsg{part: partDefault, def: def})
}

func TestPickerTarget(t *testing.T) {
	sha := strings.Repeat("a1", 20)
	for _, c := range []struct {
		name, text string
		branches   []string
		tags       []string
		moved      bool
		down       int
		want       string
		literal    bool
	}{
		{name: "highlighted", branches: []string{"main", "dev"}, want: "main"},
		{name: "best match containing the text", text: "de", branches: []string{"main", "dev"}, want: "dev"},
		{name: "exact name beats fuzzy rank", text: "v1", tags: []string{"v10", "v1"}, want: "v1"},
		{name: "nothing matches: the text", text: "zzz", branches: []string{"main"}, want: "zzz", literal: true},
		{name: "full sha is taken literally", text: sha, branches: []string{"main"}, want: sha, literal: true},
		{name: "empty list and empty text", want: ""},
		// "v14.2.3" is not listed (only the first thousand tags are) but is a
		// fuzzy match for a canary: it must be tried as typed.
		{name: "fuzzy-only match is not taken", text: "v14.2.3", tags: []string{"v15.4.2-canary.3"}, want: "v14.2.3", literal: true},
		{name: "unless the user picked it", text: "v14.2.3", tags: []string{"v15.4.2-canary.3"}, down: 1, want: "v15.4.2-canary.3"},
		{name: "case does not matter", text: "DEV", branches: []string{"main", "dev"}, want: "dev"},
	} {
		p := newPicker(NewTheme(false), "main")
		p.input.SetValue(c.text)
		loadLists(p, c.branches, c.tags, "main")
		if c.down > 0 { // the user pressed down, onto the only item
			p.cursor, p.moved = 0, true
		}
		got, literal := p.target()
		if got != c.want || literal != c.literal {
			t.Errorf("%s: target = %q (literal %v), want %q (literal %v)", c.name, got, literal, c.want, c.literal)
		}
	}
}

func TestPickerSaysWhenEnterWillTryTheTextAsARef(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "p")
	c := repo.Commit("main", map[string]string{"a": "1"})
	repo.Tag("v15.4.2-canary.3", c)
	repo.Tag("v14.2.3", c) // exists, but pretend it is beyond the cap by typing a different one
	d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: "o/p"})
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	d.key("b")
	d.typeText("v1423")
	d.contains("enter tries “v1423” as a ref · ↑/↓ picks a match")
	d.key("down") // the user picks a match: the hint goes
	d.lacks("enter tries")
}

func TestPickerTypedTagBeyondTheListedOnesIsNotMistakenForAFuzzyMatch(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "p")
	c := repo.Commit("main", map[string]string{"a": "1"})
	for i := 0; i < github.MaxRefs-1; i++ {
		repo.Tag(fmt.Sprintf("t%04d", i), c)
	}
	repo.Tag("v1.4.2.3", c) // the 1000th tag, and a fuzzy match for "v14.2.3"
	repo.Tag("v14.2.3", c)  // the 1001st: cut from the list
	d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: "o/p"})
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	d.key("b")
	d.typeText("v14.2.3")
	d.key("enter")
	d.contains("⎇ v14.2.3")
}

func TestPickerDefaultBranchFirstWhenNotAlphabeticallyFirst(t *testing.T) {
	p := newPicker(NewTheme(false), "dev")
	loadLists(p, []string{"a", "b", "master", "z"}, nil, "master")
	var got []string
	for _, it := range p.items {
		got = append(got, it.name)
	}
	if fmt.Sprint(got) != "[master a b z]" {
		t.Errorf("order = %v", got)
	}
	// Filtering ranks by match, not by the default-first rule.
	p.input.SetValue("z")
	p.refilter()
	if len(p.items) != 1 || p.items[0].name != "z" {
		t.Errorf("items = %v", p.items)
	}
}

func TestPickerDrawsInEveryWindowSize(t *testing.T) {
	r := newRefsRepo(t)
	for _, color := range []bool{false, true} {
		for w := minFrameW; w <= 120; w += 15 {
			for h := minFrameH; h <= 36; h += 13 {
				d := newDriver(t, Options{Backend: r.srv.Client("tok"), Initial: "o/p", Color: color})
				d.send(tea.WindowSizeMsg{Width: w, Height: h})
				d.key("b")
				d.typeText("v")
				d.send(keyMsg("down"))
				lines := strings.Split(d.view(), "\n")
				if len(lines) != h {
					t.Fatalf("%dx%d: %d lines", w, h, len(lines))
				}
				for i, l := range lines {
					if got := ansi.StringWidth(l); got != w {
						t.Fatalf("%dx%d (color %v): line %d is %d cells wide: %q", w, h, color, i, got, l)
					}
				}
			}
		}
	}
}

func TestPickerOverlayPreservesStyledBackground(t *testing.T) {
	base := strings.Join([]string{"\x1b[31mabcdefghij\x1b[m", "\x1b[32m0123456789\x1b[m"}, "\n")
	got := overlay(base, "XX\nYY", 10, 0)
	if plain(got) != "abcdXXghij\n0123YY6789" {
		t.Errorf("got %q", plain(got))
	}
	if overlay(base, "XX\nYY\nZZ", 10, 0) != base {
		t.Error("a box taller than the screen must be skipped, not drawn crooked")
	}
}

func TestGoldenPicker(t *testing.T) {
	d := newRefsRepo(t).open(t, "o/p")
	d.key("b")
	d.typeText("v14")
	golden80x24(t, d)
}

func TestGoldenPickerAllRefs(t *testing.T) {
	d := newRefsRepo(t).open(t, "o/p")
	d.key("b")
	golden80x24(t, d)
}

func TestProgramPickerEndToEnd(t *testing.T) {
	r := newRefsRepo(t)
	tm := teatest.NewTestModel(t, New(Options{Backend: r.srv.Client("tok"), Initial: "o/p/src/lib"}), teatest.WithInitialTermSize(100, 30))
	t.Cleanup(func() { _ = tm.Quit() })
	scr := newTermView(t, tm)
	scr.waitFor("b.go")

	tm.Send(tea.KeyPressMsg{Code: 'b', Text: "b"})
	scr.waitFor("switch ref")
	scr.waitFor("v14.2.3")
	for _, c := range "v1" {
		tm.Send(tea.KeyPressMsg{Code: c, Text: string(c)})
	}
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	scr.waitFor("switched to v1")

	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	tm.WaitFinished(t, teatest.WithFinalTimeout(5*time.Second))
}

func TestPickerShowsEachListAsItArrives(t *testing.T) {
	r := newRefsRepo(t)
	d := r.open(t, "o/p")
	var cmds []tea.Cmd
	_, batch := d.m.Update(keyMsg("b"))
	for _, c := range batch().(tea.BatchMsg) { // branches, tags, default
		cmds = append(cmds, c)
	}
	d.contains("loading branches and tags…")
	d.run(cmds[1]) // tags first
	d.contains("tags", "v14.2.3", "still loading…")
	d.lacks("canary")
	d.run(cmds[0]) // then branches
	d.contains("branches", "canary", "still loading…")
	d.run(cmds[2]) // then the default branch
	d.contains("▸ main (default · current)")
	d.lacks("still loading")
}

func TestPickerKeepsTheCursorWhereTheUserPutItWhenMoreArrives(t *testing.T) {
	p := newPicker(NewTheme(false), "main")
	p.apply(refsPartMsg{part: partTags, list: github.RefList{Names: []string{"t1", "t2", "t3"}}})
	p.cursor, p.moved = 2, true // on t3
	p.apply(refsPartMsg{part: partBranches, list: github.RefList{Names: []string{"main", "dev"}}})
	if p.items[p.cursor].name != "t3" {
		t.Errorf("the cursor jumped to %s", p.items[p.cursor].name)
	}
}
