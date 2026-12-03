package tui

import (
	"charm.land/lipgloss/v2"
)

// Theme holds every style the UI uses, so colors live in one place. With color
// off (--no-color, NO_COLOR) it keeps only attributes such as bold and faint.
type Theme struct {
	Color bool

	Title    lipgloss.Style // screen titles
	Subtle   lipgloss.Style // secondary text
	Error    lipgloss.Style
	Banner   lipgloss.Style // the unauthenticated warning
	Selected lipgloss.Style // highlighted list row
	Accent   lipgloss.Style // repo names, spinner
	Plain    lipgloss.Style // ordinary text
}

// NewTheme returns the color theme, or the plain one when color is false.
func NewTheme(color bool) Theme {
	t := Theme{Color: color}
	if !color {
		t.Title = lipgloss.NewStyle().Bold(true)
		t.Subtle = lipgloss.NewStyle().Faint(true)
		t.Error = lipgloss.NewStyle().Bold(true)
		t.Banner = lipgloss.NewStyle().Bold(true)
		t.Selected = lipgloss.NewStyle().Bold(true)
		t.Accent = lipgloss.NewStyle()
		t.Plain = lipgloss.NewStyle()
		return t
	}
	t.Title = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("99"))
	t.Subtle = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	t.Error = lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
	t.Banner = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	t.Selected = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("212"))
	t.Accent = lipgloss.NewStyle().Foreground(lipgloss.Color("86"))
	t.Plain = lipgloss.NewStyle()
	return t
}
