package tui

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/sahilm/fuzzy"
)

// maxResults caps the list the filter shows, so rendering stays cheap in
// repositories with tens of thousands of files.
const maxResults = 500

// match is one filter result.
type match struct {
	path string
	// idx are the rune positions in path that matched the query, for
	// highlighting.
	idx []int
}

type pathSource []string

func (p pathSource) String(i int) string { return p[i] }
func (p pathSource) Len() int            { return len(p) }

// filterPaths returns the paths that match query as a fuzzy subsequence, best
// first, at most max of them, plus how many matched in total.
//
// Ranking is the matcher's (consecutive characters, matches after a separator
// such as "/" or ".", camelCase boundaries) with two adjustments for paths: a
// match that lies entirely in the file name beats one spread over the
// directories, and among equals the shorter path wins.
//
// An empty query matches everything, in path order.
func filterPaths(paths []string, query string, max int) (results []match, total int) {
	query = strings.TrimSpace(query)
	if query == "" {
		n := min(len(paths), max)
		results = make([]match, n)
		for i := 0; i < n; i++ {
			results[i] = match{path: paths[i]}
		}
		return results, len(paths)
	}
	found := fuzzy.FindFrom(query, pathSource(paths))
	total = len(found)
	type ranked struct {
		m     match
		score int
	}
	all := make([]ranked, len(found))
	for i, f := range found {
		score := f.Score
		// The matcher counts a match right after a separator as a word start but
		// not one at the very start of the path; make them equal.
		if len(f.MatchedIndexes) > 0 && f.MatchedIndexes[0] == 0 {
			score += 10
		}
		idx := runePositions(f.Str, f.MatchedIndexes)
		// Prefer matches that lie entirely in the file name. The matcher takes
		// the leftmost match, which can land in a directory name that merely
		// resembles the query, so also look at the file name on its own.
		if base := strings.LastIndexByte(f.Str, '/') + 1; base > 0 {
			if allAtOrAfter(f.MatchedIndexes, base) {
				score += 15
			} else if bi := subsequence(f.Str[base:], query); bi != nil {
				score += 15
				off := utf8.RuneCountInString(f.Str[:base])
				for j := range bi {
					bi[j] += off
				}
				idx = bi
			}
		}
		all[i] = ranked{match{path: f.Str, idx: idx}, score}
	}
	sortRanked(all, func(a, b ranked) bool {
		if a.score != b.score {
			return a.score > b.score
		}
		if len(a.m.path) != len(b.m.path) {
			return len(a.m.path) < len(b.m.path)
		}
		return a.m.path < b.m.path
	})
	n := min(len(all), max)
	results = make([]match, n)
	for i := 0; i < n; i++ {
		results[i] = all[i].m
	}
	return results, total
}

// subsequence returns the rune positions at which query matches s as a
// case-insensitive subsequence (leftmost), or nil if it does not.
func subsequence(s, query string) []int {
	q := []rune(strings.ToLower(query))
	if len(q) == 0 {
		return nil
	}
	out := make([]int, 0, len(q))
	k := 0
	for i, r := range []rune(strings.ToLower(s)) {
		if r == q[k] {
			out = append(out, i)
			if k++; k == len(q) {
				return out
			}
		}
	}
	return nil
}

// runePositions converts the matcher's byte offsets into rune positions.
func runePositions(s string, byteIdx []int) []int {
	out := make([]int, len(byteIdx))
	for i, b := range byteIdx {
		out[i] = utf8.RuneCountInString(s[:b])
	}
	return out
}

func allAtOrAfter(idx []int, from int) bool {
	for _, i := range idx {
		if i < from {
			return false
		}
	}
	return true
}

func sortRanked[T any](s []T, less func(a, b T) bool) {
	sort.Slice(s, func(i, j int) bool { return less(s[i], s[j]) })
}
