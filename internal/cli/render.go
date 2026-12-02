package cli

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/bishalr0y/tweeze/internal/fetch"
)

// renderer turns engine events into output.
type renderer interface {
	Event(ev fetch.Event)
}

// newRenderer picks the live terminal UI when stderr is a terminal and color is
// allowed, and plain line output otherwise (pipes, CI, --no-color, NO_COLOR).
// dest is how the destination is shown in the header.
func newRenderer(a *app, plan *fetch.Plan, dest string) renderer {
	if a.env.IsTerminal(a.env.Err) && a.color() {
		return &fancyRenderer{out: a.out, err: a.err, plan: plan, dest: dest, inflight: map[string]int64{}}
	}
	return &plainRenderer{out: a.out, err: a.err, plan: plan, dest: dest}
}

func headerLines(plan *fetch.Plan, dest string, p fetch.Planned) (string, string) {
	r := plan.Resolved
	l1 := fmt.Sprintf("→ %s/%s @ %s (%s)", r.Owner, r.Repo, r.Ref, short(r.Commit))
	if r.Path != "" {
		l1 += "  " + r.Path
	}
	l2 := fmt.Sprintf("  %s, %s → %s", plural(p.Files, "file"), humanSize(p.Bytes), dest)
	return l1, l2
}

func summary(d fetch.Done) string {
	return fmt.Sprintf("✓ %s downloaded in %s", plural(d.Files, "file"), formatDuration(d.Elapsed))
}

// plainRenderer: no bars, no color, one line per file plus a summary. File
// lines and the summary are results (stdout); warnings go to stderr.
type plainRenderer struct {
	out, err io.Writer
	plan     *fetch.Plan
	dest     string
}

func (r *plainRenderer) Event(ev fetch.Event) {
	switch ev := ev.(type) {
	case fetch.Planned:
		l1, l2 := headerLines(r.plan, r.dest, ev)
		_, _ = fmt.Fprintln(r.out, l1)
		_, _ = fmt.Fprintln(r.out, l2)
	case fetch.FileDone:
		_, _ = fmt.Fprintf(r.out, "  %s\n", ev.Path)
	case fetch.Warning:
		_, _ = fmt.Fprintf(r.err, "warning: %s: %s\n", ev.Path, ev.Msg)
	case fetch.Done:
		_, _ = fmt.Fprintln(r.out, summary(ev))
	}
}

const (
	clearLine = "\r\x1b[2K"
	green     = "\x1b[32m"
	yellow    = "\x1b[33m"
	reset     = "\x1b[0m"
	barWidth  = 30
	redrawGap = 80 * time.Millisecond
)

// fancyRenderer draws a live progress bar on stderr and prints the final
// summary to stdout.
type fancyRenderer struct {
	out, err io.Writer
	plan     *fetch.Plan
	dest     string

	planned   fetch.Planned
	doneFiles int
	doneBytes int64
	inflight  map[string]int64
	lastDraw  time.Time
	drawn     bool
}

func (r *fancyRenderer) Event(ev fetch.Event) {
	switch ev := ev.(type) {
	case fetch.Planned:
		r.planned = ev
		l1, l2 := headerLines(r.plan, r.dest, ev)
		_, _ = fmt.Fprintln(r.err, l1)
		_, _ = fmt.Fprintln(r.err, l2)
		r.draw(true)
	case fetch.FileStarted:
		r.inflight[ev.Path] = 0
	case fetch.Progress:
		r.inflight[ev.Path] = ev.Bytes
		r.draw(false)
	case fetch.FileDone:
		delete(r.inflight, ev.Path)
		r.doneFiles++
		r.doneBytes += ev.Bytes
		r.draw(false)
	case fetch.Warning:
		r.erase()
		_, _ = fmt.Fprintf(r.err, "%swarning:%s %s: %s\n", yellow, reset, ev.Path, ev.Msg)
		r.draw(true)
	case fetch.Done:
		r.draw(true)
		_, _ = fmt.Fprintln(r.err)
		_, _ = fmt.Fprintln(r.out, summary(ev))
	case fetch.Failed:
		r.erase()
	}
}

func (r *fancyRenderer) erase() {
	if r.drawn {
		_, _ = fmt.Fprint(r.err, clearLine)
		r.drawn = false
	}
}

func (r *fancyRenderer) draw(force bool) {
	if !force && time.Since(r.lastDraw) < redrawGap {
		return
	}
	r.lastDraw = time.Now()
	bytes := r.doneBytes
	for _, b := range r.inflight {
		bytes += b
	}
	frac := 1.0
	switch {
	case r.planned.Bytes > 0:
		frac = float64(bytes) / float64(r.planned.Bytes)
	case r.planned.Files > 0:
		frac = float64(r.doneFiles) / float64(r.planned.Files)
	}
	frac = min(max(frac, 0), 1)
	filled := int(frac * barWidth)
	bar := green + strings.Repeat("█", filled) + reset + strings.Repeat("░", barWidth-filled)
	_, _ = fmt.Fprintf(r.err, "%s  %s  %d/%d  %s", clearLine, bar, r.doneFiles, r.planned.Files, humanSize(bytes))
	r.drawn = true
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// humanSize formats a byte count as B, KB or MB (1024-based).
func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	v := float64(n) / float64(div)
	suffix := []string{"KB", "MB", "GB", "TB"}[exp]
	if v >= 10 {
		return fmt.Sprintf("%.0f %s", v, suffix)
	}
	return strings.TrimSuffix(fmt.Sprintf("%.1f", v), ".0") + " " + suffix
}

func formatDuration(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return fmt.Sprintf("%.1fs", d.Seconds())
}

// displayDest shows relative destinations as ./name.
func displayDest(dest string) string {
	if filepath.IsAbs(dest) || strings.HasPrefix(dest, ".") {
		return dest
	}
	return "." + string(filepath.Separator) + dest
}
