package github_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/github/githubtest"
)

func refRepo(t *testing.T, branches, tags int) *githubtest.Server {
	t.Helper()
	srv := githubtest.New(t)
	repo := srv.AddRepo("o", "r")
	c := repo.Commit("main", map[string]string{"a": "1"})
	for i := 0; i < branches; i++ {
		repo.Branch(fmt.Sprintf("b%04d", i), c)
	}
	for i := 0; i < tags; i++ {
		repo.Tag(fmt.Sprintf("v%04d", i), c)
	}
	return srv
}

func TestTagsFollowTheLinkHeaderOverThreePages(t *testing.T) {
	srv := refRepo(t, 0, 250) // 100 + 100 + 50
	srv.ResetRequests()
	got, err := srv.Client("").Tags(ctx, "o", "r")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Names) != 250 || got.Truncated {
		t.Fatalf("got %d names, truncated=%v", len(got.Names), got.Truncated)
	}
	if got.Names[0] != "v0000" || got.Names[249] != "v0249" {
		t.Errorf("order lost: %s … %s", got.Names[0], got.Names[249])
	}
	if n := srv.Count("api", "/tags"); n != 3 {
		t.Errorf("requests = %d, want 3 pages", n)
	}
}

func TestBranchesAreListedToo(t *testing.T) {
	srv := refRepo(t, 3, 0)
	got, err := srv.Client("").Branches(ctx, "o", "r")
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(got.Names) != "[b0000 b0001 b0002 main]" || got.Truncated {
		t.Errorf("got %v truncated=%v", got.Names, got.Truncated)
	}
}

func TestRefListIsCappedAndSaysSo(t *testing.T) {
	srv := refRepo(t, 0, github.MaxRefs+50)
	srv.ResetRequests()
	got, err := srv.Client("").Tags(ctx, "o", "r")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Names) != github.MaxRefs || !got.Truncated {
		t.Fatalf("got %d names, truncated=%v", len(got.Names), got.Truncated)
	}
	if n := srv.Count("api", "/tags"); n != github.MaxRefs/100 {
		t.Errorf("requests = %d: it must stop once the cap is reached", n)
	}
}

func TestExactlyTheCapIsNotTruncated(t *testing.T) {
	srv := refRepo(t, 0, github.MaxRefs)
	got, err := srv.Client("").Tags(ctx, "o", "r")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Names) != github.MaxRefs || got.Truncated {
		t.Errorf("got %d names, truncated=%v", len(got.Names), got.Truncated)
	}
}

func TestRefListErrors(t *testing.T) {
	srv := refRepo(t, 0, 1)
	if _, err := srv.Client("").Tags(ctx, "o", "missing"); err == nil {
		t.Error("an unknown repository must be an error")
	}
	srv.FailNext("/tags", 404, 1)
	if _, err := srv.Client("").Tags(ctx, "o", "r"); err == nil {
		t.Error("a failing page must be an error")
	}
}

func TestRefListIgnoresGarbageLinkHeaders(t *testing.T) {
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Link", `garbage, <>; rel="next"x`)
		_, _ = w.Write([]byte(`[{"name":"v1"}]`))
	}))
	defer hs.Close()
	c := github.New(github.Options{BaseURL: hs.URL, RawURL: hs.URL})
	got, err := c.Tags(ctx, "o", "r")
	if err != nil || len(got.Names) != 1 {
		t.Errorf("got %v, %v", got, err)
	}
}
