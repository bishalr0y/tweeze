package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/humanize"
)

// dirLoadedMsg is the result of loading one folder of a lazily loaded tree.
type dirLoadedMsg struct {
	id  int
	dir string
	err error
}

type row struct {
	up bool // the ".." row
	e  github.Entry
}

// browserModel is the repository browser: the folder being viewed, a cursor,
// the selection, and the whole-repository filter.
type browserModel struct {
	theme Theme
	ctx   context.Context
	be    Backend
	res   github.Resolved
	tree  *github.Tree
	ix    *index
	sel   *Selection
	lazy  bool

	dir           string
	cursor        int
	offset        int
	width, height int

	filtering   bool
	input       textinput.Model
	results     []match
	resultTotal int
	fcursor     int
	foffset     int

	pv    previewModel
	ixGen int // bumps whenever the index is rebuilt

	picker  *pickerModel // the "switch ref" overlay, when open
	pickSeq int
	notice  string // one-off message in the status line, until the next key

	tracked map[string]string // repository path -> dest, for what tweeze.lock tracks from this repository

	pendingDir string // a folder being loaded (lazy trees)
	pendingID  int
	loadErr    string
}

func newBrowser(theme Theme, ctx context.Context, be Backend, res github.Resolved, tree *github.Tree, dir string, w, h int) browserModel {
	in := textinput.New()
	in.Prompt = "/ "
	in.Placeholder = "type to filter every file in the repo"
	in.CharLimit = 200
	in.SetVirtualCursor(true)
	st := textinput.DefaultStyles(true)
	if !theme.Color {
		st = textinput.Styles{}
	}
	st.Cursor.Blink = false
	in.SetStyles(st)

	b := browserModel{
		theme: theme, ctx: ctx, be: be, res: res, tree: tree,
		ix: newIndex(tree), sel: NewSelection(), lazy: tree.Lazy(),
		input: in, width: w, height: h, pv: newPreview(theme),
	}
	b.tracked = trackedPaths(res)
	b.showDir(dir, "")
	return b
}

// showDir makes dir the current folder and puts the cursor on the entry named
// focus (a path), or on the first entry.
func (b *browserModel) showDir(dir, focus string) {
	b.dir, b.offset, b.cursor = dir, 0, 0
	rows := b.rows()
	if focus != "" {
		for i, r := range rows {
			if !r.up && r.e.Path == focus {
				b.cursor = i
			}
		}
	} else if dir != "" && len(rows) > 1 {
		b.cursor = 1 // skip ".."
	}
	b.clamp()
}

func (b browserModel) rows() []row {
	kids := b.ix.kids[b.dir]
	rows := make([]row, 0, len(kids)+1)
	if b.dir != "" {
		rows = append(rows, row{up: true})
	}
	for _, k := range kids {
		rows = append(rows, row{e: k})
	}
	return rows
}

// listRows is how many list lines fit in the left pane.
func (b *browserModel) listRows() int { return max(b.height-7, 3) }

// visible is how many entries are shown (filter mode spends a line on the input).
func (b *browserModel) visible() int {
	if b.filtering {
		return max(b.listRows()-1, 1)
	}
	return b.listRows()
}

func (b *browserModel) setSize(w, h int) {
	b.width, b.height = w, h
	b.clamp()
	b.pv.scrollBy(0, b.previewRows())
}

// resize applies a new window size. A Markdown preview wraps to the pane, so it
// is rendered again (from the cached content, with no request).
func (b *browserModel) resize(w, h int) tea.Cmd {
	b.setSize(w, h)
	if b.pv.state == pvReady && b.pv.wraps && b.previewTextWidth() != b.pv.renderW {
		return renderCmd(b.pv.key, b.pv.file.Path, b.pv.raw, b.previewTextWidth(), b.theme.Color)
	}
	return nil
}

// paneWidths returns the widths of the list and preview panes (the preview is
// dropped on narrow windows).
func (b browserModel) paneWidths() (lw, rw int) {
	inner := b.width - 2
	if inner >= 56 {
		lw = (inner - 1) * 11 / 20
		return lw, inner - 1 - lw
	}
	return inner, 0
}

func (b browserModel) previewTextWidth() int {
	_, rw := b.paneWidths()
	return max(rw-2, 10)
}

// previewRows is how many lines of content the preview pane shows (below its
// two header lines).
func (b browserModel) previewRows() int { return max(b.listRows()-2, 1) }

func (b *browserModel) clamp() {
	if b.ix == nil { // no repository loaded yet (e.g. a resize before the first load finishes)
		return
	}
	n := len(b.rows())
	if b.filtering {
		n = len(b.results)
		b.fcursor = max(min(b.fcursor, n-1), 0)
		b.foffset = scrollTo(b.fcursor, b.foffset, b.visible(), n)
		return
	}
	b.cursor = max(min(b.cursor, n-1), 0)
	b.offset = scrollTo(b.cursor, b.offset, b.visible(), n)
}

// scrollTo returns the list offset that keeps cursor in view.
func scrollTo(cursor, offset, visible, n int) int {
	if cursor < offset {
		offset = cursor
	}
	if cursor >= offset+visible {
		offset = cursor - visible + 1
	}
	return max(min(offset, max(n-visible, 0)), 0)
}

// update handles a message and then points the preview at whatever is now
// under the cursor.
func (b browserModel) update(msg tea.Msg) (browserModel, tea.Cmd) {
	b, cmd := b.handle(msg)
	if pc := b.syncPreview(); pc != nil {
		cmd = tea.Batch(cmd, pc)
	}
	return b, cmd
}

func (b browserModel) handle(msg tea.Msg) (browserModel, tea.Cmd) {
	switch msg := msg.(type) {
	case dirLoadedMsg:
		return b.onDirLoaded(msg)
	case refsPartMsg:
		return b.onRefs(msg)
	case refSwitchedMsg:
		return b.onSwitched(msg)
	case previewDebounceMsg:
		return b.onDebounce(msg)
	case previewFetchedMsg:
		return b.onFetched(msg)
	case previewRenderedMsg:
		return b.onRendered(msg)
	case spinner.TickMsg:
		if b.pv.state != pvLoading {
			return b, nil
		}
		var cmd tea.Cmd
		b.pv.spinner, cmd = b.pv.spinner.Update(msg)
		return b, cmd
	case tea.KeyPressMsg:
		b.notice = ""
		if b.picker != nil {
			return b.updatePicker(msg)
		}
		if b.previewKey(msg) {
			return b, nil
		}
		if b.filtering {
			return b.updateFilter(msg)
		}
		return b.updateNormal(msg)
	}
	if b.picker != nil { // e.g. a paste
		before := b.picker.input.Value()
		var cmd tea.Cmd
		b.picker.input, cmd = b.picker.input.Update(msg)
		if b.picker.input.Value() != before {
			b.picker.refilter()
		}
		return b, cmd
	}
	if b.filtering { // e.g. a paste
		before := b.input.Value()
		var cmd tea.Cmd
		b.input, cmd = b.input.Update(msg)
		if b.input.Value() != before {
			b.refilter()
		}
		return b, cmd
	}
	return b, nil
}

func (b browserModel) updateNormal(k tea.KeyPressMsg) (browserModel, tea.Cmd) {
	var cmd tea.Cmd
	switch k.String() {
	case "down", "j":
		b.cursor++
	case "up", "k":
		b.cursor--
	case "pgdown":
		b.cursor += b.visible()
	case "pgup":
		b.cursor -= b.visible()
	case "home", "g":
		b.cursor = 0
	case "end", "G":
		b.cursor = len(b.rows()) - 1
	case "enter", "right", "l":
		cmd = b.openCursor()
	case "backspace", "left", "h":
		b.goUp()
	case "space":
		if rows := b.rows(); b.cursor < len(rows) && !rows[b.cursor].up {
			b.sel.Toggle(b.ix, rows[b.cursor].e.Path)
		}
	case "/":
		b.pv.focused = false
		b.startFilter()
	case "b":
		cmd = b.openPicker()
	case "d":
		cmd = func() tea.Msg { return startDownloadMsg{} }
	case "a":
		cmd = func() tea.Msg { return startDownloadMsg{track: true} }
	}
	b.clamp()
	return b, cmd
}

// previewKey handles the keys that scroll the preview. shift+↑/↓ always do,
// and ctrl+d/ctrl+u too except in the filter, where they edit the text; tab
// moves focus to the preview, where the plain movement keys scroll it, and esc
// or tab hand focus back. It reports whether the key was consumed.
func (b *browserModel) previewKey(k tea.KeyPressMsg) bool {
	rows := b.previewRows()
	switch k.String() {
	case "shift+down":
		b.pv.scrollBy(1, rows)
		return true
	case "shift+up":
		b.pv.scrollBy(-1, rows)
		return true
	}
	if b.filtering {
		// ctrl+d and ctrl+u keep editing the filter text (delete, clear line).
		return false
	}
	switch k.String() {
	case "ctrl+d":
		b.pv.scrollBy(max(rows/2, 1), rows)
		return true
	case "ctrl+u":
		b.pv.scrollBy(-max(rows/2, 1), rows)
		return true
	}
	if k.String() == "tab" {
		b.pv.focused = !b.pv.focused
		return true
	}
	if !b.pv.focused {
		return false
	}
	switch k.String() {
	case "down", "j":
		b.pv.scrollBy(1, rows)
	case "up", "k":
		b.pv.scrollBy(-1, rows)
	case "pgdown":
		b.pv.scrollBy(rows, rows)
	case "pgup":
		b.pv.scrollBy(-rows, rows)
	case "home", "g":
		b.pv.scroll = 0
	case "end", "G":
		b.pv.scroll = b.pv.maxScroll(rows)
	case "esc":
		b.pv.focused = false
	default:
		return false
	}
	return true
}

// syncPreview points the preview at the item under the cursor. Folders and
// notes are shown at once from the tree; a file waits out the debounce first.
func (b *browserModel) syncPreview() tea.Cmd {
	e, up, ok := b.current()
	key := ""
	switch {
	case !ok:
	case up:
		key = "up:" + b.dir
	case e.IsDir():
		key = fmt.Sprintf("dir:%s#%d", e.Path, b.ixGen)
	default:
		key = "file:" + e.Path + "@" + e.SHA
	}
	if key == b.pv.key {
		return nil
	}
	b.pv.reset(key)
	switch {
	case !ok:
		return nil
	case up:
		b.pv.state, b.pv.note = pvNote, "Parent folder · "+parentLabel(b.dir)
	case e.IsDir():
		switch {
		case !b.ix.loaded[e.Path]:
			b.pv.state, b.pv.note = pvNote, "not opened yet · press enter to open it"
		default:
			b.pv.listing, b.pv.more = listingFor(b.ix, e.Path, b.infoFor)
			b.pv.state = pvList
			if len(b.pv.listing) == 0 {
				b.pv.state, b.pv.note = pvNote, "empty folder"
			}
		}
	default:
		b.pv.file = e
		if act, note := planPreview(e); act == actNote {
			b.pv.state, b.pv.note = pvNote, note
			return nil
		}
		b.pv.state = pvWaiting
		return debounceCmd(b.pv.seq, key)
	}
	return nil
}

// onDebounce starts the work for a file the cursor has rested on: the cache
// answers if it can, otherwise the file is fetched.
func (b browserModel) onDebounce(msg previewDebounceMsg) (browserModel, tea.Cmd) {
	if msg.seq != b.pv.seq || msg.key != b.pv.key || b.pv.state != pvWaiting {
		return b, nil // the cursor moved on
	}
	b.pv.state = pvLoading
	if data, ok := b.pv.cache.get(b.pv.file.SHA); ok {
		b.pv.raw = data
		return b, renderCmd(b.pv.key, b.pv.file.Path, data, b.previewTextWidth(), b.theme.Color)
	}
	ctx, cancel := context.WithCancel(b.ctx)
	b.pv.cancel = cancel
	return b, tea.Batch(b.pv.spinner.Tick, fetchPreviewCmd(ctx, b.be, b.res, b.pv.file, b.pv.key))
}

func (b browserModel) onFetched(msg previewFetchedMsg) (browserModel, tea.Cmd) {
	if msg.err == nil && !msg.binary && !msg.large {
		b.pv.cache.put(msg.sha, msg.data) // useful even if the cursor has moved on
	}
	if msg.key != b.pv.key {
		return b, nil // stale: that file is no longer under the cursor
	}
	b.pv.cancel = nil
	switch {
	case msg.err != nil:
		if errors.Is(msg.err, context.Canceled) && b.ctx.Err() != nil {
			return b, nil
		}
		b.pv.state, b.pv.err = pvError, msg.err.Error()
	case msg.binary:
		b.pv.state, b.pv.note = pvNote, "binary · "+humanize.Size(b.pv.file.Size)
	case msg.large:
		b.pv.state, b.pv.note = pvNote, "large file · "+humanize.Size(b.pv.file.Size)
	default:
		b.pv.raw = msg.data
		return b, renderCmd(b.pv.key, b.pv.file.Path, msg.data, b.previewTextWidth(), b.theme.Color)
	}
	return b, nil
}

func (b browserModel) onRendered(msg previewRenderedMsg) (browserModel, tea.Cmd) {
	if msg.key != b.pv.key {
		return b, nil
	}
	b.pv.lines, b.pv.lang, b.pv.renderW = msg.lines, msg.lang, msg.width
	b.pv.wraps = msg.lang == "markdown"
	b.pv.state = pvReady
	b.pv.scrollBy(0, b.previewRows())
	if b.pv.wraps && b.previewTextWidth() != msg.width { // resized while rendering
		return b, renderCmd(b.pv.key, b.pv.file.Path, b.pv.raw, b.previewTextWidth(), b.theme.Color)
	}
	return b, nil
}

// openCursor enters the folder under the cursor, going up for "..". In a lazy
// tree an unopened folder is fetched first, as a command.
func (b *browserModel) openCursor() tea.Cmd {
	rows := b.rows()
	if b.cursor >= len(rows) {
		return nil
	}
	r := rows[b.cursor]
	switch {
	case r.up:
		b.goUp()
		return nil
	case !r.e.IsDir():
		return nil
	}
	return b.enterDir(r.e.Path)
}

func (b *browserModel) enterDir(dir string) tea.Cmd {
	b.loadErr = ""
	if b.ix.loaded[dir] {
		b.showDir(dir, "")
		return nil
	}
	b.pendingDir = dir
	b.pendingID++
	return loadDirCmd(b.ctx, b.tree, dir, b.pendingID)
}

func (b *browserModel) goUp() {
	if b.dir == "" {
		return
	}
	b.showDir(parentOf(b.dir), b.dir)
}

// loadDirCmd fetches one folder's listing. It is the only network call the
// browser makes.
func loadDirCmd(ctx context.Context, tree *github.Tree, dir string, id int) tea.Cmd {
	return func() tea.Msg {
		_, err := tree.Children(ctx, dir)
		return dirLoadedMsg{id: id, dir: dir, err: err}
	}
}

func (b browserModel) onDirLoaded(msg dirLoadedMsg) (browserModel, tea.Cmd) {
	if msg.id != b.pendingID || b.pendingDir == "" {
		return b, nil // superseded
	}
	b.pendingDir = ""
	if msg.err != nil {
		if b.ctx.Err() == nil {
			b.loadErr = msg.err.Error()
		}
		return b, nil
	}
	b.ix = newIndex(b.tree)
	b.ixGen++
	if b.filtering {
		b.refilter()
	}
	b.showDir(msg.dir, "")
	return b, nil
}

func (b *browserModel) startFilter() {
	b.filtering = true
	b.input.Reset()
	b.input.Focus()
	b.refilter()
}

func (b *browserModel) refilter() {
	b.results, b.resultTotal = filterPaths(b.ix.paths, b.input.Value(), maxResults)
	b.fcursor, b.foffset = 0, 0
}

func (b browserModel) updateFilter(k tea.KeyPressMsg) (browserModel, tea.Cmd) {
	switch k.String() {
	case "esc":
		b.filtering = false
		b.input.Blur()
	case "enter":
		if b.fcursor < len(b.results) {
			p := b.results[b.fcursor].path
			b.filtering = false
			b.input.Blur()
			b.showDir(parentOf(p), p)
		}
	case "up", "ctrl+p":
		b.fcursor--
	case "down", "ctrl+n":
		b.fcursor++
	case "pgup":
		b.fcursor -= b.visible()
	case "pgdown":
		b.fcursor += b.visible()
	case "space":
		if b.fcursor < len(b.results) {
			b.sel.Toggle(b.ix, b.results[b.fcursor].path)
		}
	default:
		before := b.input.Value()
		var cmd tea.Cmd
		b.input, cmd = b.input.Update(k)
		if b.input.Value() != before {
			b.refilter()
		}
		return b, cmd
	}
	b.clamp()
	return b, nil
}

// selectedPaths is the selection as repository paths for the download screen.
func (b browserModel) selectedPaths() []string { return b.sel.Paths(b.ix) }

// current returns the entry under the cursor, or ok=false for "..", an empty
// list, or nothing.
func (b browserModel) current() (e github.Entry, up, ok bool) {
	if b.filtering {
		if b.fcursor < len(b.results) {
			if e, ok := b.ix.byPath[b.results[b.fcursor].path]; ok {
				return e, false, true
			}
		}
		return github.Entry{}, false, false
	}
	rows := b.rows()
	if b.cursor >= len(rows) {
		return github.Entry{}, false, false
	}
	if rows[b.cursor].up {
		return github.Entry{}, true, true
	}
	return rows[b.cursor].e, false, true
}

func (b browserModel) keys() help.KeyMap {
	if b.filtering {
		return screenKeys{
			short: []key.Binding{keyFilMove, keySelect, keyJump, keyClear, keyHelp, keyQuit},
			extra: []key.Binding{keyPage, keyScroll},
		}
	}
	return screenKeys{
		short: []key.Binding{keyMove, keySelect, keyEnter, keyUpDir, keyFilter, keyRef, keyDownload, keyTrack, keyBack, keyHelp, keyQuitQ},
		extra: []key.Binding{keyPage, keyEnds, keyTab, keyScroll},
	}
}

// --- rendering ---------------------------------------------------------

// view draws the whole browser at the size it was given.
func (b browserModel) view() string {
	w, h := b.width, b.height
	if w < minFrameW || h < minFrameH {
		return b.theme.Subtle.Render(fmt.Sprintf("Window too small (%d×%d): need at least %d×%d", w, h, minFrameW, minFrameH))
	}
	inner := w - 2
	lw, rw := b.paneWidths()
	n := b.listRows()
	left := b.leftLines(lw, n)
	var right []string
	if rw > 0 {
		right = b.rightLines(rw, n)
	}
	bd := b.theme.Subtle
	edge := bd.Render(bV)

	var out []string
	out = append(out, b.titleLine(w))
	out = append(out, edge+" "+fitTo(b.crumb(), inner-2)+" "+edge)
	if rw > 0 {
		out = append(out, bd.Render(bTeeL+repeat(bH, lw)+bTeeDown+repeat(bH, rw)+bTeeR))
		for i := 0; i < n; i++ {
			out = append(out, edge+left[i]+edge+right[i]+edge)
		}
		out = append(out, bd.Render(bTeeL+repeat(bH, lw)+bTeeUp+repeat(bH, rw)+bTeeR))
	} else {
		out = append(out, bd.Render(bTeeL+repeat(bH, inner)+bTeeR))
		for i := 0; i < n; i++ {
			out = append(out, edge+left[i]+edge)
		}
		out = append(out, bd.Render(bTeeL+repeat(bH, inner)+bTeeR))
	}
	out = append(out, edge+" "+fitTo(b.statusLine(inner-2), inner-2)+" "+edge)
	out = append(out, edge+" "+fitTo(b.hintLine(), inner-2)+" "+edge)
	out = append(out, bd.Render(bBL+repeat(bH, inner)+bBR))
	view := strings.Join(out, "\n")
	if b.picker != nil {
		_, _, y := pickerRect(w, h)
		view = overlay(view, b.picker.view(w, h), w, y)
	}
	return view
}

// titleLine draws "╭─ owner/repo ───── ⎇ ref (sha) ─╮" in exactly w cells. When
// the window is narrow the commit is dropped first, then the name is shortened.
func (b browserModel) titleLine(w int) string {
	bd := b.theme.Subtle
	name := b.res.Owner + "/" + b.res.Repo
	ref := "⎇ " + b.res.Ref + " (" + short(b.res.Commit) + ")"
	// Layout: "╭─ " name " " fill " " ref " ─╮"  =>  name + fill + ref + 8 cells,
	// with at least one cell of fill.
	budget := func(ref string) int { return w - 9 - ansi.StringWidth(ref) }
	if budget(ref) < 12 {
		ref = "⎇ " + b.res.Ref
	}
	if budget(ref) < 4 {
		ref = ansi.Truncate(ref, max(w-9-4, 3), "…")
	}
	if nameW := ansi.StringWidth(name); nameW > budget(ref) {
		name = ansi.Truncate(name, max(budget(ref), 1), "…")
	}
	fill := max(w-8-ansi.StringWidth(name)-ansi.StringWidth(ref), 1)
	return bd.Render(bTL+bH+" ") + b.theme.Title.Render(name) + bd.Render(" "+repeat(bH, fill)+" ") +
		bd.Render(ref) + bd.Render(" "+bH+bTR)
}

func (b browserModel) crumb() string {
	c := "/"
	if b.dir != "" {
		c = "/ " + strings.ReplaceAll(b.dir, "/", " / ")
	}
	return c
}

func (b browserModel) selectionSummary() string {
	files, bytes, exact := b.sel.Totals(b.ix)
	switch {
	case files == 0 && exact:
		return "nothing selected"
	case files == 0:
		return "folder selected · not counted yet"
	case !exact:
		return fmt.Sprintf("%d+ selected · %s+", files, humanize.Size(bytes))
	}
	return fmt.Sprintf("%d selected · %s", files, humanize.Size(bytes))
}

func (b browserModel) statusLine(w int) string {
	var left, right string
	if b.filtering {
		left = fmt.Sprintf("%d matches", b.resultTotal)
		if b.resultTotal == 1 {
			left = "1 match"
		}
		if b.resultTotal > len(b.results) {
			left = fmt.Sprintf("first %d of %d matches", len(b.results), b.resultTotal)
		}
		if b.lazy {
			left += " · opened folders only"
		}
		left += " · " + b.selectionSummary()
		right = "esc clear"
	} else {
		left = b.selectionSummary()
		right = "/ filter  ? help"
	}
	switch {
	case b.notice != "":
		left = b.theme.Accent.Render(b.notice)
	case b.loadErr != "":
		left = b.theme.Error.Render("✗ " + b.loadErr)
	case b.pendingDir != "":
		left += " · loading " + b.pendingDir + "…"
	}
	return alignRight(left, b.theme.Subtle.Render(right), w)
}

func (b browserModel) hintLine() string {
	hint := func(k, d string) string { return b.theme.Accent.Render(k) + " " + b.theme.Subtle.Render(d) }
	switch {
	case b.filtering:
		return strings.Join([]string{hint("↑/↓", "move"), hint("space", "select"), hint("enter", "jump"), hint("esc", "clear")}, "  ")
	case b.pv.focused:
		return strings.Join([]string{hint("↑/↓", "scroll"), hint("ctrl+d/u", "half page"), hint("space", "select"), hint("tab/esc", "back to list")}, "  ")
	}
	return strings.Join([]string{hint("space", "select"), hint("enter", "open"), hint("←", "up"), hint("/", "filter"), hint("b", "ref"), hint("d", "download"), hint("tab", "preview")}, "  ")
}

var glyphs = map[SelState]string{SelNone: " ", SelPartial: "◐", SelAll: "●"}

// leftLines draws the list pane: n lines, each exactly w cells wide.
func (b browserModel) leftLines(w, n int) []string {
	lines := make([]string, 0, n)
	if b.filtering {
		lines = append(lines, fitTo(" "+b.input.View(), w))
		for i := b.foffset; i < len(b.results) && len(lines) < n; i++ {
			m := b.results[i]
			e := b.ix.byPath[m.path]
			lines = append(lines, b.renderRow(w, i == b.fcursor, b.sel.State(b.ix, m.path), pathLabel(e), b.listInfo(e), m.idx))
		}
		if len(b.results) == 0 {
			lines = append(lines, fitTo(" "+b.theme.Subtle.Render("no matches"), w))
		}
	} else {
		rows := b.rows()
		for i := b.offset; i < len(rows) && len(lines) < n; i++ {
			r := rows[i]
			if r.up {
				lines = append(lines, b.renderRow(w, i == b.cursor, SelNone, "..", "", nil))
				continue
			}
			lines = append(lines, b.renderRow(w, i == b.cursor, b.sel.State(b.ix, r.e.Path), baseLabel(r.e), b.listInfo(r.e), nil))
		}
		if len(rows) == 0 {
			lines = append(lines, fitTo(" "+b.theme.Subtle.Render("(empty)"), w))
		}
	}
	for len(lines) < n {
		lines = append(lines, repeat(" ", w))
	}
	return lines
}

func baseLabel(e github.Entry) string {
	name := e.Path[strings.LastIndexByte(e.Path, '/')+1:]
	if e.IsDir() {
		name += "/"
	}
	return name
}

func pathLabel(e github.Entry) string {
	if e.IsDir() {
		return e.Path + "/"
	}
	return e.Path
}

// listInfo is infoFor with a mark in front when tweeze.lock tracks the item.
func (b browserModel) listInfo(e github.Entry) string {
	info := b.infoFor(e)
	if _, ok := b.tracked[e.Path]; ok && e.Path != "" {
		return "↻ " + info
	}
	return info
}

// infoFor is the right-hand column of a list row.
func (b browserModel) infoFor(e github.Entry) string {
	switch {
	case e.IsDir():
		if !b.ix.loaded[e.Path] && b.ix.files[e.Path] == 0 {
			return ""
		}
		suffix := ""
		if !b.ix.complete[e.Path] {
			suffix = "+"
		}
		n := b.ix.files[e.Path]
		if n == 1 && suffix == "" {
			return "1 file"
		}
		return fmt.Sprintf("%d%s files", n, suffix)
	case e.Type == github.TypeCommit:
		return "submodule"
	case e.IsSymlink():
		return "symlink"
	}
	return humanize.Size(e.Size)
}

// renderRow draws one list line: cursor, selection marker, label, info.
func (b browserModel) renderRow(w int, cursor bool, state SelState, label, info string, hl []int) string {
	curMark := " "
	if cursor {
		curMark = "▸"
	}
	pw := 5 // margin, cursor, space, selection marker, space
	infoW := ansi.StringWidth(info)
	room := w - pw - 1 // one cell of right padding
	if infoW > 0 {
		room -= infoW + 1
	}
	room = max(room, 4)

	runes := []rune(label)
	if len(runes) > room { // keep the end of long paths: that is the file name
		cut := len(runes) - (room - 1)
		runes = append([]rune{'…'}, runes[cut:]...)
		shifted := make([]int, 0, len(hl))
		for _, i := range hl {
			if i >= cut {
				shifted = append(shifted, i-cut+1)
			}
		}
		hl = shifted
	}
	isDir := strings.HasSuffix(label, "/")
	base := b.theme.Subtle
	if isDir {
		base = b.theme.Accent
	} else if label != ".." {
		base = b.theme.Plain
	}
	if cursor {
		base = b.theme.Selected
	}
	marked := map[int]bool{}
	for _, i := range hl {
		marked[i] = true
	}
	var sb strings.Builder
	for i, r := range runes {
		if marked[i] {
			sb.WriteString(b.theme.Title.Render(string(r)))
		} else {
			sb.WriteString(base.Render(string(r)))
		}
	}
	state1 := glyphs[state]
	styledPrefix := " " + curMark + " " + b.theme.Selected.Render(state1) + " "
	if state == SelNone {
		styledPrefix = " " + curMark + "   "
	}
	if cursor {
		styledPrefix = " " + b.theme.Selected.Render(curMark) + " " + b.theme.Selected.Render(state1) + " "
	}
	line := styledPrefix + sb.String()
	if infoW > 0 {
		gap := w - ansi.StringWidth(line) - infoW - 1
		line += repeat(" ", max(gap, 1)) + b.theme.Subtle.Render(info)
	}
	return fitTo(line, w)
}

// rightLines draws the preview pane: a title line, a description line and the
// content, n lines of exactly w cells.
func (b browserModel) rightLines(w, n int) []string {
	rows := max(n-2, 1)
	textW := w - 2
	line := func(s string) string { return " " + fitTo(s, textW) + " " }
	blank := repeat(" ", w)

	out := make([]string, 0, n)
	e, up, ok := b.current()
	if !ok {
		for len(out) < n {
			out = append(out, blank)
		}
		return out
	}

	title := baseLabel(e)
	desc := b.describe(e)
	switch {
	case up:
		title, desc = "Parent folder", parentLabel(b.dir)
	case b.filtering:
		title = pathLabel(e) // in the filter the name alone is ambiguous
	}
	if b.pv.state == pvReady && b.pv.lang != "" && !up && !e.IsDir() {
		desc += " · " + b.pv.lang
	}
	marker := ""
	if !up {
		switch b.sel.State(b.ix, e.Path) {
		case SelAll:
			marker = "● selected"
		case SelPartial:
			marker = "◐ partly selected"
		}
	}

	if _, ok := b.tracked[e.Path]; ok && !up && e.Path != "" {
		marker = strings.TrimSpace(marker + " ↻ tracked")
	}

	total := len(b.pv.lines)
	if b.pv.state == pvList {
		total = len(b.pv.listing)
		if b.pv.more > 0 {
			total++
		}
	}
	indicator := marker
	if total > rows {
		pct := fmt.Sprintf("%d%%", min((b.pv.scroll+rows)*100/total, 100))
		indicator = strings.TrimSpace(marker + " " + pct)
	}
	titleStyle := b.theme.Title
	if b.pv.focused {
		title, titleStyle = "▸ "+title, b.theme.Selected
	}
	room := textW - ansi.StringWidth(indicator) - 1
	if ansi.StringWidth(title) > room {
		r := []rune(title)
		title = "…" + string(r[max(len(r)-(room-1), 0):])
	}
	out = append(out, " "+alignRight(titleStyle.Render(title), b.theme.Selected.Render(indicator), textW)+" ")
	out = append(out, line(b.theme.Subtle.Render(desc)))

	for _, l := range b.previewContent(textW, rows) {
		out = append(out, line(l))
	}
	for len(out) < n {
		out = append(out, blank)
	}
	return out[:n]
}

// previewContent returns the styled content lines for the preview's state.
func (b browserModel) previewContent(w, rows int) []string {
	p := b.pv
	switch p.state {
	case pvLoading:
		return []string{p.spinner.View() + " " + b.theme.Subtle.Render("loading…")}
	case pvError:
		// Errors can be long (a rate limit says when it resets): wrap, never cut.
		var out []string
		for _, l := range strings.Split(ansi.Wrap("✗ "+p.err, w, ""), "\n") {
			out = append(out, b.theme.Error.Render(l))
		}
		return append(out, "", b.theme.Subtle.Render("move away and back to try again"))
	case pvNote:
		var out []string
		for _, l := range strings.Split(ansi.Wrap(p.note, w, ""), "\n") {
			out = append(out, b.theme.Subtle.Render(l))
		}
		return out
	case pvList:
		var out []string
		end := min(p.scroll+rows, len(p.listing))
		for _, it := range p.listing[p.scroll:end] {
			name := it.name
			if strings.HasSuffix(name, "/") {
				name = b.theme.Accent.Render(name)
			}
			out = append(out, alignRight(name, b.theme.Subtle.Render(it.info), w))
		}
		if p.more > 0 && end == len(p.listing) && len(out) < rows {
			out = append(out, b.theme.Subtle.Render(fmtMore(p.more)))
		}
		return out
	case pvReady:
		end := min(p.scroll+rows, len(p.lines))
		return p.lines[p.scroll:end]
	}
	return nil
}

func parentLabel(dir string) string {
	if p := parentOf(dir); p != "" {
		return "/" + p
	}
	return "repository root"
}

func (b browserModel) describe(e github.Entry) string {
	switch {
	case e.IsDir():
		if !b.ix.loaded[e.Path] {
			return "folder · not opened yet"
		}
		n := b.ix.files[e.Path]
		size := humanize.Size(b.ix.bytes[e.Path])
		if !b.ix.complete[e.Path] {
			return fmt.Sprintf("folder · %d+ files · %s+", n, size)
		}
		if n == 1 {
			return "folder · 1 file · " + size
		}
		return fmt.Sprintf("folder · %d files · %s", n, size)
	case e.Type == github.TypeCommit:
		return "submodule · not downloaded"
	case e.IsSymlink():
		return "symlink"
	case e.IsExecutable():
		return "file · " + humanize.Size(e.Size) + " · executable"
	}
	return "file · " + humanize.Size(e.Size)
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// downloadPaths is what d downloads: the selection, or else the item under the
// cursor (not "..").
func (b browserModel) downloadPaths() []string {
	if paths := b.selectedPaths(); len(paths) > 0 {
		return paths
	}
	if e, up, ok := b.current(); ok && !up {
		return []string{e.Path}
	}
	return nil
}
