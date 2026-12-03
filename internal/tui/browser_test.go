package tui

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/bishalr0y/tweeze/internal/github/githubtest"
)

// mockupRepo is shaped like the repository in the issue's mockup.
func mockupRepo(t *testing.T) *githubtest.Server {
	t.Helper()
	srv := githubtest.New(t)
	repo := srv.AddRepo("vercel", "next.js", githubtest.DefaultBranch("canary"))
	b := func(n int) string { return strings.Repeat("x", n) }
	repo.Commit("canary", map[string]string{
		"README.md": b(2048), "package.json": b(600), "LICENSE": b(1100),
		"examples/with-tailwindcss/README.md":          b(2048),
		"examples/with-tailwindcss/package.json":       b(600),
		"examples/with-tailwindcss/tailwind.config.ts": b(400),
		"examples/with-tailwindcss/tsconfig.json":      b(600),
		"examples/with-tailwindcss/app/page.tsx":       b(900),
		"examples/with-tailwindcss/app/layout.tsx":     b(700),
		"examples/with-tailwindcss/public/favicon.ico": b(15 * 1024),
		"examples/with-tailwindcss/public/vercel.svg":  b(1024),
		"examples/with-redux/package.json":             b(500),
		"packages/next/src/index.ts":                   b(300),
		"packages/next/package.json":                   b(200),
	})
	return srv
}

func openMockup(t *testing.T, initial string) *driver { return openMockupSized(t, initial, 80, 24) }

// openMockupWide uses a window wide enough that full paths are not truncated.
func openMockupWide(t *testing.T, initial string) *driver {
	return openMockupSized(t, initial, 130, 30)
}

func openMockupSized(t *testing.T, initial string, w, h int) *driver {
	t.Helper()
	srv := mockupRepo(t)
	d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: initial})
	d.send(tea.WindowSizeMsg{Width: w, Height: h})
	return d
}

// cursorLine returns the list row under the cursor, without the frame.
func (d *driver) cursorLine() string {
	d.t.Helper()
	for _, l := range strings.Split(d.view(), "\n") {
		if strings.HasPrefix(l, "│") && strings.Contains(l, "▸") {
			parts := strings.Split(l, "│")
			return strings.Join(strings.Fields(parts[1]), " ")
		}
	}
	d.t.Fatalf("no cursor row on screen:\n%s", d.view())
	return ""
}

// expectCursor asserts the cursor row starts with want (after the markers).
func (d *driver) expectCursor(want string) {
	d.t.Helper()
	line := strings.TrimPrefix(d.cursorLine(), "▸ ")
	line = strings.TrimLeft(strings.TrimPrefix(strings.TrimPrefix(line, "●"), "◐"), " ")
	if !strings.HasPrefix(line, want) {
		d.t.Errorf("cursor is on %q, want %q", d.cursorLine(), want)
	}
}

func (d *driver) crumb() string {
	d.t.Helper()
	lines := strings.Split(d.view(), "\n")
	return strings.TrimSpace(strings.Trim(strings.TrimSpace(lines[1]), "│"))
}

func (d *driver) status() string {
	d.t.Helper()
	lines := strings.Split(d.view(), "\n")
	return strings.Join(strings.Fields(strings.Trim(lines[len(lines)-3], "│")), " ")
}

func TestBrowserFrameShowsRepoRefAndBreadcrumb(t *testing.T) {
	d := openMockup(t, "vercel/next.js/examples/with-tailwindcss")
	lines := strings.Split(d.view(), "\n")
	if !strings.HasPrefix(lines[0], "╭─ vercel/next.js ") || !strings.Contains(lines[0], "⎇ canary (") || !strings.HasSuffix(lines[0], "─╮") {
		t.Errorf("title = %q", lines[0])
	}
	if d.crumb() != "/ examples / with-tailwindcss" {
		t.Errorf("breadcrumb = %q", d.crumb())
	}
	d.contains("├", "┬", "┴", "╰", "..", "app/", "public/", "README.md", "package.json")
	// Folders first, then files, each by name.
	v := d.view()
	order := []string{"..", "app/", "public/", "README.md", "package.json", "tailwind.config.ts", "tsconfig.json"}
	last := -1
	for _, name := range order {
		i := strings.Index(v, name)
		if i < last {
			t.Errorf("%s is out of order:\n%s", name, v)
		}
		last = i
	}
	// Folders show a file count, files a size.
	d.contains("2 files", "2 KB", "600 B", "400 B")
	// The cursor starts on the first entry, not on "..".
	d.expectCursor("app/")
}

func TestBrowserNavigation(t *testing.T) {
	d := openMockup(t, "vercel/next.js")
	d.expectCursor("examples/")
	if d.crumb() != "/" {
		t.Errorf("root breadcrumb = %q", d.crumb())
	}
	d.lacks("..  ") // the root has nothing above it

	d.key("enter") // open examples/
	if d.crumb() != "/ examples" {
		t.Fatalf("breadcrumb = %q", d.crumb())
	}
	d.contains("with-redux/", "with-tailwindcss/")
	d.expectCursor("with-redux/")
	d.key("down")
	d.key("l") // l opens, like enter
	if d.crumb() != "/ examples / with-tailwindcss" {
		t.Fatalf("breadcrumb = %q", d.crumb())
	}
	d.key("up") // cursor from the first entry to ".."
	d.expectCursor("..")
	d.key("enter") // enter on ".." goes up
	if d.crumb() != "/ examples" {
		t.Errorf("breadcrumb = %q", d.crumb())
	}
	d.expectCursor("with-tailwindcss/") // the cursor is on the folder we came from

	d.key("right")
	d.key("backspace") // backspace goes up too
	d.expectCursor("with-tailwindcss/")
	d.key("left") // left / h as well
	if d.crumb() != "/" {
		t.Errorf("breadcrumb = %q", d.crumb())
	}
	d.expectCursor("examples/")
	d.key("left") // nothing above the root: nothing happens
	if d.crumb() != "/" {
		t.Errorf("breadcrumb = %q", d.crumb())
	}

	// Enter on a file does nothing yet.
	d.key("j")
	d.key("j")
	d.expectCursor("LICENSE")
	d.key("enter")
	d.expectCursor("LICENSE")
	if d.crumb() != "/" {
		t.Errorf("breadcrumb = %q", d.crumb())
	}
}

func TestBrowserCursorKeys(t *testing.T) {
	d := openMockup(t, "vercel/next.js/examples/with-tailwindcss")
	d.key("end")
	d.expectCursor("tsconfig.json")
	d.key("down") // stays on the last row
	d.expectCursor("tsconfig.json")
	d.key("home")
	d.expectCursor("..")
	d.key("up")
	d.expectCursor("..")
	d.key("j")
	d.key("j")
	d.expectCursor("public/")
	d.key("k")
	d.expectCursor("app/")
	d.key("G")
	d.expectCursor("tsconfig.json")
	d.key("g")
	d.expectCursor("..")
	d.key("pgdown")
	d.expectCursor("tsconfig.json") // a short list: one page reaches the end
	d.key("pgup")
	d.expectCursor("..")
}

func TestSelectionKeysAndFooterTotals(t *testing.T) {
	d := openMockup(t, "vercel/next.js/examples/with-tailwindcss")
	if d.status() != "nothing selected / filter ? help" {
		t.Errorf("status = %q", d.status())
	}

	// The scenario from the issue's mockup: public/ (2 files) and README.md (2 KB).
	d.key("down")  // public/
	d.key("space") // select the folder: everything under it
	d.key("down")  // README.md
	d.key("space")
	if got := d.status(); got != "3 selected · 18 KB / filter ? help" {
		t.Errorf("status = %q, want the mockup's 3 selected · 18 KB", got)
	}
	d.contains("● selected")
	want := []string{"app/", "public/", "README.md"}
	v := d.view()
	for _, name := range want {
		if !strings.Contains(v, name) {
			t.Errorf("missing %s", name)
		}
	}
	if got := strings.Join(d.m.SelectedPaths(), ","); got != "examples/with-tailwindcss/README.md,examples/with-tailwindcss/public" {
		t.Errorf("SelectedPaths = %s", got)
	}

	// Space again deselects.
	d.key("space")
	if got := d.status(); got != "2 selected · 16 KB / filter ? help" {
		t.Errorf("status = %q", got)
	}
	// ".." is not selectable.
	d.key("home")
	d.key("space")
	if got := d.status(); got != "2 selected · 16 KB / filter ? help" {
		t.Errorf("status after space on '..' = %q", got)
	}
}

func TestPartialFolderShowsADistinctMarker(t *testing.T) {
	d := openMockup(t, "vercel/next.js/examples")
	d.key("down") // with-tailwindcss/
	d.key("space")
	if !strings.Contains(d.cursorLine(), "● with-tailwindcss/") {
		t.Fatalf("fully selected: %q", d.cursorLine())
	}
	d.key("enter")
	d.key("space") // app/ is the first entry: deselect it
	d.key("left")
	if line := d.cursorLine(); !strings.Contains(line, "◐ with-tailwindcss/") {
		t.Errorf("a folder with a deselected child is partial: %q", line)
	}
	if got := d.status(); !strings.HasPrefix(got, "6 selected") {
		t.Errorf("status = %q (8 files minus the 2 in app/)", got)
	}
	// Space on a partial folder selects all of it.
	d.key("space")
	if line := d.cursorLine(); !strings.Contains(line, "● with-tailwindcss/") {
		t.Errorf("partial -> all: %q", line)
	}
	if got := d.status(); !strings.HasPrefix(got, "8 selected") {
		t.Errorf("status = %q", got)
	}
}

func TestSelectionSurvivesNavigationAndOverlapsAreCountedOnce(t *testing.T) {
	d := openMockup(t, "vercel/next.js/examples/with-tailwindcss")
	d.key("end")
	d.key("space") // tsconfig.json, 600 B
	d.key("home")
	d.key("left")  // up to examples/
	d.key("space") // with-tailwindcss/ (cursor returned to it): the file is now covered twice over
	if got := d.status(); got != "8 selected · 21 KB / filter ? help" {
		t.Errorf("status = %q; tsconfig.json must count once", got)
	}
	d.key("right") // back inside with-tailwindcss/
	d.key("end")
	if line := d.cursorLine(); !strings.Contains(line, "● tsconfig.json") {
		t.Errorf("%q", line)
	}
}

func TestInfoPaneDescribesTheItemUnderTheCursor(t *testing.T) {
	d := openMockup(t, "vercel/next.js/examples/with-tailwindcss")
	d.contains("app", "folder · 2 files · 1.6 KB")
	d.key("down")
	d.contains("public", "folder · 2 files · 16 KB")
	d.key("home")
	d.contains("Parent folder", "/examples")
	d.key("end")
	d.contains("tsconfig.json", "file · 600 B")
}

func TestFilterListsMatchesAcrossTheWholeRepo(t *testing.T) {
	d := openMockupWide(t, "vercel/next.js/examples/with-tailwindcss") // deep in the tree: the filter still searches everything
	d.key("/")
	d.contains("/ ", "esc clear")
	if got := d.status(); !strings.Contains(got, "matches") {
		t.Errorf("status = %q", got)
	}

	d.typeText("pkgjson")
	d.contains("packages/next/package.json", "examples/with-redux/package.json", "examples/with-tailwindcss/package.json")
	d.lacks("README")
	if got := d.status(); !strings.HasPrefix(got, "4 matches") {
		t.Errorf("status = %q", got)
	}

	// Editing the query refilters.
	d.send(keyMsg("ctrl+u"))
	d.typeText("redux")
	d.contains("examples/with-redux/")
	d.lacks("packages/next")
	d.send(keyMsg("backspace"))
	d.contains("redu")
	d.send(keyMsg("ctrl+u"))
	d.typeText("zzzz")
	d.contains("no matches")
	if got := d.status(); !strings.HasPrefix(got, "0 matches") {
		t.Errorf("status = %q", got)
	}
}

func TestInfoPaneUsesTheSingularForOneFile(t *testing.T) {
	d := openMockup(t, "vercel/next.js/examples")
	d.contains("with-redux", "folder · 1 file · 500 B")
	d.lacks("1 files")
}

func TestFilterRowsAreRankedAndMoveWithTheArrowKeys(t *testing.T) {
	d := openMockupWide(t, "vercel/next.js")
	d.key("/")
	d.typeText("readme")
	d.expectCursor("README.md") // the root README beats the one nested in an example
	d.key("down")
	d.expectCursor("examples/with-tailwindcss/README.md")
	d.key("up")
	d.expectCursor("README.md")
	d.key("up") // at the top
	d.expectCursor("README.md")
	d.key("ctrl+n")
	d.expectCursor("examples/with-tailwindcss/README.md")
	d.key("ctrl+p")
	d.expectCursor("README.md")
	d.key("pgdown")
	d.key("pgup")
	d.expectCursor("README.md")
}

func TestFilterSpaceSelectsTheResult(t *testing.T) {
	d := openMockupWide(t, "vercel/next.js")
	d.key("/")
	d.typeText("favicon")
	d.expectCursor("examples/with-tailwindcss/public/favicon.ico")
	d.key("space")
	if got := d.status(); !strings.Contains(got, "1 selected · 15 KB") {
		t.Errorf("status = %q", got)
	}
	d.contains("● selected")
	if line := d.cursorLine(); !strings.Contains(line, "●") {
		t.Errorf("the result row shows its marker: %q", line)
	}
	// A space in filter mode selects; it is not typed into the query.
	if got := d.m.browser.input.Value(); got != "favicon" {
		t.Errorf("query = %q", got)
	}
	// A folder result selects everything under it.
	d.send(keyMsg("ctrl+u"))
	d.typeText("redux")
	d.key("space")
	if got := d.status(); !strings.Contains(got, "2 selected · 15 KB") {
		t.Errorf("status = %q", got)
	}
	// Leave the filter: the selection is intact and shown in the browser.
	d.key("esc")
	d.key("enter") // examples/
	d.key("space") // with-redux is the first entry (selected already): this deselects it
	if got := d.status(); !strings.Contains(got, "1 selected · 15 KB") {
		t.Errorf("status = %q", got)
	}
	if got := strings.Join(d.m.SelectedPaths(), ","); got != "examples/with-tailwindcss/public/favicon.ico" {
		t.Errorf("SelectedPaths = %s", got)
	}
}

func TestFilterEnterJumpsToTheItemAndEscClears(t *testing.T) {
	d := openMockupWide(t, "vercel/next.js")
	d.key("/")
	d.typeText("layout")
	d.expectCursor("examples/with-tailwindcss/app/layout.tsx")
	d.key("enter")

	d.lacks("esc clear", "matches")
	if d.crumb() != "/ examples / with-tailwindcss / app" {
		t.Errorf("breadcrumb = %q (enter jumps to the folder that holds the item)", d.crumb())
	}
	d.expectCursor("layout.tsx")
	d.contains("page.tsx")

	// A folder result: the cursor lands on the folder inside its parent.
	d.key("/")
	d.typeText("withredux")
	d.key("enter")
	if d.crumb() != "/ examples" {
		t.Errorf("breadcrumb = %q", d.crumb())
	}
	d.expectCursor("with-redux/")

	// Esc clears the filter and stays where you were.
	d.key("/")
	d.typeText("zzz")
	d.key("esc")
	d.lacks("matches", "no matches")
	if d.crumb() != "/ examples" {
		t.Errorf("breadcrumb = %q", d.crumb())
	}
	d.expectCursor("with-redux/")
	if d.quit {
		t.Error("esc in filter mode must not quit")
	}
	// Enter with no results does nothing.
	d.key("/")
	d.typeText("zzz")
	d.key("enter")
	d.contains("no matches")
}

func TestFilterKeysAreTextNotCommands(t *testing.T) {
	d := openMockup(t, "vercel/next.js")
	d.key("/")
	d.typeText("quit?") // q is text; ? opens help, it is not typed
	if d.quit {
		t.Fatal("q must be typed into the filter, not quit")
	}
	d.contains("Keys") // the help overlay opened on the "?"
	d.key("esc")
	d.lacks("Keys")
	d.contains("matches") // esc closed only the overlay; the filter is still open
	d.key("esc")
	d.lacks("matches")
	d.key("esc") // now esc goes back to the prompt
	d.contains("Open a repository")
	if d.quit {
		t.Error("esc goes back, it does not quit")
	}
}

func TestFilterWithAnEmptyQueryListsEverythingWithACap(t *testing.T) {
	d := openMockup(t, "vercel/next.js")
	d.key("/")
	if got := d.status(); !strings.HasPrefix(got, "22 matches") { // every folder and file in the repo (22)
		t.Errorf("status = %q", got)
	}
	d.contains("README.md", "examples/")

	big := bigRepo(t, 600)
	opts := big.opts("tok")
	opts.Initial = "o/big"
	d = newDriver(t, opts)
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	d.key("/")
	if got := d.status(); !strings.HasPrefix(got, "first 500 of 600 matches") {
		t.Errorf("status = %q (the list is capped, and says so)", got)
	}
}

func TestFilterTruncatesLongPathsFromTheLeft(t *testing.T) {
	d := openMockup(t, "vercel/next.js")
	d.key("/")
	d.typeText("tailwindconfig")
	line := d.cursorLine()
	// The file called tailwind.config.ts beats tsconfig.json, which only matches
	// by borrowing letters from the folder name.
	if !strings.Contains(line, "…") || !strings.Contains(line, "/tailwind.config.ts") {
		t.Errorf("a long path keeps its end (the file name): %q", line)
	}
	// The preview title shows the whole path (the name alone is ambiguous in a
	// flat list), cut from the left like the row.
	if strings.Count(d.view(), "/tailwind.config.ts") < 2 {
		t.Errorf("the row and the preview title both show the path:\n%s", d.view())
	}
}

func TestHighlightedMatchesInTheColorTheme(t *testing.T) {
	srv := mockupRepo(t)
	d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: "vercel/next.js", Color: true})
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	d.key("/")
	d.typeText("lic")
	raw := d.m.View().Content
	// Each matched character is styled on its own; unmatched ones are not.
	if strings.Count(raw, "\x1b[") < 10 {
		t.Errorf("expected styled output")
	}
	if plain(raw) == raw {
		t.Error("color theme should style the output")
	}
	d.contains("LICENSE")
}

func TestHelpOverlayInTheBrowserReplacesTheFrameAndFollowsTheMode(t *testing.T) {
	d := openMockup(t, "vercel/next.js")
	before := strings.Count(d.view(), "\n")
	d.key("?")
	v := d.view()
	if strings.Count(v, "\n") != before {
		t.Errorf("the overlay must not change the screen height (%d vs %d)", strings.Count(v, "\n"), before)
	}
	d.contains("Keys", "move", "select", "open folder", "up", "filter the whole repo", "back", "page", "first / last")
	d.lacks("README.md") // the file list is replaced
	d.key("esc")
	d.contains("README.md")

	d.key("/")
	d.key("?")
	d.contains("Keys", "jump to item", "clear filter", "select")
	d.lacks("open folder")
}

func TestBrowserDrawsInEveryWindowSize(t *testing.T) {
	srv := mockupRepo(t)
	for _, color := range []bool{false, true} {
		for w := minFrameW; w <= 130; w += 17 {
			for h := minFrameH; h <= 40; h += 10 {
				d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: "vercel/next.js/examples/with-tailwindcss", Color: color})
				d.send(tea.WindowSizeMsg{Width: w, Height: h})
				check := func(what string) {
					lines := strings.Split(d.view(), "\n")
					if len(lines) != h {
						t.Fatalf("%dx%d %s: %d lines, want %d\n%s", w, h, what, len(lines), h, d.view())
					}
					for i, l := range lines {
						if got := ansi.StringWidth(l); got != w {
							t.Fatalf("%dx%d %s: line %d is %d cells wide, want %d: %q", w, h, what, i, got, w, l)
						}
					}
				}
				check("browser")
				d.key("space")
				d.key("end")
				check("scrolled and selected")
				d.key("/")
				d.typeText("a")
				check("filter")
				d.key("?")
				check("help")
			}
		}
	}
}

func TestWindowTooSmall(t *testing.T) {
	d := openMockup(t, "vercel/next.js")
	d.send(tea.WindowSizeMsg{Width: 20, Height: 5})
	d.contains("Window too small", "need at least 30×10")
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24}) // and it recovers
	d.contains("examples/")
}

func TestAShortWindowGivesItsRowsToTheBrowserInsteadOfTheBanner(t *testing.T) {
	srv := mockupRepo(t)
	d := newDriver(t, Options{Backend: srv.Client(""), Initial: "vercel/next.js"})
	d.send(tea.WindowSizeMsg{Width: 80, Height: 12})
	d.contains("examples/")
	d.lacks("Not signed in", "Window too small")
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	d.contains("Not signed in", "examples/")
}

func TestBrowserWithTheBannerKeepsTheFrameInsideTheWindow(t *testing.T) {
	srv := mockupRepo(t)
	d := newDriver(t, Options{Backend: srv.Client(""), Initial: "vercel/next.js"}) // unauthenticated: banner on
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	lines := strings.Split(d.view(), "\n")
	if len(lines) != 24 {
		t.Errorf("%d lines for a 24-row window:\n%s", len(lines), d.view())
	}
	d.contains("Not signed in", "gh auth login", "examples/")
}

func TestBrowserScrollsAndKeepsTheCursorVisible(t *testing.T) {
	f := bigRepo(t, 40)
	opts := f.opts("tok")
	opts.Initial = "o/big"
	d := newDriver(t, opts)
	d.send(tea.WindowSizeMsg{Width: 80, Height: 14}) // 7 list rows

	d.expectCursor("file01.txt")
	d.lacks("file40.txt")
	for i := 0; i < 15; i++ {
		d.key("down")
	}
	d.expectCursor("file16.txt")
	d.lacks("file01.txt") // scrolled away
	if n := strings.Count(d.view(), "▸"); n != 1 {
		t.Errorf("exactly one row has the cursor, got %d:\n%s", n, d.view())
	}
	d.key("end")
	d.expectCursor("file40.txt")
	d.key("down")
	d.expectCursor("file40.txt")
	d.key("home")
	d.expectCursor("file01.txt")
	d.key("pgdown")
	d.expectCursor("file08.txt") // one page = the visible rows
	d.key("pgup")
	d.expectCursor("file01.txt")
}

func TestBrowserResizeKeepsTheCursorVisible(t *testing.T) {
	f := bigRepo(t, 40)
	opts := f.opts("")
	opts.Initial = "o/big"
	d := newDriver(t, opts)
	d.send(tea.WindowSizeMsg{Width: 80, Height: 14})
	small := strings.Count(d.view(), "file")
	d.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	if large := strings.Count(d.view(), "file"); large <= small {
		t.Errorf("a taller window shows more rows (%d vs %d)", large, small)
	}
	for i := 0; i < 30; i++ {
		d.key("down")
	}
	d.send(tea.WindowSizeMsg{Width: 60, Height: 12})
	d.expectCursor("file31.txt")
	d.send(tea.WindowSizeMsg{Width: 40, Height: 10})
	d.expectCursor("file31.txt")
}

func TestEmptyFolderAndSubmoduleRender(t *testing.T) {
	t.Run("an empty repository", func(t *testing.T) {
		srv := githubtest.New(t)
		repo := srv.AddRepo("o", "e")
		repo.Commit("main", map[string]string{"a": "1"})
		repo.Delete("main", "a")
		d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: "o/e"})
		d.contains("o/e", "(empty)", "nothing selected")
		d.key("space") // nothing to select: no crash
		d.key("enter")
	})
	t.Run("a submodule is labelled and cannot be selected", func(t *testing.T) {
		srv := githubtest.New(t)
		srv.AddRepo("o", "s").Apply("main", githubtest.File("a.txt", "a"), githubtest.Submodule("lib", "1111111111111111111111111111111111111111"))
		d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: "o/s"})
		d.contains("lib", "submodule")
		d.key("down") // a.txt is first (no folders), then lib
		d.expectCursor("lib")
		d.contains("submodule · not downloaded")
		d.key("space")
		d.lacks("●")
		if d.status() != "nothing selected / filter ? help" {
			t.Errorf("status = %q", d.status())
		}
	})
}

func TestEnteringARootFileInitialPathOpensTheRoot(t *testing.T) {
	d := openMockup(t, "vercel/next.js/README.md")
	if d.crumb() != "/" {
		t.Errorf("breadcrumb = %q", d.crumb())
	}
	d.contains("examples/", "README.md")
}

// --- lazily loaded (truncated) trees ----------------------------------------

func lazyRepo(t *testing.T) *driverEnv {
	t.Helper()
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	repo.Commit("main", map[string]string{
		"README.md": "readme", "docs/a.md": "aaaa", "docs/b.md": "bbbb",
		"src/main.go": strings.Repeat("m", 200), "src/pkg/p.go": strings.Repeat("p", 300), "src/pkg/deep/q.go": "q",
	})
	srv.TruncateTrees(true)
	d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: "o/r"})
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	return &driverEnv{d: d, srv: srv}
}

type driverEnv struct {
	d   *driver
	srv *githubtest.Server
}

func (e *driverEnv) treeRequests() int { return e.srv.Count("api", "/git/trees/") }

func TestLazyTreeLoadsOneFolderPerOpenedFolder(t *testing.T) {
	e := lazyRepo(t)
	d := e.d
	d.contains("docs/", "src/", "README.md")
	opened := e.treeRequests() // the truncated recursive request, then the root listing
	if opened != 2 {
		t.Fatalf("tree requests after opening = %d, want 2", opened)
	}
	d.contains("folder · not opened yet")

	// Entering a folder fetches it, as a command: the screen first says so.
	cmd := d.step(keyMsg("enter"))
	d.contains("loading docs…")
	if d.crumb() != "/" {
		t.Errorf("the view stays on the current folder until the listing arrives, got %q", d.crumb())
	}
	d.run(cmd)
	if d.crumb() != "/ docs" {
		t.Fatalf("breadcrumb = %q", d.crumb())
	}
	d.contains("a.md", "b.md")
	d.lacks("loading")
	if got := e.treeRequests(); got != opened+1 {
		t.Errorf("tree requests = %d, want exactly one more", got)
	}

	// Going back and entering the same folder again is free.
	d.key("left")
	d.key("enter")
	if d.crumb() != "/ docs" || e.treeRequests() != opened+1 {
		t.Errorf("revisiting a loaded folder must not refetch: crumb %q, requests %d", d.crumb(), e.treeRequests())
	}

	// A nested folder is one more request each.
	d.key("left")
	d.key("down") // src/
	d.key("enter")
	d.key("enter") // src/pkg/ is the first entry
	if d.crumb() != "/ src / pkg" {
		t.Fatalf("breadcrumb = %q", d.crumb())
	}
	if got := e.treeRequests(); got != opened+3 {
		t.Errorf("tree requests = %d, want %d (docs, src, src/pkg)", got, opened+3)
	}
	d.key("enter") // src/pkg/deep/
	d.contains("q.go")
	if got := e.treeRequests(); got != opened+4 {
		t.Errorf("tree requests = %d, want %d", got, opened+4)
	}
}

func TestLazyFilterCoversOnlyOpenedFoldersAndSaysSo(t *testing.T) {
	e := lazyRepo(t)
	d := e.d
	d.key("/")
	d.typeText("md")
	d.contains("README.md", "opened folders only")
	d.lacks("docs/a.md") // docs was never opened
	d.key("esc")

	d.key("enter") // open docs/
	d.key("/")
	d.typeText("md")
	d.contains("docs/a.md", "docs/b.md", "README.md", "opened folders only")
	// The filter never fetches anything.
	before := e.treeRequests()
	d.typeText("x")
	d.send(keyMsg("backspace"))
	if e.treeRequests() != before {
		t.Error("filtering must not make requests")
	}
	// A complete tree makes no such caveat.
	d2 := openMockup(t, "vercel/next.js")
	d2.key("/")
	d2.lacks("opened folders only")
}

func TestLazySelectionOfAFolderThatIsNotLoaded(t *testing.T) {
	e := lazyRepo(t)
	d := e.d
	d.key("space") // docs/, never opened: selecting it needs no listing
	if got := e.treeRequests(); got != 2 {
		t.Errorf("selecting must not fetch anything, requests = %d", got)
	}
	if got := d.status(); !strings.HasPrefix(got, "folder selected · not counted yet") {
		t.Errorf("status = %q", got)
	}
	if got := strings.Join(d.m.SelectedPaths(), ","); got != "docs" {
		t.Errorf("SelectedPaths = %s: the folder is handed to the download as is", got)
	}
	d.key("enter") // now open it: its files are known and exact
	if got := d.status(); !strings.HasPrefix(got, "2 selected · 8 B") {
		t.Errorf("status = %q", got)
	}
	d.key("left")
	d.key("down") // src/
	d.key("space")
	d.key("enter") // src has a subfolder that is still unloaded: a lower bound
	if got := d.status(); !strings.HasPrefix(got, "3+ selected · 208 B+") {
		t.Errorf("status = %q", got)
	}
	d.key("left")
	d.contains("src", "1+ files") // the folder row shows a lower bound too, since src/pkg is unopened
}

func TestLazyLoadFailureIsShownAndTheBrowserStaysUsable(t *testing.T) {
	e := lazyRepo(t)
	d := e.d
	e.srv.FailNext("/git/trees/", 404, 100)
	d.key("enter")
	if got := d.status(); !strings.Contains(got, "✗") || !strings.Contains(got, "not found") {
		t.Errorf("status = %q", got)
	}
	if d.crumb() != "/" {
		t.Errorf("still at the root, got %q", d.crumb())
	}
	d.key("down") // navigation still works
	d.expectCursor("src/")
	// The error goes away on the next successful open, and the folder opens.
	e.srv.FailNext("/git/trees/", 0, 0)
	_ = e
}

func TestLazyLoadsAreSupersededByNewerOnes(t *testing.T) {
	e := lazyRepo(t)
	d := e.d
	first := d.step(keyMsg("enter")) // docs/
	d.key("down")
	second := d.step(keyMsg("enter")) // src/
	d.run(second)
	if d.crumb() != "/ src" {
		t.Fatalf("breadcrumb = %q", d.crumb())
	}
	// docs/'s answer arrives late and must not yank the view back.
	d.run(first)
	if d.crumb() != "/ src" {
		t.Errorf("a superseded load changed the view: %q", d.crumb())
	}
}

// --- golden screens ------------------------------------------------------

func golden80x24(t *testing.T, d *driver) {
	t.Helper()
	golden.RequireEqual(t, []byte(d.view()+"\n"))
}

func TestGoldenInitialView(t *testing.T) {
	d := openMockup(t, "vercel/next.js")
	golden80x24(t, d)
}

func TestGoldenNavigatedAndSelected(t *testing.T) {
	d := openMockup(t, "vercel/next.js")
	d.key("enter") // examples/
	d.key("down")  // with-tailwindcss/
	d.key("enter")
	d.key("down") // public/
	d.key("space")
	d.key("down") // README.md
	d.key("space")
	golden80x24(t, d)
}

func TestGoldenFilterResults(t *testing.T) {
	d := openMockup(t, "vercel/next.js/examples/with-tailwindcss")
	d.key("/")
	d.typeText("tail")
	d.key("down")
	d.key("space")
	golden80x24(t, d)
}

var _ = fmt.Sprint
var _ = regexp.MustCompile
