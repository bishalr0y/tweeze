package tui

import (
	"sort"
	"strings"
)

// SelState is how much of an item is selected.
type SelState int

const (
	// SelNone: nothing in it is selected.
	SelNone SelState = iota
	// SelPartial: a folder with some, but not all, of its files selected.
	SelPartial
	// SelAll: the item, or everything in it, is selected.
	SelAll
)

// Selection is the set of selected files and folders.
//
// It stores marks rather than files. A mark on a path says "this path and
// everything beneath it is selected" (true) or "...is not selected" (false); a
// path takes the mark of its nearest marked ancestor, or itself. So selecting a
// folder is one mark however many files it holds, which matters in huge
// repositories where most folders are not even loaded. Marks are kept
// minimal: one is never set where the inherited value would already be right.
//
//	select docs/           marks: {docs: true}
//	deselect docs/a.md     marks: {docs: true, docs/a.md: false}   (docs is partial)
//	select docs/a.md again marks: {docs: true}
type Selection struct {
	marks map[string]bool
}

// NewSelection returns an empty selection.
func NewSelection() *Selection { return &Selection{marks: map[string]bool{}} }

// Empty reports whether nothing at all is selected.
func (s *Selection) Empty() bool {
	for _, v := range s.marks {
		if v {
			return false
		}
	}
	return true
}

// Clear deselects everything.
func (s *Selection) Clear() { s.marks = map[string]bool{} }

// effective is the value a path inherits: its own mark, else its nearest
// marked ancestor's, else false. The root is ancestor of everything.
func (s *Selection) effective(p string) bool {
	for {
		if v, ok := s.marks[p]; ok {
			return v
		}
		if p == "" {
			return false
		}
		p = parentOf(p)
	}
}

// inherited is what p would inherit if it had no mark of its own.
func (s *Selection) inherited(p string) bool {
	if p == "" {
		return false
	}
	return s.effective(parentOf(p))
}

// marksBeneath returns the set of every path that has a mark somewhere below
// it, so callers can skip descending into folders that are uniform.
func (s *Selection) marksBeneath() map[string]bool {
	m := map[string]bool{}
	for p := range s.marks {
		for a := p; a != ""; {
			a = parentOf(a)
			if m[a] {
				break
			}
			m[a] = true
		}
	}
	return m
}

// State returns how much of p is selected.
func (s *Selection) State(ix *index, p string) SelState {
	e, known := ix.byPath[p]
	if !known || !e.IsDir() {
		if s.effective(p) {
			return SelAll
		}
		return SelNone
	}
	hasMarks := false
	for m := range s.marks {
		if strings.HasPrefix(m, p+"/") {
			hasMarks = true
			break
		}
	}
	if !hasMarks {
		if s.effective(p) {
			return SelAll
		}
		return SelNone
	}
	files, _, _ := s.count(ix, p)
	switch {
	case files == 0:
		return SelNone
	case files >= ix.files[p] && ix.complete[p]:
		return SelAll
	}
	return SelPartial
}

// Toggle flips p. A folder that is not fully selected becomes fully selected
// (like a checkbox in a tree); a fully selected one is cleared.
func (s *Selection) Toggle(ix *index, p string) {
	if e, ok := ix.byPath[p]; ok && e.Type == "commit" {
		return // submodules are never downloaded
	}
	s.set(p, s.State(ix, p) != SelAll)
}

// set makes p and everything beneath it selected (v) or not, keeping marks
// minimal.
func (s *Selection) set(p string, v bool) {
	for m := range s.marks {
		if m == p || strings.HasPrefix(m, p+"/") {
			delete(s.marks, m)
		}
	}
	if s.inherited(p) != v {
		s.marks[p] = v
	}
}

// count returns how many files and bytes are selected at or beneath p, using
// what is loaded, and whether that is exact.
func (s *Selection) count(ix *index, p string) (files int, bytes int64, exact bool) {
	return s.countFrom(ix, p, s.marksBeneath(), s.inherited(p))
}

func (s *Selection) countFrom(ix *index, p string, below map[string]bool, parentValue bool) (int, int64, bool) {
	value := parentValue
	if v, ok := s.marks[p]; ok {
		value = v
	}
	e, known := ix.byPath[p]
	if p != "" && (!known || !e.IsDir()) {
		if known && countsAsFile(e) && value {
			return 1, e.Size, true
		}
		return 0, 0, true
	}
	if !below[p] { // uniform: no marks inside
		if !value {
			return 0, 0, true
		}
		return ix.files[p], ix.bytes[p], ix.complete[p]
	}
	files, bytes, exact := 0, int64(0), true
	for _, k := range ix.kids[p] {
		f, b, ex := s.countFrom(ix, k.Path, below, value)
		files, bytes, exact = files+f, bytes+b, exact && ex
	}
	if !ix.loaded[p] && value {
		exact = false
	}
	return files, bytes, exact
}

// Totals returns the number of files and bytes selected. exact is false when a
// selected folder has parts that are not loaded yet (huge repositories), in
// which case the numbers are lower bounds. A file selected both on its own and
// through its folder is counted once, by construction.
func (s *Selection) Totals(ix *index) (files int, bytes int64, exact bool) {
	return s.countFrom(ix, "", s.marksBeneath(), s.marks[""])
}

// Paths returns the selection as the shortest list of repository paths: a
// folder when all of it is selected, otherwise its selected files and folders.
// Submodules are left out. The list is sorted.
func (s *Selection) Paths(ix *index) []string {
	below := s.marksBeneath()
	var out []string
	var walk func(p string, parentValue bool)
	walk = func(p string, parentValue bool) {
		value := parentValue
		if v, ok := s.marks[p]; ok {
			value = v
		}
		if p != "" {
			e, known := ix.byPath[p]
			if !known || e.Type == "commit" {
				return
			}
			if !e.IsDir() {
				if value {
					out = append(out, p)
				}
				return
			}
			if !below[p] {
				// A folder with nothing to download (only submodules) adds nothing.
				if value && (ix.files[p] > 0 || !ix.complete[p]) {
					out = append(out, p)
				}
				return
			}
		}
		for _, k := range ix.kids[p] {
			walk(k.Path, value)
		}
	}
	walk("", s.marks[""])
	sort.Strings(out)
	return out
}
