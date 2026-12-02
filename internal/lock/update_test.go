package lock_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bishalr0y/tweeze/internal/githash"
	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/github/githubtest"
	"github.com/bishalr0y/tweeze/internal/lock"
)

func fs(state lock.State, lockSHA, local, upstream string) lock.FileStatus {
	f := lock.FileStatus{Rel: "f", State: state, Lock: lockSHA, Local: local, Upstream: upstream}
	if upstream != "" {
		f.Entry = github.Entry{Path: "d/f", SHA: upstream, Type: github.TypeBlob, Mode: "100644"}
	}
	return f
}

func planOf(f lock.FileStatus, force bool) lock.FileAction {
	st := lock.EntryStatus{Entry: lock.Entry{Dest: "v"}, UpstreamCommit: strings.Repeat("c", 40), Files: []lock.FileStatus{f}}
	p := lock.PlanUpdate(st, force)
	if len(p.Actions) != 1 {
		return lock.FileAction{Text: "<no action>"}
	}
	return p.Actions[0]
}

func TestPlanUpdateDecisions(t *testing.T) {
	tests := []struct {
		name   string
		f      lock.FileStatus
		force  bool
		kind   lock.ActionKind
		text   string
		detail string
	}{
		{"upstream changed", fs(lock.UpstreamChanged, "a", "a", "b"), false, lock.ActWrite, "updated", ""},
		{"upstream changed, user already applied it", fs(lock.UpstreamChanged, "a", "b", "b"), false, lock.ActRecord, "updated", ""},
		{"added upstream", fs(lock.AddedUpstream, "", "", "b"), false, lock.ActWrite, "added", ""},
		{"added upstream, identical file already there", fs(lock.AddedUpstream, "", "b", "b"), false, lock.ActRecord, "added", ""},
		{"removed upstream, untouched locally", fs(lock.RemovedUpstream, "a", "a", ""), false, lock.ActDelete, "removed", ""},
		{"removed upstream, already gone locally", fs(lock.RemovedUpstream, "a", "", ""), false, lock.ActDelete, "removed", ""},
		{"locally modified", fs(lock.LocallyModified, "a", "x", "a"), false, lock.ActKeep, "kept (local changes)", ""},
		{"deleted locally", fs(lock.DeletedLocally, "a", "", "a"), false, lock.ActKeep, "kept (deleted locally)", ""},
		{"conflict", fs(lock.Conflict, "a", "x", "b"), false, lock.ActSkip, "skipped: conflict", ""},
		{"conflict: edited locally, removed upstream", fs(lock.Conflict, "a", "x", ""), false, lock.ActSkip, "skipped: conflict", "edited locally, removed upstream"},
		{"conflict: deleted locally, changed upstream", fs(lock.Conflict, "a", "", "b"), false, lock.ActSkip, "skipped: conflict", "deleted locally, changed upstream"},
		{"conflict: unrelated local file in the way", fs(lock.Conflict, "", "x", "b"), false, lock.ActSkip, "skipped: conflict", "new upstream file, but a different local file is in the way"},

		{"force: locally modified is overwritten", fs(lock.LocallyModified, "a", "x", "a"), true, lock.ActWrite, "updated (local changes overwritten)", ""},
		{"force: deleted locally is restored", fs(lock.DeletedLocally, "a", "", "a"), true, lock.ActWrite, "restored", ""},
		{"force: conflict is overwritten", fs(lock.Conflict, "a", "x", "b"), true, lock.ActWrite, "updated (local changes overwritten)", ""},
		{"force: edited locally + removed upstream is deleted", fs(lock.Conflict, "a", "x", ""), true, lock.ActDelete, "removed (local changes discarded)", ""},
		{"force: deleted locally + changed upstream is rewritten", fs(lock.Conflict, "a", "", "b"), true, lock.ActWrite, "updated (local changes overwritten)", ""},
		{"force: unrelated local file is overwritten", fs(lock.Conflict, "", "x", "b"), true, lock.ActWrite, "updated (local changes overwritten)", ""},
		{"force does not change the ordinary cases", fs(lock.UpstreamChanged, "a", "a", "b"), true, lock.ActWrite, "updated", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := planOf(tt.f, tt.force)
			if a.Kind != tt.kind || a.Text != tt.text || a.Detail != tt.detail {
				t.Errorf("got kind=%v text=%q detail=%q; want kind=%v text=%q detail=%q", a.Kind, a.Text, a.Detail, tt.kind, tt.text, tt.detail)
			}
		})
	}
	if a := planOf(fs(lock.UpToDate, "a", "a", "a"), false); a.Text != "<no action>" {
		t.Error("an up-to-date file needs no action")
	}
}

// TestPlanUpdateNeverOverwritesALocalChangeWithoutForce checks the safety rule
// for every combination of lock, local and upstream content.
func TestPlanUpdateNeverOverwritesALocalChangeWithoutForce(t *testing.T) {
	vals := []string{"", "a", "b", "c"}
	for _, lk := range vals {
		for _, local := range vals {
			for _, up := range vals {
				if lk == "" && up == "" {
					continue // not a file of this entry
				}
				f := fs(lock.Classify(lk, local, up), lk, local, up)
				a := planOf(f, false)
				switch a.Kind {
				case lock.ActWrite, lock.ActDelete:
					if local != "" && local != lk {
						t.Errorf("lock=%q local=%q upstream=%q: %v would destroy a local edit", lk, local, up, a.Kind)
					}
				case lock.ActRecord:
					if local != up {
						t.Errorf("lock=%q local=%q upstream=%q: record needs local == upstream", lk, local, up)
					}
				}
				// With force every file that differs is brought in line.
				if f.State != lock.UpToDate && !planOf(f, true).Kind.Applied() {
					t.Errorf("lock=%q local=%q upstream=%q: force must apply", lk, local, up)
				}
			}
		}
	}
}

func TestNewEntry(t *testing.T) {
	old := lock.Entry{Source: "o/r", Path: "d", Ref: "main", Commit: strings.Repeat("1", 40), Dest: "v",
		Files: map[string]string{"up": "o1", "loc": "o2", "conf": "o3", "rm": "o4", "same": "o5"}}
	st := lock.EntryStatus{Entry: old, UpstreamCommit: strings.Repeat("2", 40), Files: []lock.FileStatus{
		{Rel: "added", State: lock.AddedUpstream, Lock: "", Local: "", Upstream: "n1"},
		{Rel: "conf", State: lock.Conflict, Lock: "o3", Local: "x", Upstream: "n3"},
		{Rel: "loc", State: lock.LocallyModified, Lock: "o2", Local: "x", Upstream: "o2"},
		{Rel: "rm", State: lock.RemovedUpstream, Lock: "o4", Local: "o4"},
		{Rel: "same", State: lock.UpToDate, Lock: "o5", Local: "o5", Upstream: "o5"},
		{Rel: "up", State: lock.UpstreamChanged, Lock: "o1", Local: "o1", Upstream: "n1b"},
	}}

	e, dropped := lock.PlanUpdate(st, false).NewEntry()

	want := map[string]string{"up": "n1b", "added": "n1", "loc": "o2", "conf": "o3", "same": "o5"}
	if dropped || len(e.Files) != len(want) {
		t.Fatalf("files = %v, dropped %v", e.Files, dropped)
	}
	for rel, sha := range want {
		if e.Files[rel] != sha {
			t.Errorf("%s = %q, want %q (kept and skipped files keep their old SHA)", rel, e.Files[rel], sha)
		}
	}
	if e.Commit != strings.Repeat("2", 40) {
		t.Errorf("commit = %s", e.Commit)
	}
	if old.Files["up"] != "o1" || old.Files["rm"] != "o4" || len(old.Files) != 5 {
		t.Errorf("the original entry must not be modified: %v", old.Files)
	}

	// Forced: everything converges on upstream.
	e, _ = lock.PlanUpdate(st, true).NewEntry()
	if e.Files["conf"] != "n3" || e.Files["loc"] != "o2" || e.Files["up"] != "n1b" {
		t.Errorf("forced files = %v", e.Files)
	}
}

func TestNewEntryDropsASingleFileEntryRemovedUpstream(t *testing.T) {
	old := lock.Entry{Source: "o/r", Path: "cfg.yml", Ref: "main", Commit: strings.Repeat("1", 40), Dest: "ci.yml", Kind: lock.KindFile,
		Files: map[string]string{"cfg.yml": "o1"}}
	st := lock.EntryStatus{Entry: old, UpstreamCommit: strings.Repeat("2", 40),
		Files: []lock.FileStatus{{Rel: "cfg.yml", State: lock.RemovedUpstream, Lock: "o1", Local: "o1"}}}
	if _, dropped := lock.PlanUpdate(st, false).NewEntry(); !dropped {
		t.Error("a file entry with no file left has nothing to track")
	}
	// A directory entry that lost every file stays (the path may come back).
	old.Kind = ""
	if e, dropped := lock.PlanUpdate(lock.EntryStatus{Entry: old, UpstreamCommit: st.UpstreamCommit, Files: st.Files}, false).NewEntry(); dropped || len(e.Files) != 0 {
		t.Errorf("dir entry: dropped=%v files=%v", dropped, e.Files)
	}
}

func rawRequestsFor(srv *githubtest.Server, rel string) int { return srv.Count("raw", "/d/"+rel) }

func TestApplyUpdateWritesOnlyWhatChanged(t *testing.T) {
	srv, lockDir, e, c2 := scenario(t)
	client := srv.Client("")
	st := lock.NewChecker(client).CheckEntry(ctx, lockDir, e)
	srv.ResetRequests()

	warnings, err := lock.ApplyUpdate(ctx, client, lockDir, lock.PlanUpdate(st, false), 4)

	if err != nil || len(warnings) != 0 {
		t.Fatalf("err = %v, warnings = %v", err, warnings)
	}
	read := func(rel string) string {
		b, err := os.ReadFile(e.LocalPath(lockDir, rel))
		if err != nil {
			return "<missing>"
		}
		return string(b)
	}
	for rel, want := range map[string]string{
		"up": "up v2\n", "added": "brand new\n", "same": "same\n",
		"loc": "loc EDITED\n", "conf": "conf EDITED\n", "rmmod": "rmmod EDITED\n", // local changes survive
		"rmclean": "<missing>", "delloc": "<missing>", // deleted upstream / kept deleted
	} {
		if got := read(rel); got != want {
			t.Errorf("%s = %q, want %q", rel, got, want)
		}
	}
	// Only the two files that needed new content were downloaded.
	for rel, want := range map[string]int{"up": 1, "added": 1, "same": 0, "loc": 0, "conf": 0, "delloc": 0, "rmclean": 0, "rmmod": 0} {
		if n := rawRequestsFor(srv, rel); n != want {
			t.Errorf("downloads of %s = %d, want %d", rel, n, want)
		}
	}

	// With the entry updated the way the plan says, the next check agrees.
	newEntry, _ := lock.PlanUpdate(st, false).NewEntry()
	after := states(lock.NewChecker(client).CheckEntry(ctx, lockDir, newEntry))
	want := map[string]lock.State{
		"same": lock.UpToDate, "up": lock.UpToDate, "added": lock.UpToDate,
		"loc": lock.LocallyModified, "conf": lock.Conflict, "delloc": lock.DeletedLocally, "rmmod": lock.Conflict,
	}
	for rel, w := range want {
		if after[rel] != w {
			t.Errorf("after update %s = %v, want %v", rel, after[rel], w)
		}
	}
	if _, ok := after["rmclean"]; ok {
		t.Error("a file removed upstream and deleted locally is no longer tracked")
	}
	if newEntry.Commit != c2 {
		t.Errorf("commit = %s", newEntry.Commit)
	}
}

func TestApplyUpdateForceConvergesOnUpstream(t *testing.T) {
	srv, lockDir, e, _ := scenario(t)
	client := srv.Client("")
	st := lock.NewChecker(client).CheckEntry(ctx, lockDir, e)
	plan := lock.PlanUpdate(st, true)

	if _, err := lock.ApplyUpdate(ctx, client, lockDir, plan, 2); err != nil {
		t.Fatal(err)
	}
	newEntry, _ := plan.NewEntry()
	after := lock.NewChecker(client).CheckEntry(ctx, lockDir, newEntry)
	if !after.UpToDate() {
		t.Errorf("after a forced update everything must be up to date: %v", states(after))
	}
	for rel, want := range map[string]string{"loc": "loc v1\n", "conf": "conf v2\n", "delloc": "delloc v1\n", "up": "up v2\n"} {
		if b, _ := os.ReadFile(e.LocalPath(lockDir, rel)); string(b) != want {
			t.Errorf("%s = %q, want %q", rel, b, want)
		}
	}
	for _, rel := range []string{"rmmod", "rmclean"} {
		if _, err := os.Stat(e.LocalPath(lockDir, rel)); !os.IsNotExist(err) {
			t.Errorf("%s should be deleted (removed upstream)", rel)
		}
	}
}

func TestApplyUpdateRefusesIfAFileChangedAfterTheStatus(t *testing.T) {
	for name, victim := range map[string]string{
		"a file about to be overwritten": "up",
		"a file about to be deleted":     "rmclean",
		"a file about to be created":     "added",
	} {
		t.Run(name, func(t *testing.T) {
			srv, lockDir, e, _ := scenario(t)
			client := srv.Client("")
			plan := lock.PlanUpdate(lock.NewChecker(client).CheckEntry(ctx, lockDir, e), false)

			// The user edits the file between the status and the update.
			write(t, e.LocalPath(lockDir, victim), "last-second edit\n")
			srv.ResetRequests()

			_, err := lock.ApplyUpdate(ctx, client, lockDir, plan, 2)

			if err == nil || !strings.Contains(err.Error(), "changed while updating") || !strings.Contains(err.Error(), "vendor/d/"+victim) {
				t.Fatalf("err = %v", err)
			}
			if b, _ := os.ReadFile(e.LocalPath(lockDir, victim)); string(b) != "last-second edit\n" {
				t.Errorf("the last-second edit was lost: %q", b)
			}
			if srv.Count("raw", "") != 0 {
				t.Error("nothing may be downloaded or written when a file changed")
			}
			// Nothing else was touched either.
			if b, _ := os.ReadFile(e.LocalPath(lockDir, "rmclean")); victim != "rmclean" && string(b) != "rmclean v1\n" {
				t.Error("a file was deleted despite the refusal")
			}
			if _, err := os.Stat(e.LocalPath(lockDir, "added")); victim != "added" && err == nil {
				t.Error("a file was created despite the refusal")
			}
		})
	}
}

func TestApplyUpdateFailureLeavesNoPartialFilesAndDeletesNothing(t *testing.T) {
	srv, lockDir, e, _ := scenario(t)
	client := srv.Client("")
	plan := lock.PlanUpdate(lock.NewChecker(client).CheckEntry(ctx, lockDir, e), false)
	srv.FailNext("d/up", 500, 100) // "up" keeps failing after the client's retries

	_, err := lock.ApplyUpdate(ctx, client, lockDir, plan, 1)

	if err == nil || !strings.Contains(err.Error(), "up") {
		t.Fatalf("err = %v", err)
	}
	if b, _ := os.ReadFile(e.LocalPath(lockDir, "up")); string(b) != "up v1\n" {
		t.Errorf("the file that failed must be untouched: %q", b)
	}
	var leftovers []string
	_ = filepath.WalkDir(lockDir, func(p string, d os.DirEntry, _ error) error {
		if strings.HasSuffix(p, ".tweeze-tmp") {
			leftovers = append(leftovers, p)
		}
		return nil
	})
	if len(leftovers) != 0 {
		t.Errorf("partial files left behind: %v", leftovers)
	}
	if _, err := os.Stat(e.LocalPath(lockDir, "rmclean")); err != nil {
		t.Error("deletions must only happen after every write succeeded")
	}
}

func TestApplyUpdateRecordOnlyDownloadsNothing(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	repo.Commit("main", map[string]string{"d/a": "v1\n"})
	lockDir := t.TempDir()
	e := track(t, srv, lockDir, "o", "r", "main", "d", "v", map[string]string{"d/a": "v1\n"})
	repo.Commit("main", map[string]string{"d/a": "v2\n"})
	write(t, e.LocalPath(lockDir, "a"), "v2\n") // already applied by hand
	client := srv.Client("")
	st := lock.NewChecker(client).CheckEntry(ctx, lockDir, e)
	srv.ResetRequests()

	plan := lock.PlanUpdate(st, false)
	if _, err := lock.ApplyUpdate(ctx, client, lockDir, plan, 1); err != nil {
		t.Fatal(err)
	}
	if srv.Count("raw", "") != 0 || plan.Actions[0].Kind != lock.ActRecord {
		t.Errorf("kind %v, raw requests %d", plan.Actions[0].Kind, srv.Count("raw", ""))
	}
	ne, _ := plan.NewEntry()
	if !lock.NewChecker(client).CheckEntry(ctx, lockDir, ne).UpToDate() {
		t.Error("the entry should now be up to date")
	}
}

func TestApplyUpdateReportsWarnings(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	repo.Commit("main", map[string]string{"d/a": "v1\n"})
	lockDir := t.TempDir()
	e := track(t, srv, lockDir, "o", "r", "main", "d", "v", map[string]string{"d/a": "v1\n"})
	repo.Apply("main", githubtest.LFS("d/big.bin", 12345))
	client := srv.Client("")
	st := lock.NewChecker(client).CheckEntry(ctx, lockDir, e)

	warnings, err := lock.ApplyUpdate(ctx, client, lockDir, lock.PlanUpdate(st, false), 1)

	if err != nil || len(warnings) != 1 || warnings[0].Path != "big.bin" || !strings.Contains(warnings[0].Msg, "LFS") {
		t.Errorf("warnings = %+v, err = %v", warnings, err)
	}
}

func TestApplyUpdateRemovesFoldersThatBecomeEmpty(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	v1 := map[string]string{"d/keep": "k\n", "d/gone/deep/a": "a\n", "d/gone/b": "b\n", "d/shared/x": "x\n"}
	repo.Commit("main", v1)
	lockDir := t.TempDir()
	e := track(t, srv, lockDir, "o", "r", "main", "d", "v", v1)
	write(t, filepath.Join(lockDir, "v", "shared", "mine"), "my own file") // untracked, in a folder that loses a tracked file
	repo.Delete("main", "d/gone", "d/shared/x")
	client := srv.Client("")

	plan := lock.PlanUpdate(lock.NewChecker(client).CheckEntry(ctx, lockDir, e), false)
	if _, err := lock.ApplyUpdate(ctx, client, lockDir, plan, 1); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(lockDir, "v", "gone")); !os.IsNotExist(err) {
		t.Error("a folder that became empty (including nested ones) must be removed")
	}
	if _, err := os.Stat(filepath.Join(lockDir, "v", "shared", "mine")); err != nil {
		t.Error("an untracked file must never be touched")
	}
	if _, err := os.Stat(filepath.Join(lockDir, "v", "keep")); err != nil {
		t.Error("unchanged files stay")
	}
}

func TestApplyUpdateSingleFileEntryDoesNotPruneFolders(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	repo.Commit("main", map[string]string{"cfg.yml": "v1\n"})
	lockDir := t.TempDir()
	e := lock.Entry{Source: "o/r", Path: "cfg.yml", Ref: "main", Commit: repo.Head("main"), Dest: ".github/ci.yml", Kind: lock.KindFile,
		Files: map[string]string{"cfg.yml": githash.Bytes([]byte("v1\n"))}}
	write(t, filepath.Join(lockDir, ".github", "ci.yml"), "v1\n")
	repo.Delete("main", "cfg.yml")
	client := srv.Client("")
	st := lock.NewChecker(client).CheckEntry(ctx, lockDir, e)

	plan := lock.PlanUpdate(st, false)
	if _, err := lock.ApplyUpdate(ctx, client, lockDir, plan, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(lockDir, ".github", "ci.yml")); !os.IsNotExist(err) {
		t.Error("the file should be deleted")
	}
	if _, err := os.Stat(filepath.Join(lockDir, ".github")); err != nil {
		t.Error("the folder of a single-file entry may be shared and must stay")
	}
	if _, dropped := plan.NewEntry(); !dropped {
		t.Error("the entry should be dropped")
	}
}

func TestApplyUpdateNothingToDo(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	repo.Commit("main", map[string]string{"d/a": "x\n"})
	lockDir := t.TempDir()
	e := track(t, srv, lockDir, "o", "r", "main", "d", "v", map[string]string{"d/a": "x\n"})
	client := srv.Client("")
	plan := lock.PlanUpdate(lock.NewChecker(client).CheckEntry(ctx, lockDir, e), false)
	srv.ResetRequests()
	if _, err := lock.ApplyUpdate(ctx, client, lockDir, plan, 1); err != nil || len(plan.Actions) != 0 || len(srv.Requests()) != 0 {
		t.Errorf("err %v, actions %d, requests %d", err, len(plan.Actions), len(srv.Requests()))
	}
}

func TestApplyUpdateCancelled(t *testing.T) {
	srv, lockDir, e, _ := scenario(t)
	client := srv.Client("")
	plan := lock.PlanUpdate(lock.NewChecker(client).CheckEntry(ctx, lockDir, e), false)
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := lock.ApplyUpdate(cctx, client, lockDir, plan, 2); err == nil {
		t.Fatal("expected an error")
	}
	if _, err := os.Stat(e.LocalPath(lockDir, "rmclean")); err != nil {
		t.Error("nothing may be deleted after a cancelled update")
	}
}

func TestPruneEmptyDirs(t *testing.T) {
	root := t.TempDir()
	top := filepath.Join(root, "top")
	mk := func(p string) { write(t, filepath.Join(top, p), "x") }
	mk("a/b/c/f1")
	mk("a/b/keep")
	mk("z/f2")
	for _, p := range []string{"a/b/c/f1", "z/f2"} {
		if err := os.Remove(filepath.Join(top, p)); err != nil {
			t.Fatal(err)
		}
	}

	lock.PruneEmptyDirs(top, []string{filepath.Join(top, "a/b/c/f1"), filepath.Join(top, "z/f2")})

	for p, want := range map[string]bool{"a/b/c": false, "z": false, "a/b": true, "a": true, "": true} {
		if _, err := os.Stat(filepath.Join(top, p)); (err == nil) != want {
			t.Errorf("exists(%q) = %v, want %v", p, err == nil, want)
		}
	}
	// top itself goes when it empties, but nothing above it does.
	_ = os.RemoveAll(filepath.Join(top, "a"))
	lock.PruneEmptyDirs(top, nil)
	if _, err := os.Stat(top); !os.IsNotExist(err) {
		t.Error("an empty top should be removed")
	}
	if _, err := os.Stat(root); err != nil {
		t.Error("nothing above top may be removed")
	}
}

func TestConflictDetail(t *testing.T) {
	for name, tc := range map[string]struct {
		f    lock.FileStatus
		want string
	}{
		"plain conflict":        {lock.FileStatus{State: lock.Conflict, Lock: "a", Local: "b", Upstream: "c"}, ""},
		"edited, removed":       {lock.FileStatus{State: lock.Conflict, Lock: "a", Local: "b"}, "edited locally, removed upstream"},
		"deleted, changed":      {lock.FileStatus{State: lock.Conflict, Lock: "a", Upstream: "c"}, "deleted locally, changed upstream"},
		"unrelated file in way": {lock.FileStatus{State: lock.Conflict, Local: "b", Upstream: "c"}, "new upstream file, but a different local file is in the way"},
		"not a conflict at all": {lock.FileStatus{State: lock.UpstreamChanged, Lock: "a", Local: "a", Upstream: "c"}, ""},
	} {
		if got := tc.f.ConflictDetail(); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}
