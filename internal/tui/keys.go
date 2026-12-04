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

	// Browser.
	keyMove        = key.NewBinding(key.WithKeys("up", "down", "j", "k"), key.WithHelp("↑/↓ j/k", "move"))
	keyPage        = key.NewBinding(key.WithKeys("pgup", "pgdown"), key.WithHelp("pgup/pgdn", "page"))
	keyEnds        = key.NewBinding(key.WithKeys("home", "end", "g", "G"), key.WithHelp("g/G", "first / last"))
	keySelect      = key.NewBinding(key.WithKeys("space"), key.WithHelp("space", "select"))
	keyEnter       = key.NewBinding(key.WithKeys("enter", "right", "l"), key.WithHelp("enter", "open folder"))
	keyUpDir       = key.NewBinding(key.WithKeys("backspace", "left", "h"), key.WithHelp("backspace", "up"))
	keyFilter      = key.NewBinding(key.WithKeys("/"), key.WithHelp("/", "filter the whole repo"))
	keyRef         = key.NewBinding(key.WithKeys("b"), key.WithHelp("b", "switch branch or tag"))
	keyDownload    = key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "download selection (or the item under the cursor)"))
	keyTrack       = key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "download + track (one lock entry per item)"))
	keyToggleTrack = key.NewBinding(key.WithKeys("ctrl+t"), key.WithHelp("ctrl+t", "track in tweeze.lock on or off"))
	keyStartDL     = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "download"))
	keyComplete    = key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "complete the folder name"))
	keyOverwrite   = key.NewBinding(key.WithKeys("o"), key.WithHelp("o", "overwrite existing files"))
	keyBackDest    = key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "change the destination"))
	keyReturn      = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "back to the browser"))
	keyJump        = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "jump to item"))
	keyClear       = key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "clear filter"))
	keyScroll      = key.NewBinding(key.WithKeys("shift+up", "shift+down", "ctrl+d", "ctrl+u"), key.WithHelp("shift+↑/↓ ctrl+d/u", "scroll preview"))
	keyTab         = key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "focus the preview (then ↑/↓ scroll)"))
	keyFilMove     = key.NewBinding(key.WithKeys("up", "down", "ctrl+n", "ctrl+p"), key.WithHelp("↑/↓", "move"))
)

// screenKeys is a help.KeyMap built from a screen's bindings.
type screenKeys struct{ short, extra []key.Binding }

func (k screenKeys) ShortHelp() []key.Binding { return k.short }
func (k screenKeys) FullHelp() [][]key.Binding {
	return [][]key.Binding{k.short, k.extra}
}

var _ help.KeyMap = screenKeys{}
