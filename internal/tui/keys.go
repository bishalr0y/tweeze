package tui

import (
	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
)

var (
	keyQuit   = key.NewBinding(key.WithKeys("ctrl+c"), key.WithHelp("ctrl+c", "quit"))
	keyQuitQ  = key.NewBinding(key.WithKeys("q", "ctrl+c"), key.WithHelp("q", "quit"))
	keyHelp   = key.NewBinding(key.WithKeys("?"), key.WithHelp("?", "toggle help"))
	keyBack   = key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "back"))
	keyCancel = key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "cancel"))
	keyOpen   = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "open"))
	keyRecent = key.NewBinding(key.WithKeys("up", "down"), key.WithHelp("↑/↓", "recent repos"))
	keyMove   = key.NewBinding(key.WithKeys("up", "down", "j", "k"), key.WithHelp("↑/↓", "move"))
	keyPage   = key.NewBinding(key.WithKeys("pgup", "pgdown"), key.WithHelp("pgup/pgdn", "page"))
)

// screenKeys is a help.KeyMap built from a screen's bindings.
type screenKeys struct{ short, extra []key.Binding }

func (k screenKeys) ShortHelp() []key.Binding { return k.short }
func (k screenKeys) FullHelp() [][]key.Binding {
	return [][]key.Binding{k.short, k.extra}
}

var _ help.KeyMap = screenKeys{}
