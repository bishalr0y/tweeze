package tui

import (
	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
)

// loadingModel is the spinner shown while the ref is resolved and the file
// tree is fetched.
type loadingModel struct {
	theme   Theme
	spinner spinner.Model
	what    string // what is being opened, as typed
}

func newLoading(theme Theme, what string) loadingModel {
	sp := spinner.New(spinner.WithSpinner(spinner.Dot), spinner.WithStyle(theme.Accent))
	return loadingModel{theme: theme, spinner: sp, what: what}
}

func (l loadingModel) update(msg tea.Msg) (loadingModel, tea.Cmd) {
	var cmd tea.Cmd
	l.spinner, cmd = l.spinner.Update(msg)
	return l, cmd
}

func (l loadingModel) view() string {
	return l.spinner.View() + " Loading " + l.theme.Accent.Render(l.what) + "…"
}

func (l loadingModel) keys() help.KeyMap {
	return screenKeys{short: []key.Binding{keyCancel, keyHelp, keyQuitQ}}
}
