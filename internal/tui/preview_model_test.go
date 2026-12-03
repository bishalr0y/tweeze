package tui

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/github/githubtest"
)

const previewMD = "# Demo project\n\nA tiny **demo** with a [link](https://example.com) and a list:\n\n- one\n- two\n- three\n\n> quoted text that is long enough to wrap around the narrow preview pane\n"

const previewGo = "package main\n\n// main prints a greeting.\nfunc main() {\n\tprintln(\"hello\")\n}\n"

// previewRepo has one of everything the preview treats differently. In the
// root, folders come first: sub/, vendor/; then README.md, big.txt, blob.dat,
// empty.txt, link, logo.png, main.go, notes.txt, zcopy.go.
func previewRepo(t *testing.T) *githubtest.Server {
	t.Helper()
	srv := githubtest.New(t)
	srv.AddRepo("o", "p").Apply("main",
		githubtest.File("README.md", previewMD),
		githubtest.File("main.go", previewGo),
		githubtest.File("zcopy.go", previewGo), // identical content: the same blob
		githubtest.File("notes.txt", "plain\ntext\n"),
		githubtest.File("logo.png", "\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR"),
		githubtest.File("blob.dat", "abc\x00def"),
		githubtest.File("big.txt", strings.Repeat("x", 2<<20)),
		githubtest.File("empty.txt", ""),
		githubtest.File("sub/a.txt", "aaa"),
		githubtest.File("sub/b.txt", "bbbbb"),
		githubtest.Symlink("link", "notes.txt"),
		githubtest.Submodule("vendor/lib", "1111111111111111111111111111111111111111"),
	)
	return srv
}

func openPreview(t *testing.T, srv *githubtest.Server) *driver {
	t.Helper()
	d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: "o/p"})
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	return d
}

func (d *driver) cursorName() string {
	d.t.Helper()
	line := strings.TrimPrefix(d.cursorLine(), "▸ ")
	line = strings.TrimSpace(strings.TrimLeft(strings.TrimPrefix(strings.TrimPrefix(line, "●"), "◐"), " "))
	return strings.Fields(line)[0]
}

// moveTo puts the cursor on the named entry of the current folder.
func (d *driver) moveTo(name string) {
	d.t.Helper()
	d.key("home")
	for i := 0; i < 40; i++ {
		if strings.TrimSuffix(d.cursorName(), "/") == name {
			return
		}
		d.key("down")
	}
	d.t.Fatalf("could not reach %q:\n%s", name, d.view())
}

// pane returns the text of the right-hand pane.
func (d *driver) pane() string {
	d.t.Helper()
	var out []string
	for _, l := range strings.Split(d.view(), "\n") {
		parts := strings.Split(l, "│")
		if len(parts) == 4 && strings.HasPrefix(l, "│") {
			out = append(out, strings.TrimRight(parts[2], " "))
		}
	}
	return strings.Join(out, "\n")
}

func (d *driver) paneContains(want ...string) {
	d.t.Helper()
	p := d.pane()
	for _, w := range want {
		if !strings.Contains(p, w) {
			d.t.Errorf("the preview pane is missing %q:\n%s", w, p)
		}
	}
}

func (d *driver) paneLacks(unwanted ...string) {
	d.t.Helper()
	p := d.pane()
	for _, w := range unwanted {
		if strings.Contains(p, w) {
			d.t.Errorf("the preview pane should not contain %q:\n%s", w, p)
		}
	}
}

func rawFetches(srv *githubtest.Server, name string) int { return srv.Count("raw", "/"+name) }

func TestPreviewShowsTheContentOfAFile(t *testing.T) {
	srv := previewRepo(t)
	d := openPreview(t, srv)

	d.moveTo("main.go")

	d.paneContains("main.go", "file · 75 B · go", "package main", "// main prints a greeting.", "func main() {", "    println(\"hello\")")
	if n := rawFetches(srv, "main.go"); n != 1 {
		t.Errorf("fetches of main.go = %d, want 1", n)
	}
	// Notes and plain text.
	d.moveTo("notes.txt")
	d.paneContains("notes.txt", "file · 11 B", "plain", "text")
	d.paneLacks("· go")
}

func TestPreviewRendersMarkdown(t *testing.T) {
	d := openPreview(t, previewRepo(t))
	d.moveTo("README.md")
	d.paneContains("README.md", "· markdown", "Demo project", "demo", "link", "https://example.com", "• one", "• two", "quoted text")
	d.paneLacks("]8;") // no hyperlink sequences
}

func TestPreviewShowsLoadingBetweenTheDebounceAndTheAnswer(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "p").Commit("main", map[string]string{"a.txt": "AAAA\n", "b.txt": "BBBB\n"})
	d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: "o/p"})
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	d.paneContains("AAAA")
	srv.ResetRequests()

	// The cursor lands on a file we have not fetched yet: look at each stage.
	cmd := d.step(keyMsg("down")) // b.txt: the debounce starts
	d.paneLacks("loading", "BBBB")
	if n := srv.Count("raw", ""); n != 0 {
		t.Errorf("%d requests during the debounce", n)
	}
	// The debounce fires: loading starts and the request is on its way.
	_, fetchCmd := d.m.Update(cmd())
	d.paneContains("⠋ loading…")
	if n := srv.Count("raw", ""); n != 0 {
		t.Errorf("the request must run as a command, not inside Update (%d requests so far)", n)
	}
	// The answer arrives: the content replaces the indicator.
	d.run(fetchCmd)
	d.paneContains("BBBB")
	d.paneLacks("loading")
}

func TestPreviewBinaryFilesAreNotFetchedByExtension(t *testing.T) {
	srv := previewRepo(t)
	d := openPreview(t, srv)
	d.moveTo("logo.png")
	d.paneContains("logo.png", "binary · 16 B")
	d.paneLacks("PNG")
	if n := rawFetches(srv, "logo.png"); n != 0 {
		t.Errorf("a known binary type must not be downloaded (%d requests)", n)
	}
}

func TestPreviewBinaryFilesAreDetectedByASniff(t *testing.T) {
	srv := previewRepo(t)
	d := openPreview(t, srv)
	d.moveTo("blob.dat") // no telling extension: a NUL byte in the content gives it away
	d.paneContains("blob.dat", "binary · 7 B")
	d.paneLacks("abc", "def")
	if n := rawFetches(srv, "blob.dat"); n != 1 {
		t.Errorf("fetches = %d, want 1 (the sniff needs the head)", n)
	}
}

func TestPreviewLargeFilesAreNotFetched(t *testing.T) {
	srv := previewRepo(t)
	d := openPreview(t, srv)
	d.moveTo("big.txt")
	d.paneContains("big.txt", "large file · 2 MB")
	if n := rawFetches(srv, "big.txt"); n != 0 {
		t.Errorf("a file over 1 MB must not be downloaded (%d requests)", n)
	}
}

func TestPreviewNotesForEmptyFilesSymlinksAndSubmodules(t *testing.T) {
	srv := previewRepo(t)
	d := openPreview(t, srv)
	d.moveTo("empty.txt")
	d.paneContains("empty file")
	d.moveTo("link")
	d.paneContains("symlink")
	d.moveTo("vendor")
	d.key("enter")
	d.moveTo("lib")
	d.paneContains("submodule · not downloaded")
	// (Walking the cursor past other files fetches those; these three need nothing.)
	for _, name := range []string{"empty.txt", "link", "lib"} {
		if n := rawFetches(srv, name); n != 0 {
			t.Errorf("%s needs no download, but %d requests were made", name, n)
		}
	}
}

func TestPreviewListsAFolderFromTheTreeWithoutTheNetwork(t *testing.T) {
	srv := previewRepo(t)
	d := openPreview(t, srv)
	api := srv.Count("api", "")
	raw := srv.Count("raw", "")
	d.moveTo("sub")
	d.paneContains("sub/", "folder · 2 files · 8 B", "a.txt", "3 B", "b.txt", "5 B")
	d.moveTo("vendor")
	d.paneContains("lib", "submodule")
	if srv.Count("api", "") != api || srv.Count("raw", "") != raw {
		t.Error("a folder's listing comes from the tree already loaded: no requests")
	}
	// The ".." row.
	d.moveTo("sub")
	d.key("enter")
	d.key("home")
	d.paneContains("Parent folder", "repository root")
}

func TestPreviewOfAnUnopenedFolderInALazyTree(t *testing.T) {
	srv := previewRepo(t)
	srv.TruncateTrees(true)
	d := openPreview(t, srv)
	d.moveTo("sub")
	d.paneContains("not opened yet", "press enter")
	d.key("enter") // open it: its listing is now known
	d.key("left")
	d.moveTo("sub")
	d.paneContains("a.txt", "b.txt")
}

func TestPreviewCacheAnswersWithoutARequest(t *testing.T) {
	srv := previewRepo(t)
	d := openPreview(t, srv)

	d.moveTo("main.go")
	d.paneContains("package main")
	if n := rawFetches(srv, "main.go"); n != 1 {
		t.Fatalf("fetches = %d", n)
	}
	// Away and back: served from the cache.
	d.moveTo("notes.txt")
	d.paneContains("plain")
	d.moveTo("main.go")
	d.paneContains("package main")
	if n := rawFetches(srv, "main.go"); n != 1 {
		t.Errorf("main.go fetched again (%d requests)", n)
	}
	// The cache is keyed by blob SHA, so an identical file elsewhere is a hit too.
	d.moveTo("zcopy.go")
	d.paneContains("package main", "zcopy.go")
	if n := rawFetches(srv, "zcopy.go"); n != 0 {
		t.Errorf("zcopy.go has the same content as main.go and must come from the cache (%d requests)", n)
	}
}

func TestPreviewTenRapidMovesMakeOneRequest(t *testing.T) {
	srv := githubtest.New(t)
	files := map[string]string{}
	for i := 1; i <= 15; i++ {
		files[fmt.Sprintf("f%02d.txt", i)] = fmt.Sprintf("content of file %02d\n", i)
	}
	srv.AddRepo("o", "p").Commit("main", files)
	d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: "o/p"})
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	// The first file is fetched on open; start counting from there.
	srv.ResetRequests()

	// Ten quick presses: each one's debounce is pending when the next arrives.
	var pending []tea.Cmd
	for i := 0; i < 10; i++ {
		pending = append(pending, d.step(keyMsg("down")))
	}
	if n := srv.Count("raw", ""); n != 0 {
		t.Fatalf("%d requests while the cursor was still moving", n)
	}
	// Now the debounce timers fire, in order. Only the last counts.
	for _, c := range pending {
		d.run(c)
	}
	if got := srv.Count("raw", ""); got != 1 {
		t.Errorf("requests = %d, want exactly 1 for ten moves", got)
	}
	if n := rawFetches(srv, "f11.txt"); n != 1 {
		t.Errorf("the one request must be for the file the cursor ended on (f11.txt), got %v", srv.Requests())
	}
	d.paneContains("content of file 11")
}

func TestPreviewIgnoresAStaleResponse(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "p").Commit("main", map[string]string{"a.txt": "AAAA\n", "b.txt": "BBBB\n"})
	d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: "o/p"})
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	d.paneContains("AAAA") // a.txt is under the cursor

	// Move to b.txt, but hold b.txt's answer back.
	d.key("down")
	d.paneContains("BBBB")
	d.key("up") // back to a.txt (cached), then away again to a fresh request for b.txt
	d.key("down")

	// Build a response for a.txt that arrives after the cursor is on b.txt.
	a := github.Entry{Path: "a.txt", SHA: "feedface"}
	staleKey := "file:a.txt@" + a.SHA
	d.send(previewFetchedMsg{key: staleKey, sha: a.SHA, data: []byte("STALE CONTENT\n")})
	d.send(previewRenderedMsg{key: staleKey, width: 20, lines: []string{"STALE CONTENT"}, lang: ""})

	d.paneContains("BBBB")
	d.paneLacks("STALE")
	if d.cursorName() != "b.txt" {
		t.Errorf("cursor = %s", d.cursorName())
	}
}

func TestPreviewDropsAnOutdatedDebounce(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "p").Commit("main", map[string]string{"a.txt": "AAAA\n", "b.txt": "BBBB\n", "c.txt": "CCCC\n"})
	d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: "o/p"})
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	srv.ResetRequests()
	oldSeq := d.m.browser.pv.seq
	oldKey := d.m.browser.pv.key
	d.key("down") // b.txt
	d.key("down") // c.txt
	// A timer from long ago fires now.
	d.send(previewDebounceMsg{seq: oldSeq, key: oldKey})
	d.paneContains("CCCC")
	if n := rawFetches(srv, "a.txt"); n != 0 {
		t.Errorf("an outdated debounce fetched a.txt (%d)", n)
	}
}

func TestPreviewSuccessiveStaleAnswersNeverFlash(t *testing.T) {
	// Walk down a list, delivering the answers late and out of order.
	srv := githubtest.New(t)
	srv.AddRepo("o", "p").Commit("main", map[string]string{"a.txt": "AAAA\n", "b.txt": "BBBB\n", "c.txt": "CCCC\n"})
	d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: "o/p"})
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})

	fetches := map[string]tea.Cmd{}
	for _, name := range []string{"b.txt", "c.txt"} {
		cmd := d.step(keyMsg("down"))
		msg := cmd()
		_, fetch := d.m.Update(msg) // the debounce fires; the fetch is returned but not run
		fetches[name] = fetch
	}
	// c.txt (the current one) answers first, then b.txt (stale) answers late.
	d.run(fetches["c.txt"])
	d.paneContains("CCCC")
	d.run(fetches["b.txt"])
	d.paneContains("CCCC")
	d.paneLacks("BBBB")
}

func TestPreviewErrorIsShownInlineAndRetriedOnReturn(t *testing.T) {
	srv := previewRepo(t)
	d := openPreview(t, srv)
	srv.FailNext("main.go", 404, 2) // raw and the contents API both fail once; the next visit succeeds

	d.moveTo("main.go")
	d.paneContains("✗", "not found", "move away and back")
	d.paneLacks("package main")

	// Errors are not cached: coming back fetches again, and now it works.
	d.moveTo("notes.txt")
	d.moveTo("main.go")
	d.paneContains("package main")
	d.paneLacks("✗")
}

func TestPreviewNetworkRateLimitIsShown(t *testing.T) {
	srv := previewRepo(t)
	d := openPreview(t, srv)
	srv.FailNext("main.go", 500, 100) // server errors, after the client's retries
	d.moveTo("main.go")
	d.paneContains("✗", "500")
}

// holdBackend blocks FileContent until its context is cancelled.
type holdBackend struct {
	Backend
	only    string // the file to hold back; others pass straight through
	started chan string
	ctxs    chan context.Context
}

func (h holdBackend) FileContent(ctx context.Context, owner, repo, commit, p string) (io.ReadCloser, error) {
	if p != h.only {
		return h.Backend.FileContent(ctx, owner, repo, commit, p)
	}
	h.started <- p
	h.ctxs <- ctx
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestPreviewCancelsTheRequestWhenTheCursorMovesOn(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "p").Commit("main", map[string]string{"a.txt": "AAAA\n", "b.txt": "BBBB\n"})
	hb := holdBackend{Backend: srv.Client("tok"), only: "b.txt", started: make(chan string, 4), ctxs: make(chan context.Context, 4)}
	d := newDriver(t, Options{Backend: hb, Initial: "o/p"})
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	d.paneContains("AAAA")

	// Land on b.txt; its request blocks until it is cancelled.
	cmd := d.step(keyMsg("down"))
	_, fetch := d.m.Update(cmd()) // the debounce fires
	fire(fetch)
	select {
	case p := <-hb.started:
		if p != "b.txt" {
			t.Fatalf("fetching %s", p)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the fetch never started")
	}
	ctx := <-hb.ctxs
	if ctx.Err() != nil {
		t.Fatal("the request is still wanted")
	}

	d.key("up") // back to a.txt

	select {
	case <-ctx.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("moving the cursor must cancel the request that is no longer wanted")
	}
	d.paneContains("AAAA")
}

func TestPreviewScrollsWithTheKeyboard(t *testing.T) {
	srv := githubtest.New(t)
	var sb strings.Builder
	for i := 1; i <= 100; i++ {
		fmt.Fprintf(&sb, "line %03d\n", i)
	}
	srv.AddRepo("o", "p").Commit("main", map[string]string{"long.txt": sb.String(), "short.txt": "x\n"})
	d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: "o/p"})
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24}) // 17 list rows, 15 preview rows
	d.moveTo("long.txt")
	d.paneContains("line 001", "line 015", "15%")
	d.paneLacks("line 016")

	d.send(keyMsg("ctrl+d")) // half a page (7 rows)
	d.paneContains("line 008", "line 022")
	d.paneLacks("line 001 ")
	d.send(keyMsg("ctrl+u"))
	d.paneContains("line 001")

	d.send(tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModShift}) // shift+down: one line
	d.paneContains("line 002", "line 016")
	d.paneLacks("line 001")
	d.send(tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModShift})
	d.paneContains("line 001")
	d.send(tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModShift}) // already at the top
	d.paneContains("line 001")

	for i := 0; i < 30; i++ { // far past the end: it stops at the last page
		d.send(keyMsg("ctrl+d"))
	}
	d.paneContains("line 100", "line 086", "100%")
	d.paneLacks("line 085")
	// The list cursor never moved.
	if d.cursorName() != "long.txt" {
		t.Errorf("cursor = %s", d.cursorName())
	}

	// Moving the list to another file starts its preview at the top.
	d.key("down")
	d.moveTo("long.txt")
	d.paneContains("line 001")
}

func TestPreviewFocusAndScrollKeys(t *testing.T) {
	srv := githubtest.New(t)
	var sb strings.Builder
	for i := 1; i <= 60; i++ {
		fmt.Fprintf(&sb, "row %02d\n", i)
	}
	srv.AddRepo("o", "p").Commit("main", map[string]string{"a.txt": sb.String(), "b.txt": "b\n"})
	d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: "o/p"})
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	d.paneContains("row 01")
	d.contains("tab preview")
	d.lacks("▸ a.txt\n") // placeholder

	d.key("tab") // focus the preview
	d.paneContains("▸ a.txt")
	d.contains("scroll", "tab/esc", "back to list")

	// Plain movement keys now scroll the preview, not the list.
	d.key("j")
	d.paneContains("row 02")
	d.key("down")
	d.paneContains("row 03")
	d.key("pgdown")
	d.paneContains("row 18")
	d.key("end")
	d.paneContains("row 60")
	d.key("G")
	d.paneContains("row 60")
	d.key("k")
	d.key("up")
	d.paneContains("row 46") // 15 rows ending at 58
	d.key("pgup")
	d.key("home")
	d.paneContains("row 01")
	d.key("g")
	d.paneContains("row 01")
	if d.cursorName() != "a.txt" {
		t.Errorf("the list cursor moved to %s", d.cursorName())
	}

	// Selecting still works from the preview.
	d.key("space")
	d.contains("1 selected")

	// esc hands focus back, and does not leave the browser.
	d.key("esc")
	d.paneLacks("▸ a.txt")
	d.contains("tab preview")
	d.contains("⎇ main")
	d.key("j")
	if d.cursorName() != "b.txt" {
		t.Errorf("after esc, j moves the list again: cursor on %s", d.cursorName())
	}
	// tab toggles.
	d.key("tab")
	d.key("tab")
	d.paneLacks("▸ b.txt")
	// A second esc, with the list focused, goes back to the prompt as before.
	d.key("esc")
	d.contains("Open a repository")
}

func TestPreviewInTheFilter(t *testing.T) {
	srv := previewRepo(t)
	d := openPreview(t, srv)
	d.key("/")
	d.typeText("mainxx")
	d.lacks("main.go")
	d.send(keyMsg("ctrl+u"))
	d.typeText("main")
	d.paneContains("main.go", "package main") // the preview follows the filter's cursor
	if n := rawFetches(srv, "main.go"); n != 1 {
		t.Errorf("fetches = %d", n)
	}
	// shift+arrows scroll the preview from inside the filter; ctrl+u still edits the text.
	d.send(tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModShift})
	d.paneContains("// main prints a greeting.")
	d.send(keyMsg("ctrl+u"))
	if d.m.browser.input.Value() != "" {
		t.Errorf("ctrl+u should clear the filter text, got %q", d.m.browser.input.Value())
	}
	d.key("tab") // focus switching is a browsing feature
	if d.m.browser.pv.focused {
		t.Error("tab must not take focus away from the filter")
	}
}

func TestPreviewShowsSelectionAndSurvivesSelecting(t *testing.T) {
	srv := previewRepo(t)
	d := openPreview(t, srv)
	d.moveTo("main.go")
	d.paneLacks("● selected")
	d.key("space")
	d.paneContains("● selected", "package main")
	d.moveTo("sub")
	d.key("space")
	d.paneContains("● selected", "a.txt")
	if n := rawFetches(srv, "main.go"); n != 1 {
		t.Errorf("selecting must not refetch (%d)", n)
	}
}

func TestPreviewReRendersMarkdownOnResizeWithoutFetching(t *testing.T) {
	srv := previewRepo(t)
	d := openPreview(t, srv)
	d.moveTo("README.md")
	d.paneContains("Demo project")
	narrow := strings.Count(d.pane(), "quoted") + strings.Count(d.pane(), "wrap") // the quote wraps
	fetches := rawFetches(srv, "README.md")
	before := len(d.m.browser.pv.lines)

	d.send(tea.WindowSizeMsg{Width: 140, Height: 40}) // a much wider pane
	d.paneContains("Demo project")
	if after := len(d.m.browser.pv.lines); after >= before {
		t.Errorf("a wider pane needs fewer lines: %d -> %d (narrow had %d hits)", before, after, narrow)
	}
	if n := rawFetches(srv, "README.md"); n != fetches {
		t.Errorf("resizing must re-render from the cache, not refetch (%d -> %d)", fetches, n)
	}
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	d.paneContains("Demo project")
	if len(d.m.browser.pv.lines) != before {
		t.Errorf("back to the first width: %d lines, want %d", len(d.m.browser.pv.lines), before)
	}
}

func TestPreviewColorTheme(t *testing.T) {
	srv := previewRepo(t)
	d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: "o/p", Color: true})
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	d.moveTo("main.go")
	raw := d.m.View().Content
	if !strings.Contains(raw, "\x1b[38;5;197m") { // monokai's keyword color, from Chroma
		t.Errorf("expected syntax colors in the preview:\n%q", raw)
	}
	if !onlyColors(raw) {
		t.Error("the screen must contain only color escape codes")
	}
	d.paneContains("package main")
}

func TestPreviewNeverLetsAFileDriveTheTerminal(t *testing.T) {
	srv := githubtest.New(t)
	hostile := "start\n\x1b]0;PWNED\x07\x1b[2J\x1b[H\x1b]8;;https://evil.example\x07click\x1b]8;;\x07\nend\n"
	srv.AddRepo("o", "p").Commit("main", map[string]string{"evil.txt": hostile, "evil.md": hostile, "evil.go": hostile})
	for _, color := range []bool{false, true} {
		d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: "o/p", Color: color})
		d.send(tea.WindowSizeMsg{Width: 100, Height: 24})
		for _, name := range []string{"evil.txt", "evil.md", "evil.go"} {
			d.moveTo(name)
			content := d.m.View().Content
			if !onlyColors(content) {
				t.Errorf("color=%v %s: the screen contains escape sequences other than colors:\n%q", color, name, content)
			}
			if strings.Contains(content, "\x1b]") {
				t.Errorf("%s: an OSC sequence reached the screen", name)
			}
			d.paneContains("start", "end")
		}
	}
}

func TestPreviewDrawsInEveryWindowSize(t *testing.T) {
	srv := previewRepo(t)
	for _, color := range []bool{false, true} {
		for w := minFrameW; w <= 130; w += 25 {
			for h := minFrameH; h <= 40; h += 15 {
				d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: "o/p", Color: color})
				d.send(tea.WindowSizeMsg{Width: w, Height: h})
				for _, name := range []string{"README.md", "main.go", "logo.png", "sub"} {
					d.moveTo(name)
					lines := strings.Split(d.view(), "\n")
					if len(lines) != h {
						t.Fatalf("%dx%d on %s: %d lines, want %d", w, h, name, len(lines), h)
					}
					for i, l := range lines {
						if got := ansi.StringWidth(l); got != w {
							t.Fatalf("%dx%d on %s (color %v): line %d is %d cells wide: %q", w, h, name, color, i, got, l)
						}
					}
				}
			}
		}
	}
}

// --- golden screens (80x24, no color) ------------------------------------

func TestGoldenPreviewMarkdown(t *testing.T) {
	d := openPreview(t, previewRepo(t))
	d.moveTo("README.md")
	golden80x24(t, d)
}

func TestGoldenPreviewGoCode(t *testing.T) {
	d := openPreview(t, previewRepo(t))
	d.moveTo("main.go")
	golden80x24(t, d)
}

func TestGoldenPreviewBinary(t *testing.T) {
	d := openPreview(t, previewRepo(t))
	d.moveTo("logo.png")
	golden80x24(t, d)
}

func TestGoldenPreviewFolder(t *testing.T) {
	d := openPreview(t, previewRepo(t))
	d.moveTo("sub")
	golden80x24(t, d)
}
