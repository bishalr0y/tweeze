package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Box-drawing pieces for the browser frame.
const (
	bTL, bTR, bBL, bBR = "╭", "╮", "╰", "╯"
	bH, bV             = "─", "│"
	bTeeL, bTeeR       = "├", "┤"
	bTeeDown, bTeeUp   = "┬", "┴"
)

// minFrameW and minFrameH are the smallest terminal the browser can draw in.
const (
	minFrameW = 30
	minFrameH = 10
)

// fitTo truncates s with an ellipsis, or pads it with spaces, to exactly w
// display cells. It understands ANSI styling.
func fitTo(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if ansi.StringWidth(s) > w {
		s = ansi.Truncate(s, w, "…")
	}
	if pad := w - ansi.StringWidth(s); pad > 0 {
		s += strings.Repeat(" ", pad)
	}
	return s
}

func repeat(s string, n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat(s, n)
}

// alignRight places left and right on one line of width w, right flush. If they
// do not both fit, right wins the space it needs and left is truncated.
func alignRight(left, right string, w int) string {
	rw := ansi.StringWidth(right)
	if rw >= w {
		return fitTo(right, w)
	}
	lw := ansi.StringWidth(left)
	if lw+1+rw > w {
		left = ansi.Truncate(left, max(w-rw-1, 0), "…")
		lw = ansi.StringWidth(left)
	}
	return left + repeat(" ", w-lw-rw) + right
}

// helpBox draws a bordered panel of the given outer size with a title and body.
func helpBox(t Theme, title, body string, w, h int) string {
	if w < 6 || h < 3 {
		return ""
	}
	border := t.Subtle
	lines := strings.Split(body, "\n")
	out := make([]string, 0, h)
	head := bTL + bH + " " + title + " "
	out = append(out, border.Render(fitTo(head+repeat(bH, w-ansi.StringWidth(head)-1), w-1)+bTR))
	for i := 0; i < h-2; i++ {
		line := ""
		if i < len(lines) {
			line = lines[i]
		}
		out = append(out, border.Render(bV)+" "+fitTo(line, w-4)+" "+border.Render(bV))
	}
	out = append(out, border.Render(bBL+repeat(bH, w-2)+bBR))
	return strings.Join(out, "\n")
}
