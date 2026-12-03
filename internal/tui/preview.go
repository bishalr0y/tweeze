package tui

import (
	"bytes"
	"container/list"
	"context"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/glamour/v2"
	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/formatters"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
	"github.com/charmbracelet/x/ansi"

	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/humanize"
)

const (
	// maxPreviewBytes is the largest file the preview downloads.
	maxPreviewBytes = 1 << 20
	// sniffBytes is how much of a file decides whether it is binary.
	sniffBytes = 8 << 10
	// maxMarkdownBytes is the largest file rendered as Markdown; bigger ones
	// are shown as source, since rendering is the slow part.
	maxMarkdownBytes = 200 << 10
	// maxListing caps a folder listing in the preview.
	maxListing = 1000

	cacheEntries = 50
	cacheBytes   = 16 << 20
)

// previewDebounce is how long the cursor must rest on a file before it is
// fetched, so scrolling quickly through a list does not fire a request per row.
var previewDebounce = 150 * time.Millisecond

// previewSpinner is the loading indicator.
var previewSpinner = spinner.Dot

// --- decisions -------------------------------------------------------------

// binaryExts are file types that are never shown as text. SVG is not here: it
// is XML.
var binaryExts = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".bmp": true, ".ico": true, ".icns": true,
	".webp": true, ".avif": true, ".tif": true, ".tiff": true, ".psd": true, ".heic": true,
	".mp3": true, ".mp4": true, ".m4a": true, ".mov": true, ".avi": true, ".mkv": true, ".webm": true,
	".wav": true, ".flac": true, ".ogg": true,
	".zip": true, ".gz": true, ".tgz": true, ".bz2": true, ".xz": true, ".7z": true, ".rar": true, ".zst": true,
	".tar": true, ".jar": true, ".war": true, ".apk": true,
	".class": true, ".so": true, ".dll": true, ".dylib": true, ".exe": true, ".o": true, ".a": true, ".bin": true,
	".pdf": true, ".woff": true, ".woff2": true, ".ttf": true, ".otf": true, ".eot": true,
	".wasm": true, ".sqlite": true, ".db": true, ".pyc": true, ".node": true,
}

// isBinaryName reports whether a file name has a known binary extension.
func isBinaryName(name string) bool {
	return binaryExts[strings.ToLower(path.Ext(name))]
}

// hasNUL reports whether the first 8 KB contain a NUL byte, git's test for
// binary data.
func hasNUL(b []byte) bool {
	return bytes.IndexByte(b[:min(len(b), sniffBytes)], 0) >= 0
}

type previewAction int

const (
	// actFetch: the content is needed to show the preview.
	actFetch previewAction = iota
	// actNote: a one-line note is shown instead, and nothing is fetched.
	actNote
)

// planPreview decides, from the tree entry alone, whether a file's content is
// fetched or replaced by a note. Nothing is downloaded for a note.
func planPreview(e github.Entry) (previewAction, string) {
	switch {
	case e.Type == github.TypeCommit:
		return actNote, "submodule · not downloaded"
	case e.IsSymlink():
		return actNote, "symlink"
	case e.Size == 0:
		return actNote, "empty file"
	case isBinaryName(e.Path):
		return actNote, "binary · " + humanize.Size(e.Size)
	case e.Size > maxPreviewBytes:
		return actNote, "large file · " + humanize.Size(e.Size)
	}
	return actFetch, ""
}

// --- safe text -------------------------------------------------------------

// sanitize makes file content safe to print in a terminal. A repository file is
// untrusted: raw escape sequences could move the cursor, rewrite the screen or
// set the window title. Control characters are replaced by their visible
// symbols (ESC becomes ␛), tabs by spaces, line endings are normalised and
// invalid UTF-8 becomes �.
func sanitize(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n':
			b.WriteRune(r)
		case r == '\t':
			b.WriteString("    ")
		case r < 0x20:
			b.WriteRune(0x2400 + r) // the "control picture" for it, e.g. ␛
		case r == 0x7f:
			b.WriteRune(0x2421)
		case r >= 0x80 && r <= 0x9f, r == 0x2028, r == 0x2029:
			b.WriteRune('·')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// --- rendering -------------------------------------------------------------

func isMarkdownName(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".markdown":
		return true
	}
	return false
}

// scrubEscapes removes every terminal escape sequence except SGR (colors and
// text styles, ESC [ ... m) from rendered output. Libraries that render
// Markdown can emit hyperlinks and other sequences carrying text from the file;
// none of that may reach the terminal.
func scrubEscapes(s string) string {
	if strings.IndexByte(s, 0x1b) < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] != 0x1b {
			b.WriteByte(s[i])
			i++
			continue
		}
		if i+1 >= len(s) {
			break // a lone trailing ESC
		}
		switch c := s[i+1]; {
		case c == '[': // CSI: keep only SGR
			j := i + 2
			for j < len(s) && s[j] >= 0x30 && s[j] <= 0x3f {
				j++
			}
			for j < len(s) && s[j] >= 0x20 && s[j] <= 0x2f {
				j++
			}
			if j < len(s) && s[j] >= 0x40 && s[j] <= 0x7e {
				if s[j] == 'm' {
					b.WriteString(s[i : j+1])
				}
				j++
			}
			i = j
		case strings.IndexByte("]P^_X", c) >= 0: // OSC, DCS, PM, APC, SOS: up to BEL or ST
			j := i + 2
			for j < len(s) {
				if s[j] == 0x07 {
					j++
					break
				}
				if s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\' {
					j += 2
					break
				}
				j++
			}
			i = j
		default: // any other two-byte escape
			i += 2
		}
	}
	return b.String()
}

// renderPreview turns file content into display lines (not yet cut to the pane
// width, except that Markdown is wrapped to it) and names the language.
// Markdown is rendered with Glamour, other text is highlighted with Chroma,
// and with color off both come out as plain text.
func renderPreview(name string, data []byte, width int, color bool) (lines []string, lang string) {
	text := sanitize(string(data))
	if isMarkdownName(name) && len(data) <= maxMarkdownBytes {
		if out, ok := renderMarkdown(text, width, color); ok {
			return out, "markdown"
		}
	}
	return highlight(path.Base(name), text, color)
}

func renderMarkdown(text string, width int, color bool) ([]string, bool) {
	style := "dark"
	if !color {
		style = "notty"
	}
	r, err := glamour.NewTermRenderer(glamour.WithStandardStyle(style), glamour.WithWordWrap(max(width, 20)))
	if err != nil {
		return nil, false
	}
	out, err := r.Render(text)
	if err != nil {
		return nil, false
	}
	return splitLines(scrubEscapes(out)), true
}

// highlight colors source text by the language of its file name, falling back
// to guessing from the content.
func highlight(name, text string, color bool) ([]string, string) {
	lexer := lexers.Match(name)
	if lexer == nil {
		lexer = lexers.Analyse(text)
	}
	lang := ""
	if lexer != nil {
		lang = strings.ToLower(lexer.Config().Name)
		if lang == "plaintext" { // nothing to highlight
			lexer, lang = nil, ""
		}
	}
	if lexer == nil || !color {
		return splitLines(text), lang
	}
	it, err := chroma.Coalesce(lexer).Tokenise(nil, text)
	if err != nil {
		return splitLines(text), lang
	}
	var buf bytes.Buffer
	if err := formatters.TTY256.Format(&buf, styles.Get("monokai"), it); err != nil {
		return splitLines(text), lang
	}
	return splitLines(scrubEscapes(buf.String())), lang
}

// splitLines splits on newlines and trims blank lines from both ends.
func splitLines(s string) []string {
	lines := strings.Split(s, "\n")
	for len(lines) > 0 && strings.TrimSpace(ansi.Strip(lines[len(lines)-1])) == "" {
		lines = lines[:len(lines)-1]
	}
	for len(lines) > 0 && strings.TrimSpace(ansi.Strip(lines[0])) == "" {
		lines = lines[1:]
	}
	return lines
}

// --- cache -----------------------------------------------------------------

// blobCache is a least-recently-used cache of file contents by git blob SHA,
// bounded by entry count and by total size. Identical content is identical
// everywhere, so a SHA never needs invalidating. Not safe for concurrent use:
// it is only touched from Update.
type blobCache struct {
	maxEntries, maxBytes int
	bytes                int
	order                *list.List // front = most recently used
	items                map[string]*list.Element
}

type cacheItem struct {
	sha  string
	data []byte
}

func newBlobCache(maxEntries, maxBytes int) *blobCache {
	return &blobCache{maxEntries: maxEntries, maxBytes: maxBytes, order: list.New(), items: map[string]*list.Element{}}
}

func (c *blobCache) get(sha string) ([]byte, bool) {
	el, ok := c.items[sha]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(el)
	return el.Value.(*cacheItem).data, true
}

func (c *blobCache) put(sha string, data []byte) {
	if len(data) > c.maxBytes {
		return
	}
	if el, ok := c.items[sha]; ok {
		c.order.MoveToFront(el)
		return
	}
	c.items[sha] = c.order.PushFront(&cacheItem{sha: sha, data: data})
	c.bytes += len(data)
	for c.order.Len() > c.maxEntries || c.bytes > c.maxBytes {
		last := c.order.Back()
		it := last.Value.(*cacheItem)
		c.order.Remove(last)
		delete(c.items, it.sha)
		c.bytes -= len(it.data)
	}
}

func (c *blobCache) len() int { return c.order.Len() }

// --- the model -------------------------------------------------------------

type previewState int

const (
	pvIdle    previewState = iota // nothing under the cursor
	pvWaiting                     // the cursor just landed on a file: debouncing
	pvLoading                     // fetching or rendering
	pvReady                       // lines are shown
	pvNote                        // a one-line note is shown
	pvList                        // a folder listing is shown
	pvError                       // the fetch failed
)

type listItem struct{ name, info string }

// previewModel is the content shown in the browser's right pane.
type previewModel struct {
	state previewState
	// key identifies what the pane shows or is preparing; messages carrying
	// another key are stale and ignored.
	key  string
	seq  int // changes with every new target; identifies the debounce
	file github.Entry

	raw     []byte // content of the current file, kept to re-render on resize
	lines   []string
	lang    string
	wraps   bool // lines depend on the pane width (Markdown)
	renderW int  // the width lines were rendered for
	note    string
	err     string
	listing []listItem
	more    int // folder entries not listed
	scroll  int
	focused bool
	spinner spinner.Model
	cancel  context.CancelFunc
	cache   *blobCache
}

func newPreview(theme Theme) previewModel {
	return previewModel{
		cache:   newBlobCache(cacheEntries, cacheBytes),
		spinner: spinner.New(spinner.WithSpinner(previewSpinner), spinner.WithStyle(theme.Accent)),
	}
}

// reset points the preview at a new target.
func (p *previewModel) reset(key string) {
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	p.key = key
	p.seq++
	p.state = pvIdle
	p.file = github.Entry{}
	p.raw, p.lines, p.lang, p.note, p.err = nil, nil, "", "", ""
	p.listing, p.more, p.scroll, p.wraps, p.renderW = nil, 0, 0, false, 0
}

func (p *previewModel) maxScroll(rows int) int {
	n := len(p.lines)
	if p.state == pvList {
		n = len(p.listing)
	}
	return max(n-rows, 0)
}

func (p *previewModel) scrollBy(delta, rows int) {
	p.scroll = max(min(p.scroll+delta, p.maxScroll(rows)), 0)
}

// --- commands and messages --------------------------------------------------

// previewDebounceMsg fires when the cursor has rested on a file.
type previewDebounceMsg struct {
	seq int
	key string
}

// previewFetchedMsg is the result of fetching a file for the preview.
type previewFetchedMsg struct {
	key    string
	sha    string
	data   []byte
	binary bool // a NUL byte in the first 8 KB
	large  bool // bigger than the tree said
	err    error
}

// previewRenderedMsg carries a file rendered for a given width.
type previewRenderedMsg struct {
	key   string
	width int
	lines []string
	lang  string
}

func debounceCmd(seq int, key string) tea.Cmd {
	return tea.Tick(previewDebounce, func(time.Time) tea.Msg { return previewDebounceMsg{seq: seq, key: key} })
}

// fetchPreviewCmd downloads a file for the preview. It reads the first 8 KB,
// and stops there if they say "binary"; otherwise it reads on, up to 1 MB.
func fetchPreviewCmd(ctx context.Context, b Backend, res github.Resolved, e github.Entry, key string) tea.Cmd {
	return func() tea.Msg {
		rc, err := b.FileContent(ctx, res.Owner, res.Repo, res.Commit, e.Path)
		if err != nil {
			return previewFetchedMsg{key: key, err: err}
		}
		defer func() { _ = rc.Close() }()
		head := make([]byte, sniffBytes)
		n, err := io.ReadFull(rc, head)
		head = head[:n]
		switch {
		case err != nil && err != io.EOF && err != io.ErrUnexpectedEOF:
			return previewFetchedMsg{key: key, err: err}
		case hasNUL(head):
			return previewFetchedMsg{key: key, sha: e.SHA, binary: true}
		case err != nil: // the whole file was within the first 8 KB
			return previewFetchedMsg{key: key, sha: e.SHA, data: head}
		}
		rest, err := io.ReadAll(io.LimitReader(rc, int64(maxPreviewBytes+1-n)))
		if err != nil {
			return previewFetchedMsg{key: key, err: err}
		}
		data := append(head, rest...)
		if len(data) > maxPreviewBytes {
			return previewFetchedMsg{key: key, sha: e.SHA, large: true}
		}
		return previewFetchedMsg{key: key, sha: e.SHA, data: data}
	}
}

func renderCmd(key, name string, data []byte, width int, color bool) tea.Cmd {
	return func() tea.Msg {
		lines, lang := renderPreview(name, data, width, color)
		return previewRenderedMsg{key: key, width: width, lines: lines, lang: lang}
	}
}

// listingFor builds the folder listing shown in the preview from the tree.
func listingFor(ix *index, dir string, info func(github.Entry) string) (items []listItem, more int) {
	kids := ix.kids[dir]
	for i, k := range kids {
		if i == maxListing {
			return items, len(kids) - maxListing
		}
		items = append(items, listItem{name: baseLabel(k), info: info(k)})
	}
	return items, 0
}

func fmtMore(n int) string { return fmt.Sprintf("… and %d more", n) }
