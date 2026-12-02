package githubtest_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"testing"

	"github.com/bishalr0y/tweeze/internal/github/githubtest"
)

// do performs a request with a plain client so status codes and headers can be
// inspected without the github.Client's retry and error handling.
func do(t *testing.T, url string, hdr map[string]string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, b
}

func gitOrSkip(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
}

func TestBlobSHAsMatchGit(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	files := map[string]string{
		"empty":  "",
		"hello":  "hello\n",
		"binary": "\x00\x01\xff\xfe binary \x00",
		"big":    strings.Repeat("0123456789", 5000),
	}
	c := repo.Commit("main", files)

	// Known constants, independent of any git install.
	if got := repo.BlobSHA(c, "empty"); got != "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391" {
		t.Errorf("empty blob = %s", got)
	}
	if got := repo.BlobSHA(c, "hello"); got != "ce013625030ba8dba906f756967f9e9ca394464a" {
		t.Errorf("hello blob = %s", got)
	}

	gitOrSkip(t)
	for name, content := range files {
		cmd := exec.Command("git", "hash-object", "--stdin")
		cmd.Stdin = strings.NewReader(content)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		if want := strings.TrimSpace(string(out)); repo.BlobSHA(c, name) != want {
			t.Errorf("%s: fake %s, git %s", name, repo.BlobSHA(c, name), want)
		}
	}
}

func TestTreeSHAsMatchGit(t *testing.T) {
	gitOrSkip(t)
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	// "dir", "dir-x" and "dir.txt" exercise git's directory sort order.
	c := repo.Commit("main", map[string]string{
		"a.txt": "1", "dir/b.go": "2", "dir/sub/c": "3", "dir-x/d": "4", "dir.txt": "5", "z": "6",
	})

	gitDir := t.TempDir()
	if out, err := exec.Command("git", "-C", gitDir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	mktree := func(lines ...string) string {
		cmd := exec.Command("git", "-C", gitDir, "mktree", "--missing")
		cmd.Stdin = strings.NewReader(strings.Join(lines, "\n") + "\n")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git mktree: %v", err)
		}
		return strings.TrimSpace(string(out))
	}
	blob := func(p, name string) string { return "100644 blob " + repo.BlobSHA(c, p) + "\t" + name }

	sub := mktree(blob("dir/sub/c", "c"))
	dir := mktree(blob("dir/b.go", "b.go"), "040000 tree "+sub+"\tsub")
	dirx := mktree(blob("dir-x/d", "d"))
	root := mktree(blob("a.txt", "a.txt"), "040000 tree "+dir+"\tdir", "040000 tree "+dirx+"\tdir-x",
		blob("dir.txt", "dir.txt"), blob("z", "z"))

	if got := repo.TreeSHA(c); got != root {
		t.Errorf("root tree: fake %s, git %s", got, root)
	}
}

func TestCommitsModifyAddDeleteAndBranch(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	c1 := repo.Commit("main", map[string]string{"a.txt": "one", "dir/b.txt": "b", "dir/c.txt": "c"})
	c2 := repo.Commit("main", map[string]string{"a.txt": "two", "new.txt": "n"})
	c3 := repo.Delete("main", "dir")
	if c1 == c2 || c2 == c3 || repo.Head("main") != c3 {
		t.Fatalf("commits %s %s %s head %s", c1, c2, c3, repo.Head("main"))
	}
	if repo.BlobSHA(c1, "a.txt") == repo.BlobSHA(c2, "a.txt") {
		t.Error("modified file should have a new blob sha")
	}
	if repo.BlobSHA(c2, "dir/b.txt") == "" || repo.BlobSHA(c3, "dir/b.txt") != "" {
		t.Error("deleting a dir must remove everything under it, only in the new commit")
	}
	if repo.BlobSHA(c3, "new.txt") == "" || repo.BlobSHA(c3, "a.txt") != repo.BlobSHA(c2, "a.txt") {
		t.Error("unrelated files must carry over")
	}

	repo.Branch("feature/foo", c1)
	c4 := repo.Commit("feature/foo", map[string]string{"f.txt": "f"})
	if repo.BlobSHA(c4, "dir/b.txt") == "" || repo.Head("main") != c3 {
		t.Error("a branch starts from the commit it points at and does not move main")
	}
	if repo.Head("nope") != "" {
		t.Error("unknown branch head should be empty")
	}
}

func TestRepoAndCommitEndpoints(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r", githubtest.DefaultBranch("trunk"))
	c1 := repo.Commit("trunk", map[string]string{"a": "1"})
	repo.Tag("v1", c1)

	_, b := do(t, srv.APIURL()+"/repos/o/r", nil)
	var info struct {
		DefaultBranch string `json:"default_branch"`
	}
	if err := json.Unmarshal(b, &info); err != nil || info.DefaultBranch != "trunk" {
		t.Errorf("repo info = %s (%v)", b, err)
	}

	for _, ref := range []string{"trunk", "v1", c1, c1[:7]} {
		resp, body := do(t, srv.APIURL()+"/repos/o/r/commits/"+ref, map[string]string{"Accept": "application/vnd.github.sha"})
		if resp.StatusCode != 200 || string(body) != c1 {
			t.Errorf("ref %q: %d %q", ref, resp.StatusCode, body)
		}
	}
	// Unknown ref in an existing repo: 422, as on GitHub. Missing repo: 404.
	if resp, _ := do(t, srv.APIURL()+"/repos/o/r/commits/nope", nil); resp.StatusCode != 422 {
		t.Errorf("unknown ref status = %d, want 422", resp.StatusCode)
	}
	if resp, _ := do(t, srv.APIURL()+"/repos/o/missing/commits/main", nil); resp.StatusCode != 404 {
		t.Errorf("missing repo status = %d, want 404", resp.StatusCode)
	}
	if resp, _ := do(t, srv.APIURL()+"/nonsense", nil); resp.StatusCode != 404 {
		t.Errorf("unknown route status = %d, want 404", resp.StatusCode)
	}
}

func TestSpecialEntries(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	c := repo.Apply("main",
		githubtest.File("a.txt", "a"),
		githubtest.Exec("run.sh", "#!/bin/sh\n"),
		githubtest.Symlink("link", "a.txt"),
		githubtest.Submodule("vendor/lib", "1111111111111111111111111111111111111111"),
		githubtest.LFS("big.bin", 123456),
	)
	_, b := do(t, srv.APIURL()+"/repos/o/r/git/trees/"+c+"?recursive=1", nil)
	var tree struct {
		SHA  string `json:"sha"`
		Tree []struct{ Path, Mode, Type string }
	}
	if err := json.Unmarshal(b, &tree); err != nil {
		t.Fatal(err)
	}
	if tree.SHA != c {
		t.Errorf("tree sha should echo the requested id, got %s", tree.SHA)
	}
	got := map[string]string{}
	for _, e := range tree.Tree {
		got[e.Path] = e.Mode + " " + e.Type
	}
	want := map[string]string{
		"a.txt": "100644 blob", "run.sh": "100755 blob", "link": "120000 blob",
		"vendor": "040000 tree", "vendor/lib": "160000 commit", "big.bin": "100644 blob",
	}
	for p, w := range want {
		if got[p] != w {
			t.Errorf("%s = %q, want %q", p, got[p], w)
		}
	}
	// Raw content: symlink is its target, submodules have none, LFS is a pointer.
	if _, b := do(t, srv.RawURL()+"/o/r/"+c+"/link", nil); string(b) != "a.txt" {
		t.Errorf("symlink raw = %q", b)
	}
	if resp, _ := do(t, srv.RawURL()+"/o/r/"+c+"/vendor/lib", nil); resp.StatusCode != 404 {
		t.Errorf("submodule raw status = %d", resp.StatusCode)
	}
	if _, b := do(t, srv.RawURL()+"/o/r/"+c+"/big.bin", nil); !strings.HasPrefix(string(b), "version https://git-lfs.github.com/spec/v1\n") ||
		!strings.Contains(string(b), "size 123456") {
		t.Errorf("lfs pointer = %q", b)
	}
}

func TestTruncatedTrees(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	c := repo.Commit("main", map[string]string{"a": "1", "b": "2", "d/c": "3", "d/e": "4"})
	srv.TruncateTrees(true)
	_, b := do(t, srv.APIURL()+"/repos/o/r/git/trees/"+c+"?recursive=1", nil)
	var rec struct {
		Truncated bool
		Tree      []any
	}
	_ = json.Unmarshal(b, &rec)
	if !rec.Truncated || len(rec.Tree) == 0 || len(rec.Tree) >= 5 {
		t.Errorf("recursive: truncated=%v entries=%d", rec.Truncated, len(rec.Tree))
	}
	_, b = do(t, srv.APIURL()+"/repos/o/r/git/trees/"+c, nil)
	var flat struct {
		Truncated bool
		Tree      []any
	}
	_ = json.Unmarshal(b, &flat)
	if flat.Truncated || len(flat.Tree) != 3 {
		t.Errorf("non-recursive: truncated=%v entries=%d (want 3: a, b, d)", flat.Truncated, len(flat.Tree))
	}
}

func TestBlobEndpoint(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	c := repo.Commit("main", map[string]string{"a": "payload"})
	sha := repo.BlobSHA(c, "a")
	if _, b := do(t, srv.APIURL()+"/repos/o/r/git/blobs/"+sha, map[string]string{"Accept": "application/vnd.github.raw+json"}); string(b) != "payload" {
		t.Errorf("raw blob = %q", b)
	}
	_, b := do(t, srv.APIURL()+"/repos/o/r/git/blobs/"+sha, nil)
	var j struct{ Encoding, Content string }
	_ = json.Unmarshal(b, &j)
	if j.Encoding != "base64" || j.Content != "cGF5bG9hZA==" {
		t.Errorf("json blob = %s", b)
	}
	if resp, _ := do(t, srv.APIURL()+"/repos/o/r/git/blobs/deadbeef", nil); resp.StatusCode != 404 {
		t.Errorf("missing blob status = %d", resp.StatusCode)
	}
}

func TestContentsEndpoint(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	c1 := repo.Commit("main", map[string]string{"a": "old"})
	repo.Commit("main", map[string]string{"a": "new"})
	raw := map[string]string{"Accept": "application/vnd.github.raw+json"}
	if _, b := do(t, srv.APIURL()+"/repos/o/r/contents/a?ref="+c1, raw); string(b) != "old" {
		t.Errorf("at c1 = %q", b)
	}
	if _, b := do(t, srv.APIURL()+"/repos/o/r/contents/a", raw); string(b) != "new" {
		t.Errorf("default ref = %q", b)
	}
	_, b := do(t, srv.APIURL()+"/repos/o/r/contents/a", nil)
	var j struct{ Type, Path string }
	_ = json.Unmarshal(b, &j)
	if j.Type != "file" || j.Path != "a" {
		t.Errorf("json = %s", b)
	}
	if resp, _ := do(t, srv.APIURL()+"/repos/o/r/contents/missing", raw); resp.StatusCode != 404 {
		t.Errorf("missing file status = %d", resp.StatusCode)
	}
	if resp, _ := do(t, srv.APIURL()+"/repos/o/r/contents/a?ref=nope", raw); resp.StatusCode != 422 {
		t.Errorf("bad ref status = %d", resp.StatusCode)
	}
}

func TestBranchAndTagPagination(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	c := repo.Commit("main", map[string]string{"a": "1"})
	for i := 0; i < 5; i++ {
		repo.Branch(fmt.Sprintf("b%d", i), c)
		repo.Tag(fmt.Sprintf("v%d", i), c)
	}
	type item struct {
		Name   string
		Commit struct{ SHA string }
	}
	var names []string
	url := srv.APIURL() + "/repos/o/r/branches?per_page=2"
	pages := 0
	for url != "" {
		resp, b := do(t, url, nil)
		var items []item
		if err := json.Unmarshal(b, &items); err != nil {
			t.Fatal(err)
		}
		for _, it := range items {
			names = append(names, it.Name)
			if it.Commit.SHA != c {
				t.Errorf("%s commit = %s", it.Name, it.Commit.SHA)
			}
		}
		pages++
		url = nextLink(resp.Header.Get("Link"))
	}
	if strings.Join(names, ",") != "b0,b1,b2,b3,b4,main" || pages != 3 {
		t.Errorf("names = %v over %d pages", names, pages)
	}
	_, b := do(t, srv.APIURL()+"/repos/o/r/tags", nil)
	var tags []item
	_ = json.Unmarshal(b, &tags)
	if len(tags) != 5 || tags[0].Name != "v0" {
		t.Errorf("tags = %s", b)
	}
	if resp, _ := do(t, srv.APIURL()+"/repos/o/r/tags?page=99", nil); resp.StatusCode != 200 {
		t.Errorf("page past the end status = %d", resp.StatusCode)
	}
}

func nextLink(h string) string {
	for _, part := range strings.Split(h, ",") {
		if strings.Contains(part, `rel="next"`) {
			s := strings.TrimSpace(part)
			return s[strings.Index(s, "<")+1 : strings.Index(s, ">")]
		}
	}
	return ""
}

func TestAuthAndPrivateRepos(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "priv", githubtest.Private(true))
	c := repo.Commit("main", map[string]string{"a": "secret"})
	srv.AddRepo("o", "pub").Commit("main", map[string]string{"a": "public"})
	srv.RequireToken("good")
	bearer := func(tok string) map[string]string { return map[string]string{"Authorization": "Bearer " + tok} }

	if resp, _ := do(t, srv.APIURL()+"/repos/o/priv", nil); resp.StatusCode != 404 {
		t.Errorf("private, no token: %d, want 404", resp.StatusCode)
	}
	if resp, _ := do(t, srv.RawURL()+"/o/priv/"+c+"/a", nil); resp.StatusCode != 404 {
		t.Errorf("private raw, no token: %d, want 404", resp.StatusCode)
	}
	if resp, _ := do(t, srv.APIURL()+"/repos/o/priv", bearer("good")); resp.StatusCode != 200 {
		t.Errorf("private, good token: %d", resp.StatusCode)
	}
	if _, b := do(t, srv.RawURL()+"/o/priv/"+c+"/a", bearer("good")); string(b) != "secret" {
		t.Errorf("private raw, good token: %q", b)
	}
	if resp, _ := do(t, srv.APIURL()+"/repos/o/pub", bearer("wrong")); resp.StatusCode != 401 {
		t.Errorf("bad token: %d, want 401", resp.StatusCode)
	}
	if resp, _ := do(t, srv.APIURL()+"/repos/o/pub", nil); resp.StatusCode != 200 {
		t.Errorf("public, no token: %d", resp.StatusCode)
	}
	if resp, _ := do(t, srv.APIURL()+"/user", nil); resp.StatusCode != 401 {
		t.Errorf("/user without token: %d", resp.StatusCode)
	}
	if _, b := do(t, srv.APIURL()+"/user", bearer("good")); !strings.Contains(string(b), "tester") {
		t.Errorf("/user = %s", b)
	}
}

func TestAnyTokenAcceptedWithoutRequireToken(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "priv", githubtest.Private(true)).Commit("main", map[string]string{"a": "1"})
	if resp, _ := do(t, srv.APIURL()+"/repos/o/priv", map[string]string{"Authorization": "Bearer whatever"}); resp.StatusCode != 200 {
		t.Errorf("status = %d", resp.StatusCode)
	}
}

func TestFailNextRateLimitAndRequestLog(t *testing.T) {
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	c := repo.Commit("main", map[string]string{"a b": "x"})

	srv.FailNext("/commits/", 503, 2)
	for i, want := range []int{503, 503, 200} {
		if resp, _ := do(t, srv.APIURL()+"/repos/o/r/commits/main", nil); resp.StatusCode != want {
			t.Errorf("request %d: %d, want %d", i, resp.StatusCode, want)
		}
	}
	if n := srv.Count("api", "/commits/"); n != 3 {
		t.Errorf("api commit requests = %d, want 3", n)
	}

	srv.ResetRequests()
	do(t, srv.RawURL()+"/o/r/"+c+"/a%20b", map[string]string{"Authorization": "Bearer t"})
	reqs := srv.Requests()
	if len(reqs) != 1 || reqs[0].Host != "raw" || reqs[0].Path != "/o/r/"+c+"/a b" ||
		reqs[0].EscapedPath != "/o/r/"+c+"/a%20b" || reqs[0].Authorization != "Bearer t" || reqs[0].Method != "GET" {
		t.Errorf("request log = %+v", reqs)
	}
	if srv.Count("", "a b") != 1 || srv.Count("api", "a b") != 0 {
		t.Error("Count by host/substring is wrong")
	}

	srv.RateLimited(true)
	resp, _ := do(t, srv.APIURL()+"/repos/o/r", nil)
	if resp.StatusCode != 403 || resp.Header.Get("X-RateLimit-Remaining") != "0" || resp.Header.Get("X-RateLimit-Reset") == "" {
		t.Errorf("rate limited: %d %v", resp.StatusCode, resp.Header)
	}
	// /rate_limit and the raw host stay available.
	_, b := do(t, srv.APIURL()+"/rate_limit", nil)
	var rl struct {
		Resources struct {
			Core struct{ Limit, Remaining int }
		}
	}
	_ = json.Unmarshal(b, &rl)
	if rl.Resources.Core.Limit != 60 || rl.Resources.Core.Remaining != 0 {
		t.Errorf("rate_limit = %s", b)
	}
	if resp, _ := do(t, srv.RawURL()+"/o/r/"+c+"/a%20b", nil); resp.StatusCode != 200 {
		t.Errorf("raw while rate limited: %d", resp.StatusCode)
	}
	srv.RateLimited(false)
	_, b = do(t, srv.APIURL()+"/rate_limit", map[string]string{"Authorization": "Bearer t"})
	_ = json.Unmarshal(b, &rl)
	if rl.Resources.Core.Limit != 5000 || rl.Resources.Core.Remaining == 0 {
		t.Errorf("authenticated rate_limit = %s", b)
	}
}

func TestRawMalformedPaths(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"a": "1"})
	for _, p := range []string{"/o/r", "/o/missing/main/a", "/o/r/nope/a", "/o/r/main/missing"} {
		if resp, _ := do(t, srv.RawURL()+p, nil); resp.StatusCode != 404 {
			t.Errorf("%s: %d, want 404", p, resp.StatusCode)
		}
	}
	for _, p := range []string{"/repos/o/r/git", "/repos/o/r/git/nope/x", "/repos/o/r/unknown", "/repos/o", "/repos/o/r/git/trees/nope"} {
		if resp, _ := do(t, srv.APIURL()+p, nil); resp.StatusCode != 404 {
			t.Errorf("%s: %d, want 404", p, resp.StatusCode)
		}
	}
}

func TestShortSHAPrefixes(t *testing.T) {
	srv := githubtest.New(t)
	sha := srv.AddRepo("o", "r").Commit("main", map[string]string{"f": "1"})
	// Like GitHub, prefixes of 7+ characters resolve; shorter ones do not.
	for prefix, want := range map[string]int{sha[:7]: 200, sha[:12]: 200, sha[:6]: 422, sha: 200} {
		if resp, _ := do(t, srv.APIURL()+"/repos/o/r/commits/"+prefix, nil); resp.StatusCode != want {
			t.Errorf("prefix %q: status %d, want %d", prefix, resp.StatusCode, want)
		}
	}
}

func TestUnknownCommitFailsTheTest(t *testing.T) {
	// Branch/Tag/BlobSHA/TreeSHA reject unknown commits through t.Fatalf. Verify
	// with a recording TB so the real test does not fail.
	ft := &fakeTB{TB: t}
	srv := githubtest.New(ft)
	repo := srv.AddRepo("o", "r")
	func() {
		defer func() { _ = recover() }()
		repo.Branch("x", "deadbeef")
	}()
	if !ft.fataled {
		t.Error("Branch with an unknown commit should call Fatalf")
	}
}

type fakeTB struct {
	testing.TB
	fataled bool
}

func (f *fakeTB) Fatalf(string, ...any) { f.fataled = true; panic("fatal") }
func (f *fakeTB) Cleanup(fn func())     { f.TB.Cleanup(fn) }
