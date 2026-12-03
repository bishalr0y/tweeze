package tui

import (
	"context"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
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

	pendingDir string // a folder being loaded (lazy trees)
	pendingID  int
	loadErr    string
}

func newBrowser(theme Theme, ctx context.Context, res github.Resolved, tree *github.Tree, dir string, w, h int) browserModel {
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
		theme: theme, ctx: ctx, res: res, tree: tree,
		ix: newIndex(tree), sel: NewSelection(), lazy: tree.Lazy(),
		input: in, width: w, height: h,
	}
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
}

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

func (b browserModel) update(msg tea.Msg) (browserModel, tea.Cmd) {
	switch msg := msg.(type) {
	case dirLoadedMsg:
		return b.onDirLoaded(msg)
	case tea.KeyPressMsg:
		if b.filtering {
			return b.updateFilter(msg)
		}
		return b.updateNormal(msg)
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
		b.startFilter()
	}
	b.clamp()
	return b, cmd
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
			extra: []key.Binding{keyPage},
		}
	}
	return screenKeys{
		short: []key.Binding{keyMove, keySelect, keyEnter, keyUpDir, keyFilter, keyBack, keyHelp, keyQuitQ},
		extra: []key.Binding{keyPage, keyEnds},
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
	lw, rw := inner, 0
	if inner >= 56 {
		lw = (inner - 1) * 11 / 20
		rw = inner - 1 - lw
	}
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
	return strings.Join(out, "\n")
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
	case b.loadErr != "":
		left = b.theme.Error.Render("✗ " + b.loadErr)
	case b.pendingDir != "":
		left += " · loading " + b.pendingDir + "…"
	}
	return alignRight(left, b.theme.Subtle.Render(right), w)
}

func (b browserModel) hintLine() string {
	hint := func(k, d string) string { return b.theme.Accent.Render(k) + " " + b.theme.Subtle.Render(d) }
	if b.filtering {
		return strings.Join([]string{hint("↑/↓", "move"), hint("space", "select"), hint("enter", "jump"), hint("esc", "clear")}, "  ")
	}
	return strings.Join([]string{hint("space", "select"), hint("enter", "open"), hint("backspace", "up"), hint("/", "filter")}, "  ")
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
			lines = append(lines, b.renderRow(w, i == b.fcursor, b.sel.State(b.ix, m.path), pathLabel(e), b.infoFor(e), m.idx))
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
			lines = append(lines, b.renderRow(w, i == b.cursor, b.sel.State(b.ix, r.e.Path), baseLabel(r.e), b.infoFor(r.e), nil))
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

// rightLines draws the info pane for the item under the cursor.
func (b browserModel) rightLines(w, n int) []string {
	var lines []string
	add := func(s string) { lines = append(lines, " "+fitTo(s, w-2)+" ") }
	e, up, ok := b.current()
	switch {
	case !ok:
	case up:
		add(b.theme.Title.Render("Parent folder"))
		add(b.theme.Subtle.Render(parentLabel(b.dir)))
	default:
		add(b.theme.Title.Render(baseLabel(e)))
		add(b.theme.Subtle.Render(b.describe(e)))
		if b.filtering {
			add(b.theme.Subtle.Render("in " + parentLabel2(e.Path)))
		}
		switch b.sel.State(b.ix, e.Path) {
		case SelAll:
			add(b.theme.Selected.Render("● selected"))
		case SelPartial:
			add(b.theme.Selected.Render("◐ partly selected"))
		}
	}
	for len(lines) < n {
		lines = append(lines, repeat(" ", w))
	}
	return lines[:n]
}

// parentLabel2 names the folder that contains the path p.
func parentLabel2(p string) string {
	if d := parentOf(p); d != "" {
		return "/" + d
	}
	return "the repository root"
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
