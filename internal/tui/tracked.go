package tui

import (
	"os"

	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/lock"
)

// trackedPaths reads the nearest tweeze.lock above the working directory and
// returns, for the repository, what it tracks: repository path -> dest. It is
// empty when there is no lockfile or it cannot be read, since the browser only
// uses it to mark things.
func trackedPaths(res github.Resolved) map[string]string {
	cwd, err := os.Getwd()
	if err != nil {
		return nil
	}
	path, err := lock.Find(cwd)
	if err != nil {
		return nil
	}
	lf, err := lock.Load(path)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, e := range lf.Entries {
		if e.Source == res.Owner+"/"+res.Repo {
			out[e.Path] = e.Dest
		}
	}
	return out
}
