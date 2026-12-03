package tui

import (
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
)

// promptModel is the "owner/repo or GitHub URL" screen with the recent
// repositories listed below it.
type promptModel struct {
	theme  Theme
	input  textinput.Model
	recent []string
	sel    int    // index into recent, or -1 for "use the typed text"
	err    string // shown under the input after a failed open
}

func newPrompt(theme Theme, recent []string) promptModel {
	in := textinput.New()
	in.Prompt = "› "
	in.Placeholder = "owner/repo or GitHub URL"
	in.CharLimit = 300
	in.SetVirtualCursor(true)
	st := textinput.DefaultStyles(true)
	if !theme.Color {
		st = textinput.Styles{}
	}
	st.Cursor.Blink = false
	in.SetStyles(st)
	in.SetWidth(60)
	return promptModel{theme: theme, input: in, recent: recent, sel: -1}
}

func (p *promptModel) focus() tea.Cmd { return p.input.Focus() }

func (p *promptModel) setSize(width int) {
	p.input.SetWidth(max(min(width-6, 100), 20))
}

func (p *promptModel) setError(msg string) { p.err = msg }

func (p *promptModel) setInput(s string) {
	p.input.SetValue(s)
	p.input.CursorEnd()
	p.sel = -1
}

// update handles a message. It returns, besides the command, the text the user
// submitted (typed, or picked from the recent list), or "" if nothing was.
func (p promptModel) update(msg tea.Msg) (promptModel, tea.Cmd, string) {
	if k, ok := msg.(tea.KeyPressMsg); ok {
		switch k.String() {
		case "enter":
			raw := strings.TrimSpace(p.input.Value())
			if p.sel >= 0 && p.sel < len(p.recent) {
				raw = p.recent[p.sel]
			}
			if raw == "" {
				p.err = "type owner/repo or paste a GitHub URL"
				return p, nil, ""
			}
			p.err = ""
			return p, nil, raw
		case "down":
			if len(p.recent) > 0 {
				p.sel = min(p.sel+1, len(p.recent)-1)
			}
			return p, nil, ""
		case "up":
			if p.sel >= 0 {
				p.sel--
			}
			return p, nil, ""
		}
		// Anything else is editing: it returns control to the typed text.
		if k.Text != "" || k.String() == "backspace" || k.String() == "ctrl+u" {
			p.sel = -1
			p.err = ""
		}
	}
	var cmd tea.Cmd
	p.input, cmd = p.input.Update(msg)
	return p, cmd, ""
}

func (p *promptModel) setRecent(list []string) {
	p.recent = list
	if p.sel >= len(list) {
		p.sel = -1
	}
}

func (p promptModel) view() string {
	var b strings.Builder
	b.WriteString(p.theme.Title.Render("tweeze"))
	b.WriteString(p.theme.Subtle.Render("  pull parts of GitHub repositories"))
	b.WriteString("\n\n")
	b.WriteString("Open a repository\n")
	b.WriteString(p.input.View())
	b.WriteString("\n")
	if p.err != "" {
		b.WriteString("\n")
		b.WriteString(p.theme.Error.Render("✗ " + p.err))
		b.WriteString("\n")
	}
	if len(p.recent) > 0 {
		b.WriteString("\n")
		b.WriteString(p.theme.Subtle.Render("Recent"))
		b.WriteString("\n")
		for i, r := range p.recent {
			if i == p.sel {
				b.WriteString(p.theme.Selected.Render("▸ " + r))
			} else {
				b.WriteString("  " + p.theme.Accent.Render(r))
			}
			b.WriteString("\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func (p promptModel) keys() help.KeyMap {
	short := []key.Binding{keyOpen}
	if len(p.recent) > 0 {
		short = append(short, keyRecent)
	}
	short = append(short, keyHelp, keyQuit)
	return screenKeys{short: short}
}
