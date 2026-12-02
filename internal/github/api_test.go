package github_test

import (
	"context"
	"crypto/sha1" //nolint:gosec // git object ids are SHA-1
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/github/githubtest"
	"github.com/bishalr0y/tweeze/internal/source"
)

var ctx = context.Background()

func parse(t *testing.T, s string) source.Source {
	t.Helper()
	src, err := source.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return src
}

// gitBlobSHA is computed independently of the fake (and of any repo code).
func gitBlobSHA(b []byte) string {
	h := sha1.New() //nolint:gosec // git object ids are SHA-1
	_, _ = fmt.Fprintf(h, "blob %d\x00", len(b))
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil))
}

func readAll(t *testing.T, rc io.ReadCloser, err error) string {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Close() }()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestDefaultBranch(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r", githubtest.DefaultBranch("trunk"))
	got, err := srv.Client("").DefaultBranch(ctx, "o", "r")
	if err != nil || got != "trunk" {
		t.Errorf("got %q, %v", got, err)
	}
	if _, err := srv.Client("").DefaultBranch(ctx, "o", "missing"); !errors.Is(err, github.ErrNotFound) {
		t.Errorf("missing repo: %v", err)
	}
}

func TestResolveRef(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	c1 := repo.Commit("main", map[string]string{"a": "1"})
	repo.Tag("v1.2.0", c1)
	c2 := repo.Commit("feature/foo", map[string]string{"b": "2"})
	repo.Branch("release#1", c1)
	c := srv.Client("")

	for ref, want := range map[string]string{
		"main": c1, "v1.2.0": c1, c1: c1, c1[:7]: c1,
		"feature/foo": c2, "release#1": c1,
	} {
		got, err := c.ResolveRef(ctx, "o", "r", ref)
		if err != nil || got != want {
			t.Errorf("ResolveRef(%q) = %q, %v; want %q", ref, got, err, want)
		}
	}

	_, err := c.ResolveRef(ctx, "o", "r", "nope")
	if !errors.Is(err, github.ErrRefNotFound) || errors.Is(err, github.ErrNotFound) {
		t.Errorf("unknown ref: %v (want ErrRefNotFound only)", err)
	}
	if _, err := c.ResolveRef(ctx, "o", "missing", "main"); !errors.Is(err, github.ErrNotFound) {
		t.Errorf("missing repo: %v", err)
	}
	if _, err := c.ResolveRef(ctx, "o", "r", ""); err == nil {
		t.Error("empty ref should fail")
	}
	// The ref with '#' must be escaped on the wire.
	var found bool
	for _, r := range srv.Requests() {
		if strings.HasSuffix(r.EscapedPath, "/commits/release%231") {
			found = true
		}
	}
	if !found {
		t.Errorf("'#' in a ref was not percent-escaped: %+v", srv.Requests())
	}
}

func TestResolveRefRejectsGarbageSHA(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"a": "1"})
	srv.FailNext("/commits/", 200, 1) // empty 200 body is not a sha
	if _, err := srv.Client("").ResolveRef(ctx, "o", "r", "main"); err == nil || !strings.Contains(err.Error(), "unexpected commit sha") {
		t.Errorf("err = %v", err)
	}
}

func TestResolve(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r", githubtest.DefaultBranch("trunk"))
	c1 := repo.Commit("trunk", map[string]string{"src/a.go": "1", "README.md": "x"})
	repo.Tag("v1.0.0", c1)
	c2 := repo.Commit("feature/foo", map[string]string{"src/b.go": "2"})
	c := srv.Client("")

	tests := []struct {
		name              string
		in                string
		wantRef, wantPath string
		wantCommit        string
		wantKind          source.Kind
	}{
		{"default branch", "o/r", "trunk", "", c1, source.Unknown},
		{"default branch with path", "o/r/src", "trunk", "src", c1, source.Unknown},
		{"shorthand tag", "o/r/src@v1.0.0", "v1.0.0", "src", c1, source.Unknown},
		{"shorthand slash ref", "o/r/src@feature/foo", "feature/foo", "src", c2, source.Unknown},
		{"tree url, ref only", "https://github.com/o/r/tree/trunk", "trunk", "", c1, source.Dir},
		{"tree url, slash ref", "https://github.com/o/r/tree/feature/foo/src", "feature/foo", "src", c2, source.Dir},
		{"tree url, plain ref and path", "https://github.com/o/r/tree/trunk/src", "trunk", "src", c1, source.Dir},
		{"blob url, slash ref", "https://github.com/o/r/blob/feature/foo/src/b.go", "feature/foo", "src/b.go", c2, source.File},
		{"raw url", "https://raw.githubusercontent.com/o/r/v1.0.0/README.md", "v1.0.0", "README.md", c1, source.File},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := c.Resolve(ctx, parse(t, tt.in))
			if err != nil {
				t.Fatal(err)
			}
			want := github.Resolved{Owner: "o", Repo: "r", Ref: tt.wantRef, Commit: tt.wantCommit, Path: tt.wantPath, Kind: tt.wantKind}
			if got != want {
				t.Errorf("got  %+v\nwant %+v", got, want)
			}
		})
	}
}

func TestResolveTriesLongestRefFirst(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	c1 := repo.Commit("feature", map[string]string{"foo/src/x": "1"})
	c2 := repo.Commit("other", map[string]string{"y": "2"})
	repo.Tag("feature/foo", c2) // both "feature" (branch) and "feature/foo" (tag) exist
	got, err := srv.Client("").Resolve(ctx, parse(t, "https://github.com/o/r/tree/feature/foo/src"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Ref != "feature/foo" || got.Path != "src" || got.Commit != c2 || got.Commit == c1 {
		t.Errorf("got %+v; the longest ref must win", got)
	}
	// And only one commits request was needed (it did not walk the shorter ones).
	if n := srv.Count("api", "/commits/"); n != 2 { // "feature/foo/src" (422), "feature/foo"
		t.Errorf("commit requests = %d, want 2", n)
	}
}

func TestResolveRequestCount(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	repo.Commit("a/b/c", map[string]string{"x/y": "1"})
	// tree/a/b/c/x/y tries a/b/c/x/y, a/b/c/x, then a/b/c: 3 commit lookups.
	if _, err := srv.Client("").Resolve(ctx, parse(t, "https://github.com/o/r/tree/a/b/c/x/y")); err != nil {
		t.Fatal(err)
	}
	if n := srv.Count("api", "/commits/"); n != 3 {
		t.Errorf("commit requests = %d, want 3", n)
	}
}

func TestResolveErrors(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"a": "1"})
	srv.AddRepo("o", "priv", githubtest.Private(true)).Commit("main", map[string]string{"a": "1"})
	c := srv.Client("")

	_, err := c.Resolve(ctx, parse(t, "o/r@nope"))
	if !errors.Is(err, github.ErrRefNotFound) || !strings.Contains(err.Error(), `"nope"`) {
		t.Errorf("unknown ref: %v", err)
	}
	_, err = c.Resolve(ctx, parse(t, "https://github.com/o/r/tree/no/such/ref"))
	if !errors.Is(err, github.ErrRefNotFound) || !strings.Contains(err.Error(), `"no/such/ref", "no/such", "no"`) {
		t.Errorf("unknown slash ref should list what was tried: %v", err)
	}
	for _, in := range []string{"o/missing", "o/missing@main", "o/priv", "o/priv@main"} {
		_, err = c.Resolve(ctx, parse(t, in))
		if !errors.Is(err, github.ErrNotFound) || errors.Is(err, github.ErrRefNotFound) {
			t.Errorf("%s: %v (want a repo-level ErrNotFound)", in, err)
		}
		if !strings.Contains(err.Error(), "gh auth login") {
			t.Errorf("%s: unauthenticated 404 should hint at auth: %v", in, err)
		}
	}
	// With a token the private repo resolves.
	if _, err := srv.Client("tok").Resolve(ctx, parse(t, "o/priv")); err != nil {
		t.Errorf("private with token: %v", err)
	}
}

func TestResolveStopsOnNonNotFoundErrors(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"a": "1"})
	srv.RateLimited(true)
	srv.ResetRequests()
	_, err := srv.Client("").Resolve(ctx, parse(t, "https://github.com/o/r/tree/a/b/c"))
	var rl *github.RateLimitError
	if !errors.As(err, &rl) {
		t.Fatalf("err = %v, want RateLimitError", err)
	}
	if n := len(srv.Requests()); n != 1 {
		t.Errorf("requests = %d; must stop at the first non-404/422 error", n)
	}
	// A rate limit while fetching the default branch is also surfaced.
	if _, err := srv.Client("").Resolve(ctx, parse(t, "o/r")); !errors.As(err, &rl) {
		t.Errorf("default-branch lookup: %v", err)
	}
}

func TestResolveDisambiguationErrorIsSurfaced(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"a": "1"})
	// The ref lookup says "no such ref" (422); the follow-up repo lookup used to
	// tell a missing repo from a missing ref then fails with a server error.
	// That failure must be returned, not turned into "ref not found".
	srv.FailNext("/commits/", 422, 1)
	srv.FailNext("/repos/o/r", 500, 4)
	_, err := srv.Client("").Resolve(ctx, parse(t, "o/r@main"))
	var apiErr *github.APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 500 {
		t.Errorf("err = %v, want the 500 APIError", err)
	}
	if errors.Is(err, github.ErrRefNotFound) {
		t.Error("a failing disambiguation request must not be reported as a missing ref")
	}
}

func TestBlob(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	content := "bin\x00ary\xff\n"
	c1 := repo.Commit("main", map[string]string{"f": content})
	c := srv.Client("")
	got, err := c.Blob(ctx, "o", "r", repo.BlobSHA(c1, "f"))
	if err != nil || string(got) != content {
		t.Errorf("got %q, %v", got, err)
	}
	if _, err := c.Blob(ctx, "o", "r", "0000000000000000000000000000000000000000"); !errors.Is(err, github.ErrNotFound) {
		t.Errorf("unknown blob: %v", err)
	}
	// The old version stays reachable after the file changes: this is the merge base.
	old := repo.BlobSHA(c1, "f")
	repo.Commit("main", map[string]string{"f": "changed"})
	if got, _ := c.Blob(ctx, "o", "r", old); string(got) != content {
		t.Error("old blob should still be fetchable")
	}
}

func TestFileContentPublicUsesRawOnly(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	c1 := repo.Commit("main", map[string]string{"dir/a.txt": "version one"})
	repo.Commit("main", map[string]string{"dir/a.txt": "version two"})

	for _, token := range []string{"", "tok"} {
		srv.ResetRequests()
		c := srv.Client(token)
		rc, err := c.FileContent(ctx, "o", "r", c1, "dir/a.txt")
		if body := readAll(t, rc, err); body != "version one" {
			t.Errorf("token %q: body = %q (must be the content at the commit, not the head)", token, body)
		}
		if n := srv.Count("api", ""); n != 0 {
			t.Errorf("token %q: %d API requests for file bytes; raw should not touch the API", token, n)
		}
		if n := srv.Count("raw", ""); n != 1 {
			t.Errorf("token %q: raw requests = %d, want 1", token, n)
		}
	}
}

func TestFileContentPrivateFallsBackToContentsAPI(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "priv", githubtest.Private(true))
	c1 := repo.Commit("main", map[string]string{"a.txt": "A", "b.txt": "B", "c.txt": "C"})
	srv.RequireToken("tok")
	c := srv.Client("tok")

	// Raw is attempted with the token. In this fake it works for private repos
	// too, so force the realistic failure: raw 404s, the contents API works.
	srv.FailNext("/o/priv/", 404, 1)
	rc, err := c.FileContent(ctx, "o", "priv", c1, "a.txt")
	if body := readAll(t, rc, err); body != "A" {
		t.Fatalf("body = %q", body)
	}
	if srv.Count("raw", "") != 1 || srv.Count("api", "/contents/a.txt") != 1 {
		t.Errorf("first file should try raw then the contents API: %+v", srv.Requests())
	}

	// The repo is now remembered as raw-unfriendly: later files skip raw.
	srv.ResetRequests()
	for name, want := range map[string]string{"b.txt": "B", "c.txt": "C"} {
		rc, err := c.FileContent(ctx, "o", "priv", c1, name)
		if body := readAll(t, rc, err); body != want {
			t.Errorf("%s = %q", name, body)
		}
	}
	if srv.Count("raw", "") != 0 || srv.Count("api", "/contents/") != 2 {
		t.Errorf("later files should go straight to the contents API: %+v", srv.Requests())
	}
}

func TestFileContentPrivateUnauthenticatedHintsAtAuth(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "priv", githubtest.Private(true))
	c1 := repo.Commit("main", map[string]string{"a.txt": "A"})
	_, err := srv.Client("").FileContent(ctx, "o", "priv", c1, "a.txt")
	if !errors.Is(err, github.ErrNotFound) || !strings.Contains(err.Error(), "gh auth login") {
		t.Errorf("err = %v", err)
	}
	if srv.Count("api", "") != 0 {
		t.Error("unauthenticated 404 must not fall back to the API")
	}
}

func TestFileContentMissingFileDoesNotPoisonTheRawShortcut(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	c1 := repo.Commit("main", map[string]string{"real.txt": "ok"})
	c := srv.Client("tok")

	if _, err := c.FileContent(ctx, "o", "r", c1, "missing.txt"); !errors.Is(err, github.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	// raw 404 -> contents 404: nothing succeeded, so raw is still preferred.
	srv.ResetRequests()
	rc, err := c.FileContent(ctx, "o", "r", c1, "real.txt")
	if readAll(t, rc, err) != "ok" || srv.Count("raw", "") != 1 || srv.Count("api", "") != 0 {
		t.Errorf("raw should still be used: %+v", srv.Requests())
	}
}

func TestFileContentSymlinkSubmoduleAndLFS(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	c1 := repo.Apply("main",
		githubtest.File("a.txt", "a"),
		githubtest.Symlink("link", "a.txt"),
		githubtest.Submodule("sub", "1111111111111111111111111111111111111111"),
		githubtest.LFS("big", 99),
	)
	c := srv.Client("")
	rc, err := c.FileContent(ctx, "o", "r", c1, "link")
	if readAll(t, rc, err) != "a.txt" {
		t.Error("symlink content should be its target")
	}
	rc, err = c.FileContent(ctx, "o", "r", c1, "big")
	if !strings.HasPrefix(readAll(t, rc, err), "version https://git-lfs.github.com/spec/v1") {
		t.Error("lfs pointer not returned verbatim")
	}
	if _, err := c.FileContent(ctx, "o", "r", c1, "sub"); !errors.Is(err, github.ErrNotFound) {
		t.Errorf("submodule: %v", err)
	}
}

func TestPathEscaping(t *testing.T) {
	srv := githubtest.New(t)
	const name = "my dir/a #?%.txt"
	repo := srv.AddRepo("o", "r")
	pub := repo.Commit("main", map[string]string{name: "special"})
	priv := srv.AddRepo("o", "priv", githubtest.Private(true))
	pc := priv.Commit("main", map[string]string{name: "secret special"})
	const wantEscaped = "my%20dir/a%20%23%3F%25.txt"

	// Raw host (public repo).
	c := srv.Client("")
	rc, err := c.FileContent(ctx, "o", "r", pub, name)
	if readAll(t, rc, err) != "special" {
		t.Error("public: wrong content")
	}
	// Contents API (private repo, raw refused).
	srv.FailNext("/o/priv/", 404, 1)
	rc, err = srv.Client("tok").FileContent(ctx, "o", "priv", pc, name)
	if readAll(t, rc, err) != "secret special" {
		t.Error("private: wrong content")
	}

	var raw, api bool
	for _, r := range srv.Requests() {
		switch {
		case r.Host == "raw" && strings.HasSuffix(r.EscapedPath, "/"+wantEscaped):
			raw = true
		case r.Host == "api" && strings.HasSuffix(r.EscapedPath, "/contents/"+wantEscaped):
			api = true
		}
	}
	if !raw || !api {
		t.Errorf("each path segment must be escaped on the wire (raw=%v api=%v): %+v", raw, api, srv.Requests())
	}

	// The tree round-trips the same name.
	tree, err := c.Tree(ctx, "o", "r", pub)
	if err != nil {
		t.Fatal(err)
	}
	e, err := tree.Lookup(ctx, name)
	if err != nil || e.Path != name || e.SHA != gitBlobSHA([]byte("special")) {
		t.Errorf("lookup = %+v, %v", e, err)
	}
}

func TestFileContentRetriesTransientErrors(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	c1 := repo.Commit("main", map[string]string{"a.txt": "A"})
	srv.FailNext("a.txt", 503, 2)
	rc, err := srv.Client("").FileContent(ctx, "o", "r", c1, "a.txt")
	if readAll(t, rc, err) != "A" || srv.Count("raw", "a.txt") != 3 {
		t.Errorf("raw a.txt requests = %d, want 3", srv.Count("raw", "a.txt"))
	}
}

// TestEndToEndHashes mimics the download engine: resolve, list a directory,
// fetch every file and check each against the tree entry's git blob SHA.
func TestEndToEndHashes(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	files := map[string]string{
		"examples/app/package.json": `{"name":"app"}`,
		"examples/app/src/main.go":  "package main\n",
		"examples/app/bin/blob":     "\x00\x01\x02\xff",
		"examples/app/empty":        "",
		"examples/other/x":          "not selected",
	}
	repo.Commit("main", files)
	c := srv.Client("")

	res, err := c.Resolve(ctx, parse(t, "o/r/examples/app"))
	if err != nil {
		t.Fatal(err)
	}
	tree, err := c.Tree(ctx, res.Owner, res.Repo, res.Commit)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := tree.Files(ctx, res.Path)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 4 {
		t.Fatalf("entries = %+v", entries)
	}
	for _, e := range entries {
		body := readAllBytes(t, c, res, e.Path)
		if got := gitBlobSHA(body); got != e.SHA {
			t.Errorf("%s: content hashes to %s, tree says %s", e.Path, got, e.SHA)
		}
		if int64(len(body)) != e.Size {
			t.Errorf("%s: size %d, tree says %d", e.Path, len(body), e.Size)
		}
	}
}

func readAllBytes(t *testing.T, c *github.Client, res github.Resolved, p string) []byte {
	t.Helper()
	rc, err := c.FileContent(ctx, res.Owner, res.Repo, res.Commit, p)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Close() }()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestDefaultBranchMissingInResponse(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"a": "1"})
	srv.FailNext("/repos/o/r", 200, 1) // 200 with a body that has no default_branch
	if _, err := srv.Client("").DefaultBranch(ctx, "o", "r"); err == nil || !strings.Contains(err.Error(), "no default branch") {
		t.Errorf("err = %v", err)
	}
}

func TestUser(t *testing.T) {
	srv := githubtest.New(t)
	srv.RequireToken("good")
	if login, err := srv.Client("good").User(ctx); err != nil || login != "tester" {
		t.Errorf("got %q, %v", login, err)
	}
	if _, err := srv.Client("bad").User(ctx); !errors.Is(err, github.ErrBadCredentials) {
		t.Errorf("bad token: %v", err)
	}
	if _, err := srv.Client("").User(ctx); !errors.Is(err, github.ErrBadCredentials) {
		t.Errorf("no token: %v", err)
	}
}
