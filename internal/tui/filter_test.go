package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func paths(ms []match) string {
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = m.path
	}
	return strings.Join(out, ",")
}

func TestFilterEmptyQueryMatchesEverythingInPathOrder(t *testing.T) {
	in := []string{"a", "b/c", "d.md"}
	for _, q := range []string{"", "   ", "\t"} {
		got, total := filterPaths(in, q, 100)
		if paths(got) != "a,b/c,d.md" || total != 3 {
			t.Errorf("query %q: %s (%d)", q, paths(got), total)
		}
		for _, m := range got {
			if len(m.idx) != 0 {
				t.Error("nothing to highlight for an empty query")
			}
		}
	}
	if got, total := filterPaths(nil, "", 10); len(got) != 0 || total != 0 {
		t.Errorf("no paths: %v %d", got, total)
	}
}

func TestFilterIsCappedButReportsTheTotal(t *testing.T) {
	var in []string
	for i := 0; i < 50; i++ {
		in = append(in, fmt.Sprintf("dir/file%02d.txt", i))
	}
	got, total := filterPaths(in, "", 10)
	if len(got) != 10 || total != 50 {
		t.Errorf("empty query: %d results of %d", len(got), total)
	}
	got, total = filterPaths(in, "file", 10)
	if len(got) != 10 || total != 50 {
		t.Errorf("query: %d results of %d", len(got), total)
	}
}

func TestFilterMatchesSubsequencesAnywhereInThePath(t *testing.T) {
	in := []string{"README.md", "src/main.go", "src/util/strings.go", "docs/guide.md", "go.mod"}
	for q, want := range map[string]string{
		"main":       "src/main.go",
		"smg":        "src/main.go",         // s...m...g across directories
		"srcutil":    "src/util/strings.go", // spans a directory separator
		"guide.md":   "docs/guide.md",
		"readme":     "README.md", // case-insensitive
		"README":     "README.md",
		"zzz":        "",
		"mod":        "go.mod",
		"docs/guide": "docs/guide.md",
	} {
		got, _ := filterPaths(in, q, 10)
		if want == "" {
			if len(got) != 0 {
				t.Errorf("%q: %s, want no matches", q, paths(got))
			}
			continue
		}
		if len(got) == 0 || got[0].path != want {
			t.Errorf("%q: %s, want %s first", q, paths(got), want)
		}
	}
}

func TestFilterRanking(t *testing.T) {
	t.Run("a file-name match beats a match spread over directories", func(t *testing.T) {
		in := []string{"readers/extra/mod.go", "docs/notes/readme-draft.txt", "README.md", "src/r/e/a/d/m/e.txt"}
		got, _ := filterPaths(in, "readme", 10)
		if got[0].path != "README.md" {
			t.Errorf("order = %s", paths(got))
		}
	})
	t.Run("consecutive characters beat scattered ones", func(t *testing.T) {
		in := []string{"a/b/c/d/store.go", "src/storage/x.go", "stuff/other/rare.go"}
		got, _ := filterPaths(in, "store", 10)
		if got[0].path != "a/b/c/d/store.go" && got[0].path != "src/storage/x.go" {
			t.Errorf("order = %s", paths(got))
		}
		for _, m := range got {
			if m.path == "stuff/other/rare.go" && got[0].path == m.path {
				t.Errorf("scattered match ranked first: %s", paths(got))
			}
		}
	})
	t.Run("among equal matches the shorter path wins", func(t *testing.T) {
		in := []string{"packages/deep/inside/config.json", "config.json", "app/config.json"}
		got, _ := filterPaths(in, "config.json", 10)
		if paths(got) != "config.json,app/config.json,packages/deep/inside/config.json" {
			t.Errorf("order = %s", paths(got))
		}
	})
	t.Run("ties are broken alphabetically, so results are stable", func(t *testing.T) {
		in := []string{"b/x.go", "a/x.go", "c/x.go"}
		a, _ := filterPaths(in, "x.go", 10)
		b, _ := filterPaths([]string{"c/x.go", "a/x.go", "b/x.go"}, "x.go", 10)
		if paths(a) != "a/x.go,b/x.go,c/x.go" || paths(a) != paths(b) {
			t.Errorf("%s vs %s", paths(a), paths(b))
		}
	})
	t.Run("the file name wins over letters borrowed from a folder name", func(t *testing.T) {
		in := []string{"examples/with-tailwindcss/tsconfig.json", "examples/with-tailwindcss/tailwind.config.ts"}
		got, _ := filterPaths(in, "tailwindconfig", 10)
		if len(got) != 2 || got[0].path != "examples/with-tailwindcss/tailwind.config.ts" {
			t.Fatalf("order = %s", paths(got))
		}
		// Highlighting shows the file name's letters, not the folder's.
		if fmt.Sprint(got[0].idx[0]) != "26" {
			t.Errorf("idx = %v: the first highlight should be the t of tailwind.config.ts (position 26)", got[0].idx)
		}
	})
	t.Run("a directory name can match too", func(t *testing.T) {
		in := []string{"examples", "examples/with-tailwindcss", "examples/with-tailwindcss/app/page.tsx", "other"}
		got, _ := filterPaths(in, "tailwind", 10)
		if len(got) != 2 || got[0].path != "examples/with-tailwindcss" {
			t.Errorf("order = %s", paths(got))
		}
	})
}

func TestFilterReportsMatchedPositionsForHighlighting(t *testing.T) {
	got, _ := filterPaths([]string{"src/main.go"}, "smg", 10)
	if len(got) != 1 || fmt.Sprint(got[0].idx) != "[0 4 9]" {
		t.Errorf("idx = %v", got[0].idx)
	}
	// Positions are rune positions, so non-ASCII paths line up.
	got, _ = filterPaths([]string{"дом/файл.txt"}, "ф", 10)
	if len(got) != 1 || fmt.Sprint(got[0].idx) != "[4]" {
		t.Errorf("idx = %v", got[0].idx)
	}
	// A file-name match gets the same boost with multi-byte directories.
	in := []string{"дом/много/readme.md", "README.md"}
	if got, _ := filterPaths(in, "readme", 10); got[0].path != "README.md" {
		t.Errorf("order = %s", paths(got))
	}
}

func TestFilterIsFastOnALargeRepository(t *testing.T) {
	var in []string
	for i := 0; i < 30_000; i++ { // a big repository (next.js has about this many files)
		in = append(in, fmt.Sprintf("packages/pkg-%d/src/components/widget%d/index_%d.tsx", i%500, i%97, i))
	}
	start := time.Now()
	for _, q := range []string{"w", "tsx", "pkg12comp", "components/widget5/index"} {
		filterPaths(in, q, maxResults)
	}
	per := time.Since(start) / 4
	t.Logf("30,000 paths: %v per query", per)
	if per > 500*time.Millisecond { // ~15 ms normally, ~10x that under -race; the bound only catches an accidental O(n²)
		t.Errorf("%v per query is too slow to feel instant", per)
	}
}
