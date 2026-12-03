package tui

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// maxRecent is how many repositories are remembered.
const maxRecent = 20

// RecentStore remembers the repositories the user opened, most recent first.
type RecentStore interface {
	// List returns "owner/repo" names, most recent first.
	List() []string
	// Add records a repository as the most recently opened.
	Add(repo string) error
}

var repoNameRe = regexp.MustCompile(`^[^/\s]+/[^/\s]+$`)

// RecentFile is a RecentStore kept in a small JSON file.
type RecentFile struct {
	path string
	mu   sync.Mutex
}

// NewRecentFile returns a store backed by the file at path. The file and its
// directory are created on the first Add.
func NewRecentFile(path string) *RecentFile { return &RecentFile{path: path} }

// DefaultRecentPath returns where tweeze keeps its recent repositories:
// recent.json in $TWEEZE_CONFIG_DIR if set, otherwise tweeze/recent.json in
// the user's config directory (os.UserConfigDir).
func DefaultRecentPath() (string, error) {
	if dir := os.Getenv("TWEEZE_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, "recent.json"), nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "tweeze", "recent.json"), nil
}

type recentData struct {
	Repos []string `json:"repos"`
}

// List returns the stored repositories. A missing, unreadable or corrupt file
// is an empty list: a convenience feature must never get in the way.
func (r *RecentFile) List() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.load()
}

func (r *RecentFile) load() []string {
	b, err := os.ReadFile(r.path)
	if err != nil {
		return nil
	}
	var d recentData
	if json.Unmarshal(b, &d) != nil {
		return nil
	}
	out := make([]string, 0, len(d.Repos))
	seen := map[string]bool{}
	for _, name := range d.Repos {
		key := strings.ToLower(name)
		if !repoNameRe.MatchString(name) || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, name)
	}
	return out[:min(len(out), maxRecent)]
}

// Add puts repo at the front. A repository already in the list moves to the
// front instead of appearing twice (names compare case-insensitively, the
// latest spelling wins) and only the 20 most recent are kept. Names that are
// not "owner/repo" are ignored.
func (r *RecentFile) Add(repo string) error {
	if !repoNameRe.MatchString(repo) {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	list := []string{repo}
	for _, name := range r.load() {
		if !strings.EqualFold(name, repo) {
			list = append(list, name)
		}
	}
	list = list[:min(len(list), maxRecent)]

	data, err := json.MarshalIndent(recentData{Repos: list}, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(r.path, append(data, '\n'))
}

// writeFileAtomic writes via a temp file and rename so a crash never leaves a
// half-written file.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "recent-*.tmp")
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	ok = true
	return nil
}

var errNoStore = errors.New("no recent store")

// memoryRecent is an in-memory RecentStore (used when no file store exists).
type memoryRecent struct {
	mu   sync.Mutex
	list []string
}

func (m *memoryRecent) List() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.list...)
}

func (m *memoryRecent) Add(repo string) error {
	if !repoNameRe.MatchString(repo) {
		return errNoStore
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []string{repo}
	for _, n := range m.list {
		if !strings.EqualFold(n, repo) {
			out = append(out, n)
		}
	}
	m.list = out[:min(len(out), maxRecent)]
	return nil
}
