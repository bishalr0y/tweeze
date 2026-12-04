package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bishalr0y/tweeze/internal/fetch"
	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/humanize"
	"github.com/bishalr0y/tweeze/internal/lock"
)

// startDownloadMsg is sent by the browser when the user presses d, or a to
// download and track.
type startDownloadMsg struct{ track bool }

// dlPlanMsg is the result of planning the selection (which may need the
// network in a lazily loaded tree).
type dlPlanMsg struct {
	id   int
	plan *fetch.Plan
	err  error
}

// dlEventMsg carries one engine event. The model asks for the next one only
// after handling this one, so there is a single read outstanding.
type dlEventMsg struct {
	id int
	ev fetch.Event
}

type dlState int

const (
	dlPlanning   dlState = iota // working out the files
	dlForm                      // choosing the destination
	dlConflict                  // some files already exist
	dlRunning                   // downloading
	dlCancelling                // cancelled; waiting for the engine to stop
	dlDone
	dlFailed
)

// dlRow is one file in the progress list.
type dlRow struct {
	path  string
	size  int64
	bytes int64
	done  bool
}

// downloadModel is the download screen: destination form, conflict check,
// then live progress driven purely by fetch.Event.
type downloadModel struct {
	theme Theme
	ctx   context.Context
	be    Backend

	paths []string // what was selected, as repository paths
	id    int
	state dlState

	base  *fetch.Plan // planned for the default destination
	plan  *fetch.Plan // the plan being run
	input textinput.Model
	hint  string   // an error or note under the form
	cands []string // path completions offered by tab

	conflicts []string
	tracked   []string // destinations tweeze.lock already tracks
	force     bool

	track      bool // record the download in tweeze.lock
	cwd        string
	lockPath   string // where the lockfile is, or would be
	lockExists bool
	pending    *lock.Pending
	lockNote   string // what the summary says about tracking
	lockErr    error  // the files are down but tweeze.lock could not be written

	cancel context.CancelFunc
	events <-chan fetch.Event
	spin   spinner.Model

	total    fetch.Planned
	rows     []dlRow
	rowAt    map[string]int
	files    int   // files finished
	written  int64 // bytes of finished files
	warnings []fetch.Warning
	done     fetch.Done
	err      error

	width, height int

	leave  bool   // the screen is finished; the app goes back to the browser
	notice string // what the browser says on return
}

func newDownload(theme Theme, ctx context.Context, be Backend, paths []string, id, w, h int, track bool) downloadModel {
	in := textinput.New()
	in.Prompt = ""
	in.CharLimit = 500
	in.SetVirtualCursor(true)
	st := textinput.DefaultStyles(true)
	if !theme.Color {
		st = textinput.Styles{}
	}
	st.Cursor.Blink = false
	in.SetStyles(st)
	sp := spinner.New(spinner.WithSpinner(spinner.Dot), spinner.WithStyle(theme.Accent))
	d := downloadModel{
		theme: theme, ctx: ctx, be: be, paths: paths, id: id, track: track,
		input: in, spin: sp, rowAt: map[string]int{}, width: w, height: h,
	}
	d.cwd, _ = os.Getwd()
	d.lockPath, d.lockExists = "", false
	if p, existed, err := lock.Locate(d.cwd); err == nil {
		d.lockPath, d.lockExists = p, existed
	}
	d.setSize(w, h)
	return d
}

func (d *downloadModel) setSize(w, h int) {
	d.width, d.height = w, h
	d.input.SetWidth(max(w-4-len("destination: ")-1, 8))
}

// planCmd works out what the selection is made of.
func planCmd(ctx context.Context, tree *github.Tree, res github.Resolved, paths []string, id int) tea.Cmd {
	return func() tea.Msg {
		plan, err := fetch.NewSelectionPlan(ctx, tree, res, paths, "")
		return dlPlanMsg{id: id, plan: plan, err: err}
	}
}

// waitEvent reads the next engine event.
func waitEvent(ch <-chan fetch.Event, id int) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return dlEventMsg{id: id, ev: nil}
		}
		return dlEventMsg{id: id, ev: ev}
	}
}

// busy reports whether a download is under way (esc and ctrl+c cancel it
// instead of leaving).
func (d downloadModel) busy() bool { return d.state == dlRunning }

func (d downloadModel) update(msg tea.Msg) (downloadModel, tea.Cmd) {
	switch msg := msg.(type) {
	case dlPlanMsg:
		return d.onPlan(msg)
	case dlEventMsg:
		return d.onEvent(msg)
	case spinner.TickMsg:
		if d.state != dlRunning && d.state != dlCancelling {
			return d, nil
		}
		var cmd tea.Cmd
		d.spin, cmd = d.spin.Update(msg)
		return d, cmd
	case tea.KeyPressMsg:
		return d.onKey(msg)
	}
	if d.state == dlForm { // e.g. a paste
		return d.editInput(msg)
	}
	return d, nil
}

func (d downloadModel) onPlan(msg dlPlanMsg) (downloadModel, tea.Cmd) {
	if msg.id != d.id || d.state != dlPlanning {
		return d, nil
	}
	if msg.err != nil {
		if errors.Is(msg.err, context.Canceled) && d.ctx.Err() != nil {
			return d, nil
		}
		d.state, d.err = dlFailed, msg.err
		return d, nil
	}
	d.base = msg.plan
	d.state = dlForm
	d.input.SetValue(displayDest(msg.plan.Dest))
	d.input.CursorEnd()
	d.replan()
	return d, d.input.Focus()
}

// displayDest shows a relative destination as ./name.
func displayDest(dest string) string {
	if filepath.IsAbs(dest) || strings.HasPrefix(dest, ".") {
		return dest
	}
	return "." + string(filepath.Separator) + dest
}

// replan retargets the plan to what is in the input.
func (d *downloadModel) replan() {
	p, err := d.base.WithDest(strings.TrimSpace(d.input.Value()))
	if err != nil {
		d.hint, d.plan = err.Error(), nil // enter must not use the previous destination
		return
	}
	d.hint = ""
	d.plan = p
}

func (d downloadModel) editInput(msg tea.Msg) (downloadModel, tea.Cmd) {
	before := d.input.Value()
	var cmd tea.Cmd
	d.input, cmd = d.input.Update(msg)
	if d.input.Value() != before {
		d.cands = nil
		d.replan()
	}
	return d, cmd
}

func (d downloadModel) onKey(k tea.KeyPressMsg) (downloadModel, tea.Cmd) {
	switch d.state {
	case dlPlanning:
		if k.String() == "esc" {
			return d.finish("download cancelled"), nil
		}
	case dlForm:
		switch k.String() {
		case "esc":
			return d.finish("download cancelled"), nil
		case "enter":
			return d.submit()
		case "ctrl+t":
			d.track = !d.track
			d.hint = ""
			d.replan()
			return d, nil
		case "tab":
			d.input.SetValue(d.completeInput())
			d.input.CursorEnd()
			d.replan()
			return d, nil
		}
		return d.editInput(k)
	case dlConflict:
		switch k.String() {
		case "o", "y":
			return d.start(true)
		case "esc", "n", "backspace":
			d.state, d.conflicts, d.tracked = dlForm, nil, nil
			return d, d.input.Focus()
		}
	case dlRunning:
		if k.String() == "esc" {
			return d.stop(), nil
		}
	case dlCancelling:
	case dlDone:
		switch k.String() {
		case "enter", "esc", "q":
			note := fmt.Sprintf("downloaded %s → %s", fileCount(d.done.Files), displayDest(d.plan.Dest))
			if d.lockNote != "" {
				note += " · tracked in " + d.displayLock(d.pending.Path)
			}
			return d.finish(note), nil
		}
	case dlFailed:
		switch k.String() {
		case "enter", "esc", "q":
			return d.finish(""), nil
		}
	}
	return d, nil
}

func exist(n int) string {
	if n == 1 {
		return "exists"
	}
	return "exist"
}

// stay picks the verb that goes with n files: "stays" or "stay".
func stay(n int) string {
	if n == 1 {
		return "stays"
	}
	return "stay"
}

func entryCount(n int) string {
	if n == 1 {
		return "1 entry"
	}
	return fmt.Sprintf("%d entries", n)
}

// displayLock shows the lockfile path relative to the working directory when
// it lies inside it.
func (d downloadModel) displayLock(p string) string {
	if rel, err := filepath.Rel(d.cwd, p); err == nil {
		return displayDest(rel)
	}
	return p
}

func fileCount(n int) string {
	if n == 1 {
		return "1 file"
	}
	return fmt.Sprintf("%d files", n)
}

func (d downloadModel) finish(notice string) downloadModel {
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
	}
	d.leave, d.notice = true, notice
	return d
}

// submit checks the destination before anything is written: files that exist
// and, when tracking, destinations the lockfile already has.
func (d downloadModel) submit() (downloadModel, tea.Cmd) {
	if d.plan == nil {
		return d, nil // the destination is not valid: the hint says why
	}
	if len(d.plan.Jobs) == 0 {
		d.hint = "nothing to download"
		return d, nil
	}
	conflicts, err := d.plan.Conflicts()
	if err != nil {
		d.hint = err.Error()
		return d, nil
	}
	var tracked []string
	if d.track {
		if _, err := lock.Prepare(d.cwd, d.plan, false); err != nil {
			var at *lock.AlreadyTrackedError
			if !errors.As(err, &at) {
				d.hint = err.Error()
				return d, nil
			}
			tracked = at.Dests
		}
	}
	if len(conflicts) > 0 || len(tracked) > 0 {
		d.state, d.conflicts, d.tracked = dlConflict, conflicts, tracked
		d.input.Blur()
		return d, nil
	}
	return d.start(false)
}

func (d downloadModel) start(force bool) (downloadModel, tea.Cmd) {
	d.pending = nil
	if d.track {
		p, err := lock.Prepare(d.cwd, d.plan, force)
		if err != nil {
			d.state, d.hint = dlForm, err.Error()
			return d, d.input.Focus()
		}
		d.pending = p
	}
	ctx, cancel := context.WithCancel(d.ctx)
	d.cancel = cancel
	d.force = force
	d.state = dlRunning
	d.input.Blur()
	d.events = fetch.Run(ctx, d.be, d.plan, fetch.Options{Force: force})
	return d, tea.Batch(d.spin.Tick, waitEvent(d.events, d.id))
}

// stop cancels the run. The engine ends the stream with Failed and leaves no
// partial file; the model keeps reading until then.
func (d downloadModel) stop() downloadModel {
	if d.cancel != nil {
		d.cancel()
	}
	d.state = dlCancelling
	return d
}

func (d downloadModel) onEvent(msg dlEventMsg) (downloadModel, tea.Cmd) {
	if msg.id != d.id || (d.state != dlRunning && d.state != dlCancelling) {
		return d, nil
	}
	switch ev := msg.ev.(type) {
	case nil:
		// The stream closed without a final event: cannot happen, but never hang.
		d.state, d.err = dlFailed, errors.New("the download ended unexpectedly")
		return d, nil
	case fetch.Planned:
		d.total = ev
	case fetch.FileStarted:
		d.rowAt[ev.Path] = len(d.rows)
		d.rows = append(d.rows, dlRow{path: ev.Path, size: ev.Size})
	case fetch.Progress:
		if i, ok := d.rowAt[ev.Path]; ok && !d.rows[i].done {
			d.rows[i].bytes = max(d.rows[i].bytes, ev.Bytes)
		}
	case fetch.FileDone:
		if i, ok := d.rowAt[ev.Path]; ok {
			d.rows[i].done, d.rows[i].bytes = true, ev.Bytes
		}
		d.files++
		d.written += ev.Bytes
	case fetch.Warning:
		d.warnings = append(d.warnings, ev)
	case fetch.Done:
		d.done = ev
		d.state = dlDone
		if d.pending != nil {
			if err := d.pending.Commit(); err != nil {
				d.lockErr = err
			} else {
				d.lockNote = fmt.Sprintf("tracked %s in %s", entryCount(len(d.pending.Entries)), d.displayLock(d.pending.Path))
			}
		}
		return d, nil
	case fetch.Failed:
		if d.state == dlCancelling || errors.Is(ev.Err, context.Canceled) {
			note := "download cancelled"
			if d.files > 0 {
				note += fmt.Sprintf(" · %s already written %s in place", fileCount(d.files), stay(d.files))
			}
			return d.finish(note), nil
		}
		d.state, d.err = dlFailed, ev.Err
		return d, nil
	}
	return d, waitEvent(d.events, d.id)
}

// completeInput completes the folder name being typed: the only match, or the
// longest prefix the matches share (the candidates are then listed).
func (d *downloadModel) completeInput() string {
	got, cands := completePath(d.input.Value())
	d.cands = cands
	return got
}

// completePath completes the last element of p against the folders on disk.
func completePath(p string) (string, []string) {
	i := strings.LastIndexAny(p, "/"+string(filepath.Separator))
	dir, prefix := p[:i+1], p[i+1:]
	list := dir
	if list == "" {
		list = "."
	}
	entries, err := os.ReadDir(list)
	if err != nil {
		return p, nil
	}
	var names []string
	for _, e := range entries {
		isDir := e.IsDir()
		if !isDir && e.Type()&os.ModeSymlink != 0 {
			if st, err := os.Stat(filepath.Join(list, e.Name())); err == nil && st.IsDir() {
				isDir = true
			}
		}
		if !isDir || !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		if strings.HasPrefix(e.Name(), ".") && !strings.HasPrefix(prefix, ".") {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	switch len(names) {
	case 0:
		return p, nil
	case 1:
		return dir + names[0] + string(filepath.Separator), nil
	}
	common := names[0]
	for _, n := range names[1:] {
		for !strings.HasPrefix(n, common) {
			common = common[:len(common)-1]
		}
	}
	return dir + common, names
}

// --- rendering ---------------------------------------------------------

func (d downloadModel) title() string {
	n := len(d.paths)
	what := fmt.Sprintf("%d items", n)
	if n == 1 {
		what = "1 item"
	}
	switch {
	case d.state == dlPlanning:
		return "download " + what + "…"
	case d.plan != nil:
		return "download " + what + " → " + displayDest(d.plan.Dest)
	}
	return "download " + what
}

func (d downloadModel) view(w, h int) string {
	if w < minFrameW || h < minFrameH {
		return d.theme.Subtle.Render(fmt.Sprintf("Window too small (%d×%d): need at least %d×%d", w, h, minFrameW, minFrameH))
	}
	iw, rows := w-4, h-2
	var top, bottom []string
	switch d.state {
	case dlPlanning:
		top = []string{d.theme.Subtle.Render("working out which files to download…")}
		bottom = []string{d.theme.Subtle.Render("esc cancel")}
	case dlForm:
		top, bottom = d.formLines(iw)
	case dlConflict:
		top, bottom = d.conflictLines(iw)
	case dlRunning, dlCancelling:
		top, bottom = d.progressLines(iw, rows)
	case dlDone:
		top, bottom = d.doneLines(iw, rows)
	case dlFailed:
		top, bottom = d.failedLines(iw)
	}
	body := make([]string, 0, rows)
	body = append(body, top...)
	for len(body) < rows-len(bottom) {
		body = append(body, "")
	}
	if len(body) > rows-len(bottom) {
		body = body[:max(rows-len(bottom), 0)]
	}
	body = append(body, bottom...)
	return helpBox(d.theme, d.title(), strings.Join(body, "\n"), w, h)
}

func (d downloadModel) summaryLine() string {
	if d.plan == nil {
		return ""
	}
	files, bytes, skipped := 0, int64(0), 0
	for _, j := range d.plan.Jobs {
		if j.SkipReason() != "" {
			skipped++
			continue
		}
		files++
		bytes += j.Entry.Size
	}
	s := fmt.Sprintf("%s · %s", fileCount(files), humanize.Size(bytes))
	if skipped > 0 {
		s += fmt.Sprintf(" · %d skipped", skipped)
	}
	return s
}

func (d downloadModel) formLines(iw int) (top, bottom []string) {
	t := d.theme
	box, hintText := "[ ]", "ctrl+t to turn on"
	if d.track {
		box, hintText = "[x]", "ctrl+t to turn off"
	}
	top = append(top,
		"destination: "+d.input.View(),
		"track in tweeze.lock: "+t.Accent.Render(box)+"  "+t.Subtle.Render(hintText),
	)
	if d.track && d.plan != nil {
		where := "tweeze.lock"
		if d.lockPath != "" {
			where = d.displayLock(d.lockPath)
			if !d.lockExists {
				where += " (new)"
			}
		}
		top = append(top, t.Subtle.Render("  → "+entryCount(len(d.plan.Items))+" in "+where))
	} else {
		top = append(top, "")
	}
	top = append(top, "", t.Accent.Render(d.summaryLine()))
	for _, p := range d.paths {
		top = append(top, "  "+d.itemLabel(p))
	}
	if skip := d.skippedNote(); skip != "" {
		top = append(top, "", t.Banner.Render("⚠ "+skip))
	}
	if len(d.cands) > 0 {
		top = append(top, "", t.Subtle.Render(strings.Join(d.cands, "  ")))
	}
	if d.hint != "" {
		top = append(top, "")
		for _, l := range strings.Split(ansi.Wrap("✗ "+d.hint, iw, ""), "\n") {
			top = append(top, t.Error.Render(l))
		}
	}
	hint := "enter download  tab complete  esc cancel"
	bottom = []string{t.Subtle.Render(hint)}
	return top, bottom
}

// itemLabel shows a selected path relative to the folder the download is
// rooted at, which is how it will appear in the destination.
func (d downloadModel) itemLabel(p string) string {
	if d.base == nil || len(d.paths) < 2 {
		return p
	}
	if root := d.base.Resolved.Path; root != "" {
		return strings.TrimPrefix(p, root+"/")
	}
	return p
}

// skippedNote says what the engine will leave out, if anything.
func (d downloadModel) skippedNote() string {
	if d.plan == nil {
		return ""
	}
	n, reason := 0, ""
	for _, j := range d.plan.Jobs {
		if r := j.SkipReason(); r != "" {
			n++
			reason = r
		}
	}
	switch n {
	case 0:
		return ""
	case 1:
		return reason
	}
	return fmt.Sprintf("%d entries will be skipped (%s)", n, strings.TrimPrefix(reason, "skipped "))
}

func (d downloadModel) conflictLines(iw int) (top, bottom []string) {
	t := d.theme
	if len(d.conflicts) > 0 {
		top = append(top, t.Banner.Render(fmt.Sprintf("⚠ %s already %s in %s:", fileCount(len(d.conflicts)), exist(len(d.conflicts)), displayDest(d.plan.Dest))))
		shown := d.conflicts
		if len(shown) > 8 {
			shown = shown[:8]
		}
		for _, c := range shown {
			top = append(top, "  "+c)
		}
		if more := len(d.conflicts) - len(shown); more > 0 {
			top = append(top, t.Subtle.Render(fmt.Sprintf("  … and %d more", more)))
		}
	}
	if len(d.tracked) > 0 {
		if len(top) > 0 {
			top = append(top, "")
		}
		top = append(top, t.Banner.Render(fmt.Sprintf("⚠ already tracked in tweeze.lock (%d):", len(d.tracked))))
		for i, p := range d.tracked {
			if i == 5 {
				top = append(top, t.Subtle.Render(fmt.Sprintf("  … and %d more", len(d.tracked)-i)))
				break
			}
			top = append(top, "  "+p)
		}
		top = append(top, t.Subtle.Render("  overwriting replaces the entries and the files, local changes included"))
	}
	bottom = []string{t.Subtle.Render("o overwrite  esc change the destination")}
	return top, bottom
}

func (d downloadModel) failedLines(iw int) (top, bottom []string) {
	t := d.theme
	msg := "download failed"
	if d.err != nil {
		msg = d.err.Error()
	}
	top = append(top, t.Error.Render("✗ "+msg))
	if d.files > 0 {
		top = append(top, "", t.Subtle.Render(fmt.Sprintf("%s written before the failure %s in place.", fileCount(d.files), stay(d.files))))
	}
	return top, []string{t.Subtle.Render("enter back to the browser")}
}

func (d downloadModel) doneLines(iw, rows int) (top, bottom []string) {
	t := d.theme
	top = append(top, t.Accent.Render(fmt.Sprintf("✓ %s · %s downloaded in %s", fileCount(d.done.Files), humanize.Size(d.done.Bytes), elapsed(d.done.Elapsed))),
		"  → "+displayDest(d.plan.Dest))
	switch {
	case d.lockErr != nil:
		top = append(top, "", t.Error.Render("✗ the files are down, but tweeze.lock could not be written:"), "  "+d.lockErr.Error())
	case d.lockNote != "":
		top = append(top, "  "+t.Accent.Render("↻")+" "+d.lockNote)
	}
	top = append(top, d.warningLines(iw, max(rows-9, 1))...)
	return top, []string{t.Subtle.Render("enter back to the browser")}
}

func elapsed(e time.Duration) string {
	if e < time.Second {
		return fmt.Sprintf("%dms", e.Milliseconds())
	}
	return fmt.Sprintf("%.1fs", e.Seconds())
}

// warningLines lists the engine's warnings, at most max lines.
func (d downloadModel) warningLines(iw, max int) []string {
	if len(d.warnings) == 0 {
		return nil
	}
	out := []string{""}
	for i, w := range d.warnings {
		if i == max-1 && len(d.warnings) > max {
			out = append(out, d.theme.Subtle.Render(fmt.Sprintf("  … and %d more warnings", len(d.warnings)-i)))
			break
		}
		out = append(out, d.theme.Banner.Render("⚠ "+w.Path+": "+w.Msg))
	}
	return out
}

func (d downloadModel) progressLines(iw, rows int) (top, bottom []string) {
	t := d.theme
	var inflight int64
	for _, r := range d.rows {
		if !r.done {
			inflight += r.bytes
		}
	}
	got := d.written + inflight
	overall := fmt.Sprintf("%d/%d files · %s/%s", d.files, d.total.Files, humanize.Size(got), humanize.Size(d.total.Bytes))
	hint := "esc cancel"
	if d.state == dlCancelling {
		hint = "cancelling…"
	}
	bottom = []string{
		bar(t, got, d.total.Bytes, iw-len(overall)-2) + "  " + overall,
		t.Subtle.Render(hint),
	}
	warn := d.warningLines(iw, 4)
	avail := rows - len(bottom) - len(warn) - 1
	if avail < 1 {
		avail = 1
	}
	list := d.rows
	if len(list) > avail {
		list = list[len(list)-avail:]
	}
	for _, r := range list {
		top = append(top, d.rowLine(r, iw))
	}
	top = append(top, warn...)
	return top, bottom
}

func (d downloadModel) rowLine(r dlRow, iw int) string {
	t := d.theme
	if r.done {
		return alignRight(t.Accent.Render("✓")+" "+r.path, t.Subtle.Render(humanize.Size(r.bytes)), iw)
	}
	right := bar(t, r.bytes, r.size, 10) + fmt.Sprintf(" %3d%%", percent(r.bytes, r.size))
	return alignRight(strings.TrimSpace(d.spin.View())+" "+r.path, right, iw)
}

func percent(got, total int64) int {
	if total <= 0 {
		return 0
	}
	return int(min(got*100/total, 100))
}

// bar draws a w-cell progress bar.
func bar(t Theme, got, total int64, w int) string {
	if w < 3 {
		return ""
	}
	fill := 0
	if total > 0 {
		fill = int(min(got, total) * int64(w) / total)
	}
	return t.Accent.Render(repeat("█", fill)) + t.Subtle.Render(repeat("░", w-fill))
}

func (d downloadModel) keys() help.KeyMap {
	switch d.state {
	case dlForm:
		return screenKeys{short: []key.Binding{keyStartDL, keyComplete, keyToggleTrack, keyCancel, keyHelp}}
	case dlConflict:
		return screenKeys{short: []key.Binding{keyOverwrite, keyBackDest, keyHelp}}
	case dlRunning, dlCancelling:
		return screenKeys{short: []key.Binding{keyCancel, keyHelp}}
	case dlDone, dlFailed:
		return screenKeys{short: []key.Binding{keyReturn, keyHelp}}
	}
	return screenKeys{short: []key.Binding{keyCancel, keyHelp}}
}
