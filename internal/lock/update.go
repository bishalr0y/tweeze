package lock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/bishalr0y/tweeze/internal/fetch"
	"github.com/bishalr0y/tweeze/internal/github"
)

// ActionKind is what update does with one file.
type ActionKind int

const (
	// ActWrite fetches the upstream content and writes it over the local file.
	ActWrite ActionKind = iota
	// ActRecord changes only the lockfile: the local file already equals the
	// new upstream content, so there is nothing to write.
	ActRecord
	// ActDelete deletes the local file, which was removed upstream.
	ActDelete
	// ActKeep leaves a locally changed file alone.
	ActKeep
	// ActSkip leaves a conflicting file alone and reports it.
	ActSkip
)

// Applied reports whether the action brings the file in line with upstream.
func (k ActionKind) Applied() bool { return k == ActWrite || k == ActRecord || k == ActDelete }

// FileAction is the decision for one file that is not up to date.
type FileAction struct {
	File FileStatus
	Kind ActionKind
	// Text is the outcome in words: "updated", "added", "removed",
	// "kept (local changes)", "skipped: conflict", ...
	Text string
	// Detail refines a skipped conflict (see FileStatus.ConflictDetail).
	Detail string
}

// UpdatePlan is what update will do for one entry.
type UpdatePlan struct {
	Entry Entry
	// Commit is the upstream commit the entry moves to.
	Commit string
	// Force was set: local changes may be overwritten.
	Force bool
	// Actions has one item per file that is not up to date, in file order.
	Actions []FileAction
}

// PlanUpdate decides what to do with every file of a checked entry.
//
// The rule it enforces: a file with local changes is never overwritten or
// deleted unless force is set. Files that only changed upstream are written,
// files added upstream are created, files removed upstream are deleted (only
// when the local copy is untouched), and everything else is kept or skipped.
func PlanUpdate(st EntryStatus, force bool) UpdatePlan {
	p := UpdatePlan{Entry: st.Entry, Commit: st.UpstreamCommit, Force: force}
	for _, f := range st.Files {
		var a FileAction
		switch f.State {
		case UpToDate:
			continue
		case UpstreamChanged:
			a = FileAction{Kind: writeOrRecord(f), Text: "updated"}
		case AddedUpstream:
			a = FileAction{Kind: writeOrRecord(f), Text: "added"}
		case RemovedUpstream:
			a = FileAction{Kind: ActDelete, Text: "removed"}
		case LocallyModified:
			if force {
				a = FileAction{Kind: writeOrRecord(f), Text: "updated (local changes overwritten)"}
			} else {
				a = FileAction{Kind: ActKeep, Text: "kept (local changes)"}
			}
		case DeletedLocally:
			if force {
				a = FileAction{Kind: ActWrite, Text: "restored"}
			} else {
				a = FileAction{Kind: ActKeep, Text: "kept (deleted locally)"}
			}
		case Conflict:
			switch {
			case !force:
				a = FileAction{Kind: ActSkip, Text: "skipped: conflict", Detail: f.ConflictDetail()}
			case f.Upstream == "":
				a = FileAction{Kind: ActDelete, Text: "removed (local changes discarded)"}
			default:
				a = FileAction{Kind: writeOrRecord(f), Text: "updated (local changes overwritten)"}
			}
		}
		a.File = f
		p.Actions = append(p.Actions, a)
	}
	return p
}

// writeOrRecord skips the download when the local file already has the
// upstream content.
func writeOrRecord(f FileStatus) ActionKind {
	if f.Local != "" && f.Local == f.Upstream {
		return ActRecord
	}
	return ActWrite
}

// Writes returns the files whose upstream content must be fetched and written.
func (p UpdatePlan) Writes() []FileAction {
	var out []FileAction
	for _, a := range p.Actions {
		if a.Kind == ActWrite {
			out = append(out, a)
		}
	}
	return out
}

// NewEntry returns the lock entry as it should be after the plan has been
// applied: the new commit, the upstream blob SHA of every file that was
// brought up to date, deleted files dropped, and the old SHA kept for every
// file that was kept or skipped, so those keep showing as locally modified or
// conflicting. dropped is true for a single-file entry whose file was removed
// upstream: it has nothing left to track.
func (p UpdatePlan) NewEntry() (e Entry, dropped bool) {
	e = p.Entry
	e.Commit = p.Commit
	e.Files = make(map[string]string, len(p.Entry.Files))
	for rel, sha := range p.Entry.Files {
		e.Files[rel] = sha
	}
	for _, a := range p.Actions {
		switch {
		case a.Kind == ActDelete:
			delete(e.Files, a.File.Rel)
		case a.Kind.Applied():
			e.Files[a.File.Rel] = a.File.Upstream
		}
	}
	return e, e.IsFile() && len(e.Files) == 0
}

// ApplyUpdate carries out the plan on disk: it writes the files that changed
// upstream (atomically, through the download engine, each verified against its
// git blob SHA), then deletes the files that were removed upstream and any
// folder that becomes empty. It does not touch the lockfile.
//
// Unless the plan is forced, every file it is about to overwrite or delete is
// re-checked first, and the whole update is refused if one changed since the
// status was computed, so a last-moment edit is never lost. If it returns an
// error nothing has been deleted and no partial file is left behind; files that
// had already been written are complete and stay (a later update records them).
func ApplyUpdate(ctx context.Context, c fetch.Content, lockDir string, p UpdatePlan, jobs int) ([]fetch.Warning, error) {
	if !p.Force {
		for _, a := range p.Actions {
			if !a.Kind.Applied() {
				continue
			}
			got, _, err := localSHA(p.Entry.LocalPath(lockDir, a.File.Rel))
			if err != nil {
				return nil, err
			}
			if got != a.File.Local {
				return nil, fmt.Errorf("%s changed while updating; nothing was deleted, run update again",
					DisplayPath(p.Entry, a.File.Rel))
			}
		}
	}

	warnings, err := writeFiles(ctx, c, lockDir, p, jobs)
	if err != nil {
		return warnings, err
	}

	var deleted []string
	for _, a := range p.Actions {
		if a.Kind != ActDelete {
			continue
		}
		path := p.Entry.LocalPath(lockDir, a.File.Rel)
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return warnings, err
		}
		deleted = append(deleted, path)
	}
	if len(deleted) > 0 && !p.Entry.IsFile() {
		PruneEmptyDirs(filepath.Join(lockDir, filepath.FromSlash(p.Entry.Dest)), deleted)
	}
	return warnings, nil
}

func writeFiles(ctx context.Context, c fetch.Content, lockDir string, p UpdatePlan, jobs int) ([]fetch.Warning, error) {
	writes := p.Writes()
	if len(writes) == 0 {
		return nil, nil
	}
	owner, repo, err := p.Entry.Repo()
	if err != nil {
		return nil, err
	}
	plan := &fetch.Plan{
		Resolved: github.Resolved{Owner: owner, Repo: repo, Ref: p.Entry.Ref, Commit: p.Commit, Path: p.Entry.Path},
		Dest:     filepath.Join(lockDir, filepath.FromSlash(p.Entry.Dest)),
		IsDir:    !p.Entry.IsFile(),
	}
	for _, a := range writes {
		plan.Jobs = append(plan.Jobs, fetch.Job{
			Rel:      a.File.Rel,
			RepoPath: a.File.Entry.Path,
			Local:    p.Entry.LocalPath(lockDir, a.File.Rel),
			Entry:    a.File.Entry,
		})
	}
	sort.Slice(plan.Jobs, func(i, j int) bool { return plan.Jobs[i].Rel < plan.Jobs[j].Rel })

	// Force: the decision to overwrite was made above (by status and the plan).
	var warnings []fetch.Warning
	var runErr error
	for ev := range fetch.Run(ctx, c, plan, fetch.Options{Jobs: jobs, Force: true}) {
		switch ev := ev.(type) {
		case fetch.Warning:
			warnings = append(warnings, ev)
		case fetch.Failed:
			runErr = ev.Err
		}
	}
	return warnings, runErr
}
