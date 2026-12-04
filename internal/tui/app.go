package tui

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"

	"charm.land/bubbles/v2/help"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/source"
)

// Options configures the UI.
type Options struct {
	// Backend supplies GitHub data (required).
	Backend Backend
	// Recent remembers opened repositories. Nil keeps them in memory only.
	Recent RecentStore
	// Initial, if not empty, is opened immediately (any <source> form). With
	// it empty the repo prompt is shown.
	Initial string
	// Color enables colors. Off for --no-color and NO_COLOR.
	Color bool
	// Context bounds every request the UI makes. Defaults to Background.
	Context context.Context
}

// Run starts the UI and blocks until the user quits. ctx cancels it.
func Run(ctx context.Context, opts Options) error {
	opts.Context = ctx
	popts := []tea.ProgramOption{tea.WithContext(ctx)}
	if !opts.Color {
		popts = append(popts, tea.WithColorProfile(colorprofile.Ascii))
	}
	_, err := tea.NewProgram(New(opts), popts...).Run()
	if errors.Is(err, context.Canceled) || errors.Is(err, tea.ErrProgramKilled) {
		return nil
	}
	return err
}

type screen int

const (
	screenPrompt screen = iota
	screenLoading
	screenBrowser
	screenDownload
)

// loadedMsg is the result of resolving a source and fetching its tree.
type loadedMsg struct {
	id   int
	res  github.Resolved
	tree *github.Tree
	dir  string // the directory the browser opens in
	err  error
}

// recentSavedMsg is sent after a repository was recorded and carries the
// updated list. Recording errors are ignored: remembering repositories is a
// convenience.
type recentSavedMsg struct{ list []string }

// Model is the root model: it owns the screens and routes messages to the
// active one. Every network call runs as a tea.Cmd.
type Model struct {
	opts   Options
	theme  Theme
	recent RecentStore

	width, height int
	screen        screen
	help          help.Model
	showHelp      bool
	banner        bool

	prompt   promptModel
	loading  loadingModel
	browser  browserModel
	download downloadModel
	dlID     int

	ctx    context.Context
	loadID int
	cancel context.CancelFunc
}

// New returns the root model.
func New(opts Options) *Model {
	theme := NewTheme(opts.Color)
	recent := opts.Recent
	if recent == nil {
		recent = &memoryRecent{}
	}
	ctx := opts.Context
	if ctx == nil {
		ctx = context.Background()
	}
	h := help.New()
	h.ShowAll = true
	if !opts.Color {
		h.Styles = help.Styles{}
	}
	return &Model{
		ctx:    ctx,
		opts:   opts,
		theme:  theme,
		recent: recent,
		width:  80, height: 24,
		help:   h,
		banner: opts.Backend != nil && !opts.Backend.Authenticated(),
		prompt: newPrompt(theme, recent.List()),
	}
}

// Init focuses the prompt and, if an initial source was given, starts loading it.
func (m *Model) Init() tea.Cmd {
	cmds := []tea.Cmd{m.prompt.focus()}
	if m.opts.Initial != "" {
		cmds = append(cmds, m.open(m.opts.Initial))
	}
	return tea.Batch(cmds...)
}

// Update routes messages.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.prompt.setSize(m.width)
		m.help.SetWidth(m.width)
		m.download.setSize(m.width, m.browserHeight())
		return m, m.browser.resize(m.width, m.browserHeight())

	case tea.KeyPressMsg:
		if cmd, handled := m.handleGlobalKey(msg); handled {
			return m, cmd
		}

	case loadedMsg:
		return m.onLoaded(msg)

	case startDownloadMsg:
		return m.beginDownload(msg.track)

	case dlPlanMsg, dlEventMsg:
		return m.routeDownload(msg)

	case recentSavedMsg:
		m.prompt.setRecent(msg.list)
		return m, nil
	}

	var cmd tea.Cmd
	switch m.screen {
	case screenPrompt:
		var submitted string
		m.prompt, cmd, submitted = m.prompt.update(msg)
		if submitted != "" {
			return m, tea.Batch(cmd, m.open(submitted))
		}
	case screenLoading:
		m.loading, cmd = m.loading.update(msg)
	case screenBrowser:
		m.browser, cmd = m.browser.update(msg)
	case screenDownload:
		return m.routeDownload(msg)
	}
	return m, cmd
}

// beginDownload opens the download screen for the selection, or for the item
// under the cursor when nothing is selected.
func (m *Model) beginDownload(track bool) (tea.Model, tea.Cmd) {
	if m.screen != screenBrowser {
		return m, nil
	}
	paths := m.browser.downloadPaths()
	if len(paths) == 0 {
		m.browser.notice = "nothing to download here: select something with space"
		return m, nil
	}
	m.dlID++
	m.download = newDownload(m.theme, m.ctx, m.opts.Backend, paths, m.dlID, m.width, m.browserHeight(), track)
	m.screen = screenDownload
	return m, planCmd(m.ctx, m.browser.tree, m.browser.res, paths, m.dlID)
}

// routeDownload hands a message to the download screen and, once the screen is
// finished, returns to the browser with its notice.
func (m *Model) routeDownload(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	m.download, cmd = m.download.update(msg)
	if m.screen == screenDownload && m.download.leave {
		m.screen = screenBrowser
		m.browser.notice = m.download.notice
		m.browser.tracked = trackedPaths(m.browser.res) // a download may have added entries
		m.download = downloadModel{}
	}
	return m, cmd
}

// handleGlobalKey handles keys that work on every screen. It reports whether
// the key was consumed.
func (m *Model) handleGlobalKey(k tea.KeyPressMsg) (tea.Cmd, bool) {
	switch k.String() {
	case "ctrl+c":
		if m.screen == screenDownload && m.download.busy() {
			var cmd tea.Cmd
			m.download, cmd = m.download.update(tea.KeyPressMsg{Code: tea.KeyEscape})
			return cmd, true // cancel the download; a second ctrl+c quits
		}
		m.stopLoading()
		if m.screen == screenDownload {
			m.download = m.download.finish("")
		}
		return tea.Quit, true
	case "?":
		if m.screen == screenBrowser && m.browser.picker != nil {
			return nil, false // text in the picker
		}
		if m.screen == screenDownload && m.download.state == dlForm {
			return nil, false // text in the destination
		}
		m.showHelp = !m.showHelp
		return nil, true
	}
	if m.showHelp {
		// The overlay is modal: esc closes it and nothing else gets through.
		if k.String() == "esc" {
			m.showHelp = false
		}
		return nil, true
	}
	switch m.screen {
	case screenLoading:
		switch k.String() {
		case "esc":
			m.stopLoading()
			m.screen = screenPrompt
			return m.prompt.focus(), true
		case "q":
			m.stopLoading()
			return tea.Quit, true
		}
	case screenBrowser:
		if m.browser.filtering || m.browser.picker != nil {
			return nil, false // esc clears the filter or closes the picker; q is text
		}
		if m.browser.pv.focused && k.String() == "esc" {
			return nil, false // esc hands focus back from the preview
		}
		switch k.String() {
		case "esc":
			m.screen = screenPrompt
			return m.prompt.focus(), true
		case "q":
			return tea.Quit, true
		}
	case screenDownload:
		return nil, false // the screen has its own esc, and q is text in the destination
	case screenPrompt:
		if k.String() == "esc" {
			return tea.Quit, true
		}
	}
	return nil, false
}

func (m *Model) stopLoading() {
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
}

// open parses a source and starts loading it, or shows why it can't.
func (m *Model) open(raw string) tea.Cmd {
	src, err := source.Parse(raw)
	if err != nil {
		m.screen = screenPrompt
		m.prompt.setInput(raw)
		m.prompt.setError(strings.TrimPrefix(err.Error(), "invalid source "))
		return m.prompt.focus()
	}
	m.stopLoading()
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancel = cancel
	m.loadID++
	m.prompt.setInput(raw)
	m.loading = newLoading(m.theme, raw)
	m.screen = screenLoading
	return tea.Batch(m.loading.spinner.Tick, loadCmd(ctx, m.opts.Backend, src, m.loadID))
}

// loadCmd resolves src, fetches its tree and preloads the directory to open.
func loadCmd(ctx context.Context, b Backend, src source.Source, id int) tea.Cmd {
	return func() tea.Msg {
		res, err := b.Resolve(ctx, src)
		if err != nil {
			return loadedMsg{id: id, err: err}
		}
		tree, err := b.Tree(ctx, res.Owner, res.Repo, res.Commit)
		if err != nil {
			return loadedMsg{id: id, err: err}
		}
		// A path opens the browser at that directory; a file opens its parent.
		dir := res.Path
		if dir != "" {
			e, err := tree.Lookup(ctx, dir)
			if err != nil {
				return loadedMsg{id: id, err: err}
			}
			if !e.IsDir() {
				dir = path.Dir(dir)
				if dir == "." {
					dir = ""
				}
			}
		}
		if _, err := tree.Children(ctx, dir); err != nil {
			return loadedMsg{id: id, err: err}
		}
		return loadedMsg{id: id, res: res, tree: tree, dir: dir}
	}
}

func (m *Model) onLoaded(msg loadedMsg) (tea.Model, tea.Cmd) {
	if msg.id != m.loadID || m.screen != screenLoading {
		return m, nil // cancelled or superseded
	}
	m.stopLoading()
	if msg.err != nil {
		if errors.Is(msg.err, context.Canceled) {
			return m, nil
		}
		m.screen = screenPrompt
		m.prompt.setError(msg.err.Error())
		return m, m.prompt.focus()
	}
	m.browser = newBrowser(m.theme, m.ctx, m.opts.Backend, msg.res, msg.tree, msg.dir, m.width, m.browserHeight())
	previewCmd := m.browser.syncPreview()
	m.screen = screenBrowser
	repo := msg.res.Owner + "/" + msg.res.Repo
	recent := m.recent
	return m, tea.Batch(previewCmd, func() tea.Msg {
		_ = recent.Add(repo)
		return recentSavedMsg{list: recent.List()}
	})
}

// browserHeight is the height of the browser frame: the whole window, less the
// banner. The frame carries its own status and key hints.
func (m *Model) browserHeight() int {
	h := m.height
	if m.bannerVisible() {
		h -= 3
	}
	return max(h, 1)
}

// bannerVisible reports whether the unauthenticated warning is drawn. On the
// browser screen a very short window gives its rows to the browser instead.
func (m *Model) bannerVisible() bool {
	if !m.banner {
		return false
	}
	return m.screen != screenBrowser || m.height >= minFrameH+3
}

// SelectedPaths returns what is selected in the browser, as repository paths
// for the download screen: a folder when all of it is selected, otherwise its
// selected files. Empty outside the browser.
func (m *Model) SelectedPaths() []string {
	if m.screen != screenBrowser {
		return nil
	}
	return m.browser.selectedPaths()
}

func (m *Model) currentKeys() help.KeyMap {
	switch m.screen {
	case screenLoading:
		return m.loading.keys()
	case screenBrowser:
		return m.browser.keys()
	case screenDownload:
		return m.download.keys()
	}
	return m.prompt.keys()
}

// View renders the active screen with the banner on top and key hints below.
func (m *Model) View() tea.View {
	var parts []string
	if m.bannerVisible() {
		parts = append(parts, m.theme.Banner.Render(
			"⚠ Not signed in: GitHub allows only 60 requests/hour and hides private repositories.\n"+
				"  Run `gh auth login` or set GITHUB_TOKEN."))
	}
	sep := "\n\n"
	switch m.screen {
	case screenLoading:
		parts = append(parts, m.loading.view())
	case screenBrowser:
		// The browser draws its own status and key hints; the help overlay
		// replaces its frame rather than growing the screen.
		if m.showHelp {
			parts = append(parts, helpBox(m.theme, "Keys", bindingList(m.currentKeys()), m.width, m.browserHeight()))
		} else {
			parts = append(parts, m.browser.view())
		}
	case screenDownload:
		if m.showHelp {
			parts = append(parts, helpBox(m.theme, "Keys", bindingList(m.currentKeys()), m.width, m.browserHeight()))
		} else {
			parts = append(parts, m.download.view(m.width, m.browserHeight()))
		}
	default:
		parts = append(parts, m.prompt.view())
	}
	if m.screen != screenBrowser && m.screen != screenDownload {
		if m.showHelp {
			parts = append(parts, m.theme.Title.Render("Keys")+"\n"+m.help.View(m.currentKeys()))
		} else {
			parts = append(parts, m.theme.Subtle.Render(m.shortHelp()))
		}
	}
	v := tea.NewView(strings.Join(parts, sep))
	v.AltScreen = true
	v.WindowTitle = "tweeze"
	return v
}

func (m *Model) shortHelp() string {
	h := m.help
	h.ShowAll = false
	return h.View(m.currentKeys())
}

// bindingList lays every key binding out as one "key  description" line each.
func bindingList(k help.KeyMap) string {
	var lines []string
	for _, group := range k.FullHelp() {
		for _, b := range group {
			if !b.Enabled() {
				continue
			}
			h := b.Help()
			lines = append(lines, fmt.Sprintf("%-24s %s", h.Key, h.Desc))
		}
	}
	return strings.Join(lines, "\n")
}
