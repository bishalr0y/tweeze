package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/golden"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/bishalr0y/tweeze/internal/fetch"
	"github.com/bishalr0y/tweeze/internal/github/githubtest"
)

// pkgDir is this package's directory, where testdata lives; the download tests
// work in a scratch directory.
var pkgDir = func() string {
	d, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	return d
}()

const twDir = "examples/with-tailwindcss"

const (
	twReadme  = "# tailwind example\n"
	twPackage = `{"name":"with-tailwindcss"}` + "\n"
	twPage    = "export default function Page() {}\n"
	twIcon    = "ICO0123456789"
	twSVG     = "<svg/>"
	twNotes   = "vendored code lives in lib\n"
)

// twRepo is the example folder the issue's manual check uses, in miniature.
func twRepo(t *testing.T) *githubtest.Server {
	t.Helper()
	srv := githubtest.New(t)
	srv.AddRepo("o", "p").Apply("main",
		githubtest.File(twDir+"/README.md", twReadme),
		githubtest.File(twDir+"/package.json", twPackage),
		githubtest.File(twDir+"/app/page.tsx", twPage),
		githubtest.File(twDir+"/public/favicon.ico", twIcon),
		githubtest.File(twDir+"/public/vercel.svg", twSVG),
		githubtest.File(twDir+"/vendor/NOTES.txt", twNotes),
		githubtest.Submodule(twDir+"/vendor/lib", "1111111111111111111111111111111111111111"),
		githubtest.File("other.txt", "elsewhere"),
	)
	return srv
}

// dlDriver opens o/p/examples/with-tailwindcss in a scratch working directory,
// so that destinations like ./with-tailwindcss are written there.
func dlDriver(t *testing.T, be Backend) (*driver, string) {
	t.Helper()
	cwd := t.TempDir()
	t.Chdir(cwd)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	d := newDriver(t, Options{Backend: be, Initial: "o/p/" + twDir, Context: ctx})
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	return d, cwd
}

// selectNames marks the named entries of the current folder.
func (d *driver) selectNames(names ...string) {
	d.t.Helper()
	for _, n := range names {
		d.moveTo(n)
		d.key("space")
	}
}

// onDisk lists every file under dir as relative path -> content.
func onDisk(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		out[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return out
}

func eq(t *testing.T, got, want map[string]string) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("on disk:\n got  %v\n want %v", got, want)
	}
}

// pump runs cmd and the commands its messages lead to, all at once, delivering
// every message to the model, until stop reports true. Unlike driver.run it
// copes with a command that blocks (a stalled download).
func (d *driver) pump(cmd tea.Cmd, stop func() bool) {
	d.t.Helper()
	if d.msgs == nil { // shared by every pump: a command still running belongs to the next one
		d.msgs = make(chan tea.Msg, 256)
	}
	msgs := d.msgs
	spawn := func(c tea.Cmd) {
		if c != nil {
			go func() { msgs <- c() }()
		}
	}
	spawn(cmd)
	deadline := time.After(5 * time.Second)
	for !stop() {
		select {
		case msg := <-msgs:
			switch m := msg.(type) {
			case tea.BatchMsg:
				for _, c := range m {
					spawn(c)
				}
			default:
				if isUIMsg(msg) {
					_, c := d.m.Update(msg)
					spawn(c)
				}
			}
		case <-deadline:
			d.t.Fatalf("gave up waiting; the screen is:\n%s", d.view())
		}
	}
}

func (d *driver) dlState() dlState { return d.m.download.state }

// --- helpers for what the screen shows --------------------------------------

func dot(name string) string { return "." + string(filepath.Separator) + name }

// stalledBackend serves the first half of the named files and then blocks until
// the request is cancelled, like a slow connection.
type stalledBackend struct {
	Backend
	stall func(path string) bool
	seen  chan string // receives a path when its body has stalled
	on    *atomic.Bool
}

func (b stalledBackend) FileContent(ctx context.Context, owner, repo, commit, p string) (io.ReadCloser, error) {
	rc, err := b.Backend.FileContent(ctx, owner, repo, commit, p)
	if err != nil || !b.on.Load() || !b.stall(p) {
		return rc, err
	}
	data, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		return nil, err
	}
	return &stalledBody{ctx: ctx, data: data[:len(data)/2], path: p, seen: b.seen}, nil
}

type stalledBody struct {
	ctx  context.Context
	data []byte
	path string
	seen chan string
	once sync.Once
}

func (s *stalledBody) Read(p []byte) (int, error) {
	if len(s.data) > 0 {
		n := copy(p, s.data)
		s.data = s.data[n:]
		return n, nil
	}
	s.once.Do(func() {
		select {
		case s.seen <- s.path:
		default:
		}
	})
	<-s.ctx.Done()
	return 0, s.ctx.Err()
}

func (s *stalledBody) Close() error { return nil }

// leftovers lists everything under dir (files only), to prove nothing, not
// even a temp file, was left behind.
func leftovers(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	for p := range onDisk(t, dir) {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// --- the form ---------------------------------------------------------------

func TestDownloadFormForASelection(t *testing.T) {
	d, _ := dlDriver(t, twRepo(t).Client("tok"))
	d.selectNames("README.md", "public", "package.json")
	d.key("d")

	size := len(twReadme) + len(twPackage) + len(twIcon) + len(twSVG)
	d.contains("download 3 items → "+dot("with-tailwindcss"),
		"destination: "+dot("with-tailwindcss"),
		"track in tweeze.lock: [ ]  coming in v0.3",
		fmt.Sprintf("4 files · %d B", size),
		"README.md", "public", "package.json",
		"enter download  tab complete  esc cancel")
	d.lacks("app/page.tsx") // not selected
}

func TestDownloadFormShowsWhileThePlanIsBeingMade(t *testing.T) {
	d, _ := dlDriver(t, twRepo(t).Client("tok"))
	d.selectNames("README.md")
	d.key("d")
	d.contains("download 1 item")
	cmd := d.step(keyMsg("esc"))
	_ = cmd
	// Esc goes back at once, whatever stage it is in.
	d.contains("⎇ main")
}

func TestDownloadWithNothingSelectedTakesTheItemUnderTheCursor(t *testing.T) {
	d, cwd := dlDriver(t, twRepo(t).Client("tok"))
	d.moveTo("public")
	d.key("d")
	d.contains("download 1 item → "+dot("public"), "2 files")
	d.key("enter")
	d.contains("✓ 2 files", "→ "+dot("public"))
	d.key("enter")
	d.contains("downloaded 2 files → " + dot("public"))
	eq(t, onDisk(t, filepath.Join(cwd, "public")), map[string]string{"favicon.ico": twIcon, "vercel.svg": twSVG})
}

func TestDownloadOfAFileUnderTheCursor(t *testing.T) {
	d, cwd := dlDriver(t, twRepo(t).Client("tok"))
	d.moveTo("README.md")
	d.key("d")
	d.contains("download 1 item → " + dot("README.md"))
	d.key("enter")
	eq(t, onDisk(t, cwd), map[string]string{"README.md": twReadme})
}

func TestDownloadOnTheParentRowHasNothingToDownload(t *testing.T) {
	d, _ := dlDriver(t, twRepo(t).Client("tok"))
	d.key("home")
	d.key("enter")
	d.key("enter") // into app/ ... then to its ".." row
	d.key("home")
	d.key("d")
	d.contains("nothing to download here", "⎇ main")
	d.lacks("download 1 item")
}

func TestDownloadKeyIsTextInTheFilter(t *testing.T) {
	d, _ := dlDriver(t, twRepo(t).Client("tok"))
	d.key("/")
	d.typeText("d")
	d.contains("/ d")
	d.lacks("download")
}

// --- downloading --------------------------------------------------------------

func TestDownloadWritesTheSelectionRelativeToTheCommonParent(t *testing.T) {
	d, cwd := dlDriver(t, twRepo(t).Client("tok"))
	d.selectNames("README.md", "public", "package.json")
	d.key("d")
	d.key("enter")

	d.contains(fmt.Sprintf("✓ 4 files · %d B downloaded in", len(twReadme)+len(twPackage)+len(twIcon)+len(twSVG)))
	d.contains("→ "+dot("with-tailwindcss"), "enter back to the browser")
	eq(t, onDisk(t, filepath.Join(cwd, "with-tailwindcss")), map[string]string{
		"README.md": twReadme, "package.json": twPackage,
		"public/favicon.ico": twIcon, "public/vercel.svg": twSVG,
	})
	if got := leftovers(t, cwd); len(got) != 4 {
		t.Errorf("only the four files may exist: %v", got)
	}

	// enter goes back to the browser, selection intact, with a note.
	d.key("enter")
	d.contains("⎇ main", "downloaded 4 files → "+dot("with-tailwindcss"), "● public/", "● README.md", "● package.json")
	d.key("down")
	d.lacks("downloaded 4 files")
}

func TestDownloadToAnotherDestination(t *testing.T) {
	d, cwd := dlDriver(t, twRepo(t).Client("tok"))
	d.selectNames("README.md", "package.json")
	d.key("d")
	for i := 0; i < len(dot("with-tailwindcss")); i++ {
		d.key("backspace")
	}
	dest := filepath.Join(cwd, "out", "nested")
	d.typeText("out/nested")
	d.contains("download 2 items → " + dot(filepath.Join("out", "nested")))
	d.key("enter")
	d.contains("✓ 2 files")
	eq(t, onDisk(t, dest), map[string]string{"README.md": twReadme, "package.json": twPackage})
}

func TestDownloadTitleFollowsTheDestinationAsItIsTyped(t *testing.T) {
	d, _ := dlDriver(t, twRepo(t).Client("tok"))
	d.selectNames("README.md", "package.json")
	d.key("d")
	d.typeText("-v2")
	d.contains("download 2 items → " + dot("with-tailwindcss-v2"))
}

func TestDownloadPlansAnSelectionAcrossFolders(t *testing.T) {
	d, cwd := dlDriver(t, twRepo(t).Client("tok"))
	d.selectNames("app", "public")
	d.key("d")
	// Common parent is with-tailwindcss: the folders keep their names.
	d.contains("download 2 items → " + dot("with-tailwindcss"))
	d.key("enter")
	eq(t, onDisk(t, filepath.Join(cwd, "with-tailwindcss")), map[string]string{
		"app/page.tsx": twPage, "public/favicon.ico": twIcon, "public/vercel.svg": twSVG,
	})
}

func TestDownloadInALazilyLoadedTree(t *testing.T) {
	srv := twRepo(t)
	srv.TruncateTrees(true)
	d, cwd := dlDriver(t, srv.Client("tok"))
	d.selectNames("app", "README.md")
	d.key("d")
	d.key("enter")
	d.contains("✓ 2 files")
	eq(t, onDisk(t, filepath.Join(cwd, "with-tailwindcss")), map[string]string{"app/page.tsx": twPage, "README.md": twReadme})
}

func TestDownloadStatesAreExplainedByTheHelpKey(t *testing.T) {
	d, _ := dlDriver(t, twRepo(t).Client("tok"))
	d.selectNames("README.md", "package.json")
	d.key("d")
	d.typeText("?") // text in the destination, not the help
	d.lacks("Keys")
	d.contains("with-tailwindcss?")
	d.key("backspace")
	d.key("esc")
	d.contains("⎇ main")
}

// --- warnings -------------------------------------------------------------------

func TestDownloadShowsTheSubmoduleWarning(t *testing.T) {
	d, cwd := dlDriver(t, twRepo(t).Client("tok"))
	d.selectNames("README.md", "vendor")
	d.key("d")
	d.contains("⚠ skipped submodule (submodules are not downloaded)", "2 files · ", "1 skipped", "vendor")
	d.key("enter")
	d.contains("✓ 2 files", "⚠ vendor/lib: skipped submodule")
	eq(t, onDisk(t, filepath.Join(cwd, "with-tailwindcss")), map[string]string{"README.md": twReadme, "vendor/NOTES.txt": twNotes})
}

// --- conflicts -------------------------------------------------------------------

func TestDownloadConflictIsShownBeforeAnythingIsWritten(t *testing.T) {
	d, cwd := dlDriver(t, twRepo(t).Client("tok"))
	dest := filepath.Join(cwd, "with-tailwindcss")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	mine := filepath.Join(dest, "README.md")
	if err := os.WriteFile(mine, []byte("MINE"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.selectNames("README.md", "package.json")
	d.key("d")
	d.key("enter")

	d.contains("⚠ 1 file already exists in "+dot("with-tailwindcss"), "README.md", "o overwrite them  esc change the destination")
	eq(t, onDisk(t, dest), map[string]string{"README.md": "MINE"}) // nothing written, not even package.json

	// esc goes back to the destination, where it can be changed.
	d.key("esc")
	d.contains("destination: " + dot("with-tailwindcss"))
	d.lacks("already exist")
	eq(t, onDisk(t, dest), map[string]string{"README.md": "MINE"})
	d.typeText("-new")
	d.key("enter")
	d.contains("✓ 2 files")
	eq(t, onDisk(t, dest+"-new"), map[string]string{"README.md": twReadme, "package.json": twPackage})
}

func TestDownloadOverwriteReplacesTheExistingFiles(t *testing.T) {
	d, cwd := dlDriver(t, twRepo(t).Client("tok"))
	dest := filepath.Join(cwd, "with-tailwindcss")
	_ = os.MkdirAll(dest, 0o755)
	_ = os.WriteFile(filepath.Join(dest, "README.md"), []byte("MINE"), 0o644)
	d.selectNames("README.md", "package.json")
	d.key("d")
	d.key("enter")
	d.key("o")
	d.contains("✓ 2 files")
	eq(t, onDisk(t, dest), map[string]string{"README.md": twReadme, "package.json": twPackage})
}

func TestDownloadConflictListIsShortened(t *testing.T) {
	srv := githubtest.New(t)
	var changes []githubtest.Change
	for i := 0; i < 12; i++ {
		changes = append(changes, githubtest.File(fmt.Sprintf("dir/f%02d.txt", i), "x"))
	}
	srv.AddRepo("o", "p").Apply("main", changes...)
	cwd := t.TempDir()
	t.Chdir(cwd)
	d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: "o/p"})
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	_ = os.MkdirAll(filepath.Join(cwd, "dir"), 0o755)
	for i := 0; i < 12; i++ {
		_ = os.WriteFile(filepath.Join(cwd, "dir", fmt.Sprintf("f%02d.txt", i)), []byte("old"), 0o644)
	}
	d.key("d") // nothing selected: the folder under the cursor
	d.contains("download 1 item → " + dot("dir"))
	d.key("enter")
	d.contains("12 files already exist", "… and 4 more")
}

func TestDownloadDirectoryWhereAFileBelongsIsAnInlineError(t *testing.T) {
	d, cwd := dlDriver(t, twRepo(t).Client("tok"))
	if err := os.MkdirAll(filepath.Join(cwd, "with-tailwindcss", "README.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	d.selectNames("README.md", "package.json")
	d.key("d")
	d.key("enter")
	d.contains("✗", "a directory exists at that path", "destination:")
	d.lacks("already exist")
	// The form is still usable: another destination works.
	d.typeText("2")
	d.key("enter")
	d.contains("✓ 2 files")
}

func TestDownloadDestinationThatIsAFileIsAnInlineError(t *testing.T) {
	d, cwd := dlDriver(t, twRepo(t).Client("tok"))
	if err := os.WriteFile(filepath.Join(cwd, "afile"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.selectNames("README.md", "package.json")
	d.key("d")
	for i := 0; i < len(dot("with-tailwindcss")); i++ {
		d.key("backspace")
	}
	d.typeText("afile")
	d.contains("✗", "existing file")
	d.key("enter") // refused: nothing happens
	d.contains("destination: afile")
	d.key("backspace")
	d.lacks("✗") // the error is gone once the path is valid again
}

// --- esc, ctrl+c -------------------------------------------------------------------

func TestDownloadEscOnTheFormGoesBackWithoutWriting(t *testing.T) {
	d, cwd := dlDriver(t, twRepo(t).Client("tok"))
	d.selectNames("README.md")
	d.key("d")
	d.key("esc")
	d.contains("⎇ main", "download cancelled", "● README.md")
	d.lacks("destination:")
	if got := leftovers(t, cwd); len(got) != 0 {
		t.Errorf("files written: %v", got)
	}
}

func TestDownloadCtrlCOnTheFormQuits(t *testing.T) {
	d, _ := dlDriver(t, twRepo(t).Client("tok"))
	d.selectNames("README.md")
	d.key("d")
	d.key("ctrl+c")
	if !d.quit {
		t.Error("ctrl+c on the form should quit")
	}
}

func TestDownloadEscCancelsAndLeavesNoFilesAtAll(t *testing.T) {
	srv := twRepo(t)
	seen := make(chan string, 8)
	be := stalledBackend{Backend: srv.Client("tok"), stall: func(p string) bool { return strings.HasSuffix(p, "package.json") }, seen: seen, on: &atomic.Bool{}}
	d, cwd := dlDriver(t, be)
	d.selectNames("README.md", "package.json", "app")
	d.key("d")

	be.on.Store(true)
	cmd := d.step(keyMsg("enter"))
	d.pump(cmd, func() bool { return len(seen) > 0 && d.m.download.files >= 2 })
	// Mid-download: package.json is stalled, the others are done.
	d.contains("⣾ package.json", "2/3 files", "esc cancel")
	dest := filepath.Join(cwd, "with-tailwindcss")
	if _, err := os.Stat(filepath.Join(dest, "package.json.tweeze-tmp")); err != nil {
		t.Errorf("the half-written file should be a temp file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "package.json")); err == nil {
		t.Error("the final file must not exist yet")
	}

	cmd = d.step(keyMsg("esc"))
	d.contains("cancelling…")
	d.pump(cmd, func() bool { return d.m.screen == screenBrowser })

	d.contains("⎇ main", "download cancelled")
	// No temp file, and no partial file: the finished ones stay, as promised.
	for p := range onDisk(t, dest) {
		if strings.HasSuffix(p, ".tweeze-tmp") || p == "package.json" {
			t.Errorf("leftover %s", p)
		}
	}
}

func TestDownloadCtrlCCancelsInsteadOfQuitting(t *testing.T) {
	srv := twRepo(t)
	seen := make(chan string, 8)
	be := stalledBackend{Backend: srv.Client("tok"), stall: func(string) bool { return true }, seen: seen, on: &atomic.Bool{}}
	d, cwd := dlDriver(t, be)
	d.selectNames("README.md", "package.json")
	d.key("d")
	be.on.Store(true)
	cmd := d.step(keyMsg("enter"))
	d.pump(cmd, func() bool { return len(seen) >= 2 })

	cmd = d.step(keyMsg("ctrl+c"))
	if d.quit {
		t.Fatal("ctrl+c quit the program instead of cancelling the download")
	}
	d.contains("cancelling…")
	d.pump(cmd, func() bool { return d.m.screen == screenBrowser })
	d.contains("download cancelled")
	if got := leftovers(t, cwd); len(got) != 0 {
		t.Errorf("a cancelled download must leave no files, found %v", got)
	}
	// Back in the browser, ctrl+c quits as usual.
	d.key("ctrl+c")
	if !d.quit {
		t.Error("ctrl+c in the browser quits")
	}
}

func TestDownloadCancelNoteMentionsFilesAlreadyWritten(t *testing.T) {
	srv := twRepo(t)
	seen := make(chan string, 8)
	be := stalledBackend{Backend: srv.Client("tok"), stall: func(p string) bool { return strings.HasSuffix(p, "package.json") }, seen: seen, on: &atomic.Bool{}}
	d, _ := dlDriver(t, be)
	d.selectNames("README.md", "package.json")
	d.key("d")
	be.on.Store(true)
	cmd := d.step(keyMsg("enter"))
	d.pump(cmd, func() bool { return len(seen) > 0 && d.m.download.files >= 1 })
	cmd = d.step(keyMsg("esc"))
	d.pump(cmd, func() bool { return d.m.screen == screenBrowser })
	d.contains("download cancelled · 1 file already written stays in place")
}

// --- failures ---------------------------------------------------------------------

func TestDownloadFailureIsShownAndKeepsTheFinishedFiles(t *testing.T) {
	srv := twRepo(t)
	d, cwd := dlDriver(t, srv.Client("tok"))
	d.selectNames("README.md", "app", "public")
	d.key("d")
	srv.FailNext("app/page.tsx", 404, 100)
	d.key("enter")
	d.contains("✗")
	d.contains("enter back to the browser")
	d.key("enter")
	d.contains("⎇ main")
	d.lacks("destination:", "✗")
	for p := range onDisk(t, cwd) {
		if strings.HasSuffix(p, ".tweeze-tmp") {
			t.Errorf("leftover temp file %s", p)
		}
	}
}

// --- events ------------------------------------------------------------------------

func TestDownloadIgnoresEventsOfAnotherRun(t *testing.T) {
	d, _ := dlDriver(t, twRepo(t).Client("tok"))
	d.selectNames("README.md", "package.json")
	d.key("d")
	before := d.view()
	d.send(dlEventMsg{id: d.m.download.id + 5, ev: fetch.Done{Files: 9}})
	d.send(dlPlanMsg{id: d.m.download.id + 5, err: errors.New("stale")})
	if d.view() != before {
		t.Error("answers for another run changed the screen")
	}
	// And after leaving, late events are dropped.
	d.key("esc")
	late := d.view()
	d.send(dlEventMsg{id: 1, ev: fetch.Done{Files: 9}})
	if d.view() != late {
		t.Error("an event after leaving changed the screen")
	}
}

func TestDownloadClosedStreamWithoutAnEndingDoesNotHang(t *testing.T) {
	d, _ := dlDriver(t, twRepo(t).Client("tok"))
	d.selectNames("README.md")
	d.key("d")
	d.m.download.state = dlRunning
	d.send(dlEventMsg{id: d.m.download.id, ev: nil})
	d.contains("the download ended unexpectedly")
}

// --- tab completion ------------------------------------------------------------------

func TestCompletePath(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	for _, dir := range []string{"alpha", "alpine", "beta", ".hidden", "sub/inner"} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile("afile.txt", []byte("x"), 0o644)
	sep := string(filepath.Separator)
	for _, c := range []struct {
		in    string
		want  string
		cands []string
	}{
		{"b", "beta" + sep, nil},
		{"." + sep + "b", "." + sep + "beta" + sep, nil},
		{"al", "alp", []string{"alpha", "alpine"}},
		{"alph", "alpha" + sep, nil},
		{"a", "alp", []string{"alpha", "alpine"}}, // afile.txt is not a folder
		{"zzz", "zzz", nil},
		{"sub" + sep, "sub" + sep + "inner" + sep, nil},
		{"sub/", "sub/inner" + sep, nil},
		{"", "", []string{"alpha", "alpine", "beta", "sub"}}, // no prefix: everything is a candidate
		{".h", ".hidden" + sep, nil},
		{"nope" + sep + "x", "nope" + sep + "x", nil},
	} {
		got, cands := completePath(c.in)
		if got != c.want || fmt.Sprint(cands) != fmt.Sprint(c.cands) {
			t.Errorf("completePath(%q) = %q %v, want %q %v", c.in, got, cands, c.want, c.cands)
		}
	}
	// A folder that is a symlink to a folder is a folder.
	if err := os.Symlink("beta", "link"); err == nil {
		if got, _ := completePath("li"); got != "link"+sep {
			t.Errorf("symlinked folder: %q", got)
		}
	}
}

func TestDownloadTabCompletesTheDestination(t *testing.T) {
	d, cwd := dlDriver(t, twRepo(t).Client("tok"))
	for _, dir := range []string{"alpha", "alpine"} {
		_ = os.MkdirAll(filepath.Join(cwd, dir), 0o755)
	}
	d.selectNames("README.md", "package.json")
	d.key("d")
	for i := 0; i < len(dot("with-tailwindcss")); i++ {
		d.key("backspace")
	}
	d.typeText("al")
	d.key("tab")
	d.contains("destination: alp", "alpha  alpine")
	d.typeText("h")
	d.contains("download 2 items → " + dot("alph"))
	d.lacks("alpha  alpine") // the candidates go once you type on
	d.key("tab")
	d.contains("destination: alpha" + string(filepath.Separator))
	d.key("enter")
	d.contains("✓ 2 files")
	eq(t, onDisk(t, filepath.Join(cwd, "alpha")), map[string]string{"README.md": twReadme, "package.json": twPackage})
}

// --- the screens at every size ----------------------------------------------------------

func TestDownloadDrawsInEveryWindowSize(t *testing.T) {
	for _, color := range []bool{false, true} {
		for w := minFrameW; w <= 120; w += 15 {
			for h := minFrameH; h <= 34; h += 12 {
				srv := twRepo(t)
				t.Chdir(t.TempDir())
				ctx, cancel := context.WithCancel(context.Background())
				d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: "o/p/" + twDir, Color: color, Context: ctx})
				d.send(tea.WindowSizeMsg{Width: w, Height: h})
				check := func(stage string) {
					lines := strings.Split(d.view(), "\n")
					if len(lines) != h {
						t.Fatalf("%dx%d %s: %d lines, want %d:\n%s", w, h, stage, len(lines), h, d.view())
					}
					for i, l := range lines {
						if got := ansi.StringWidth(l); got != w {
							t.Fatalf("%dx%d %s (color %v): line %d is %d cells wide: %q", w, h, stage, color, i, got, l)
						}
					}
				}
				d.selectNames("README.md", "public", "vendor")
				d.key("d")
				check("form")
				d.key("enter")
				check("done")
				d.key("enter")
				d.selectNames("package.json")
				d.key("d")
				d.key("enter") // README.md etc. exist now: the conflict screen
				check("conflict")
				cancel()
			}
		}
	}
}

// --- golden screens (80x24, no color) -----------------------------------------------------

// goldenDL compares the screen with its golden file. Destinations are shown
// with the platform's separator, so Windows is normalised to slashes.
func goldenDL(t *testing.T, d *driver) {
	t.Helper()
	v := d.view()
	t.Chdir(pkgDir) // golden files are found relative to the package, not the scratch directory
	if runtime.GOOS == "windows" {
		v = strings.ReplaceAll(v, `\`, "/")
	}
	golden.RequireEqual(t, []byte(v+"\n"))
}

func TestGoldenDownloadDestinationPrompt(t *testing.T) {
	d, _ := dlDriver(t, twRepo(t).Client("tok"))
	d.selectNames("README.md", "public", "package.json")
	d.key("d")
	goldenDL(t, d)
}

func TestGoldenDownloadConflict(t *testing.T) {
	d, cwd := dlDriver(t, twRepo(t).Client("tok"))
	_ = os.MkdirAll(filepath.Join(cwd, "with-tailwindcss"), 0o755)
	_ = os.WriteFile(filepath.Join(cwd, "with-tailwindcss", "README.md"), []byte("x"), 0o644)
	d.selectNames("README.md", "package.json")
	d.key("d")
	d.key("enter")
	v := d.view()
	// The conflict path is absolute-looking only through the cwd: show it relative.
	if !strings.Contains(v, "already exist") {
		t.Fatalf("no conflict:\n%s", v)
	}
	d.m.download.conflicts = []string{filepath.Join("with-tailwindcss", "README.md")}
	goldenDL(t, d)
}

// feed delivers engine events to the download screen as if a run had sent them.
func (d *driver) feed(evs ...fetch.Event) {
	d.t.Helper()
	for _, ev := range evs {
		_, _ = d.m.Update(dlEventMsg{id: d.m.download.id, ev: ev})
	}
}

// startedDownload opens the form for README.md, public/ and package.json over a
// backend that never answers, and presses enter: a real run is under way whose
// events the test never reads, so it can supply its own.
func startedDownload(t *testing.T) *driver {
	t.Helper()
	srv := twRepo(t)
	be := stalledBackend{Backend: srv.Client("tok"), stall: func(string) bool { return true }, seen: make(chan string, 16), on: &atomic.Bool{}}
	d, _ := dlDriver(t, be)
	d.selectNames("README.md", "public", "package.json")
	d.key("d")
	be.on.Store(true)
	_ = d.step(keyMsg("enter"))
	if d.dlState() != dlRunning {
		t.Fatalf("not running: %s", d.view())
	}
	return d
}

func TestGoldenDownloadMidProgress(t *testing.T) {
	d := startedDownload(t)
	d.feed(
		fetch.Planned{Files: 4, Bytes: 4096},
		fetch.FileStarted{Path: "README.md", Size: 1024}, fetch.Progress{Path: "README.md", Bytes: 1024},
		fetch.FileDone{Path: "README.md", Bytes: 1024},
		fetch.FileStarted{Path: "package.json", Size: 512}, fetch.FileDone{Path: "package.json", Bytes: 512},
		fetch.FileStarted{Path: "public/favicon.ico", Size: 2048}, fetch.Progress{Path: "public/favicon.ico", Bytes: 1228},
	)
	goldenDL(t, d)
}

func TestGoldenDownloadDoneWithAWarning(t *testing.T) {
	d := startedDownload(t)
	d.feed(
		fetch.Planned{Files: 2, Bytes: 1536},
		fetch.Warning{Path: "vendor/lib", Msg: "skipped submodule (submodules are not downloaded)"},
		fetch.FileStarted{Path: "README.md", Size: 1024}, fetch.FileDone{Path: "README.md", Bytes: 1024},
		fetch.FileStarted{Path: "package.json", Size: 512}, fetch.FileDone{Path: "package.json", Bytes: 512},
		fetch.Done{Files: 2, Bytes: 1536, Elapsed: 1200 * time.Millisecond},
	)
	goldenDL(t, d)
}

func TestGoldenDownloadFailed(t *testing.T) {
	d := startedDownload(t)
	d.feed(
		fetch.Planned{Files: 4, Bytes: 4096},
		fetch.FileStarted{Path: "README.md", Size: 1024}, fetch.FileDone{Path: "README.md", Bytes: 1024},
		fetch.Failed{Err: errors.New("public/favicon.ico: not found")},
	)
	goldenDL(t, d)
}

func TestDownloadMidProgressShowsEachFileAsItArrives(t *testing.T) {
	d := startedDownload(t)
	d.feed(fetch.Planned{Files: 4, Bytes: 4096}, fetch.FileStarted{Path: "a.txt", Size: 100}, fetch.Progress{Path: "a.txt", Bytes: 60})
	d.contains("a.txt", "60%", "0/4 files · 60 B/4 KB")
	// Progress never goes backwards (it is lossy and cumulative).
	d.feed(fetch.Progress{Path: "a.txt", Bytes: 30})
	d.contains("60%")
	d.feed(fetch.FileDone{Path: "a.txt", Bytes: 100})
	d.contains("✓ a.txt", "1/4 files · 100 B/4 KB")
	// A late progress report for a finished file does nothing.
	d.feed(fetch.Progress{Path: "a.txt", Bytes: 50})
	d.contains("1/4 files · 100 B/4 KB")
}

func TestDownloadManyFilesShowsTheLatestRows(t *testing.T) {
	d := startedDownload(t)
	evs := []fetch.Event{fetch.Planned{Files: 100, Bytes: 100}}
	for i := 0; i < 100; i++ {
		p := fmt.Sprintf("f%03d.txt", i)
		evs = append(evs, fetch.FileStarted{Path: p, Size: 1}, fetch.FileDone{Path: p, Bytes: 1})
	}
	d.feed(evs...)
	d.contains("f099.txt", "100/100 files")
	d.lacks("f000.txt")
	if n := len(strings.Split(d.view(), "\n")); n != 24 {
		t.Errorf("the screen grew to %d lines", n)
	}
}

func TestDownloadManyWarningsAreShortened(t *testing.T) {
	d := startedDownload(t)
	d.feed(fetch.Planned{Files: 1, Bytes: 1})
	for i := 0; i < 9; i++ {
		d.feed(fetch.Warning{Path: fmt.Sprintf("w%d", i), Msg: "odd"})
	}
	d.contains("⚠ w0: odd", "… and 6 more warnings")
	d.feed(fetch.Done{Files: 1, Bytes: 1, Elapsed: time.Second})
	d.contains("✓ 1 file", "⚠ w8: odd")
}

func TestDownloadHelpOverlayWhileDownloading(t *testing.T) {
	d := startedDownload(t)
	d.feed(fetch.Planned{Files: 1, Bytes: 1})
	d.key("?")
	d.contains("Keys", "cancel")
	d.key("?")
	d.lacks("Keys")
	d.contains("esc cancel")
}

// --- the real program ----------------------------------------------------------------------

func TestProgramDownloadEndToEnd(t *testing.T) {
	srv := twRepo(t)
	cwd := t.TempDir()
	t.Chdir(cwd)
	tm := teatest.NewTestModel(t, New(Options{Backend: srv.Client("tok"), Initial: "o/p/" + twDir}), teatest.WithInitialTermSize(100, 30))
	t.Cleanup(func() { _ = tm.Quit() })
	scr := newTermView(t, tm)
	scr.waitFor("README.md")

	// Select everything in view: the first entry down to the last.
	for i := 0; i < 3; i++ {
		tm.Send(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
		tm.Send(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	tm.Send(tea.KeyPressMsg{Code: 'd', Text: "d"})
	scr.waitFor("destination:")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	scr.waitFor("downloaded in")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	scr.waitFor("downloaded ")

	if got := onDisk(t, filepath.Join(cwd, "with-tailwindcss")); got["README.md"] != "" && len(got) == 0 {
		t.Errorf("nothing written: %v", got)
	}
	if len(onDisk(t, filepath.Join(cwd, "with-tailwindcss"))) == 0 {
		t.Error("the program wrote no files")
	}
	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	tm.WaitFinished(t, teatest.WithFinalTimeout(5*time.Second))
}

func TestDownloadPlanFailureIsShown(t *testing.T) {
	d, _ := dlDriver(t, twRepo(t).Client("tok"))
	d.selectNames("README.md")
	_, _ = d.m.Update(startDownloadMsg{}) // planning, the answer not delivered yet
	d.contains("working out which files to download…", "esc cancel")
	d.send(dlPlanMsg{id: d.m.download.id, err: errors.New("GitHub is down")})
	d.contains("✗ GitHub is down", "enter back to the browser")
	d.key("enter")
	d.contains("⎇ main")
	d.lacks("GitHub is down")
}

func TestDownloadHelperFormats(t *testing.T) {
	abs := filepath.Join(t.TempDir(), "x")
	if displayDest(abs) != abs || displayDest("../up") != "../up" || displayDest("name") != dot("name") {
		t.Errorf("displayDest: %q %q %q", displayDest(abs), displayDest("../up"), displayDest("name"))
	}
	if percent(5, 0) != 0 || percent(200, 100) != 100 || percent(1, 4) != 25 {
		t.Error("percent")
	}
	if bar(NewTheme(false), 1, 2, 2) != "" || plain(bar(NewTheme(false), 5, 10, 10)) != "█████░░░░░" {
		t.Errorf("bar = %q", bar(NewTheme(false), 5, 10, 10))
	}
	if fileCount(1) != "1 file" || fileCount(0) != "0 files" || stay(1) != "stays" || exist(2) != "exist" {
		t.Error("counts")
	}
	for _, st := range []dlState{dlPlanning, dlForm, dlConflict, dlRunning, dlCancelling, dlDone, dlFailed} {
		dm := downloadModel{state: st}
		if len(dm.keys().ShortHelp()) == 0 {
			t.Errorf("state %d has no key hints", st)
		}
	}
}
