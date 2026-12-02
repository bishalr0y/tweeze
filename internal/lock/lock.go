// Package lock reads and writes tweeze.lock and computes the tracking status
// of tracked entries.
//
// A lockfile records, for every tracked download, where it came from (repo,
// path, ref, resolved commit), where it went (dest) and the git blob SHA of
// every file as of that commit. Because blob SHAs are what git itself uses,
// the status of a file needs only the lockfile, the local file and the
// upstream tree: no extra state is stored.
package lock

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

// FileName is the name of the lockfile.
const FileName = "tweeze.lock"

// Version is the lockfile format version this package reads and writes.
const Version = 1

// KindFile marks an entry that tracks a single file. Entries without a kind
// track a directory.
const KindFile = "file"

const header = "# tweeze.lock: records what tweeze downloaded and from where.\n" +
	"# Commit this file. Change it with tweeze commands, not by hand.\n\n"

var shaRe = regexp.MustCompile(`^[0-9a-f]{40,64}$`)

// File is the parsed lockfile.
type File struct {
	Version int     `toml:"version"`
	Entries []Entry `toml:"entry"`
}

// Entry is one tracked download.
type Entry struct {
	// Source is "owner/repo".
	Source string `toml:"source"`
	// Path is the path inside the repository ("" for the repository root).
	Path string `toml:"path"`
	// Ref is what the user asked for: a branch, tag or commit.
	Ref string `toml:"ref"`
	// Commit is what Ref resolved to at the last add or update.
	Commit string `toml:"commit"`
	// Dest is where the download lives, relative to the lockfile's directory,
	// with forward slashes. For a file entry it is the file itself.
	Dest string `toml:"dest"`
	// Kind is KindFile for a single file and empty for a directory.
	Kind string `toml:"kind,omitempty"`
	// Files maps each file's path relative to Dest to its git blob SHA at
	// Commit. A file entry has exactly one key, the file's base name.
	Files map[string]string `toml:"files"`
}

// IsFile reports whether the entry tracks a single file.
func (e Entry) IsFile() bool { return e.Kind == KindFile }

// Repo splits Source into owner and repository name.
func (e Entry) Repo() (owner, repo string, err error) {
	parts := strings.Split(e.Source, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf("source %q must be owner/repo", e.Source)
	}
	return parts[0], parts[1], nil
}

// LocalPath returns the on-disk path of the tracked file rel (a key of Files)
// for a lockfile in lockDir.
func (e Entry) LocalPath(lockDir, rel string) string {
	if e.IsFile() {
		return filepath.Join(lockDir, filepath.FromSlash(e.Dest))
	}
	return filepath.Join(lockDir, filepath.FromSlash(e.Dest), filepath.FromSlash(rel))
}

// RepoPath returns the path inside the repository of the tracked file rel.
func (e Entry) RepoPath(rel string) string {
	if e.IsFile() {
		return e.Path
	}
	if e.Path == "" {
		return rel
	}
	return e.Path + "/" + rel
}

// New returns an empty lockfile.
func New() *File { return &File{Version: Version} }

// Load reads and validates the lockfile at p.
func Load(p string) (*File, error) {
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	return Parse(data, p)
}

// Parse validates lockfile bytes. name is only used in error messages.
func Parse(data []byte, name string) (*File, error) {
	var f File
	md, err := toml.Decode(string(data), &f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if undec := md.Undecoded(); len(undec) > 0 {
		return nil, fmt.Errorf("%s: unknown field %q (written by a newer tweeze?)", name, undec[0])
	}
	if f.Version != Version {
		return nil, fmt.Errorf("%s: unsupported lockfile version %d (this tweeze understands version %d); upgrade tweeze",
			name, f.Version, Version)
	}
	for i := range f.Entries {
		if f.Entries[i].Files == nil {
			f.Entries[i].Files = map[string]string{}
		}
	}
	if err := f.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return &f, nil
}

// Save validates the lockfile and writes it to p atomically, with entries
// sorted by dest and files by name, so diffs stay minimal.
func (f *File) Save(p string) error {
	f.Version = Version
	if err := f.Validate(); err != nil {
		return err
	}
	data, err := f.Marshal()
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), FileName+".*.tmp")
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), p); err != nil {
		return err
	}
	committed = true
	return nil
}

// Marshal returns the canonical bytes of the lockfile (without validating).
func (f *File) Marshal() ([]byte, error) {
	out := File{Version: Version, Entries: append([]Entry(nil), f.Entries...)}
	sort.Slice(out.Entries, func(i, j int) bool { return out.Entries[i].Dest < out.Entries[j].Dest })
	for i := range out.Entries {
		if out.Entries[i].Files == nil {
			out.Entries[i].Files = map[string]string{}
		}
	}
	var buf bytes.Buffer
	buf.WriteString(header)
	enc := toml.NewEncoder(&buf)
	enc.Indent = ""
	if err := enc.Encode(out); err != nil {
		return nil, err
	}
	// Blank line before each file table, for readability in reviews.
	return bytes.ReplaceAll(buf.Bytes(), []byte("\n[entry.files]\n"), []byte("\n\n[entry.files]\n")), nil
}

// Validate checks every entry and that no two entries overlap on disk. The
// dest and file names come from a file people may hand-edit and are used to
// write files, so they must stay inside the lockfile's directory.
func (f *File) Validate() error {
	for i := range f.Entries {
		if err := validateEntry(f.Entries[i]); err != nil {
			return err
		}
	}
	for i := range f.Entries {
		for j := i + 1; j < len(f.Entries); j++ {
			if a, b := f.Entries[i].Dest, f.Entries[j].Dest; overlaps(a, b) {
				return fmt.Errorf("entries %q and %q overlap", a, b)
			}
		}
	}
	return nil
}

func overlaps(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

func validateEntry(e Entry) error {
	name := e.Dest
	if name == "" {
		name = e.Source
	}
	bad := func(format string, args ...any) error {
		return fmt.Errorf("entry %q: %s", name, fmt.Sprintf(format, args...))
	}
	if _, _, err := e.Repo(); err != nil {
		return bad("%v", err)
	}
	if e.Ref == "" {
		return bad("missing ref")
	}
	if !shaRe.MatchString(e.Commit) {
		return bad("commit %q is not a commit SHA", e.Commit)
	}
	if err := checkRel("dest", e.Dest); err != nil {
		return bad("%v", err)
	}
	if e.Path != "" {
		if err := checkRel("path", e.Path); err != nil {
			return bad("%v", err)
		}
	}
	switch e.Kind {
	case "":
	case KindFile:
		if e.Path == "" {
			return bad("a file entry needs a path")
		}
		if len(e.Files) != 1 {
			return bad("a file entry tracks exactly one file, found %d", len(e.Files))
		}
	default:
		return bad("unknown kind %q", e.Kind)
	}
	for rel, sha := range e.Files {
		if err := checkRel("file", rel); err != nil {
			return bad("%v", err)
		}
		if !shaRe.MatchString(sha) {
			return bad("file %q has an invalid blob SHA %q", rel, sha)
		}
	}
	return nil
}

// checkRel requires a clean, relative, forward-slash path that stays inside
// its base directory.
func checkRel(what, p string) error {
	switch {
	case p == "":
		return fmt.Errorf("%s is empty", what)
	case strings.Contains(p, "\\"):
		return fmt.Errorf("%s %q must use forward slashes", what, p)
	case path.Clean(p) != p:
		return fmt.Errorf("%s %q is not a clean path", what, p)
	case !filepath.IsLocal(filepath.FromSlash(p)):
		return fmt.Errorf("%s %q must stay inside the lockfile's directory", what, p)
	}
	return nil
}

// Find returns the entry whose dest is exactly dest, or nil.
func (f *File) Find(dest string) *Entry {
	for i := range f.Entries {
		if f.Entries[i].Dest == dest {
			return &f.Entries[i]
		}
	}
	return nil
}

// Lookup returns the entry that dest names or lies inside (so "templates/x/a.txt"
// finds the entry with dest "templates/x"), or nil.
func (f *File) Lookup(dest string) *Entry {
	dest = strings.TrimSuffix(dest, "/")
	for i := range f.Entries {
		if d := f.Entries[i].Dest; dest == d || strings.HasPrefix(dest, d+"/") {
			return &f.Entries[i]
		}
	}
	return nil
}

// ErrOverlap is returned by Upsert when an entry's dest nests with another's.
var ErrOverlap = errors.New("overlapping dest")

// Upsert adds e, or replaces the entry with the same dest. It rejects invalid
// entries and entries whose dest is inside, or contains, another entry's dest.
func (f *File) Upsert(e Entry) error {
	if e.Files == nil {
		e.Files = map[string]string{}
	}
	if err := validateEntry(e); err != nil {
		return err
	}
	idx := -1
	for i := range f.Entries {
		switch {
		case f.Entries[i].Dest == e.Dest:
			idx = i
		case overlaps(f.Entries[i].Dest, e.Dest):
			return fmt.Errorf("%w: %q and the already tracked %q", ErrOverlap, e.Dest, f.Entries[i].Dest)
		}
	}
	if idx >= 0 {
		f.Entries[idx] = e
		return nil
	}
	f.Entries = append(f.Entries, e)
	return nil
}

// Remove deletes the entry with the given dest and reports whether it existed.
func (f *File) Remove(dest string) bool {
	for i := range f.Entries {
		if f.Entries[i].Dest == dest {
			f.Entries = append(f.Entries[:i], f.Entries[i+1:]...)
			return true
		}
	}
	return false
}

// RelDest converts an absolute path into a dest for a lockfile in lockDir:
// relative, with forward slashes. It fails for paths outside lockDir.
func RelDest(lockDir, abs string) (string, error) {
	rel, err := filepath.Rel(lockDir, abs)
	if err != nil {
		return "", err
	}
	rel = filepath.ToSlash(rel)
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", fmt.Errorf("%s is outside %s, the directory of %s", abs, lockDir, FileName)
	}
	return rel, nil
}
