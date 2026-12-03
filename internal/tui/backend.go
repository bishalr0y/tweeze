// Package tui is the Bubble Tea terminal UI. Like the CLI it is a thin
// front-end: everything it knows about GitHub comes through Backend, which
// *github.Client satisfies, so tests run it against the fake GitHub.
package tui

import (
	"context"
	"io"

	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/source"
)

// Backend is what the UI needs from the engine. Every call is made from a
// tea.Cmd, never from Update or View, so the interface never blocks the UI.
type Backend interface {
	// Resolve pins a source to a commit (and finds the default branch).
	Resolve(ctx context.Context, src source.Source) (github.Resolved, error)
	// Tree loads the file tree of a commit.
	Tree(ctx context.Context, owner, repo, commit string) (*github.Tree, error)
	// FileContent streams a file at a commit, for the preview.
	FileContent(ctx context.Context, owner, repo, commit, path string) (io.ReadCloser, error)
	// Branches and Tags list the refs for the ref picker, capped at
	// github.MaxRefs each.
	Branches(ctx context.Context, owner, repo string) (github.RefList, error)
	Tags(ctx context.Context, owner, repo string) (github.RefList, error)
	// DefaultBranch names the branch the picker lists first.
	DefaultBranch(ctx context.Context, owner, repo string) (string, error)
	// Authenticated reports whether requests carry a token. When false the UI
	// warns about GitHub's 60 requests per hour limit.
	Authenticated() bool
}

var _ Backend = (*github.Client)(nil)
