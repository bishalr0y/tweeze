package tui_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bishalr0y/tweeze/internal/cli"
	"github.com/bishalr0y/tweeze/internal/github/githubtest"
	"github.com/bishalr0y/tweeze/internal/lock"
	"github.com/bishalr0y/tweeze/internal/tui"
)

// These tests hold the TUI to what "tweeze add" writes: the lockfile it
// produces for a source must equal the one the command produces.

func fakeGitHub(t *testing.T) *githubtest.Server {
	t.Helper()
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Apply("main",
		githubtest.File("README.md", "# readme\n"),
		githubtest.File("d/a.txt", "A"),
		githubtest.File("d/b.txt", "BB"),
		githubtest.File("d/sub/c.txt", "CCC"),
		githubtest.File("other/o.txt", "O"),
	)
	return srv
}

// project makes a git project directory and works in it.
func project(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	return dir
}

// runAdd runs "tweeze add" against the fake in the working directory.
func runAdd(t *testing.T, srv *githubtest.Server, args ...string) {
	t.Helper()
	t.Setenv("TWEEZE_API_URL", srv.APIURL())
	t.Setenv("TWEEZE_RAW_URL", srv.RawURL())
	t.Setenv("GITHUB_TOKEN", "tok")
	var out, errOut bytes.Buffer
	if code := cli.ExecuteContext(context.Background(), append([]string{"add"}, args...), cli.DefaultEnv(&out, &errOut)); code != 0 {
		t.Fatalf("tweeze add %v: exit %d: %s%s", args, code, out.String(), errOut.String())
	}
}

// screen drives the real model: it delivers the messages commands produce,
// skipping the timer ticks that would never stop.
type screen struct {
	t *testing.T
	m *tui.Model
}

func newScreen(t *testing.T, srv *githubtest.Server, initial string) *screen {
	t.Helper()
	s := &screen{t: t, m: tui.New(tui.Options{Backend: srv.Client("tok"), Initial: initial})}
	s.run(s.m.Init())
	s.send(tea.WindowSizeMsg{Width: 90, Height: 30})
	return s
}

func (s *screen) run(cmd tea.Cmd) {
	s.t.Helper()
	if cmd == nil {
		return
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	var msg tea.Msg
	select {
	case msg = <-done:
	case <-time.After(5 * time.Second):
		s.t.Fatalf("a command did not finish; screen:\n%s", s.view())
	}
	switch m := msg.(type) {
	case nil, tea.QuitMsg:
	case tea.BatchMsg:
		for _, c := range m {
			s.run(c)
		}
	default:
		if name := fmt.Sprintf("%T", msg); strings.Contains(name, "Tick") || strings.Contains(name, "Blink") {
			return
		}
		s.send(msg)
	}
}

func (s *screen) send(msg tea.Msg) {
	s.t.Helper()
	_, cmd := s.m.Update(msg)
	s.run(cmd)
}

var ansiSeq = regexp.MustCompile(`\x1b\[[0-9;:?]*[A-Za-z]`)

func (s *screen) view() string { return ansiSeq.ReplaceAllString(s.m.View().Content, "") }

func (s *screen) key(names ...string) {
	s.t.Helper()
	for _, n := range names {
		switch n {
		case "enter":
			s.send(tea.KeyPressMsg{Code: tea.KeyEnter})
		case "down":
			s.send(tea.KeyPressMsg{Code: tea.KeyDown})
		case "up":
			s.send(tea.KeyPressMsg{Code: tea.KeyUp})
		case "home":
			s.send(tea.KeyPressMsg{Code: tea.KeyHome})
		case "backspace":
			s.send(tea.KeyPressMsg{Code: tea.KeyBackspace})
		case "space":
			s.send(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
		default:
			s.send(tea.KeyPressMsg{Code: []rune(n)[0], Text: n})
		}
	}
}

func (s *screen) typeText(text string) {
	s.t.Helper()
	for _, r := range text {
		s.send(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

// cursorOn moves the cursor to the entry with this label ("d/", "README.md").
func (s *screen) cursorOn(label string) {
	s.t.Helper()
	s.key("home")
	for i := 0; i < 20; i++ {
		for _, l := range strings.Split(s.view(), "\n") {
			if strings.Contains(l, "▸") && strings.Contains(l, " "+label+" ") {
				return
			}
		}
		s.key("down")
	}
	s.t.Fatalf("no %q:\n%s", label, s.view())
}

// destination replaces the destination on the form.
func (s *screen) destination(dest string) {
	s.t.Helper()
	for i := 0; i < 40; i++ {
		s.key("backspace")
	}
	s.typeText(dest)
}

func entriesByDest(t *testing.T, dir string) []lock.Entry {
	t.Helper()
	lf, err := lock.Load(filepath.Join(dir, lock.FileName))
	if err != nil {
		t.Fatal(err)
	}
	es := append([]lock.Entry(nil), lf.Entries...)
	sort.Slice(es, func(i, j int) bool { return es[i].Dest < es[j].Dest })
	return es
}

func TestTUITrackingWritesTheSameLockfileAsAdd(t *testing.T) {
	srv := fakeGitHub(t)

	cli := project(t)
	runAdd(t, srv, "o/r/d", "-o", "vendor/d")
	want, err := os.ReadFile(filepath.Join(cli, lock.FileName))
	if err != nil {
		t.Fatal(err)
	}

	proj := project(t)
	s := newScreen(t, srv, "o/r")
	s.cursorOn("d/")
	s.key("a")
	s.destination("vendor/d")
	s.key("enter")
	if v := s.view(); !strings.Contains(v, "tracked 1 entry in ."+string(filepath.Separator)+lock.FileName) {
		t.Fatalf("not tracked:\n%s", v)
	}
	got, err := os.ReadFile(filepath.Join(proj, lock.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("the TUI's lockfile differs from the one `tweeze add` writes:\n--- tweeze add\n%s\n--- TUI\n%s", want, got)
	}
	// And the files are the same ones.
	for _, f := range []string{"a.txt", "b.txt", "sub/c.txt"} {
		a, _ := os.ReadFile(filepath.Join(cli, "vendor", "d", f))
		b, _ := os.ReadFile(filepath.Join(proj, "vendor", "d", f))
		if len(a) == 0 || string(a) != string(b) {
			t.Errorf("%s differs: %q vs %q", f, a, b)
		}
	}
}

func TestTUITrackingAFileWritesTheSameLockfileAsAdd(t *testing.T) {
	srv := fakeGitHub(t)
	cli := project(t)
	runAdd(t, srv, "o/r/README.md", "-o", "docs/README.md")
	want, _ := os.ReadFile(filepath.Join(cli, lock.FileName))

	proj := project(t)
	s := newScreen(t, srv, "o/r")
	s.cursorOn("README.md")
	s.key("a")
	s.destination("docs/README.md")
	s.key("enter")
	got, err := os.ReadFile(filepath.Join(proj, lock.FileName))
	if err != nil || string(got) != string(want) {
		t.Errorf("--- tweeze add\n%s\n--- TUI\n%s (%v)", want, got, err)
	}
}

// Selecting several items tracks each as "tweeze add" would track it alone,
// at the same place beneath the chosen destination.
func TestTUIMultiSelectTrackingEqualsOneAddPerItem(t *testing.T) {
	srv := fakeGitHub(t)

	cli := project(t)
	runAdd(t, srv, "o/r/d/sub", "-o", "out/sub")
	runAdd(t, srv, "o/r/d/a.txt", "-o", "out/a.txt")
	runAdd(t, srv, "o/r/d/b.txt", "-o", "out/b.txt")
	want := entriesByDest(t, cli)

	proj := project(t)
	s := newScreen(t, srv, "o/r/d")
	for _, label := range []string{"sub/", "a.txt", "b.txt"} {
		s.cursorOn(label)
		s.key("space")
	}
	s.key("a")
	s.destination("out")
	s.key("enter")
	if v := s.view(); !strings.Contains(v, "tracked 3 entries in ."+string(filepath.Separator)+lock.FileName) {
		t.Fatalf("not tracked:\n%s", v)
	}
	got := entriesByDest(t, proj)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("entries differ from three `tweeze add` runs:\n--- tweeze add\n%+v\n--- TUI\n%+v", want, got)
	}
}
