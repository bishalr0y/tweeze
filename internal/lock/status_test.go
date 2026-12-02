package lock

import (
	"reflect"
	"testing"

	"github.com/bishalr0y/tweeze/internal/github"
)

func TestClassifyEveryRow(t *testing.T) {
	const none = ""
	tests := []struct {
		name                 string
		lock, local, upstrem string
		want                 State
	}{
		// The four rows of the table.
		{"local same, upstream same", "a", "a", "a", UpToDate},
		{"local same, upstream different", "a", "a", "b", UpstreamChanged},
		{"local different, upstream same", "a", "b", "a", LocallyModified},
		{"local different, upstream different", "a", "b", "c", Conflict},

		// Added upstream.
		{"added upstream, nothing local", none, none, "b", AddedUpstream},
		{"added upstream, identical file already local", none, "b", "b", AddedUpstream},
		{"added upstream, unrelated local file in the way", none, "c", "b", Conflict},

		// Removed upstream.
		{"removed upstream, local untouched", "a", "a", none, RemovedUpstream},
		{"removed upstream, already gone locally", "a", none, none, RemovedUpstream},
		{"removed upstream, edited locally", "a", "b", none, Conflict},

		// Deleted locally.
		{"deleted locally, upstream same", "a", none, "a", DeletedLocally},
		{"deleted locally, upstream changed", "a", none, "b", Conflict},

		// A local copy that already matches the new upstream is not a conflict.
		{"local already equals new upstream", "a", "b", "b", UpstreamChanged},

		{"nothing anywhere", none, none, none, UpToDate},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Classify(tt.lock, tt.local, tt.upstrem); got != tt.want {
				t.Errorf("Classify(lock=%q, local=%q, upstream=%q) = %v, want %v", tt.lock, tt.local, tt.upstrem, got, tt.want)
			}
		})
	}
}

func TestClassifyIsExhaustiveOverAllCombinations(t *testing.T) {
	// Every combination of {absent, a, b, c} for the three inputs gets a state,
	// and the table's invariants hold for all of them.
	vals := []string{"", "a", "b", "c"}
	for _, lock := range vals {
		for _, local := range vals {
			for _, up := range vals {
				s := Classify(lock, local, up)
				if s.String() == "unknown" {
					t.Errorf("Classify(%q,%q,%q) has no state", lock, local, up)
				}
				// Nothing is "up to date" unless local and upstream both equal the lock.
				if s == UpToDate && lock != "" && (local != lock || up != lock) {
					t.Errorf("Classify(%q,%q,%q) = up to date", lock, local, up)
				}
				// update must never silently overwrite a local change: states
				// that update applies (UpstreamChanged, RemovedUpstream, AddedUpstream)
				// never have a local file that differs from both lock and upstream.
				if s == UpstreamChanged && local != lock && local != up {
					t.Errorf("Classify(%q,%q,%q) = upstream changed would overwrite a local edit", lock, local, up)
				}
				if s == RemovedUpstream && local != "" && local != lock {
					t.Errorf("Classify(%q,%q,%q) = removed upstream would delete a local edit", lock, local, up)
				}
			}
		}
	}
}

func TestStateStrings(t *testing.T) {
	want := map[State]string{
		UpToDate: "up to date", UpstreamChanged: "upstream changed", LocallyModified: "locally modified",
		Conflict: "conflict", AddedUpstream: "added upstream", RemovedUpstream: "removed upstream",
		DeletedLocally: "deleted locally", State(99): "unknown",
	}
	for s, w := range want {
		if s.String() != w {
			t.Errorf("%d.String() = %q, want %q", s, s.String(), w)
		}
	}
	for s, want := range map[State]bool{
		UpToDate: false, UpstreamChanged: false, AddedUpstream: false, RemovedUpstream: false,
		LocallyModified: true, DeletedLocally: true, Conflict: true,
	} {
		if s.LocallyChanged() != want {
			t.Errorf("%v.LocallyChanged() = %v", s, s.LocallyChanged())
		}
	}
}

func TestComputeFiles(t *testing.T) {
	e := Entry{Files: map[string]string{"same": "1", "up": "2", "loc": "3", "conf": "4", "gone": "5", "del": "6"}}
	local := map[string]string{"same": "1", "up": "2", "loc": "3x", "conf": "4x", "gone": "5"} // "del" absent
	up := func(sha string) github.Entry { return github.Entry{Path: "p/" + sha, SHA: sha} }
	upstream := map[string]github.Entry{
		"same": up("1"), "up": up("2b"), "loc": up("3"), "conf": up("4y"), "del": up("6"), "new": up("7"),
	}

	got := ComputeFiles(e, local, upstream)

	want := []struct {
		rel   string
		state State
	}{
		{"conf", Conflict}, {"del", DeletedLocally}, {"gone", RemovedUpstream}, {"loc", LocallyModified},
		{"new", AddedUpstream}, {"same", UpToDate}, {"up", UpstreamChanged},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d files: %+v", len(got), got)
	}
	for i, w := range want {
		if got[i].Rel != w.rel || got[i].State != w.state {
			t.Errorf("file %d = %s/%v, want %s/%v", i, got[i].Rel, got[i].State, w.rel, w.state)
		}
	}
	byRel := map[string]FileStatus{}
	for _, f := range got {
		byRel[f.Rel] = f
	}
	if f := byRel["up"]; f.Lock != "2" || f.Local != "2" || f.Upstream != "2b" || f.Entry.Path != "p/2b" {
		t.Errorf("up = %+v (the upstream tree entry must be carried for update)", f)
	}
	if f := byRel["gone"]; f.Upstream != "" || !reflect.DeepEqual(f.Entry, github.Entry{}) {
		t.Errorf("gone = %+v", f)
	}
}

func TestEntryStatusHelpers(t *testing.T) {
	s := EntryStatus{Files: []FileStatus{{State: UpToDate}, {State: UpToDate}}}
	if !s.UpToDate() || s.Count(UpToDate) != 2 || s.Count(Conflict) != 0 {
		t.Errorf("%+v", s)
	}
	s.Files = append(s.Files, FileStatus{State: UpstreamChanged})
	if s.UpToDate() || s.Count(UpstreamChanged) != 1 {
		t.Errorf("%+v", s)
	}
	if (EntryStatus{Err: errTest}).UpToDate() {
		t.Error("an entry that could not be checked is not up to date")
	}
	if !(EntryStatus{}).UpToDate() {
		t.Error("an entry with no files and no error has nothing out of date")
	}
}

var errTest = &testErr{}

type testErr struct{}

func (*testErr) Error() string { return "boom" }
