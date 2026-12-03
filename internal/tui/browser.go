package tui

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"

	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/humanize"
)

// browserModel is a placeholder for the repository browser: it lists the
// entries of one directory so the shell can be exercised end to end. The real
// browser (navigation, selection, filtering) replaces it in a later issue.
type browserModel struct {
	theme   Theme
	res     github.Resolved
	dir     string
	entries []github.Entry
	lazy    bool
	cursor  int
	offset  int
	height  int
}

func newBrowser(theme Theme, res github.Resolved, tree *github.Tree, dir string, height int) browserModel {
	var entries []github.Entry
	for _, e := range tree.All() {
		parent := path.Dir(e.Path)
		if parent == "." {
			parent = ""
		}
		if parent == dir {
			entries = append(entries, e)
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir() != entries[j].IsDir() {
			return entries[i].IsDir()
		}
		return entries[i].Path < entries[j].Path
	})
	return browserModel{theme: theme, res: res, dir: dir, entries: entries, lazy: tree.Lazy(), height: height}
}

func (b *browserModel) setSize(height int) {
	b.height = height
	b.clamp()
}

func (b *browserModel) visible() int { return max(b.height-3, 3) }

func (b *browserModel) clamp() {
	b.cursor = max(min(b.cursor, len(b.entries)-1), 0)
	if b.cursor < b.offset {
		b.offset = b.cursor
	}
	if b.cursor >= b.offset+b.visible() {
		b.offset = b.cursor - b.visible() + 1
	}
}

func (b browserModel) update(msg tea.Msg) (browserModel, tea.Cmd) {
	if k, ok := msg.(tea.KeyPressMsg); ok {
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
			b.cursor = len(b.entries) - 1
		}
		b.clamp()
	}
	return b, nil
}

func (b browserModel) view() string {
	var s strings.Builder
	title := fmt.Sprintf("%s/%s @ %s", b.res.Owner, b.res.Repo, b.res.Ref)
	s.WriteString(b.theme.Title.Render(title) + b.theme.Subtle.Render(" ("+short(b.res.Commit)+")"))
	s.WriteString("\n")
	crumb := "/"
	if b.dir != "" {
		crumb = "/ " + strings.ReplaceAll(b.dir, "/", " / ")
	}
	s.WriteString(b.theme.Subtle.Render(crumb) + "\n")

	if len(b.entries) == 0 {
		s.WriteString(b.theme.Subtle.Render("(empty)"))
		return s.String()
	}
	end := min(b.offset+b.visible(), len(b.entries))
	for i := b.offset; i < end; i++ {
		e := b.entries[i]
		name := path.Base(e.Path)
		right := humanize.Size(e.Size)
		switch {
		case e.IsDir():
			name += "/"
			right = ""
		case e.Type == github.TypeCommit:
			right = "submodule"
		}
		line := fmt.Sprintf("%-40s %9s", name, right)
		if i == b.cursor {
			s.WriteString(b.theme.Selected.Render("▸ " + line))
		} else {
			s.WriteString("  " + line)
		}
		s.WriteString("\n")
	}
	more := ""
	if len(b.entries) > end-b.offset {
		more = fmt.Sprintf("  (%d–%d of %d)", b.offset+1, end, len(b.entries))
	}
	note := fmt.Sprintf("%d entries%s", len(b.entries), more)
	if b.lazy {
		note += " · large repository, folders load as you open them"
	}
	s.WriteString(b.theme.Subtle.Render(note))
	return s.String()
}

func (b browserModel) keys() help.KeyMap {
	return screenKeys{
		short: []key.Binding{keyMove, keyBack, keyHelp, keyQuitQ},
		extra: []key.Binding{keyPage},
	}
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}
