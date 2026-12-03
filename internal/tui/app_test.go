package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/github/githubtest"
	"github.com/bishalr0y/tweeze/internal/source"
)

func TestPromptSubmitShowsSpinnerThenTheTree(t *testing.T) {
	f := newFake(t)
	d := newDriver(t, f.opts("tok"))
	d.contains("Open a repository", "owner/repo or GitHub URL")

	d.typeText("o/r")
	cmd := d.step(keyMsg("enter"))

	// The request is in flight: the loading screen shows, and nothing blocked.
	d.contains("Loading o/r")
	d.lacks("Open a repository")
	d.run(cmd)

	d.contains("o/r @ main", "src/", "docs/", "README.md", "go.mod", "4 entries")
	head := f.repo.Head("main")
	d.contains("(" + head[:7] + ")")
	// Directories first, then files.
	v := d.view()
	if strings.Index(v, "docs/") > strings.Index(v, "README.md") || strings.Index(v, "src/") > strings.Index(v, "go.mod") {
		t.Errorf("directories must be listed before files:\n%s", v)
	}
	// Sizes are shown for files.
	d.contains("4 B", "8 B")
}

func TestAnySourceFormIsAccepted(t *testing.T) {
	f := newFake(t)
	f.repo.Branch("feature/foo", f.repo.Head("main"))
	for _, in := range []string{"o/r", "o/r@main", "https://github.com/o/r", "https://github.com/o/r/tree/feature/foo", "o/r@feature/foo"} {
		d := newDriver(t, f.opts("tok"))
		d.typeText(in)
		d.key("enter")
		d.contains("o/r @")
		d.lacks("Loading")
	}
}

func TestUnauthenticatedBannerIsShownOnOpenOnEveryScreen(t *testing.T) {
	f := newFake(t)
	d := newDriver(t, f.opts("")) // no token
	banner := []string{"Not signed in", "60 requests/hour", "gh auth login", "GITHUB_TOKEN"}
	d.contains(banner...)
	cmd := d.step(keyMsg("enter")) // empty submit: stays on the prompt
	_ = cmd
	d.typeText("o/r")
	cmd = d.step(keyMsg("enter"))
	d.contains(banner...) // loading screen
	d.run(cmd)
	d.contains(banner...) // browser

	signedIn := newDriver(t, f.opts("tok"))
	signedIn.lacks("Not signed in", "60 requests/hour")
}

func TestErrorsAreShownInlineOnThePromptAndKeepTheInput(t *testing.T) {
	f := newFake(t)
	f.srv.AddRepo("o", "priv", githubtest.Private(true)).Commit("main", map[string]string{"a": "1"})

	t.Run("404 hints at authenticating", func(t *testing.T) {
		d := newDriver(t, f.opts(""))
		d.typeText("o/priv")
		d.key("enter")
		d.contains("Open a repository", "✗", "not found", "private repository", "gh auth login")
		d.contains("o/priv") // what was typed is still there to fix
		d.lacks("Loading")
	})
	t.Run("404 for a missing repo, signed in: no auth hint", func(t *testing.T) {
		d := newDriver(t, f.opts("tok"))
		d.typeText("o/missing")
		d.key("enter")
		d.contains("✗", "not found", "o/missing")
		d.lacks("gh auth login")
	})
	t.Run("rate limit shows the reset time", func(t *testing.T) {
		f.srv.RateLimited(true)
		defer f.srv.RateLimited(false)
		d := newDriver(t, f.opts(""))
		d.typeText("o/r")
		d.key("enter")
		d.contains("✗", "rate limit exceeded", "resets at", "60/hour")
	})
	t.Run("unknown ref", func(t *testing.T) {
		d := newDriver(t, f.opts("tok"))
		d.typeText("o/r@nope")
		d.key("enter")
		d.contains("✗", "ref not found", `"nope"`)
	})
	t.Run("invalid input", func(t *testing.T) {
		d := newDriver(t, f.opts("tok"))
		d.typeText("justoneword")
		d.key("enter")
		d.contains("✗", `"justoneword"`, "owner/repo")
		d.lacks("Loading")
		if n := len(f.srv.Requests()); n != 0 && strings.Contains(fmt.Sprint(f.srv.Requests()), "justoneword") {
			t.Error("invalid input must not reach the network")
		}
	})
	t.Run("empty submit", func(t *testing.T) {
		d := newDriver(t, f.opts("tok"))
		d.key("enter")
		d.contains("✗", "type owner/repo")
	})
	t.Run("the error clears when the user edits, and a retry works", func(t *testing.T) {
		d := newDriver(t, f.opts("tok"))
		d.typeText("o/missing")
		d.key("enter")
		d.contains("✗")
		d.send(keyMsg("backspace"))
		d.lacks("✗")
		d.send(keyMsg("ctrl+u")) // clear the line
		d.typeText("o/r")
		d.key("enter")
		d.contains("o/r @ main")
	})
}

func TestRecentReposAreListedAndSelectable(t *testing.T) {
	f := newFake(t)
	f.srv.AddRepo("o", "second").Commit("main", map[string]string{"x.txt": "x"})
	store := NewRecentFile(filepath.Join(t.TempDir(), "recent.json"))
	_ = store.Add("o/second")
	_ = store.Add("o/r")
	opts := f.opts("tok")
	opts.Recent = store

	d := newDriver(t, opts)
	d.contains("Recent", "o/r", "o/second")
	if v := d.view(); strings.Index(v, "o/r") > strings.Index(v, "o/second") {
		t.Errorf("most recent first:\n%s", v)
	}
	d.lacks("▸")

	d.key("down")
	d.contains("▸ o/r")
	d.key("down")
	d.contains("▸ o/second")
	d.lacks("▸ o/r")
	d.key("down") // stops at the last one
	d.contains("▸ o/second")
	d.key("up")
	d.contains("▸ o/r")
	d.key("up")
	d.lacks("▸") // back to the typed text

	d.key("down")
	d.key("down")
	d.key("enter")
	d.contains("o/second @ main", "x.txt")
}

func TestTypingOverridesARecentSelection(t *testing.T) {
	f := newFake(t)
	store := NewRecentFile(filepath.Join(t.TempDir(), "recent.json"))
	_ = store.Add("o/second")
	opts := f.opts("tok")
	opts.Recent = store
	d := newDriver(t, opts)
	d.key("down")
	d.contains("▸ o/second")
	d.typeText("o/r") // typing returns control to the input
	d.lacks("▸")
	d.key("enter")
	d.contains("o/r @ main")
}

func TestOpenedReposAreRecorded(t *testing.T) {
	f := newFake(t)
	store := NewRecentFile(filepath.Join(t.TempDir(), "config", "recent.json"))
	opts := f.opts("tok")
	opts.Recent = store

	d := newDriver(t, opts)
	d.typeText("https://github.com/o/r/tree/main/src")
	d.key("enter")
	d.contains("o/r @ main")
	if got := strings.Join(store.List(), ","); got != "o/r" {
		t.Errorf("recent = %s (the repo is recorded as owner/repo, not the URL)", got)
	}
	// A failed open is not recorded.
	d2 := newDriver(t, opts)
	d2.typeText("o/missing")
	d2.key("enter")
	if got := strings.Join(store.List(), ","); got != "o/r" {
		t.Errorf("recent = %s after a failure", got)
	}
	// A new session lists it.
	newDriver(t, opts).contains("Recent", "o/r")
}

func TestRecentWithoutAStoreStaysInMemory(t *testing.T) {
	f := newFake(t)
	d := newDriver(t, f.opts("tok")) // Recent is nil
	d.typeText("o/r")
	d.key("enter")
	d.key("esc")
	d.contains("Open a repository", "Recent", "o/r")
}

func TestBrowseModeOpensTheInitialSourceImmediately(t *testing.T) {
	f := newFake(t)
	opts := f.opts("tok")
	opts.Initial = "o/r"
	m := New(opts)
	cmd := m.Init()
	if !strings.Contains(plain(m.View().Content), "Loading o/r") {
		t.Errorf("Init must start loading right away:\n%s", plain(m.View().Content))
	}
	d := &driver{t: t, m: m}
	d.run(cmd)
	d.contains("o/r @ main", "README.md")
}

func TestInitialPathOpensAtThatDirectory(t *testing.T) {
	f := newFake(t)
	for in, wantCrumb := range map[string]string{
		"o/r/src":                              "/ src",
		"o/r/src/util":                         "/ src / util",
		"https://github.com/o/r/tree/main/src": "/ src",
		"o/r/src/main.go":                      "/ src", // a file opens its folder
		"o/r/README.md":                        "/\n",   // a root file opens the root
	} {
		opts := f.opts("tok")
		opts.Initial = in
		d := newDriver(t, opts)
		d.contains(wantCrumb)
		switch wantCrumb {
		case "/ src":
			d.contains("main.go", "util/")
			d.lacks("README.md", "guide.md")
		case "/ src / util":
			d.contains("u.go")
			d.lacks("main.go")
		default:
			d.contains("README.md", "src/")
		}
	}
}

func TestInitialSourceThatFailsLandsOnThePromptWithTheError(t *testing.T) {
	f := newFake(t)
	for in, want := range map[string]string{
		"o/missing":   "not found",
		"badinput":    "owner/repo",
		"o/r/nothere": "not found",
	} {
		opts := f.opts("tok")
		opts.Initial = in
		d := newDriver(t, opts)
		d.contains("Open a repository", "✗", want, in)
	}
}

func TestEscapeCancelsALoadAndIgnoresItsLateResult(t *testing.T) {
	f := newFake(t)
	started := make(chan struct{}, 1)
	var seen context.Context
	opts := Options{Backend: ctxSpy{slowBackend{Backend: f.srv.Client("tok"), delay: time.Hour, started: started}, &seen}}
	m := New(opts)
	d := &driver{t: t, m: m}
	d.run(m.Init())
	d.typeText("o/r")
	fire(d.step(keyMsg("enter")))
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("load never started")
	}
	d.contains("Loading")
	id := m.loadID

	d.key("esc")

	d.contains("Open a repository")
	d.lacks("Loading")
	select {
	case <-seen.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("cancelling must cancel the request's context")
	}
	// A result that arrives anyway is ignored.
	d.send(loadedMsg{id: id, res: github.Resolved{Owner: "o", Repo: "r", Ref: "main"}, tree: nil})
	d.contains("Open a repository")
	d.lacks("o/r @ main")
	// And so is a cancellation error.
	d.send(loadedMsg{id: id, err: context.Canceled})
	d.lacks("✗")
}

// ctxSpy records the context a Resolve call received.
type ctxSpy struct {
	Backend
	into *context.Context
}

func (c ctxSpy) Resolve(ctx context.Context, src source.Source) (github.Resolved, error) {
	*c.into = ctx
	return c.Backend.Resolve(ctx, src)
}

func TestUpdateNeverWaitsForTheNetwork(t *testing.T) {
	f := newFake(t)
	started := make(chan struct{}, 1)
	opts := Options{Backend: slowBackend{Backend: f.srv.Client("tok"), delay: 400 * time.Millisecond, started: started}}
	d := newDriver(t, opts)
	d.typeText("o/r")

	begin := time.Now()
	cmd := d.step(keyMsg("enter"))
	_ = d.view()
	if took := time.Since(begin); took > 100*time.Millisecond {
		t.Errorf("Update+View took %v with a 400ms backend; network calls must run in commands", took)
	}
	d.contains("Loading")
	d.run(cmd)
	d.contains("o/r @ main")
}

func TestOnlyOneLoadCountsWhenTheUserOpensAnother(t *testing.T) {
	f := newFake(t)
	f.srv.AddRepo("o", "other").Commit("main", map[string]string{"other.txt": "x"})
	d := newDriver(t, f.opts("tok"))
	d.typeText("o/r")
	first := d.step(keyMsg("enter"))
	staleID := d.m.loadID
	// Without waiting, a second open supersedes the first.
	second := d.m.open("o/other")
	d.run(second)
	d.contains("o/other @ main", "other.txt")
	// The first result arrives late and must not replace the screen.
	_, _ = d.m.Update(first()) //nolint:errcheck
	d.contains("o/other @ main")
	d.lacks("README.md")
	_ = staleID
}

func TestQuitKeys(t *testing.T) {
	f := newFake(t)

	t.Run("ctrl+c quits from every screen", func(t *testing.T) {
		d := newDriver(t, f.opts("tok"))
		d.key("ctrl+c")
		if !d.quit {
			t.Error("prompt")
		}
		d = newDriver(t, f.opts("tok"))
		d.typeText("o/r")
		_ = d.step(keyMsg("enter"))
		d.key("ctrl+c")
		if !d.quit {
			t.Error("loading")
		}
		d = newDriver(t, f.opts("tok"))
		d.typeText("o/r")
		d.key("enter")
		d.key("ctrl+c")
		if !d.quit {
			t.Error("browser")
		}
	})
	t.Run("q quits the browser and the loading screen but is typed on the prompt", func(t *testing.T) {
		d := newDriver(t, f.opts("tok"))
		d.typeText("quarkusio/quarkus")
		if d.quit {
			t.Fatal("q on the prompt must type a q, not quit")
		}
		d.contains("quarkusio/quarkus")
		d = newDriver(t, f.opts("tok"))
		d.typeText("o/r")
		d.key("enter")
		d.key("q")
		if !d.quit {
			t.Error("q should quit the browser")
		}
		d = newDriver(t, f.opts("tok"))
		d.typeText("o/r")
		_ = d.step(keyMsg("enter"))
		d.key("q")
		if !d.quit {
			t.Error("q should quit while loading")
		}
	})
	t.Run("esc: prompt quits, browser goes back, loading cancels", func(t *testing.T) {
		d := newDriver(t, f.opts("tok"))
		d.key("esc")
		if !d.quit {
			t.Error("esc on the prompt quits")
		}
		d = newDriver(t, f.opts("tok"))
		d.typeText("o/r")
		d.key("enter")
		d.key("esc")
		d.contains("Open a repository")
		if d.quit {
			t.Error("esc in the browser goes back, it does not quit")
		}
	})
}

func TestHelpOverlayShowsTheKeysOfTheCurrentScreen(t *testing.T) {
	f := newFake(t)
	d := newDriver(t, f.opts("tok"))
	d.contains("enter open", "ctrl+c quit", "? toggle help")
	d.lacks("Keys")

	d.key("?")
	d.contains("Keys", "enter", "open", "toggle help", "quit")
}

func TestHelpOverlayIsModal(t *testing.T) {
	f := newFake(t)
	d := newDriver(t, f.opts("tok"))
	d.key("?")
	d.contains("Keys")
	d.typeText("zzz") // swallowed while the overlay is open
	d.key("esc")
	d.lacks("Keys", "zzz")
	d.contains("Open a repository")
	if d.quit {
		t.Error("esc closes the overlay; it must not quit")
	}
	d.key("?")
	d.key("?")
	d.lacks("Keys")
	d.typeText("o/r")
	d.key("enter")
	d.key("?")
	d.contains("Keys", "move", "back", "page")
	d.key("?")
	d.key("j")
	d.contains("o/r @ main")
}
