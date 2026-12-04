package tui

import (
	"crypto/sha1" //nolint:gosec // git object ids are SHA-1
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/bishalr0y/tweeze/internal/fetch"
	"github.com/bishalr0y/tweeze/internal/lock"
)

// loadLock reads tweeze.lock from dir.
func loadLock(t *testing.T, dir string) *lock.File {
	t.Helper()
	lf, err := lock.Load(filepath.Join(dir, lock.FileName))
	if err != nil {
		t.Fatalf("no readable %s in %s: %v", lock.FileName, dir, err)
	}
	return lf
}

func TestTrackKeyOpensTheDownloadScreenWithTrackingOn(t *testing.T) {
	d, _ := dlDriver(t, twRepo(t).Client("tok"))
	d.moveTo("public")
	d.key("a")
	d.contains("download 1 item → "+dot("public"), "track in tweeze.lock: [x]  ctrl+t to turn off", "→ 1 entry in "+dot(lock.FileName)+" (new)")
	d.key("esc")
	// d opens it with tracking off.
	d.key("d")
	d.contains("track in tweeze.lock: [ ]  ctrl+t to turn on")
	d.lacks("→ 1 entry")
}

func TestTrackToggleOnTheForm(t *testing.T) {
	d, cwd := dlDriver(t, twRepo(t).Client("tok"))
	d.selectNames("README.md", "package.json")
	d.key("d")
	d.key("ctrl+t")
	d.contains("[x]", "→ 2 entries in "+dot(lock.FileName)+" (new)")
	d.key("ctrl+t")
	d.contains("[ ]")
	d.lacks("entries in")
	d.key("ctrl+t")
	d.key("enter")
	d.contains("✓ 2 files", "tracked 2 entries in "+dot(lock.FileName))
	if lf := loadLock(t, cwd); len(lf.Entries) != 2 {
		t.Errorf("entries = %+v", lf.Entries)
	}
}

func TestTrackADirectoryWritesTheSameEntryAsAdd(t *testing.T) {
	srv := twRepo(t)
	d, cwd := dlDriver(t, srv.Client("tok"))
	d.moveTo("public")
	d.key("a")
	d.key("enter")
	d.contains("✓ 2 files", "tracked 1 entry in "+dot(lock.FileName))
	if _, err := os.Stat(filepath.Join(cwd, "public", "favicon.ico")); err != nil {
		t.Error("the files are written")
	}
	lf := loadLock(t, cwd)
	if len(lf.Entries) != 1 {
		t.Fatalf("entries = %+v", lf.Entries)
	}
	got := lf.Entries[0]
	res := d.m.browser.res
	if got.Source != "o/p" || got.Path != twDir+"/public" || got.Ref != "main" || got.Commit != res.Commit || got.Dest != "public" || got.IsFile() {
		t.Errorf("entry = %+v", got)
	}
	if len(got.Files) != 2 || got.Files["favicon.ico"] == "" || got.Files["vercel.svg"] == "" {
		t.Errorf("files = %v", got.Files)
	}
	// What was recorded is what is on disk: status finds nothing changed.
	for rel, sha := range got.Files {
		b, err := os.ReadFile(filepath.Join(cwd, "public", rel))
		if err != nil {
			t.Fatal(err)
		}
		if gitBlobSHA(b) != sha {
			t.Errorf("%s: lock has %s, file hashes to %s", rel, sha, gitBlobSHA(b))
		}
	}
	// Back in the browser: the status line says so, and the item is marked.
	d.key("enter")
	d.contains("downloaded 2 files → " + dot("public") + " · tracked in " + dot(lock.FileName))
	d.contains("↻ 2 files")
}

func TestTrackAFileEntry(t *testing.T) {
	d, cwd := dlDriver(t, twRepo(t).Client("tok"))
	d.moveTo("README.md")
	d.key("a")
	d.key("enter")
	d.contains("tracked 1 entry")
	e := loadLock(t, cwd).Entries[0]
	if !e.IsFile() || e.Dest != "README.md" || e.Path != twDir+"/README.md" || len(e.Files) != 1 || e.Files["README.md"] == "" {
		t.Errorf("entry = %+v", e)
	}
}

func TestTrackSeveralItemsIsOneEntryEach(t *testing.T) {
	d, cwd := dlDriver(t, twRepo(t).Client("tok"))
	d.selectNames("README.md", "public", "app")
	d.key("a")
	d.contains("download 3 items → "+dot("with-tailwindcss"), "→ 3 entries in "+dot(lock.FileName)+" (new)")
	d.key("enter")
	d.contains("✓ 4 files", "tracked 3 entries in "+dot(lock.FileName))

	got := map[string]lock.Entry{}
	for _, e := range loadLock(t, cwd).Entries {
		got[e.Dest] = e
	}
	if len(got) != 3 {
		t.Fatalf("entries = %+v", got)
	}
	readme, public, app := got["with-tailwindcss/README.md"], got["with-tailwindcss/public"], got["with-tailwindcss/app"]
	if !readme.IsFile() || readme.Path != twDir+"/README.md" || len(readme.Files) != 1 {
		t.Errorf("readme = %+v", readme)
	}
	if public.IsFile() || public.Path != twDir+"/public" || len(public.Files) != 2 || public.Files["vercel.svg"] == "" {
		t.Errorf("public = %+v", public)
	}
	if app.Path != twDir+"/app" || len(app.Files) != 1 || app.Files["page.tsx"] == "" {
		t.Errorf("app = %+v", app)
	}
	for _, e := range got {
		if e.Source != "o/p" || e.Ref != "main" || e.Commit != d.m.browser.res.Commit {
			t.Errorf("entry %s: %+v", e.Dest, e)
		}
	}
}

func TestTrackedDestinationIsRefusedWithAnOfferToOverwrite(t *testing.T) {
	d, cwd := dlDriver(t, twRepo(t).Client("tok"))
	d.moveTo("public")
	d.key("a")
	d.key("enter")
	d.key("enter") // back to the browser
	first := loadLock(t, cwd).Entries[0]
	// The same again: the files exist, and the destination is tracked.
	if err := os.WriteFile(filepath.Join(cwd, "public", "vercel.svg"), []byte("MINE"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.key("a")
	d.key("enter")
	d.contains("⚠ 2 files already exist", "⚠ already tracked in tweeze.lock (1):", "  public", "overwriting replaces the entries and the files",
		"o overwrite  esc change the destination")
	if b, _ := os.ReadFile(filepath.Join(cwd, "public", "vercel.svg")); string(b) != "MINE" {
		t.Error("nothing is written before the user agrees")
	}
	// esc goes back to the form.
	d.key("esc")
	d.contains("destination: " + dot("public"))
	d.key("enter")
	d.key("o")
	d.contains("✓ 2 files", "tracked 1 entry")
	if b, _ := os.ReadFile(filepath.Join(cwd, "public", "vercel.svg")); string(b) != twSVG {
		t.Errorf("overwritten file = %q", b)
	}
	lf := loadLock(t, cwd)
	if len(lf.Entries) != 1 || lf.Entries[0].Dest != first.Dest {
		t.Errorf("re-adding replaces the entry, it does not add one: %+v", lf.Entries)
	}
}

func TestTrackedButFilesGoneStillAsksBeforeReplacingTheEntry(t *testing.T) {
	d, cwd := dlDriver(t, twRepo(t).Client("tok"))
	d.moveTo("public")
	d.key("a")
	d.key("enter")
	d.key("enter")
	if err := os.RemoveAll(filepath.Join(cwd, "public")); err != nil {
		t.Fatal(err)
	}
	d.key("a")
	d.key("enter")
	d.contains("⚠ already tracked in tweeze.lock (1):")
	d.lacks("already exist")
	d.key("o")
	d.contains("✓ 2 files")
}

func TestTrackErrorsAreShownInlineAndTheFormStaysUsable(t *testing.T) {
	proj := t.TempDir()
	if err := os.Mkdir(filepath.Join(proj, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(proj, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)
	srv := twRepo(t)
	d := newDriver(t, Options{Backend: srv.Client("tok"), Initial: "o/p/" + twDir})
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	d.selectNames("README.md", "package.json")
	d.key("a")
	d.contains("→ 2 entries in " + filepath.Join("..", lock.FileName) + " (new)")
	// A destination outside the project that holds the lockfile.
	for i := 0; i < len(dot("with-tailwindcss")); i++ {
		d.key("backspace")
	}
	outside := t.TempDir()
	d.typeText(outside)
	d.key("enter")
	d.contains("✗ cannot track", "destination:")
	if got := onDisk(t, outside); len(got) != 0 {
		t.Errorf("nothing may be downloaded: %v", got)
	}
	// Tracking off: the same destination is fine.
	d.key("ctrl+t")
	d.lacks("✗")
	d.key("enter")
	d.contains("✓ 2 files")
	if _, err := os.Stat(filepath.Join(proj, lock.FileName)); err == nil {
		t.Error("no lockfile without tracking")
	}
}

func TestTrackFromASubdirectoryUsesTheProjectsLockfile(t *testing.T) {
	proj := t.TempDir()
	if err := os.Mkdir(filepath.Join(proj, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(proj, "deep")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)
	d := newDriver(t, Options{Backend: twRepo(t).Client("tok"), Initial: "o/p/" + twDir})
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	d.moveTo("public")
	d.key("a")
	d.key("enter")
	d.contains("tracked 1 entry in " + filepath.Join("..", lock.FileName))
	if e := loadLock(t, proj).Entries; len(e) != 1 || e[0].Dest != "deep/public" {
		t.Errorf("entries = %+v", e)
	}
}

func TestTrackRecordsNothingWhenTheDownloadIsCancelledOrFails(t *testing.T) {
	srv := twRepo(t)
	seen := make(chan string, 8)
	on := newOn()
	be := stalledBackend{Backend: srv.Client("tok"), stall: func(p string) bool { return strings.HasSuffix(p, "package.json") }, seen: seen, on: on}
	d, cwd := dlDriver(t, be)
	d.selectNames("README.md", "package.json")
	d.key("a")
	on.Store(true)
	cmd := d.step(keyMsg("enter"))
	d.pump(cmd, func() bool { return len(seen) > 0 })
	cmd = d.step(keyMsg("esc"))
	d.pump(cmd, func() bool { return d.m.screen == screenBrowser })
	d.contains("download cancelled")
	if _, err := os.Stat(filepath.Join(cwd, lock.FileName)); err == nil {
		t.Error("a cancelled download must not be tracked")
	}

	// A failure too.
	srv2 := twRepo(t)
	d2, cwd2 := dlDriver(t, srv2.Client("tok"))
	d2.selectNames("README.md", "app")
	d2.key("a")
	srv2.FailNext("app/page.tsx", 404, 100)
	d2.key("enter")
	d2.contains("✗")
	if _, err := os.Stat(filepath.Join(cwd2, lock.FileName)); err == nil {
		t.Error("a failed download must not be tracked")
	}
}

func TestTrackLockfileWriteFailureIsReported(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions do not stop writes on Windows")
	}
	proj := t.TempDir()
	if err := os.Mkdir(filepath.Join(proj, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(proj, "out")
	if err := os.Mkdir(out, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(proj)
	d := newDriver(t, Options{Backend: twRepo(t).Client("tok"), Initial: "o/p/" + twDir})
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	d.moveTo("README.md")
	d.key("a")
	if err := os.Chmod(proj, 0o555); err != nil { // out/ stays writable; the project directory is not
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(proj, 0o755) })
	for i := 0; i < len(dot("README.md")); i++ {
		d.key("backspace")
	}
	d.typeText("out/README.md")
	d.key("enter")
	d.contains("✓ 1 file", "✗ the files are down, but tweeze.lock could not be written:")
	if b, _ := os.ReadFile(filepath.Join(out, "README.md")); string(b) != twReadme {
		t.Error("the file itself was downloaded")
	}
}

func TestTrackedItemsAreMarkedInTheBrowser(t *testing.T) {
	cwd := t.TempDir()
	lf := lock.New()
	for _, e := range []lock.Entry{
		{Source: "o/p", Path: twDir + "/public", Ref: "main", Commit: strings.Repeat("a", 40), Dest: "pub", Files: map[string]string{"x": strings.Repeat("b", 40)}},
		{Source: "o/p", Path: twDir + "/README.md", Ref: "main", Commit: strings.Repeat("a", 40), Dest: "R.md", Kind: lock.KindFile, Files: map[string]string{"R.md": strings.Repeat("b", 40)}},
		{Source: "someone/else", Path: twDir + "/app", Ref: "main", Commit: strings.Repeat("a", 40), Dest: "else", Files: map[string]string{"x": strings.Repeat("b", 40)}},
	} {
		if err := lf.Upsert(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := lf.Save(filepath.Join(cwd, lock.FileName)); err != nil {
		t.Fatal(err)
	}
	t.Chdir(cwd)
	d := newDriver(t, Options{Backend: twRepo(t).Client("tok"), Initial: "o/p/" + twDir})
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	d.contains("↻ 2 files") // public/
	d.contains("↻ 19 B")    // README.md
	if n := strings.Count(d.view(), "↻"); n != 2 {
		t.Errorf("%d marks; only the two items of this repository are tracked:\n%s", n, d.view())
	}
	d.moveTo("public")
	d.contains("↻ tracked")
	d.moveTo("app")
	d.lacks("↻ tracked")
}

func TestNothingIsMarkedWithoutALockfile(t *testing.T) {
	d, _ := dlDriver(t, twRepo(t).Client("tok"))
	d.lacks("↻")
	d.contains("README.md")
}

func TestTrackRuleIsInTheHelp(t *testing.T) {
	d, _ := dlDriver(t, twRepo(t).Client("tok"))
	d.key("?")
	d.contains("download + track (one lock entry per item)")
	d.key("?")
	d.moveTo("public")
	d.key("d")
	d.key("?") // text in the destination, not the help
	d.lacks("Keys")
	d.key("backspace")
	d.key("esc")
}

func newOn() *atomic.Bool { return &atomic.Bool{} }

// --- goldens ---------------------------------------------------------------------------

func TestGoldenDownloadTrackPrompt(t *testing.T) {
	d, _ := dlDriver(t, twRepo(t).Client("tok"))
	d.selectNames("README.md", "public", "package.json")
	d.key("a")
	goldenDL(t, d)
}

func TestGoldenDownloadTrackedAlready(t *testing.T) {
	d, cwd := dlDriver(t, twRepo(t).Client("tok"))
	d.moveTo("public")
	d.key("a")
	d.key("enter")
	d.key("enter")
	_ = os.RemoveAll(filepath.Join(cwd, "public"))
	d.key("a")
	d.key("enter")
	goldenDL(t, d)
}

func TestGoldenDownloadDoneTracked(t *testing.T) {
	srv := twRepo(t)
	be := stalledBackend{Backend: srv.Client("tok"), stall: func(string) bool { return true }, seen: make(chan string, 16), on: newOn()}
	d, _ := dlDriver(t, be)
	d.selectNames("README.md", "public", "package.json")
	d.key("a")
	be.on.Store(true)
	_ = d.step(keyMsg("enter"))
	d.feed(
		fetch.Planned{Files: 4, Bytes: 66},
		fetch.FileStarted{Path: "README.md", Size: 19}, fetch.FileDone{Path: "README.md", Bytes: 19},
		fetch.Done{Files: 4, Bytes: 66, Elapsed: 800 * 1000 * 1000},
	)
	goldenDL(t, d)
}

// gitBlobSHA is git's own hash of a blob, computed here and not by the code
// under test.
func gitBlobSHA(b []byte) string {
	h := sha1.New() //nolint:gosec // git object ids are SHA-1
	_, _ = fmt.Fprintf(h, "blob %d\x00", len(b))
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil))
}
