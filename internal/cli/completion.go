package cli

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bishalr0y/tweeze/internal/lock"
)

// Shell completion. Cobra generates the completion scripts ("tweeze completion
// bash|zsh|fish|powershell") and knows every command and flag by itself, so a
// command added later is completed with no change here. What cobra cannot know
// are the values of the arguments, which these functions supply from local
// files only: completion never touches the network, so it is instant.

// completeRecentRepos completes the <source> argument of get, add and browse
// with the repositories opened recently in the TUI.
func (a *app) completeRecentRepos(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 || a.env.RecentRepos == nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	var out []string
	for _, repo := range a.env.RecentRepos() {
		if hasPrefixFold(repo, toComplete) {
			out = append(out, repo)
		}
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

// completeTrackedDests completes the <dest> arguments of update, diff and
// remove with the destinations in the nearest tweeze.lock, as paths from the
// working directory (the way the commands take them). Each carries a hint of
// where it comes from. max is how many arguments the command takes (0 for any
// number); destinations already on the command line are not offered again.
func (a *app) completeTrackedDests(max int) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if max > 0 && len(args) >= max {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		cwd, err := a.env.Getwd()
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		lockPath, err := lock.Find(cwd)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		lf, err := lock.Load(lockPath)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		lockDir := filepath.Dir(lockPath)
		given := map[string]bool{}
		for _, arg := range args {
			given[filepath.Clean(arg)] = true
		}
		var out []string
		for _, e := range lf.Entries {
			rel, err := filepath.Rel(cwd, filepath.Join(lockDir, filepath.FromSlash(e.Dest)))
			if err != nil || given[rel] || !hasPrefixFold(rel, toComplete) {
				continue
			}
			out = append(out, rel+"\t"+describeEntry(e))
		}
		sort.Strings(out)
		return out, cobra.ShellCompDirectiveNoFileComp
	}
}

// describeEntry is the hint shown next to a tracked destination.
func describeEntry(e lock.Entry) string {
	s := e.Source
	if e.Path != "" {
		s += "/" + e.Path
	}
	if e.Ref != "" {
		s += "@" + e.Ref
	}
	return s
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}
