package github_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/bishalr0y/tweeze/internal/github"
	"github.com/bishalr0y/tweeze/internal/github/githubtest"
)

func TestMissingRepositoryNamesItAndSaysWhatToCheck(t *testing.T) {
	srv := githubtest.New(t)
	srv.AddRepo("o", "r").Commit("main", map[string]string{"a": "1"})

	for _, tc := range []struct {
		name, token string
		want        []string
	}{
		{"with a token", "tok", []string{"repository o/missing not found", "misspelled", "your token has no access", "tweeze auth status"}},
		{"without one", "", []string{"repository o/missing not found", "misspelled", `run "gh auth login" or set GITHUB_TOKEN`}},
	} {
		_, err := srv.Client(tc.token).DefaultBranch(ctx, "o", "missing")
		if !errors.Is(err, github.ErrNotFound) {
			t.Fatalf("%s: err = %v, want ErrNotFound", tc.name, err)
		}
		for _, w := range tc.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%s: %q is missing %q", tc.name, err, w)
			}
		}
		if strings.Contains(err.Error(), "http://") {
			t.Errorf("%s: the message should not carry an API URL: %q", tc.name, err)
		}
	}
}

func TestNotFoundInsideARepositoryKeepsItsURL(t *testing.T) {
	err := (&github.NotFoundError{URL: "https://api.github.com/repos/o/r/contents/x"}).Error()
	if !strings.HasPrefix(err, "not found: https://api.github.com/repos/o/r/contents/x") || !strings.Contains(err, "authenticate") {
		t.Errorf("err = %q", err)
	}
}
