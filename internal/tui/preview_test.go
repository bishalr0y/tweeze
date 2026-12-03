package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/bishalr0y/tweeze/internal/github"
)

func blob(path string, size int64) github.Entry {
	return github.Entry{Path: path, Mode: "100644", Type: github.TypeBlob, SHA: "abc", Size: size}
}

func TestPlanPreviewDecidesWithoutFetching(t *testing.T) {
	tests := []struct {
		name string
		e    github.Entry
		act  previewAction
		note string
	}{
		{"a small Go file is fetched", blob("main.go", 500), actFetch, ""},
		{"a file at exactly 1 MB is fetched", blob("a.txt", 1<<20), actFetch, ""},
		{"one byte over 1 MB is a note", blob("a.txt", 1<<20+1), actNote, "large file · 1 MB"},
		{"3.2 MB", blob("data.json", 3355443), actNote, "large file · 3.2 MB"},
		{"a known binary extension", blob("logo.png", 15*1024), actNote, "binary · 15 KB"},
		{"extensions are case-insensitive", blob("PHOTO.JPG", 2048), actNote, "binary · 2 KB"},
		{"nested path", blob("assets/fonts/x.woff2", 300), actNote, "binary · 300 B"},
		{"binary wins over large", blob("movie.mp4", 50<<20), actNote, "binary · 50 MB"},
		{"svg is text", blob("logo.svg", 900), actFetch, ""},
		{"an empty file", blob("empty.txt", 0), actNote, "empty file"},
		{"a symlink", github.Entry{Path: "link", Mode: "120000", Type: github.TypeBlob, Size: 8}, actNote, "symlink"},
		{"a submodule", github.Entry{Path: "lib", Mode: "160000", Type: github.TypeCommit}, actNote, "submodule · not downloaded"},
		{"no extension", blob("Makefile", 120), actFetch, ""},
		{"dotfile", blob(".gitignore", 40), actFetch, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			act, note := planPreview(tt.e)
			if act != tt.act || note != tt.note {
				t.Errorf("planPreview = (%v, %q), want (%v, %q)", act, note, tt.act, tt.note)
			}
		})
	}
}

func TestHasNULSniffsTheFirst8KB(t *testing.T) {
	text := bytes.Repeat([]byte("hello world\n"), 1000)
	for name, tc := range map[string]struct {
		data []byte
		want bool
	}{
		"empty":                    {nil, false},
		"text":                     {text, false},
		"NUL at the very start":    {[]byte("\x00abc"), true},
		"NUL in the middle":        {[]byte("abc\x00def"), true},
		"NUL in the last sniffed":  {append(bytes.Repeat([]byte("a"), sniffBytes-1), 0), true},
		"NUL just after the sniff": {append(bytes.Repeat([]byte("a"), sniffBytes), 0), false},
		"UTF-8 text":               {[]byte("héllo wörld ✓ дом"), false},
		"a PNG header":             {[]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), true},
	} {
		if got := hasNUL(tc.data); got != tc.want {
			t.Errorf("%s: hasNUL = %v, want %v", name, got, tc.want)
		}
	}
}

func TestSanitizeMakesFileContentSafeToPrint(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"plain":             {"hello\nworld\n", "hello\nworld\n"},
		"unicode kept":      {"héllo ✓ дом 日本語", "héllo ✓ дом 日本語"},
		"escape sequences":  {"a\x1b[2Jb", "a␛[2Jb"},
		"OSC title":         {"\x1b]0;pwned\x07x", "␛]0;pwned␇x"},
		"CRLF":              {"a\r\nb\r\n", "a\nb\n"},
		"old mac line ends": {"a\rb", "a\nb"},
		"tabs":              {"\tx", "    x"},
		"other C0 controls": {"a\x00b\x07c\x08d", "a␀b␇c␈d"},
		"DEL":               {"a\x7fb", "a␡b"},
		"invalid UTF-8":     {"a\xffb\xc3", "a�b�"},
		"C1 controls":       {"a\u0085b\u009bc", "a·b·c"},
		"line separators":   {"a\u2028b\u2029c", "a·b·c"},
		"nothing but a NUL": {"\x00", "␀"},
		"empty":             {"", ""},
	} {
		if got := sanitize(tc.in); got != tc.want {
			t.Errorf("%s: sanitize(%q) = %q, want %q", name, tc.in, got, tc.want)
		}
	}
	// Whatever goes in, no raw control character comes out (newline aside).
	all := make([]byte, 0, 512)
	for i := 0; i < 256; i++ {
		all = append(all, byte(i))
	}
	for _, r := range sanitize(string(all)) {
		if r != '\n' && (r < 0x20 || (r >= 0x7f && r <= 0x9f)) {
			t.Errorf("control character %U survived", r)
		}
	}
}

func TestScrubEscapesKeepsOnlyColors(t *testing.T) {
	const sgr = "\x1b[38;5;197mred\x1b[0m"
	for name, tc := range map[string]struct{ in, want string }{
		"plain text unchanged":       {"hello", "hello"},
		"SGR kept":                   {sgr, sgr},
		"SGR with colons kept":       {"\x1b[38:2::1:2:3mx\x1b[m", "\x1b[38:2::1:2:3mx\x1b[m"},
		"OSC 8 hyperlink, BEL":       {"\x1b]8;;https://evil.example\x07link\x1b]8;;\x07", "link"},
		"OSC 8 hyperlink, ST":        {"\x1b]8;id=1;https://x\x1b\\link\x1b]8;;\x1b\\", "link"},
		"window title":               {"\x1b]0;pwned\x07hi", "hi"},
		"clear screen":               {"a\x1b[2Jb", "ab"},
		"cursor movement":            {"a\x1b[10;20Hb\x1b[3Ac\x1b[sd\x1b[ue", "abcde"[:0] + "abcde"},
		"DCS":                        {"a\x1bPq#0;2;0;0;0\x1b\\b", "ab"},
		"APC":                        {"a\x1b_Gf=100;AAAA\x1b\\b", "ab"},
		"two-byte escape":            {"a\x1bcb", "ab"},
		"lone trailing ESC":          {"abc\x1b", "abc"},
		"unterminated OSC":           {"abc\x1b]0;title", "abc"},
		"unterminated CSI":           {"abc\x1b[12", "abc"},
		"SGR kept next to a bad one": {"\x1b[1mbold\x1b[2J\x1b[0m", "\x1b[1mbold\x1b[0m"},
	} {
		if got := scrubEscapes(tc.in); got != tc.want {
			t.Errorf("%s: scrubEscapes(%q) = %q, want %q", name, tc.in, got, tc.want)
		}
		if again := scrubEscapes(scrubEscapes(tc.in)); again != scrubEscapes(tc.in) {
			t.Errorf("%s: not idempotent", name)
		}
	}
}

// onlyColors reports whether every escape sequence in s is an SGR sequence.
func onlyColors(s string) bool { return scrubEscapes(s) == s }

func TestRenderMarkdown(t *testing.T) {
	md := "# Demo project\n\nA **bold** claim with a [link](https://example.com/x) and `code`.\n\n- one\n- two\n\n> a quote that is long enough that it has to wrap in a narrow pane\n"

	t.Run("plain", func(t *testing.T) {
		lines, lang := renderPreview("README.md", []byte(md), 40, false)
		out := strings.Join(lines, "\n")
		if lang != "markdown" {
			t.Errorf("lang = %q", lang)
		}
		if strings.Contains(out, "\x1b") {
			t.Errorf("no-color output must contain no escape codes at all:\n%q", out)
		}
		for _, want := range []string{"Demo project", "bold", "link", "https://example.com/x", "one", "two", "quote"} {
			if !strings.Contains(out, want) {
				t.Errorf("missing %q in:\n%s", want, out)
			}
		}
		for _, l := range lines {
			if w := ansi.StringWidth(l); w > 40 {
				t.Errorf("line is %d wide, wrap width is 40: %q", w, l)
			}
		}
	})
	t.Run("color", func(t *testing.T) {
		lines, _ := renderPreview("README.md", []byte(md), 40, true)
		out := strings.Join(lines, "\n")
		if !strings.Contains(out, "\x1b[") || !onlyColors(out) {
			t.Errorf("expected colors only:\n%q", out)
		}
		if strings.Contains(out, "\x1b]") {
			t.Error("hyperlink sequences must be removed")
		}
		if got := ansi.Strip(out); !strings.Contains(got, "Demo project") || !strings.Contains(got, "https://example.com/x") {
			t.Errorf("text lost:\n%s", got)
		}
	})
	t.Run("wraps to the pane width", func(t *testing.T) {
		narrow, _ := renderPreview("a.md", []byte(md), 24, false)
		wide, _ := renderPreview("a.md", []byte(md), 80, false)
		if len(narrow) <= len(wide) {
			t.Errorf("a narrower pane needs more lines (%d vs %d)", len(narrow), len(wide))
		}
	})
	t.Run(".markdown too, and case-insensitive", func(t *testing.T) {
		for _, n := range []string{"notes.markdown", "README.MD", "docs/guide.Md"} {
			if _, lang := renderPreview(n, []byte("# Hi\n"), 40, false); lang != "markdown" {
				t.Errorf("%s: lang %q", n, lang)
			}
		}
	})
	t.Run("a huge Markdown file is shown as source", func(t *testing.T) {
		big := []byte("# Title\n" + strings.Repeat("some words here\n", maxMarkdownBytes/10))
		lines, _ := renderPreview("BIG.md", big, 40, false)
		if len(lines) == 0 || lines[0] != "# Title" {
			t.Errorf("expected the raw source, got %q...", lines[:min(len(lines), 2)])
		}
	})
}

func TestRenderCode(t *testing.T) {
	src := "package main\n\n// Hi prints.\nfunc Hi() {\n\tprintln(\"hi\")\n}\n"
	want := strings.Split(strings.TrimRight(strings.ReplaceAll(src, "\t", "    "), "\n"), "\n")

	t.Run("plain", func(t *testing.T) {
		lines, lang := renderPreview("pkg/main.go", []byte(src), 60, false)
		if lang != "go" || strings.Join(lines, "\n") != strings.Join(want, "\n") {
			t.Errorf("lang %q, lines %q", lang, lines)
		}
	})
	t.Run("color keeps the text exactly", func(t *testing.T) {
		lines, lang := renderPreview("main.go", []byte(src), 60, true)
		if lang != "go" {
			t.Errorf("lang = %q", lang)
		}
		joined := strings.Join(lines, "\n")
		if !strings.Contains(joined, "\x1b[38;5;") || !onlyColors(joined) {
			t.Errorf("expected 256-color codes only: %q", joined)
		}
		var stripped []string
		for _, l := range lines {
			stripped = append(stripped, ansi.Strip(l))
		}
		if strings.Join(stripped, "\n") != strings.Join(want, "\n") {
			t.Errorf("highlighting changed the text:\n%q\nwant\n%q", stripped, want)
		}
	})
	t.Run("a multi-line comment is colored on every line", func(t *testing.T) {
		lines, _ := renderPreview("a.go", []byte("package a\n/* one\n   two\n   three */\n"), 60, true)
		for _, l := range lines[1:4] {
			if !strings.Contains(l, "\x1b[") || !strings.HasSuffix(l, "\x1b[0m") {
				t.Errorf("each line carries its own color and reset: %q", l)
			}
		}
	})
	t.Run("the lexer is found by file name", func(t *testing.T) {
		for name, want := range map[string]string{
			"x.py": "python", "x.js": "javascript", "x.rs": "rust", "Makefile": "makefile", "x.yaml": "yaml",
			"x.json": "json", "x.toml": "toml", "Dockerfile": "docker", "x.sh": "bash",
		} {
			if _, lang := renderPreview(name, []byte("x"), 60, false); !strings.Contains(lang, want) {
				t.Errorf("%s: lang %q, want %q", name, lang, want)
			}
		}
	})
	t.Run("then by looking at the content", func(t *testing.T) {
		_, lang := renderPreview("script", []byte("#!/bin/sh\necho hi\n"), 60, false)
		if lang != "bash" {
			t.Errorf("lang = %q", lang)
		}
	})
	t.Run("plain text has no language", func(t *testing.T) {
		lines, lang := renderPreview("notes.txt", []byte("just\nwords\n"), 60, true)
		if lang != "" || strings.Join(lines, "|") != "just|words" || strings.Contains(strings.Join(lines, ""), "\x1b") {
			t.Errorf("lang %q lines %q", lang, lines)
		}
	})
	t.Run("blank lines at both ends are trimmed", func(t *testing.T) {
		lines, _ := renderPreview("a.txt", []byte("\n\nbody\n\n\n"), 60, false)
		if strings.Join(lines, "|") != "body" {
			t.Errorf("lines = %q", lines)
		}
	})
}

// TestRenderedPreviewNeverCarriesTerminalControlCodes is the security check: a
// hostile file must not be able to drive the user's terminal.
func TestRenderedPreviewNeverCarriesTerminalControlCodes(t *testing.T) {
	hostile := "start\n" +
		"\x1b]0;PWNED title\x07" +
		"\x1b[2J\x1b[H\x1b[31mred?\x1b[0m\n" +
		"\x1b]8;;https://evil.example\x07click\x1b]8;;\x07\n" +
		"\x1bPq sixel\x1b\\\n" +
		"[link](https://x.example/\x1b]0;t\x07) \x1b[6n \x1b[?1049h end\n"
	for _, name := range []string{"a.go", "a.md", "a.txt", "README.markdown", "script"} {
		for _, color := range []bool{false, true} {
			lines, _ := renderPreview(name, []byte(hostile), 60, color)
			out := strings.Join(lines, "\n")
			if !onlyColors(out) {
				t.Errorf("%s color=%v: output has escape sequences other than colors:\n%q", name, color, out)
			}
			if !color && strings.Contains(out, "\x1b") {
				t.Errorf("%s: no-color output must have no escapes at all: %q", name, out)
			}
			if !strings.Contains(ansi.Strip(out), "start") || !strings.Contains(ansi.Strip(out), "end") {
				t.Errorf("%s color=%v: the text itself must still be shown:\n%s", name, color, out)
			}
		}
	}
	// The escapes are shown as visible symbols, so the reader can see what is there.
	lines, _ := renderPreview("a.txt", []byte(hostile), 80, false)
	if !strings.Contains(strings.Join(lines, "\n"), "␛]0;PWNED title") {
		t.Errorf("expected visible control pictures:\n%q", lines)
	}
}

func TestBlobCache(t *testing.T) {
	d := func(n int) []byte { return bytes.Repeat([]byte("x"), n) }

	t.Run("get, put and recency", func(t *testing.T) {
		c := newBlobCache(3, 1000)
		if _, ok := c.get("a"); ok {
			t.Error("empty cache")
		}
		c.put("a", d(1))
		c.put("b", d(2))
		c.put("c", d(3))
		if got, ok := c.get("b"); !ok || len(got) != 2 {
			t.Errorf("b = %v %v", got, ok)
		}
		c.put("d", d(4)) // evicts the least recently used: a (b was just used)
		for sha, want := range map[string]bool{"a": false, "b": true, "c": true, "d": true} {
			if _, ok := c.get(sha); ok != want {
				t.Errorf("%s present = %v, want %v", sha, ok, want)
			}
		}
		if c.len() != 3 {
			t.Errorf("len = %d", c.len())
		}
	})
	t.Run("bounded by total size too", func(t *testing.T) {
		c := newBlobCache(100, 10)
		c.put("a", d(4))
		c.put("b", d(4))
		c.put("c", d(4)) // 12 > 10: a goes
		if _, ok := c.get("a"); ok || c.bytes != 8 || c.len() != 2 {
			t.Errorf("a present %v, bytes %d, len %d", ok, c.bytes, c.len())
		}
	})
	t.Run("an entry bigger than the whole budget is not stored", func(t *testing.T) {
		c := newBlobCache(10, 5)
		c.put("big", d(6))
		if _, ok := c.get("big"); ok || c.len() != 0 || c.bytes != 0 {
			t.Error("oversized entry stored")
		}
	})
	t.Run("putting the same sha twice does not double count", func(t *testing.T) {
		c := newBlobCache(10, 100)
		c.put("a", d(10))
		c.put("a", d(10))
		if c.len() != 1 || c.bytes != 10 {
			t.Errorf("len %d bytes %d", c.len(), c.bytes)
		}
	})
	t.Run("the real limits", func(t *testing.T) {
		c := newBlobCache(cacheEntries, cacheBytes)
		for i := 0; i < cacheEntries+30; i++ {
			c.put(fmt.Sprint(i), d(10))
		}
		if c.len() != cacheEntries {
			t.Errorf("len = %d, want %d", c.len(), cacheEntries)
		}
	})
}

func TestListingForCapsHugeFolders(t *testing.T) {
	ix := &index{kids: map[string][]github.Entry{}}
	for i := 0; i < maxListing+25; i++ {
		ix.kids["d"] = append(ix.kids["d"], blob(fmt.Sprintf("d/f%04d", i), int64(i)))
	}
	items, more := listingFor(ix, "d", func(e github.Entry) string { return "info" })
	if len(items) != maxListing || more != 25 || items[0].name != "f0000" || items[0].info != "info" {
		t.Errorf("%d items, %d more, first %+v", len(items), more, items[0])
	}
	if fmtMore(25) != "… and 25 more" {
		t.Error(fmtMore(25))
	}
	if items, more := listingFor(ix, "nope", nil); len(items) != 0 || more != 0 {
		t.Error("an unknown folder lists nothing")
	}
}

// --- fetching ---------------------------------------------------------------

type fakeContent struct {
	Backend
	body io.Reader
	err  error
	read *int // counts bytes read
}

func (f fakeContent) FileContent(context.Context, string, string, string, string) (io.ReadCloser, error) {
	if f.err != nil {
		return nil, f.err
	}
	return io.NopCloser(&countingReader{r: f.body, n: f.read}), nil
}

type countingReader struct {
	r io.Reader
	n *int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if c.n != nil {
		*c.n += n
	}
	return n, err
}

func fetchHead(t *testing.T, f fakeContent) previewFetchedMsg {
	t.Helper()
	msg := fetchPreviewCmd(context.Background(), f, github.Resolved{Owner: "o", Repo: "r", Commit: "c"}, blob("f.txt", 10), "k")()
	m, ok := msg.(previewFetchedMsg)
	if !ok || m.key != "k" {
		t.Fatalf("msg = %#v", msg)
	}
	return m
}

func TestFetchPreviewReadsOnlyTheHeadOfABinaryFile(t *testing.T) {
	var read int
	// A 50 MB "file" that starts with a NUL byte.
	body := io.MultiReader(strings.NewReader("\x00header"), io.LimitReader(zeros{}, 50<<20))
	m := fetchHead(t, fakeContent{body: body, read: &read})
	if !m.binary || m.data != nil || m.err != nil {
		t.Errorf("msg = %+v", m)
	}
	if read > sniffBytes {
		t.Errorf("read %d bytes of a binary file; the sniff is %d", read, sniffBytes)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'z'
	}
	return len(p), nil
}

func TestFetchPreviewTextAndLimits(t *testing.T) {
	t.Run("a small text file", func(t *testing.T) {
		m := fetchHead(t, fakeContent{body: strings.NewReader("hello\n")})
		if string(m.data) != "hello\n" || m.binary || m.large || m.sha != "abc" {
			t.Errorf("msg = %+v", m)
		}
	})
	t.Run("a file bigger than the sniff", func(t *testing.T) {
		text := strings.Repeat("0123456789\n", 5000) // 55 KB
		m := fetchHead(t, fakeContent{body: strings.NewReader(text)})
		if string(m.data) != text {
			t.Errorf("got %d bytes, want %d", len(m.data), len(text))
		}
	})
	t.Run("NUL after the sniffed head is not binary", func(t *testing.T) {
		text := strings.Repeat("a", sniffBytes+10) + "\x00tail"
		m := fetchHead(t, fakeContent{body: strings.NewReader(text)})
		if m.binary || len(m.data) != len(text) {
			t.Errorf("binary=%v len=%d", m.binary, len(m.data))
		}
	})
	t.Run("a file that is bigger than the tree said stops at 1 MB", func(t *testing.T) {
		var read int
		m := fetchHead(t, fakeContent{body: io.LimitReader(zeros{}, 40<<20), read: &read})
		if !m.large || m.data != nil {
			t.Errorf("msg = %+v", m)
		}
		if read > maxPreviewBytes+1 {
			t.Errorf("read %d bytes", read)
		}
	})
	t.Run("exactly 1 MB is fine", func(t *testing.T) {
		m := fetchHead(t, fakeContent{body: io.LimitReader(zeros{}, maxPreviewBytes)})
		if m.large || len(m.data) != maxPreviewBytes {
			t.Errorf("large=%v len=%d", m.large, len(m.data))
		}
	})
	t.Run("errors", func(t *testing.T) {
		boom := errors.New("boom")
		if m := fetchHead(t, fakeContent{err: boom}); !errors.Is(m.err, boom) {
			t.Errorf("open error: %+v", m)
		}
		if m := fetchHead(t, fakeContent{body: io.MultiReader(strings.NewReader(strings.Repeat("a", 9000)), errReaderT{boom})}); !errors.Is(m.err, boom) {
			t.Errorf("mid-stream error: %+v", m)
		}
		if m := fetchHead(t, fakeContent{body: errReaderT{boom}}); !errors.Is(m.err, boom) {
			t.Errorf("error in the head: %+v", m)
		}
	})
}

type errReaderT struct{ err error }

func (e errReaderT) Read([]byte) (int, error) { return 0, e.err }
