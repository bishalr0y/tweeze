package lock

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// PruneEmptyDirs removes the directories that deleting the given files left
// empty, walking up from each file's directory but never above top, and also
// top itself if it ends up empty. A directory that still holds anything is left
// alone, so files tweeze did not download are never touched.
func PruneEmptyDirs(top string, deleted []string) {
	dirs := map[string]bool{top: true}
	for _, p := range deleted {
		for d := filepath.Dir(p); d != top && strings.HasPrefix(d, top); d = filepath.Dir(d) {
			dirs[d] = true
		}
	}
	all := make([]string, 0, len(dirs))
	for d := range dirs {
		all = append(all, d)
	}
	// Deepest first, so nested empty folders collapse upwards.
	sort.Slice(all, func(i, j int) bool { return len(all[i]) > len(all[j]) })
	for _, d := range all {
		_ = os.Remove(d) // fails harmlessly if the folder is not empty or already gone
	}
}
