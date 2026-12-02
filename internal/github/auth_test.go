package github

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func fakeEnv(vars map[string]string, gh string, ghErr error) AuthEnv {
	return AuthEnv{
		Getenv:      func(k string) string { return vars[k] },
		GHAuthToken: func() (string, error) { return gh, ghErr },
	}
}

func TestResolveTokenOrder(t *testing.T) {
	all := map[string]string{"GITHUB_TOKEN": "env-gh", "GH_TOKEN": "env-gh2"}
	tests := []struct {
		name      string
		flag      string
		vars      map[string]string
		gh        string
		ghErr     error
		wantToken string
		wantSrc   TokenSource
	}{
		{"flag wins over everything", "flag-tok", all, "cli-tok", nil, "flag-tok", SourceFlag},
		{"GITHUB_TOKEN beats GH_TOKEN and gh", "", all, "cli-tok", nil, "env-gh", SourceGitHubToken},
		{"GH_TOKEN beats gh", "", map[string]string{"GH_TOKEN": "env-gh2"}, "cli-tok", nil, "env-gh2", SourceGHToken},
		{"gh auth token", "", nil, "cli-tok\n", nil, "cli-tok", SourceGHCLI},
		{"none", "", nil, "", nil, "", SourceNone},
		{"gh failure is ignored", "", nil, "", errors.New("exec: gh: not found"), "", SourceNone},
		{"gh failure with output is still ignored", "", nil, "garbage", errors.New("exit 1"), "", SourceNone},
		{"whitespace-only values are unset", "  ", map[string]string{"GITHUB_TOKEN": " \n", "GH_TOKEN": "\t"}, "  \n", nil, "", SourceNone},
		{"values are trimmed", " flag \n", nil, "", nil, "flag", SourceFlag},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tok, src := ResolveTokenWith(tt.flag, fakeEnv(tt.vars, tt.gh, tt.ghErr))
			if tok != tt.wantToken || src != tt.wantSrc {
				t.Errorf("got (%q, %v), want (%q, %v)", tok, src, tt.wantToken, tt.wantSrc)
			}
		})
	}
}

func TestTokenSourceString(t *testing.T) {
	want := map[TokenSource]string{
		SourceNone:        "none",
		SourceFlag:        "--token flag",
		SourceGitHubToken: "GITHUB_TOKEN",
		SourceGHToken:     "GH_TOKEN",
		SourceGHCLI:       "gh auth token",
	}
	for s, w := range want {
		if s.String() != w {
			t.Errorf("%d.String() = %q, want %q", s, s.String(), w)
		}
	}
}

func TestResolveTokenMissingGhBinaryIsNotAnError(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_TOKEN", "")
	t.Setenv("PATH", t.TempDir()) // no gh here
	tok, src := ResolveToken("")
	if tok != "" || src != SourceNone {
		t.Errorf("got (%q, %v), want no token", tok, src)
	}
}

func TestResolveTokenRealGhExec(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as a fake gh")
	}
	dir := t.TempDir()
	script := "#!/bin/sh\n[ \"$1 $2\" = \"auth token\" ] && echo fake-gh-token\n"
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_TOKEN", "")
	t.Setenv("PATH", dir)
	tok, src := ResolveToken("")
	if tok != "fake-gh-token" || src != SourceGHCLI {
		t.Errorf("got (%q, %v)", tok, src)
	}
	// Environment still wins over gh.
	t.Setenv("GH_TOKEN", "from-env")
	if tok, src = ResolveToken(""); tok != "from-env" || src != SourceGHToken {
		t.Errorf("got (%q, %v)", tok, src)
	}
}
