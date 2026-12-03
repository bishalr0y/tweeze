package tui

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/source"
)

// maxPickerItems bounds each group's rows on screen (the cap on the list
// itself is github.MaxRefs).
const maxPickerItems = github.MaxRefs

var hexRe = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)

// Parts of the ref lists. Each is fetched on its own and shown as it arrives:
// on a big repository a list takes several seconds.
const (
	partBranches = "branches"
	partTags     = "tags"
	partDefault  = "default"
)

// refsPartMsg carries one part of the picker's lists.
type refsPartMsg struct {
	id   int
	part string
	list github.RefList // for branches and tags
	def  string         // for the default branch
	err  error
}

// refSwitchedMsg is the result of switching to another ref: the new commit
// and tree, and the folder the browser reopens in.
type refSwitchedMsg struct {
	id   int
	res  github.Resolved
	tree *github.Tree
	dir  string
	err  error
}

type pickState int

const (
	pickReady     pickState = iota // listing, filtering, choosing (lists may still be arriving)
	pickSwitching                  // resolving the chosen ref and loading its tree
)

type pickItem struct {
	name string
	tag  bool
}

// pickerModel is the "switch ref" overlay.
type pickerModel struct {
	theme   Theme
	input   textinput.Model
	state   pickState
	current string
	def     string

	branches, tags github.RefList
	items          []pickItem // what the filter lets through: branches, then tags
	cursor, offset int
	err            string // shown inside the box; the picker stays open

	moved   bool // the user has moved the cursor themselves
	pending int  // list parts still on their way
	listID  int
	swID    int // the switch whose answer is awaited
	cancel  context.CancelFunc
}

func newPicker(theme Theme, current string) *pickerModel {
	in := textinput.New()
	in.Prompt = "> "
	in.Placeholder = "filter, or type a branch, tag or commit"
	in.CharLimit = 200
	in.SetVirtualCursor(true)
	st := textinput.DefaultStyles(true)
	if !theme.Color {
		st = textinput.Styles{}
	}
	st.Cursor.Blink = false
	in.SetStyles(st)
	in.Focus()
	return &pickerModel{theme: theme, input: in, current: current, pending: 3}
}

func (p *pickerModel) stop() {
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
}

// loadRefsCmd fetches the branches, the tags and the default branch, each in
// its own command.
func loadRefsCmd(ctx context.Context, be Backend, res github.Resolved, id int) tea.Cmd {
	return tea.Batch(
		func() tea.Msg {
			l, err := be.Branches(ctx, res.Owner, res.Repo)
			return refsPartMsg{id: id, part: partBranches, list: l, err: err}
		},
		func() tea.Msg {
			l, err := be.Tags(ctx, res.Owner, res.Repo)
			return refsPartMsg{id: id, part: partTags, list: l, err: err}
		},
		func() tea.Msg {
			def, err := be.DefaultBranch(ctx, res.Owner, res.Repo)
			return refsPartMsg{id: id, part: partDefault, def: def, err: err}
		},
	)
}

// switchCmd resolves ref, loads its tree and finds the folder to reopen in: dir
// if it exists in the new ref, otherwise the root.
func switchCmd(ctx context.Context, be Backend, cur github.Resolved, ref, dir string, id int) tea.Cmd {
	return func() tea.Msg {
		res, err := be.Resolve(ctx, source.Source{Owner: cur.Owner, Repo: cur.Repo, Ref: ref})
		if err != nil {
			return refSwitchedMsg{id: id, err: err}
		}
		tree, err := be.Tree(ctx, res.Owner, res.Repo, res.Commit)
		if err != nil {
			return refSwitchedMsg{id: id, err: err}
		}
		if dir != "" {
			e, err := tree.Lookup(ctx, dir)
			switch {
			case err == nil && e.IsDir():
			case err == nil || errors.Is(err, github.ErrNotFound):
				dir = ""
			default:
				return refSwitchedMsg{id: id, err: err}
			}
		}
		if _, err := tree.Children(ctx, dir); err != nil {
			return refSwitchedMsg{id: id, err: err}
		}
		return refSwitchedMsg{id: id, res: res, tree: tree, dir: dir}
	}
}

// refilter rebuilds the list for the current text.
func (p *pickerModel) refilter() {
	q := p.input.Value()
	bn := append([]string(nil), p.branches.Names...)
	// The default branch goes first.
	for i, n := range bn {
		if n == p.def && i > 0 {
			bn = append([]string{n}, append(bn[:i:i], bn[i+1:]...)...)
			break
		}
	}
	p.items = p.items[:0]
	bm, _ := filterPaths(bn, q, maxPickerItems)
	for _, m := range bm {
		p.items = append(p.items, pickItem{name: m.path})
	}
	tm, _ := filterPaths(p.tags.Names, q, maxPickerItems)
	for _, m := range tm {
		p.items = append(p.items, pickItem{name: m.path, tag: true})
	}
	p.cursor, p.offset = 0, 0
}

// apply takes in one part of the lists. A part that failed is reported but
// does not stop the others (the default branch is only a nicety).
func (p *pickerModel) apply(msg refsPartMsg) {
	p.pending--
	switch {
	case msg.err != nil && msg.part == partDefault:
	case msg.err != nil:
		p.err = msg.err.Error()
	case msg.part == partBranches:
		p.branches = msg.list
	case msg.part == partTags:
		p.tags = msg.list
	default:
		p.def = msg.def
	}
	// More arriving behind a cursor the user moved must not move it.
	keep := ""
	if p.moved && p.cursor < len(p.items) {
		keep = p.items[p.cursor].name
	}
	p.refilter()
	for i, it := range p.items {
		if keep != "" && it.name == keep {
			p.cursor = i
			break
		}
	}
}

// target is the ref to switch to on enter and whether it is the text as typed
// rather than a listed item.
//
// The highlighted item wins when the user moved to it, or when its name
// contains what was typed. A fuzzy match alone is not enough: typing the tag
// "v14.2.3" when only the first thousand tags are listed would otherwise pick
// "v15.4.2-canary.3", which merely contains those letters in order.
func (p *pickerModel) target() (ref string, literal bool) {
	text := strings.TrimSpace(p.input.Value())
	if text == "" {
		if p.cursor < len(p.items) {
			return p.items[p.cursor].name, false
		}
		return "", false
	}
	for _, it := range p.items {
		if it.name == text {
			return text, false // an exact name beats a better-ranked fuzzy match
		}
	}
	isSHA := hexRe.MatchString(text) && len(text) >= 40
	if p.cursor < len(p.items) && !isSHA {
		name := p.items[p.cursor].name
		if p.moved || strings.Contains(strings.ToLower(name), strings.ToLower(text)) {
			return name, false
		}
	}
	return text, true
}

// literalWithMatches is true when enter would try the typed text although the
// list shows some fuzzy matches; the status line says so.
func (p *pickerModel) literalWithMatches() bool {
	_, literal := p.target()
	return literal && len(p.items) > 0
}

// lines lays the list out with its group headings. line[i] is the index of the
// item shown there, or -1 for a heading.
func (p *pickerModel) lines() (text []string, item []int) {
	add := func(s string, i int) { text, item = append(text, s), append(item, i) }
	nb := 0
	for _, it := range p.items {
		if !it.tag {
			nb++
		}
	}
	for i, it := range p.items {
		if i == 0 && nb > 0 {
			add(p.theme.Subtle.Render("branches"), -1)
		}
		if i == nb && nb < len(p.items) {
			add(p.theme.Subtle.Render("tags"), -1)
		}
		add(p.itemText(i, it), i)
	}
	return text, item
}

func (p *pickerModel) itemText(i int, it pickItem) string {
	name := it.name
	var note string
	switch {
	case !it.tag && it.name == p.def && it.name == p.current:
		note = "default · current"
	case !it.tag && it.name == p.def:
		note = "default"
	case it.name == p.current:
		note = "current"
	}
	if i == p.cursor {
		name = p.theme.Selected.Render(name)
	}
	if note != "" {
		name += " " + p.theme.Subtle.Render("("+note+")")
	}
	mark := "  "
	if i == p.cursor {
		mark = "▸ "
	}
	return mark + name
}

// scroll keeps the cursor (and its group heading) in view.
func (p *pickerModel) scroll(rows int) {
	p.cursor = max(min(p.cursor, len(p.items)-1), 0)
	_, item := p.lines()
	at := 0
	for i, it := range item {
		if it == p.cursor {
			at = i
		}
	}
	top := at
	if at > 0 && item[at-1] == -1 {
		top = at - 1 // show the heading with its first item
	}
	if top < p.offset {
		p.offset = top
	}
	if at >= p.offset+rows {
		p.offset = at - rows + 1
	}
	p.offset = max(min(p.offset, max(len(item)-rows, 0)), 0)
}

// pickerRect is the overlay's outer size and top row for a window: centred
// between the breadcrumb and the status lines, so those stay visible.
func pickerRect(w, h int) (bw, bh, y int) {
	bw = max(min(w-4, 60), 10)
	bh = min(max(h-4, 6), 18)
	y = 2 + max((h-4-bh)/2, 0)
	return bw, bh, y
}

// pickerRows is how many list lines the overlay shows.
func pickerRows(h int) int {
	_, bh, _ := pickerRect(80, h)
	return max(bh-5, 1)
}

// view draws the overlay box.
func (p *pickerModel) view(w, h int) string {
	bw, bh, _ := pickerRect(w, h)
	iw := bw - 4
	rows := max(bh-5, 1)
	p.scroll(rows)

	var status string
	switch {
	case p.err != "":
		status = p.theme.Error.Render("✗ " + p.err)
	case p.literalWithMatches():
		status = p.theme.Subtle.Render("enter tries “" + strings.TrimSpace(p.input.Value()) + "” as a ref · ↑/↓ picks a match")
	case p.pending > 0 && len(p.items) == 0:
		status = p.theme.Subtle.Render("loading branches and tags…")
	case p.pending > 0:
		status = p.theme.Subtle.Render("still loading…")
	case p.state == pickSwitching:
		status = p.theme.Subtle.Render("switching…")
	case p.branches.Truncated || p.tags.Truncated:
		status = p.theme.Subtle.Render(fmt.Sprintf("first %d of each · type a name and press enter", github.MaxRefs))
	case len(p.items) == 0 && strings.TrimSpace(p.input.Value()) != "":
		status = p.theme.Subtle.Render("no match · enter tries it as a ref")
	}

	body := []string{fitTo(p.input.View(), iw), fitTo(status, iw)}
	text, _ := p.lines()
	for i := 0; i < rows; i++ {
		line := ""
		if p.offset+i < len(text) {
			line = text[p.offset+i]
		}
		body = append(body, fitTo(line, iw))
	}
	body = append(body, p.theme.Subtle.Render("enter switch  esc cancel"))
	return helpBox(p.theme, "switch ref", strings.Join(body, "\n"), bw, bh)
}

// overlay draws box (lines of equal width) over base, centred across w cells,
// with its top at row y.
func overlay(base, box string, w, y int) string {
	bl := strings.Split(box, "\n")
	lines := strings.Split(base, "\n")
	if len(bl) == 0 || y < 0 || y+len(bl) > len(lines) {
		return base
	}
	bw := ansi.StringWidth(bl[0])
	x := max((w-bw)/2, 0)
	for i, l := range bl {
		row := lines[y+i]
		lines[y+i] = ansi.Truncate(row, x, "") + l + ansi.TruncateLeft(row, x+bw, "")
	}
	return strings.Join(lines, "\n")
}

// --- the browser's side ---------------------------------------------------

// openPicker shows the overlay and starts loading the lists.
func (b *browserModel) openPicker() tea.Cmd {
	b.pv.focused = false
	p := newPicker(b.theme, b.res.Ref)
	b.picker = p
	ctx, cancel := context.WithCancel(b.ctx)
	p.cancel = cancel
	p.listID = b.nextPickID()
	return loadRefsCmd(ctx, b.be, b.res, p.listID)
}

func (b *browserModel) nextPickID() int {
	b.pickSeq++
	return b.pickSeq
}

func (b browserModel) onRefs(msg refsPartMsg) (browserModel, tea.Cmd) {
	p := b.picker
	if p == nil || msg.id != p.listID || p.pending == 0 {
		return b, nil
	}
	if msg.err != nil && b.ctx.Err() != nil {
		return b, nil
	}
	p.apply(msg)
	return b, nil
}

func (b browserModel) updatePicker(k tea.KeyPressMsg) (browserModel, tea.Cmd) {
	p := b.picker
	rows := pickerRows(b.height)
	switch k.String() {
	case "esc":
		p.stop()
		b.picker = nil
		return b, nil
	case "enter":
		if p.state == pickSwitching {
			return b, nil
		}
		ref, _ := p.target()
		if ref == "" {
			return b, nil
		}
		p.stop() // also stops the lists still loading: they are not needed now
		p.pending = 0
		p.err = ""
		p.state = pickSwitching
		ctx, cancel := context.WithCancel(b.ctx)
		p.cancel = cancel
		p.swID = b.nextPickID()
		return b, switchCmd(ctx, b.be, b.res, ref, b.dir, p.swID)
	case "up", "ctrl+p":
		p.cursor--
		p.moved = true
	case "down", "ctrl+n":
		p.cursor++
		p.moved = true
	case "pgup":
		p.cursor -= rows
		p.moved = true
	case "pgdown":
		p.cursor += rows
		p.moved = true
	default:
		if p.state == pickSwitching {
			return b, nil
		}
		before := p.input.Value()
		var cmd tea.Cmd
		p.input, cmd = p.input.Update(k)
		if p.input.Value() != before {
			p.err = ""
			p.moved = false
			p.refilter()
		}
		return b, cmd
	}
	p.cursor = max(min(p.cursor, len(p.items)-1), 0)
	return b, nil
}

// onSwitched finishes a ref switch: the browser starts over on the new commit,
// in the same folder if it exists there, with nothing selected.
func (b browserModel) onSwitched(msg refSwitchedMsg) (browserModel, tea.Cmd) {
	p := b.picker
	if p == nil || msg.id != p.swID || p.state != pickSwitching {
		return b, nil
	}
	p.cancel = nil
	if msg.err != nil {
		if errors.Is(msg.err, context.Canceled) && b.ctx.Err() != nil {
			return b, nil
		}
		p.state = pickReady
		p.err = strings.TrimPrefix(msg.err.Error(), "ref not found: ")
		return b, nil
	}
	had := !b.sel.Empty()
	moved := msg.dir != b.dir
	nb := newBrowser(b.theme, b.ctx, b.be, msg.res, msg.tree, msg.dir, b.width, b.height)
	nb.pv.cache = b.pv.cache // blobs are the same whatever ref they are seen under
	nb.pickSeq = b.pickSeq
	notice := "switched to " + msg.res.Ref
	if b.dir != "" && moved {
		notice += " · " + path.Clean("/"+b.dir) + " is not in it, back at the root"
	}
	if had {
		notice += " · selection cleared"
	}
	nb.notice = notice
	return nb, nil
}
