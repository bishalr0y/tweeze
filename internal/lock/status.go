package lock

import (
	"sort"

	"github.com/bishalr0y/tweeze/internal/github"
)

// State is the status of one tracked file.
type State int

const (
	// UpToDate: local, lock and upstream all agree.
	UpToDate State = iota
	// UpstreamChanged: the local copy is untouched and upstream moved on.
	// update applies it.
	UpstreamChanged
	// LocallyModified: edited locally, upstream unchanged. update leaves it.
	LocallyModified
	// Conflict: changed on both sides (or edited locally and removed upstream,
	// or deleted locally and changed upstream). update skips it unless forced.
	Conflict
	// AddedUpstream: a new file upstream with nothing different in its place
	// locally. update writes it.
	AddedUpstream
	// RemovedUpstream: deleted upstream, and the local copy is untouched (or
	// already gone). update deletes it.
	RemovedUpstream
	// DeletedLocally: removed locally, unchanged upstream. Counts as a local
	// modification: update leaves it deleted.
	DeletedLocally
)

func (s State) String() string {
	switch s {
	case UpToDate:
		return "up to date"
	case UpstreamChanged:
		return "upstream changed"
	case LocallyModified:
		return "locally modified"
	case Conflict:
		return "conflict"
	case AddedUpstream:
		return "added upstream"
	case RemovedUpstream:
		return "removed upstream"
	case DeletedLocally:
		return "deleted locally"
	}
	return "unknown"
}

// LocallyChanged reports whether the user has changed this file locally (edited
// or deleted it), so update must not silently overwrite it.
func (s State) LocallyChanged() bool {
	return s == LocallyModified || s == DeletedLocally || s == Conflict
}

// Classify decides the state of one file from its git blob SHAs: lock is the
// SHA recorded in the lockfile, local the SHA of the file on disk, upstream
// the SHA in the latest upstream tree. An empty string means "absent".
//
//	local vs lock | upstream vs lock | state
//	same          | same             | up to date
//	same          | different        | upstream changed
//	different     | same             | locally modified
//	different     | different        | conflict
//
// plus: a file only upstream is added upstream; a file in the lock but gone
// upstream is removed upstream (a conflict if it was edited locally); a file
// missing locally while unchanged upstream is deleted locally. A local file
// that already equals the new upstream content is not a conflict.
func Classify(lock, local, upstream string) State {
	if lock == "" { // not tracked yet
		switch {
		case upstream == "":
			return UpToDate // nothing anywhere (not reachable through ComputeFiles)
		case local == "" || local == upstream:
			return AddedUpstream
		default:
			return Conflict // an unrelated local file is in the way
		}
	}
	if upstream == "" { // removed upstream
		if local == "" || local == lock {
			return RemovedUpstream
		}
		return Conflict
	}
	if upstream == lock {
		switch local {
		case lock:
			return UpToDate
		case "":
			return DeletedLocally
		default:
			return LocallyModified
		}
	}
	// Upstream changed.
	if local == lock || local == upstream {
		return UpstreamChanged
	}
	return Conflict
}

// FileStatus is the state of one file of an entry.
type FileStatus struct {
	// Rel is the file's path relative to the entry's dest.
	Rel   string
	State State
	// Lock, Local and Upstream are git blob SHAs ("" if absent).
	Lock, Local, Upstream string
	// Entry is the upstream tree entry (zero if the file is gone upstream),
	// carrying the repo path and mode that update needs to fetch it.
	Entry github.Entry
}

// ConflictDetail says what kind of conflict this is, for a Conflict file whose
// cause is not the plain "changed on both sides" (which has no detail).
func (f FileStatus) ConflictDetail() string {
	if f.State != Conflict {
		return ""
	}
	switch {
	case f.Lock == "":
		return "new upstream file, but a different local file is in the way"
	case f.Upstream == "":
		return "edited locally, removed upstream"
	case f.Local == "":
		return "deleted locally, changed upstream"
	}
	return ""
}

// ComputeFiles classifies every file of e. local holds the blob SHAs of the
// files present on disk, keyed like e.Files; upstream holds the current
// upstream files keyed the same way. The result is sorted by Rel.
func ComputeFiles(e Entry, local map[string]string, upstream map[string]github.Entry) []FileStatus {
	rels := map[string]bool{}
	for rel := range e.Files {
		rels[rel] = true
	}
	for rel := range upstream {
		rels[rel] = true
	}
	out := make([]FileStatus, 0, len(rels))
	for rel := range rels {
		up := upstream[rel]
		fs := FileStatus{Rel: rel, Lock: e.Files[rel], Local: local[rel], Upstream: up.SHA, Entry: up}
		fs.State = Classify(fs.Lock, fs.Local, fs.Upstream)
		out = append(out, fs)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Rel < out[j].Rel })
	return out
}

// EntryStatus is the status of one tracked entry.
type EntryStatus struct {
	Entry Entry
	// UpstreamCommit is the commit the entry's ref points at now.
	UpstreamCommit string
	// Files has one item per file, including up-to-date ones.
	Files []FileStatus
	// Err is set if the entry could not be checked (repository gone, network,
	// ...). Other entries are unaffected.
	Err error
}

// UpToDate reports whether the entry was checked and every file is up to date.
func (s EntryStatus) UpToDate() bool {
	if s.Err != nil {
		return false
	}
	for _, f := range s.Files {
		if f.State != UpToDate {
			return false
		}
	}
	return true
}

// Count returns how many files are in the given state.
func (s EntryStatus) Count(state State) int {
	n := 0
	for _, f := range s.Files {
		if f.State == state {
			n++
		}
	}
	return n
}
