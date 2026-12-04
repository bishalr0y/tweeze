package tui

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/github/githubtest"
	"github.com/bishalr0y/tweeze/internal/source"
)

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;:?]*[A-Za-z]`)

// plain strips terminal escape codes from rendered output.
func plain(s string) string { return ansiRe.ReplaceAllString(s, "") }

// driver feeds messages to the root model and runs the commands it returns
// the way Bubble Tea would, delivering the results back. Only the UI's own
// messages are delivered; timer ticks (spinner, cursor) are dropped.
type driver struct {
	t    *testing.T
	m    *Model
	quit bool
	msgs chan tea.Msg // see pump
}

func newDriver(t *testing.T, opts Options) *driver {
	t.Helper()
	if opts.Backend == nil {
		t.Fatal("test needs a backend")
	}
	d := &driver{t: t, m: New(opts)}
	d.run(d.m.Init())
	return d
}

func (d *driver) send(msg tea.Msg) {
	d.t.Helper()
	_, cmd := d.m.Update(msg)
	d.run(cmd)
}

// step sends msg and returns the command without running it, so a test can
// look at the screen while a request is in flight.
func (d *driver) step(msg tea.Msg) tea.Cmd {
	d.t.Helper()
	_, cmd := d.m.Update(msg)
	return cmd
}

func (d *driver) run(cmd tea.Cmd) {
	d.t.Helper()
	if cmd == nil {
		return
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	var msg tea.Msg
	select {
	case msg = <-done:
	case <-time.After(3 * time.Second):
		d.t.Fatal("a command did not finish in 3s")
	}
	switch msg := msg.(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			d.run(c)
		}
	case tea.QuitMsg:
		d.quit = true
	default:
		if isUIMsg(msg) {
			d.send(msg)
		}
	}
}

// isUIMsg reports whether msg is one of the UI's own messages, as opposed to
// a timer tick or other noise the tests drop.
func isUIMsg(msg tea.Msg) bool {
	switch msg.(type) {
	case loadedMsg, recentSavedMsg, dirLoadedMsg, refsPartMsg, refSwitchedMsg,
		previewDebounceMsg, previewFetchedMsg, previewRenderedMsg,
		startDownloadMsg, dlPlanMsg, dlEventMsg:
		return true
	}
	return false
}

func (d *driver) view() string { return plain(d.m.View().Content) }

func (d *driver) typeText(s string) {
	for _, r := range s {
		d.send(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func (d *driver) key(name string) {
	d.t.Helper()
	d.send(keyMsg(name))
}

func keyMsg(name string) tea.KeyPressMsg {
	switch name {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "pgdown":
		return tea.KeyPressMsg{Code: tea.KeyPgDown}
	case "pgup":
		return tea.KeyPressMsg{Code: tea.KeyPgUp}
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	case "home":
		return tea.KeyPressMsg{Code: tea.KeyHome}
	case "end":
		return tea.KeyPressMsg{Code: tea.KeyEnd}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "ctrl+n":
		return tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl}
	case "ctrl+p":
		return tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl}
	case "ctrl+d":
		return tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "ctrl+t":
		return tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl}
	case "ctrl+u":
		return tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	}
	r := []rune(name)
	if len(r) != 1 {
		panic("unknown key " + name)
	}
	return tea.KeyPressMsg{Code: r[0], Text: name}
}

func (d *driver) contains(want ...string) {
	d.t.Helper()
	v := d.view()
	for _, w := range want {
		if !strings.Contains(v, w) {
			d.t.Errorf("screen is missing %q:\n%s", w, v)
		}
	}
}

func (d *driver) lacks(unwanted ...string) {
	d.t.Helper()
	v := d.view()
	for _, w := range unwanted {
		if strings.Contains(v, w) {
			d.t.Errorf("screen should not contain %q:\n%s", w, v)
		}
	}
}

// fakeEnv is a fake GitHub with one public repo o/r.
type fakeEnv struct {
	srv  *githubtest.Server
	repo *githubtest.Repo
}

func newFake(t *testing.T) *fakeEnv {
	t.Helper()
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	repo.Commit("main", map[string]string{
		"README.md": "# hi", "go.mod": "module x", "src/main.go": "package main", "src/util/u.go": "package util",
		"docs/guide.md": "guide",
	})
	return &fakeEnv{srv: srv, repo: repo}
}

func (f *fakeEnv) opts(token string) Options {
	return Options{Backend: f.srv.Client(token)}
}

// slowBackend delays Resolve, to prove the UI does not wait for the network.
type slowBackend struct {
	Backend
	delay   time.Duration
	started chan struct{}
}

func (s slowBackend) Resolve(ctx context.Context, src source.Source) (github.Resolved, error) {
	if s.started != nil {
		select {
		case s.started <- struct{}{}:
		default:
		}
	}
	select {
	case <-time.After(s.delay):
	case <-ctx.Done():
		return github.Resolved{}, ctx.Err()
	}
	return s.Backend.Resolve(ctx, src)
}

// fire starts a command (and the members of a batch) in the background without
// delivering results, to leave a request "in flight".
func fire(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	go func() {
		if b, ok := cmd().(tea.BatchMsg); ok {
			for _, c := range b {
				fire(c)
			}
		}
	}()
}

// bigRepo has n files named file01.txt, file02.txt, ... in the root of o/big.
func bigRepo(t *testing.T, n int) *fakeEnv {
	t.Helper()
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "big")
	files := map[string]string{}
	for i := 1; i <= n; i++ {
		files[fmt.Sprintf("file%02d.txt", i)] = strings.Repeat("x", i)
	}
	repo.Commit("main", files)
	return &fakeEnv{srv: srv, repo: repo}
}
