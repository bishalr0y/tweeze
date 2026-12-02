package source

import (
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want Source
	}{
		// Shorthand
		{"repo", "owner/repo", Source{Owner: "owner", Repo: "repo"}},
		{"repo with dots and dashes", "my-org/my.repo_x", Source{Owner: "my-org", Repo: "my.repo_x"}},
		{"path", "owner/repo/path/to/dir", Source{Owner: "owner", Repo: "repo", Path: "path/to/dir"}},
		{"path and tag", "owner/repo/path@v1.2.0", Source{Owner: "owner", Repo: "repo", Path: "path", Ref: "v1.2.0"}},
		{"ref only", "owner/repo@main", Source{Owner: "owner", Repo: "repo", Ref: "main"}},
		{"slash ref only", "owner/repo@feature/foo", Source{Owner: "owner", Repo: "repo", Ref: "feature/foo"}},
		{"slash ref with path", "owner/repo/src@feature/foo", Source{Owner: "owner", Repo: "repo", Path: "src", Ref: "feature/foo"}},
		{"deep slash ref", "owner/repo/a/b@release/v1/rc", Source{Owner: "owner", Repo: "repo", Path: "a/b", Ref: "release/v1/rc"}},
		{"sha ref", "owner/repo/x@3f9c2a1e", Source{Owner: "owner", Repo: "repo", Path: "x", Ref: "3f9c2a1e"}},
		{"scoped path is not a ref", "owner/repo/node_modules/@types/node", Source{Owner: "owner", Repo: "repo", Path: "node_modules/@types/node"}},
		{"scoped path then ref", "owner/repo/pkg/@scope/x@v2", Source{Owner: "owner", Repo: "repo", Path: "pkg/@scope/x", Ref: "v2"}},
		{"trailing slash", "owner/repo/dir/", Source{Owner: "owner", Repo: "repo", Path: "dir"}},
		{"trailing slashes on repo", "owner/repo//", Source{Owner: "owner", Repo: "repo"}},
		{"trailing slash after ref", "owner/repo/dir@v1/", Source{Owner: "owner", Repo: "repo", Path: "dir", Ref: "v1"}},
		{"slash before at", "owner/repo/dir/@v1", Source{Owner: "owner", Repo: "repo", Path: "dir/@v1"}},
		{"surrounding spaces", "  owner/repo  ", Source{Owner: "owner", Repo: "repo"}},
		{".git suffix shorthand", "owner/repo.git", Source{Owner: "owner", Repo: "repo"}},
		{"literal percent in shorthand", "owner/repo/a%20b", Source{Owner: "owner", Repo: "repo", Path: "a%20b"}},
		{"unicode path", "owner/repo/дом/файл.txt", Source{Owner: "owner", Repo: "repo", Path: "дом/файл.txt"}},

		// Repo URLs
		{"repo url", "https://github.com/owner/repo", Source{Owner: "owner", Repo: "repo"}},
		{"repo url trailing slash", "https://github.com/owner/repo/", Source{Owner: "owner", Repo: "repo"}},
		{"repo url .git", "https://github.com/owner/repo.git", Source{Owner: "owner", Repo: "repo"}},
		{"repo url www", "https://www.github.com/owner/repo", Source{Owner: "owner", Repo: "repo"}},
		{"repo url http", "http://github.com/owner/repo", Source{Owner: "owner", Repo: "repo"}},
		{"repo url upper host", "https://GitHub.com/owner/repo", Source{Owner: "owner", Repo: "repo"}},
		{"repo url query and fragment", "https://github.com/owner/repo?tab=readme#top", Source{Owner: "owner", Repo: "repo"}},
		{"repo url no scheme", "github.com/owner/repo", Source{Owner: "owner", Repo: "repo"}},
		{"repo url www no scheme", "WWW.github.com/owner/repo", Source{Owner: "owner", Repo: "repo"}},

		// Tree / blob URLs
		{"tree ref only", "https://github.com/o/r/tree/main", Source{Owner: "o", Repo: "r", Ref: "main", Kind: Dir}},
		{"tree ref only trailing slash", "https://github.com/o/r/tree/main/", Source{Owner: "o", Repo: "r", Ref: "main", Kind: Dir}},
		{"tree path", "https://github.com/o/r/tree/main/src", Source{Owner: "o", Repo: "r", RefPath: "main/src", Kind: Dir}},
		{"tree slash ref", "https://github.com/o/r/tree/feature/foo/src", Source{Owner: "o", Repo: "r", RefPath: "feature/foo/src", Kind: Dir}},
		{"tree trailing slash", "https://github.com/o/r/tree/main/src/", Source{Owner: "o", Repo: "r", RefPath: "main/src", Kind: Dir}},
		{"tree query fragment", "https://github.com/o/r/tree/main/src?x=1#frag", Source{Owner: "o", Repo: "r", RefPath: "main/src", Kind: Dir}},
		{"tree encoded path", "https://github.com/o/r/tree/main/my%20dir/a%23b", Source{Owner: "o", Repo: "r", RefPath: "main/my dir/a#b", Kind: Dir}},
		{"tree encoded special", "https://github.com/o/r/tree/main/%3Fq/100%25", Source{Owner: "o", Repo: "r", RefPath: "main/?q/100%", Kind: Dir}},
		{"tree encoded ref", "https://github.com/o/r/tree/v1%2B2", Source{Owner: "o", Repo: "r", Ref: "v1+2", Kind: Dir}},
		{"tree repo .git", "https://github.com/o/r.git/tree/main", Source{Owner: "o", Repo: "r", Ref: "main", Kind: Dir}},
		{"blob", "https://github.com/o/r/blob/main/README.md", Source{Owner: "o", Repo: "r", RefPath: "main/README.md", Kind: File}},
		{"blob slash ref", "https://github.com/o/r/blob/feature/foo/a/b.go", Source{Owner: "o", Repo: "r", RefPath: "feature/foo/a/b.go", Kind: File}},
		{"blob encoded", "https://github.com/o/r/blob/main/a%20b.txt", Source{Owner: "o", Repo: "r", RefPath: "main/a b.txt", Kind: File}},

		// Raw URLs
		{"raw", "https://raw.githubusercontent.com/o/r/main/path/file.txt", Source{Owner: "o", Repo: "r", RefPath: "main/path/file.txt", Kind: File}},
		{"raw single file", "https://raw.githubusercontent.com/o/r/v1.0/LICENSE", Source{Owner: "o", Repo: "r", RefPath: "v1.0/LICENSE", Kind: File}},
		{"raw encoded", "https://raw.githubusercontent.com/o/r/main/a%20b/c%23d", Source{Owner: "o", Repo: "r", RefPath: "main/a b/c#d", Kind: File}},
		{"raw no scheme", "raw.githubusercontent.com/o/r/main/x", Source{Owner: "o", Repo: "r", RefPath: "main/x", Kind: File}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse(tt.in)
			if err != nil {
				t.Fatalf("Parse(%q) error: %v", tt.in, err)
			}
			if got != tt.want {
				t.Errorf("Parse(%q)\n got  %+v\n want %+v", tt.in, got, tt.want)
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantMsg string
	}{
		{"empty", "", "expected owner/repo"},
		{"spaces only", "   ", "expected owner/repo"},
		{"single word", "foo", `invalid source "foo": expected owner/repo[/path][@ref] or a GitHub URL`},
		{"owner only slash", "owner/", "expected owner/repo"},
		{"leading slash", "/owner/repo", "empty path segment"},
		{"empty middle segment", "owner//repo", "empty path segment"},
		{"empty path segment", "owner/repo//x", "empty path segment"},
		{"dotdot path", "owner/repo/../etc", `".." path segments`},
		{"dot path", "owner/repo/./x", `"." path segments`},
		{"dotdot at end", "owner/repo/a/..", `".." path segments`},
		{"empty ref", "owner/repo@", "empty ref"},
		{"empty ref with path", "owner/repo/x@", "empty ref"},
		{"bad owner", "-bad_owner!/repo", "invalid owner"},
		{"owner with dot", "ex.com/repo", "invalid owner"},
		{"bad repo", "owner/re po", "invalid repo"},
		{"repo dotdot", "owner/..", `".." path segments`},
		{"repo only .git", "owner/.git", "invalid repo"},
		{"gitlab", "https://gitlab.com/o/r", "unsupported host"},
		{"other host", "https://example.com/o/r/tree/main", `unsupported host "example.com"`},
		{"ssh scheme", "ssh://github.com/o/r", `unsupported scheme "ssh"`},
		{"ftp scheme", "ftp://github.com/o/r", "unsupported scheme"},
		{"malformed url", "https://[::1/o/r", "malformed URL"},
		{"url without repo", "https://github.com/owner", "owner and a repo"},
		{"url root", "https://github.com/", "owner and a repo"},
		{"url empty segment", "https://github.com/o//r", "empty path segment"},
		{"url dotdot", "https://github.com/o/r/tree/main/../x", `".." path segments`},
		{"url encoded dotdot", "https://github.com/o/r/tree/main/%2E%2E/x", `".." path segments`},
		{"url bad owner", "https://github.com/-/r", "invalid owner"},
		{"issues url", "https://github.com/o/r/issues/1", "unsupported URL path /issues"},
		{"pulls url", "https://github.com/o/r/pulls", "unsupported URL path /pulls"},
		{"tree without ref", "https://github.com/o/r/tree", "missing ref"},
		{"blob without ref", "https://github.com/o/r/blob/", "missing ref"},
		{"blob without file", "https://github.com/o/r/blob/main", "no file path"},
		{"raw too short", "https://raw.githubusercontent.com/o/r/main", "expected raw.githubusercontent.com"},
		{"raw dotdot", "https://raw.githubusercontent.com/o/r/main/../x", `".." path segments`},
		{"raw bad owner", "https://raw.githubusercontent.com/-/r/main/x", "invalid owner"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse(tt.in)
			if err == nil {
				t.Fatalf("Parse(%q) = %+v, want error", tt.in, got)
			}
			if !strings.Contains(err.Error(), tt.wantMsg) {
				t.Errorf("Parse(%q) error = %q, want it to contain %q", tt.in, err, tt.wantMsg)
			}
			if !strings.Contains(err.Error(), "invalid source") {
				t.Errorf("error %q should start with \"invalid source\"", err)
			}
			if !reflect.DeepEqual(got, Source{}) {
				t.Errorf("Parse(%q) returned non-zero Source on error: %+v", tt.in, got)
			}
		})
	}
}

func TestRefCandidates(t *testing.T) {
	tests := []struct {
		name string
		src  Source
		want []RefSplit
	}{
		{
			"one segment",
			Source{RefPath: "main", Kind: Dir},
			[]RefSplit{{"main", ""}},
		},
		{
			"two segments",
			Source{RefPath: "main/src", Kind: Dir},
			[]RefSplit{{"main/src", ""}, {"main", "src"}},
		},
		{
			"three segments (longest first)",
			Source{RefPath: "feature/foo/src", Kind: Dir},
			[]RefSplit{{"feature/foo/src", ""}, {"feature/foo", "src"}, {"feature", "foo/src"}},
		},
		{
			"four segments",
			Source{RefPath: "a/b/c/d", Kind: Dir},
			[]RefSplit{{"a/b/c/d", ""}, {"a/b/c", "d"}, {"a/b", "c/d"}, {"a", "b/c/d"}},
		},
		{
			"file omits empty path split",
			Source{RefPath: "feature/foo/a.go", Kind: File},
			[]RefSplit{{"feature/foo", "a.go"}, {"feature", "foo/a.go"}},
		},
		{
			"file with two segments",
			Source{RefPath: "main/README.md", Kind: File},
			[]RefSplit{{"main", "README.md"}},
		},
		{
			"unambiguous with ref and path",
			Source{Ref: "v1", Path: "x/y"},
			[]RefSplit{{"v1", "x/y"}},
		},
		{
			"unambiguous default branch",
			Source{Path: "x"},
			[]RefSplit{{"", "x"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.src.RefCandidates(); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("RefCandidates() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRefCandidatesFromParse(t *testing.T) {
	src, err := Parse("https://github.com/o/r/tree/feature/foo/src")
	if err != nil {
		t.Fatal(err)
	}
	want := []RefSplit{{"feature/foo/src", ""}, {"feature/foo", "src"}, {"feature", "foo/src"}}
	if got := src.RefCandidates(); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
