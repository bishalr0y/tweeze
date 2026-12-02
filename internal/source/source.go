// Package source parses the <source> strings accepted on the command line
// (shorthand, repo URLs, tree/blob URLs and raw URLs) into a Source.
//
// It is pure logic: no network and no filesystem access.
package source

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// Kind is a hint about whether a source points at a file or a directory.
type Kind int

const (
	// Unknown means the form of the input does not say (shorthand, repo URLs).
	Unknown Kind = iota
	// File is set for blob and raw URLs.
	File
	// Dir is set for tree URLs.
	Dir
)

// Source identifies a repository and, optionally, a ref and a path inside it.
type Source struct {
	Owner string
	Repo  string
	// Ref is the branch, tag or commit. Empty means the default branch. It is
	// only set when it is unambiguous; otherwise see RefPath.
	Ref string
	// Path is the path inside the repository, without leading or trailing
	// slashes. Empty means the repository root.
	Path string
	// Kind is a hint taken from the URL form.
	Kind Kind
	// RefPath is set for tree, blob and raw URLs whose ref/path split is
	// ambiguous because refs may contain "/". It holds everything after the
	// "tree/", "blob/" or raw-URL repo segment, unsplit. Use RefCandidates.
	RefPath string
}

// RefSplit is one way of splitting a Source's RefPath into a ref and a path.
type RefSplit struct {
	Ref  string
	Path string
}

var (
	ownerRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*$`)
	repoRe  = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

// Parse parses one of the accepted source forms:
//
//	owner/repo[/path][@ref]
//	https://github.com/owner/repo[.git]
//	https://github.com/owner/repo/tree/<ref>[/path]
//	https://github.com/owner/repo/blob/<ref>/<path>
//	https://raw.githubusercontent.com/owner/repo/<ref>/<path>
//
// In shorthand, "@ref" follows the last path segment and may itself contain
// "/" (owner/repo/src@feature/foo). An "@" at the start of a path segment
// (such as node_modules/@types) is part of the path, not a ref delimiter.
//
// URL paths are percent-decoded; queries and fragments are dropped; trailing
// slashes are ignored. A leading "github.com/" without a scheme is accepted.
func Parse(s string) (Source, error) {
	orig := s
	s = strings.TrimSpace(s)
	if s == "" {
		return Source{}, errf(orig, "%s", expected)
	}
	lower := strings.ToLower(s)
	for _, host := range []string{"github.com/", "www.github.com/", "raw.githubusercontent.com/"} {
		if strings.HasPrefix(lower, host) {
			s = "https://" + s
			break
		}
	}
	if strings.Contains(s, "://") {
		return parseURL(orig, s)
	}
	return parseShorthand(orig, s)
}

const expected = "expected owner/repo[/path][@ref] or a GitHub URL"

func errf(orig, format string, args ...any) error {
	return fmt.Errorf("invalid source %q: %s", orig, fmt.Sprintf(format, args...))
}

func parseShorthand(orig, s string) (Source, error) {
	s = strings.TrimRight(s, "/")
	var ref string
	if i := refDelimiter(s); i >= 0 {
		ref = s[i+1:]
		s = strings.TrimRight(s[:i], "/")
		if ref == "" {
			return Source{}, errf(orig, "empty ref after @")
		}
	}
	segs := strings.Split(s, "/")
	if len(segs) < 2 {
		return Source{}, errf(orig, "%s", expected)
	}
	if err := checkSegments(orig, segs); err != nil {
		return Source{}, err
	}
	src, err := newSource(orig, segs[0], segs[1])
	if err != nil {
		return Source{}, err
	}
	src.Ref = ref
	src.Path = strings.Join(segs[2:], "/")
	return src, nil
}

// refDelimiter returns the index of the "@" that starts a ref, or -1.
func refDelimiter(s string) int {
	for i := 1; i < len(s); i++ {
		if s[i] == '@' && s[i-1] != '/' {
			return i
		}
	}
	return -1
}

func parseURL(orig, s string) (Source, error) {
	u, err := url.Parse(s)
	if err != nil {
		return Source{}, errf(orig, "malformed URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return Source{}, errf(orig, "unsupported scheme %q", u.Scheme)
	}
	var segs []string
	if p := strings.Trim(u.Path, "/"); p != "" {
		segs = strings.Split(p, "/")
	}
	switch strings.ToLower(u.Hostname()) {
	case "github.com", "www.github.com":
		return parseGitHubURL(orig, segs)
	case "raw.githubusercontent.com":
		return parseRawURL(orig, segs)
	default:
		return Source{}, errf(orig, "unsupported host %q: only github.com URLs are supported", u.Hostname())
	}
}

func parseGitHubURL(orig string, segs []string) (Source, error) {
	if len(segs) < 2 {
		return Source{}, errf(orig, "URL must include an owner and a repo")
	}
	if err := checkSegments(orig, segs); err != nil {
		return Source{}, err
	}
	src, err := newSource(orig, segs[0], segs[1])
	if err != nil {
		return Source{}, err
	}
	if len(segs) == 2 {
		return src, nil
	}
	kind := segs[2]
	if kind != "tree" && kind != "blob" {
		return Source{}, errf(orig, "unsupported URL path /%s: only repo, /tree/ and /blob/ URLs are supported", kind)
	}
	rest := segs[3:]
	switch {
	case len(rest) == 0:
		return Source{}, errf(orig, "missing ref after /%s/", kind)
	case kind == "blob" && len(rest) == 1:
		return Source{}, errf(orig, "blob URL has no file path")
	case len(rest) == 1:
		src.Ref = rest[0]
	default:
		src.RefPath = strings.Join(rest, "/")
	}
	src.Kind = Dir
	if kind == "blob" {
		src.Kind = File
	}
	return src, nil
}

func parseRawURL(orig string, segs []string) (Source, error) {
	if len(segs) < 4 {
		return Source{}, errf(orig, "expected raw.githubusercontent.com/<owner>/<repo>/<ref>/<path>")
	}
	if err := checkSegments(orig, segs); err != nil {
		return Source{}, err
	}
	src, err := newSource(orig, segs[0], segs[1])
	if err != nil {
		return Source{}, err
	}
	src.RefPath = strings.Join(segs[2:], "/")
	src.Kind = File
	return src, nil
}

func checkSegments(orig string, segs []string) error {
	for _, seg := range segs {
		switch seg {
		case "":
			return errf(orig, "empty path segment")
		case ".", "..":
			return errf(orig, "%q path segments are not allowed", seg)
		}
	}
	return nil
}

func newSource(orig, owner, repo string) (Source, error) {
	repo = strings.TrimSuffix(repo, ".git")
	if !ownerRe.MatchString(owner) {
		return Source{}, errf(orig, "invalid owner %q", owner)
	}
	if !repoRe.MatchString(repo) || repo == "." || repo == ".." {
		return Source{}, errf(orig, "invalid repo name %q", repo)
	}
	return Source{Owner: owner, Repo: repo}, nil
}

// RefCandidates lists the (ref, path) splits of RefPath to try against the
// commits endpoint, longest ref first. "feature/foo/src" yields
// ("feature/foo/src", ""), ("feature/foo", "src"), ("feature", "foo/src").
// For File sources the split with an empty path is omitted, since a file
// needs a path. If RefPath is empty the split is unambiguous and the single
// (Ref, Path) pair is returned.
func (s Source) RefCandidates() []RefSplit {
	if s.RefPath == "" {
		return []RefSplit{{Ref: s.Ref, Path: s.Path}}
	}
	segs := strings.Split(s.RefPath, "/")
	out := make([]RefSplit, 0, len(segs))
	for i := len(segs); i >= 1; i-- {
		if i == len(segs) && s.Kind == File {
			continue
		}
		out = append(out, RefSplit{
			Ref:  strings.Join(segs[:i], "/"),
			Path: strings.Join(segs[i:], "/"),
		})
	}
	return out
}
